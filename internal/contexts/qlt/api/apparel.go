package api

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Apparel checks of an inspection (WBS S7-03, apparel plugin design 5.4, APP-D02, APP-T10).
//
// inspection.record accepts apparel_checks only when the inspected subject serves an apparel order
// (DOCUMENT_PROFILE_MISMATCH otherwise) and the process holds the apparel inspection validator
// (PLUGIN_NOT_ENABLED otherwise): one check per dye lot of the inspected goods. A subject whose
// profile could not be learned is refused for what happened, not as a mismatch: REFERENCE_INVALID
// when the order exists and its profile was not readable (TRD shows the recorder no such order),
// DEPENDENCY_NOT_SUPPORTED on a subject whose owner states no profile at all. A subcontract
// operation of an apparel order takes the checks like a purchase commitment line (design 5.4); one
// that names an order TRD does not have is REFERENCE_INVALID like a PUR line. With the checks the request names apparel_item_id, the CAT style whose confirmed
// revision holds the subject's SKU specification; the inspection binds that style cell — colour,
// size, dye lot policy, the warp and weft shrinkage specification and the lowest colour fastness
// grade the style accepts, when it states one — as CAT shows it then (REFERENCE_INVALID at
// /args/apparel_item_id for a style the recorder does not read, that is not apparel or does not hold
// the SKU specification).
//
// A value that was not measured is left out of the request and stored as not measured. It is never
// zero and never a pass: quality_release.grant refuses a release that rests on it. The checks are
// optional on the recording and not at the release.
//
// quality_release.grant of an apparel subject hands EVERY valid inspection of the subject to the
// validator (inspection.validate.v1), which only adds refusals to QLT-INV-001, each
// QUALITY_RELEASE_EXCEEDS_CONFORMING: an inspection that states no apparel checks (nothing was
// measured, its dye lot is unknown), a dye lot whose shrinkage or measurement tolerance was not
// measured or is outside the style's specification, a dye lot whose colour fastness was not measured
// or is below the lowest grade the style accepts (only when the bound style states one: otherwise the
// grade is recorded and decides nothing), and mixed dye lots of one colour under a same-lot policy.
// A concession on an inspection covers the dye lots it states and nothing else: it waives no value.
// Without the validator nothing of an apparel subject is released
// (PLUGIN_NOT_ENABLED at /args/subject), and a subject whose profile was not readable — a PUR line
// or an MFG subcontract operation that names an order TRD does not have — is not released on the
// assumption that its order is generic (REFERENCE_INVALID at /args/subject).
const (
	// MaxApparelChecks is the most dye lots one inspection states.
	MaxApparelChecks = 50
	// MaxDyeLotNo is the longest dye lot number, in characters.
	MaxDyeLotNo = 64
)

// DyeLotNo reports whether s is a dye lot number: 1 to MaxDyeLotNo characters of valid UTF-8, no
// control character, no leading or trailing white space ("LOT 42/A" is one). It is what a mill's
// test report and a carton label state, so it is text, not an identifier. FUL's packing contract
// states the same format (fulapi.DyeLotNo), so a lot an inspection records can be packed under its
// number; a test of the apparel plugin keeps the two equal.
func DyeLotNo(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= MaxDyeLotNo && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0 && s == strings.TrimSpace(s)
}

// ColorFastnessGrades are the grey scale grades a colour fastness check may state, worst first. A
// style asks for one of the same grades (catapi.ColorFastnessGrades).
func ColorFastnessGrades() []string {
	return []string{"1", "1-2", "2", "2-3", "3", "3-4", "4", "4-5", "5"}
}

// ApparelCheck is what an inspection recorded of dye lot DyeLotNo of the inspected goods. JSON
// members: dye_lot_no, color_fastness_grade (a grey scale grade), measured_warp_shrinkage_pct and
// measured_weft_shrinkage_pct (percent, kernel.QuantityFormat, 0 to 100), measurement_tolerance_pass
// and evidence_ids (1 to MaxEvidence EVD sources the recorder reads: the lot's test report). A
// member that is absent was not measured.
type ApparelCheck struct {
	DyeLotNo                 string
	ColorFastnessGrade       string `json:",omitempty"`
	MeasuredWarpShrinkagePct string `json:",omitempty"`
	MeasuredWeftShrinkagePct string `json:",omitempty"`
	MeasurementTolerancePass *bool  `json:",omitempty"`
	EvidenceIDs              []string
}

