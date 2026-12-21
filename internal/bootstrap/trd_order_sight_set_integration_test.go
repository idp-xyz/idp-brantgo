//go:build integration

package bootstrap_test

import (
	"slices"
	"testing"
)

// OrderSightSetLookups (review of ui-reads-d): ReadableOrderSet holds an order exactly when ResolveOrderSnapshots —
// the lookup order_result.get asks — and ReadableOrders answer it, for the owner's company and team, another team, an
// own-scope actor, another company, a reader without pur.read, an AI and a system actor and another tenant. It is All
// for a company-scope caller and only then — every order of the caller's own company, so the order of company.A for
// none of another company or tenant — and otherwise names no order that does not exist.
func TestRdReadableOrderSetIsTheSightOfOrderSnapshotLookups(t *testing.T) {
	w := newGoodsFlow(t)
	order := w.order.ObjectID
	callers := append([]listCaller{{"the author", w.author}, {"the buyer", w.buyer}, {"the author's team", w.mate}, {"the buyer's team", w.buyMate},
		{"an own-scope actor", w.solo}, {"another company", w.outside}, {"a reader without pur.read", w.none}}, otherCallers(w.world, "rdo", goodsReaders)...)
	companyScope := map[string]bool{"the author": true, "the buyer": true, "another company": true, "a reader without pur.read": true,
		"a system actor": true, "another tenant": true}
	elsewhere := map[string]bool{"another company": true, "another tenant": true}
	readers := 0
	for _, c := range callers {
		set, err := w.c.TRD.ReadableOrderSet(c.ctx)
		w.must(err)
		snapshots, err := w.c.TRD.ResolveOrderSnapshots(c.ctx, []string{order, "order.none"})
		w.must(err)
		readable, err := w.c.TRD.ReadableOrders(c.ctx, []string{order})
		w.must(err)
		_, answered := snapshots[order]
		in := (set.All && !elsewhere[c.name]) || slices.Contains(set.OrderIDs, order)
		if in != answered || in != readable[order] {
			t.Errorf("%s: the set %+v holds the order %v; ResolveOrderSnapshots answers it %v, ReadableOrders %v", c.name, set, in, answered,
				readable[order])
		}
		if set.All != companyScope[c.name] || (set.All && set.OrderIDs != nil) || slices.Contains(set.OrderIDs, "order.none") {
			t.Errorf("%s: the set %+v", c.name, set)
		}
		if in {
			readers++
		}
	}
	if readers != 5 { // the author, the buyer, the author's team, the reader without pur.read and the system actor
		t.Errorf("%d callers' sets hold the order, want 5", readers)
	}
}
