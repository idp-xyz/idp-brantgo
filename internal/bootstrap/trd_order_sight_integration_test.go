//go:build integration

package bootstrap_test

import (
	"maps"
	"slices"
	"testing"

	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// OrderSightLookups (review of the list reads, 2026-12-16): ReadableOrders names exactly the orders
// ResolveActiveOrders answers — for the owner's company and team, another team, an own-scope actor,
// another company, an AI and a system actor and another tenant — and nothing for an order that does
// not exist; it refuses what ResolveActiveOrders refuses (too many IDs, a malformed one).
func TestReadableOrdersIsTheSightOfActiveOrderLookups(t *testing.T) {
	w := newGoodsFlow(t)
	ids := []string{w.order.ObjectID, "order.none"}
	callers := append([]listCaller{{"the author", w.author}, {"the buyer", w.buyer}, {"the author's team", w.mate}, {"the buyer's team", w.buyMate},
		{"an own-scope actor", w.solo}, {"another company", w.outside}, {"a reader without pur.read", w.none}}, otherCallers(w.world, "gfo", goodsReaders)...)
	readers := 0
	for _, c := range callers {
		facts, err := w.c.TRD.ResolveActiveOrders(c.ctx, ids)
		w.must(err)
		readable, err := w.c.TRD.ReadableOrders(c.ctx, ids)
		w.must(err)
		want := slices.Sorted(maps.Keys(facts))
		if got := slices.Sorted(maps.Keys(readable)); !slices.Equal(got, want) {
			t.Errorf("%s: ReadableOrders names %v, ResolveActiveOrders answers %v", c.name, got, want)
		}
		readers += len(readable)
	}
	if readers != 5 { // the author, the buyer, the author's team, the reader without pur.read and the system actor
		t.Errorf("%d callers read the order, want 5", readers)
	}
	if got, err := w.c.TRD.ReadableOrders(w.author, nil); err != nil || len(got) != 0 {
		t.Errorf("no IDs: %v %v", got, err)
	}
	_, err := w.c.TRD.ReadableOrders(w.author, []string{"has space"})
	w.want(err, kernel.CodeSchemaInvalid)
	_, err = w.c.TRD.ReadableOrders(w.author, make([]string, trdapi.MaxOrderRefs+1))
	w.want(err, kernel.CodeSchemaInvalid)
}
