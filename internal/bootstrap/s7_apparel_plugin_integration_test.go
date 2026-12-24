//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The apparel plugin on PostgreSQL 16 (WBS S7-03, unit s7-03a): cost.estimate.v1 through
// cost_scenario.evaluate and cost_snapshot.freeze (design 4.2; APP-T11, APP-T12, APP-T03), and
// quote.validate.v1 through quote.freeze, quote.review.decide and quote.activate (design 5.2;
// APP-T05, APP-T06, APP-VAL-01 to 05), with the five findings carried from S7-02.

// apparelCell is one cell of a style as a test orders it: a SKU at a specification revision, its
// colour and size, and the pieces asked. style is the style of a chain of several: "" is the
// chain's first, item.<s>; another is item.<s>.<style>.
type apparelCell struct {
	sku, color, size, qty string
	spec                  int64
	style                 string
}

// apparelChain makes, for cells, the apparel RFQ rfq.<s> (line L<i> per cell), the make offer
// offer.<s> (5.00 USD a piece, line OL<i>), the costing context context.<s> and the style item.<s>
// (code ST.<s>, fabric width 150 cm). It returns the scenario that buys every line under the offer
// with the fixture's freight (60.00 USD), without a cost BOM, and the RFQ's row version.
func (q *trdWorld) apparelChain(s string, cells []apparelCell) (cstapi.ScenarioData, int64) {
	q.t.Helper()
	var rfqLines []inqapi.RfqLine
	var offerLines []supapi.ConditionLine
	var contextLines []cstapi.ContextLine
	variants := map[string][]catapi.ItemVariant{}
	var ids []string
	scenario := q.scenario("offer."+s, "log.1")
	scenario.ContextRef = &cstapi.ContextRef{ContextID: "context." + s, Revision: 1}
	scenario.Allocations = nil
	for i, c := range cells {
		if c.spec == 0 {
			c.spec = 1
			q.sku(q.author, c.sku, true, "src.1")
		}
		id := fmt.Sprintf("L%d", i+1)
		ids = append(ids, id)
		rfqLines = append(rfqLines, inqapi.RfqLine{LineID: id, SkuID: c.sku, Quantity: c.qty, UOM: "PCS", SourceID: "src.1", Locator: "第1段"})
		goods := q.configure(q.author, q.reviewer, polapi.KindTaxApplication, "tax.goods."+c.sku, 0, q.win.from, time.Time{}, polapi.ConfigData{
			TaxApplication: &polapi.TaxApplication{Name: "goods " + c.sku, Side: polapi.TaxSidePurchase, SubjectKind: polapi.SubjectSKU,
				SubjectID: c.sku, PartyID: "supplier.1", TaxProfile: q.tax, Jurisdiction: "CN", BasisNote: "synthetic"}}, true)
		l := q.line()
		l.ID, l.Sku, l.TaxApplicationRef = fmt.Sprintf("OL%d", i+1), &supapi.SkuRef{SkuID: c.sku, SpecRevision: c.spec}, cref(goods)
		l.MOQ = &supapi.MOQ{Quantity: "1", UnitRef: cref(q.pcs), Scope: supapi.MOQScopeSKU}
		offerLines = append(offerLines, l)
		contextLines = append(contextLines, cstapi.ContextLine{LineID: id, SkuID: c.sku, SkuSpecRevision: c.spec, Quantity: c.qty, UnitRef: cfg(q.pcs)})
		variants[c.style] = append(variants[c.style], catapi.ItemVariant{ColorCode: c.color, SizeCode: c.size, SkuID: c.sku, SpecRevision: c.spec})
		scenario.Allocations = append(scenario.Allocations, cstapi.ScenarioAllocation{RfqLineID: id, PurchaseQuantity: c.qty, PurchaseUnitRef: cfg(q.pcs),
			Source: cstapi.SupplyLineRef{Kind: cstapi.SupplySupplierOffer, ID: "offer." + s, Revision: 1, ConditionLineID: l.ID}})
	}
	// The style is confirmed before the inquiry names its SKUs (design 5.1 rule 1).
	for _, style := range slices.Sorted(maps.Keys(variants)) {
		suffix := strings.TrimSuffix("."+style, ".")
		q.style("item."+s+suffix, "ST."+s+suffix, "150", variants[style]...)
	}
	saved, err := q.c.INQ.SaveRfq(q.author, inqapi.SaveRfq{IdempotencyKey: q.key(), RfqID: "rfq." + s, CustomerID: "customer.1", ContactID: "contact.1",
		SourceIDs: []string{"src.1"}, UnresolvedFields: []string{}, DocumentProfile: "apparel", Lines: rfqLines})
	q.must(err)
	ready, err := q.c.INQ.ConfirmRfqScope(q.author, inqapi.ConfirmRfqScope{IdempotencyKey: q.key(), RfqID: "rfq." + s, ExpectedVersion: saved.RowVersion,
		EvidenceIDs: []string{"src.1"}})
	q.must(err)
	offer := q.offer()
	offer.Lines, offer.RfqLineIDs = offerLines, ids
	offer.Rfq = &supapi.RfqRef{RfqID: "rfq." + s, RowVersion: ready.RowVersion}
	q.verified(supapi.KindSupplierOffer, "offer."+s, offer)
	ctxData := q.contextData()
	ctxData.RfqRef, ctxData.Lines = &cstapi.RfqRef{RfqID: "rfq." + s, RowVersion: ready.RowVersion}, contextLines
	q.verifiedContext("context."+s, ctxData)
	return scenario, ready.RowVersion
}

// fabricLine is a shell fabric bought by the metre from offer, costed by length at base width 150.
func fabricLine(material string, offer supapi.SupplyConditionRef, mode, consumption string, measured bool, grades ...cstapi.SizeGrade) cstapi.CostBOMLine {
	return cstapi.CostBOMLine{LineID: "shell", MaterialKind: cstapi.MaterialShell, MaterialCode: material, Unit: "M", GradingMode: mode,
		ConsumptionPerUnit: consumption, WastageRatio: "0", ShrinkageFactor: "1", FabricWidthCM: "150", Measured: measured,
		FormulaBasis: cstapi.FormulaWidth, Supply: &cstapi.SupplyRef{Kind: offer.Kind, ID: offer.ID, Revision: offer.Revision}, Grades: grades}
}

// evaluatedWith evaluates d citing cost BOM bom (none for ""), as a cut_make_trim scenario unless d
// states its sourcing mode: the mode in which the BOM is cost.
func (q *trdWorld) evaluatedWith(d cstapi.ScenarioData, bom string) (cstapi.EvaluationReceipt, error) {
	if bom != "" {
		d.CostBOMRef = &cstapi.ScenarioBOMRef{BomID: bom, Revision: 1}
	}
	if d.SourcingMode == "" {
		d.SourcingMode = cstapi.SourcingCutMakeTrim
	}
	return q.evaluated(d)
}

func (q *trdWorld) enableApparel() {
	q.t.Helper()
	_, err := q.c.EXT.Enable(q.author, plugin.EnablePlugin{IdempotencyKey: q.key(), PluginID: plugin.ApparelPluginID})
	q.must(err)
}

func componentOf(t *testing.T, r cstapi.EvaluationResult, id string) cstapi.CostComponent {
	t.Helper()
	for _, c := range r.Components {
		if c.ComponentID == id {
			return c
		}
	}
	t.Fatalf("no component %s among %d", id, len(r.Components))
	return cstapi.CostComponent{}
}

