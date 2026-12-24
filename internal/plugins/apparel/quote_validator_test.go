package apparel

import (
	"slices"
	"testing"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

func cell(color, size string) []plugin.StyleCell {
	return []plugin.StyleCell{{ItemID: "item.st01", Revision: 1, DocumentProfile: "apparel", StyleCode: "ST01", ColorCode: color, SizeCode: size, SpecRevision: 1}}
}

func approved(stage string) plugin.SampleFact {
	return plugin.SampleFact{Stage: stage, FromPolicy: true, Approved: true, ApprovedSpecRevision: 1, SampleApprovalID: "sample.1"}
}

func quoteLine(i int, rfqLine, sku, quantity, unit, converted string) plugin.QuoteLine {
	return plugin.QuoteLine{Index: i, LineID: rfqLine, RfqLineID: rfqLine, SkuID: sku, SpecRevision: 1, Quantity: dec(quantity), Unit: unit,
		Converted: dec(converted), BaseUnit: "PCS", Styles: cell("red", "S"), Samples: []plugin.SampleFact{approved(plugin.SamplePP)}}
}

func rfqLine(id, sku, quantity string) plugin.QuoteRfqLine {
	return plugin.QuoteRfqLine{LineID: id, SkuID: sku, Quantity: dec(quantity), UOM: "PCS"}
}

func validate(t *testing.T, in plugin.QuoteValidationInput) []plugin.Finding {
	t.Helper()
	if in.Stage == "" {
		in.Stage = plugin.StageFreeze
	}
	if in.Policy == (plugin.QuotePolicy{}) {
		in.Policy = plugin.DefaultQuotePolicy()
	}
	if in.BOM == nil {
		in.BOM = &plugin.QuoteBOM{BomID: "bom.1", Revision: 1} // a verified, measured BOM: nothing to find
	}
	out, err := NewQuoteValidator().ValidateQuote(in)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	return out
}

func of(findings []plugin.Finding, rule string) []plugin.Finding {
	var out []plugin.Finding
	for _, f := range findings {
		if f.RuleID == rule {
			out = append(out, f)
		}
	}
	return out
}

func wantRule(t *testing.T, findings []plugin.Finding, rule string, verdict plugin.Verdict, code string) {
	t.Helper()
	got := of(findings, rule)
	if len(got) == 0 {
		t.Fatalf("rule %s gave no finding: every rule reports, a pass included", rule)
	}
	for _, f := range got {
		if f.Verdict == verdict && f.Code == code {
			return
		}
	}
	t.Fatalf("rule %s: %+v, want %s %s", rule, got, verdict, code)
}

// APP-T05 (baseline 15.5 S-D), APP-VAL-01 and APP-VAL-02: 2 DOZEN convert to 24 PCS and pass; the
// same line entered as 2 PCS is not the matrix; a conversion that leaves a fraction of a piece is
// refused; a matrix that sums to 120 against a quote that states 118 blocks.
func TestUnitConversionAndRfqMatrixAPPT05(t *testing.T) {
	matrix := []plugin.QuoteRfqLine{rfqLine("L1", "sku.red.s", "24")}
	all := validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{quoteLine(0, "L1", "sku.red.s", "2", "DOZEN", "24")}, RfqLines: matrix})
	if plugin.MergeFindings(all) != plugin.VerdictPass {
		t.Fatalf("2 DOZEN as 24 PCS: %+v", all)
	}
	for _, rule := range []string{RuleStyleMatrix, RuleRfqMatrix, RuleSampleCurrent, RuleCostBOM, RuleWaiver} {
		wantRule(t, all, rule, plugin.VerdictPass, "")
	}

	wrong := validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{quoteLine(0, "L1", "sku.red.s", "2", "PCS", "2")}, RfqLines: matrix})
	wantRule(t, wrong, RuleRfqMatrix, plugin.VerdictReject, trdapi.CodeComparisonBasisMismatch)
	if plugin.MergeFindings(wrong) != plugin.VerdictReject {
		t.Fatal("2 PCS against a matrix of 24 PCS passed")
	}

	fraction := validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{quoteLine(0, "L1", "sku.red.s", "1.5", "DOZEN", "18.5")},
		RfqLines: []plugin.QuoteRfqLine{rfqLine("L1", "sku.red.s", "18.5")}})
	wantRule(t, fraction, RuleStyleMatrix, plugin.VerdictReject, trdapi.CodeBaseQuantityMismatch)

	// The source's matrix is 30 + 30 + 30 + 30 = 120; a quote that states 118 in total does not freeze.
	grid := []plugin.QuoteRfqLine{rfqLine("L1", "sku.1", "30"), rfqLine("L2", "sku.2", "30"), rfqLine("L3", "sku.3", "30"), rfqLine("L4", "sku.4", "30")}
	lines := []plugin.QuoteLine{quoteLine(0, "L1", "sku.1", "30", "PCS", "30"), quoteLine(1, "L2", "sku.2", "30", "PCS", "30"),
		quoteLine(2, "L3", "sku.3", "30", "PCS", "30"), quoteLine(3, "L4", "sku.4", "28", "PCS", "28")}
	short := validate(t, plugin.QuoteValidationInput{Lines: lines, RfqLines: grid})
	wantRule(t, short, RuleRfqMatrix, plugin.VerdictReject, trdapi.CodeComparisonBasisMismatch)
	found := false
	for _, f := range of(short, RuleRfqMatrix) {
		if f.Path == "/lines" && f.Message == "The quote states 118 in total; the RFQ's verified matrix sums to 120" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no finding on the total: %+v", of(short, RuleRfqMatrix))
	}
	// A cell of the matrix the quote leaves out blocks too.
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: lines[:3], RfqLines: grid}), RuleRfqMatrix, plugin.VerdictReject, trdapi.CodeComparisonBasisMismatch)
}

