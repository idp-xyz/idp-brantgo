package api

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lowest colour fastness grade a style accepts is one of the grey scale's, or not stated.
func TestSaveItemColorFastnessGradeMin(t *testing.T) {
	value := func(v, unit string) MeasuredValue {
		return MeasuredValue{Value: v, Unit: unit, SourceEvidenceID: "src.1"}
	}
	valid := SaveItem{IdempotencyKey: "k1", ItemID: "style.1", DocumentProfile: ProfileApparel, StyleCode: "ST01", FabricComposition: "100% cotton",
		FabricWidth: value("150", UnitCentimetre), FabricGSM: value("180", UnitGSM), WarpShrinkage: value("3", UnitPercent),
		WeftShrinkage: value("2", UnitPercent), DyeLotPolicy: DyeLotSameColor,
		Variants: []ItemVariant{{ColorCode: "RED", SizeCode: "S", SkuID: "sku.1", SpecRevision: 1}}}
	for _, grade := range append(ColorFastnessGrades(), "") {
		cmd := valid
		cmd.ColorFastnessGradeMin = grade
		if err := cmd.Validate(); err != nil {
			t.Errorf("grade %q: %v", grade, err)
		}
	}
	for _, grade := range []string{"0", "6", "4.5", "5-4", "4 ", "4–5", "good"} {
		cmd := valid
		cmd.ColorFastnessGradeMin = grade
		if rej, ok := kernel.AsRejection(cmd.Validate()); !ok || rej.Code != kernel.CodeSchemaInvalid || rej.Fields[0].Path != "/args/color_fastness_grade_min" {
			t.Errorf("grade %q: %v", grade, cmd.Validate())
		}
	}
}

// item.retire names the style at its version, a reason and at least one source.
func TestRetireItemValidate(t *testing.T) {
	valid := RetireItem{IdempotencyKey: "k1", ItemID: "style.1", ExpectedVersion: 2, Reason: "out of the collection", EvidenceIDs: []string{"src.1"}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for path, change := range map[string]func(*RetireItem){
		"/args/id":               func(c *RetireItem) { c.ItemID = "" },
		"/args/expected_version": func(c *RetireItem) { c.ExpectedVersion = 0 },
		"/args/reason":           func(c *RetireItem) { c.Reason = " " },
		"/args/evidence_ids":     func(c *RetireItem) { c.EvidenceIDs = nil },
	} {
		cmd := valid
		change(&cmd)
		if rej, ok := kernel.AsRejection(cmd.Validate()); !ok || rej.Code != kernel.CodeSchemaInvalid || rej.Fields[0].Path != path {
			t.Errorf("%s: %v", path, cmd.Validate())
		}
	}
	long := valid
	long.Reason = strings.Repeat("x", 1001)
	if long.Validate() == nil {
		t.Error("a reason of 1001 characters is accepted")
	}
}
