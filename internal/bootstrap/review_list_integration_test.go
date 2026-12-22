//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The pages of the reviews an order change opens (owner 2026-12-22), across orders: PUR's allocation reviews
// (allocation_review.list) and FUL's shipment reviews (shipment_review.list), for the page 供需分配, the page 出运 and
// the workbench's queues.

// reviewLists is the FUL world with two orders whose changes opened the same four reviews in PUR and in FUL — a draft
// of 100 PCS and a prepared shipment of 100 PCS of each order's 120 were touched — in this order:
//
//	order.quote.1, the author's (team trade)   revision 2, amended to 90    superseded by the last
//	order.quote.2, gf.east's (team east)       revision 2, amended to 90    superseded by the next
//	order.quote.2                              revision 2, cancelled        settled by its owner / the merchandiser
//	order.quote.1                              revision 3, amended to 80    open
type reviewLists struct {
	*fulReview
	east, mate, eastMate, solo, outside, none context.Context
	one, two                                  string // the orders
}

func newReviewLists(t *testing.T) *reviewLists {
	t.Helper()
	w := newFulWorld(t)
	r := &reviewLists{fulReview: fulReviewOn(t, w, nil), one: w.order.ObjectID}
	r.east = w.provision(goodsGrant(w.world, "gf.east", "company", "east", goodsOwners))
	r.mate = w.provision(goodsGrant(w.world, "gf.mate", "team", "trade", goodsReaders))
	r.eastMate = w.provision(goodsGrant(w.world, "gf.eastmate", "team", "east", goodsReaders))
	r.solo = w.provision(goodsGrant(w.world, "gf.solo", "own", "trade", goodsReaders))
	other := goodsGrant(w.world, "gf.outside", "company", "", goodsReaders)
	other.Scope = w.scope("company.B")
	r.outside = w.provision(other)
	r.none = w.provision(goodsGrant(w.world, "gf.none", "company", "", []string{"trd.read"}))

	hold := func(ctx context.Context, order trdapi.OrderReceipt, n string) {
		t.Helper()
		_, err := w.c.PUR.PrepareDraft(ctx, purapi.PrepareDraft{IdempotencyKey: w.key(), DraftID: "draft." + n, OrderID: order.ObjectID,
			Lines: []purapi.DraftLine{purLine("100", purSource("offer.1"))}, SelectionReason: purReason})
		w.must(err)
		w.order = order
		_, err = w.prepare(w.merch, "shipment."+n, "100", w.delivered("commitment."+n, "120"), w.released("commitment."+n, "120"))
		w.must(err)
	}
	author, first := w.author, w.order
	hold(author, first, "1")
	w.author = r.east
	second := w.activeOrder("quote.2")
	r.two = second.ObjectID
	hold(r.east, second, "2")

	w.author, w.order = author, first
	r.amendedTo("amendment.1", "90")
	r.relayTRD()
	w.author, w.order = r.east, second
	r.amendedTo("amendment.2", "90")
	r.relayTRD()
	_, err := w.c.PUR.VoidDraft(r.east, purapi.VoidDraft{IdempotencyKey: w.key(), DraftID: "draft.2", ExpectedVersion: 1, Reason: "合成：订单将取消"})
	w.must(err)
	_, err = r.endCancel(r.two)
	w.must(err)
	r.relayTRD()
	w.author, w.order = author, first
	r.amendedTo("amendment.3", "80")
	r.relayTRD()

	// The reviews of the cancelled order are settled: PUR's, without items, by a reason; FUL's by the shipment's end.
	bought, err := w.c.PUR.GetAllocationReviews(r.east, r.two)
	w.must(err)
	_, err = w.c.PUR.SettleAllocationReview(r.east, purapi.SettleAllocationReview{IdempotencyKey: w.key(), ReviewID: bought[1].ReviewID, ExpectedVersion: 1,
		Reason: "合成：订单已取消，草稿已作废"})
	w.must(err)
	r.cancelled("shipment.2", 1)
	shipped, err := w.ful.ListShipmentReviews(w.merch, r.two)
	w.must(err)
	_, err = r.settle(w.merch, shipped.ShipmentReviews[1].ReviewID, 1, disposal(1, fulapi.DispositionShipmentCancelled, "", "合成：订单已取消"))
	w.must(err)
	r.author = w.provision(goodsGrant(w.world, "editor", "company", "trade", append(slices.Clone(allPermissions), fulapi.PermissionRead)))
	return r
}

