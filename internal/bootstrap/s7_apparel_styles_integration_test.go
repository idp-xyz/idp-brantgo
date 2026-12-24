//go:build integration

package bootstrap_test

import (
	"maps"
	"slices"
	"testing"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// One apparel inquiry for several styles (design chapter 11, NB-03) on PostgreSQL 16: the scenario
// cites one cost BOM for each style, every demand line is estimated from that of its own style, and
// the quote on the frozen snapshot is held to all of them, at its freeze and at its activation.

// twoStyles makes apparel chain s of a T-shirt (item.<s>: L1 M and L3 L, red) and trousers
// (item.<s>.b: L2 M, navy) with an approved pp_sample of each SKU, and their verified cost BOMs
// bom.<s> and bom.<s>.b. Both cost BOMs have a fabric line "shell" of the same fabric at 2.00 USD a
// metre and, when dyed, a dye lot minimum "dye" of 100.00 USD under 300 metres.
func (q *trdWorld) twoStyles(s string, dyed bool) (cstapi.ScenarioData, []apparelCell, int64) {
	q.t.Helper()
	cells := []apparelCell{{sku: "sku." + s + ".tee.m", color: "red", size: "M", qty: "200"}, {sku: "sku." + s + ".pants.m", color: "navy", size: "M", qty: "50", style: "b"},
		{sku: "sku." + s + ".tee.l", color: "red", size: "L", qty: "40"}}
	scenario, rfq := q.apparelChain(s, cells)
	for _, c := range cells {
		q.approvedSample("sample."+c.sku, c.sku, 1, catapi.StagePPSample)
	}
	q.sku(q.author, "fabric."+s, true, "src.1")
	fabric := q.materialOffer("offer.fabric."+s, "fabric."+s, "2", q.metre())
	dye := cstapi.CostBOMSurcharge{SurchargeID: "dye", Kind: cstapi.SurchargeDyeLot, Scope: cstapi.SurchargePerColor, MaterialCode: "fabric." + s,
		MCQThreshold: "300", MCQUnit: "M", AmountMinor: "10000", Currency: "USD", MinorUnits: 2, Allocation: cstapi.AllocationQty}
	bom := func(item string, grades ...cstapi.SizeGrade) cstapi.CostBOMData {
		d := cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: item,
			Lines: []cstapi.CostBOMLine{fabricLine("fabric."+s, fabric, cstapi.GradingSized, "1.5", true, grades...)}}
		if dyed {
			d.Surcharges = []cstapi.CostBOMSurcharge{dye}
		}
		return d
	}
	q.verifiedBOM("bom."+s, bom("item."+s, cstapi.SizeGrade{SizeCode: "M", ConsumptionPerUnit: "1.5"}, cstapi.SizeGrade{SizeCode: "L", ConsumptionPerUnit: "2"}))
	q.verifiedBOM("bom."+s+".b", bom("item."+s+".b", cstapi.SizeGrade{SizeCode: "M", ConsumptionPerUnit: "1.2"}))
	return scenario, cells, rfq
}

