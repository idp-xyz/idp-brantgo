package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// industry is a registration of an apparel task profile for the tests of this package, which may
// not import a plugin: the profile allows the RFQ draft, its instruction is one line.
type industry struct{}

func (industry) PluginID() string                        { return plugin.ApparelPluginID }
func (industry) DocumentProfile() plugin.DocumentProfile { return plugin.ProfileApparel }
func (industry) TaskProfile() plugin.TaskProfile {
	return plugin.TaskProfile{ProfileID: "task.profile.apparel.q01", ProfileVersion: "0.1.0", Goals: []string{"quote_ready", "order_active"},
		AllowedActions: []string{"rfq.save_draft"}, RequiredChecks: []string{"apparel.sample"}, InstructionRef: "instruction.test",
		Instruction: "An apparel inquiry.", InstructionSHA256: plugin.InstructionHash("An apparel inquiry."), MaxSteps: 8}
}

func apparelRegistry(t *testing.T) (*capability.Registry, plugin.Registration) {
	t.Helper()
	reg := plugin.Registration{Manifest: plugin.ApparelManifest(), TaskProfile: industry{}}
	ind, err := capability.Apparel(capability.Q01Targets{}, reg)
	if err != nil {
		t.Fatal(err)
	}
	return ind.Registry, reg
}