// APP-T11 and APP-T03 (design 4.2, ADR-BR-EXT-005): an apparel scenario is costed from the cost BOM
// it cites, by the size of each line's SKU in the style matrix; the estimate's components are in
// the evaluation and in the frozen snapshot; without a provider, without a BOM or with a BOM that
// is not adoptable the evaluation is refused, never computed by the generic calculation alone.
func TestApparelScenarioIsEstimatedFromTheCostBOMBySizeAPPT11(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	scenario, _ := q.apparelChain("t11", []apparelCell{{sku: "sku.t11.s", color: "red", size: "S", qty: "10"}, {sku: "sku.t11.2xl", color: "red", size: "2XL", qty: "90"}})
	q.sku(q.author, "fabric.11", true, "src.1")
	fabric := q.materialOffer("offer.fabric11", "fabric.11", "2", q.metre())
	grades := []cstapi.SizeGrade{{SizeCode: "S", ConsumptionPerUnit: "1.45"}, {SizeCode: "M", ConsumptionPerUnit: "1.60"}, {SizeCode: "2XL", ConsumptionPerUnit: "1.78"}}
	bom := func(lines ...cstapi.CostBOMLine) cstapi.CostBOMData {
		return cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.t11", Lines: lines}
	}
	q.verifiedBOM("bom.t11", bom(fabricLine("fabric.11", fabric, cstapi.GradingSized, "1.60", true, grades...)))

	// No BOM, and no provider: refused, never the generic 560.00.
	_, err := q.evaluatedWith(scenario, "")
	q.want(err, cstapi.CodeCostInputNotReady)
	q.c.CST.UsePlugins(plugin.NewRegistry(), q.c.CAT)
	_, err = q.evaluatedWith(scenario, "bom.t11")
	q.want(err, plugin.CodePluginNotEnabled)
	q.c.CST.UsePlugins(q.c.Plugins, q.c.CAT)

	ev, err := q.evaluatedWith(scenario, "bom.t11")
	q.must(err)
	// 100 pieces at 5.00 and 60.00 freight, plus 10 × 1.45 M + 90 × 1.78 M = 174.70 M at 2.00 USD.
	if ev.TotalMinor != "90940" || ev.VerificationStatus != cstapi.VerificationVerified || ev.ComparisonStatus != cstapi.ComparisonComparable {
		t.Fatalf("evaluation %+v", ev)
	}
	view, err := q.c.CST.GetEvaluation(q.reviewer, ev.EvaluationID)
	q.must(err)
	shell := componentOf(t, view.Result, "bom:shell")
	if shell.Kind != cstapi.ComponentMaterial || shell.Quantity != "174.7" || shell.Unit != "M" || shell.AmountMinor != "34940" ||
		shell.Source.Kind != "cost_bom" || shell.Source.ID != "bom.t11" || len(shell.Allocations) != 2 {
		t.Fatalf("material component %+v", shell)
	}
	est := view.Result.Estimate
	if est == nil || est.ProviderID != plugin.ApparelPluginID || est.BOM.BomID != "bom.t11" || est.StyleID != "item.t11" || len(est.Lines) != 2 ||
		est.Lines[0].SizeCode != "S" || est.Lines[1].SizeCode != "2XL" {
		t.Fatalf("estimate record %+v", est)
	}
	bound := slices.ContainsFunc(view.Inputs, func(b cstapi.BoundInput) bool {
		return b.Context == cstapi.InputFromCST && b.Kind == "cost_bom" && b.ID == "bom.t11" && b.ContentHash == est.BOMHash && b.Use == cstapi.UseInput
	})
	priced := slices.ContainsFunc(view.Inputs, func(b cstapi.BoundInput) bool {
		return b.Context == cstapi.InputFromSUP && b.ID == "offer.fabric11" && b.Use == cstapi.UseInput
	})
	if !bound || !priced {
		t.Fatalf("the cost BOM (%v) and the price's supply revision (%v) are not bound inputs: %+v", bound, priced, view.Inputs)
	}
	// The line totals carry the estimate: L1 50.00 + 60.00 freight + 29.00, L2 450.00 + 320.40.
	if view.Result.Lines[0].AmountMinor != "13900" || view.Result.Lines[1].AmountMinor != "77040" {
		t.Fatalf("line totals %+v", view.Result.Lines)
	}
	snap, err := q.freeze(q.reviewer, ev, 1)
	q.must(err)
	components, err := q.c.CST.ResolveSnapshotComponents(q.reviewer, []cstapi.CostSnapshotRef{{SnapshotID: snap.SnapshotID, ResultHash: snap.ResultHash}})
	q.must(err)
	for _, c := range components[cstapi.CostSnapshotRef{SnapshotID: snap.SnapshotID, ResultHash: snap.ResultHash}].Components {
		if c.ComponentID == "bom:shell" && (c.Category != cstapi.CategoryGoods || c.AmountMinor != "34940") {
			t.Fatalf("frozen material component %+v", c)
		}
	}
	if n := q.scalar(`SELECT count(*)::text FROM brant_cst.cost_snapshot_component WHERE snapshot_id = '` + snap.SnapshotID + `' AND kind = 'material'`); n != "1" {
		t.Fatalf("the snapshot keeps %s material components", n)
	}

	// A size without a grade is refused; the base size M is never used instead.
	q.verifiedBOM("bom.t11.short", bom(fabricLine("fabric.11", fabric, cstapi.GradingSized, "1.60", true, grades[:2]...)))
	_, err = q.evaluatedWith(scenario, "bom.t11.short")
	q.want(err, cstapi.CodeBOMSizeGradeMissing)
	// A draft BOM, an unmeasured one under the default policy (APP-D03) and a line without a price.
	_, err = q.c.CST.SaveCostBOM(q.author, cstapi.SaveCostBOM{IdempotencyKey: q.key(), BomID: "bom.t11.draft",
		Data: bom(fabricLine("fabric.11", fabric, cstapi.GradingSized, "1.60", true, grades...))})
	q.must(err)
	_, err = q.evaluatedWith(scenario, "bom.t11.draft")
	q.want(err, cstapi.CodeBOMUnverified)
	q.verifiedBOM("bom.t11.estimate", bom(fabricLine("fabric.11", fabric, cstapi.GradingSized, "1.60", false, grades...)))
	_, err = q.evaluatedWith(scenario, "bom.t11.estimate")
	q.want(err, cstapi.CodeBOMUnverified)
	unpriced := fabricLine("fabric.11", fabric, cstapi.GradingSized, "1.60", true, grades...)
	unpriced.Supply = nil
	q.verifiedBOM("bom.t11.unpriced", bom(unpriced))
	_, err = q.evaluatedWith(scenario, "bom.t11.unpriced")
	q.want(err, cstapi.CodeCostInputNotReady)
	// A generic scenario that cites a cost BOM is refused: nothing would read it.
	_, err = q.evaluatedWith(q.scenario("offer.1", "log.1"), "bom.t11")
	q.want(err, plugin.CodeDocumentProfileMismatch)
}

// APP-T12 (design 4.2 point 6): blue uses 180 M, under the dye house's 300 M, and carries a 200.00
// USD surcharge on its lines only, allocated by pieces with the largest remainder; red reaches the
// minimum; the 120.00 USD pattern fee is a one-off component; a minimum without an amount is
// CHARGE_SCOPE_UNRESOLVED.
func TestApparelDyeLotMinimumAndPatternFeeAPPT12(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	scenario, _ := q.apparelChain("t12", []apparelCell{{sku: "sku.t12.rs", color: "red", size: "S", qty: "100"}, {sku: "sku.t12.rm", color: "red", size: "M", qty: "100"},
		{sku: "sku.t12.bs", color: "blue", size: "S", qty: "70"}, {sku: "sku.t12.bm", color: "blue", size: "M", qty: "33"},
		{sku: "sku.t12.bl", color: "blue", size: "L", qty: "17"}})
	q.sku(q.author, "fabric.12", true, "src.1")
	fabric := q.materialOffer("offer.fabric12", "fabric.12", "2", q.metre())
	dye := cstapi.CostBOMSurcharge{SurchargeID: "dye", Kind: cstapi.SurchargeDyeLot, Scope: cstapi.SurchargePerColor, MaterialCode: "fabric.12",
		MCQThreshold: "300", MCQUnit: "M", AmountMinor: "20000", Currency: "USD", MinorUnits: 2, Allocation: cstapi.AllocationQty}
	pattern := cstapi.CostBOMSurcharge{SurchargeID: "pattern", Kind: cstapi.SurchargePattern, Scope: cstapi.SurchargePerStyle, AmountMinor: "12000",
		Currency: "USD", MinorUnits: 2, Allocation: cstapi.AllocationQty}
	data := cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.t12",
		Lines:      []cstapi.CostBOMLine{fabricLine("fabric.12", fabric, cstapi.GradingUniform, "1.5", true)},
		Surcharges: []cstapi.CostBOMSurcharge{dye, pattern}}
	q.verifiedBOM("bom.t12", data)
	ev, err := q.evaluatedWith(scenario, "bom.t12")
	q.must(err)
	// 320 pieces at 5.00, 60.00 freight, 480 M at 2.00, 200.00 and 120.00.
	if ev.TotalMinor != "294000" {
		t.Fatalf("total %s", ev.TotalMinor)
	}
	view, err := q.c.CST.GetEvaluation(q.reviewer, ev.EvaluationID)
	q.must(err)
	blue := componentOf(t, view.Result, "surcharge:dye:blue")
	want := map[string]string{"L3": "11667", "L4": "5500", "L5": "2833"}
	if blue.Kind != cstapi.ComponentSurcharge || blue.AmountMinor != "20000" || blue.ObligationID != "dye:blue" || len(blue.Allocations) != 3 {
		t.Fatalf("blue surcharge %+v", blue)
	}
	for _, a := range blue.Allocations {
		if want[a.LineID] != a.AmountMinor {
			t.Fatalf("share of %s is %s, want %s", a.LineID, a.AmountMinor, want[a.LineID])
		}
	}
	if slices.ContainsFunc(view.Result.Components, func(c cstapi.CostComponent) bool { return c.ComponentID == "surcharge:dye:red" }) {
		t.Fatal("red reaches the minimum and was charged")
	}
	if fee := componentOf(t, view.Result, "surcharge:pattern"); fee.Kind != cstapi.ComponentOneOffFee || fee.AmountMinor != "12000" || len(fee.Allocations) != 5 {
		t.Fatalf("pattern fee %+v", fee)
	}
	var trigger *cstapi.EstimatedTrigger
	for i, x := range view.Result.Estimate.Triggers {
		if x.ComponentID == "surcharge:dye:blue" {
			trigger = &view.Result.Estimate.Triggers[i]
		}
	}
	if trigger == nil || trigger.ColorCode != "blue" || trigger.Usage != "180" || trigger.Threshold != "300" || trigger.Unit != "M" {
		t.Fatalf("the surcharge does not keep its colour, usage and threshold: %+v", view.Result.Estimate.Triggers)
	}
	if _, err = q.freeze(q.reviewer, ev, 1); err != nil {
		t.Fatalf("freeze: %v", err)
	}

	dye.AmountMinor, dye.Currency, dye.MinorUnits = "", "", 0
	data.Surcharges = []cstapi.CostBOMSurcharge{dye}
	q.verifiedBOM("bom.t12.open", data)
	_, err = q.evaluatedWith(scenario, "bom.t12.open")
	q.want(err, cstapi.CodeChargeScopeUnresolved)
}