func TestAnApparelInquiryOfTwoStyles(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	scenario, cells, rfq := q.twoStyles("nb3", true)
	const further = "/args/data/further_cost_bom_refs"
	refused := func(err error, want, path string) {
		t.Helper()
		q.want(err, want)
		if rej, _ := kernel.AsRejection(err); rej.Fields[0].Path != path {
			t.Fatalf("refused at %s, want %s: %s", rej.Fields[0].Path, path, rej.Fields[0].Reason)
		}
	}
	with := func(boms ...string) cstapi.ScenarioData {
		d := scenario
		for _, id := range boms {
			d.FurtherCostBOMRefs = append(d.FurtherCostBOMRefs, cstapi.ScenarioBOMRef{BomID: id, Revision: 1})
		}
		return d
	}
	// One cost BOM is of one style: the trousers' line is no cell of the T-shirt.
	_, err := q.evaluatedWith(scenario, "bom.nb3")
	refused(err, kernel.CodeReferenceInvalid, "/args/data/cost_bom_ref")
	unknown := with("bom.nb3.b", "bom.unknown")
	unknown.CostBOMRef, unknown.SourcingMode = &cstapi.ScenarioBOMRef{BomID: "bom.nb3", Revision: 1}, cstapi.SourcingCutMakeTrim
	_, err = q.saveScenario(q.author, "scenario.nb3.unknown", 0, unknown)
	refused(err, kernel.CodeReferenceInvalid, further+"/1")
	// Two cost BOMs of one style, and a cost BOM of a style nobody asked for.
	short := cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.nb3", Lines: []cstapi.CostBOMLine{
		fabricLine("fabric.nb3", supapi.SupplyConditionRef{Kind: supapi.KindSupplierOffer, ID: "offer.fabric.nb3", Revision: 1}, cstapi.GradingUniform, "1.5", true)}}
	q.verifiedBOM("bom.nb3.again", short)
	_, err = q.evaluatedWith(with("bom.nb3.again", "bom.nb3.b"), "bom.nb3")
	refused(err, kernel.CodeReferenceInvalid, further+"/0")

	ev, err := q.evaluatedWith(with("bom.nb3.b"), "bom.nb3")
	q.must(err)
	// 290 pieces at 5.00 and 60.00 freight; the T-shirt uses 200 × 1.5 + 40 × 2 = 380 M and reaches
	// the minimum; the trousers use 50 × 1.2 = 60 M and carry 100.00: 440 M at 2.00 in all.
	if ev.TotalMinor != "249000" || ev.VerificationStatus != cstapi.VerificationVerified || ev.ComparisonStatus != cstapi.ComparisonComparable {
		t.Fatalf("evaluation %+v", ev)
	}
	view, err := q.c.CST.GetEvaluation(q.reviewer, ev.EvaluationID)
	q.must(err)
	r := view.Result
	if r.Estimate == nil || r.Estimate.BOM.BomID != "bom.nb3" || len(r.Estimate.Lines) != 2 || len(r.FurtherEstimates) != 1 ||
		r.FurtherEstimates[0].BOM.BomID != "bom.nb3.b" || r.FurtherEstimates[0].StyleID != "item.nb3.b" || len(r.FurtherEstimates[0].Lines) != 1 ||
		r.FurtherEstimates[0].Lines[0] != (cstapi.EstimatedLine{LineID: "L2", SkuID: "sku.nb3.pants.m", ColorCode: "navy", SizeCode: "M"}) {
		t.Fatalf("estimates %+v and %+v", r.Estimate, r.FurtherEstimates)
	}
	shell, trousers, dye := componentOf(t, r, "bom:shell"), componentOf(t, r, "2/bom:shell"), componentOf(t, r, "2/surcharge:dye:navy")
	if shell.AmountMinor != "76000" || len(shell.Allocations) != 2 || trousers.AmountMinor != "12000" || trousers.Source.ID != "bom.nb3.b" ||
		dye.AmountMinor != "10000" || len(dye.Allocations) != 1 || dye.Allocations[0].LineID != "L2" ||
		slices.ContainsFunc(r.Components, func(c cstapi.CostComponent) bool { return c.ComponentID == "surcharge:dye:red" }) {
		t.Fatalf("components %+v, %+v, %+v", shell, trousers, dye)
	}
	totals := map[string]string{}
	for _, l := range r.Lines {
		totals[l.LineID] = l.AmountMinor
	}
	// L1 1000.00 + 600.00, L2 250.00 + 120.00 + 100.00, L3 200.00 + 160.00; the freight is on L1.
	if want := map[string]string{"L1": "166000", "L2": "47000", "L3": "36000"}; !maps.Equal(totals, want) {
		t.Fatalf("line totals %v", totals)
	}
	for _, id := range []string{"bom.nb3", "bom.nb3.b"} {
		if !slices.ContainsFunc(view.Inputs, func(b cstapi.BoundInput) bool { return b.Kind == "cost_bom" && b.ID == id && b.Use == cstapi.UseInput }) {
			t.Fatalf("%s is not a bound input", id)
		}
	}
	snap, err := q.freeze(q.reviewer, ev, 1)
	q.must(err)
	// The lists say that the costing cites one cost BOM more than the one they name.
	list, err := q.c.CST.ListSnapshots(q.reviewer, cstapi.SnapshotListQuery{RfqID: "rfq.nb3"})
	q.must(err)
	if len(list.Snapshots) != 1 || list.Snapshots[0].CostBomID != "bom.nb3" || list.Snapshots[0].FurtherCostBoms == nil || *list.Snapshots[0].FurtherCostBoms != 1 {
		t.Fatalf("snapshot list %+v", list.Snapshots)
	}
	scenarios, err := q.c.CST.ListScenarios(q.reviewer, cstapi.ScenarioListQuery{RfqID: "rfq.nb3", Status: "frozen"})
	q.must(err)
	if len(scenarios.Scenarios) != 1 || scenarios.Scenarios[0].FurtherCostBoms != 1 {
		t.Fatalf("scenario list %+v", scenarios.Scenarios)
	}

	// The quote is held to the cost BOM and the style of each line, and may cite either cost BOM.
	d := q.quoteOn("nb3", rfq, snap, cells)
	d.CostBOMRef = &trdapi.CostBOMRef{BomID: "bom.nb3.b", Revision: 1}
	for i := range d.Lines {
		d.Lines[i].UnitPrice = "15.0000"
	}
	saved, err := q.saveQuote(q.author, "quote.nb3", 0, d)
	q.must(err)
	frozen, err := q.freezeQuote(q.author, "quote.nb3", saved.RowVersion, 1)
	q.must(err)
	sealed := snapshotOf(t, q.getQuote("quote.nb3"), 1, "freeze")
	if sealed.Verdict != "pass" || sealed.CostBasis == nil || sealed.CostBasis.BomID != "bom.nb3" || sealed.CostBasis.StyleItemID != "item.nb3" ||
		len(sealed.CostBasis.FurtherStyles) != 1 || sealed.CostBasis.FurtherStyles[0].BomID != "bom.nb3.b" ||
		sealed.CostBasis.FurtherStyles[0].StyleItemID != "item.nb3.b" || sealed.CostBasis.FurtherStyles[0].ContentSHA256 == "" {
		t.Fatalf("sealed cost basis %+v", sealed.CostBasis)
	}
	other := d
	other.CostBOMRef = &trdapi.CostBOMRef{BomID: "bom.nb3.again", Revision: 1}
	saved, err = q.saveQuote(q.author, "quote.nb3.other", 0, other)
	q.must(err)
	_, err = q.freezeQuote(q.author, "quote.nb3.other", saved.RowVersion, 1)
	refused(err, kernel.CodeReferenceInvalid, "/args/data/cost_bom_ref")

	// A second quote on the same snapshot is activated while both cost BOMs are verified.
	approved := func(id string, f trdapi.FreezeReceipt) int64 {
		t.Helper()
		_, err := q.submit(q.author, id, f.RowVersion, 1, "review."+id)
		q.must(err)
		decided, err := q.c.TRD.DecideReview(q.reviewer, q.approval(id, f.RowVersion+1, "review."+id, f.BusinessHash, "approval."+id))
		q.must(err)
		return decided.RowVersion
	}
	d.CostBOMRef = nil
	saved, err = q.saveQuote(q.author, "quote.nb3.live", 0, d)
	q.must(err)
	live, err := q.freezeQuote(q.author, "quote.nb3.live", saved.RowVersion, 1)
	q.must(err)
	version := approved("quote.nb3.live", live)
	if _, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.nb3.live", version, 1, "approval.quote.nb3.live")); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if a := q.goal(q.author, trdapi.GoalQuoteReady, "quote.nb3.live"); a.Outcome != trdapi.AnswerSatisfied {
		t.Fatalf("goal of the active quote %+v", a)
	}

	// The second style's cost BOM is withdrawn: neither a new evaluation nor the activation of the
	// quote frozen before goes on, whatever the first style's says.
	version = approved("quote.nb3", frozen)
	_, err = q.c.CST.WithdrawCostBOM(q.reviewer, cstapi.WithdrawCostBOM{IdempotencyKey: q.key(), BomID: "bom.nb3.b", ExpectedVersion: 2, Revision: 1, Reason: "口径作废"})
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.nb3", version, 1, "approval.quote.nb3"))
	refused(err, cstapi.CodeBOMUnverified, "/data/cost_bom_ref")
	_, err = q.evaluatedWith(with("bom.nb3.b"), "bom.nb3")
	refused(err, cstapi.CodeBOMUnverified, further+"/0")
}

