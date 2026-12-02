package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func pass(b bool) *bool { return &b }

func apparelRecord() RecordInspection {
	c := record()
	c.ApparelItemID = "style.1"
	c.ApparelChecks = []ApparelCheck{{DyeLotNo: "LOT-A/2026", ColorFastnessGrade: "4-5", MeasuredWarpShrinkagePct: "2.5",
		MeasuredWeftShrinkagePct: "2", MeasurementTolerancePass: pass(true), EvidenceIDs: []string{"wash.A"}}}
	return c
}

// The closed contract of the apparel members of inspection.record (WBS S7-03, design 5.4): a style
// and one check per dye lot, each with its evidence; a value that was not measured is absent
// (APP-T10), never an empty stand-in the contract would read as measured.
func TestApparelChecksContract(t *testing.T) {
	for _, c := range []struct {
		edit func(*RecordInspection)
		want string
	}{
		{func(*RecordInspection) {}, "OK"},
		// Not measured: every value may be absent; the dye lot and its evidence stay.
		{func(c *RecordInspection) {
			c.ApparelChecks[0] = ApparelCheck{DyeLotNo: "A", EvidenceIDs: []string{"wash.A"}}
		}, "OK"},
		{func(c *RecordInspection) { c.ApparelChecks[0].MeasurementTolerancePass = pass(false) }, "OK"},
		{func(c *RecordInspection) { c.ApparelChecks[0].MeasuredWarpShrinkagePct = "0" }, "OK"},
		{func(c *RecordInspection) { c.ApparelChecks[0].MeasuredWeftShrinkagePct = "100" }, "OK"},
		{func(c *RecordInspection) {
			c.ApparelChecks = append(c.ApparelChecks, ApparelCheck{DyeLotNo: "LOT-B", EvidenceIDs: []string{"wash.A"}})
		}, "OK"},
		{func(c *RecordInspection) { c.ApparelItemID = "" }, "SCHEMA_INVALID /args/apparel_item_id"},
		{func(c *RecordInspection) { c.ApparelItemID = "a b" }, "SCHEMA_INVALID /args/apparel_item_id"},
		// A style without checks, and an empty list, say nothing.
		{func(c *RecordInspection) { c.ApparelChecks = nil }, "SCHEMA_INVALID /args/apparel_item_id"},
		{func(c *RecordInspection) { c.ApparelChecks = []ApparelCheck{} }, "SCHEMA_INVALID /args/apparel_checks"},
		{func(c *RecordInspection) { c.ApparelChecks = make([]ApparelCheck, MaxApparelChecks+1) }, "SCHEMA_INVALID /args/apparel_checks"},
		{func(c *RecordInspection) { c.ApparelChecks[0].DyeLotNo = "" }, "SCHEMA_INVALID /args/apparel_checks/0/dye_lot_no"},
		{func(c *RecordInspection) { c.ApparelChecks[0].DyeLotNo = " A" }, "SCHEMA_INVALID /args/apparel_checks/0/dye_lot_no"},
		{func(c *RecordInspection) { c.ApparelChecks[0].DyeLotNo = strings.Repeat("A", MaxDyeLotNo+1) }, "SCHEMA_INVALID /args/apparel_checks/0/dye_lot_no"},
		{func(c *RecordInspection) {
			c.ApparelChecks = append(c.ApparelChecks, c.ApparelChecks[0])
		}, "DUPLICATE_LINE_ID /args/apparel_checks/1/dye_lot_no"},
		{func(c *RecordInspection) { c.ApparelChecks[0].ColorFastnessGrade = "6" }, "SCHEMA_INVALID /args/apparel_checks/0/color_fastness_grade"},
		{func(c *RecordInspection) { c.ApparelChecks[0].ColorFastnessGrade = "4.5" }, "SCHEMA_INVALID /args/apparel_checks/0/color_fastness_grade"},
		{func(c *RecordInspection) { c.ApparelChecks[0].MeasuredWarpShrinkagePct = "-0.1" }, "SCHEMA_INVALID /args/apparel_checks/0/measured_warp_shrinkage_pct"},
		{func(c *RecordInspection) { c.ApparelChecks[0].MeasuredWarpShrinkagePct = "2.5e0" }, "SCHEMA_INVALID /args/apparel_checks/0/measured_warp_shrinkage_pct"},
		{func(c *RecordInspection) { c.ApparelChecks[0].MeasuredWeftShrinkagePct = "100.000001" }, "SCHEMA_INVALID /args/apparel_checks/0/measured_weft_shrinkage_pct"},
		{func(c *RecordInspection) { c.ApparelChecks[0].MeasuredWeftShrinkagePct = "1.0000001" }, "SCHEMA_INVALID /args/apparel_checks/0/measured_weft_shrinkage_pct"},
		{func(c *RecordInspection) { c.ApparelChecks[0].EvidenceIDs = nil }, "SCHEMA_INVALID /args/apparel_checks/0/evidence_ids"},
		{func(c *RecordInspection) { c.ApparelChecks[0].EvidenceIDs = []string{"a b"} }, "SCHEMA_INVALID /args/apparel_checks/0/evidence_ids/0"},
		{func(c *RecordInspection) { c.ApparelChecks[0].EvidenceIDs = []string{"e", "e"} }, "SCHEMA_INVALID /args/apparel_checks/0/evidence_ids/1"},
		{func(c *RecordInspection) { c.ApparelChecks[0].EvidenceIDs = make([]string, MaxEvidence+1) }, "SCHEMA_INVALID /args/apparel_checks/0/evidence_ids"},
	} {
		cmd := apparelRecord()
		c.edit(&cmd)
		if got := outcome(cmd.Validate()); got != c.want {
			t.Errorf("%+v: %s, want %s", cmd.ApparelChecks, got, c.want)
		}
	}
	if len(ColorFastnessGrades()) != 9 {
		t.Fatal(ColorFastnessGrades())
	}
}

// An inspection without apparel checks is the request it was before S7-03: its JSON, which the
// request hash covers, has no apparel member; with checks, a value that was not measured has no
// member either.
func TestApparelMembersLeaveOtherRequestsAsTheyWere(t *testing.T) {
	plain, err := json.Marshal(record())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "Apparel") {
		t.Fatalf("%s", plain)
	}
	c := apparelRecord()
	c.ApparelChecks[0] = ApparelCheck{DyeLotNo: "A", EvidenceIDs: []string{"wash.A"}}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"ApparelItemID":"style.1","ApparelChecks":[{"DyeLotNo":"A","EvidenceIDs":["wash.A"]}]`) {
		t.Fatalf("%s", raw)
	}
}

// Review point 6 (S7-03): one format of a dye lot number in QLT and FUL — 1 to 64 characters of
// valid UTF-8, no control character, no leading or trailing white space. It is text as a mill
// writes it, not an identifier.
func TestDyeLotNoFormat(t *testing.T) {
	for _, ok := range []string{"A", "LOT-A", "LOT 42/A", "D-2311 #7", "缸号 12", strings.Repeat("9", MaxDyeLotNo), strings.Repeat("缸", MaxDyeLotNo)} {
		if !DyeLotNo(ok) {
			t.Errorf("%q is refused", ok)
		}
	}
	for _, bad := range []string{"", " ", " A", "A ", "\tA", "A\n", "LOT\tA", "LOT\x00A", "LOT\u0085A", "\u00a0A", strings.Repeat("9", MaxDyeLotNo+1),
		"\xff\xfe"} {
		if DyeLotNo(bad) {
			t.Errorf("%q is accepted", bad)
		}
	}
}