// ADR-BR-EXT-006, APP-T09 first half: another plugin version is another apparel bundle, and the
// runner that serves it does not run a task recorded under the old one; the generic bundle is not
// touched by either; and a bundle of a profile the runner does not serve is not run at all.
func TestATaskOfAnotherPluginVersionIsNotRunAPPT09(t *testing.T) {
	registry, reg := apparelRegistry(t)
	old, prompt, err := IndustryBundle(registry, reg, ScriptedProfile("scripted-q01-v1"), Q01DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	upgraded := reg
	upgraded.Manifest.Version = "0.2.0"
	next, _, err := IndustryBundle(registry, upgraded, ScriptedProfile("scripted-q01-v1"), Q01DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	oldRef, _ := old.Ref()
	nextRef, _ := next.Ref()
	if oldRef.BundleID != nextRef.BundleID || oldRef.SHA256 == nextRef.SHA256 {
		t.Fatalf("0.1.0 %v, 0.2.0 %v", oldRef, nextRef)
	}
	q01, _ := capability.Q01Registry(capability.Q01Targets{})
	generic, _ := Q01Bundle(q01, ScriptedProfile("scripted-q01-v1"), Q01DefaultBudget())
	genericRef, _ := generic.Ref()
	r := &Runner{Bundle: generic, Prompt: Q01Prompt, Profiles: []Profile{{Bundle: next, Prompt: prompt}}}
	r.defaults, _ = generic.DefaultBudget.Limits("runner")
	if err = r.initProfiles(genericRef); err != nil {
		t.Fatal(err)
	}
	r.ref = genericRef
	if refs := r.Refs(); len(refs) != 2 || refs[0] != genericRef || refs[1] != nextRef {
		t.Fatalf("refs %v", refs)
	}
	check := func(id, sha string) string {
		_, err := r.servedFor(tskapi.TaskView{ExecutionBundle: &tskapi.BundleRef{BundleID: id, SHA256: sha}})
		if err == nil {
			return ""
		}
		rej, _ := kernel.AsRejection(err)
		return rej.Code + " " + rej.Fields[0].Path
	}
	const incompatible = "EXECUTION_BUNDLE_INCOMPATIBLE /execution_bundle/sha256"
	for name, got := range map[string][2]string{
		"a generic task": {check(genericRef.BundleID, genericRef.SHA256), ""},
		"an apparel task of the installed version":    {check(nextRef.BundleID, nextRef.SHA256), ""},
		"an apparel task of the version before":       {check(oldRef.BundleID, oldRef.SHA256), incompatible},
		"an apparel hash under the generic bundle ID": {check(genericRef.BundleID, nextRef.SHA256), incompatible},
		"a profile the runner does not serve":         {check("q01.agent.footwear", genericRef.SHA256), incompatible},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %q, want %q", name, got[0], got[1])
		}
	}
	// A runner without the plugin serves no apparel task, whatever its hash.
	bare := &Runner{Bundle: generic, Prompt: Q01Prompt}
	if err = bare.initProfiles(genericRef); err != nil {
		t.Fatal(err)
	}
	if _, err = bare.servedFor(tskapi.TaskView{ExecutionBundle: &tskapi.BundleRef{BundleID: nextRef.BundleID, SHA256: nextRef.SHA256}}); err == nil {
		t.Fatal("a runner without the plugin runs an apparel task")
	}
	// An industry profile without a plugin fingerprint, or with another prompt than the hashed one, is refused.
	noPlugin := next
	noPlugin.Plugins = nil
	for name, p := range map[string]Profile{"no fingerprint": {Bundle: noPlugin, Prompt: prompt}, "another prompt": {Bundle: next, Prompt: prompt + " "},
		"the generic bundle ID": {Bundle: func() executionevidence.Bundle { b := next; b.BundleID = Q01BundleID; return b }(), Prompt: prompt}} {
		bad := &Runner{Bundle: generic, Prompt: Q01Prompt, Profiles: []Profile{p}}
		if err = bad.initProfiles(genericRef); err == nil {
			t.Errorf("%s: the profile is served", name)
		}
	}
}

// Review of S7-04, point 6: a task profile's step limit lowers the operator's (-max-steps), it
// never raises it; the runner's own profile takes the operator's.
func TestTheSmallerStepLimitApplies(t *testing.T) {
	for _, c := range []struct{ operator, profile, want int }{{3, 8, 3}, {20, 8, 8}, {8, 8, 8}, {5, 0, 5}} {
		tr := &turn{r: &Runner{MaxSteps: c.operator}, p: served{maxSteps: c.profile}}
		if got := tr.steps(); got != c.want {
			t.Errorf("operator %d, profile %d: %d steps, want %d", c.operator, c.profile, got, c.want)
		}
	}
}

// Review of S7-04: a hash the operator accepts does not make the runner serve a bundle of an
// industry profile it has no profile for; only an earlier bundle of its own Q01 profile is accepted
// by hash alone.
func TestAnAcceptedHashDoesNotServeAnUnservedIndustryBundle(t *testing.T) {
	q01, _ := capability.Q01Registry(capability.Q01Targets{})
	generic, _ := Q01Bundle(q01, ScriptedProfile("scripted-q01-v1"), Q01DefaultBudget())
	ref, _ := generic.Ref()
	old := executionevidence.SHA256Hex([]byte("an earlier bundle"))
	r := &Runner{Bundle: generic, Prompt: Q01Prompt, Accepts: []string{old}}
	if err := r.initProfiles(ref); err != nil {
		t.Fatal(err)
	}
	served := func(id string) error {
		_, err := r.servedFor(tskapi.TaskView{ExecutionBundle: &tskapi.BundleRef{BundleID: id, SHA256: old}})
		return err
	}
	if err := served(Q01BundleID); err != nil {
		t.Fatalf("an accepted earlier Q01 bundle: %v", err)
	}
	if err := served("q01.agent.v0"); err != nil {
		t.Fatalf("an accepted earlier bundle of the generic profile under another ID: %v", err)
	}
	if err := served(ApparelBundleID); err == nil {
		t.Fatal("an accepted hash made a runner without the apparel profile serve an apparel task")
	}
}

type badContext struct{ industry }

func (badContext) Context(plugin.ContextInput) ([]plugin.ContextResult, error) {
	return []plugin.ContextResult{{Subject: plugin.SubjectStyleMatrix, Key: "L1", Freshness: "fresh"},
		{Subject: plugin.SubjectCostBOM, Key: "inquiry", Freshness: plugin.FreshStale, Reason: "no_adoptable_cost_snapshot"}}, nil
}

// Design 7.2, context.provider.v1: what a provider answers that is not one of the four freshness
// values is told to the agent as unconfirmed, never passed on and never read as current.
func TestAnInvalidFreshnessIsToldAsUnconfirmed(t *testing.T) {
	reg := plugin.Registration{Manifest: plugin.ApparelManifest(), TaskProfile: industry{}, Context: badContext{}}
	facts, err := IndustryContext(reg, IndustryReads{})(t.Context(), tskapi.TaskView{}, time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(facts)
	got := string(raw)
	if strings.Contains(got, "fresh\"") || !strings.Contains(got, `"subject":"style_matrix","key":"L1","freshness":"unconfirmed","reason":"provider_answer_invalid"`) ||
		!strings.Contains(got, `"freshness":"stale","reason":"no_adoptable_cost_snapshot"`) {
		t.Fatalf("industry facts %s", got)
	}
}

// told keeps what the runner handed the plugin.
type told struct {
	industry
	in *plugin.ContextInput
}

func (c told) Context(in plugin.ContextInput) ([]plugin.ContextResult, error) {
	*c.in = in
	return nil, nil
}

// sampleReads answers an RFQ of one SKU twice, its sample approvals and the quotes and policies it holds.
type sampleReads struct {
	samples  error
	quotes   map[string]error // nil: the quote is there
	stage    string           // of the policy; "": POL does not have it
	resolved error
	asked    []string
}

func (r *sampleReads) GetRfq(context.Context, string) (inqapi.RfqView, error) {
	return inqapi.RfqView{Lines: []inqapi.RfqLineView{{RfqLine: inqapi.RfqLine{LineID: "L1", SkuID: "sku.1"}}, {RfqLine: inqapi.RfqLine{LineID: "L2", SkuID: "sku.1"}}, {RfqLine: inqapi.RfqLine{LineID: "L3"}}}}, nil
}

func (r *sampleReads) ListSampleApprovals(_ context.Context, q catapi.SampleApprovalQuery) (catapi.SampleApprovalPage, error) {
	r.asked = append(r.asked, q.SkuID)
	return catapi.SampleApprovalPage{SampleApprovals: []catapi.SampleApprovalSummary{
		{SampleApprovalID: "sample.pp", SampleStage: "pp_sample", Status: "approved", LastRevision: 3, SpecRevision: 5, CurrentRevision: 2,
			ApprovedSpecRevision: 4, ApprovedAt: time.Unix(100, 0)},
		{SampleApprovalID: "sample.fit", SampleStage: "fit", Status: "revoked", LastRevision: 1, SpecRevision: 4, CurrentRevision: 1},
	}}, r.samples
}

func (r *sampleReads) GetQuote(_ context.Context, id string) (trdapi.QuoteView, error) {
	policy := func(revision int64) *trdapi.ConfigRef {
		return &trdapi.ConfigRef{Kind: polapi.KindPricingPolicy, ID: "policy." + id, Revision: revision}
	}
	err, ok := r.quotes[id]
	if !ok {
		err = kernel.Reject(kernel.CodeNotFound, "/", "")
	}
	v := trdapi.QuoteView{QuoteID: id, Revisions: []trdapi.RevisionView{{Revision: 1, Status: "active", Data: trdapi.QuoteData{PricingPolicyRef: policy(1)}},
		{Revision: 2, Status: "working", Data: trdapi.QuoteData{PricingPolicyRef: policy(2)}},
		{Revision: 3, Status: trdapi.StatusDiscarded, Data: trdapi.QuoteData{PricingPolicyRef: policy(3)}}}}
	if id == "quote.bare" {
		v.Revisions = []trdapi.RevisionView{{Revision: 1, Status: "working"}}
	}
	return v, err
}

func (r *sampleReads) ResolveConfigs(_ context.Context, refs []polapi.ConfigRef, _ time.Time) (map[polapi.ConfigRef]polapi.ResolvedConfig, error) {
	out := map[polapi.ConfigRef]polapi.ResolvedConfig{}
	for _, ref := range refs {
		if r.stage != "" && ref == (polapi.ConfigRef{Kind: polapi.KindPricingPolicy, ConfigID: "policy.quote.bound", Revision: 2}) {
			out[ref] = polapi.ResolvedConfig{Data: polapi.ConfigData{PricingPolicy: &polapi.PricingPolicy{Apparel: &polapi.ApparelPolicy{RequiredSampleStage: r.stage}}}}
		}
	}
	return out, r.resolved
}

// NB-02: the runner reads the sample approvals of the inquiry's SKUs, each once, and hands them over with
// the stage the pricing policy of the task's quote requires: the policy of the quote's latest revision that
// was not discarded, and the default while there is no quote or it names no policy. What decides the stage
// and could not be read leaves the approvals unread; the default is not taken for it.
func TestTheRunnerReadsTheSamplesTheQuotesPolicyAsksFor(t *testing.T) {
	bound := &tskapi.BindingView{QuoteID: "quote.bound", State: tskapi.BindingBound}
	gone := errors.New("no connection")
	for name, x := range map[string]struct {
		reads sampleReads
		view  tskapi.TaskView
		stage string
		read  bool
	}{
		"no quote":                       {sampleReads{}, tskapi.TaskView{}, "pp_sample", true},
		"a target that is not saved yet": {sampleReads{}, tskapi.TaskView{Target: tskapi.Target{QuoteID: "quote.new"}}, "pp_sample", true},
		"a quote without a policy":       {sampleReads{quotes: map[string]error{"quote.bare": nil}}, tskapi.TaskView{Target: tskapi.Target{QuoteID: "quote.bare"}}, "pp_sample", true},
		"the policy of the bound quote":  {sampleReads{quotes: map[string]error{"quote.bound": nil}, stage: "fit"}, tskapi.TaskView{Target: tskapi.Target{QuoteID: "quote.new"}, Binding: bound}, "fit", true},
		"a policy that asks for none":    {sampleReads{quotes: map[string]error{"quote.bound": nil}, stage: "none"}, tskapi.TaskView{Binding: bound}, "none", true},
		"a quote the agent may not read": {sampleReads{quotes: map[string]error{"quote.bound": kernel.Reject(kernel.CodePermissionDenied, "/", "")}}, tskapi.TaskView{Binding: bound}, "pp_sample", false},
		"a quote that did not answer":    {sampleReads{quotes: map[string]error{"quote.bound": gone}}, tskapi.TaskView{Binding: bound}, "pp_sample", false},
		"a policy that did not answer":   {sampleReads{quotes: map[string]error{"quote.bound": nil}, resolved: gone}, tskapi.TaskView{Binding: bound}, "pp_sample", false},
		"a policy POL does not have":     {sampleReads{quotes: map[string]error{"quote.bound": nil}}, tskapi.TaskView{Binding: bound}, "pp_sample", false},
		"samples that did not answer":    {sampleReads{samples: gone}, tskapi.TaskView{}, "pp_sample", false},
	} {
		var in plugin.ContextInput
		reg := plugin.Registration{Manifest: plugin.ApparelManifest(), TaskProfile: industry{}, Context: told{in: &in}}
		x.view.Target.RfqID = "rfq.1"
		if _, err := IndustryContext(reg, IndustryReads{Rfqs: &x.reads, Samples: &x.reads, Quotes: &x.reads, Configs: &x.reads})(t.Context(), x.view, time.Unix(1000, 0)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if in.RequiredSampleStage != x.stage || len(in.Lines) != 2 || in.Lines[0].SamplesRead != x.read || in.Lines[1].SamplesRead != x.read {
			t.Errorf("%s: stage %s, lines %+v; want %s, read %t", name, in.RequiredSampleStage, in.Lines, x.stage, x.read)
		}
		if want := "[{sample.pp pp_sample approved 2 4 " + time.Unix(100, 0).String() + "} {sample.fit fit revoked 1 4 0001-01-01 00:00:00 +0000 UTC}]"; x.read &&
			(fmt.Sprint(in.Lines[0].Samples) != want || len(x.reads.asked) != 1) {
			t.Errorf("%s: samples %v, asked %v", name, in.Lines[0].Samples, x.reads.asked)
		}
	}
	// A turn that ended reads nothing on.
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	reg := plugin.Registration{Manifest: plugin.ApparelManifest(), TaskProfile: industry{}, Context: told{in: &plugin.ContextInput{}}}
	reads := &sampleReads{}
	if _, err := IndustryContext(reg, IndustryReads{Rfqs: reads, Samples: reads})(ended, tskapi.TaskView{Target: tskapi.Target{RfqID: "rfq.1"}}, time.Unix(1, 0)); !errors.Is(err, context.Canceled) {
		t.Fatalf("a turn that ended: %v", err)
	}
}