// quoteOn is the fixture quote on chain s: one line per cell at 8.00 USD a piece.
func (q *trdWorld) quoteOn(s string, rfqVersion int64, snap cstapi.SnapshotReceipt, cells []apparelCell) trdapi.QuoteData {
	q.t.Helper()
	d := q.data()
	d.DocumentProfile = "apparel"
	d.RfqRef = &trdapi.RfqRef{RfqID: "rfq." + s, RowVersion: rfqVersion}
	d.CostSnapshotRef = &trdapi.CostSnapshotRef{SnapshotID: snap.SnapshotID, ResultHash: snap.ResultHash}
	d.Lines = nil
	for i, c := range cells {
		if c.spec == 0 {
			c.spec = 1
		}
		sale := q.configure(q.author, q.reviewer, polapi.KindTaxApplication, "tax.sale."+c.sku, 0, q.win.from, time.Time{}, polapi.ConfigData{
			TaxApplication: &polapi.TaxApplication{Name: "sale " + c.sku, Side: polapi.TaxSideSales, SubjectKind: polapi.SubjectSKU, SubjectID: c.sku,
				TaxProfile: q.tax, Jurisdiction: "CN", BasisNote: "synthetic"}}, true)
		id := fmt.Sprintf("L%d", i+1)
		d.Lines = append(d.Lines, trdapi.Line{LineID: id, RfqLineID: id, Sku: trdapi.SkuRef{SkuID: c.sku, SpecRevision: c.spec}, Quantity: c.qty,
			UnitRef: tref(q.pcs), UnitPrice: "8.0000", PriceBasisQuantity: "1", DiscountRatio: "0.00", TaxApplicationRef: tref(sale), Evidence: q.proof})
	}
	return d
}

// trimmed costs chain s with a uniform trim BOM (0.05 M a piece at 2.00 USD) and freezes the snapshot.
func (q *trdWorld) trimmed(s string, scenario cstapi.ScenarioData) cstapi.SnapshotReceipt {
	q.t.Helper()
	if q.m.ConfigID == "" || q.apparelBOM == nil {
		q.apparelBasis() // the trim and its offer
	}
	q.verifiedBOM("bom."+s, cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item." + s,
		Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingUniform,
			ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect,
			Supply: &cstapi.SupplyRef{Kind: supapi.KindSupplierOffer, ID: "offer.trim", Revision: 1}}}})
	ev, err := q.evaluatedWith(scenario, "bom."+s)
	q.must(err)
	snap, err := q.freeze(q.reviewer, ev, 1)
	q.must(err)
	return snap
}

func snapshotOf(t *testing.T, v trdapi.QuoteView, revision int64, stage string) trdapi.PluginSnapshotView {
	t.Helper()
	for _, s := range v.PluginSnapshots {
		if s.BusinessRevision == revision && s.Stage == stage {
			return s
		}
	}
	t.Fatalf("no %s plugin snapshot of revision %d among %d", stage, revision, len(v.PluginSnapshots))
	return trdapi.PluginSnapshotView{}
}