// callers are the fixture's callers, and an AI actor, a system actor and another tenant.
func (r *reviewLists) callers() []listCaller {
	return append([]listCaller{{"the author", r.author}, {"east", r.east}, {"the merchandiser", r.merch}, {"the author's team", r.mate},
		{"east's team", r.eastMate}, {"an own-scope actor", r.solo}, {"another company", r.outside}}, otherCallers(r.world, "rl", goodsReaders)...)
}

// sights is who lists which reviews, by the names of named, most recently opened first.
var sights = map[string][]string{
	"the author":                   {"1/3 order_amended open", "2/2 order_cancelled settled", "2/2 order_amended superseded", "1/2 order_amended superseded"},
	"east":                         {"1/3 order_amended open", "2/2 order_cancelled settled", "2/2 order_amended superseded", "1/2 order_amended superseded"},
	"the merchandiser":             {"1/3 order_amended open", "2/2 order_cancelled settled", "2/2 order_amended superseded", "1/2 order_amended superseded"},
	"a system actor":               {"1/3 order_amended open", "2/2 order_cancelled settled", "2/2 order_amended superseded", "1/2 order_amended superseded"},
	"the author's team":            {"1/3 order_amended open", "1/2 order_amended superseded"},
	"east's team":                  {"2/2 order_cancelled settled", "2/2 order_amended superseded"},
	"an AI actor of the east team": {"2/2 order_cancelled settled", "2/2 order_amended superseded"},
	"an own-scope actor":           {}, "another company": {}, "another tenant": {},
}

// named is a review as sights names it: the number of its order's quote, the order revision, the cause and the state.
func named(order string, revision int64, cause, status string) string {
	return fmt.Sprintf("%s/%d %s %s", strings.TrimPrefix(order, "order.quote."), revision, cause, status)
}

// orderSight is TRD's readable order set as the test decides it: answer is what the question returns — a kernel
// rejection for a TRD that refuses the caller, any other error for a TRD that cannot be asked. asked counts.
type orderSight struct {
	answer error
	asked  int
}

type purSight struct {
	pur.Orders
	*orderSight
}

func (s purSight) ReadableOrderSet(context.Context) (pur.OrderSet, error) {
	s.asked++
	return pur.OrderSet{}, s.answer
}

type fulSight struct {
	ful.Orders
	*orderSight
}

func (s fulSight) ReadableOrderSet(context.Context) (trdapi.ReadableOrderSet, error) {
	s.asked++
	return trdapi.ReadableOrderSet{}, s.answer
}

// reviewFilter is a query of either list.
type reviewFilter struct {
	Status, Cause, OrderID, After string
	Limit                         int
}

// reviewPage is what either list answers, for the rules both keep: every review's name and ID, and the cursor.
type reviewPage struct {
	names, ids []string
	next       string
}