// ShrinkagePct parses s as a shrinkage in percent: a kernel.QuantityFormat decimal from 0 to 100.
func ShrinkagePct(s string) (kernel.Decimal, bool) {
	d, err := kernel.ParseDecimal(s, kernel.QuantityFormat)
	if err != nil || d.Sign() < 0 || d.Cmp(kernel.DecimalFromInt(100)) > 0 {
		return kernel.Decimal{}, false
	}
	return d, true
}

// apparel checks the apparel members of an inspection.record: none, or a style and 1 to
// MaxApparelChecks checks of distinct dye lots (DUPLICATE_LINE_ID), each with a known grade, valid
// percentages and its evidence.
func (c RecordInspection) apparel() error {
	if c.ApparelChecks == nil {
		if c.ApparelItemID != "" {
			return schema("/args/apparel_item_id")
		}
		return nil
	}
	switch {
	case len(c.ApparelChecks) < 1 || len(c.ApparelChecks) > MaxApparelChecks:
		return schema("/args/apparel_checks")
	case !kernel.ValidIdentifier(c.ApparelItemID):
		return schema("/args/apparel_item_id")
	}
	seen := map[string]bool{}
	for i, k := range c.ApparelChecks {
		p := "/args/apparel_checks/" + strconv.Itoa(i)
		if !DyeLotNo(k.DyeLotNo) {
			return schema(p + "/dye_lot_no")
		}
		if seen[k.DyeLotNo] {
			return kernel.Reject(kernel.CodeDuplicateLineID, p+"/dye_lot_no", "")
		}
		seen[k.DyeLotNo] = true
		if k.ColorFastnessGrade != "" && !contains(ColorFastnessGrades(), k.ColorFastnessGrade) {
			return schema(p + "/color_fastness_grade")
		}
		if k.MeasuredWarpShrinkagePct != "" {
			if _, ok := ShrinkagePct(k.MeasuredWarpShrinkagePct); !ok {
				return schema(p + "/measured_warp_shrinkage_pct")
			}
		}
		if k.MeasuredWeftShrinkagePct != "" {
			if _, ok := ShrinkagePct(k.MeasuredWeftShrinkagePct); !ok {
				return schema(p + "/measured_weft_shrinkage_pct")
			}
		}
		if len(k.EvidenceIDs) < 1 {
			return schema(p + "/evidence_ids")
		}
		if err := evidence(k.EvidenceIDs, p+"/evidence_ids"); err != nil {
			return err
		}
		ids := map[string]bool{}
		for n, id := range k.EvidenceIDs {
			if ids[id] {
				return schema(p + "/evidence_ids/" + strconv.Itoa(n))
			}
			ids[id] = true
		}
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ApparelItemBinding is the style cell an inspection with apparel checks bound when it was recorded:
// the CAT style and its confirmed revision, the colour and size of the inspected SKU, the style's
// dye lot policy, its warp and weft shrinkage specification in percent and the lowest colour fastness
// grade it accepts (absent when it asked for none).
type ApparelItemBinding struct {
	ItemID                    string
	ItemRevision              int64
	ColorCode                 string
	SizeCode                  string
	DyeLotPolicy              string `enum:"none,same_lot_per_color,same_lot_per_order"`
	SpecWarpShrinkagePct      string
	SpecWeftShrinkagePct      string
	SpecColorFastnessGradeMin string `enum:"1,1-2,2,2-3,3,3-4,4,4-5,5"`
}

// ApparelCheckView is one apparel check as the reads show it. Each value states whether it was
// measured: a value that was not is absent and its flag false.
type ApparelCheckView struct {
	DyeLotNo                     string
	ColorFastnessMeasured        bool
	ColorFastnessGrade           string
	WarpShrinkageMeasured        bool
	MeasuredWarpShrinkagePct     string
	WeftShrinkageMeasured        bool
	MeasuredWeftShrinkagePct     string
	MeasurementToleranceMeasured bool
	MeasurementTolerancePass     *bool
	EvidenceIDs                  []string
}

// ApparelView is the apparel part of an inspection: the style cell it bound and its checks.
type ApparelView struct {
	Item   ApparelItemBinding
	Checks []ApparelCheckView
}