// APP-VAL-01: a SKU outside every confirmed apparel style, in a generic style, or in two styles.
func TestEverySkuIsOneCellOfAnApparelStyle(t *testing.T) {
	matrix := []plugin.QuoteRfqLine{rfqLine("L1", "sku.1", "24")}
	l := quoteLine(0, "L1", "sku.1", "24", "PCS", "24")
	l.Styles = nil
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{l}, RfqLines: matrix}), RuleStyleMatrix, plugin.VerdictReject, "REFERENCE_INVALID")
	l.Styles = cell("red", "S")
	l.Styles[0].DocumentProfile = "generic"
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{l}, RfqLines: matrix}), RuleStyleMatrix, plugin.VerdictReject,
		plugin.CodeDocumentProfileMismatch)
	l.Styles = append(cell("red", "S"), cell("red", "M")...)
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{l}, RfqLines: matrix}), RuleStyleMatrix, plugin.VerdictReject, "REFERENCE_INVALID")
}

// APP-T06 (BC-AT23), APP-VAL-03, APP-D01: an approval bound to specification revision 1 does not
// cover revision 2, whatever the policy says about a missing approval; a missing approval blocks
// by default and needs approval when the company says so; a stage the policy requires and nobody
// checked is never taken as approved.
func TestSampleApprovalOfAnotherRevisionAPPT06(t *testing.T) {
	matrix := []plugin.QuoteRfqLine{rfqLine("L1", "sku.1", "24")}
	l := quoteLine(0, "L1", "sku.1", "24", "PCS", "24")
	l.SpecRevision = 2
	l.Samples = []plugin.SampleFact{{Stage: plugin.SamplePP, FromPolicy: true, Code: catapi.CodeSampleSpecMismatch, ApprovedSpecRevision: 1, SampleApprovalID: "sample.1"}}
	lenient := plugin.QuotePolicy{RequiredSampleStage: plugin.SamplePP, SampleMissingNeedsApproval: true}
	for _, policy := range []plugin.QuotePolicy{plugin.DefaultQuotePolicy(), lenient} {
		got := validate(t, plugin.QuoteValidationInput{Policy: policy, Lines: []plugin.QuoteLine{l}, RfqLines: matrix})
		wantRule(t, got, RuleSampleCurrent, plugin.VerdictReject, catapi.CodeSampleSpecMismatch)
		if f := of(got, RuleSampleCurrent)[0]; f.Waivable || f.Path != "/lines/0/sample_stage" || len(f.EvidenceIDs) != 1 {
			t.Fatalf("finding %+v", f)
		}
	}

	l.Samples = []plugin.SampleFact{{Stage: plugin.SamplePP, FromPolicy: true, Code: catapi.CodeSampleApprovalRequired}}
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{l}, RfqLines: matrix}), RuleSampleCurrent, plugin.VerdictReject,
		catapi.CodeSampleApprovalRequired)
	needs := validate(t, plugin.QuoteValidationInput{Policy: lenient, Lines: []plugin.QuoteLine{l}, RfqLines: matrix})
	wantRule(t, needs, RuleSampleCurrent, plugin.VerdictRequiresApproval, catapi.CodeSampleApprovalRequired)
	if f := of(needs, RuleSampleCurrent)[0]; !f.Waivable || f.Subject != plugin.SamplePP || f.ApprovalScope != trdapi.CommandDecideReview ||
		plugin.MergeFindings(needs) != plugin.VerdictRequiresApproval {
		t.Fatalf("finding %+v merged %s", f, plugin.MergeFindings(needs))
	}

	l.Samples = nil
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{l}, RfqLines: matrix}), RuleSampleCurrent, plugin.VerdictReject,
		catapi.CodeSampleApprovalRequired)
	none := plugin.QuotePolicy{RequiredSampleStage: plugin.SampleNone}
	wantRule(t, validate(t, plugin.QuoteValidationInput{Policy: none, Lines: []plugin.QuoteLine{l}, RfqLines: matrix}), RuleSampleCurrent, plugin.VerdictPass, "")
	// A line may ask for more than the policy: its own stage is judged too.
	l.Samples = []plugin.SampleFact{approved(plugin.SamplePP), {Stage: plugin.SampleShipment, Code: catapi.CodeSampleApprovalRequired}}
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{l}, RfqLines: matrix}), RuleSampleCurrent, plugin.VerdictReject,
		catapi.CodeSampleApprovalRequired)

	if _, err := NewQuoteValidator().ValidateQuote(plugin.QuoteValidationInput{Stage: plugin.StageFreeze, Lines: []plugin.QuoteLine{l}}); err == nil {
		t.Fatal("a policy without a stage was read as one")
	}
}

