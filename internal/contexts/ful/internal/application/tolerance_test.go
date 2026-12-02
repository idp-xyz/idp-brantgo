package application

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// FUL's shipment rules compute the cap of a delivery tolerance themselves (a domain package imports
// only the kernel): the formula is TRD's published one (design 5.3, ADR-BR-EXT-007), on every
// vector.
func TestFULsCapIsTRDsCap(t *testing.T) {
	for _, ordered := range []string{"1", "12", "33", "100", "120", "999", "10.5", "0.5", "123456.789"} {
		for _, ratio := range []string{"0", "0.01", "0.03", "0.05", "0.0333", "0.2"} {
			q, r := kernel.MustDecimal(ordered), kernel.MustDecimal(ratio)
			if got, want := shipment.OverCap(q, r), trdapi.OverCap(q, r); !got.Equal(want) {
				t.Errorf("OverCap(%s, %s): FUL %s, TRD %s", ordered, ratio, got, want)
			}
		}
	}
}

// An order whose tolerance FUL cannot read is not intact for FUL: it is never prepared as an order
// without a tolerance (no silent zero).
func TestAnUnreadableToleranceLeavesTheOrderNotIntact(t *testing.T) {
	f := trdapi.ActiveOrderFact{Binding: trdapi.OrderBinding{OrderID: "order.1", OrderRevision: 1}, DocumentProfile: "apparel"}
	rev := &trdapi.OrderRevisionFact{}
	f.Terms.DeliveryTolerance = trdapi.DeliveryTolerance{OverPct: "0.03", PerLineOverPct: "0.05"}
	if o := orderFact(f, rev); o.Code != "" || o.Tolerance.Over.String() != "0.03" || o.Tolerance.LineOver.String() != "0.05" {
		t.Fatalf("a readable tolerance: %+v", o)
	}
	f.Terms.DeliveryTolerance.OverPct = "0.5"
	if o := orderFact(f, rev); o.Code != kernel.CodeReferenceInvalid || !o.Tolerance.IsZero() {
		t.Fatalf("an unreadable tolerance: %+v", o)
	}
}