// Design 5.2 and 7.1 (APP-VAL-01 to 05, APP-D01), and the S7-02 findings on the sample policy and
// on activation: every finding is stored with the revision, with the plugin's ID, version and
// manifest hash; the company policy requires a pp_sample whether a line names a stage or not; a
// finding that requires approval is covered only by an approval that restates the snapshot; the
// validator and the guards run again when the quote is activated.
func TestApparelQuoteFindingsAreStoredApprovedAndRecheckedAtActivation(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	freeze := func(id string, d trdapi.QuoteData) (trdapi.FreezeReceipt, error) {
		t.Helper()
		saved, err := q.saveQuote(q.author, id, 0, d)
		q.must(err)
		return q.freezeQuote(q.author, id, saved.RowVersion, 1)
	}
	// The default policy requires a pp_sample of every line: the line names no stage (APP-D01).
	_, err := freeze("quote.nosample", q.apparelDraft())
	q.want(err, catapi.CodeSampleApprovalRequired)
	// No validator for the profile: refused, never frozen unchecked (APP-T03, ADR-BR-EXT-005).
	plain := q.apparelData()
	q.c.TRD.UsePlugins(plugin.NewRegistry(), q.c.CAT)
	_, err = freeze("quote.novalidator", plain)
	q.want(err, plugin.CodePluginNotEnabled)
	q.c.TRD.UsePlugins(q.c.Plugins, q.c.CAT)

	frozen, err := freeze("quote.plain", plain)
	q.must(err)
	snap := snapshotOf(t, q.getQuote("quote.plain"), 1, "freeze")
	manifest := plugin.ApparelManifest()
	if snap.PluginID != plugin.ApparelPluginID || snap.PluginVersion != manifest.Version || snap.ManifestSHA256 != manifest.SHA256() ||
		snap.ContractVersion != plugin.ContractTradeExtension || snap.BusinessHash != frozen.BusinessHash || snap.Verdict != "pass" ||
		snap.Policy != (trdapi.PluginPolicyView{RequiredSampleStage: "pp_sample", SampleMissing: "block", Unmeasured: "block"}) ||
		len(snap.ApprovalRuleIDs) != 0 {
		t.Fatalf("freeze snapshot %+v", snap)
	}
	var rules []string
	for _, f := range snap.Findings {
		rules = append(rules, f.RuleID+":"+f.Verdict)
	}
	if fmt.Sprint(rules) != "[APP-VAL-01:pass APP-VAL-02:pass APP-VAL-03:pass APP-VAL-04:pass APP-VAL-05:pass]" {
		t.Fatalf("findings %v", rules)
	}
	if got := q.scalar(`SELECT snapshot_sha256 FROM brant_trd.quote_plugin_snapshot WHERE quote_id = 'quote.plain' AND stage = 'freeze'`); got != snap.SnapshotSHA256 {
		t.Fatalf("stored hash %s, view %s", got, snap.SnapshotSHA256)
	}
	// The snapshot rows never change.
	if err = q.exec("company.A", `UPDATE brant_trd.quote_plugin_snapshot SET verdict = 'pass' WHERE quote_id = 'quote.plain'`); err == nil {
		t.Fatal("a plugin snapshot row was updated")
	}

	// APP-VAL-05: a waiver needs an explicit approval bound to the snapshot.
	waived := q.apparelData()
	waived.ApparelWaivers = []trdapi.ApparelWaiver{{Kind: trdapi.WaiverDyeLotTolerance, Reason: "客户接受两个缸号"}}
	wf, err := freeze("quote.waived", waived)
	q.must(err)
	ws := snapshotOf(t, q.getQuote("quote.waived"), 1, "freeze")
	if ws.Verdict != "requires_approval" || fmt.Sprint(ws.ApprovalRuleIDs) != "[APP-VAL-05]" || wf.BusinessHash == frozen.BusinessHash {
		t.Fatalf("waived snapshot %+v (the waiver is part of the business hash)", ws)
	}
	_, err = q.submit(q.author, "quote.waived", wf.RowVersion, 1, "review.waived")
	q.must(err)
	approve := q.approval("quote.waived", wf.RowVersion+1, "review.waived", wf.BusinessHash, "approval.waived")
	_, err = q.c.TRD.DecideReview(q.reviewer, approve)
	q.want(err, trdapi.CodeApprovalRequired)
	approve.IdempotencyKey = q.key()
	approve.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: snap.SnapshotSHA256, RuleIDs: []string{"APP-VAL-05"}}
	_, err = q.c.TRD.DecideReview(q.reviewer, approve)
	q.want(err, trdapi.CodeApprovalReferenceMismatch) // the hash of another quote's snapshot
	approve.IdempotencyKey = q.key()
	approve.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: ws.SnapshotSHA256, RuleIDs: []string{"APP-VAL-04"}}
	_, err = q.c.TRD.DecideReview(q.reviewer, approve)
	q.want(err, trdapi.CodeApprovalReferenceMismatch)
	approve.IdempotencyKey = q.key()
	approve.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: ws.SnapshotSHA256, RuleIDs: []string{"APP-VAL-05"}}
	decided, err := q.c.TRD.DecideReview(q.reviewer, approve)
	q.must(err)
	if _, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.waived", decided.RowVersion, 1, "approval.waived")); err != nil {
		t.Fatalf("activate with the findings approved: %v", err)
	}
	active := q.getQuote("quote.waived")
	if as := snapshotOf(t, active, 1, "activate"); as.Verdict != "requires_approval" || as.BusinessHash != wf.BusinessHash || as.SnapshotSHA256 == ws.SnapshotSHA256 {
		t.Fatalf("activation snapshot %+v", as)
	}
	if a := active.Approvals[0].PluginApproval; a == nil || a.SnapshotSHA256 != ws.SnapshotSHA256 || fmt.Sprint(a.RuleIDs) != "[APP-VAL-05]" {
		t.Fatalf("approval %+v", active.Approvals[0])
	}
	// A plain revision takes no plugin approval.
	_, err = q.submit(q.author, "quote.plain", frozen.RowVersion, 1, "review.plain")
	q.must(err)
	claim := q.approval("quote.plain", frozen.RowVersion+1, "review.plain", frozen.BusinessHash, "approval.plain")
	claim.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: snap.SnapshotSHA256, RuleIDs: []string{"APP-VAL-05"}}
	_, err = q.c.TRD.DecideReview(q.reviewer, claim)
	q.want(err, kernel.CodeInvalidState)
	claim.IdempotencyKey, claim.PluginApproval = q.key(), nil
	plainDecided, err := q.c.TRD.DecideReview(q.reviewer, claim)
	q.must(err)

	// Activation runs SampleGuard again: the approval was revoked after the freeze.
	sample, err := q.c.CAT.GetSampleApproval(q.author, "sample.pp.sku1")
	q.must(err)
	_, err = q.c.CAT.RevokeSample(q.reviewer, catapi.RevokeSample{IdempotencyKey: q.key(), SampleApprovalID: "sample.pp.sku1",
		ExpectedVersion: sample.RootVersion, Reason: "面料变更"})
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.plain", plainDecided.RowVersion, 1, "approval.plain"))
	q.want(err, catapi.CodeSampleApprovalRequired)
	if n := q.scalar(`SELECT count(*)::text FROM brant_trd.quote_plugin_snapshot WHERE quote_id = 'quote.plain'`); n != "1" {
		t.Fatalf("a refused activation left %s snapshots", n)
	}

	// A generic quote that asks for an apparel waiver is refused: nothing would judge it.
	g := q.data()
	g.ApparelWaivers = waived.ApparelWaivers
	_, err = freeze("quote.generic.waiver", g)
	q.want(err, plugin.CodeDocumentProfileMismatch)
}

// Activation runs CostBOMGuard again, and the quote is guarded against the cost BOM its snapshot was
// estimated from even when it cites none (S7-02 finding, design 4.3).
func TestApparelActivationRechecksTheCostBOM(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	d := q.apparelData()
	// A citation of another BOM than the snapshot's is refused.
	q.verifiedBOM("bom.other", cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.st01",
		Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingUniform,
			ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect}}})
	other := d
	other.CostBOMRef = &trdapi.CostBOMRef{BomID: "bom.other", Revision: 1}
	saved, err := q.saveQuote(q.author, "quote.other", 0, other)
	q.must(err)
	_, err = q.freezeQuote(q.author, "quote.other", saved.RowVersion, 1)
	q.want(err, kernel.CodeReferenceInvalid)

	saved, err = q.saveQuote(q.author, "quote.bom", 0, d)
	q.must(err)
	f, err := q.freezeQuote(q.author, "quote.bom", saved.RowVersion, 1)
	q.must(err)
	_, err = q.submit(q.author, "quote.bom", f.RowVersion, 1, "review.bom")
	q.must(err)
	decided, err := q.c.TRD.DecideReview(q.reviewer, q.approval("quote.bom", f.RowVersion+1, "review.bom", f.BusinessHash, "approval.bom"))
	q.must(err)
	// bom.apparel was verified at root version 2 (saved 1, verified 2).
	_, err = q.c.CST.WithdrawCostBOM(q.reviewer, cstapi.WithdrawCostBOM{IdempotencyKey: q.key(), BomID: "bom.apparel", ExpectedVersion: 2,
		Revision: 1, Reason: "口径作废"})
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.bom", decided.RowVersion, 1, "approval.bom"))
	q.want(err, cstapi.CodeBOMUnverified)
	// And a new freeze on that snapshot is refused the same way.
	again, err := q.saveQuote(q.author, "quote.bom.again", 0, d)
	q.must(err)
	_, err = q.freezeQuote(q.author, "quote.bom.again", again.RowVersion, 1)
	q.want(err, cstapi.CodeBOMUnverified)
}