// A style that is confirmed again after the cost was estimated makes the quote's lines of that style
// stale, and a substitution with sample impact in one style's cost BOM asks for new samples of that
// style's lines alone.
func TestEachStyleOfAnInquiryIsJudgedOnItsOwn(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	scenario, cells, rfq := q.twoStyles("nb3s", false)
	// The trousers' fabric is substituted with sample impact before the costing.
	_, err := q.c.CST.RequestSubstitution(q.author, cstapi.RequestSubstitution{IdempotencyKey: q.key(), BomID: "bom.nb3s.b", ExpectedVersion: 2,
		SubstitutionID: "sub.nb3s", OriginalLineID: "shell", OriginalMaterialCode: "fabric.nb3s", SubstituteMaterialCode: "fabric.nb3s.alt",
		ApplicableQuantity: "60", TargetSpecRevision: 1, CostDeltaMinor: "0", Currency: "USD", MinorUnits: 2, SampleImpact: true, SubstituteMeasured: true,
		SubstituteEvidenceID: "src.1", Reason: "面料停产，替代面料手感不同，须重新确认产前样"})
	q.must(err)
	_, err = q.c.CST.DecideSubstitution(q.reviewer, cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom.nb3s.b", ExpectedVersion: 3,
		SubstitutionID: "sub.nb3s", Decision: cstapi.DecisionApprove})
	q.must(err)
	scenario.SourcingMode = cstapi.SourcingFullPackage // the substitute has no supply price; the usage is told, not costed
	scenario.FurtherCostBOMRefs = []cstapi.ScenarioBOMRef{{BomID: "bom.nb3s.b", Revision: 2}}
	ev, err := q.evaluatedWith(scenario, "bom.nb3s")
	q.must(err)
	snap, err := q.freeze(q.reviewer, ev, 1)
	q.must(err)
	d := q.quoteOn("nb3s", rfq, snap, cells)
	freeze := func(id string) error {
		t.Helper()
		saved, err := q.saveQuote(q.author, id, 0, d)
		q.must(err)
		_, err = q.freezeQuote(q.author, id, saved.RowVersion, 1)
		return err
	}
	err = freeze("quote.nb3s.old")
	q.want(err, catapi.CodeSampleApprovalRequired)
	if rej, _ := kernel.AsRejection(err); rej.Fields[0].Path != "/args/data/lines/1/sample_stage" {
		t.Fatalf("the sample asked for is at %s", rej.Fields[0].Path)
	}
	// A new sample of the trousers: the T-shirt's samples, approved before the substitution, stand.
	old, err := q.c.CAT.GetSampleApproval(q.author, "sample.sku.nb3s.pants.m")
	q.must(err)
	q.newSample("sample.sku.nb3s.pants.m", "sku.nb3s.pants.m", old.RootVersion)
	if err = freeze("quote.nb3s"); err != nil {
		t.Fatalf("freeze with the trousers sampled again: %v", err)
	}
	// The trousers' style is confirmed again with the same matrix and another fabric width.
	item, err := q.c.CAT.GetItem(q.author, "item.nb3s.b")
	q.must(err)
	param := func(value, unit string) catapi.MeasuredValue {
		return catapi.MeasuredValue{Value: value, Unit: unit, Measured: true, SourceEvidenceID: "src.1"}
	}
	again, err := q.c.CAT.SaveItem(q.author, catapi.SaveItem{IdempotencyKey: q.key(), ItemID: "item.nb3s.b", ExpectedVersion: item.RootVersion,
		DocumentProfile: catapi.ProfileApparel, StyleCode: "ST.nb3s.b", FabricComposition: "棉针织", FabricWidth: param("145", catapi.UnitCentimetre),
		FabricGSM: param("180", catapi.UnitGSM), WarpShrinkage: param("3", catapi.UnitPercent), WeftShrinkage: param("2", catapi.UnitPercent),
		DyeLotPolicy: catapi.DyeLotNone, SizeChartEvidenceID: "src.1",
		Variants: []catapi.ItemVariant{{ColorCode: "navy", SizeCode: "M", SkuID: "sku.nb3s.pants.m", SpecRevision: 1}}})
	q.must(err)
	_, err = q.c.CAT.ConfirmItem(q.reviewer, catapi.ConfirmItem{IdempotencyKey: q.key(), ItemID: "item.nb3s.b", ExpectedVersion: again.RowVersion,
		Revision: 2, EvidenceIDs: []string{"src.1"}})
	q.must(err)
	err = freeze("quote.nb3s.restyled")
	q.want(err, trdapi.CodeReferenceStale)
	if rej, _ := kernel.AsRejection(err); rej.Fields[0].Path != "/args/data/cost_snapshot_ref" {
		t.Fatalf("refused at %s", rej.Fields[0].Path)
	}
}
