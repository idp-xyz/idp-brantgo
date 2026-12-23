//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"fmt"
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
// to the actors of company.A in the world's tenant that seen names for it ("*": all of them) and to the actors of all,
// who read every order; with what the world's stand-in says of it (an order it does not hold is shown to nobody).
// ReadableOrderSet answers the same sight as a set (TRD's OrderSightSetLookups): All for the actors of all, otherwise
// the orders shown. TRD refuses every order to the actor refuse (a rejection) and cannot be asked for the actor fail.
// asked counts the questions.
type rdSightOrders struct {
	inner        *creditOrders
	tenant       string
	seen         map[string][]string
	all          map[string]bool
	refuse, fail string
	mu           sync.Mutex
	asked        int
}

// caller returns the actor of ctx, whether it is of the world's company.A, and the refusal or failure TRD answers it.
func (o *rdSightOrders) caller(ctx context.Context) (string, bool, error) {
	o.mu.Lock()
	o.asked++
	o.mu.Unlock()
	p, err := identity.FromContext(ctx)
	if err != nil {
		return "", false, err
	}
	switch p.Actor.ID {
	case o.refuse:
		return "", false, kernel.Reject(kernel.CodePermissionDenied, "/order_ids", "TRD refuses the caller")
	case o.fail:
		return "", false, errors.New("TRD cannot be asked")
	}
	return p.Actor.ID, string(p.Scope.Tenant) == o.tenant && p.Scope.Company == "company.A", nil
}

func (o *rdSightOrders) shows(actor, id string) bool {
	who := o.seen[id]
	return o.all[actor] || slices.Contains(who, "*") || slices.Contains(who, actor)
}

func (o *rdSightOrders) ResolveOrders(ctx context.Context, ids []string) (map[string]stl.Order, error) {
	actor, ours, err := o.caller(ctx)
	if err != nil {
		return nil, err
	}
	all, err := o.inner.ResolveOrders(ctx, ids)
	for id := range all {
		if !ours || !o.shows(actor, id) {
			delete(all, id)
		}
	}
	return all, err
}

func (o *rdSightOrders) ReadableOrderSet(ctx context.Context) (stl.OrderSet, error) {
	actor, ours, err := o.caller(ctx)
	if err != nil || !ours {
		return stl.OrderSet{}, err
	}
	if o.all[actor] {
		return stl.OrderSet{All: true}, nil
	}
	o.inner.mu.Lock()
	defer o.inner.mu.Unlock()
	set := stl.OrderSet{OrderIDs: []string{}}
	for id := range o.inner.orders {
		if o.shows(actor, id) {
			set.OrderIDs = append(set.OrderIDs, id)
		}
	}
	slices.Sort(set.OrderIDs)
	return set, nil
}

// rdResolveOnly is the same stand-in without the readable order set: the list does not answer through it.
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
// order to everyone); the reads through sight — STL on rdSightOrders, which shows every order to treasury.1, order.sa
// and order.sd to everyone of company.A, order.sb to rr.east and order.sc to rr.fin — and through resolving, the same
// without the readable order set.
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
	w.sight = &rdSightOrders{inner: w.orders, tenant: w.tenant, refuse: "rr.refused", fail: "rr.failing", all: map[string]bool{"treasury.1": true},
		seen: map[string][]string{"order.sa": {"*"}, "order.sd": {"*"}, "order.sb": {"rr.east"}, "order.sc": {"rr.fin"}}}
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