// APP-T06 (BC-AT23): a sample approved for specification revision 1 does not cover revision 2
// (SAMPLE_SPEC_MISMATCH). And the size a cost BOM must grade comes from the style matrix, not from
// the quote (S7-02 finding): once the style puts the SKU in a size the BOM has no grade for, the
// freeze is refused although the quote names no size.
func TestApparelSampleOfAnotherSpecificationAPPT06(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	q.sku(q.author, "sku.t6", true, "src.1")
	q.approvedSample("sample.t6", "sku.t6", 1, catapi.StagePPSample)
	_, err := q.c.CAT.ReviseSpec(q.author, catapi.ReviseSpec{IdempotencyKey: q.key(), SkuID: "sku.t6", ExpectedVersion: 2, Reason: "面料变更"})
	q.must(err)
	_, err = q.c.CAT.SaveSku(q.author, catapi.SaveSku{IdempotencyKey: q.key(), SkuID: "sku.t6", ExpectedVersion: 3, Name: "sku.t6 r2", BaseUnit: catapi.UnitPCS})
	q.must(err)
	_, err = q.c.CAT.ConfirmSku(q.author, catapi.ConfirmSku{IdempotencyKey: q.key(), SkuID: "sku.t6", ExpectedVersion: 4, EvidenceIDs: []string{"src.1"}})
	q.must(err)
	cells := []apparelCell{{sku: "sku.t6", color: "red", size: "M", qty: "120", spec: 2}}
	scenario, rfq := q.apparelChain("t6", cells)
	snap := q.trimmed("t6", scenario)
	saved, err := q.saveQuote(q.author, "quote.t6", 0, q.quoteOn("t6", rfq, snap, cells))
	q.must(err)
	_, err = q.freezeQuote(q.author, "quote.t6", saved.RowVersion, 1)
	q.want(err, catapi.CodeSampleSpecMismatch)
	if rej, _ := kernel.AsRejection(err); rej.Category != kernel.CategoryConflict || rej.Fields[0].Path != "/args/data/lines/0/sample_stage" {
		t.Fatalf("refusal %+v", rej)
	}

	// Review finding 3: the style revision an estimate was computed from is checked. sku.t8 is M
	// when it is costed; the BOM grades M and 3XL, so the guard alone would accept either size.
	cells = []apparelCell{{sku: "sku.t8", color: "red", size: "M", qty: "120"}}
	scenario, rfq = q.apparelChain("t8", cells)
	q.approvedSample("sample.t8", "sku.t8", 1, catapi.StagePPSample)
	q.verifiedBOM("bom.t8", cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.t8",
		Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingSized,
			ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect,
			Supply: &cstapi.SupplyRef{Kind: supapi.KindSupplierOffer, ID: "offer.trim", Revision: 1},
			Grades: []cstapi.SizeGrade{{SizeCode: "M", ConsumptionPerUnit: "0.05"}, {SizeCode: "3XL", ConsumptionPerUnit: "0.07"}}}}})
	ev, err := q.evaluatedWith(scenario, "bom.t8")
	q.must(err)
	snap, err = q.freeze(q.reviewer, ev, 1)
	q.must(err)
	d := q.quoteOn("t8", rfq, snap, cells)
	saved, err = q.saveQuote(q.author, "quote.t8", 0, d)
	q.must(err)
	frozen, err := q.freezeQuote(q.author, "quote.t8", saved.RowVersion, 1)
	if err != nil {
		t.Fatalf("freeze while the style is the one estimated: %v", err)
	}
	basis := snapshotOf(t, q.getQuote("quote.t8"), 1, "freeze").CostBasis
	if basis == nil || basis.BomID != "bom.t8" || basis.StyleItemID != "item.t8" || basis.StyleRevision != 1 || basis.ContentSHA256 == "" {
		t.Fatalf("the freeze did not seal its cost basis: %+v", basis)
	}
	_, err = q.submit(q.author, "quote.t8", frozen.RowVersion, 1, "review.t8")
	q.must(err)
	decided, err := q.c.TRD.DecideReview(q.reviewer, q.approval("quote.t8", frozen.RowVersion+1, "review.t8", frozen.BusinessHash, "approval.t8"))
	q.must(err)
	// restyle confirms the style's next revision with sku.t8 as size and the fabric at width.
	restyle := func(revision int64, size, width string) {
		t.Helper()
		item, err := q.c.CAT.GetItem(q.author, "item.t8")
		q.must(err)
		param := func(value, unit string) catapi.MeasuredValue {
			return catapi.MeasuredValue{Value: value, Unit: unit, Measured: true, SourceEvidenceID: "src.1"}
		}
		resaved, err := q.c.CAT.SaveItem(q.author, catapi.SaveItem{IdempotencyKey: q.key(), ItemID: "item.t8", ExpectedVersion: item.RootVersion,
			DocumentProfile: catapi.ProfileApparel, StyleCode: "ST.t8", FabricComposition: "棉针织", FabricWidth: param(width, catapi.UnitCentimetre),
			FabricGSM: param("180", catapi.UnitGSM), WarpShrinkage: param("3", catapi.UnitPercent), WeftShrinkage: param("2", catapi.UnitPercent),
			DyeLotPolicy: catapi.DyeLotNone, SizeChartEvidenceID: "src.1",
			Variants: []catapi.ItemVariant{{ColorCode: "red", SizeCode: size, SkuID: "sku.t8", SpecRevision: 1}}})
		q.must(err)
		_, err = q.c.CAT.ConfirmItem(q.reviewer, catapi.ConfirmItem{IdempotencyKey: q.key(), ItemID: "item.t8", ExpectedVersion: resaved.RowVersion,
			Revision: revision, EvidenceIDs: []string{"src.1"}})
		q.must(err)
	}
	stale := func(id string) {
		t.Helper()
		saved, err := q.saveQuote(q.author, id, 0, d)
		q.must(err)
		_, err = q.freezeQuote(q.author, id, saved.RowVersion, 1)
		q.want(err, trdapi.CodeReferenceStale)
		if rej, _ := kernel.AsRejection(err); rej.Fields[0].Path != "/args/data/cost_snapshot_ref" {
			t.Fatalf("refusal at %s", rej.Fields[0].Path)
		}
	}
	// Revision 2 makes sku.t8 the 3XL: the BOM grades 3XL, and the cost was computed for M.
	restyle(2, "3XL", "150")
	stale("quote.t8.3xl")
	// The quote frozen and approved before is not activated on the stale cost either.
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.t8", decided.RowVersion, 1, "approval.t8"))
	q.want(err, trdapi.CodeReferenceStale)
	// Revision 3 gives the size back and narrows the fabric from 150 to 140 cm: stale too.
	restyle(3, "M", "140")
	stale("quote.t8.width")
}

// APP-T05 (baseline 15.5 S-D): 2 DOZEN at 96.00 USD a dozen are 24 PCS at 8.00 USD, 192.00 USD
// exactly, and the validator's findings are stored; the same line entered as 2 PCS is refused.
func TestApparelDozenQuoteIsExactAPPT05(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	cells := []apparelCell{{sku: "sku.t5", color: "red", size: "S", qty: "24"}}
	scenario, rfq := q.apparelChain("t5", cells)
	q.approvedSample("sample.t5", "sku.t5", 1, catapi.StagePPSample)
	snap := q.trimmed("t5", scenario)
	dozen := q.configure(q.author, q.reviewer, polapi.KindUnit, "DOZEN", 0, q.win.from, time.Time{},
		polapi.ConfigData{Unit: &polapi.Unit{Code: "DOZEN", Name: "打", Dimension: polapi.DimensionCount, Precision: 0}}, true)
	conversion := q.configure(q.author, q.reviewer, polapi.KindUnitConversion, "dozen.t5", 0, q.win.from, time.Time{}, polapi.ConfigData{
		UnitConversion: &polapi.UnitConversion{SkuID: "sku.t5", SpecRevision: 1, FromUnit: "DOZEN", ToUnit: "PCS", Factor: "12", Basis: "合成包装资料：每打12件"}}, true)
	d := q.quoteOn("t5", rfq, snap, cells)
	d.Lines[0].Quantity, d.Lines[0].UnitRef, d.Lines[0].UnitPrice = "2", tref(dozen), "96.0000"
	c := tref(conversion)
	d.Lines[0].ConversionRef = &c
	saved, err := q.saveQuote(q.author, "quote.t5", 0, d)
	q.must(err)
	if _, err = q.freezeQuote(q.author, "quote.t5", saved.RowVersion, 1); err != nil {
		t.Fatalf("2 DOZEN at 96.00: %v", err)
	}
	view := q.getQuote("quote.t5")
	if calc := view.Revisions[0].Calculation; calc == nil || calc.NetMinor != "19200" {
		t.Fatalf("calculation %+v", view.Revisions[0].Calculation)
	}
	if s := snapshotOf(t, view, 1, "freeze"); s.Verdict != "pass" || s.Findings[0].RuleID != "APP-VAL-01" || s.Findings[0].Verdict != "pass" {
		t.Fatalf("snapshot %+v", s)
	}
	// The same line entered as 2 PCS at the piece price.
	wrong := d
	wrong.Lines = slices.Clone(d.Lines)
	wrong.Lines[0].UnitRef, wrong.Lines[0].ConversionRef, wrong.Lines[0].UnitPrice = tref(q.pcs), nil, "8.0000"
	saved, err = q.saveQuote(q.author, "quote.t5.pcs", 0, wrong)
	q.must(err)
	_, err = q.freezeQuote(q.author, "quote.t5.pcs", saved.RowVersion, 1)
	q.want(err, trdapi.CodeComparisonBasisMismatch)
}

