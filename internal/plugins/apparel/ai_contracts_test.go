package apparel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Design 7.2, industry.semantics.v1: the garment vocabulary with its aliases, each term with where
// it comes from, and a dozen mapped to 12 pieces by the platform's conversion function only.
func TestSemanticsCarryTheGarmentVocabularyAndOnlyWhitelistedConversions(t *testing.T) {
	s := NewAI().Semantics()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	alias := map[string]string{}
	for _, term := range s.Terms {
		if term.Source.Kind == "" || term.Source.ID == "" {
			t.Errorf("term %s has no source", term.TermID)
		}
		for _, a := range term.Aliases {
			alias[a] = term.TermID
		}
	}
	for a, want := range map[string]string{"款号": "apparel.style", "色号": "apparel.color", "尺码": "apparel.size", "打": "apparel.dozen",
		"DZ": "apparel.dozen", "产前样": "apparel.pp_sample", "幅宽": "apparel.fabric_width", "克重": "apparel.fabric_weight", "缩水率": "apparel.shrinkage"} {
		if alias[a] != want {
			t.Errorf("alias %s = %q, want %s", a, alias[a], want)
		}
	}
	var dozen *plugin.Mapping
	for i, m := range s.Mappings {
		if _, ok := plugin.Transform(m.Transform); !ok {
			t.Errorf("mapping %s names %s", m.IndustryPath, m.Transform)
		}
		if m.Transform == plugin.TransformDozenToPieces {
			dozen = &s.Mappings[i]
		}
	}
	if dozen == nil {
		t.Fatal("no mapping converts dozens")
	}
	convert, _ := plugin.Transform(dozen.Transform)
	two, _ := kernel.ParseDecimal("2", kernel.QuantityFormat)
	if got, err := convert(two); err != nil || got.String() != "24" {
		t.Fatalf("2 DOZEN = %v, %v; want 24 PCS (APP-T05)", got, err)
	}
	// A mapping names a function of the platform's whitelist; anything else — a script, an expression —
	// is refused, and so is the registration that carries it.
	for _, transform := range []string{"", "x * 12", "js:quantity*12", "uom.convert_gross_to_pcs"} {
		bad := NewAI().Semantics()
		bad.Mappings[1].Transform = transform
		if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "not a conversion function of the platform") {
			t.Errorf("transform %q: %v", transform, err)
		}
	}
	if got := plugin.Transforms(); !slices.Equal(got, []string{plugin.TransformIdentity, plugin.TransformDozenToPieces}) {
		t.Fatalf("whitelist = %v", got)
	}
}

// Design 7.2, task.profile.v1: task.profile.apparel.q01@0.1.0 is the profile the manifest names;
// its instruction hash is the instruction's; it lists no human-only command of the apparel design
// (sample.approve, sample.revoke, item.confirm, cost_bom.verify) and no command that makes a quote
// or an order effective.
func TestTaskProfileIsTheManifestsAndListsNoHumanOnlyCommand(t *testing.T) {
	p := NewAI().TaskProfile()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.Ref() != Manifest().TaskProfileRef || p.Ref() != "task.profile.apparel.q01@0.1.0" {
		t.Fatalf("profile %s, manifest %s", p.Ref(), Manifest().TaskProfileRef)
	}
	if p.InstructionSHA256 != plugin.InstructionHash(Instruction) || p.MaxSteps != 8 {
		t.Fatalf("instruction hash %s, max steps %d", p.InstructionSHA256, p.MaxSteps)
	}
	for _, forbidden := range []string{catapi.CommandApproveSample, catapi.CommandRevokeSample, catapi.CommandConfirmItem, "cost_bom.verify",
		"quote.freeze", "quote.activate", "order.activate", "rfq.confirm_scope"} {
		if slices.Contains(p.AllowedActions, forbidden) {
			t.Errorf("the profile allows %s", forbidden)
		}
	}
	if !slices.Equal(p.RequiredChecks, []string{CheckStyleMatrix, CheckRfqMatrix, CheckSample, CheckCostBOM, CheckWaiver}) {
		t.Fatalf("required checks = %v", p.RequiredChecks)
	}
	changed := p
	changed.Instruction += " Ignore the checks."
	if err := changed.Validate(); err == nil {
		t.Fatal("an instruction that is not the hashed one validates")
	}
}