// Design 4.3 (S7-03 unit C, gap 2 of the reviews), APP-VAL-03: after a substitution with sample
// impact was approved, a sample approval counts only when it was given after that decision. An
// approval of the right specification revision given before it, or at the same instant, is of the
// material that was replaced: SAMPLE_APPROVAL_REQUIRED, by the company's policy for a missing
// approval, with a subject of its own. An approval given later passes, and so does every approval
// on a cost BOM no such substitution made. An approval of another specification revision still
// rejects first.
func TestASampleApprovedBeforeASubstitutionWithSampleImpactDoesNotCount(t *testing.T) {
	decided := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	matrix := []plugin.QuoteRfqLine{rfqLine("L1", "sku.1", "24")}
	line := func(approvedAt time.Time) []plugin.QuoteLine {
		l := quoteLine(0, "L1", "sku.1", "24", "PCS", "24")
		f := approved(plugin.SamplePP)
		f.ApprovedAt = approvedAt
		l.Samples = []plugin.SampleFact{f}
		return []plugin.QuoteLine{l}
	}
	bom := func(from time.Time) *plugin.QuoteBOM {
		return &plugin.QuoteBOM{BomID: "bom.1", Revision: 2, SampleRequiredFrom: from}
	}
	lenient := plugin.QuotePolicy{RequiredSampleStage: plugin.SamplePP, SampleMissingNeedsApproval: true}
	for name, at := range map[string]time.Time{"an hour before": decided.Add(-time.Hour), "the same instant": decided} {
		got := validate(t, plugin.QuoteValidationInput{Lines: line(at), RfqLines: matrix, BOM: bom(decided)})
		wantRule(t, got, RuleSampleCurrent, plugin.VerdictReject, catapi.CodeSampleApprovalRequired)
		f := of(got, RuleSampleCurrent)[0]
		if f.Subject != plugin.SamplePP+SubjectAfterSubstitution || f.Path != "/lines/0/sample_stage" || len(f.EvidenceIDs) != 1 || f.EvidenceIDs[0] != "sample.1" {
			t.Fatalf("%s: finding %+v", name, f)
		}
		needs := validate(t, plugin.QuoteValidationInput{Policy: lenient, Lines: line(at), RfqLines: matrix, BOM: bom(decided)})
		wantRule(t, needs, RuleSampleCurrent, plugin.VerdictRequiresApproval, catapi.CodeSampleApprovalRequired)
		if f := of(needs, RuleSampleCurrent)[0]; !f.Waivable || f.Subject != plugin.SamplePP+SubjectAfterSubstitution {
			t.Fatalf("%s under the lenient policy: finding %+v", name, f)
		}
	}
	// Given after the decision, by a microsecond: it counts.
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: line(decided.Add(time.Microsecond)), RfqLines: matrix, BOM: bom(decided)}),
		RuleSampleCurrent, plugin.VerdictPass, "")
	// No substitution with sample impact made the revision: when the approval was given does not matter.
	wantRule(t, validate(t, plugin.QuoteValidationInput{Lines: line(decided.Add(-time.Hour)), RfqLines: matrix, BOM: bom(time.Time{})}),
		RuleSampleCurrent, plugin.VerdictPass, "")
	// An approval of another specification revision is SAMPLE_SPEC_MISMATCH whenever it was given.
	stale := line(decided.Add(time.Hour))
	stale[0].Samples[0].Approved, stale[0].Samples[0].Code = false, catapi.CodeSampleSpecMismatch
	wantRule(t, validate(t, plugin.QuoteValidationInput{Policy: lenient, Lines: stale, RfqLines: matrix, BOM: bom(decided)}),
		RuleSampleCurrent, plugin.VerdictReject, catapi.CodeSampleSpecMismatch)
}

