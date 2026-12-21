//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// rdSightOrders is TRD's stand-in with a sight, for the order result list (ui-reads-d): it shows an order of company.A
// to the actors of company.A in the world's tenant that seen names for it ("*": all of them), with what the world's
// stand-in says of it. TRD refuses every order to the actor refuse (a rejection) and cannot be asked for the actor fail.
// asked counts the questions.
type rdSightOrders struct {
	inner        *creditOrders
	tenant       string
	seen         map[string][]string
	refuse, fail string
	mu           sync.Mutex
	asked        int
}

func (o *rdSightOrders) sees(ctx context.Context, ids []string) (map[string]bool, error) {
	o.mu.Lock()
	o.asked++
	o.mu.Unlock()
	p, err := identity.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	switch p.Actor.ID {
	case o.refuse:
		return nil, kernel.Reject(kernel.CodePermissionDenied, "/order_ids", "TRD refuses the caller")
	case o.fail:
		return nil, errors.New("TRD cannot be asked")
	}
	out := map[string]bool{}
	if string(p.Scope.Tenant) != o.tenant || p.Scope.Company != "company.A" {
		return out, nil
	}
	for _, id := range ids {
		if who := o.seen[id]; slices.Contains(who, "*") || slices.Contains(who, p.Actor.ID) {
			out[id] = true
		}
	}
	return out, nil
}

func (o *rdSightOrders) ResolveOrders(ctx context.Context, ids []string) (map[string]stl.Order, error) {
	shown, err := o.sees(ctx, ids)
	if err != nil {
		return nil, err
	}
	all, err := o.inner.ResolveOrders(ctx, ids)
	for id := range all {
		if !shown[id] {
			delete(all, id)
		}
	}
	return all, err
}

func (o *rdSightOrders) ReadableOrders(ctx context.Context, ids []string) (map[string]bool, error) {
	shown, err := o.sees(ctx, ids)
	if err != nil {
		return nil, err
	}
	all, _ := o.inner.ResolveOrders(ctx, ids)
	for id := range shown {
		if _, ok := all[id]; !ok {
			delete(shown, id)
		}
	}
	return shown, nil
}

// rdResolveOnly is the same stand-in without the sight half of the port: STL asks ResolveOrders.
type rdResolveOnly struct{ o *rdSightOrders }

func (r rdResolveOnly) ResolveOrders(ctx context.Context, ids []string) (map[string]stl.Order, error) {
	return r.o.ResolveOrders(ctx, ids)
}

// rdResultFixture is the order results of the list tests in the result world (stand-ins for TRD, FUL and PUR; S-A's
// order.sa), in the order they last changed:
//
//	order.sb  open at version 0: its first charge made it (officer.1 records an estimate)
//	order.sc  reviewed by treasury.1 (version 1)
//	order.sa  S-A closed (reviewed, settled: snapshot 1 with S-A's confirmed figures), then reopened by treasury.1:
//	          open at version 3, its last closing reopened
//
// and order.sd, an active order with no result row. The writes go through the world's STL (its stand-in shows every
// order to everyone); the reads through sight — STL on rdSightOrders, which shows order.sa and order.sd to everyone of
// company.A, order.sb to treasury.1 and rr.east, order.sc to treasury.1 and rr.fin — and through resolving, the same
// without the sight half of the port.
type rdResultFixture struct {
	*resultWorld
	sight              *rdSightOrders
	withSight, resolve *stl.Module
	east, fin, outside context.Context
	refused, failing   context.Context
	none               context.Context
}