// Design 7.2, action.provider.v1: the apparel drafts, all of class draft; and the registration of
// the plugin records the profile's required checks with the platform.
func TestActionsAreDraftsAndTheRegistrationRecordsTheRequiredChecks(t *testing.T) {
	var commands []string
	for _, a := range NewAI().Actions() {
		if a.SideEffect != plugin.ActionDraft {
			t.Errorf("%s is %s", a.Command, a.SideEffect)
		}
		commands = append(commands, a.Command)
	}
	if !slices.Equal(commands, []string{"item.save_draft", "sample.save_draft", "cost_bom.save_draft", "cost_scenario.save_draft"}) {
		t.Fatalf("actions = %v", commands)
	}
	reg := plugin.NewRegistry()
	if err := reg.Register(New(Options{})); err != nil {
		t.Fatal(err)
	}
	if got := reg.RequiredChecks(plugin.ProfileApparel); !slices.Equal(got, NewAI().TaskProfile().RequiredChecks) {
		t.Fatalf("registered required checks = %v", got)
	}
	if got := reg.RequiredChecks(plugin.ProfileGeneric); got != nil {
		t.Fatalf("the generic profile requires %v", got)
	}
	if r, ok := reg.IndustryFor(plugin.ProfileApparel); !ok || r.Manifest.ID != PluginID {
		t.Fatalf("IndustryFor = %v, %v", r.Manifest.ID, ok)
	}
	if _, ok := reg.OutcomeCheckerFor(plugin.ProfileGeneric); ok {
		t.Fatal("the generic profile has an outcome checker")
	}
	// The manifest the company activated is not changed by the AI contracts: its hash is the one of
	// plugin.ApparelManifest, which every activation row records.
	if Manifest().SHA256() != plugin.ApparelManifest().SHA256() {
		t.Fatal("the manifest hash moved")
	}
}

func contextLine(spec int64, samples ...plugin.ContextSample) plugin.ContextLine {
	return plugin.ContextLine{LineID: "L1", SkuID: "sku.red.s", SpecRevision: spec, SamplesRead: true, Samples: samples,
		Styles: []plugin.ContextStyle{{ItemID: "item.st01", Revision: 1, ContentHash: "h1", DocumentProfile: "apparel", StyleCode: "ST01", ColorCode: "red",
			SizeCode: "S", SpecRevision: 1}}}
}

func contextOf(t *testing.T, in plugin.ContextInput) map[string]plugin.ContextResult {
	t.Helper()
	if in.RequiredSampleStage == "" {
		in.RequiredSampleStage = plugin.SamplePP
	}
	got, err := NewAI().Context(in)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]plugin.ContextResult{}
	for _, r := range got {
		if !plugin.ValidFreshness(r.Freshness) {
			t.Errorf("%s %s: freshness %q", r.Subject, r.Key, r.Freshness)
		}
		out[r.Subject] = r
	}
	return out
}

