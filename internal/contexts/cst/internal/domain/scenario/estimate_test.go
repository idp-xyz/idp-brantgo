package scenario

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/costing"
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
		in.Data.CostBOM, in.Data.SourcingMode = &BOMRef{BomID: "bom.1", Revision: 1}, SourcingCutMakeTrim
		in.Estimate = &Estimate{SourcingMode: SourcingCutMakeTrim, ProviderID: "industry.apparel", BOM: *in.Data.CostBOM, BOMHash: "h-bom", StyleID: "item.1", StyleRev: 1,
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

// Owner decision 2026-11-26: the sourcing mode is part of the normalized input, of the result and
// of its hash. A full-package estimate adds no component: the total is the supply conditions'. Two
// scenarios that differ only in mode do not hash alike, and an estimate of another mode than the
// scenario states, or a full-package estimate that carries a component, is refused.
func TestTheSourcingModeIsPartOfTheResult(t *testing.T) {
	base, err := Evaluate(fixture())
	ok(t, err)
	usd := kernel.MustCurrency("USD", 2)
	amount, err := kernel.NewMoney(usd, 1200)
	ok(t, err)
	component := EstimateComponent{ID: "bom:T1", Kind: ComponentMaterial, SourceLineID: "T1", ObligationID: "bom:T1", Usage: kernel.MustDecimal("6"), Unit: "M",
		RawAmount: kernel.MustDecimal("12"), Amount: amount, Shares: []EstimateShare{{LineID: "L1", Weight: kernel.MustDecimal("6"), Amount: amount}}}
	with := func(mode string, components ...EstimateComponent) Inputs {
		in := fixture()
		in.Data.CostBOM, in.Data.SourcingMode = &BOMRef{BomID: "bom.1", Revision: 1}, mode
		in.Estimate = &Estimate{SourcingMode: mode, ProviderID: "industry.apparel", BOM: *in.Data.CostBOM, BOMHash: "h-bom", Components: components,
			Usages:   []EstimateUsage{{SourceLineID: "T1", MaterialKind: "trim", MaterialCode: "trim.1", Usage: "6", Unit: "M"}},
			Minimums: []EstimateMinimum{{SurchargeID: "dye", Kind: "dye_lot_mcq", MaterialCode: "trim.1", ColorCode: "red", Usage: "6", Threshold: "300", Unit: "M", Triggered: true}}}
		return in
	}
	full, err := Evaluate(with(SourcingFullPackage))
	ok(t, err)
	r := full.Result
	if r.TotalMinor != "66000" || len(r.Components) != len(base.Result.Components) || r.Estimate == nil || r.Estimate.SourcingMode != SourcingFullPackage ||
		len(r.Estimate.Usages) != 1 || r.Estimate.Usages[0].Usage != "6" || len(r.Estimate.Minimums) != 1 || !r.Estimate.Minimums[0].Triggered ||
		full.Input.Data.SourcingMode != SourcingFullPackage {
		t.Fatalf("full package %s", full.ResultBytes)
	}
	cmt, err := Evaluate(with(SourcingCutMakeTrim, component))
	ok(t, err)
	if cmt.Result.TotalMinor != "67200" || cmt.Result.Estimate.SourcingMode != SourcingCutMakeTrim {
		t.Fatalf("cut make trim %s", cmt.ResultBytes)
	}
	// The same selection and the same (empty) components in the other mode: other hashes.
	bare, err := Evaluate(with(SourcingCutMakeTrim))
	ok(t, err)
	if bare.InputHash == full.InputHash || bare.ResultHash == full.ResultHash || full.ResultHash == base.ResultHash {
		t.Fatal("two scenarios that differ only in sourcing mode hash alike")
	}

	_, err = Evaluate(with(SourcingFullPackage, component))
	rejected(t, err, "CHARGE_DOUBLE_COUNT", "/args/data/cost_bom_ref")
	crossed := with(SourcingFullPackage)
	crossed.Estimate.SourcingMode = SourcingCutMakeTrim
	_, err = Evaluate(crossed)
	rejected(t, err, CodeCostInputNotReady, "/args/data/sourcing_mode")
	unstated := with("")
	_, err = Evaluate(unstated)
	rejected(t, err, CodeCostInputNotReady, "/args/data/sourcing_mode")
}

// threeStyles is the fixture with two more demand lines, each of another SKU: L2 of 60 and L3 of 20
// pieces at the same 5.00 USD. Every line is estimated from a cost BOM of its own, cited out of ID
// order; each has one line "shell" that uses a metre a piece at 1.00 USD.
func threeStyles(t *testing.T) Inputs {
	t.Helper()
	in := fixture()
	rev := in.Context.Revision
	offer := in.Supply[Ref{Kind: KindSupplierOffer, ID: "offer.1", Revision: 1}].Offer
	usd := kernel.MustCurrency("USD", 2)
	in.Data.SourcingMode, in.Data.CostBOM = SourcingCutMakeTrim, &BOMRef{BomID: "bom.m", Revision: 1}
	in.Data.FurtherBOMs = []BOMRef{{BomID: "bom.z", Revision: 1}, {BomID: "bom.a", Revision: 2}}
	estimate := func(bom BOMRef, line, sku, pieces string, minor int64) *Estimate {
		amount, err := kernel.NewMoney(usd, minor)
		ok(t, err)
		q := kernel.MustDecimal(pieces)
		return &Estimate{SourcingMode: SourcingCutMakeTrim, ProviderID: "industry.apparel", BOM: bom, BOMHash: "h-" + bom.BomID, StyleID: "item." + sku,
			StyleRev: 1, StyleHash: "s-" + sku, Lines: []EstimateLine{{LineID: line, SkuID: sku, ColorCode: "red", SizeCode: "M"}},
			Components: []EstimateComponent{{ID: "bom:shell", Kind: ComponentMaterial, SourceLineID: "shell", ObligationID: "bom:shell", Usage: q, Unit: "M",
				RawAmount: amount.Decimal(), Amount: amount, Shares: []EstimateShare{{LineID: line, Weight: q, Amount: amount}}}}}
	}
	in.Estimate = estimate(*in.Data.CostBOM, "L1", "sku.1", "120", 12000)
	// In the order of the normalized data: bom.a, then bom.z.
	in.FurtherEstimates = []*Estimate{estimate(in.Data.FurtherBOMs[1], "L3", "sku.3", "20", 2000), estimate(in.Data.FurtherBOMs[0], "L2", "sku.2", "60", 6000)}
	for i, x := range []struct{ sku, quantity string }{{"sku.2", "60"}, {"sku.3", "20"}} {
		id := "L" + string(rune('2'+i))
		goods := pol("tax_application", "tax."+x.sku)
		app := *in.Configs[pol("tax_application", "tax.goods")].TaxApplication
		app.SubjectID = x.sku
		in.Configs[goods] = Config{Check: func(string) error { return nil }, ContentHash: "c-" + x.sku, TaxApplication: &app}
		in.Specs[costing.Spec{SkuID: x.sku, Revision: 1}] = in.Specs[costing.Spec{SkuID: "sku.1", Revision: 1}]
		line := rev.Data.Lines[0]
		line.LineID, line.SkuID, line.Quantity = id, x.sku, x.quantity
		rev.Data.Lines = append(rev.Data.Lines, line)
		rev.Seal.RfqLines = append(rev.Seal.RfqLines, costing.RfqLine{LineID: id, SkuID: x.sku, SkuSpecRevision: 1, Quantity: x.quantity, UOM: "PCS"})
		bought := offer.Lines[0]
		bought.ID, bought.SkuID, bought.TaxApplication = "O"+id, x.sku, &goods
		bought.MOQ = &MOQ{Quantity: "1", Unit: bought.MOQ.Unit, Scope: "sku"}
		offer.Lines, offer.RfqLineIDs = append(offer.Lines, bought), append(offer.RfqLineIDs, id)
		in.Data.Allocations = append(in.Data.Allocations, Allocation{RfqLineID: id, PurchaseQuantity: x.quantity, PurchaseUnit: pol("unit", "PCS"),
			Source: LineRef{Kind: KindSupplierOffer, ID: "offer.1", Revision: 1, ConditionLineID: bought.ID}})
	}
	rev.Hash = rev.Data.Hash()
	return in
}

// An RFQ of several styles is estimated from one cost BOM for each (NB-03): every style's components
// join the total, two cost BOMs may have a line of one ID, every cost BOM revision is bound, and
// the result keeps one estimate record a style, in ID order whatever order the scenario cites them in.
func TestAnEstimateOfSeveralStyles(t *testing.T) {
	c, err := Evaluate(threeStyles(t))
	ok(t, err)
	r := c.Result
	// 200 pieces at 5.00, 60.00 freight, 200 metres at 1.00.
	if r.TotalMinor != "126000" || r.Estimate == nil || r.Estimate.BOM.BomID != "bom.m" || len(r.FurtherEstimates) != 2 ||
		r.FurtherEstimates[0].BOM != (BOMRef{BomID: "bom.a", Revision: 2}) || r.FurtherEstimates[0].Lines[0].LineID != "L3" ||
		r.FurtherEstimates[1].BOM.BomID != "bom.z" || r.FurtherEstimates[1].StyleID != "item.sku.2" {
		t.Fatalf("result %s", c.ResultBytes)
	}
	amounts := map[string]string{}
	for _, x := range r.Components {
		if x.Kind == ComponentMaterial {
			amounts[x.ComponentID+" "+x.Source.ID+" "+x.ObligationID+" "+x.Allocations[0].LineID] = x.AmountMinor
		}
	}
	want := map[string]string{"bom:shell bom.m bom:shell L1": "12000", "2/bom:shell bom.a 2/bom:shell L3": "2000", "3/bom:shell bom.z 3/bom:shell L2": "6000"}
	if !maps.Equal(amounts, want) {
		t.Fatalf("material components %v", amounts)
	}
	for _, b := range []BoundInput{{ID: "bom.m", Revision: 1}, {ID: "bom.a", Revision: 2}, {ID: "bom.z", Revision: 1}} {
		b.Context, b.Kind, b.ContentHash, b.Use = FromCST, KindCostBOM, "h-"+b.ID, UseInput
		if !slices.Contains(c.Input.Inputs, b) {
			t.Fatalf("%+v is not a bound input", b)
		}
	}
	turned := threeStyles(t)
	slices.Reverse(turned.Data.FurtherBOMs)
	again, err := Evaluate(turned)
	ok(t, err)
	if again.InputHash != c.InputHash || again.ResultHash != c.ResultHash {
		t.Fatal("the order the further cost BOMs are cited in changes the result")
	}

	const further = "/args/data/further_cost_bom_refs"
	for name, x := range map[string]struct {
		edit func(in *Inputs)
		code string
		path string
	}{
		"a cited cost BOM without an estimate": {func(in *Inputs) { in.FurtherEstimates = in.FurtherEstimates[:1] }, CodeCostInputNotReady, further},
		"an estimate of another cost BOM": {func(in *Inputs) { in.FurtherEstimates[0].BOM.Revision = 1 }, kernel.CodeReferenceInvalid,
			further + "/1"},
		"a line estimated twice": {func(in *Inputs) { in.FurtherEstimates[1].Lines[0].LineID = "L3" }, kernel.CodeReferenceInvalid, further + "/0"},
		"a line of no estimate":  {func(in *Inputs) { in.FurtherEstimates[1].Lines, in.FurtherEstimates[1].Components = nil, nil }, CodeCostInputNotReady, further},
		"a component shared with a line of another style": {func(in *Inputs) { in.FurtherEstimates[0].Components[0].Shares[0].LineID = "L1" },
			kernel.CodeReferenceInvalid, further + "/1"},
		"an ID longer than a snapshot stores": {func(in *Inputs) { in.FurtherEstimates[0].Components[0].ID = "surcharge:" + strings.Repeat("x", 90) },
			kernel.CodeInvalidKnownValue, further + "/1"},
	} {
		in := threeStyles(t)
		x.edit(&in)
		_, err := Evaluate(in)
		t.Run(name, func(t *testing.T) { rejected(t, err, x.code, x.path) })
	}
}