// The S7-02 findings on substitutions (design 4.3): a substitute material is measured only when
// the request says so on evidence the requester reads; a pending substitution blocks only when it
// requires the sample to be confirmed again or moves the cost.
func TestSubstituteIsMeasuredOnlyOnEvidenceAndBlocksOnlyWithSampleImpact(t *testing.T) {
	q := newTrdWorld(t)
	line := func(code string) cstapi.CostBOMRef { return cstapi.CostBOMRef{BomID: code, Revision: 1} }
	verified := func(id string) int64 {
		return q.verifiedBOM(id, bomDraft(id, "apparel", true, cstapi.GradingUniform, nil).Data)
	}
	version := verified("bom.sub")
	request := substitution("bom.sub", "sub.plain", version)
	request.IdempotencyKey, request.SampleImpact, request.CostDeltaMinor = q.key(), false, "0"
	_, err := q.c.CST.RequestSubstitution(q.author, request)
	q.must(err)
	if err = q.costBOMGuard("company.A", line("bom.sub")).Check("/bom"); err != nil {
		t.Fatalf("a pending substitution without sample impact blocks the verified revision: %v", err)
	}
	_, err = q.c.CST.DecideSubstitution(q.reviewer, cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom.sub", ExpectedVersion: version + 1,
		SubstitutionID: "sub.plain", Decision: cstapi.DecisionApprove})
	q.must(err)
	v := q.costBOMGuard("company.A", cstapi.CostBOMRef{BomID: "bom.sub", Revision: 2})
	if v.Status != cstapi.StatusVerifiedBOM || v.Code != cstapi.CodeBOMUnverified {
		t.Fatalf("the substitute inherited measured = true: %+v", v)
	}

	// A request that moves the cost blocks as one with sample impact does (review finding 5).
	version = verified("bom.delta")
	request = substitution("bom.delta", "sub.delta", version)
	request.IdempotencyKey, request.SampleImpact = q.key(), false
	_, err = q.c.CST.RequestSubstitution(q.author, request)
	q.must(err)
	if got := code(q.costBOMGuard("company.A", line("bom.delta")).Check("/bom")); got != cstapi.CodeBOMSubstitutionUnapproved {
		t.Fatalf("a pending substitution with a cost delta: %s", got)
	}

	version = verified("bom.measured")
	request = substitution("bom.measured", "sub.measured", version)
	request.IdempotencyKey, request.SubstituteMeasured = q.key(), true
	if err = request.Validate(); code(err) != kernel.CodeSchemaInvalid {
		t.Fatalf("a measurement without evidence: %v", err)
	}
	request.SubstituteEvidenceID = "src.unknown"
	_, err = q.c.CST.RequestSubstitution(q.author, request)
	q.want(err, kernel.CodeReferenceInvalid)
	request.IdempotencyKey, request.SubstituteEvidenceID = q.key(), "src.1"
	_, err = q.c.CST.RequestSubstitution(q.author, request)
	q.must(err)
	// With sample impact the request blocks until it is decided.
	if got := code(q.costBOMGuard("company.A", line("bom.measured")).Check("/bom")); got != cstapi.CodeBOMSubstitutionUnapproved {
		t.Fatalf("a pending substitution with sample impact: %s", got)
	}
	_, err = q.c.CST.DecideSubstitution(q.reviewer, cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom.measured", ExpectedVersion: version + 1,
		SubstitutionID: "sub.measured", Decision: cstapi.DecisionApprove})
	q.must(err)
	if err = q.costBOMGuard("company.A", cstapi.CostBOMRef{BomID: "bom.measured", Revision: 2}).Check("/bom"); err != nil {
		t.Fatalf("a substitute measured on evidence: %v", err)
	}
}

// APP-D01 and APP-D03 are versioned company configuration: the apparel policy of a pricing policy
// revision, stored, read back and refused when it is not one of the values.
func TestApparelPolicyIsPartOfThePricingPolicy(t *testing.T) {
	q := newTrdWorld(t)
	data := func(a *polapi.ApparelPolicy) polapi.ConfigData {
		return polapi.ConfigData{PricingPolicy: &polapi.PricingPolicy{Name: "apparel policy", CalculationCurrency: "USD", MinimumMargin: "0.1",
			QuoteValidDays: 7, MaxFXAgeSeconds: 3600, TaxProfile: q.tax, Apparel: a}}
	}
	ref := q.configure(q.author, q.reviewer, polapi.KindPricingPolicy, "policy.apparel", 0, q.win.from, time.Time{},
		data(&polapi.ApparelPolicy{RequiredSampleStage: "fit", SampleMissing: polapi.ApparelRequiresApproval, Unmeasured: polapi.ApparelRequiresApproval}), true)
	got, err := q.c.POL.ResolveConfigs(q.author, []polapi.ConfigRef{ref, q.policy}, time.Now())
	q.must(err)
	if p := got[ref].Data.PricingPolicy; p == nil || p.ApparelPolicyOf() != (polapi.ApparelPolicy{RequiredSampleStage: "fit",
		SampleMissing: polapi.ApparelRequiresApproval, Unmeasured: polapi.ApparelRequiresApproval}) {
		t.Fatalf("stored policy %+v", got[ref].Data.PricingPolicy)
	}
	if p := got[q.policy].Data.PricingPolicy; p.Apparel != nil || p.ApparelPolicyOf() != polapi.DefaultApparelPolicy() {
		t.Fatalf("a policy that states none: %+v", p)
	}
	_, err = q.saveConfig(q.author, polapi.KindPricingPolicy, "policy.bad", 0, q.win.from, time.Time{},
		data(&polapi.ApparelPolicy{RequiredSampleStage: "bulk", SampleMissing: polapi.ApparelBlock, Unmeasured: polapi.ApparelBlock}))
	q.want(err, kernel.CodeSchemaInvalid)
}

// Design 1.3 (the composition half of APP-T02; the whole chain without CRM is the end-to-end unit's):
// the process registers the apparel implementation whether CRM is composed or not, and loads
// apparel.crm.bridge only with CRM. Without CRM nothing of CRM is composed for the plugin's sake.
func TestApparelCRMBridgeIsLoadedOnlyWithCRM(t *testing.T) {
	bridges := func(w *world) []string {
		t.Helper()
		reg, ok := w.c.Plugins.Get(plugin.ApparelPluginID)
		if !ok || reg.Cost == nil || reg.Quote == nil || w.c.Plugins.CostProviderFor(plugin.ProfileApparel) == nil {
			t.Fatalf("the apparel implementation is not registered: %+v", reg)
		}
		return reg.Bridges
	}
	if with := newWorld(t); with.c.CRM == nil || fmt.Sprint(bridges(with)) != "[apparel.crm.bridge]" {
		t.Fatalf("with CRM: bridges %v", bridges(with))
	}
	without := newWorldWith(t, bootstrap.PlatformConfig{DisableCRM: true})
	if without.c.CRM != nil || len(bridges(without)) != 0 {
		t.Fatalf("without CRM: CRM %v, bridges %v", without.c.CRM != nil, bridges(without))
	}
}

// Review finding 1 (ADR-BR-EXT-005): the activation guards the cost BOM its freeze sealed, whatever
// the activating actor may read in CST. The snapshot belongs to the costing team; an actor of the
// trade team sees the quote and not the snapshot; after the BOM is withdrawn his activation is
// refused as a company-wide actor's is. Before the fix it activated with APP-VAL-04 pass.
func TestApparelActivationGuardsTheSealedCostBOMWhateverTheActorReads(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	grant := func(id, scope, team string) context.Context {
		return q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: allPermissions, DataScope: authorizationScope(scope), Team: team})
	}
	costing, checker := grant("costing.1", "company", "costing"), grant("costing.2", "company", "costing")
	cells := []apparelCell{{sku: "sku.a1", color: "red", size: "M", qty: "120"}}
	scenario, rfq := q.apparelChain("a1", cells)
	q.approvedSample("sample.a1", "sku.a1", 1, catapi.StagePPSample)
	q.apparelBasis()
	bomVersion := q.verifiedBOM("bom.a1", cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.a1",
		Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingUniform,
			ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect,
			Supply: &cstapi.SupplyRef{Kind: supapi.KindSupplierOffer, ID: "offer.trim", Revision: 1}}}})
	scenario.CostBOMRef, scenario.SourcingMode = &cstapi.ScenarioBOMRef{BomID: "bom.a1", Revision: 1}, cstapi.SourcingCutMakeTrim
	_, err := q.c.CST.SaveScenario(costing, cstapi.SaveScenario{IdempotencyKey: q.key(), ScenarioID: "scenario.a1", Data: scenario})
	q.must(err)
	ev, err := q.evaluate(checker, "scenario.a1", 1)
	q.must(err)
	snap, err := q.freeze(checker, ev, 1)
	q.must(err)

	saved, err := q.saveQuote(q.author, "quote.a1", 0, q.quoteOn("a1", rfq, snap, cells))
	q.must(err)
	f, err := q.freezeQuote(q.author, "quote.a1", saved.RowVersion, 1)
	q.must(err)
	_, err = q.submit(q.author, "quote.a1", f.RowVersion, 1, "review.a1")
	q.must(err)
	decided, err := q.c.TRD.DecideReview(q.reviewer, q.approval("quote.a1", f.RowVersion+1, "review.a1", f.BusinessHash, "approval.a1"))
	q.must(err)

	// The premise: the trade team's actor sees the quote and reads nothing of the costing team's snapshot.
	sales := grant("sales.1", "team", "trade")
	ref := cstapi.CostSnapshotRef{SnapshotID: snap.SnapshotID, ResultHash: snap.ResultHash}
	seen, err := q.c.CST.ResolveSnapshots(sales, []cstapi.CostSnapshotRef{ref}, time.Now())
	q.must(err)
	if _, err = q.c.TRD.GetQuote(sales, "quote.a1"); err != nil || len(seen) != 0 {
		t.Fatalf("premise: sales reads the quote (%v) and %d snapshots", err, len(seen))
	}
	_, err = q.c.CST.WithdrawCostBOM(q.reviewer, cstapi.WithdrawCostBOM{IdempotencyKey: q.key(), BomID: "bom.a1", ExpectedVersion: bomVersion,
		Revision: 1, Reason: "口径作废"})
	q.must(err)
	_, err = q.c.TRD.Activate(sales, q.activateCmd("quote.a1", decided.RowVersion, 1, "approval.a1"))
	q.want(err, cstapi.CodeBOMUnverified)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.a1", decided.RowVersion, 1, "approval.a1"))
	q.want(err, cstapi.CodeBOMUnverified)
	if n := q.scalar(`SELECT count(*)::text FROM brant_trd.quote_plugin_snapshot WHERE quote_id = 'quote.a1' AND stage = 'activate'`); n != "0" {
		t.Fatalf("%s activation snapshots of a refused activation", n)
	}
}