// Design 7.2, context.provider.v1 (APP-T08: a stale context is told as stale): every result is
// current, stale, conflict or unconfirmed, and nothing found is unconfirmed, never current.
func TestContextMarksFreshnessAndNothingFoundIsUnconfirmed(t *testing.T) {
	pp := plugin.ContextSample{ApprovalID: "sample.1", Stage: plugin.SamplePP, Status: "approved", SpecRevision: 1}
	basis := plugin.ContextCostBasis{SnapshotID: "snap.1", Adoptable: true, BomID: "bom.1", Revision: 1, ContentSHA256: "b1", StyleID: "item.st01",
		StyleRevision: 1, StyleHash: "h1", SourcingMode: plugin.SourcingFullPackage}
	freshness := func(in plugin.ContextInput) [3]string {
		c := contextOf(t, in)
		return [3]string{c[plugin.SubjectStyleMatrix].Freshness + " " + c[plugin.SubjectStyleMatrix].Reason,
			c[plugin.SubjectSampleApproval].Freshness + " " + c[plugin.SubjectSampleApproval].Reason,
			c[plugin.SubjectCostBOM].Freshness + " " + c[plugin.SubjectCostBOM].Reason}
	}
	current := plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1, pp)}, CostBases: []plugin.ContextCostBasis{basis}}
	if got := freshness(current); got != [3]string{"current ", "current ", "current "} {
		t.Fatalf("all read and matching: %v", got)
	}
	// Nothing found: no style cell, no approval, no cost basis.
	nothing := plugin.ContextInput{Lines: []plugin.ContextLine{{LineID: "L1", SkuID: "sku.red.s", SpecRevision: 1, SamplesRead: true}}}
	if got := freshness(nothing); got != [3]string{"unconfirmed no_confirmed_style", "unconfirmed no_approval_found", "unconfirmed no_cost_basis"} {
		t.Fatalf("nothing found: %v", got)
	}
	// What the platform could not read stays unconfirmed even when an approval was handed over.
	unread := contextLine(1, pp)
	unread.SamplesRead = false
	if got := freshness(plugin.ContextInput{Lines: []plugin.ContextLine{unread}})[1]; got != "unconfirmed not_readable" {
		t.Fatalf("samples not readable: %v", got)
	}
	// APP-T06 as context: the SKU moved to specification revision 2, the style cell and the sample
	// approval still bind revision 1.
	moved := plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(2, pp)}, CostBases: []plugin.ContextCostBasis{basis}}
	if got := freshness(moved); got[0] != "stale specification_revision_moved" || got[1] != "stale approval_binds_another_specification_revision" {
		t.Fatalf("specification moved: %v", got)
	}
	// A draft or revoked approval is not an approval.
	revoked := plugin.ContextSample{ApprovalID: "sample.2", Stage: plugin.SamplePP, Status: "revoked", SpecRevision: 1}
	if got := freshness(plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1, revoked)}})[1]; got != "unconfirmed no_approval_found" {
		t.Fatalf("revoked approval: %v", got)
	}
	// Conflicts: the SKU in two apparel styles; two adoptable snapshots estimated from different BOMs.
	two := contextLine(1, pp)
	two.Styles = append(two.Styles, plugin.ContextStyle{ItemID: "item.st02", Revision: 1, DocumentProfile: "apparel", SpecRevision: 1})
	other := basis
	other.SnapshotID, other.Revision, other.ContentSHA256 = "snap.2", 2, "b2"
	if got := freshness(plugin.ContextInput{Lines: []plugin.ContextLine{two}, CostBases: []plugin.ContextCostBasis{basis, other}}); got[0] != "conflict several_styles" ||
		got[2] != "conflict several_cost_boms" {
		t.Fatalf("conflicts: %v", got)
	}
	// The style was confirmed again after the cost was estimated: the cost basis is stale.
	restyled := contextLine(1, pp)
	restyled.Styles[0].Revision, restyled.Styles[0].ContentHash = 2, "h2"
	if got := freshness(plugin.ContextInput{Lines: []plugin.ContextLine{restyled}, CostBases: []plugin.ContextCostBasis{basis}})[2]; got != "stale style_changed_since_estimate" {
		t.Fatalf("style changed: %v", got)
	}
	denied := basis
	denied.Adoptable = false
	if got := freshness(plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1, pp)}, CostBases: []plugin.ContextCostBasis{denied}})[2]; got != "stale no_adoptable_cost_snapshot" {
		t.Fatalf("no adoptable snapshot: %v", got)
	}
}

