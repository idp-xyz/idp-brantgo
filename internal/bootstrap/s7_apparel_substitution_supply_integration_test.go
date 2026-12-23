//go:build integration

package bootstrap_test

import (
	"slices"
	"testing"

	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// A substitution leads to a cost BOM that can be priced (apparel plugin design 4.3, NB-05) on
// PostgreSQL 16: the request names the verified supply condition that prices the substitute, and
// the revision the approval appends binds the substitute, that condition and the surcharges of the
// material it replaces together.

// APP-T12's order and cost BOM (320 pieces, 480 M of fabric at 2.00 USD, a dye lot minimum of 300 M
// a colour that blue's 180 M misses, a pattern fee): the fabric is replaced by one of 2.50 USD, and
// the revision the approval writes is costed at once. What was costed before stays as it was. A
// substitution that names no condition is approved as before, and its revision is not priced.
func TestAnApprovedSubstitutionIsPricedFromTheConditionItNames(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	scenario, _ := q.apparelChain("sp", []apparelCell{{sku: "sku.sp.rs", color: "red", size: "S", qty: "100"}, {sku: "sku.sp.rm", color: "red", size: "M", qty: "100"},
		{sku: "sku.sp.bs", color: "blue", size: "S", qty: "70"}, {sku: "sku.sp.bm", color: "blue", size: "M", qty: "33"},
		{sku: "sku.sp.bl", color: "blue", size: "L", qty: "17"}})
	q.sku(q.author, "fabric.old", true, "src.1")
	q.sku(q.author, "fabric.new", true, "src.1")
	old := q.materialOffer("offer.old", "fabric.old", "2", q.metre())
	replacement := q.materialOffer("offer.new", "fabric.new", "2.5", q.metre())
	data := cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.sp",
		Lines: []cstapi.CostBOMLine{fabricLine("fabric.old", old, cstapi.GradingUniform, "1.5", true)},
		Surcharges: []cstapi.CostBOMSurcharge{{SurchargeID: "dye", Kind: cstapi.SurchargeDyeLot, Scope: cstapi.SurchargePerColor, MaterialCode: "fabric.old",
			MCQThreshold: "300", MCQUnit: "M", AmountMinor: "20000", Currency: "USD", MinorUnits: 2, Allocation: cstapi.AllocationQty},
			{SurchargeID: "pattern", Kind: cstapi.SurchargePattern, Scope: cstapi.SurchargePerStyle, AmountMinor: "12000", Currency: "USD", MinorUnits: 2,
				Allocation: cstapi.AllocationQty}}}
	version := q.verifiedBOM("bom.sp", data)
	before, err := q.evaluatedWith(scenario, "bom.sp")
	q.must(err)
	snapshot, err := q.freeze(q.reviewer, before, 1)
	q.must(err)
	if before.TotalMinor != "294000" {
		t.Fatalf("total before the substitution %s", before.TotalMinor)
	}

	request := cstapi.RequestSubstitution{IdempotencyKey: q.key(), BomID: "bom.sp", ExpectedVersion: version, SubstitutionID: "sub.sp", OriginalLineID: "shell",
		OriginalMaterialCode: "fabric.old", SubstituteMaterialCode: "fabric.new", ApplicableQuantity: "480", TargetSpecRevision: 1, CostDeltaMinor: "24000",
		Currency: "USD", MinorUnits: 2, SubstituteMeasured: true, SubstituteEvidenceID: "src.1", Reason: "面料停产",
		SubstituteSupply: &cstapi.SupplyRef{Kind: replacement.Kind, ID: replacement.ID, Revision: replacement.Revision}}
	requested, err := q.c.CST.RequestSubstitution(q.author, request)
	q.must(err)
	replay, err := q.c.CST.RequestSubstitution(q.author, request)
	q.must(err)
	if !replay.Replayed {
		t.Fatalf("the same request again: %+v", replay)
	}
	if err = q.exec("company.A", `UPDATE brant_cst.cost_bom_substitution SET status = 'approved', decided_by_kind = 'human', decided_by_id = 'reviewer',
		decided_at = now(), authority_epoch = 1, decided_revision = 2, substitute_supply_id = 'offer.old' WHERE substitution_id = 'sub.sp'`); err == nil {
		t.Fatal("a decision rewrote the supply condition of the request")
	}
	_, err = q.c.CST.DecideSubstitution(q.reviewer, cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom.sp", ExpectedVersion: requested.RowVersion,
		SubstitutionID: "sub.sp", Decision: cstapi.DecisionApprove})
	q.must(err)

	v, err := q.c.CST.GetCostBOM(q.author, "bom.sp")
	q.must(err)
	first, second := v.Revisions[0], v.Revisions[1]
	if v.ActiveRevision != 2 || second.Lines[0].MaterialCode != "fabric.new" || second.Lines[0].Supply == nil || second.Lines[0].Supply.ID != "offer.new" ||
		second.Surcharges[0].MaterialCode != "fabric.new" || second.Surcharges[1].MaterialCode != "" {
		t.Fatalf("the revision of the substitution %+v", second)
	}
	if first.Lines[0].MaterialCode != "fabric.old" || first.Lines[0].Supply.ID != "offer.old" || first.Surcharges[0].MaterialCode != "fabric.old" ||
		first.ContentSHA256 == second.ContentSHA256 {
		t.Fatalf("the replaced revision %+v", first)
	}
	if s := v.Substitutions[0]; s.SubstituteSupply == nil || *s.SubstituteSupply != *request.SubstituteSupply {
		t.Fatalf("the substitution as the read shows it %+v", s)
	}

	// 480 M cost 0.50 more each than before; blue's lot and the pattern cost what they did.
	scenario.CostBOMRef, scenario.SourcingMode = &cstapi.ScenarioBOMRef{BomID: "bom.sp", Revision: 2}, cstapi.SourcingCutMakeTrim
	after, err := q.evaluated(scenario)
	q.must(err)
	if after.TotalMinor != "318000" {
		t.Fatalf("total after the substitution %s", after.TotalMinor)
	}
	result := q.evaluation(after.EvaluationID).Result
	if c := componentOf(t, result, "surcharge:dye:blue"); c.AmountMinor != "20000" {
		t.Fatalf("blue's surcharge on the substitute %+v", c)
	}
	if !slices.ContainsFunc(result.Estimate.Triggers, func(x cstapi.EstimatedTrigger) bool {
		return x.ComponentID == "surcharge:dye:blue" && x.Usage == "180" && x.Threshold == "300"
	}) {
		t.Fatalf("the dye lot minimum does not count the substitute: %+v", result.Estimate.Triggers)
	}
	_, err = q.freeze(q.reviewer, after, 1)
	q.must(err)
	if s, err := q.c.CST.GetSnapshot(q.reviewer, snapshot.SnapshotID); err != nil || s.ResultHash != snapshot.ResultHash || s.Result.TotalMinor != "294000" {
		t.Fatalf("the cost frozen before the substitution %+v %v", s.Result.TotalMinor, err)
	}

	// Without a condition the material alone changes, and the revision is not priced.
	data.Surcharges = nil
	version = q.verifiedBOM("bom.bare", data)
	bare := request
	bare.IdempotencyKey, bare.BomID, bare.ExpectedVersion, bare.SubstitutionID, bare.SubstituteSupply = q.key(), "bom.bare", version, "sub.bare", nil
	requested, err = q.c.CST.RequestSubstitution(q.author, bare)
	q.must(err)
	_, err = q.c.CST.DecideSubstitution(q.reviewer, cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom.bare", ExpectedVersion: requested.RowVersion,
		SubstitutionID: "sub.bare", Decision: cstapi.DecisionApprove})
	q.must(err)
	scenario.CostBOMRef = &cstapi.ScenarioBOMRef{BomID: "bom.bare", Revision: 2}
	_, err = q.evaluated(scenario)
	refusal(t, "a substitution without a condition", err, kernel.CodeReferenceInvalid, "/args/data/cost_bom_ref/lines/shell/supply_ref", "not exactly one line for material fabric.new")
}