// Review findings 2 and 4, and APP-D01 / APP-D03 through the whole path: under a policy that lets a
// reviewer accept a missing sample and an estimated parameter, each such finding is raised, needs
// the approval that restates it, and an approval covers the finding it saw and no other. The style's
// fabric width is an estimate although every BOM line is measured: APP-VAL-04 raises it. The line
// also names a fit sample that is missing; the reviewer accepts that; when the pp_sample approval
// is then revoked, "no approved pp_sample" on the same line is a finding nobody approved.
func TestApparelPolicyVariantsNeedApprovalOfEachFinding(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	q.policy = q.configure(q.author, q.reviewer, polapi.KindPricingPolicy, "policy.lenient", 0, q.win.from, time.Time{}, polapi.ConfigData{
		PricingPolicy: &polapi.PricingPolicy{Name: "lenient apparel policy", CalculationCurrency: "USD", MinimumMargin: "0.1", QuoteValidDays: 7,
			MaxFXAgeSeconds: 3600, TaxProfile: q.tax, Apparel: &polapi.ApparelPolicy{RequiredSampleStage: "pp_sample",
				SampleMissing: polapi.ApparelRequiresApproval, Unmeasured: polapi.ApparelRequiresApproval}}}, true)
	q.estimatedWidth = true
	cells := []apparelCell{{sku: "sku.p2", color: "red", size: "M", qty: "120"}}
	scenario, rfq := q.apparelChain("p2", cells)
	q.sku(q.author, "fabric.p2", true, "src.1")
	fabric := q.materialOffer("offer.fabricp2", "fabric.p2", "0.1", q.metre())
	q.verifiedBOM("bom.p2", cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.p2",
		Lines: []cstapi.CostBOMLine{fabricLine("fabric.p2", fabric, cstapi.GradingUniform, "0.5", true)}})
	ev, err := q.evaluatedWith(scenario, "bom.p2")
	q.must(err)
	view, err := q.c.CST.GetEvaluation(q.reviewer, ev.EvaluationID)
	q.must(err)
	if got := fmt.Sprint(view.Result.Estimate.Unmeasured); got != "[style:fabric_width]" {
		t.Fatalf("the estimate records %s as unmeasured", got)
	}
	snap, err := q.freeze(q.reviewer, ev, 1)
	q.must(err)
	pp := q.approvedSample("sample.p2", "sku.p2", 1, catapi.StagePPSample)

	d := q.quoteOn("p2", rfq, snap, cells)
	d.Lines[0].SampleStage = catapi.StageFit
	saved, err := q.saveQuote(q.author, "quote.p2", 0, d)
	q.must(err)
	f, err := q.freezeQuote(q.author, "quote.p2", saved.RowVersion, 1)
	q.must(err)
	s := snapshotOf(t, q.getQuote("quote.p2"), 1, "freeze")
	var needs []string
	for _, x := range s.Findings {
		if x.Verdict == "requires_approval" {
			needs = append(needs, x.RuleID+"/"+x.Subject+"/"+x.Code)
		}
	}
	if s.Verdict != "requires_approval" || fmt.Sprint(s.ApprovalRuleIDs) != "[APP-VAL-03 APP-VAL-04]" ||
		fmt.Sprint(needs) != "[APP-VAL-03/fit/SAMPLE_APPROVAL_REQUIRED APP-VAL-04/unmeasured:style:fabric_width/BOM_UNVERIFIED]" ||
		s.CostBasis == nil || fmt.Sprint(s.CostBasis.UnmeasuredInputs) != "[style:fabric_width]" {
		t.Fatalf("freeze snapshot %+v, findings %v", s, needs)
	}
	_, err = q.submit(q.author, "quote.p2", f.RowVersion, 1, "review.p2")
	q.must(err)
	approve := q.approval("quote.p2", f.RowVersion+1, "review.p2", f.BusinessHash, "approval.p2")
	approve.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: s.SnapshotSHA256, RuleIDs: []string{"APP-VAL-03"}}
	_, err = q.c.TRD.DecideReview(q.reviewer, approve)
	q.want(err, trdapi.CodeApprovalReferenceMismatch) // the estimated width is not approved by silence
	approve.IdempotencyKey = q.key()
	approve.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: s.SnapshotSHA256, RuleIDs: []string{"APP-VAL-03", "APP-VAL-04"}}
	decided, err := q.c.TRD.DecideReview(q.reviewer, approve)
	q.must(err)

	_, err = q.c.CAT.RevokeSample(q.reviewer, catapi.RevokeSample{IdempotencyKey: q.key(), SampleApprovalID: "sample.p2",
		ExpectedVersion: pp.RowVersion, Reason: "面料变更"})
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.p2", decided.RowVersion, 1, "approval.p2"))
	q.want(err, trdapi.CodeApprovalStale)
}

// Design 7.1 (a quote frozen before plugin.enter_readonly is still activated while the plugin
// drains; nothing new is frozen), and review finding 5 through a quote: a substitution with a cost
// delta requested between freeze and activation blocks the activation.
func TestApparelActivationWhileThePluginDrainsAndAfterASubstitutionRequest(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	d := q.apparelData()
	approved := func(id string) trdapi.ReviewReceipt {
		t.Helper()
		saved, err := q.saveQuote(q.author, id, 0, d)
		q.must(err)
		f, err := q.freezeQuote(q.author, id, saved.RowVersion, 1)
		q.must(err)
		_, err = q.submit(q.author, id, f.RowVersion, 1, "review."+id)
		q.must(err)
		decided, err := q.c.TRD.DecideReview(q.reviewer, q.approval(id, f.RowVersion+1, "review."+id, f.BusinessHash, "approval."+id))
		q.must(err)
		return decided
	}
	first, second := approved("quote.d1"), approved("quote.d2")
	draft, err := q.saveQuote(q.author, "quote.d3", 0, d)
	q.must(err)
	_, err = q.c.EXT.EnterReadOnly(q.author, plugin.EnterReadOnlyPlugin{IdempotencyKey: q.key(), PluginID: plugin.ApparelPluginID})
	q.must(err)
	if _, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.d1", first.RowVersion, 1, "approval.quote.d1")); err != nil {
		t.Fatalf("activation while the plugin drains: %v", err)
	}
	if s := snapshotOf(t, q.getQuote("quote.d1"), 1, "activate"); s.Verdict != "pass" || s.CostBasis == nil || s.CostBasis.BomID != "bom.apparel" {
		t.Fatalf("activation snapshot %+v", s)
	}
	_, err = q.freezeQuote(q.author, "quote.d3", draft.RowVersion, 1)
	q.want(err, plugin.CodePluginNotEnabled)

	// bom.apparel was verified at root version 2. The request moves the cost and has no sample impact.
	_, err = q.c.CST.RequestSubstitution(q.author, cstapi.RequestSubstitution{IdempotencyKey: q.key(), BomID: "bom.apparel", ExpectedVersion: 2,
		SubstitutionID: "sub.trim", OriginalLineID: "T1", OriginalMaterialCode: "trim.1", SubstituteMaterialCode: "trim.2", ApplicableQuantity: "6",
		TargetSpecRevision: 1, CostDeltaMinor: "500", Currency: "USD", MinorUnits: 2, Reason: "辅料停产"})
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.d2", second.RowVersion, 1, "approval.quote.d2"))
	q.want(err, cstapi.CodeBOMSubstitutionUnapproved)
}