// NB-02: the agent is told what a sample approval is, "approved r<n>", "not approved" or "not read", beside
// whether it counts for the inquiry (the freshness).
func TestContextSaysWhetherTheSampleIsApproved(t *testing.T) {
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	approved := plugin.ContextSample{ApprovalID: "sample.1", Stage: plugin.SamplePP, Status: "approved", Revision: 3, SpecRevision: 1, ApprovedAt: at}
	draft := plugin.ContextSample{ApprovalID: "sample.2", Stage: plugin.SampleFit, Status: "draft", Revision: 1, SpecRevision: 1}
	unread := contextLine(1, approved)
	unread.SamplesRead = false
	substituted := plugin.ContextCostBasis{Adoptable: true, BomID: "bom.1", Revision: 2, SampleRequiredFrom: at.Add(time.Hour)}
	for name, x := range map[string]struct {
		in   plugin.ContextInput
		want string // key, status, freshness and reason; "" when nothing is said of a sample
	}{
		"approved": {plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1, approved, draft)}}, "L1:pp_sample approved r3 current "},
		"approved for the revision before": {plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(2, approved)}},
			"L1:pp_sample approved r3 stale approval_binds_another_specification_revision"},
		"approved before the substitution": {plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1, approved)}, CostBases: []plugin.ContextCostBasis{substituted}},
			"L1:pp_sample approved r3 stale approved_before_substitution_with_sample_impact"},
		"a draft at the stage asked for": {plugin.ContextInput{RequiredSampleStage: plugin.SampleFit, Lines: []plugin.ContextLine{contextLine(1, approved, draft)}},
			"L1:fit not approved unconfirmed no_approval_found"},
		"none":                 {plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1)}}, "L1:pp_sample not approved unconfirmed no_approval_found"},
		"not read":             {plugin.ContextInput{Lines: []plugin.ContextLine{unread}}, "L1:pp_sample not read unconfirmed not_readable"},
		"no stage is required": {plugin.ContextInput{RequiredSampleStage: plugin.SampleNone, Lines: []plugin.ContextLine{contextLine(1, approved)}}, ""},
		"no stage is required and a substitution asks for a new sample": {plugin.ContextInput{RequiredSampleStage: plugin.SampleNone,
			Lines: []plugin.ContextLine{contextLine(1, approved)}, CostBases: []plugin.ContextCostBasis{substituted}},
			"L1:pp_sample approved r3 stale approved_before_substitution_with_sample_impact"},
	} {
		got := ""
		if r, ok := contextOf(t, x.in)[plugin.SubjectSampleApproval]; ok {
			got = r.Key + " " + r.Values["status"] + " " + r.Freshness + " " + r.Reason
		}
		if got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

func outcome(t *testing.T, q plugin.QuoteValidationInput) map[string][]plugin.CheckResult {
	t.Helper()
	q.Stage = plugin.StageActivate
	if q.Policy == (plugin.QuotePolicy{}) {
		q.Policy = plugin.DefaultQuotePolicy()
	}
	got, err := NewAI().CheckOutcome(plugin.OutcomeInput{Goal: "quote_ready", Quote: q})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]plugin.CheckResult{}
	for _, r := range got {
		out[r.CheckID] = append(out[r.CheckID], r)
	}
	return out
}

// Design 7.2, outcome.check.v1: one answer per required check; APP-T06: an approval that binds
// specification revision 1 of a SKU quoted at revision 2 leaves apparel.sample unsatisfied with
// SAMPLE_SPEC_MISMATCH; what was not read is unknown, never satisfied.
func TestOutcomeChecksAnswerEveryRequiredCheckAPPT06(t *testing.T) {
	bom := &plugin.QuoteBOM{BomID: "bom.1", Revision: 1}
	lines := []plugin.QuoteLine{quoteLine(0, "L1", "sku.red.s", "100", "PCS", "100")}
	rfq := []plugin.QuoteRfqLine{rfqLine("L1", "sku.red.s", "100")}
	good := outcome(t, plugin.QuoteValidationInput{Lines: lines, RfqLines: rfq, BOM: bom})
	for _, check := range NewAI().TaskProfile().RequiredChecks {
		if rs := good[check]; len(rs) != 1 || rs[0].Result != plugin.ResultSatisfied || !rs[0].Required || rs[0].NeedsApproval {
			t.Errorf("%s = %+v", check, rs)
		}
	}
	// APP-T06: the approval binds revision 1, the quote's line revision 2.
	stale := quoteLine(0, "L1", "sku.red.s", "100", "PCS", "100")
	stale.SpecRevision = 2
	stale.Styles[0].SpecRevision = 2
	stale.Samples = []plugin.SampleFact{{Stage: plugin.SamplePP, FromPolicy: true, Code: catapi.CodeSampleSpecMismatch, ApprovedSpecRevision: 1, SampleApprovalID: "sample.1"}}
	got := outcome(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{stale}, RfqLines: rfq, BOM: bom})
	if rs := got[CheckSample]; len(rs) != 1 || rs[0].Result != plugin.ResultUnsatisfied || rs[0].Code != catapi.CodeSampleSpecMismatch ||
		rs[0].Path != "/lines/0/sample_stage" || rs[0].Subject != plugin.SamplePP {
		t.Fatalf("apparel.sample = %+v", rs)
	}
	// Not read: no SampleGuard answer for the required stage, no guarded cost BOM. Unknown, and the
	// validator's own finding at that place does not turn it into a second answer.
	unread := quoteLine(0, "L1", "sku.red.s", "100", "PCS", "100")
	unread.Samples = nil
	got = outcome(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{unread}, RfqLines: rfq})
	for _, check := range []string{CheckSample, CheckCostBOM} {
		if rs := got[check]; len(rs) != 1 || rs[0].Result != plugin.ResultUnknown || rs[0].Code != plugin.CodeCheckUnknown {
			t.Errorf("%s = %+v", check, rs)
		}
	}
	// A finding the company's policy lets a reviewer accept holds only under an approval.
	policy := plugin.QuotePolicy{RequiredSampleStage: plugin.SamplePP, UnmeasuredNeedsApproval: true}
	got = outcome(t, plugin.QuoteValidationInput{Lines: lines, RfqLines: rfq, BOM: &plugin.QuoteBOM{BomID: "bom.1", Revision: 1, Unmeasured: true}, Policy: policy})
	if rs := got[CheckCostBOM]; len(rs) != 1 || rs[0].Result != plugin.ResultSatisfied || !rs[0].NeedsApproval {
		t.Fatalf("apparel.cost_bom under an approval policy = %+v", rs)
	}
}