func newRdResultFixture(t *testing.T) *rdResultFixture {
	t.Helper()
	w := &rdResultFixture{resultWorld: newResultWorld(t)}
	w.sight = &rdSightOrders{inner: w.orders, tenant: w.tenant, refuse: "rr.refused", fail: "rr.failing", seen: map[string][]string{
		"order.sa": {"*"}, "order.sd": {"*"}, "order.sb": {"treasury.1", "rr.east"}, "order.sc": {"treasury.1", "rr.fin"}}}
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	up := stl.Upstream{Orders: w.sight, Configs: w.c.POL, Parties: w.c.PTY, Sources: w.c.EVD, Shipments: resultShipments{w.ful}, Deliveries: w.pur,
		Numbers: w.c.POL}
	w.withSight, err = stl.New(db, up)
	w.must(err)
	up.Orders = rdResolveOnly{w.sight}
	w.resolve, err = stl.New(db, up)
	w.must(err)
	reader := func(company, id string, ds authorization.DataScope, team string, permissions ...string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.east = reader("company.A", "rr.east", authorization.DataScopeTeam, "east", stlapi.PermissionRead, stlapi.PermissionAudit)
	w.fin = reader("company.A", "rr.fin", authorization.DataScopeTeam, "fin", stlapi.PermissionRead)
	w.outside = reader("company.B", "rr.outside", authorization.DataScopeCompany, "", stlapi.PermissionRead)
	w.refused = reader("company.A", "rr.refused", authorization.DataScopeCompany, "", stlapi.PermissionRead)
	w.failing = reader("company.A", "rr.failing", authorization.DataScopeCompany, "", stlapi.PermissionRead)
	w.none = reader("company.A", "rr.none", authorization.DataScopeCompany, "", stlapi.PermissionAudit)

	w.saClosed()
	// order.sb and order.sc are analysed in CNY at 7.0, as S-A is: the forwarder's estimate is in CNY.
	analysed := func(id string) {
		o := w.activeOrder(id, "customer.1", w.usd, payStage("P1", "order_confirmed", "10000"))
		o.Analysis, o.NetMinor = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: "CNY", Rate: "7.0", CurrencyRevision: w.cny.Revision}, "10000"
		w.orders.put(o)
	}
	analysed("order.sb")
	_, err = w.record(w.officer, w.estimate("ch.sb", "OFFER-SB", "100.00", orderTarget("order.sb")))
	w.must(err)
	analysed("order.sc")
	_, err = w.review(w.treasury, "order.sc", 0)
	w.must(err)
	w.activeOrder("order.sd", "customer.1", w.usd, payStage("P1", "order_confirmed", "10000"))
	if r, err := w.stl.ReopenOrderResult(w.treasury, stlapi.ReopenOrderResult{IdempotencyKey: w.key(), OrderID: "order.sa", ExpectedVersion: 2,
		Reason: "迟到的费用账单（合成）", EvidenceIDs: []string{w.advice}}); err != nil || r.Status != stlapi.ResultOpen || r.RowVersion != 3 {
		t.Fatalf("reopen order.sa: %+v %v", r, err)
	}
	return w
}

func rdResultIDs(p stlapi.OrderResultPage) []string {
	return rdIDs(p.OrderResults, func(e stlapi.OrderResultSummary) string { return e.OrderID })
}

