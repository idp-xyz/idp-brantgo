package orderrev

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func ratios(order, line string) quote.Ratios {
	return quote.Ratios{Short: kernel.MustDecimal(order), Over: kernel.MustDecimal(order), LineShort: kernel.MustDecimal(line),
		LineOver: kernel.MustDecimal(line)}
}

// APP-T13 "−2.5 % completes within tolerance" (design 5.3, ADR-BR-EXT-007, TRD-INV-019) on the
// fixture's 24 + 36 + 12 + 48 = 120 PCS under total ±3 % and per line ±5 %: the order's short floor
// is ceil(120 × 0.97) = 117 and L4's ceil(48 × 0.95) = 46. 117 shipped with L4 at 46 closes; 116 is
// below the order's floor although every line is within its own; L4 at 45 is below the line's floor
// although the order's holds; one line's excess never makes up another line's shortfall; above a
// cap the order is amended first. Without a tolerance Close decides as before.
func TestAPPT13OrderClosesWithinItsDeliveryTolerance(t *testing.T) {
	r := revisionOne(t)
	tol := ratios("0.03", "0.05")
	for name, c := range map[string]struct {
		shipped []string
		want    string
	}{
		"117 of 120, L4 at 46":           {[]string{"L1", "24", "L2", "35", "L3", "12", "L4", "46"}, "OK"},
		"everything":                     {[]string{"L1", "24", "L2", "36", "L3", "12", "L4", "48"}, "OK"},
		"123 of 120 within every cap":    {[]string{"L1", "25", "L2", "37", "L3", "12", "L4", "49"}, "OK"},
		"116 of 120":                     {[]string{"L1", "24", "L2", "35", "L3", "12", "L4", "45"}, "ORDER_NOT_FULFILLED at /args/order_id"},
		"L4 at 45 with the order at 118": {[]string{"L1", "25", "L2", "36", "L3", "12", "L4", "45"}, "ORDER_NOT_FULFILLED at /args/order_id"},
		"L3 at 11 of 12":                 {[]string{"L1", "25", "L2", "37", "L3", "11", "L4", "48"}, "ORDER_NOT_FULFILLED at /args/order_id"},
		"L4 at 51 of 48":                 {[]string{"L1", "24", "L2", "36", "L3", "12", "L4", "51"}, "INVALID_STATE at /args/order_id"},
		"124 of 120":                     {[]string{"L1", "25", "L2", "37", "L3", "12", "L4", "50"}, "INVALID_STATE at /args/order_id"},
	} {
		e, err := CloseWithin(Active, r, shipped(c.shipped...), tol, Downstream{Source: "pur.downstream_commitments.v1"}, act(""))
		if code(err) != c.want {
			t.Errorf("%s: %s, want %s", name, code(err), c.want)
		}
		if err == nil && (e.Command != CommandClose || e.Status != Closed) {
			t.Errorf("%s: ending %+v", name, e)
		}
	}
	short := shipped("L1", "24", "L2", "35", "L3", "12", "L4", "46")
	if _, err := Close(Active, r, short, nil, act("")); code(err) != "ORDER_NOT_FULFILLED at /args/order_id" {
		t.Fatalf("without a tolerance 117 of 120 closes: %s", code(err))
	}
	if _, err := CloseWithin(Draft, r, short, tol, Downstream{}, act("")); code(err) != "ORDER_NOT_ACTIVE at /args/order_id" {
		t.Fatalf("a draft: %s", code(err))
	}
}