// Owner decision 2026-11-26: an apparel scenario states how the garment is sourced and the cost
// follows from that. full_package: the cost is what the supply conditions say, and the cost BOM,
// still cited, guarded and estimated, contributes no component (design test APP-T01's figures:
// 960.00 sold, 660.00 cost, 300.00 profit). cut_make_trim: the purchase price is the processing fee
// and the BOM's components are added; a labor_cm line would count the labour twice. The mode is in
// the evaluation, in its hashes and in the cost basis the quote seals. No default, no inference.
func TestApparelSourcingModeDecidesWhatTheCostBOMCosts(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()

	// The fixture's apparel quote is a full package: 120 × 5.00 and 60.00 freight, nothing from the BOM.
	d := q.apparelData()
	fixture := q.snapshot(q.apparelSnap.SnapshotID)
	if fixture.TotalMinor != "66000" {
		t.Fatalf("the full-package fixture costs %s, not 660.00", fixture.TotalMinor)
	}
	view, err := q.c.CST.GetEvaluation(q.reviewer, fixture.EvaluationID)
	q.must(err)
	est := view.Result.Estimate
	if est == nil || est.SourcingMode != cstapi.SourcingFullPackage || est.BOM.BomID != "bom.apparel" || len(est.Usages) != 1 ||
		est.Usages[0].SourceLineID != "T1" || est.Usages[0].Usage != "6" || est.Usages[0].Unit != "M" {
		t.Fatalf("the estimate of a full package: %+v", est)
	}
	fromBOM := func(r cstapi.EvaluationResult) int {
		n := 0
		for _, c := range r.Components {
			if c.Source.Kind == "cost_bom" {
				n++
			}
		}
		return n
	}
	bound := func(v cstapi.EvaluationView, context, id string) bool {
		return slices.ContainsFunc(v.Inputs, func(b cstapi.BoundInput) bool { return b.Context == context && b.ID == id && b.Use == cstapi.UseInput })
	}
	// The BOM is still a guarded input; its material prices are not read, so the trim's offer is none.
	if fromBOM(view.Result) != 0 || !bound(view, cstapi.InputFromCST, "bom.apparel") || bound(view, cstapi.InputFromSUP, "offer.trim") {
		t.Fatalf("full package: %d components of the BOM, inputs %+v", fromBOM(view.Result), view.Inputs)
	}
	saved, err := q.saveQuote(q.author, "quote.full", 0, d)
	q.must(err)
	_, err = q.freezeQuote(q.author, "quote.full", saved.RowVersion, 1)
	q.must(err)
	quoted := q.getQuote("quote.full")
	if calc := quoted.Revisions[0].Calculation; calc == nil || calc.NetMinor != "96000" || calc.CostMinor != "66000" || calc.ProfitMinor != "30000" {
		t.Fatalf("APP-T01's 960.00 / 660.00 / 300.00: %+v", quoted.Revisions[0].Calculation)
	}
	if basis := snapshotOf(t, quoted, 1, "freeze").CostBasis; basis == nil || basis.SourcingMode != cstapi.SourcingFullPackage || basis.BomID != "bom.apparel" {
		t.Fatalf("the sealed cost basis: %+v", basis)
	}

	// One chain, one BOM (a fabric under its dye house's minimum), both modes.
	scenario, _ := q.apparelChain("sm", []apparelCell{{sku: "sku.sm", color: "red", size: "M", qty: "120"}})
	q.sku(q.author, "fabric.sm", true, "src.1")
	fabric := q.materialOffer("offer.fabricsm", "fabric.sm", "2", q.metre())
	dye := cstapi.CostBOMSurcharge{SurchargeID: "dye", Kind: cstapi.SurchargeDyeLot, Scope: cstapi.SurchargePerColor, MaterialCode: "fabric.sm",
		MCQThreshold: "300", MCQUnit: "M", AmountMinor: "20000", Currency: "USD", MinorUnits: 2, Allocation: cstapi.AllocationQty}
	data := cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.sm",
		Lines: []cstapi.CostBOMLine{fabricLine("fabric.sm", fabric, cstapi.GradingUniform, "1.5", true)}, Surcharges: []cstapi.CostBOMSurcharge{dye}}
	q.verifiedBOM("bom.sm", data)
	scenario.CostBOMRef = &cstapi.ScenarioBOMRef{BomID: "bom.sm", Revision: 1}

	// No default and no inference: an apparel scenario without a mode is refused.
	_, err = q.evaluated(scenario)
	if code(err) != cstapi.CodeCostInputNotReady || path(err) != "/args/data/sourcing_mode" {
		t.Fatalf("an apparel scenario without a sourcing mode: %s at %s", code(err), path(err))
	}
	scenario.SourcingMode = cstapi.SourcingFullPackage
	full, err := q.evaluated(scenario)
	q.must(err)
	fullView, err := q.c.CST.GetEvaluation(q.reviewer, full.EvaluationID)
	q.must(err)
	fe := fullView.Result.Estimate
	// 180 M is under the minimum of 300 M: told, not charged; the cost is the offer's and the freight.
	if full.TotalMinor != "66000" || fromBOM(fullView.Result) != 0 || fe.SourcingMode != cstapi.SourcingFullPackage || len(fe.Usages) != 1 ||
		fe.Usages[0].Usage != "180" || len(fe.Minimums) != 1 || !fe.Minimums[0].Triggered || fe.Minimums[0].Usage != "180" ||
		fe.Minimums[0].Threshold != "300" || fe.Minimums[0].ColorCode != "red" || bound(fullView, cstapi.InputFromSUP, "offer.fabricsm") {
		t.Fatalf("full package: total %s, estimate %+v", full.TotalMinor, fe)
	}
	scenario.SourcingMode = cstapi.SourcingCutMakeTrim
	cmt, err := q.evaluated(scenario)
	q.must(err)
	cmtView, err := q.c.CST.GetEvaluation(q.reviewer, cmt.EvaluationID)
	q.must(err)
	// The same fee and freight, plus 180 M at 2.00 and the 200.00 surcharge.
	if cmt.TotalMinor != "122000" || fromBOM(cmtView.Result) != 2 || cmtView.Result.Estimate.SourcingMode != cstapi.SourcingCutMakeTrim ||
		!bound(cmtView, cstapi.InputFromSUP, "offer.fabricsm") {
		t.Fatalf("cut make trim: total %s, %d components of the BOM", cmt.TotalMinor, fromBOM(cmtView.Result))
	}
	if cmt.ResultHash == full.ResultHash || cmt.InputHash == full.InputHash {
		t.Fatal("the two modes hash alike")
	}

	// cut_make_trim: the labour is the purchase price; a labor_cm line of the BOM is refused. The
	// same BOM is read without objection for a full package, where nothing of it is cost.
	labour := data
	labour.Surcharges = nil
	labour.Lines = append([]cstapi.CostBOMLine{}, data.Lines...)
	labour.Lines = append(labour.Lines, cstapi.CostBOMLine{LineID: "cm", MaterialKind: cstapi.MaterialLabor, MaterialCode: "cm.basic", Unit: "PCS",
		GradingMode: cstapi.GradingUniform, ConsumptionPerUnit: "1", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect})
	q.verifiedBOM("bom.sm.labour", labour)
	scenario.CostBOMRef = &cstapi.ScenarioBOMRef{BomID: "bom.sm.labour", Revision: 1}
	_, err = q.evaluated(scenario)
	q.want(err, cstapi.CodeChargeDoubleCount)
	scenario.SourcingMode = cstapi.SourcingFullPackage
	if again, err := q.evaluated(scenario); err != nil || again.TotalMinor != "66000" {
		t.Fatalf("a full package with a labour line in its BOM: %v, %s", err, again.TotalMinor)
	}

	// A generic scenario that states a sourcing mode is refused, as one that cites a cost BOM is.
	generic := q.scenario("offer.1", "log.1")
	generic.SourcingMode = cstapi.SourcingFullPackage
	_, err = q.evaluated(generic)
	if code(err) != plugin.CodeDocumentProfileMismatch || path(err) != "/args/data/sourcing_mode" {
		t.Fatalf("a generic scenario with a sourcing mode: %s at %s", code(err), path(err))
	}
	generic.SourcingMode = "subcontract"
	_, err = q.saveScenario(q.author, "scenario.badmode", 0, generic)
	q.want(err, kernel.CodeSchemaInvalid)
}