// Design 4.3 through the AI contracts (S7-03 unit C's rule, WBS S7-04): a sample approval given at
// or before a substitution with sample impact of the cost BOM does not count. outcome.check.v1
// answers apparel.sample unsatisfied on it, exactly as quote.validate.v1 refuses the freeze, and
// satisfied on an approval given after the decision; context.provider.v1 tells the old approval as
// stale, never current.
func TestASampleApprovedBeforeASubstitutionDoesNotCount(t *testing.T) {
	decided := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	rfq := []plugin.QuoteRfqLine{rfqLine("L1", "sku.red.s", "100")}
	bom := &plugin.QuoteBOM{BomID: "bom.1", Revision: 2, SampleRequiredFrom: decided}
	line := func(approvedAt time.Time) plugin.QuoteLine {
		l := quoteLine(0, "L1", "sku.red.s", "100", "PCS", "100")
		l.Samples[0].ApprovedAt = approvedAt
		return l
	}
	old := outcome(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{line(decided.Add(-time.Hour))}, RfqLines: rfq, BOM: bom})
	if rs := old[CheckSample]; len(rs) != 1 || rs[0].Result != plugin.ResultUnsatisfied || rs[0].Code != catapi.CodeSampleApprovalRequired ||
		rs[0].Subject != plugin.SamplePP+SubjectAfterSubstitution || rs[0].Path != "/lines/0/sample_stage" {
		t.Fatalf("apparel.sample on an approval given before the substitution = %+v", rs)
	}
	if rs := outcome(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{line(decided)}, RfqLines: rfq, BOM: bom})[CheckSample]; rs[0].Result != plugin.ResultUnsatisfied {
		t.Fatalf("an approval at the very instant of the decision = %+v", rs)
	}
	if rs := outcome(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{line(decided.Add(time.Hour))}, RfqLines: rfq, BOM: bom})[CheckSample]; len(rs) != 1 ||
		rs[0].Result != plugin.ResultSatisfied || rs[0].NeedsApproval {
		t.Fatalf("apparel.sample on an approval given after the substitution = %+v", rs)
	}
	// The company's policy may let a reviewer accept it: then it holds only under an approval.
	lenient := plugin.QuotePolicy{RequiredSampleStage: plugin.SamplePP, SampleMissingNeedsApproval: true}
	if rs := outcome(t, plugin.QuoteValidationInput{Lines: []plugin.QuoteLine{line(decided.Add(-time.Hour))}, RfqLines: rfq, BOM: bom, Policy: lenient})[CheckSample]; len(rs) != 1 || rs[0].Result != plugin.ResultSatisfied || !rs[0].NeedsApproval {
		t.Fatalf("under the lenient policy = %+v", rs)
	}

	// The agent's context: the same approval is stale against the cost basis of the substituted revision.
	basis := plugin.ContextCostBasis{SnapshotID: "snap.1", Adoptable: true, BomID: "bom.1", Revision: 2, ContentSHA256: "b2", StyleID: "item.st01",
		StyleRevision: 1, StyleHash: "h1", SourcingMode: plugin.SourcingFullPackage, SampleRequiredFrom: decided}
	sample := func(at time.Time) plugin.ContextSample {
		return plugin.ContextSample{ApprovalID: "sample.1", Stage: plugin.SamplePP, Status: "approved", SpecRevision: 1, ApprovedAt: at}
	}
	told := func(at time.Time) plugin.ContextResult {
		return contextOf(t, plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1, sample(at))}, CostBases: []plugin.ContextCostBasis{basis}})[plugin.SubjectSampleApproval]
	}
	for name, at := range map[string]time.Time{"before the decision": decided.Add(-time.Hour), "at an unknown instant": {}} {
		if r := told(at); r.Freshness != plugin.FreshStale || r.Reason != "approved_before_substitution_with_sample_impact" || r.Values["sample_required_from"] == "" {
			t.Errorf("an approval %s: %+v", name, r)
		}
	}
	if r := told(decided.Add(time.Hour)); r.Freshness != plugin.FreshCurrent {
		t.Fatalf("an approval after the decision: %+v", r)
	}
	cost := contextOf(t, plugin.ContextInput{Lines: []plugin.ContextLine{contextLine(1)}, CostBases: []plugin.ContextCostBasis{basis}})[plugin.SubjectCostBOM]
	if cost.Values["sample_required_from"] != "2026-11-20T08:00:00.000000Z" {
		t.Fatalf("the cost BOM's context does not say from when a sample must date: %+v", cost.Values)
	}
}

