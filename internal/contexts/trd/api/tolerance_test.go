package api

import (
	"encoding/json"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Design 5.3 (ADR-BR-EXT-007): what FUL computes its caps with, and TRD its floors.
func TestToleranceCapsAndFloors(t *testing.T) {
	d := kernel.MustDecimal
	for _, c := range []struct{ ordered, ratio, cap, floor string }{
		{"120", "0.03", "123", "117"}, {"120", "0.05", "126", "114"}, {"33", "0.05", "34", "32"}, {"120", "0", "120", "120"},
		{"10.5", "0", "10.5", "10.5"}, {"10.5", "0.05", "11", "10"},
	} {
		if got := OverCap(d(c.ordered), d(c.ratio)).String(); got != c.cap {
			t.Errorf("OverCap(%s, %s) = %s, want %s", c.ordered, c.ratio, got, c.cap)
		}
		if got := ShortFloor(d(c.ordered), d(c.ratio)).String(); got != c.floor {
			t.Errorf("ShortFloor(%s, %s) = %s, want %s", c.ordered, c.ratio, got, c.floor)
		}
	}
	r, ok := DeliveryTolerance{ShortPct: "0.03000000", OverPct: "0.03", PerLineOverPct: "0.05"}.Ratios()
	if !ok || r.Short.String() != "0.03" || r.Over.String() != "0.03" || !r.LineShort.IsZero() || r.LineOver.String() != "0.05" || r.IsZero() {
		t.Fatalf("ratios %+v %v", r, ok)
	}
	if !(DeliveryTolerance{}).IsZero() || !(DeliveryTolerance{OverPct: "0.00000000"}).IsZero() || (DeliveryTolerance{OverPct: "0.01"}).IsZero() {
		t.Fatal("IsZero")
	}
	if _, ok := (DeliveryTolerance{OverPct: "0.21"}).Ratios(); ok {
		t.Fatal("a ratio above 20 % is read")
	}
	if (DeliveryTolerance{OverPct: "x"}).IsZero() {
		t.Fatal("an unreadable tolerance counts as none")
	}
}

// quote.save_draft's contract (design 5.3): each ratio from 0 to 0.20 with at most 8 decimals; the
// member stays out of a request that does not state it, so the request hash of such a draft is what
// it was, and is recorded when it is stated.
func TestQuoteDataDeliveryTolerance(t *testing.T) {
	d := QuoteData{}
	plain, err := json.Marshal(d)
	if err != nil || strings.Contains(string(plain), "DeliveryTolerance") {
		t.Fatalf("a draft without a tolerance: %s %v", plain, err)
	}
	d.DeliveryTolerance = &DeliveryTolerance{ShortPct: "0.03", OverPct: "0.03", PerLineShortPct: "0.05", PerLineOverPct: "0.05"}
	stated, err := json.Marshal(d)
	if err != nil || !strings.Contains(string(stated), `"DeliveryTolerance":{"ShortPct":"0.03","OverPct":"0.03","PerLineShortPct":"0.05","PerLineOverPct":"0.05"}`) {
		t.Fatalf("a draft with a tolerance: %s %v", stated, err)
	}
	if err := d.conversionRules("/args/data"); err != nil {
		t.Fatal(err)
	}
	for member, bad := range map[string]DeliveryTolerance{
		"short_pct": {ShortPct: "0.20000001"}, "over_pct": {OverPct: "1"}, "per_line_short_pct": {PerLineShortPct: "-0.1"},
		"per_line_over_pct": {PerLineOverPct: "0.123456789"},
	} {
		d.DeliveryTolerance = &bad
		rej, ok := kernel.AsRejection(d.conversionRules("/args/data"))
		if !ok || rej.Code != kernel.CodeSchemaInvalid || rej.Fields[0].Path != "/args/data/delivery_tolerance/"+member {
			t.Errorf("%s: %v", member, d.conversionRules("/args/data"))
		}
	}
}
