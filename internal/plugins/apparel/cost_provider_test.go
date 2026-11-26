package apparel

import (
	"testing"

	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var usd = kernel.MustCurrency("USD", 2)

// dec and decp are in qlt_ful_hooks_test.go.

func money(minor int64) *kernel.Money {
	m, err := kernel.NewMoney(usd, minor)
	if err != nil {
		panic(err)
	}
	return &m
}

func price(unit string) *plugin.SupplyPrice {
	return &plugin.SupplyPrice{UnitPrice: dec(unit), Basis: dec("1")}
}

// shell is a shell fabric bought by the metre, graded by size.
func shell(grades ...plugin.CostSizeGrade) plugin.CostBOMLine {
	return plugin.CostBOMLine{LineID: "shell", MaterialKind: cstapi.MaterialShell, MaterialCode: "fabric.jersey", Unit: "M", SizeGraded: true,
		Consumption: dec("1.60"), Grades: grades, Wastage: dec("0"), Shrinkage: dec("1"), Formula: plugin.FormulaDirect, Measured: true,
		Price: price("2.00")}
}

func grade(size, consumption string) plugin.CostSizeGrade {
	return plugin.CostSizeGrade{SizeCode: size, Consumption: dec(consumption)}
}

func demand(id, color, size, pieces string) plugin.CostDemandLine {
	return plugin.CostDemandLine{LineID: id, SkuID: "sku." + id, ColorCode: color, SizeCode: size, Quantity: dec(pieces)}
}

func estimate(t *testing.T, in plugin.CostEstimateInput) plugin.CostEstimateOutput {
	t.Helper()
	in.Currency = usd
	if in.BOM.Status == "" {
		in.BOM.Status = plugin.BOMVerified
	}
	if in.SourcingMode == "" {
		in.SourcingMode = plugin.SourcingCutMakeTrim // the mode in which the BOM is cost
	}
	out, err := NewCostProvider().Estimate(in)
	if err != nil {
		t.Fatalf("estimate: %v", err)
	}
	return out
}

func refused(t *testing.T, in plugin.CostEstimateInput, code string) {
	t.Helper()
	in.Currency = usd
	if in.BOM.Status == "" {
		in.BOM.Status = plugin.BOMVerified
	}
	if in.SourcingMode == "" {
		in.SourcingMode = plugin.SourcingCutMakeTrim
	}
	_, err := NewCostProvider().Estimate(in)
	if plugin.CodeOf(err) != code {
		t.Fatalf("got %v, want %s", err, code)
	}
}

func component(t *testing.T, out plugin.CostEstimateOutput, id string) plugin.CostComponent {
	t.Helper()
	for _, c := range out.Components {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no component %s in %+v", id, out.Components)
	return plugin.CostComponent{}
}

// checkShares proves the conservation every component promises: its shares sum to it.
func checkShares(t *testing.T, out plugin.CostEstimateOutput) {
	t.Helper()
	total, _ := kernel.NewMoney(usd, 0)
	for _, c := range out.Components {
		sum, _ := kernel.NewMoney(usd, 0)
		for _, s := range c.Shares {
			sum, _ = sum.Add(s.Amount)
		}
		if !sum.Equal(c.Amount) {
			t.Fatalf("component %s: shares sum to %s, not %s", c.ID, sum, c.Amount)
		}
		total, _ = total.Add(c.Amount)
	}
	if !total.Equal(out.Amount) {
		t.Fatalf("components sum to %s, not %s", total, out.Amount)
	}
}

// APP-T11: a size-graded line is read by the size of each demand line. 10 pieces of S at 1.45 M
// and 90 pieces of 2XL at 1.78 M use 174.70 M, more than the 160.00 M the base size would give;
// a 3XL the BOM has no grade for is refused and the base size M is never used instead.
func TestSizeGradedConsumptionIsReadBySizeAPPT11(t *testing.T) {
	bom := plugin.CostBOM{BomID: "bom.1", Revision: 1, Lines: []plugin.CostBOMLine{shell(grade("S", "1.45"), grade("M", "1.60"), grade("2XL", "1.78"))}}
	out := estimate(t, plugin.CostEstimateInput{BOM: bom, Lines: []plugin.CostDemandLine{demand("L1", "red", "S", "10"), demand("L2", "red", "2XL", "90")}})
	c := component(t, out, "bom:shell")
	if !c.Usage.Equal(dec("174.70")) || c.Unit != "M" || c.Kind != plugin.ComponentMaterial {
		t.Fatalf("usage %s %s kind %s, want 174.70 M material", c.Usage, c.Unit, c.Kind)
	}
	if base := dec("100").Mul(dec("1.60")); c.Usage.Cmp(base) <= 0 {
		t.Fatalf("graded usage %s is not above the base size's %s", c.Usage, base)
	}
	if c.Amount.MinorString() != "34940" || !out.Adoptable { // 174.70 M at 2.00 USD
		t.Fatalf("amount %s adoptable %v", c.Amount, out.Adoptable)
	}
	if c.Shares[0].Amount.MinorString() != "2900" || c.Shares[1].Amount.MinorString() != "32040" {
		t.Fatalf("shares %+v", c.Shares)
	}
	checkShares(t, out)

	refused(t, plugin.CostEstimateInput{BOM: bom, Lines: []plugin.CostDemandLine{demand("L1", "red", "S", "10"), demand("L3", "red", "3XL", "5")}},
		cstapi.CodeBOMSizeGradeMissing)
	// A demand line whose size is unknown is refused the same way: no size is no reason to take the base.
	refused(t, plugin.CostEstimateInput{BOM: bom, Lines: []plugin.CostDemandLine{demand("L1", "red", "", "10")}}, cstapi.CodeBOMSizeGradeMissing)
}

func mcq(threshold string, amount *kernel.Money) plugin.CostBOMSurcharge {
	s := plugin.CostBOMSurcharge{SurchargeID: "dye", Kind: plugin.SurchargeDyeLot, Scope: plugin.ScopePerColor, MaterialCode: "fabric.jersey",
		ThresholdUnit: "M", Amount: amount, Allocation: plugin.AllocationQty}
	if threshold != "" {
		s.Threshold = decp(threshold)
	}
	return s
}

// APP-T12: blue uses 180 M, under the dye house's minimum of 300 M, and is charged 200.00 USD on
// the blue lines only, by pieces with the largest remainder; red uses 300 M and is not charged; the
// pattern fee of 120.00 USD is an explicit one-off component; a minimum without an amount is
// refused, never taken as zero.
func TestDyeLotMinimumAndPatternFeeAPPT12(t *testing.T) {
	line := shell(grade("S", "1.5"), grade("M", "1.5"), grade("L", "1.5"))
	lines := []plugin.CostDemandLine{demand("R1", "red", "S", "100"), demand("R2", "red", "M", "100"),
		demand("B1", "blue", "S", "70"), demand("B2", "blue", "M", "33"), demand("B3", "blue", "L", "17")}
	pattern := plugin.CostBOMSurcharge{SurchargeID: "pattern", Kind: plugin.SurchargePattern, Scope: plugin.ScopePerStyle, Amount: money(12000),
		Allocation: plugin.AllocationQty}
	bom := plugin.CostBOM{BomID: "bom.1", Revision: 1, Lines: []plugin.CostBOMLine{line}, Surcharges: []plugin.CostBOMSurcharge{mcq("300", money(20000)), pattern}}
	out := estimate(t, plugin.CostEstimateInput{BOM: bom, Lines: lines})
	checkShares(t, out)

	blue := component(t, out, "surcharge:dye:blue")
	if blue.Kind != plugin.ComponentSurcharge || blue.ColorCode != "blue" || !blue.Usage.Equal(dec("180")) || !blue.Threshold.Equal(dec("300")) ||
		blue.Amount.MinorString() != "20000" || blue.ObligationID != "dye:blue" {
		t.Fatalf("blue surcharge %+v", blue)
	}
	// 20000 minor by 70 : 33 : 17 of 120 pieces: 11666.67, 5500, 2833.33; the one unit left goes to
	// the largest remainder (B1, .67).
	want := map[string]string{"B1": "11667", "B2": "5500", "B3": "2833"}
	if len(blue.Shares) != 3 {
		t.Fatalf("blue shares %+v", blue.Shares)
	}
	for _, s := range blue.Shares {
		if want[s.LineID] != s.Amount.MinorString() {
			t.Fatalf("share of %s is %s, want %s", s.LineID, s.Amount.MinorString(), want[s.LineID])
		}
	}
	for _, c := range out.Components {
		if c.ID == "surcharge:dye:red" {
			t.Fatalf("red reaches the minimum (300 M) and is charged %+v", c)
		}
	}
	fee := component(t, out, "surcharge:pattern")
	if fee.Kind != plugin.ComponentOneOffFee || fee.Amount.MinorString() != "12000" || len(fee.Shares) != len(lines) {
		t.Fatalf("pattern fee %+v", fee)
	}
	// fabric 480 M at 2.00 = 960.00, plus 200.00 and 120.00.
	if out.Amount.MinorString() != "128000" {
		t.Fatalf("total %s", out.Amount)
	}

	// The same obligation is not charged twice: once it is among the costing's charges it is skipped.
	again := estimate(t, plugin.CostEstimateInput{BOM: bom, Lines: lines, Charged: []string{"dye:blue"}})
	if len(again.Skipped) != 1 || again.Skipped[0] != "dye:blue" || again.Amount.MinorString() != "108000" {
		t.Fatalf("second charge of one obligation: skipped %v total %s", again.Skipped, again.Amount)
	}
	twice := bom
	twice.Surcharges = append([]plugin.CostBOMSurcharge{}, bom.Surcharges...)
	duplicate := mcq("300", money(20000))
	duplicate.SurchargeID, duplicate.ColorCode = "dye:blue", ""
	duplicate.Scope = plugin.ScopePerOrder
	duplicate.Threshold = decp("1000")
	twice.Surcharges = append(twice.Surcharges, duplicate)
	if out := estimate(t, plugin.CostEstimateInput{BOM: twice, Lines: lines}); len(out.Skipped) != 1 || out.Amount.MinorString() != "128000" {
		t.Fatalf("two rows of one obligation: skipped %v total %s", out.Skipped, out.Amount)
	}

	// A minimum without an amount, and one without a threshold, are CHARGE_SCOPE_UNRESOLVED.
	bom.Surcharges = []plugin.CostBOMSurcharge{mcq("300", nil)}
	refused(t, plugin.CostEstimateInput{BOM: bom, Lines: lines}, cstapi.CodeChargeScopeUnresolved)
	bom.Surcharges = []plugin.CostBOMSurcharge{mcq("", money(20000))}
	refused(t, plugin.CostEstimateInput{BOM: bom, Lines: lines}, cstapi.CodeChargeScopeUnresolved)
	other := mcq("300", money(20000))
	other.ThresholdUnit = "KG"
	bom.Surcharges = []plugin.CostBOMSurcharge{other}
	refused(t, plugin.CostEstimateInput{BOM: bom, Lines: lines}, cstapi.CodeChargeScopeUnresolved)
	fee.ID = ""
	pattern.Amount = nil
	bom.Surcharges = []plugin.CostBOMSurcharge{pattern}
	refused(t, plugin.CostEstimateInput{BOM: bom, Lines: lines}, cstapi.CodeChargeScopeUnresolved)
}

// Design 4.2 formulas 2 to 5: the width ratio, the weight formula, wastage and shrinkage are exact
// and the amount is rounded HALF_UP once per demand line.
func TestFormulaBasesWastageShrinkageAndRounding(t *testing.T) {
	width := plugin.CostBOMLine{LineID: "woven", MaterialKind: cstapi.MaterialShell, MaterialCode: "fabric.woven", Unit: "M", Consumption: dec("1.2"),
		Wastage: dec("0.03"), Shrinkage: dec("1.04"), Formula: plugin.FormulaWidth, BaseWidthCM: decp("150"), ActualWidthCM: decp("145"),
		Measured: true, Price: price("3.3333")}
	knit := plugin.CostBOMLine{LineID: "knit", MaterialKind: cstapi.MaterialShell, MaterialCode: "fabric.knit", Unit: "KG", Consumption: dec("1.5"),
		Wastage: dec("0.05"), Shrinkage: dec("1.02"), Formula: plugin.FormulaGSM, GSM: decp("180"), Measured: true,
		Price: &plugin.SupplyPrice{UnitPrice: dec("42"), Basis: dec("10")}}
	box := plugin.CostBOMLine{LineID: "box", MaterialKind: cstapi.MaterialPackaging, MaterialCode: "pack.box", Unit: "PCS", SizeGraded: true,
		Grades:  []plugin.CostSizeGrade{{SizeCode: "M", Consumption: dec("1")}, {SizeCode: "3XL", Consumption: dec("1")}},
		Wastage: dec("0"), Shrinkage: dec("1"), Formula: plugin.FormulaDirect, Measured: true, Price: price("1.10")}
	out := estimate(t, plugin.CostEstimateInput{BOM: plugin.CostBOM{Lines: []plugin.CostBOMLine{width, knit, box}},
		Lines: []plugin.CostDemandLine{demand("L1", "red", "M", "7"), demand("L2", "red", "3XL", "3")}})
	checkShares(t, out)

	// 1.2 × 150/145 × 1.04 × 1.03 per piece, exactly.
	per, _ := dec("1.2").Mul(dec("150")).Mul(dec("1.04")).Mul(dec("1.03")).Quo(dec("145"))
	w := component(t, out, "bom:woven")
	if !w.Usage.Equal(per.Mul(dec("10"))) {
		t.Fatalf("width usage %s", w.Usage)
	}
	// 7 pieces: 9.30868965... M × 3.3333 = 31.0286...; 3 pieces: 13.2980... Each rounded once.
	if w.Shares[0].Amount.MinorString() != "3103" || w.Shares[1].Amount.MinorString() != "1330" || w.Amount.MinorString() != "4433" {
		t.Fatalf("width shares %+v", w.Shares)
	}
	// (1.5 m² × 180 g ÷ 1000) × 1.02 × 1.05 = 0.28917 KG per piece; 4.20 USD per KG.
	k := component(t, out, "bom:knit")
	if !k.Usage.Equal(dec("2.8917")) || k.Unit != "KG" || k.Shares[0].Amount.MinorString() != "850" || k.Shares[1].Amount.MinorString() != "364" {
		t.Fatalf("knit %s %+v", k.Usage, k.Shares) // 7 × 0.28917 × 4.2 = 8.501598; 3 × ... = 3.643542
	}
	if b := component(t, out, "bom:box"); b.Kind != plugin.ComponentMaterial || b.Amount.MinorString() != "1100" {
		t.Fatalf("packaging %+v", b)
	}

	// A width formula without the effective width, a line without a price: refused, never guessed.
	width.ActualWidthCM = nil
	refused(t, plugin.CostEstimateInput{BOM: plugin.CostBOM{Lines: []plugin.CostBOMLine{width}}, Lines: []plugin.CostDemandLine{demand("L1", "red", "M", "7")}},
		cstapi.CodeCostInputNotReady)
	knit.Price = nil
	refused(t, plugin.CostEstimateInput{BOM: plugin.CostBOM{Lines: []plugin.CostBOMLine{knit}}, Lines: []plugin.CostDemandLine{demand("L1", "red", "M", "7")}},
		cstapi.CodeCostInputNotReady)
}

// Design 4.2, the adoptability rule: a draft, withdrawn or superseded BOM, and an unmeasured line
// under a policy that demands measurement, yield BOM_UNVERIFIED and no amount.
func TestAnUnverifiedOrUnmeasuredBOMIsNotAdoptable(t *testing.T) {
	line := shell(grade("M", "1.6"))
	lines := []plugin.CostDemandLine{demand("L1", "red", "M", "10")}
	for _, status := range []string{plugin.BOMDraft, plugin.BOMWithdrawn, plugin.BOMSuperseded} {
		out := estimate(t, plugin.CostEstimateInput{BOM: plugin.CostBOM{Status: status, Lines: []plugin.CostBOMLine{line}}, Lines: lines})
		if out.Adoptable || len(out.Components) != 0 || !out.Amount.IsZero() || len(out.Findings) != 1 || out.Findings[0].Code != cstapi.CodeBOMUnverified ||
			plugin.MergeFindings(out.Findings) != plugin.VerdictReject {
			t.Fatalf("%s BOM: %+v", status, out)
		}
	}
	line.Measured = false
	bom := plugin.CostBOM{Lines: []plugin.CostBOMLine{line}}
	if out := estimate(t, plugin.CostEstimateInput{BOM: bom, Lines: lines, RequireMeasured: true}); out.Adoptable || out.Findings[0].Code != cstapi.CodeBOMUnverified {
		t.Fatalf("unmeasured under a measuring policy: %+v", out)
	}
	if out := estimate(t, plugin.CostEstimateInput{BOM: bom, Lines: lines}); !out.Adoptable || out.Amount.MinorString() != "3200" {
		t.Fatalf("unmeasured under a policy that does not demand it: %+v", out)
	}
}

func TestTheProviderIsBoundToApparel(t *testing.T) {
	reg := New(Options{})
	if reg.Cost.PluginID() != PluginID || reg.Cost.DocumentProfile() != plugin.ProfileApparel || reg.Quote.DocumentProfile() != plugin.ProfileApparel {
		t.Fatalf("registration %+v", reg)
	}
	if len(reg.Bridges) != 0 {
		t.Fatalf("apparel.crm.bridge loaded without CRM: %v", reg.Bridges)
	}
	if reg.Manifest.SHA256() != plugin.ApparelManifest().SHA256() || reg.Manifest.Version != Version {
		t.Fatal("the implementation's manifest is not the published one")
	}
	r := plugin.NewRegistry()
	if err := r.Register(reg); err != nil {
		t.Fatal(err)
	}
	if r.CostProviderFor(plugin.ProfileApparel) == nil || r.CostProviderFor(plugin.ProfileGeneric) != nil {
		t.Fatal("the registry does not find the apparel provider by its profile only")
	}
	// APP-T03, ADR-BR-EXT-005: a second cost provider of the profile is COST_PROVIDER_CONFLICT.
	second := New(Options{})
	second.Manifest.ID = "industry.apparel.second"
	second.Manifest.Checks = nil
	if err := r.Register(second); err == nil {
		t.Fatal("a provider of another plugin ID registered")
	}
	second.Cost = otherProvider{}
	if err := r.Register(second); plugin.CodeOf(err) != plugin.CodeCostProviderConflict {
		t.Fatalf("second provider: %v", err)
	}
}

type otherProvider struct{ CostProvider }

func (otherProvider) PluginID() string { return "industry.apparel.second" }

// Design 4.1 and 4.2 point 6, the branches the review found untested: a minimum per order, a trim
// minimum, a sample development fee, and order_lump_sum, which books a colour's surcharge against
// every line of the order where allocate_by_qty keeps it on the colour's lines.
func TestOrderMinimumTrimMinimumSampleFeeAndLumpSum(t *testing.T) {
	fabric := shell(grade("S", "1.5"), grade("M", "1.5"))
	zip := plugin.CostBOMLine{LineID: "zip", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.zip", Unit: "PCS", Consumption: dec("1"),
		Wastage: dec("0"), Shrinkage: dec("1"), Formula: plugin.FormulaDirect, Measured: true, Price: price("0.50")}
	lines := []plugin.CostDemandLine{demand("R1", "red", "S", "100"), demand("B1", "blue", "S", "30"), demand("B2", "blue", "M", "20")}
	order := plugin.CostBOMSurcharge{SurchargeID: "order.min", Kind: plugin.SurchargeDyeLot, Scope: plugin.ScopePerOrder, MaterialCode: "fabric.jersey",
		Threshold: decp("500"), ThresholdUnit: "M", Amount: money(9001), Allocation: plugin.AllocationQty}
	trim := plugin.CostBOMSurcharge{SurchargeID: "zip.moq", Kind: plugin.SurchargeTrim, Scope: plugin.ScopePerStyle, MaterialCode: "trim.zip",
		Threshold: decp("1000"), ThresholdUnit: "PCS", Amount: money(4000), Allocation: plugin.AllocationQty}
	sample := plugin.CostBOMSurcharge{SurchargeID: "sample", Kind: plugin.SurchargeSample, Scope: plugin.ScopePerOrder, Amount: money(15000),
		Allocation: plugin.AllocationLump}
	lump := mcq("100", money(1000))
	lump.SurchargeID, lump.Allocation = "dye.lump", plugin.AllocationLump
	out := estimate(t, plugin.CostEstimateInput{Lines: lines,
		BOM: plugin.CostBOM{Lines: []plugin.CostBOMLine{fabric, zip}, Surcharges: []plugin.CostBOMSurcharge{order, trim, sample, lump}}})
	checkShares(t, out)

	// 225 M over the whole order is under 500 M: one surcharge, no colour, on every line by pieces
	// (9001 minor by 100 : 30 : 20 is 6000.67, 1800.20, 1200.13; the one unit left goes to R1's .67).
	o := component(t, out, "surcharge:order.min")
	if o.Kind != plugin.ComponentSurcharge || o.ColorCode != "" || !o.Usage.Equal(dec("225")) || o.ObligationID != "order.min" || len(o.Shares) != 3 ||
		o.Shares[0].Amount.MinorString() != "6001" || o.Shares[1].Amount.MinorString() != "1800" || o.Shares[2].Amount.MinorString() != "1200" {
		t.Fatalf("order minimum %+v", o)
	}
	// 150 zips are under the trim's 1000: a surcharge of its own kind of minimum.
	if z := component(t, out, "surcharge:zip.moq"); z.Kind != plugin.ComponentSurcharge || !z.Usage.Equal(dec("150")) || z.Unit != "PCS" || z.Amount.MinorString() != "4000" {
		t.Fatalf("trim minimum %+v", z)
	}
	if f := component(t, out, "surcharge:sample"); f.Kind != plugin.ComponentOneOffFee || f.Allocation != plugin.AllocationLump || len(f.Shares) != 3 ||
		f.Amount.MinorString() != "15000" {
		t.Fatalf("sample development fee %+v", f)
	}
	// Blue uses 75 M, under 100 M. As a lump sum its 10.00 is booked against all three lines, red's
	// included; red (150 M) is not charged.
	l := component(t, out, "surcharge:dye.lump:blue")
	if len(l.Shares) != 3 || l.Shares[0].LineID != "R1" || l.Shares[0].Amount.MinorString() != "667" || l.Shares[1].Amount.MinorString() != "200" ||
		l.Shares[2].Amount.MinorString() != "133" {
		t.Fatalf("lump sum shares %+v", l.Shares)
	}
	byQty := lump
	byQty.Allocation = plugin.AllocationQty
	q := component(t, estimate(t, plugin.CostEstimateInput{Lines: lines, BOM: plugin.CostBOM{Lines: []plugin.CostBOMLine{fabric},
		Surcharges: []plugin.CostBOMSurcharge{byQty}}}), "surcharge:dye.lump:blue")
	if len(q.Shares) != 2 || q.Shares[0].LineID != "B1" || q.Shares[0].Amount.MinorString() != "600" || q.Shares[1].Amount.MinorString() != "400" {
		t.Fatalf("by-quantity shares %+v", q.Shares)
	}
	for _, c := range out.Components {
		if c.ID == "surcharge:dye.lump:red" {
			t.Fatal("red reaches the minimum and was charged")
		}
	}
}

// No silent zero (review finding 6): a material priced at zero is refused, never costed at nothing.
func TestAMaterialPricedAtZeroIsRefused(t *testing.T) {
	line := shell(grade("M", "1.6"))
	line.Price = price("0")
	refused(t, plugin.CostEstimateInput{BOM: plugin.CostBOM{Lines: []plugin.CostBOMLine{line}}, Lines: []plugin.CostDemandLine{demand("L1", "red", "M", "10")}},
		cstapi.CodeCostInputNotReady)
}

// Review finding 7: one validator of each kind per document profile, as for cost providers.
func TestASecondValidatorOfAProfileIsRefused(t *testing.T) {
	for name, strip := range map[string]func(*plugin.Registration){
		"quote":      func(r *plugin.Registration) { r.Packing, r.Inspection = nil, nil },
		"packing":    func(r *plugin.Registration) { r.Quote, r.Inspection = nil, nil },
		"inspection": func(r *plugin.Registration) { r.Quote, r.Packing = nil, nil },
	} {
		r := plugin.NewRegistry()
		if err := r.Register(New(Options{})); err != nil {
			t.Fatal(err)
		}
		second := New(Options{})
		second.Manifest.ID, second.Manifest.Checks, second.Cost = "industry.apparel.second", nil, nil
		strip(&second)
		if err := r.Register(second); err == nil {
			t.Fatalf("a second %s validator of the apparel profile registered", name)
		}
		if _, ok := r.Get("industry.apparel.second"); ok {
			t.Fatalf("the refused %s registration is in the registry", name)
		}
	}
	// A plugin that binds no extension point of the profile still registers.
	r := plugin.NewRegistry()
	if err := r.Register(New(Options{})); err != nil {
		t.Fatal(err)
	}
	bare := plugin.Registration{Manifest: Manifest()}
	bare.Manifest.ID, bare.Manifest.Checks = "industry.other", nil
	if err := r.Register(bare); err != nil {
		t.Fatalf("a plugin without validators: %v", err)
	}
}

// Owner decision 2026-11-26, the two sourcing modes. full_package: the supplier's price holds the
// materials and the labour, so the cost BOM yields no component and no amount; it still tells the
// usage of each line and each minimum against its threshold, and needs no supply price.
// cut_make_trim: the purchase price is the processing fee and the BOM lists what the company
// supplies; a labor_cm line or a size labour premium would count the fee's labour twice and is
// refused. The mode is stated: without it nothing is estimated.
func TestTheSourcingModeDecidesWhatTheCostBOMContributes(t *testing.T) {
	fabric := shell(grade("S", "1.5"), grade("M", "1.5"))
	lines := []plugin.CostDemandLine{demand("R1", "red", "S", "200"), demand("B1", "blue", "S", "70"), demand("B2", "blue", "M", "50")}
	pattern := plugin.CostBOMSurcharge{SurchargeID: "pattern", Kind: plugin.SurchargePattern, Scope: plugin.ScopePerStyle, Amount: money(12000),
		Allocation: plugin.AllocationQty}
	bom := plugin.CostBOM{Lines: []plugin.CostBOMLine{fabric}, Surcharges: []plugin.CostBOMSurcharge{mcq("300", money(20000)), pattern}}

	cmt := estimate(t, plugin.CostEstimateInput{BOM: bom, Lines: lines, SourcingMode: plugin.SourcingCutMakeTrim})
	checkShares(t, cmt)
	// 480 M at 2.00, the blue surcharge (180 M under 300 M) and the pattern fee.
	if cmt.Amount.MinorString() != "128000" || len(cmt.Components) != 3 {
		t.Fatalf("cut_make_trim: %s in %d components", cmt.Amount, len(cmt.Components))
	}

	// The same BOM without any price or amount, bought as a full package.
	unpriced := bom
	free := fabric
	free.Price = nil
	unpriced.Lines = []plugin.CostBOMLine{free}
	unpriced.Surcharges = []plugin.CostBOMSurcharge{mcq("300", nil), pattern}
	for name, b := range map[string]plugin.CostBOM{"priced": bom, "unpriced": unpriced} {
		full := estimate(t, plugin.CostEstimateInput{BOM: b, Lines: lines, SourcingMode: plugin.SourcingFullPackage})
		if !full.Adoptable || len(full.Components) != 0 || !full.Amount.IsZero() {
			t.Fatalf("full_package, %s BOM: %s in %d components", name, full.Amount, len(full.Components))
		}
		if len(full.Usages) != 1 || full.Usages[0].SourceLineID != "shell" || !full.Usages[0].Usage.Equal(dec("480")) || full.Usages[0].Unit != "M" {
			t.Fatalf("full_package, %s BOM: usage %+v", name, full.Usages)
		}
		// blue, then red: the minimum it would have triggered is told, not charged.
		if len(full.Minimums) != 2 || full.Minimums[0].ColorCode != "blue" || !full.Minimums[0].Triggered || !full.Minimums[0].Usage.Equal(dec("180")) ||
			!full.Minimums[0].Threshold.Equal(dec("300")) || full.Minimums[1].ColorCode != "red" || full.Minimums[1].Triggered {
			t.Fatalf("full_package, %s BOM: minimums %+v", name, full.Minimums)
		}
	}
	// cut_make_trim tells the same usage and minimums beside its components.
	if len(cmt.Usages) != 1 || len(cmt.Minimums) != 2 || !cmt.Minimums[0].Triggered {
		t.Fatalf("cut_make_trim: usage %+v minimums %+v", cmt.Usages, cmt.Minimums)
	}
	// A size without a grade is refused in either mode: the usage would be a guess.
	refused(t, plugin.CostEstimateInput{BOM: bom, Lines: []plugin.CostDemandLine{demand("X1", "red", "3XL", "5")}, SourcingMode: plugin.SourcingFullPackage},
		cstapi.CodeBOMSizeGradeMissing)

	labour := plugin.CostBOMLine{LineID: "cm", MaterialKind: cstapi.MaterialLabor, MaterialCode: "cm.basic", Unit: "PCS", Consumption: dec("1"),
		Wastage: dec("0"), Shrinkage: dec("1"), Formula: plugin.FormulaDirect, Measured: true, Price: price("1.10")}
	premium := shell(grade("S", "1.5"), plugin.CostSizeGrade{SizeCode: "M", Consumption: dec("1.5"), LabourDelta: money(35)})
	for name, b := range map[string]plugin.CostBOM{"a labor_cm line": {Lines: []plugin.CostBOMLine{fabric, labour}}, "a size labour premium": {Lines: []plugin.CostBOMLine{premium}}} {
		_, err := NewCostProvider().Estimate(plugin.CostEstimateInput{Currency: usd, SourcingMode: plugin.SourcingCutMakeTrim, Lines: lines,
			BOM: plugin.CostBOM{Status: plugin.BOMVerified, Lines: b.Lines}})
		if plugin.CodeOf(err) != cstapi.CodeChargeDoubleCount {
			t.Fatalf("cut_make_trim with %s: %v", name, err)
		}
		// Bought as a full package the same BOM is read without objection: nothing of it is cost.
		full := estimate(t, plugin.CostEstimateInput{BOM: b, Lines: lines, SourcingMode: plugin.SourcingFullPackage})
		if len(full.Components) != 0 || !full.Amount.IsZero() {
			t.Fatalf("full_package with %s: %+v", name, full.Components)
		}
	}

	for _, mode := range []string{"", "subcontract"} {
		_, err := NewCostProvider().Estimate(plugin.CostEstimateInput{Currency: usd, SourcingMode: mode, Lines: lines,
			BOM: plugin.CostBOM{Status: plugin.BOMVerified, Lines: bom.Lines}})
		if plugin.CodeOf(err) != cstapi.CodeCostInputNotReady {
			t.Fatalf("mode %q: %v", mode, err)
		}
	}
}