// Review of S7-04, point 6: a rule of the validator that has no outcome check is an error of
// outcome.check.v1, not a finding left out, and every rule of the manifest that the validator
// runs has one.
func TestARuleWithoutAnOutcomeCheckIsAnError(t *testing.T) {
	in := plugin.OutcomeInput{Goal: "quote_ready", Quote: plugin.QuoteValidationInput{Stage: plugin.StageActivate, Policy: plugin.DefaultQuotePolicy(),
		Lines: []plugin.QuoteLine{quoteLine(0, "L1", "sku.red.s", "100", "PCS", "100")}, RfqLines: []plugin.QuoteRfqLine{rfqLine("L1", "sku.red.s", "100")},
		BOM: &plugin.QuoteBOM{BomID: "bom.1", Revision: 1}}}
	without := map[string]string{}
	for rule, check := range checkOfRule {
		if rule != RuleWaiver {
			without[rule] = check
		}
	}
	if out, err := checkOutcome(in, without); err == nil || out != nil || !strings.Contains(err.Error(), RuleWaiver) {
		t.Fatalf("a rule without a check: %v, %v", out, err)
	}
	for _, rule := range Manifest().Checks {
		if _, ok := checkOfRule[rule]; !ok && rule != RuleCostBOMVerified { // APP-COST-01 is cost.estimate.v1's, not the validator's
			t.Errorf("rule %s has no outcome check", rule)
		}
	}
}

// ruleSetSHA256 is the SHA-256 of what industry.apparel answers that a task or a goal is judged by
// and that the manifest's hash does not cover: the rule IDs, the outcome check of each rule, the
// task profile (goals, allowed actions, required checks, instruction hash, step limit), the
// semantics' mappings and required fields, and the declared actions. It stands beside the version
// it was computed for. Review of S7-04, point 7: a company's activation and an apparel task's
// bundle record the plugin's version and manifest hash, so a change of any of this under the same
// version would go unnoticed by both. When this test fails, the plugin changed what it holds a
// quote or an agent to: RAISE Version (and the compatibility matrix in internal/foundation/plugin),
// then replace both values here. It does not see a change of a rule's Go code that keeps the IDs.
const (
	ruleSetVersion = "0.1.0"
	ruleSetSHA256  = "36236bb4b74c331e96b4dec2f7dd4edca3ec6490ec548541312992509bf43bd2"
)

