package shipment

import (
	"math/big"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// apparel is inputs() as an apparel order of 1000 PCS under an over tolerance of 3 % in all and 5 %
// per line.
func apparel() Inputs {
	in := inputs()
	in.Order.DocumentProfile = ProfileApparel
	in.Order.Tolerance = Tolerance{Over: dec("0.03"), LineOver: dec("0.05")}
	r := in.Releases["rel.1"]
	r.Quantity = dec("2000")
	in.Releases["rel.1"] = r
	d := in.Deliveries[ref1]
	d.Verified, d.Line = dec("2000"), CommitmentLineTotals{Verified: dec("2000")}
	in.Deliveries[ref1] = d
	return in
}

func shipLine(q string) RequestLine {
	return RequestLine{ID: "S1", OrderLineID: "L1", Quantity: dec(q), Delivery: ref1, Version: 1, ReleaseID: "rel.1"}
}

// Design 5.3 (ADR-BR-EXT-007, APP-T13): an apparel shipment is prepared within the line's cap
// floor(1000 × 1.05) = 1050 and the order's cap floor(1000 × 1.03) = 1030, over what the order's
// confirmed shipments shipped; it binds the tolerance and the order's total. A generic shipment of
// the same order keeps FUL-INV-001, its code and its words, whatever tolerance the fact carries.
func TestPrepareJudgesAnApparelShipmentAgainstItsTolerance(t *testing.T) {
	s, err := Prepare(request(shipLine("1030")), apparel())
	if err != nil || !s.Apparel() || s.Tolerance.Over.String() != "0.03" || s.Tolerance.LineOver.String() != "0.05" || s.OrderTotal.String() != "1000" {
		t.Fatalf("1030 of 1000: %+v %v", s, err)
	}
	if _, err = Prepare(request(shipLine("1031")), apparel()); outcome(err) != "DELIVERY_TOLERANCE_EXCEEDED /args/lines" {
		t.Fatalf("1031 of 1000: %s", outcome(err))
	}
	if _, err = Prepare(request(shipLine("1051")), apparel()); outcome(err) != "DELIVERY_TOLERANCE_EXCEEDED /args/lines/0/quantity" {
		t.Fatalf("1051 of 1000: %s", outcome(err))
	}
	before := apparel()
	before.Consumed = Consumed{OrderLines: map[string]kernel.Decimal{"L1": dec("1000")}}
	if _, err = Prepare(request(shipLine("30")), before); err != nil {
		t.Fatalf("30 after 1000: %v", err)
	}
	if _, err = Prepare(request(shipLine("31")), before); outcome(err) != "DELIVERY_TOLERANCE_EXCEEDED /args/lines" {
		t.Fatalf("31 after 1000: %s", outcome(err))
	}
	zero := apparel()
	zero.Order.Tolerance = Tolerance{}
	if _, err = Prepare(request(shipLine("1001")), zero); outcome(err) != "DELIVERY_TOLERANCE_EXCEEDED /args/lines/0/quantity" {
		t.Fatalf("an apparel order without a tolerance: %s", outcome(err))
	}

	generic := apparel()
	generic.Order.DocumentProfile = "generic"
	g, err := Prepare(request(shipLine("1000")), generic)
	if err != nil || g.Apparel() || !g.Tolerance.IsZero() || g.OrderTotal.Sign() != 0 {
		t.Fatalf("a generic shipment binds a tolerance: %+v %v", g, err)
	}
	_, err = Prepare(request(shipLine("1001")), generic)
	rej, _ := kernel.AsRejection(err)
	if outcome(err) != "SHIPMENT_QUANTITY_EXCEEDED /args/lines/0/quantity" ||
		rej.Fields[0].Reason != "Order line L1 orders 1000; 0 shipped before and 1001 in this shipment exceed it" {
		t.Fatalf("1001 of a generic 1000: %v", err)
	}
}

// The confirmation judges the tolerance OrderGuard v1 answered: the one the shipment bound, the
// line's cap and the order's cap, over what was confirmed before (ADR-BR-EXT-007).
func TestConfirmationJudgesTheDeliveryTolerance(t *testing.T) {
	s, err := Prepare(request(shipLine("1030")), apparel())
	if err != nil {
		t.Fatal(err)
	}
	tol := Tolerance{Over: dec("0.03"), LineOver: dec("0.05")}
	if err = s.CheckDeliveryTolerance(nil, tol); err != nil {
		t.Fatalf("1030 of 1000: %v", err)
	}
	if err = s.CheckDeliveryTolerance(map[string]kernel.Decimal{"L1": dec("1")}, tol); outcome(err) != "DELIVERY_TOLERANCE_EXCEEDED /args/shipment_id" {
		t.Fatalf("one confirmed before: %s", outcome(err))
	}
	if err = s.CheckDeliveryTolerance(map[string]kernel.Decimal{"L1": dec("21")}, tol); outcome(err) != "DELIVERY_TOLERANCE_EXCEEDED /shipment/lines/0/quantity" {
		t.Fatalf("21 confirmed before: %s", outcome(err))
	}
	// Another line's confirmed shipments count against the order's cap.
	if err = s.CheckDeliveryTolerance(map[string]kernel.Decimal{"L2": dec("1")}, tol); outcome(err) != "DELIVERY_TOLERANCE_EXCEEDED /args/shipment_id" {
		t.Fatalf("another line confirmed before: %s", outcome(err))
	}
	if err = s.CheckDeliveryTolerance(nil, Tolerance{Over: dec("0.03"), LineOver: dec("0.1")}); outcome(err) != "REFERENCE_INVALID /args/shipment_id" {
		t.Fatalf("another tolerance than the one bound: %s", outcome(err))
	}
}

// ADR-BR-EXT-007: what a confirmation ships over is valued at the line's net and tax × over ÷
// ordered, each rounded HALF_UP once; credit is asked only when the shipment itself takes a line
// beyond its ordered quantity, and then for everything the order's lines have shipped over.
func TestOverShippedValuesTheExcess(t *testing.T) {
	s, err := Prepare(request(shipLine("1030")), apparel())
	if err != nil {
		t.Fatal(err)
	}
	prices := map[string]LineAmounts{"L1": {Ordered: dec("1000"), Net: big.NewInt(799999), Tax: big.NewInt(103999)}}
	excess, taken, err := s.OverShipped(nil, prices)
	// net 799999 × 30 ÷ 1000 = 23999.97 → 24000; tax 103999 × 30 ÷ 1000 = 3119.97 → 3120
	if err != nil || !taken || excess.String() != "27120" {
		t.Fatalf("30 over: %v %v %v", excess, taken, err)
	}
	exact, err := Prepare(request(shipLine("1000")), apparel())
	if err != nil {
		t.Fatal(err)
	}
	if excess, taken, err = exact.OverShipped(nil, prices); err != nil || taken || excess.Sign() != 0 {
		t.Fatalf("nothing over: %v %v %v", excess, taken, err)
	}
	// 990 confirmed before: this shipment's 20 take the line 10 over.
	part, err := Prepare(request(shipLine("20")), apparel())
	if err != nil {
		t.Fatal(err)
	}
	if excess, taken, err = part.OverShipped(map[string]kernel.Decimal{"L1": dec("990")}, prices); err != nil || !taken || excess.String() != "9040" {
		t.Fatalf("10 over after 990: %v %v %v", excess, taken, err) // 7999.99 → 8000; 1039.99 → 1040
	}
	// Another line already over counts in the excess once this shipment ships over too.
	both := map[string]LineAmounts{"L1": prices["L1"], "L2": {Ordered: dec("100"), Net: big.NewInt(10000), Tax: big.NewInt(0)}}
	if excess, taken, err = s.OverShipped(map[string]kernel.Decimal{"L2": dec("105")}, both); err != nil || !taken || excess.String() != "27620" {
		t.Fatalf("with L2 five over: %v %v %v", excess, taken, err)
	}
	if _, _, err = s.OverShipped(nil, nil); outcome(err) != "REFERENCE_INVALID /args/shipment_id" {
		t.Fatalf("an excess without a price: %s", outcome(err))
	}
}

// The cap formula (design 5.3): floor(ordered × (1 + ratio)), never below the ordered quantity.
func TestOverCap(t *testing.T) {
	for _, c := range [][3]string{{"120", "0.03", "123"}, {"120", "0.05", "126"}, {"33", "0.05", "34"}, {"120", "0", "120"}, {"10.5", "0", "10.5"},
		{"10.5", "0.05", "11"}} {
		if got := OverCap(dec(c[0]), dec(c[1])).String(); got != c[2] {
			t.Errorf("OverCap(%s, %s) = %s, want %s", c[0], c[1], got, c[2])
		}
	}
}