// followsItsOrder holds either list to the rules the two share: list is the list, get its read by ID, withPort the list of a
// module on a steered port to TRD — nil for the port without the readable order set.
func (r *reviewLists) followsItsOrder(what string, list func(context.Context, reviewFilter) (reviewPage, error), get func(context.Context, string) error,
	withPort func(*orderSight) func(context.Context, reviewFilter) (reviewPage, error), audit func() ([]kernel.AuditEntry, error), command string) {
	t := r.t
	t.Helper()
	read := func(ctx context.Context, f reviewFilter) reviewPage {
		t.Helper()
		p, err := list(ctx, f)
		if err != nil {
			t.Fatalf("%s %+v: %v", what, f, err)
		}
		return p
	}
	callers := r.callers()
	universe := read(r.author, reviewFilter{}).ids
	sameSight(t, what, callers, universe, func(ctx context.Context) []string { return read(ctx, reviewFilter{}).ids }, get)
	scExpectLists(t, what, callers, func(ctx context.Context) []string { return append([]string{}, read(ctx, reviewFilter{}).names...) }, sights)

	// Each filter narrows; a filter never shows more than the caller sees.
	for _, c := range []struct {
		ctx  context.Context
		f    reviewFilter
		want []int // of the author's four, most recently opened first
	}{
		{r.author, reviewFilter{Status: "open"}, []int{0}}, {r.author, reviewFilter{Status: "settled"}, []int{1}},
		{r.author, reviewFilter{Status: "superseded"}, []int{2, 3}}, {r.author, reviewFilter{Cause: "order_amended"}, []int{0, 2, 3}},
		{r.author, reviewFilter{Cause: "order_cancelled"}, []int{1}}, {r.author, reviewFilter{Cause: "order_remainder_closed"}, nil},
		{r.author, reviewFilter{OrderID: r.one}, []int{0, 3}}, {r.author, reviewFilter{OrderID: r.two, Status: "superseded", Cause: "order_amended"}, []int{2}},
		{r.author, reviewFilter{OrderID: "order.none"}, nil}, {r.eastMate, reviewFilter{Status: "open"}, nil}, {r.eastMate, reviewFilter{OrderID: r.one}, nil},
		{r.mate, reviewFilter{Status: "superseded"}, []int{3}}, {r.outside, reviewFilter{OrderID: r.one}, nil},
	} {
		want := []string{}
		for _, i := range c.want {
			want = append(want, universe[i])
		}
		if got := read(c.ctx, c.f).ids; !slices.Equal(got, want) {
			t.Errorf("%s %+v lists %v, want %v", what, c.f, got, want)
		}
	}
	for _, ctx := range []context.Context{r.author, r.mate, r.eastMate} {
		want := read(ctx, reviewFilter{}).ids
		met := rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
			p, err := list(ctx, reviewFilter{After: after, Limit: limit})
			return p.ids, p.next, err
		}, nil)
		if !slices.Equal(met, want) {
			t.Errorf("%s: paging met %v, want %v", what, met, want)
		}
	}

	// TRD refusing the caller lists nothing; a TRD that cannot be asked, and a port that does not give the set, fail
	// the read. A caller without the permission, and a refused query, cost TRD no question; both are audited.
	port := &orderSight{answer: kernel.Reject(kernel.CodePermissionDenied, "/", "synthetic: TRD refuses the caller")}
	steered := withPort(port)
	if p, err := steered(r.author, reviewFilter{Status: "open"}); err != nil || len(p.ids) != 0 || p.next != "" || port.asked != 1 {
		t.Errorf("%s: TRD refuses the caller: %+v %v, asked %d times", what, p, err, port.asked)
	}
	port.answer = errors.New("synthetic: TRD cannot be asked")
	if p, err := steered(r.author, reviewFilter{}); !errors.Is(err, port.answer) || len(p.ids) != 0 {
		t.Errorf("%s: TRD cannot be asked: %+v %v", what, p, err)
	}
	if p, err := withPort(nil)(r.author, reviewFilter{}); err == nil || len(p.ids) != 0 {
		t.Errorf("%s: a port without the readable order set: %+v %v", what, p, err)
	}
	port.asked = 0
	if _, err := steered(r.none, reviewFilter{}); code(err) != kernel.CodePermissionDenied {
		t.Errorf("%s without the permission: %s", what, code(err))
	}
	bad := []reviewFilter{{Status: "closed"}, {Cause: "order_activated"}, {OrderID: "o/1"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}}
	for _, f := range bad {
		if _, err := steered(r.author, f); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%s %+v: %s", what, f, code(err))
		}
	}
	if port.asked != 0 {
		t.Errorf("%s: TRD was asked %d times about the orders of a refused caller or query", what, port.asked)
	}
	trail, err := audit()
	r.must(err)
	refused, answered := auditedList(trail, command)
	denied := slices.ContainsFunc(trail, func(e kernel.AuditEntry) bool {
		return e.Command == command && e.Actor.ID == "gf.none" && e.Code == kernel.CodePermissionDenied
	})
	if refused != len(bad) || answered == 0 || !denied {
		t.Errorf("%s: %d refused (want %d), %d answered, a denial %v in the audit trail", what, refused, len(bad), answered, denied)
	}
}