// rdMust fails t (a subtest's own) when err is not nil.
func rdMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// order_result.list (GET /stl/order_results; owner 2026-12-21, ui-reads-d) follows order_result.get: a result is
// listed to a caller exactly when its read by ID answers it — when TRD shows the caller the order, which STL's data
// scope does not decide. TRD's sight is asked as the set of orders the caller reads, before the list's query, which
// holds only their results. An entry holds the result's state and version, when it was last reviewed, closed or
// reopened, its last review and its last closing as order_result.get shows them. Each filter narrows; the cursor pages
// to the end; TRD refusing the caller lists nothing and a TRD that cannot be asked fails the read, and so does a port
// without the set (it never falls back to reading rows and judging them after); a refused query is audited; a caller
// without stl.read is refused before TRD is asked. An order with no result row is not listed, although its read by ID
// answers (open, version 0): the list holds the results STL stores.
func TestRdOrderResultListFollowsTheReadByID(t *testing.T) {
	w := newRdResultFixture(t)
	callers := append([]listCaller{{"treasury", w.treasury}, {"the east team", w.east}, {"the fin team", w.fin}, {"another company", w.outside},
		{"the credit officer", w.officer}}, otherCallers(w.world, "rr", []string{stlapi.PermissionRead})...)
	universe := []string{"order.sa", "order.sb", "order.sc"}
	list := func(ctx context.Context, q stlapi.OrderResultListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.withSight.ListOrderResults, q, rdResultIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, stlapi.OrderResultListQuery{}) }
	sameSight(t, "order result", callers, universe, all, func(ctx context.Context, id string) error {
		_, err := w.withSight.GetOrderResult(ctx, id)
		return err
	})
	// Reviewed, closed or reopened most recently first; a result never reviewed (order.sb, version 0) last.
	scExpectLists(t, "order results", callers, all, map[string][]string{
		"treasury": {"order.sa", "order.sc", "order.sb"}, "the east team": {"order.sa", "order.sb"}, "the fin team": {"order.sa", "order.sc"},
		"the credit officer": {"order.sa"}, "another company": {}, "another tenant": {},
	})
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
		{w.treasury, stlapi.OrderResultListQuery{CustomerID: "customer.1", Status: stlapi.ResultOpen}, []string{"order.sa", "order.sb"}},
		{w.treasury, stlapi.OrderResultListQuery{CustomerID: "customer.2"}, []string{}},
		{w.east, stlapi.OrderResultListQuery{CustomerID: "customer.1"}, []string{"order.sa", "order.sb"}},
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
	for _, c := range []struct {
		ctx  context.Context
		want []string
	}{{w.treasury, []string{"order.sa", "order.sc", "order.sb"}}, {w.east, []string{"order.sa", "order.sb"}}, {w.fin, []string{"order.sa", "order.sc"}}} {
		met := rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
			p, err := w.withSight.ListOrderResults(c.ctx, stlapi.OrderResultListQuery{After: after, Limit: limit})
			return rdResultIDs(p), p.Next, err
		}, nil)
		if !slices.Equal(met, c.want) {
			t.Errorf("paging met %v, want %v", met, c.want)
		}
	}

	// An entry is the result as order_result.get shows it: state, version, when it was last reviewed, closed or
	// reopened, the last review, the last closing with the confirmed figures its snapshot holds (S-A's in CNY:
	// 7,000.00 − 4,000.00 − 650.00 = 2,350.00).
	page, err := w.withSight.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{})
	w.must(err)
	for _, e := range page.OrderResults {
		v, err := w.withSight.GetOrderResult(w.treasury, e.OrderID)
		w.must(err)
		shown := time.Time{} // the last instant order_result.get shows of the result
		for _, r := range v.Reviews {
			shown = rdLater(shown, r.ReviewedAt)
		}
		for _, s := range v.Snapshots {
			shown = rdLater(shown, s.ClosedAt)
		}
		for _, r := range v.Reopenings {
			shown = rdLater(shown, r.ReopenedAt)
		}
		if e.CustomerID != "customer.1" || e.Status != v.Status || e.Version != v.Version || !e.UpdatedAt.Equal(shown) {
			t.Errorf("%s is listed %+v; the read by ID answers %s version %d, last shown at %v", e.OrderID, e, v.Status, v.Version, shown)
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
		e.LastClosing != nil || !e.UpdatedAt.Equal(e.LastReview.ReviewedAt) {
		t.Errorf("order.sc is listed %+v", e)
	}
	// Made by a charge: the instant it was made is not shown (its reader need not see the charge).
	if e := byID["order.sb"]; e.Status != stlapi.ResultOpen || e.Version != 0 || e.LastReview != nil || e.LastClosing != nil || !e.UpdatedAt.IsZero() {
		t.Errorf("order.sb is listed %+v", e)
	}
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
		if got := list(w.treasury, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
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
	if got := all(w.treasury); !slices.Equal(got, []string{"order.sb", "order.sa", "order.sc"}) {
		t.Errorf("after the review the list is %v", got)
	}

	// TRD refusing the caller lists nothing; a TRD that cannot be asked fails the read; so does a port without the
	// readable order set — filtered or not, and without reading a row.
	for _, q := range []stlapi.OrderResultListQuery{{}, {Status: stlapi.ResultOpen}} {
		if p, err := w.withSight.ListOrderResults(w.refused, q); err != nil || len(p.OrderResults) != 0 || p.Next != "" {
			t.Errorf("TRD refuses the caller: %+v %v", p, err)
		}
		if _, err := w.withSight.ListOrderResults(w.failing, q); err == nil || code(err) == kernel.CodeNotFound {
			t.Errorf("TRD cannot be asked: %v", err)
		}
		if p, err := w.resolve.ListOrderResults(w.treasury, q); err == nil || len(p.OrderResults) != 0 {
			t.Errorf("a port without the readable order set: %+v %v", p, err)
		}
	}
	// A caller without stl.read is refused before TRD is asked; refused queries are audited.
	asked := w.sight.asked
	_, err = w.withSight.ListOrderResults(w.none, stlapi.OrderResultListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	if w.sight.asked != asked {
		t.Errorf("TRD was asked about the orders of a caller without stl.read")
	}
	bad := []stlapi.OrderResultListQuery{{OrderID: "o/1"}, {CustomerID: "c 1"}, {Status: "closed"}, {From: "2026-12-01"}, {From: kernel.FormatTimestamp(closed),
		Until: kernel.FormatTimestamp(closed)}, {Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}}
	for _, q := range bad {
		if _, err := w.withSight.ListOrderResults(w.treasury, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	if w.sight.asked != asked {
		t.Errorf("TRD was asked about the orders of a refused query")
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

func rdLater(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Review of ui-reads-d (finding 1): more than listquery.ScanRows results of orders a reader does not read, all of them
// changed more recently than the results it reads. A team or own reader pages one at a time to its own older results;
// every page holds an entry, and every cursor names a result the reader reads (its read by ID answers it) — none of
// the others is ever named, and no page tells how many there are. A company reader lists them all.
func TestRdOrderResultCursorsNameOnlyResultsTheCallerReads(t *testing.T) {
	w := newRdResultFixture(t)
	const hidden = 1010
	ids := make([]string, 0, hidden)
	for i := range hidden {
		id := fmt.Sprintf("order.hidden%04d", i)
		ids = append(ids, id)
		w.orders.put(stl.Order{Binding: stl.OrderBinding{OrderID: id, OrderRevision: 1, OrderHash: orderHashOf(id, 1)}, Status: stl.OrderActive,
			CustomerID: "customer.1", Currency: stl.CurrencyRef{ID: w.usd.ConfigID, Revision: w.usd.Revision}})
	}
	// Reviewed results, written by the migrator with the guards lifted (a review of each would be a thousand commands):
	// each changed after every result of the fixture.
	stlTampered(w.world, "brant_stl.order_result", `INSERT INTO brant_stl.order_result (tenant_id, company_id, order_id, status, version,
		owner_actor_id, created_at, updated_at) SELECT current_setting('app.tenant_id'), 'company.A', 'order.hidden' || lpad(g::text, 4, '0'),
		'reviewed', 1, 'officer.1', now() + interval '1 hour', now() + interval '1 hour' + g * interval '1 microsecond'
		FROM generate_series(0, `+fmt.Sprint(hidden-1)+`) g`)
	for _, c := range []struct {
		name string
		ctx  context.Context
		want []string
	}{
		{"the credit officer", w.officer, []string{"order.sa"}},
		{"the east team", w.east, []string{"order.sa", "order.sb"}},
		{"the fin team", w.fin, []string{"order.sa", "order.sc"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var met []string
			after := ""
			for n := 0; ; n++ {
				p, err := w.withSight.ListOrderResults(c.ctx, stlapi.OrderResultListQuery{After: after, Limit: 1})
				rdMust(t, err)
				if len(p.OrderResults) != 1 {
					t.Fatalf("page %d after %q holds %d entries, next %q", n, after, len(p.OrderResults), p.Next)
				}
				met = append(met, p.OrderResults[0].OrderID)
				if p.Next == "" {
					break
				}
				cursor, err := kernel.ParseListCursor(p.Next)
				rdMust(t, err)
				if _, err := w.withSight.GetOrderResult(c.ctx, cursor.ID); err != nil || cursor.ID != p.OrderResults[0].OrderID {
					t.Fatalf("page %d's cursor names %s (%v), not the entry %s", n, cursor.ID, err, p.OrderResults[0].OrderID)
				}
				after = p.Next
			}
			if !slices.Equal(met, c.want) {
				t.Errorf("met %v, want %v", met, c.want)
			}
		})
	}
	// TRD shows the company reader every order: the hidden results come first.
	page, err := w.withSight.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{Limit: 3})
	w.must(err)
	if got := rdResultIDs(page); !slices.Equal(got, []string{ids[hidden-1], ids[hidden-2], ids[hidden-3]}) || page.Next == "" {
		t.Errorf("treasury's first page %v, next %q", got, page.Next)
	}
}

// Review of ui-reads-d (re-review of 627c261): a result never reviewed (version 0, made by a charge of its order) is
// listed at the Unix epoch, not at the instant its row was made — that instant is the charge's, which its reader need
// not see. Two more are made after every review of the fixture, order.v0b before order.v0a (the reverse of their ID
// order): they come after the reviewed results, in ID descending order with order.sb (order.v0b, order.v0a,
// order.sb), whatever order they were made in; a page that ends on one of them has a cursor at the epoch, and a page
// that ends on a reviewed one a cursor at the instant the entry states (its last review, closing or reopening).
func TestRdOrderResultsNeverReviewedAreListedAtTheEpoch(t *testing.T) {
	w := newRdResultFixture(t)
	for _, id := range []string{"order.v0b", "order.v0a"} {
		o := w.activeOrder(id, "customer.1", w.usd, payStage("P1", "order_confirmed", "10000"))
		o.Analysis, o.NetMinor = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: "CNY", Rate: "7.0", CurrencyRevision: w.cny.Revision}, "10000"
		w.orders.put(o)
		_, err := w.record(w.officer, w.estimate("ch."+id, "OFFER-"+id, "100.00", orderTarget(id)))
		w.must(err)
	}
	want := []string{"order.sa", "order.sc", "order.v0b", "order.v0a", "order.sb"}
	if got := scListedIDs(t, w.treasury, w.withSight.ListOrderResults, stlapi.OrderResultListQuery{}, rdResultIDs); !slices.Equal(got, want) {
		t.Errorf("the results are listed %v, want %v", got, want)
	}
	met := rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
		p, err := w.withSight.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{After: after, Limit: limit})
		return rdResultIDs(p), p.Next, err
	}, nil)
	if !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v", met, want)
	}
	for limit, last := range map[int]string{1: "order.sa", 2: "order.sc", 3: "order.v0b", 4: "order.v0a"} {
		p, err := w.withSight.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{Limit: limit})
		w.must(err)
		c, err := kernel.ParseListCursor(p.Next)
		w.must(err)
		e := p.OrderResults[len(p.OrderResults)-1]
		at := e.UpdatedAt // the instant a reviewed result's entry states
		if e.Version == 0 {
			at = time.Unix(0, 0) // a result never reviewed states none
		}
		if e.OrderID != last || c.ID != last || !c.At.Equal(at) || (e.Version == 0) != e.UpdatedAt.IsZero() {
			t.Errorf("a page of %d ends on %s (version %d, updated at %v); its cursor is %s at %v, want %s at %v", limit, e.OrderID, e.Version,
				e.UpdatedAt, c.ID, c.At, last, at)
		}
	}
}