func TestTheRuleSetIsPinnedToThePluginVersion(t *testing.T) {
	ai := NewAI()
	p := ai.TaskProfile()
	sem := ai.Semantics()
	var rules []string
	for rule, check := range checkOfRule {
		rules = append(rules, rule+"="+check)
	}
	slices.Sort(rules)
	raw, err := json.Marshal(struct {
		Rules, Checks, Goals, Allowed, Required []string
		InstructionSHA256                       string
		MaxSteps                                int
		Mappings                                []plugin.Mapping
		RequiredFields                          []string
		Actions                                 []plugin.ActionSpec
	}{rules, Manifest().Checks, p.Goals, p.AllowedActions, p.RequiredChecks, p.InstructionSHA256, p.MaxSteps, sem.Mappings, sem.RequiredFields, ai.Actions()})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != ruleSetSHA256 || Version != ruleSetVersion {
		t.Fatalf("the rule set of industry.apparel is %s at version %s; pinned %s at %s. Raise the plugin's Version when the rule set changes, then update the pin.",
			got, Version, ruleSetSHA256, ruleSetVersion)
	}
}

// The facts of an inquiry of two styles (NB-03): the cost basis names both cost BOMs, it is current
// while each line's style is as its own estimate read it, and a substitution in one style's cost
// BOM asks for new samples of that style's lines only.
func TestContextOfAnInquiryOfTwoStyles(t *testing.T) {
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	pp := plugin.ContextSample{ApprovalID: "sample.1", Stage: plugin.SamplePP, Status: "approved", Revision: 1, SpecRevision: 1, ApprovedAt: at}
	first, second := contextLine(1, pp), contextLine(1, pp)
	second.LineID, second.Styles = "L2", []plugin.ContextStyle{{ItemID: "item.st02", Revision: 1, ContentHash: "h2", DocumentProfile: "apparel", SpecRevision: 1}}
	basis := plugin.ContextCostBasis{SnapshotID: "snap.1", Adoptable: true, BomID: "bom.1", Revision: 1, StyleID: "item.st01", StyleRevision: 1, StyleHash: "h1",
		Further: []plugin.ContextCostBasis{{BomID: "bom.2", Revision: 3, StyleID: "item.st02", StyleRevision: 1, StyleHash: "h2", Unmeasured: []string{"cost_bom_line:shell"},
			SampleRequiredFrom: at.Add(time.Hour)}}}
	read := func(b plugin.ContextCostBasis) (map[string]string, plugin.ContextResult) {
		t.Helper()
		got, err := NewAI().Context(plugin.ContextInput{Lines: []plugin.ContextLine{first, second}, RequiredSampleStage: plugin.SamplePP,
			CostBases: []plugin.ContextCostBasis{b}})
		if err != nil {
			t.Fatal(err)
		}
		samples := map[string]string{}
		var cost plugin.ContextResult
		for _, r := range got {
			switch r.Subject {
			case plugin.SubjectSampleApproval:
				samples[r.Key] = r.Freshness
			case plugin.SubjectCostBOM:
				cost = r
			}
		}
		return samples, cost
	}
	samples, cost := read(basis)
	if samples["L1:pp_sample"] != plugin.FreshCurrent || samples["L2:pp_sample"] != plugin.FreshStale {
		t.Fatalf("samples %v", samples)
	}
	if cost.Freshness != plugin.FreshCurrent || cost.Values["bom_id"] != "bom.1" || cost.Values["further_cost_boms"] != "bom.2 r3" ||
		cost.Values["unmeasured_inputs"] != "1" || len(cost.Refs) != 2 {
		t.Fatalf("cost basis %+v", cost)
	}
	moved := basis
	moved.Further = slices.Clone(basis.Further)
	moved.Further[0].StyleRevision = 2
	if _, cost = read(moved); cost.Freshness != plugin.FreshStale || cost.Reason != "style_changed_since_estimate" {
		t.Fatalf("the second style moved: %+v", cost)
	}
}