// Both lists follow their order (TRD's sight decides, as their reads by ID ask it), narrow, page, and say of a review
// what its read by ID shows: PUR's.
func TestAllocationReviewListFollowsTheReadByID(t *testing.T) {
	r := newReviewLists(t)
	listOf := func(m *pur.Module) func(context.Context, reviewFilter) (reviewPage, error) {
		return func(ctx context.Context, f reviewFilter) (reviewPage, error) {
			p, err := m.ListAllocationReviews(ctx, purapi.AllocationReviewListQuery(f))
			out := reviewPage{ids: []string{}, next: p.Next}
			for _, e := range p.AllocationReviews {
				out.ids, out.names = append(out.ids, e.ReviewID), append(out.names, named(e.OrderID, e.OrderRevision, e.Cause, e.Status))
			}
			return out, err
		}
	}
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	r.must(err)
	r.followsItsOrder("allocation reviews", listOf(r.c.PUR), func(ctx context.Context, id string) error {
		_, err := r.c.PUR.GetAllocationReview(ctx, id)
		return err
	}, func(port *orderSight) func(context.Context, reviewFilter) (reviewPage, error) {
		var orders pur.Orders = struct{ pur.Orders }{pur.TRDOrders(r.c.TRD)}
		if port != nil {
			orders = purSight{orders, port}
		}
		m, err := pur.New(db, pur.Upstream{Orders: orders, Supply: r.c.SUP, Snapshots: r.c.CST, Parties: r.c.PTY, Configs: r.c.POL, Numbers: r.c.POL,
			Skus: r.c.CAT, Sources: r.c.EVD})
		r.must(err)
		return listOf(m)
	}, func() ([]kernel.AuditEntry, error) { return r.c.PUR.Audit(r.author) }, purapi.CommandGetAllocationReviews)

	page, err := r.c.PUR.ListAllocationReviews(r.author, purapi.AllocationReviewListQuery{})
	r.must(err)
	for _, e := range page.AllocationReviews {
		v, err := r.c.PUR.GetAllocationReview(r.author, e.ReviewID)
		r.must(err)
		want := purapi.AllocationReviewSummary{ReviewID: v.ReviewID, OrderID: v.OrderID, OrderRevision: v.OrderRevision, Cause: v.Cause, Status: v.Status,
			RowVersion: v.RowVersion, ResponsibleRole: v.ResponsibleRole, ItemCount: int64(len(v.Items)), OpenedAt: v.OpenedAt, SettledBy: orNone(v.SettledBy),
			SettledAt: v.SettledAt, SupersededBy: v.SupersededBy, SupersededAt: v.SupersededAt}
		if !reflect.DeepEqual(e, want) {
			t.Errorf("listed\n%+v\nthe read by ID shows\n%+v", e, want)
		}
	}
	const route = "/api/brant/v1/pur/allocation_reviews"
	listsAnswer(t, documentProbe(t, r.platform, r.tenant, "editor"), map[string][]string{route: {"", "?limit=1",
		"?status=open&cause=order_amended&order_id=" + r.one, "?status=open&order_id=" + r.two}})
	unseenLists(t, documentProbe(t, r.platform, r.tenant, "gf.solo"), route, "allocation_reviews")
}