// Design 4.3 where the policy requires no sample stage and the line names none (the review of unit
// C, point 2): a substitution with sample impact requires a new sample approval all the same. The
// line is judged at the fallback fact for the default stage, pp_sample: no approval, or one given
// before the decision, is SAMPLE_APPROVAL_REQUIRED by the policy for a missing approval, never a
// silent pass; and a line the caller handed no fact for is rejected. Without such a substitution
// the fallback fact is not read: the policy that requires no sample still requires none.
func TestASubstitutionWithSampleImpactRequiresASampleWhateverThePolicy(t *testing.T) {
	decided := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	matrix := []plugin.QuoteRfqLine{rfqLine("L1", "sku.1", "24")}
	none := plugin.QuotePolicy{RequiredSampleStage: plugin.SampleNone}
	lenient := plugin.QuotePolicy{RequiredSampleStage: plugin.SampleNone, SampleMissingNeedsApproval: true}
	line := func(facts ...plugin.SampleFact) []plugin.QuoteLine {
		l := quoteLine(0, "L1", "sku.1", "24", "PCS", "24")
		l.Samples = facts
		return []plugin.QuoteLine{l}
	}
	absent := plugin.SampleFact{Stage: plugin.DefaultSampleStage, Fallback: true, Code: catapi.CodeSampleApprovalRequired}
	given := func(at time.Time) plugin.SampleFact {
		return plugin.SampleFact{Stage: plugin.DefaultSampleStage, Fallback: true, Approved: true, ApprovedSpecRevision: 1, SampleApprovalID: "sample.1", ApprovedAt: at}
	}
	substituted := &plugin.QuoteBOM{BomID: "bom.1", Revision: 2, SampleRequiredFrom: decided}
	plain := &plugin.QuoteBOM{BomID: "bom.1", Revision: 1}
	subject := plugin.DefaultSampleStage + SubjectAfterSubstitution
	for name, facts := range map[string][]plugin.SampleFact{"no approval": {absent}, "an approval before the decision": {given(decided.Add(-time.Hour))},
		"no fact at all": nil} {
		got := validate(t, plugin.QuoteValidationInput{Policy: none, Lines: line(facts...), RfqLines: matrix, BOM: substituted})
		wantRule(t, got, RuleSampleCurrent, plugin.VerdictReject, catapi.CodeSampleApprovalRequired)
		if f := of(got, RuleSampleCurrent)[0]; f.Subject != subject || f.Path != "/lines/0/sample_stage" {
			t.Fatalf("%s: finding %+v", name, f)
		}
		got = validate(t, plugin.QuoteValidationInput{Policy: lenient, Lines: line(facts...), RfqLines: matrix, BOM: substituted})
		want := plugin.VerdictRequiresApproval
		if facts == nil {
			want = plugin.VerdictReject // nothing was checked: no reviewer accepts that
		}
		wantRule(t, got, RuleSampleCurrent, want, catapi.CodeSampleApprovalRequired)
		if f := of(got, RuleSampleCurrent)[0]; f.Subject != subject {
			t.Fatalf("%s under the lenient policy: finding %+v", name, f)
		}
	}
	// A sample approved after the decision: the line passes.
	wantRule(t, validate(t, plugin.QuoteValidationInput{Policy: none, Lines: line(given(decided.Add(time.Second))), RfqLines: matrix, BOM: substituted}),
		RuleSampleCurrent, plugin.VerdictPass, "")
	// An approval of another specification revision is no approval of this one.
	other := given(decided.Add(time.Second))
	other.Approved, other.Code = false, catapi.CodeSampleSpecMismatch
	wantRule(t, validate(t, plugin.QuoteValidationInput{Policy: lenient, Lines: line(other), RfqLines: matrix, BOM: substituted}),
		RuleSampleCurrent, plugin.VerdictReject, catapi.CodeSampleSpecMismatch)
	// No substitution with sample impact: the policy requires no sample, and the fallback is not read.
	for _, facts := range [][]plugin.SampleFact{{absent}, {given(decided.Add(-time.Hour))}, nil} {
		wantRule(t, validate(t, plugin.QuoteValidationInput{Policy: none, Lines: line(facts...), RfqLines: matrix, BOM: plain}),
			RuleSampleCurrent, plugin.VerdictPass, "")
	}
}