// TRD-INV-019 on a close within tolerance (ADR-BR-EXT-007): 117 of 120 gives up three pieces of L2
// and L4, a remainder, so what PUR lists against the order must be released or settled as for
// order.close_remainder — an issued commitment or goods allocated and not shipped refuse it
// (DOWNSTREAM_COMMITMENT_OPEN) — and the ending names the contract that answered. A close with
// nothing unshipped asks nothing of the downstream answer.
func TestCloseWithinToleranceSettlesTheRemainderDownstream(t *testing.T) {
	r := revisionOne(t)
	tol := ratios("0.03", "0.05")
	short := shipped("L1", "24", "L2", "35", "L3", "12", "L4", "46")
	issued := Downstream{Source: "pur.downstream_commitments.v1", Open: []Commitment{{Context: "PUR", Kind: KindPurchaseCommitment, ID: "commitment.1",
		State: "issued"}}}
	if _, err := CloseWithin(Active, r, short, tol, issued, act("")); code(err) != "DOWNSTREAM_COMMITMENT_OPEN at /args/order_id" {
		t.Fatalf("a remainder with an issued commitment: %s", code(err))
	}
	allocated := Downstream{Source: "pur.downstream_commitments.v1", Open: []Commitment{{Context: "PUR", Kind: KindDemandAllocation, ID: "L4",
		LineID: "L4", Quantity: "48"}}}
	if _, err := CloseWithin(Active, r, short, tol, allocated, act("")); code(err) != "DOWNSTREAM_COMMITMENT_OPEN at /args/order_id" {
		t.Fatalf("a remainder with 48 allocated and 46 shipped: %s", code(err))
	}
	settled := Downstream{Source: "pur.downstream_commitments.v1", Open: []Commitment{{Context: "PUR", Kind: KindPurchaseCommitment, ID: "commitment.1",
		State: StateFulfilled}, {Context: "PUR", Kind: KindDemandAllocation, ID: "L4", LineID: "L4", Quantity: "46"}}}
	e, err := CloseWithin(Active, r, short, tol, settled, act(""))
	if err != nil || !e.Remainder() || e.Downstream != "pur.downstream_commitments.v1" || e.Command != CommandClose {
		t.Fatalf("a settled remainder: %v %+v", err, e)
	}
	all := shipped("L1", "24", "L2", "36", "L3", "12", "L4", "48")
	e, err = CloseWithin(Active, r, all, tol, issued, act(""))
	if err != nil || e.Remainder() || e.Downstream != NotRequired {
		t.Fatalf("nothing unshipped: %v %+v", err, e)
	}
	over := shipped("L1", "25", "L2", "37", "L3", "12", "L4", "49")
	if e, err = CloseWithin(Active, r, over, tol, issued, act("")); err != nil || e.Remainder() || e.Downstream != NotRequired {
		t.Fatalf("shipped over: %v %+v", err, e)
	}
}

// ADR-BR-EXT-007: the over-shipment allowance of BRC-001's revision (four lines, net 192.00 +
// 288.00 + 96.00 + 384.00, no tax, credit portion 672.00) under a per-line over ratio of 5 % is
// 9.60 + 14.40 + 4.80 + 19.20 = 48.00, each line rounded HALF_UP on its own; no ratio allows nothing,
// and a plan without a credit portion has no allowance to reserve.
func TestOverShipmentAllowanceIsWhatTheLineCapsCanAdd(t *testing.T) {
	r := revisionOne(t)
	if got, err := OverShipmentAllowance(r, kernel.MustDecimal("0.05")); err != nil || got != "4800" {
		t.Fatalf("5 %% of the lines: %q %v", got, err)
	}
	if got, err := OverShipmentAllowance(r, kernel.MustDecimal("0.0333")); err != nil || got != "3197" {
		// 639.36 + 959.04 + 319.68 + 1278.72 → 639 + 959 + 320 + 1279
		t.Fatalf("3.33 %% of the lines, each rounded HALF_UP: %q %v", got, err)
	}
	if got, err := OverShipmentAllowance(r, kernel.Decimal{}); err != nil || got != "0" {
		t.Fatalf("no ratio: %q %v", got, err)
	}
	prepaid := *r
	prepaid.Amounts.Payments = []quote.Payment{{StageID: "P1", Percent: "100", Trigger: TriggerBeforeShipment, AmountMinor: "96000"}}
	if got, err := OverShipmentAllowance(&prepaid, kernel.MustDecimal("0.05")); err != nil || got != "0" {
		t.Fatalf("a prepaid plan: %q %v", got, err)
	}
}