// order_result.list (GET /stl/order_results; owner 2026-12-21, ui-reads-d) follows order_result.get: a result is
// listed to a caller exactly when its read by ID answers it — when TRD shows the caller the order, which STL's data
// scope does not decide — through TRD's sight lookup and, without it, through the orders' facts alike. A result of an
// order the caller does not read is never listed, filtered or not, and a page is filled past it. An entry holds the
// result's state and version, its last review and its last closing as order_result.get shows them. Each filter
// narrows; the cursor pages to the end; TRD refusing the caller lists nothing and a TRD that cannot be asked fails the
// read; a refused query is audited; a caller without stl.read is refused before TRD is asked. An order with no result
// row is not listed, although its read by ID answers (open, version 0): the list holds the results STL stores.
func TestRdOrderResultListFollowsTheReadByID(t *testing.T) {
	w := newRdResultFixture(t)
	callers := append([]listCaller{{"treasury", w.treasury}, {"the east team", w.east}, {"the fin team", w.fin}, {"another company", w.outside},
		{"the credit officer", w.officer}}, otherCallers(w.world, "rr", []string{stlapi.PermissionRead})...)
	universe := []string{"order.sa", "order.sb", "order.sc"}
	for _, m := range []struct {
		name string
		stl  *stl.Module
	}{{"through TRD's sight", w.withSight}, {"through the orders' facts", w.resolve}} {
		t.Run(m.name, func(t *testing.T) {
			list := func(ctx context.Context, q stlapi.OrderResultListQuery) []string {
				t.Helper()
				return scListedIDs(t, ctx, m.stl.ListOrderResults, q, rdResultIDs)
			}
			all := func(ctx context.Context) []string { return list(ctx, stlapi.OrderResultListQuery{}) }
			sameSight(t, "order result", callers, universe, all, func(ctx context.Context, id string) error {
				_, err := m.stl.GetOrderResult(ctx, id)
				return err
			})
			scExpectLists(t, "order results", callers, all, map[string][]string{
				"treasury": {"order.sa", "order.sc", "order.sb"}, "the east team": {"order.sa", "order.sb"}, "the fin team": {"order.sa", "order.sc"},
				"the credit officer": {"order.sa"}, "another company": {}, "another tenant": {},
			})
			// Filtered, a page of one is filled past what the caller does not read.
			for _, c := range []struct {
				ctx  context.Context
				q    stlapi.OrderResultListQuery
				want []string
			}{
				{w.treasury, stlapi.OrderResultListQuery{Status: stlapi.ResultOpen}, []string{"order.sa", "order.sb"}},
				{w.treasury, stlapi.OrderResultListQuery{Status: stlapi.ResultReviewed}, []string{"order.sc"}},
				{w.treasury, stlapi.OrderResultListQuery{Status: stlapi.ResultSettled}, []string{}},
				{w.treasury, stlapi.OrderResultListQuery{OrderID: "order.sb"}, []string{"order.sb"}},
				{w.treasury, stlapi.OrderResultListQuery{OrderID: "order.sd"}, []string{}},
				{w.treasury, stlapi.OrderResultListQuery{Search: "S"}, []string{"order.sa", "order.sc", "order.sb"}},
				{w.treasury, stlapi.OrderResultListQuery{Search: "order_"}, []string{}},
				{w.east, stlapi.OrderResultListQuery{OrderID: "order.sc"}, []string{}},
				{w.east, stlapi.OrderResultListQuery{Status: stlapi.ResultReviewed}, []string{}},
				{w.fin, stlapi.OrderResultListQuery{Status: stlapi.ResultOpen, Limit: 1}, []string{"order.sa"}},
				{w.east, stlapi.OrderResultListQuery{Status: stlapi.ResultOpen}, []string{"order.sa", "order.sb"}},
			} {
				if got := list(c.ctx, c.q); !slices.Equal(got, c.want) {
					t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
				}
			}
			// Paging one at a time: the caller meets what it reads, each once, and no more pages.
			for _, c := range []struct {
				ctx  context.Context
				want []string
			}{{w.treasury, []string{"order.sa", "order.sc", "order.sb"}}, {w.east, []string{"order.sa", "order.sb"}}, {w.fin, []string{"order.sa", "order.sc"}}} {
				met := rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
					p, err := m.stl.ListOrderResults(c.ctx, stlapi.OrderResultListQuery{After: after, Limit: limit})
					return rdResultIDs(p), p.Next, err
				}, nil)
				if !slices.Equal(met, c.want) {
					t.Errorf("paging met %v, want %v", met, c.want)
				}
			}
		})
	}

	// An entry is the result as order_result.get shows it: state, version, the last review, the last closing with the
	// confirmed figures its snapshot holds (S-A's in CNY: 7,000.00 − 4,000.00 − 650.00 = 2,350.00).
	page, err := w.withSight.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{})
	w.must(err)
	for _, e := range page.OrderResults {
		v, err := w.withSight.GetOrderResult(w.treasury, e.OrderID)
		w.must(err)
		if e.Status != v.Status || e.Version != v.Version || e.CreatedAt.IsZero() || e.UpdatedAt.Before(e.CreatedAt) {
			t.Errorf("%s is listed %+v; the read by ID answers %s version %d", e.OrderID, e, v.Status, v.Version)
		}
		switch n := len(v.Reviews); {
		case n == 0 && e.LastReview != nil, n > 0 && (e.LastReview == nil || *e.LastReview != v.Reviews[n-1]):
			t.Errorf("%s: last review %+v; the read by ID shows %+v", e.OrderID, e.LastReview, v.Reviews)
		}
		n := len(v.Snapshots)
		if n == 0 {
			if e.LastClosing != nil {
				t.Errorf("%s: a last closing %+v without a snapshot", e.OrderID, e.LastClosing)
			}
			continue
		}
		s, f := v.Snapshots[n-1], v.Snapshots[n-1].Figures
		want := stlapi.ClosingSummary{Seq: s.Seq, OrderRevision: s.OrderRevision, Currency: f.Currency, MinorUnits: f.MinorUnits,
			NetSalesMinor: f.Confirmed.NetSalesMinor, CreditsMinor: f.Confirmed.CreditsMinor, PurchaseCostMinor: f.Confirmed.PurchaseCostMinor,
			DirectChargesMinor: f.Confirmed.DirectChargesMinor, ResultMinor: f.Confirmed.ResultMinor, Margin: f.Confirmed.Margin, Cancelled: f.Cancelled,
			Reason: s.Reason, ClosedBy: s.ClosedBy, ClosedAt: s.ClosedAt, Reopened: s.Reopened}
		if e.LastClosing == nil || *e.LastClosing != want {
			t.Errorf("%s: last closing %+v, want %+v", e.OrderID, e.LastClosing, want)
		}
	}
	byID := map[string]stlapi.OrderResultSummary{}
	for _, e := range page.OrderResults {
		byID[e.OrderID] = e
	}
	if e := byID["order.sa"]; e.Status != stlapi.ResultOpen || e.Version != 3 || e.LastReview == nil || e.LastReview.Seq != 1 || e.LastClosing == nil ||
		e.LastClosing.Seq != 1 || !e.LastClosing.Reopened || e.LastClosing.Currency != "CNY" || e.LastClosing.MinorUnits != 2 ||
		e.LastClosing.NetSalesMinor != "700000" || e.LastClosing.PurchaseCostMinor != "400000" || e.LastClosing.DirectChargesMinor != "65000" ||
		e.LastClosing.ResultMinor != "235000" || e.LastClosing.Margin != "33.57" || e.LastClosing.ClosedBy.ID != "treasury.1" ||
		e.LastClosing.Reason != "成本结算完成" {
		t.Errorf("order.sa is listed %+v %+v", e, e.LastClosing)
	}
	if e := byID["order.sc"]; e.Status != stlapi.ResultReviewed || e.Version != 1 || e.LastReview == nil || e.LastReview.ReviewedBy.ID != "treasury.1" ||
		e.LastClosing != nil {
		t.Errorf("order.sc is listed %+v", e)
	}
	if e := byID["order.sb"]; e.Status != stlapi.ResultOpen || e.Version != 0 || e.LastReview != nil || e.LastClosing != nil {
		t.Errorf("order.sb is listed %+v", e)
	}
	// The period bounds the last closing; a result never closed is left out by any period.
	closed := byID["order.sa"].LastClosing.ClosedAt
	for _, c := range []struct {
		q    stlapi.OrderResultListQuery
		want []string
	}{
		{stlapi.OrderResultListQuery{From: kernel.FormatTimestamp(closed)}, []string{"order.sa"}},
		{stlapi.OrderResultListQuery{Until: kernel.FormatTimestamp(closed)}, []string{}},
		{stlapi.OrderResultListQuery{Until: kernel.FormatTimestamp(closed.Add(time.Microsecond))}, []string{"order.sa"}},
		{stlapi.OrderResultListQuery{From: "0001-01-01T00:00:00Z"}, []string{"order.sa"}},
		{stlapi.OrderResultListQuery{OrderID: "order.sa", Status: stlapi.ResultOpen, From: kernel.FormatTimestamp(closed), Search: "sa"}, []string{"order.sa"}},
	} {
		if got := scListedIDs(t, w.treasury, w.withSight.ListOrderResults, c.q, rdResultIDs); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// The read by ID answers an order that has no result row; the list holds none for it.
	if v, err := w.withSight.GetOrderResult(w.treasury, "order.sd"); err != nil || v.Version != 0 || v.Status != stlapi.ResultOpen {
		t.Errorf("order.sd's result: %+v %v", v, err)
	}

	// Paging while a result not yet met changes: it moves to the front and is not met again in this pass.
	met := rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
		p, err := w.withSight.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{After: after, Limit: limit})
		return rdResultIDs(p), p.Next, err
	}, func() {
		_, err := w.review(w.treasury, "order.sb", 0)
		w.must(err)
	})
	if want := []string{"order.sa", "order.sc"}; !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v (order.sb was reviewed after the first page)", met, want)
	}
	if got := scListedIDs(t, w.treasury, w.withSight.ListOrderResults, stlapi.OrderResultListQuery{}, rdResultIDs); !slices.Equal(got,
		[]string{"order.sb", "order.sa", "order.sc"}) {
		t.Errorf("after the review the list is %v", got)
	}

	// TRD refusing the caller lists nothing; a TRD that cannot be asked fails the read; filtered or not.
	for _, q := range []stlapi.OrderResultListQuery{{}, {Status: stlapi.ResultOpen}} {
		if p, err := w.withSight.ListOrderResults(w.refused, q); err != nil || len(p.OrderResults) != 0 || p.Next != "" {
			t.Errorf("TRD refuses the caller: %+v %v", p, err)
		}
		if _, err := w.withSight.ListOrderResults(w.failing, q); err == nil || code(err) == kernel.CodeNotFound || code(err) == "OK" {
			t.Errorf("TRD cannot be asked: %v", err)
		}
	}
	// A caller without stl.read is refused before TRD is asked; refused queries are audited.
	asked := w.sight.asked
	_, err = w.withSight.ListOrderResults(w.none, stlapi.OrderResultListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	if w.sight.asked != asked {
		t.Errorf("TRD was asked about the rows of a caller without stl.read")
	}
	bad := []stlapi.OrderResultListQuery{{OrderID: "o/1"}, {Status: "closed"}, {From: "2026-12-01"}, {From: kernel.FormatTimestamp(closed),
		Until: kernel.FormatTimestamp(closed)}, {Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}}
	for _, q := range bad {
		if _, err := w.withSight.ListOrderResults(w.treasury, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	trail, err := w.withSight.Audit(w.east)
	w.must(err)
	refused, read, denied := 0, 0, 0
	for _, e := range trail {
		switch {
		case e.Command == stlapi.CommandListOrderResults && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == stlapi.CommandListOrderResults && e.Code == kernel.CodePermissionDenied:
			denied++
		case e.Command == stlapi.CommandListOrderResults && e.Outcome == "read":
			read++
		}
	}
	if refused != len(bad) || read == 0 || denied != 1 {
		t.Errorf("the audit trail holds %d refused, %d denied and %d answered order_result.list, want %d refused and 1 denied", refused, denied, read,
			len(bad))
	}
}