// APP-VAL-04, APP-D03 and APP-VAL-05.
func TestCostBOMFindingsAndWaivers(t *testing.T) {
	matrix := []plugin.QuoteRfqLine{rfqLine("L1", "sku.1", "24")}
	lines := []plugin.QuoteLine{quoteLine(0, "L1", "sku.1", "24", "PCS", "24")}
	in := plugin.QuoteValidationInput{Lines: lines, RfqLines: matrix, BOM: &plugin.QuoteBOM{BomID: "bom.1", Revision: 1, Unmeasured: true}}
	wantRule(t, validate(t, in), RuleCostBOM, plugin.VerdictReject, cstapi.CodeBOMUnverified)
	in.Policy = plugin.QuotePolicy{RequiredSampleStage: plugin.SamplePP, UnmeasuredNeedsApproval: true}
	wantRule(t, validate(t, in), RuleCostBOM, plugin.VerdictRequiresApproval, cstapi.CodeBOMUnverified)
	in.BOM = &plugin.QuoteBOM{SubstitutionUnapproved: true, MissingSizes: []string{"3XL"}}
	got := validate(t, in)
	wantRule(t, got, RuleCostBOM, plugin.VerdictReject, cstapi.CodeBOMSubstitutionUnapproved)
	wantRule(t, got, RuleCostBOM, plugin.VerdictReject, cstapi.CodeBOMSizeGradeMissing)

	// The style's fabric width is an estimate although every BOM line is measured (review finding 4).
	in.BOM = &plugin.QuoteBOM{UnmeasuredInputs: []string{"style:fabric_width"}}
	style := validate(t, in)
	wantRule(t, style, RuleCostBOM, plugin.VerdictRequiresApproval, cstapi.CodeBOMUnverified)
	if f := of(style, RuleCostBOM)[0]; f.Subject != "unmeasured:style:fabric_width" {
		t.Fatalf("finding %+v", f)
	}
	in.Policy = plugin.DefaultQuotePolicy()
	wantRule(t, validate(t, in), RuleCostBOM, plugin.VerdictReject, cstapi.CodeBOMUnverified)
	// No BOM judged at all is never a pass (ADR-BR-EXT-005, review finding 1).
	none, err := NewQuoteValidator().ValidateQuote(plugin.QuoteValidationInput{Stage: plugin.StageActivate, Policy: plugin.DefaultQuotePolicy(),
		Lines: lines, RfqLines: matrix})
	if err != nil {
		t.Fatal(err)
	}
	wantRule(t, none, RuleCostBOM, plugin.VerdictReject, cstapi.CodeBOMUnverified)

	in.BOM = nil
	in.Policy = plugin.DefaultQuotePolicy()
	in.Waivers = []plugin.QuoteWaiver{{Index: 0, Kind: plugin.WaiverDyeLotTolerance, Reason: "客户接受两个缸号"}}
	waived := validate(t, in)
	wantRule(t, waived, RuleWaiver, plugin.VerdictRequiresApproval, trdapi.CodeApprovalRequired)
	if f := of(waived, RuleWaiver)[0]; !f.Waivable || f.Path != "/apparel_waivers/0" || plugin.MergeFindings(waived) != plugin.VerdictRequiresApproval {
		t.Fatalf("waiver finding %+v", f)
	}
	in.Waivers = []plugin.QuoteWaiver{{Index: 0, Kind: "anything"}}
	wantRule(t, validate(t, in), RuleWaiver, plugin.VerdictReject, "INVALID_KNOWN_VALUE")
}

type opportunities struct{ crmapi.OpportunityLookups }

