package quote

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Design 5.3 (ADR-BR-EXT-007): the caps and floors of a delivery tolerance. A whole quantity follows
// the design's floor and ceil; a quantity that is not whole still ships in full under a ratio of 0.
func TestDeliveryToleranceCapsAndFloors(t *testing.T) {
	d := kernel.MustDecimal
	for _, c := range []struct{ ordered, ratio, cap, floor string }{
		{"120", "0.03", "123", "117"}, // 123.6 → 123; 116.4 → 117
		{"120", "0.05", "126", "114"},
		{"100", "0.03", "103", "97"},
		{"33", "0.05", "34", "32"}, // 34.65 → 34; 31.35 → 32
		{"1", "0.2", "1", "1"},     // 1.2 → 1; 0.8 → 1
		{"120", "0", "120", "120"},
		{"10.5", "0", "10.5", "10.5"}, // never below or above the ordered quantity itself
		{"10.5", "0.05", "11", "10"},  // 11.025 → 11; 9.975 → 10
	} {
		if got := OverCap(d(c.ordered), d(c.ratio)).String(); got != c.cap {
			t.Errorf("OverCap(%s, %s) = %s, want %s", c.ordered, c.ratio, got, c.cap)
		}
		if got := ShortFloor(d(c.ordered), d(c.ratio)).String(); got != c.floor {
			t.Errorf("ShortFloor(%s, %s) = %s, want %s", c.ordered, c.ratio, got, c.floor)
		}
	}
}

// Design 5.3: each ratio has at most 8 decimals and is at most 0.20; a tolerance of zeros is none.
func TestDeliveryToleranceRatios(t *testing.T) {
	got, err := NormalizeTolerance(&DeliveryTolerance{ShortPct: "0.0300", OverPct: "0.03", PerLineShortPct: "0.05000000", PerLineOverPct: "0.2"}, "/t")
	if err != nil || *got != (DeliveryTolerance{ShortPct: "0.03", OverPct: "0.03", PerLineShortPct: "0.05", PerLineOverPct: "0.2"}) {
		t.Fatalf("normalized %+v %v", got, err)
	}
	if got, err := NormalizeTolerance(&DeliveryTolerance{ShortPct: "0", OverPct: "0.00"}, "/t"); err != nil || got != nil {
		t.Fatalf("zeros are no tolerance: %+v %v", got, err)
	}
	if got, err := NormalizeTolerance(nil, "/t"); err != nil || got != nil {
		t.Fatalf("none: %+v %v", got, err)
	}
	for member, bad := range map[string]DeliveryTolerance{
		"short_pct":          {ShortPct: "0.21"},
		"over_pct":           {OverPct: "-0.01"},
		"per_line_short_pct": {PerLineShortPct: "0.000000001"}, // nine decimals
		"per_line_over_pct":  {PerLineOverPct: "5%"},
	} {
		_, err := NormalizeTolerance(&bad, "/t")
		rej, ok := kernel.AsRejection(err)
		if !ok || rej.Code != kernel.CodeSchemaInvalid || rej.Fields[0].Path != "/t/"+member {
			t.Errorf("%s: %v", member, err)
		}
	}
}

// ADR-BR-EXT-007 "it is in the business hash": a draft without a tolerance encodes as it did before
// the member existed, one with a tolerance carries it, and a draft checks its ratios.
func TestDeliveryToleranceIsPartOfTheDraft(t *testing.T) {
	plain := Data{ExpiresAt: "2027-01-01T00:00:00Z"}
	with := plain
	with.DeliveryTolerance = &DeliveryTolerance{ShortPct: "0.03", OverPct: "0.03", PerLineShortPct: "0.05", PerLineOverPct: "0.05"}
	tree, err := TreeOf(plain)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Canonical(tree)
	if err != nil || strings.Contains(string(doc), "delivery_tolerance") {
		t.Fatalf("a draft without a tolerance: %s %v", doc, err)
	}
	if plain.Hash() == with.Hash() {
		t.Fatal("the tolerance does not change the draft hash")
	}
	tree, _ = TreeOf(with)
	doc, _ = Canonical(tree)
	if !strings.Contains(string(doc), `"delivery_tolerance":{"over_pct":"0.03","per_line_over_pct":"0.05","per_line_short_pct":"0.05","short_pct":"0.03"}`) {
		t.Fatalf("a draft with a tolerance: %s", doc)
	}
	bad := Data{DeliveryTolerance: &DeliveryTolerance{OverPct: "0.3"}}
	rej, ok := kernel.AsRejection(CheckDraft(bad, nil))
	if !ok || rej.Code != kernel.CodeSchemaInvalid || rej.Fields[0].Path != "/args/data/delivery_tolerance/over_pct" {
		t.Fatalf("a ratio above 20 %%: %v", CheckDraft(bad, nil))
	}
}
