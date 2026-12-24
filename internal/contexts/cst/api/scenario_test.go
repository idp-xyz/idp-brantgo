package api

import (
	"fmt"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func scenarioData() ScenarioData {
	return ScenarioData{ContextRef: &ContextRef{ContextID: "context.1", Revision: 1},
		Allocations: []ScenarioAllocation{{RfqLineID: "L1", PurchaseQuantity: "120", PurchaseUnitRef: ConfigRef{Kind: KindUnit, ID: "PCS", Revision: 1},
			Source: SupplyLineRef{Kind: SupplySupplierOffer, ID: "offer.1", Revision: 1, ConditionLineID: "OL1"}}},
		LogisticsOfferRefs: []SupplyRef{{Kind: SupplyLogisticsOffer, ID: "log.1", Revision: 1}},
		FXRefs:             []ConfigRef{{Kind: KindFXRate, ID: "fx.1", Revision: 1}}, SelectionReason: "verified"}
}

// boms are n cost BOM references, bom.1 to bom.<n>.
func boms(n int) []ScenarioBOMRef {
	out := make([]ScenarioBOMRef, n)
	for i := range out {
		out[i] = ScenarioBOMRef{BomID: fmt.Sprintf("bom.%d", i+1), Revision: 1}
	}
	return out
}

// The closed contract of cost_scenario.save_draft and cost_scenario.evaluate (Python
// commands.schema.json): a draft may be empty, what it states is well formed.
func TestScenarioCommandsValidate(t *testing.T) {
	if err := (SaveScenario{IdempotencyKey: "k", ScenarioID: "s", Data: ScenarioData{}}).Validate(); err != nil {
		t.Fatalf("empty draft: %v", err)
	}
	if err := (SaveScenario{IdempotencyKey: "k", ScenarioID: "s", Data: scenarioData()}).Validate(); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	for _, c := range []struct {
		path string
		edit func(d *ScenarioData)
	}{
		{"/args/data/context_ref/context_id", func(d *ScenarioData) { d.ContextRef.ContextID = "" }},
		{"/args/data/allocations", func(d *ScenarioData) { d.Allocations = []ScenarioAllocation{} }},
		{"/args/data/allocations/0/purchase_quantity", func(d *ScenarioData) { d.Allocations[0].PurchaseQuantity = "1e3" }},
		{"/args/data/allocations/0/purchase_quantity", func(d *ScenarioData) { d.Allocations[0].PurchaseQuantity = "-1" }},
		{"/args/data/allocations/0/purchase_unit_ref/kind", func(d *ScenarioData) { d.Allocations[0].PurchaseUnitRef.Kind = "currency" }},
		{"/args/data/allocations/0/source/kind", func(d *ScenarioData) { d.Allocations[0].Source.Kind = "offer" }},
		{"/args/data/allocations/0/source/condition_line_id", func(d *ScenarioData) { d.Allocations[0].Source.ConditionLineID = "a b" }},
		{"/args/data/logistics_offer_refs/0/kind", func(d *ScenarioData) { d.LogisticsOfferRefs[0].Kind = SupplySupplierOffer }},
		{"/args/data/fx_refs/0/kind", func(d *ScenarioData) { d.FXRefs[0].Kind = "currency" }},
		{"/args/data/fx_refs/0/revision", func(d *ScenarioData) { d.FXRefs[0].Revision = 0 }},
		// The further cost BOMs of an RFQ of several styles: beside the first, each once, 20 in all.
		{"/args/data/further_cost_bom_refs", func(d *ScenarioData) { d.FurtherCostBOMRefs = boms(1) }},
		{"/args/data/further_cost_bom_refs", func(d *ScenarioData) {
			d.CostBOMRef, d.FurtherCostBOMRefs = &ScenarioBOMRef{BomID: "bom.x", Revision: 1}, boms(MaxCostBOMs)
		}},
		{"/args/data/further_cost_bom_refs/1/bom_id", func(d *ScenarioData) {
			d.CostBOMRef, d.FurtherCostBOMRefs = &ScenarioBOMRef{BomID: "bom.x", Revision: 1}, append(boms(1), ScenarioBOMRef{BomID: "bom.x", Revision: 2})
		}},
		{"/args/data/further_cost_bom_refs/2/bom_id", func(d *ScenarioData) {
			d.CostBOMRef, d.FurtherCostBOMRefs = &ScenarioBOMRef{BomID: "bom.x", Revision: 1}, append(boms(2), boms(1)...)
		}},
		{"/args/data/further_cost_bom_refs/0/revision", func(d *ScenarioData) {
			d.CostBOMRef, d.FurtherCostBOMRefs = &ScenarioBOMRef{BomID: "bom.x", Revision: 1}, []ScenarioBOMRef{{BomID: "bom.1"}}
		}},
	} {
		d := scenarioData()
		c.edit(&d)
		err := SaveScenario{IdempotencyKey: "k", ScenarioID: "s", Data: d}.Validate()
		if r, ok := kernel.AsRejection(err); !ok || r.Code != kernel.CodeSchemaInvalid || r.Fields[0].Path != c.path {
			t.Errorf("%s: got %v", c.path, err)
		}
	}
	several := scenarioData()
	several.CostBOMRef, several.FurtherCostBOMRefs = &ScenarioBOMRef{BomID: "bom.x", Revision: 1}, boms(MaxCostBOMs-1)
	if err := (SaveScenario{IdempotencyKey: "k", ScenarioID: "s", Data: several}).Validate(); err != nil {
		t.Fatalf("a scenario of %d styles: %v", MaxCostBOMs, err)
	}
	if err := (EvaluateScenario{IdempotencyKey: "k", ScenarioID: "s", ExpectedVersion: 0}).Validate(); err == nil {
		t.Fatal("an evaluation names an existing version")
	}
}

// A freeze takes only a verified, comparable evaluation of the scenario's current version.
func TestBoundEvaluationFreezable(t *testing.T) {
	b := BoundEvaluation{VerificationStatus: VerificationVerified, ComparisonStatus: ComparisonComparable, ScenarioVersion: 2, ScenarioRootVersion: 2}
	if err := b.Freezable("/args"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		code, path string
		edit       func(*BoundEvaluation)
	}{
		{CodeCostInputNotReady, "/args/verification_status", func(b *BoundEvaluation) { b.VerificationStatus = VerificationProvisional }},
		{CodeComparisonBasisMismatch, "/args/comparison_status", func(b *BoundEvaluation) { b.ComparisonStatus = ComparisonNotComparable }},
		{CodeReferenceStale, "/args/scenario_version", func(b *BoundEvaluation) { b.ScenarioRootVersion = 3 }},
	} {
		x := b
		c.edit(&x)
		if r, ok := kernel.AsRejection(x.Freezable("/args")); !ok || r.Code != c.code || r.Fields[0].Path != c.path {
			t.Errorf("%s: %v", c.code, x.Freezable("/args"))
		}
	}
}