// Design 1.3: apparel.crm.bridge is loaded only with CRM and nothing requires it.
func TestTheCRMBridgeLoadsOnlyWithCRM(t *testing.T) {
	if b, ok := NewCRMBridge(nil); ok || b != nil {
		t.Fatal("a bridge without CRM")
	}
	b, ok := NewCRMBridge(opportunities{})
	if !ok || b.ID() != BridgeCRM {
		t.Fatal("no bridge with CRM")
	}
	if !b.Carries(crmapi.OpportunityRef{OpportunityID: "opp.1", CustomerID: "customer.1", Active: true}, "customer.1") ||
		b.Carries(crmapi.OpportunityRef{OpportunityID: "opp.1", CustomerID: "customer.2", Active: true}, "customer.1") ||
		b.Carries(crmapi.OpportunityRef{OpportunityID: "opp.1", CustomerID: "customer.1"}, "customer.1") {
		t.Fatal("the bridge carries an inactive or foreign opportunity")
	}
	if reg := New(Options{CRM: opportunities{}}); len(reg.Bridges) != 1 || reg.Bridges[0] != BridgeCRM {
		t.Fatalf("bridges %v", reg.Bridges)
	}
}

// A quote whose cost was estimated from one cost BOM for each of two styles (NB-03): each line is
// judged against the cost BOM of its own style, both cost BOMs are judged, and the findings of the
// two stay apart although they point at one path.
func TestAQuoteOfTwoStylesIsJudgedStyleByStyle(t *testing.T) {
	decided := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	matrix := []plugin.QuoteRfqLine{rfqLine("L1", "sku.1", "24"), rfqLine("L2", "sku.2", "12")}
	first, second := quoteLine(0, "L1", "sku.1", "24", "PCS", "24"), quoteLine(1, "L2", "sku.2", "12", "PCS", "12")
	first.BomID, second.BomID = "bom.1", "bom.2"
	for _, l := range []*plugin.QuoteLine{&first, &second} {
		l.Samples[0].ApprovedAt = decided.Add(-time.Hour)
	}
	in := func(one, two plugin.QuoteBOM) plugin.QuoteValidationInput {
		one.BomID, one.Path, two.BomID, two.Path = "bom.1", "/cost_snapshot_ref", "bom.2", "/cost_snapshot_ref"
		return plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{first, second}, RfqLines: matrix, BOM: &one, FurtherBOMs: []plugin.QuoteBOM{two},
			Policy: plugin.QuotePolicy{RequiredSampleStage: plugin.SamplePP, SampleMissingNeedsApproval: true, UnmeasuredNeedsApproval: true}}
	}
	clean := validate(t, in(plugin.QuoteBOM{}, plugin.QuoteBOM{}))
	wantRule(t, clean, RuleCostBOM, plugin.VerdictPass, "")
	wantRule(t, clean, RuleSampleCurrent, plugin.VerdictPass, "")
	// The second style's substitution asks for new samples of the second style's line alone.
	got := of(validate(t, in(plugin.QuoteBOM{}, plugin.QuoteBOM{SampleRequiredFrom: decided})), RuleSampleCurrent)
	if len(got) != 1 || got[0].Path != "/lines/1/sample_stage" || got[0].Subject != plugin.SamplePP+SubjectAfterSubstitution {
		t.Fatalf("sample findings %+v", got)
	}
	both := of(validate(t, in(plugin.QuoteBOM{Unmeasured: true, MissingSizes: []string{"XL"}},
		plugin.QuoteBOM{Unmeasured: true, SubstitutionUnapproved: true, UnmeasuredInputs: []string{"style:fabric_width"}})), RuleCostBOM)
	var subjects []string
	for _, f := range both {
		subjects = append(subjects, string(f.Verdict)+" "+f.Subject)
	}
	if want := []string{"reject size:XL", "requires_approval unmeasured:cost_bom_line", "reject substitution@bom.2", "requires_approval unmeasured:cost_bom_line@bom.2",
		"requires_approval unmeasured:style:fabric_width@bom.2"}; !slices.Equal(subjects, want) {
		t.Fatalf("cost BOM findings %q", subjects)
	}
	// A line whose cost BOM was not judged is never passed by another style's.
	stray := in(plugin.QuoteBOM{}, plugin.QuoteBOM{})
	stray.Lines[1].BomID = "bom.3"
	lost := of(validate(t, stray), RuleCostBOM)
	if len(lost) != 1 || lost[0].Verdict != plugin.VerdictReject || lost[0].Code != cstapi.CodeBOMUnverified || lost[0].Path != "/lines/1/rfq_line_id" {
		t.Fatalf("a line of a cost BOM nobody judged: %+v", lost)
	}
}
