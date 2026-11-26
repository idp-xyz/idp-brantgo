package plugin

import (
	"strings"
	"testing"
)

type fakeAI struct {
	id      string
	profile DocumentProfile
	task    TaskProfile
	answers []CheckResult
	actions []ActionSpec
}

func (f fakeAI) PluginID() string                                 { return f.id }
func (f fakeAI) DocumentProfile() DocumentProfile                 { return f.profile }
func (f fakeAI) TaskProfile() TaskProfile                         { return f.task }
func (f fakeAI) Actions() []ActionSpec                            { return f.actions }
func (f fakeAI) CheckOutcome(OutcomeInput) ([]CheckResult, error) { return f.answers, nil }

func taskProfile(checks ...string) TaskProfile {
	const text = "instruction"
	return TaskProfile{ProfileID: "task.profile.apparel.q01", ProfileVersion: ContractVersionAI, Goals: []string{"quote_ready"},
		AllowedActions: []string{"rfq.save_draft"}, RequiredChecks: checks, InstructionRef: "instruction.x", Instruction: text,
		InstructionSHA256: InstructionHash(text), MaxSteps: 8}
}

// Baseline 18.1 (APP-T08): the platform's registration decides whether a check is required. An
// answer that says required false removes nothing; a registered check nobody answered, or answered
// with something that is not a result, is unknown; an unregistered check counts only when its
// answer says it is required (the union of the public and the industry's checks).
func TestMergeOutcomeIgnoresRequiredFalseAPPT08(t *testing.T) {
	required := []string{"apparel.sample", "apparel.cost_bom", "apparel.waiver"}
	got := MergeOutcome(required, []CheckResult{
		{CheckID: "apparel.sample", Required: false, Result: ResultUnsatisfied, Code: "SAMPLE_SPEC_MISMATCH"},
		{CheckID: "apparel.cost_bom", Required: false, Result: "done"},
		{CheckID: "apparel.note", Required: false, Result: ResultUnsatisfied, Code: "X"},
		{CheckID: "apparel.extra", Required: true, Result: ResultError, Code: "Y"},
	})
	want := []CheckResult{
		{CheckID: "apparel.sample", Required: true, Result: ResultUnsatisfied, Code: "SAMPLE_SPEC_MISMATCH"},
		{CheckID: "apparel.cost_bom", Required: true, Result: ResultUnknown, Code: CodeCheckUnknown},
		{CheckID: "apparel.waiver", Required: true, Result: ResultUnknown, Code: CodeCheckUnknown},
		{CheckID: "apparel.extra", Required: true, Result: ResultError, Code: "Y"},
	}
	if len(got) != len(want) {
		t.Fatalf("merged = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("merged[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	// No answer at all (the plugin is out of reach): every registered check is unknown.
	for _, r := range MergeOutcome(required, nil) {
		if r.Result != ResultUnknown || r.Code != CodeCheckUnknown || !r.Required {
			t.Errorf("unanswered %+v", r)
		}
	}
}

// Baseline 18.1: the registration records the required checks, refuses a second plugin that reuses
// a check's name, a provider of another plugin or profile, a contract the manifest does not
// declare, a task profile that is not the manifest's, required checks without an outcome checker
// and an action that is not a draft.
func TestRegistryRecordsRequiredChecksAndRefusesWhatDoesNotFit(t *testing.T) {
	ai := fakeAI{id: ApparelPluginID, profile: ProfileApparel, task: taskProfile("apparel.sample")}
	r := NewRegistry()
	if err := r.Register(Registration{Manifest: ApparelManifest(), TaskProfile: ai, Outcome: ai}); err != nil {
		t.Fatal(err)
	}
	if got := r.RequiredChecks(ProfileApparel); len(got) != 1 || got[0] != "apparel.sample" {
		t.Fatalf("required = %v", got)
	}
	other := ApparelManifest()
	other.ID = "industry.other"
	second := fakeAI{id: other.ID, profile: ProfileApparel, task: taskProfile("apparel.sample")}
	if err := r.Register(Registration{Manifest: other, TaskProfile: second, Outcome: second}); err == nil {
		t.Fatal("a second task profile of the profile registers")
	}
	for name, reg := range map[string]Registration{
		"another plugin's provider": {Manifest: ApparelManifest(), Outcome: fakeAI{id: "industry.other", profile: ProfileApparel}},
		"another profile":           {Manifest: ApparelManifest(), Outcome: fakeAI{id: ApparelPluginID, profile: ProfileGeneric}},
		"checks without a checker":  {Manifest: ApparelManifest(), TaskProfile: ai},
		"another task profile": {Manifest: ApparelManifest(), Outcome: ai, TaskProfile: fakeAI{id: ApparelPluginID, profile: ProfileApparel,
			task: func() TaskProfile { p := taskProfile("apparel.sample"); p.ProfileID = "task.profile.other"; return p }()}},
		"a submitting action": {Manifest: ApparelManifest(), Actions: fakeAI{id: ApparelPluginID, profile: ProfileApparel,
			actions: []ActionSpec{{Command: "quote.activate", Context: "trd", SideEffect: "submit"}}}},
	} {
		if err := NewRegistry().Register(reg); err == nil {
			t.Errorf("%s registers", name)
		}
	}
	undeclared := ApparelManifest()
	undeclared.Capabilities = []string{CapabilityCost}
	if err := NewRegistry().Register(Registration{Manifest: undeclared, Outcome: ai}); err == nil || !strings.Contains(err.Error(), "does not declare") {
		t.Fatalf("an undeclared contract: %v", err)
	}
}

func TestTaskBundleIDNamesTheProfile(t *testing.T) {
	if got := TaskBundleID("q01.agent", ProfileGeneric); got != "q01.agent" {
		t.Fatal(got)
	}
	id := TaskBundleID("q01.agent", ProfileApparel)
	if id != "q01.agent.apparel" || ProfileOfBundle(id) != ProfileApparel || ProfileOfBundle("q01.agent") != ProfileGeneric {
		t.Fatalf("%s, %s, %s", id, ProfileOfBundle(id), ProfileOfBundle("q01.agent"))
	}
}
