package scenario

import (
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// WBS S7-03, design 4.2: an industry estimate joins the evaluation as components of its own, bound
// to the cost BOM revision it read; the purchases and charges are costed as before. Without an
// estimate the baseline is what it was.
func TestEvaluateAddsAnIndustryEstimate(t *testing.T) {
	base, err := Evaluate(fixture())
	ok(t, err)
	usd := kernel.MustCurrency("USD", 2)
	money := func(minor int64) kernel.Money {
		m, err := kernel.NewMoney(usd, minor)
		ok(t, err)
		return m
	}
	threshold := kernel.MustDecimal("300")
	estimated := func() Inputs {
		in := fixture()
		in.Data.CostBOM = &BOMRef{BomID: "bom.1", Revision: 1}
		in.Estimate = &Estimate{ProviderID: "industry.apparel", BOM: *in.Data.CostBOM, BOMHash: "h-bom", StyleID: "item.1", StyleRev: 1,
			Lines: []EstimateLine{{LineID: "L1", SkuID: "sku.1", ColorCode: "red", SizeCode: "M"}},
			Components: []EstimateComponent{
				{ID: "bom:T1", Kind: ComponentMaterial, SourceLineID: "T1", ObligationID: "bom:T1", MaterialCode: "trim.1", Usage: kernel.MustDecimal("6"),
					Unit: "M", RawAmount: kernel.MustDecimal("12"), Amount: money(1200),
					Shares: []EstimateShare{{LineID: "L1", Weight: kernel.MustDecimal("6"), Amount: money(1200)}}},
				{ID: "surcharge:dye:red", Kind: ComponentSurcharge, SourceLineID: "dye", ObligationID: "dye:red", MaterialCode: "trim.1", ColorCode: "red",
					Usage: kernel.MustDecimal("6"), Unit: "M", Threshold: &threshold, Allocation: "allocate_by_qty", RawAmount: kernel.MustDecimal("200"),
					Amount: money(20000), Shares: []EstimateShare{{LineID: "L1", Weight: kernel.MustDecimal("120"), Amount: money(20000)}}}}}
		return in
	}
	c, err := Evaluate(estimated())
	ok(t, err)
	r := c.Result
	if r.TotalMinor != "87200" || r.Lines[0].AmountMinor != "87200" || len(r.Components) != len(base.Result.Components)+2 ||
		r.VerificationStatus != Verified || r.ComparisonStatus != Comparable || c.InputHash == base.InputHash {
		t.Fatalf("result %s", c.ResultBytes)
	}
	i := slices.IndexFunc(r.Components, func(x Component) bool { return x.ComponentID == "bom:T1" })
	if i < 0 || r.Components[i].Kind != ComponentMaterial || r.Components[i].Source != (Ref{Kind: KindCostBOM, ID: "bom.1", Revision: 1}) ||
		r.Components[i].Quantity != "6" || r.Components[i].AmountMinor != "1200" || r.Components[i].Allocations[0].Basis != BasisUsage {
		t.Fatalf("material component %+v", r.Components)
	}
	if r.Estimate == nil || r.Estimate.ProviderID != "industry.apparel" || r.Estimate.BOMHash != "h-bom" || len(r.Estimate.Triggers) != 1 ||
		r.Estimate.Triggers[0].ColorCode != "red" || r.Estimate.Triggers[0].Usage != "6" || r.Estimate.Triggers[0].Threshold != "300" {
		t.Fatalf("estimate record %+v", r.Estimate)
	}
	if !slices.Contains(c.Input.Inputs, BoundInput{Context: FromCST, Kind: KindCostBOM, ID: "bom.1", Revision: 1, ContentHash: "h-bom", Use: UseInput}) {
		t.Fatalf("the cost BOM revision is not a bound input: %+v", c.Input.Inputs)
	}

	// The generic baseline is untouched: no estimate, no member of it in the document.
	again, err := Evaluate(fixture())
	ok(t, err)
	if again.ResultHash != base.ResultHash || base.Result.Estimate != nil || base.Result.TotalMinor != "66000" {
		t.Fatalf("baseline %s", again.ResultBytes)
	}

	other := estimated()
	other.Data.CostBOM = &BOMRef{BomID: "bom.2", Revision: 1}
	_, err = Evaluate(other)
	rejected(t, err, kernel.CodeReferenceInvalid, "/args/data/cost_bom_ref")
	stray := estimated()
	stray.Estimate.Components[0].Shares[0].LineID = "L9"
	_, err = Evaluate(stray)
	rejected(t, err, kernel.CodeReferenceInvalid, "/args/data/cost_bom_ref")
	eur := estimated()
	foreign, err := kernel.NewMoney(kernel.MustCurrency("EUR", 2), 1200)
	ok(t, err)
	eur.Estimate.Components[0].Amount = foreign
	_, err = Evaluate(eur)
	rejected(t, err, CodeComparisonBasisMismatch, "/args/data/cost_bom_ref")
	unpriced := estimated()
	unpriced.Estimate.Supplies = []Ref{{Kind: KindSupplierOffer, ID: "offer.none", Revision: 1}}
	_, err = Evaluate(unpriced)
	rejected(t, err, kernel.CodeReferenceInvalid, "/args/data/cost_bom_ref")
}