// The condition is read when the substitution is requested and again when it is approved: it is one
// the caller sees, in force, with one flat line for the substitute in the unit of the BOM line. A
// refused approval leaves the request open, and it can be rejected.
func TestTheConditionOfASubstitutionPricesTheSubstitute(t *testing.T) {
	q := newTrdWorld(t)
	q.apparelBasis() // bom.apparel, one trim line T1 of trim.1 by the metre, verified at root version 2
	q.sku(q.author, "trim.2", true, "src.1")
	q.sku(q.author, "trim.piece", true, "src.1")
	q.materialOffer("offer.piece", "trim.piece", "2", q.pcs)
	valid := q.materialOffer("offer.trim2", "trim.2", "3", q.metre())
	request := cstapi.RequestSubstitution{BomID: "bom.apparel", ExpectedVersion: 2, SubstitutionID: "sub.t", OriginalLineID: "T1", OriginalMaterialCode: "trim.1",
		ApplicableQuantity: "6", TargetSpecRevision: 1, CostDeltaMinor: "0", Currency: "USD", MinorUnits: 2, Reason: "辅料停产"}
	for _, c := range []struct {
		name, material, id, code, because string
		revision                          int64
	}{
		{"no such condition", "trim.2", "offer.none", kernel.CodeReferenceInvalid, "No verified supplier offer", 1},
		{"no such revision", "trim.2", "offer.trim2", kernel.CodeReferenceInvalid, "No verified supplier offer", 2},
		{"a condition of the replaced material", "trim.2", "offer.trim", kernel.CodeReferenceInvalid, "not exactly one line for material trim.2", 1},
		{"a condition by the piece", "trim.piece", "offer.piece", cstapi.CodeDependencyNotSupported, "not the cost BOM line's unit M", 1},
	} {
		request.IdempotencyKey, request.SubstituteMaterialCode = q.key(), c.material
		request.SubstituteSupply = &cstapi.SupplyRef{Kind: supapi.KindSupplierOffer, ID: c.id, Revision: c.revision}
		_, err := q.c.CST.RequestSubstitution(q.author, request)
		refusal(t, c.name, err, c.code, "/args/substitute_supply", c.because)
	}
	if n := q.count("company.A", "brant_cst.cost_bom_substitution"); n != 0 {
		t.Fatalf("%d refused requests were stored", n)
	}

	request.IdempotencyKey, request.SubstituteMaterialCode = q.key(), "trim.2"
	request.SubstituteSupply = &cstapi.SupplyRef{Kind: valid.Kind, ID: valid.ID, Revision: valid.Revision}
	requested, err := q.c.CST.RequestSubstitution(q.author, request)
	q.must(err)
	_, err = q.end(q.reviewer, valid.Kind, valid.ID, 2, 1)
	q.must(err)
	decide := cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom.apparel", ExpectedVersion: requested.RowVersion, SubstitutionID: "sub.t",
		Decision: cstapi.DecisionApprove}
	_, err = q.c.CST.DecideSubstitution(q.reviewer, decide)
	refusal(t, "an approval after the offer was withdrawn", err, supapi.CodeSupplyConditionNotCurrent, "/args/substitution_id", "is not in force")
	decide.IdempotencyKey, decide.Decision = q.key(), cstapi.DecisionReject
	_, err = q.c.CST.DecideSubstitution(q.reviewer, decide)
	q.must(err)
	v, err := q.c.CST.GetCostBOM(q.author, "bom.apparel")
	q.must(err)
	if v.ActiveRevision != 1 || len(v.Revisions) != 1 || v.Substitutions[0].Status != "rejected" || v.Substitutions[0].SubstituteSupply.ID != "offer.trim2" {
		t.Fatalf("the cost BOM after the rejection %+v", v)
	}
}