// …and FUL's.
func TestShipmentReviewListFollowsTheReadByID(t *testing.T) {
	r := newReviewLists(t)
	listOf := func(m *ful.Module) func(context.Context, reviewFilter) (reviewPage, error) {
		return func(ctx context.Context, f reviewFilter) (reviewPage, error) {
			p, err := m.ListReviews(ctx, fulapi.ShipmentReviewListQuery(f))
			out := reviewPage{ids: []string{}, next: p.Next}
			for _, e := range p.ShipmentReviews {
				out.ids, out.names = append(out.ids, e.ReviewID), append(out.names, named(e.OrderID, e.OrderRevision, e.Cause, e.Status))
			}
			return out, err
		}
	}
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	r.must(err)
	r.followsItsOrder("shipment reviews", listOf(r.c.FUL), func(ctx context.Context, id string) error {
		_, err := r.c.FUL.GetShipmentReview(ctx, id)
		return err
	}, func(port *orderSight) func(context.Context, reviewFilter) (reviewPage, error) {
		var orders ful.Orders = struct{ ful.Orders }{ful.TRDOrders(r.c.TRD)}
		if port != nil {
			orders = fulSight{orders, port}
		}
		m, err := ful.New(db, ful.Upstream{Orders: orders, Releases: ful.QLTReleases(r.qlt), Deliveries: r.deliveries, Screening: ful.PTYScreening(),
			Sources: r.c.EVD, Compliance: ful.CNXCompliance(), Payments: ful.STLPayments(),
			Documents: ful.DocumentPorts(r.c.POL, r.c.PTY, r.c.TRD).WithCertificates(r.c.CNX), Costs: r.c.CST})
		r.must(err)
		return listOf(m)
	}, func() ([]kernel.AuditEntry, error) { return r.c.FUL.Audit(r.east) }, fulapi.CommandListShipmentReviews)

	page, err := r.c.FUL.ListReviews(r.author, fulapi.ShipmentReviewListQuery{})
	r.must(err)
	for _, e := range page.ShipmentReviews {
		v, err := r.c.FUL.GetShipmentReview(r.author, e.ReviewID)
		r.must(err)
		want := fulapi.ShipmentReviewSummary{ReviewID: v.ReviewID, OrderID: v.OrderID, OrderRevision: v.OrderRevision, Cause: v.Cause, Status: v.Status,
			RowVersion: v.RowVersion, ResponsibleRole: v.ResponsibleRole, ItemCount: int64(len(v.Items)), OpenedAt: v.OpenedAt, SettledBy: orNone(v.SettledBy),
			SettledAt: v.SettledAt, SupersededBy: v.SupersededBy, SupersededAt: v.SupersededAt}
		if !reflect.DeepEqual(e, want) {
			t.Errorf("listed\n%+v\nthe read by ID shows\n%+v", e, want)
		}
	}
	const route = "/api/brant/v1/ful/shipment_reviews"
	listsAnswer(t, documentProbe(t, r.platform, r.tenant, "gf.east"), map[string][]string{route: {"", "?limit=1",
		"?status=open&cause=order_amended&order_id=" + r.one, "?status=open&order_id=" + r.two}})
	unseenLists(t, documentProbe(t, r.platform, r.tenant, "gf.solo"), route, "shipment_reviews")
}

// orNone is actor as a list writes it: absent when nobody.
func orNone(actor kernel.ActorRef) *kernel.ActorRef {
	if actor == (kernel.ActorRef{}) {
		return nil
	}
	return &actor
}

// unseenLists fails unless the caller of p, who reads no order, is answered an empty last page by route.
func unseenLists(t *testing.T, p *schemaProbe, route, member string) {
	t.Helper()
	if out := p.get(route, route); out[member] != nil && len(out[member].([]any)) != 0 || out["next"] != nil {
		t.Errorf("GET %s for a caller who reads no order: %v", route, out)
	}
}
