//go:build integration

package bootstrap_test

import "testing"

// ADR-BR-EXT-003 (apparel plugin design 5.1): a sales order and a shipment carry the document
// profile of the quote and of the order they come from, and their reads show it, as the RFQ's and
// the quote's do. Before WBS S7-03 unit C both stored the profile and showed it to nobody: over
// HTTP a person could not tell an apparel order or shipment from a generic one.
func TestOrderAndShipmentReadsShowTheDocumentProfile(t *testing.T) {
	w := newToleranceWorld(t, nil)
	generic := w.order
	rel, d := w.released("commitment.g", "10"), w.delivered("commitment.g", "10")
	_, err := w.prepare(w.merch, "shipment.g", "10", d, rel)
	w.must(err)
	apparel := w.apparelOrder("a", nil)
	_, err = w.shipmentOf("shipment.a", "10")
	w.must(err)
	for order, want := range map[string]string{generic.ObjectID: "generic", apparel.ObjectID: "apparel"} {
		if got := w.getOrder(order).DocumentProfile; got != want {
			t.Errorf("the read of %s shows the profile %q, want %s", order, got, want)
		}
	}
	for shipment, want := range map[string]string{"shipment.g": "generic", "shipment.a": "apparel"} {
		if got := w.shipment(shipment).DocumentProfile; got != want {
			t.Errorf("the read of %s shows the profile %q, want %s", shipment, got, want)
		}
	}
}
