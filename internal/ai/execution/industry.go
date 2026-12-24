package execution

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/codes"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/gateway"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Industry task profiles of the runner (WBS S7-04; apparel design 7.2; ADR-BR-EXT-006).
//
// The runner serves the Q01 task profile under its own bundle (q01.agent) and, beside it, one
// bundle for each industry task profile a plugin of this process registered: q01.agent.apparel for
// task.profile.apparel.q01@0.1.0. A task runs under the bundle its execution_bundle names. An
// industry bundle carries the plugin's fingerprint, its own instruction and its own tool list;
// q01.agent carries none of that and is, byte for byte, the bundle it was (q01_tools_pin_test.go),
// so a generic task in flight is not paused by the existence of a plugin.
//
// A task of an industry profile stops before any model call, EXECUTION_BUNDLE_INCOMPATIBLE (CT14),
// when the plugin it was started under is not the plugin that is installed:
//
//   - another plugin version or manifest in this process is another bundle hash
//     (/execution_bundle/sha256), which is the mechanism every bundle has;
//   - a company whose activation of the plugin is missing or disabled, or names another version or
//     manifest than the bundle's fingerprint, is refused at /execution_bundle/plugins/<plugin id>.
//     The runner reads the activation through the plugin platform's guard function
//     (brant_ext.guard_plugin_active_v1, FOR SHARE for the length of that read) on the AI layer's
//     own transaction owner. A plugin that is draining (plugin.enter_readonly) still serves the
//     tasks in flight (design 7.1).

// Profile is an industry task profile the runner serves beside its own.
type Profile struct {
	Bundle   executionevidence.Bundle
	Prompt   string          // the system prompt; its SHA-256 is the bundle's
	Gateway  gateway.Gateway // over the profile's capability registry
	MaxSteps int             // model turns per task and pass; 0: the runner's
	// Context returns the industry member of a task's facts: what the platform read for the agent of
	// the industry's records, with its freshness (context.provider.v1). Nil: none.
	Context func(ctx context.Context, v tskapi.TaskView, now time.Time) (any, error)
}

// served is the task profile a turn runs under.
type served struct {
	bundle   executionevidence.Bundle
	ref      executionevidence.Ref
	prompt   string
	gateway  gateway.Gateway
	maxSteps int // 0: the runner's MaxSteps
	defaults executionevidence.Limits
	industry *Profile
}

// steps is the number of model turns a turn may take: the smaller of the profile's limit and the
// runner's. A task profile may lower the operator's limit, never raise it.
func (t *turn) steps() int {
	if p := t.p.maxSteps; p > 0 && (t.r.MaxSteps <= 0 || p < t.r.MaxSteps) {
		return p
	}
	return t.r.MaxSteps
}

// ApparelBundleID is the ID of the apparel task profile's bundle.
var ApparelBundleID = plugin.TaskBundleID(Q01BundleID, plugin.ProfileApparel)

// IndustryPrompt is the system prompt of an industry task profile: the Q01 prompt, the profile's
// instruction and the industry's vocabulary, each term with its aliases, in the order the plugin
// lists them. It is a function of the registration alone, so its hash moves when the instruction
// or the vocabulary does, and with it the bundle.
func IndustryPrompt(reg plugin.Registration) (string, error) {
	if reg.TaskProfile == nil {
		return "", fmt.Errorf("execution: %s registers no task profile", reg.Manifest.ID)
	}
	var b strings.Builder
	b.WriteString(Q01Prompt)
	b.WriteString("\n\n")
	b.WriteString(reg.TaskProfile.TaskProfile().Instruction)
	if reg.Semantics != nil {
		s := reg.Semantics.Semantics()
		b.WriteString("\n\nVocabulary (" + s.SemanticsID + "@" + s.Version + "): the words people use, and what they mean here.\n")
		for _, t := range s.Terms {
			b.WriteString("- " + t.Label)
			if len(t.Aliases) > 0 {
				b.WriteString(": " + strings.Join(t.Aliases, ", "))
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// PluginFingerprint is the bundle's fingerprint of a plugin's manifest (ADR-BR-EXT-006).
func PluginFingerprint(m plugin.PluginManifest) executionevidence.PluginRef {
	return executionevidence.PluginRef{ID: m.ID, Version: m.Version, ContractVersion: m.ContractVersion, ManifestSHA256: m.SHA256()}
}

// IndustryBundle returns the ExecutionBundle and the prompt of the task profile reg registers,
// over registry (the profile's capabilities), with the model profile and the default budget of the
// runner. The bundle names reg's plugin, so it is a bundle of that plugin version and manifest only.
func IndustryBundle(registry *capability.Registry, reg plugin.Registration, profile executionevidence.ModelProfile,
	budget executionevidence.BudgetSpec) (executionevidence.Bundle, string, error) {
	prompt, err := IndustryPrompt(reg)
	if err != nil {
		return executionevidence.Bundle{}, "", err
	}
	tp := reg.TaskProfile.TaskProfile()
	tools, err := executionevidence.ToolsOf(registry)
	if err != nil {
		return executionevidence.Bundle{}, "", err
	}
	var goals []string
	for _, g := range tp.Goals {
		v, ok := tskapi.GoalVersion(g)
		if !ok {
			return executionevidence.Bundle{}, "", fmt.Errorf("execution: task profile %s names goal %s", tp.Ref(), g)
		}
		goals = append(goals, g+"@"+strconv.FormatInt(v, 10))
	}
	b := executionevidence.Bundle{BundleID: plugin.TaskBundleID(Q01BundleID, reg.TaskProfile.DocumentProfile()), Application: executionevidence.Application,
		TaskProfile: tp.Ref(), Goals: goals, Model: profile, PromptSHA256: executionevidence.SHA256Hex([]byte(prompt)), Tools: tools,
		Canonicalization: executionevidence.Canonicalization, DefaultBudget: budget,
		Plugins: []executionevidence.PluginRef{PluginFingerprint(reg.Manifest)}}
	return b, prompt, b.Validate()
}

// initProfiles computes what the runner serves: its own profile and each industry profile.
func (r *Runner) initProfiles(ref executionevidence.Ref) error {
	// maxSteps 0: the runner's own profile takes Runner.MaxSteps as it is when a turn runs.
	r.own = served{bundle: r.Bundle, ref: ref, prompt: r.Prompt, gateway: r.Gateway, defaults: r.defaults}
	r.profiles = nil
	seen := map[string]bool{ref.BundleID: true}
	for i := range r.Profiles {
		p := &r.Profiles[i]
		pref, err := p.Bundle.Ref()
		if err != nil {
			return err
		}
		switch {
		case seen[pref.BundleID]:
			return fmt.Errorf("execution: two task profiles share the bundle ID %s", pref.BundleID)
		case executionevidence.SHA256Hex([]byte(p.Prompt)) != p.Bundle.PromptSHA256:
			return fmt.Errorf("execution: the prompt of %s is not the bundle's prompt template", pref.BundleID)
		case len(p.Bundle.Plugins) == 0:
			return fmt.Errorf("execution: the industry bundle %s names no plugin", pref.BundleID)
		}
		seen[pref.BundleID] = true
		limits, err := p.Bundle.DefaultBudget.Limits("runner")
		if err != nil {
			return err
		}
		r.profiles = append(r.profiles, served{bundle: p.Bundle, ref: pref, prompt: p.Prompt, gateway: p.Gateway, maxSteps: p.MaxSteps, defaults: limits,
			industry: p})
	}
	return nil
}

// Refs returns the references of every bundle the runner serves (after Init): its own first, then
// the industry profiles' in the order configured. An AI task names one of them.
func (r *Runner) Refs() []executionevidence.Ref {
	out := []executionevidence.Ref{r.ref}
	for _, p := range r.profiles {
		out = append(out, p.ref)
	}
	return out
}

// RefOf returns the reference of the bundle with ID bundleID that the runner serves, or false.
func (r *Runner) RefOf(bundleID string) (executionevidence.Ref, bool) {
	for _, ref := range r.Refs() {
		if ref.BundleID == bundleID {
			return ref, true
		}
	}
	return executionevidence.Ref{}, false
}

// servedFor returns the profile task v runs under: the one whose bundle the task names at its
// SHA-256, or at a SHA-256 the runner lists as compatible. A task without a bundle, with a bundle
// of another hash, or with a bundle of a profile this runner does not serve, is not run.
func (r *Runner) servedFor(v tskapi.TaskView) (served, error) {
	b := v.ExecutionBundle
	if b == nil {
		return served{}, codes.Reject(codes.ExecutionBundleIncompatible, "/execution_bundle")
	}
	for _, s := range append([]served{r.own}, r.profiles...) {
		if b.BundleID != s.ref.BundleID {
			continue
		}
		if b.SHA256 == s.ref.SHA256 || slices.Contains(r.Accepts, b.SHA256) {
			return s, nil
		}
		return served{}, codes.Reject(codes.ExecutionBundleIncompatible, "/execution_bundle/sha256")
	}
	if slices.Contains(r.Accepts, b.SHA256) && plugin.ProfileOfBundle(b.BundleID) == plugin.ProfileGeneric {
		// An earlier bundle of the runner's own profile that it still runs (baseline 17.3).
		return r.own, nil
	}
	return served{}, codes.Reject(codes.ExecutionBundleIncompatible, "/execution_bundle/sha256")
}

// checkPlugins checks, for a task of an industry profile, that the company's activation of every
// plugin the bundle names is the plugin of the bundle's fingerprint, active or draining; then it
// records the bundle in the scope, which a company without the plugin never holds.
func (t *turn) checkPlugins() error {
	p := t.p.industry
	if p == nil {
		return nil
	}
	// A task whose bundle is an earlier one the runner still accepts (Accepts: another model profile,
	// another prompt) was started under the plugin that bundle recorded. Accepting the hash does not
	// accept another plugin: the recorded fingerprint must be the profile's own, or the task was
	// started under a plugin that is no longer the one installed. A bundle this scope never recorded
	// says nothing about its plugin, which is not taken as "the same".
	if b := t.view.ExecutionBundle; b != nil && b.SHA256 != t.p.ref.SHA256 {
		recorded, err := t.r.Evidence.GetBundle(t.agent, executionevidence.Ref{BundleID: b.BundleID, SHA256: b.SHA256})
		if err != nil {
			return err
		}
		for _, want := range t.p.bundle.Plugins {
			if recorded == nil {
				return codes.Reject(codes.ExecutionBundleIncompatible, "/execution_bundle/plugins/"+want.ID)
			}
			if got, ok := recorded.Plugin(want.ID); !ok || got != want || len(recorded.Plugins) != len(t.p.bundle.Plugins) {
				return codes.Reject(codes.ExecutionBundleIncompatible, "/execution_bundle/plugins/"+want.ID)
			}
		}
	}
	if inactive, err := t.r.inactivePlugin(t.agent, t.scope, t.p); err != nil {
		return err
	} else if inactive != "" {
		return codes.Reject(codes.ExecutionBundleIncompatible, "/execution_bundle/plugins/"+inactive)
	}
	key := string(t.scope.Tenant) + "/" + string(t.scope.Company) + "/" + t.p.ref.BundleID
	t.r.mu.Lock()
	recorded := t.r.recorded[key]
	t.r.mu.Unlock()
	if recorded {
		return nil
	}
	if _, err := t.r.Evidence.PutBundle(t.agent, t.p.bundle); err != nil {
		return fmt.Errorf("execution: recording bundle %s in %s: %w", t.p.ref.BundleID, t.scope, err)
	}
	t.r.mu.Lock()
	t.r.recorded[key] = true
	t.r.mu.Unlock()
	return nil
}

// Activated reports whether the company of exec's scope has the plugin of fingerprint want active or draining for
// profile: its activation names that version and that manifest.
func Activated(ctx context.Context, exec bentopg.Executor, want executionevidence.PluginRef, profile string) (bool, error) {
	got, err := plugin.ReadActivation(ctx, exec, want.ID, profile)
	return err == nil && got.InFlight("/") == nil && got.Version == want.Version && got.ManifestSHA256 == want.ManifestSHA256, err
}

// inactivePlugin returns the ID of the first plugin of p's bundle that is not Activated in the company of scope; empty
// when every one is, and for a bundle that names none.
func (r *Runner) inactivePlugin(ctx context.Context, scope kernel.Scope, p served) (string, error) {
	profile := string(plugin.ProfileOfBundle(p.ref.BundleID))
	for _, want := range p.bundle.Plugins {
		var active bool
		err := policy.WithinScope(ctx, r.DB, scope, func(ctx context.Context, exec bentopg.Executor) error {
			var err error
			active, err = Activated(ctx, exec, want, profile)
			return err
		})
		if err != nil || !active {
			return want.ID, err
		}
	}
	return "", nil
}

// Inquiries reads an RFQ as the task's agent (INQ's audited rfq.get).
type Inquiries interface {
	GetRfq(ctx context.Context, rfqID string) (inqapi.RfqView, error)
}

// checkProfile compares the document profile of the task's bundle with the profile of the RFQ the
// task targets, read as the agent. A task is of a profile only because task.create named that
// profile's bundle, and its agent drafts in that profile: a generic task pointed at an apparel
// inquiry would save it back without the industry's rules, and an apparel task would mark a
// generic one. The runner acts for neither: DOCUMENT_PROFILE_MISMATCH at /target/rfq_id, before
// anything is reconciled, sent or asked of a model. An RFQ that does not exist yet is created by
// the agent's draft in the bundle's profile; one the agent may not read is not judged here (INQ
// refuses a draft that would change an RFQ's profile).
func (t *turn) checkProfile() error {
	id := t.view.Target.RfqID
	if id == "" || t.r.Rfqs == nil {
		return nil
	}
	rfq, err := t.r.Rfqs.GetRfq(t.agent, id)
	if err != nil {
		if _, refused := kernel.AsRejection(err); refused {
			return nil
		}
		return err
	}
	want := plugin.ProfileOfBundle(t.p.ref.BundleID)
	if got, err := plugin.Canonical(rfq.DocumentProfile, "/target/rfq_id"); err != nil || got != want {
		return plugin.ProfileMismatch("/target/rfq_id")
	}
	return nil
}

// IndustryReads are the reads the runner makes, as the task's agent, for the industry member of a
// task's facts. Each is the owning context's own audited or scoped read: what the agent may not
// read is not read for it, and is told as unconfirmed.
type IndustryReads struct {
	Rfqs interface {
		GetRfq(ctx context.Context, rfqID string) (inqapi.RfqView, error)
	}
	Skus interface {
		GetSku(ctx context.Context, skuID string) (catapi.SkuView, error)
	}
	Styles    catapi.StyleLookups
	Snapshots cstapi.RfqSnapshotQueries
	Estimates cstapi.SnapshotLookups
	// BOMs reads a cost BOM (cost_bom.get) for the instant from which a sample approval must date
	// after a substitution with sample impact (design 4.3); nil leaves that instant unread.
	BOMs cstapi.CostBOMQueries
	// Samples reads the sample approvals of a SKU (sample_approval.list). Quotes and Configs tell the
	// stage they are asked for: the pricing policy of the task's quote.
	Samples interface {
		ListSampleApprovals(ctx context.Context, q catapi.SampleApprovalQuery) (catapi.SampleApprovalPage, error)
	}
	Quotes interface {
		GetQuote(ctx context.Context, quoteID string) (trdapi.QuoteView, error)
	}
	Configs interface {
		ResolveConfigs(ctx context.Context, refs []polapi.ConfigRef, at time.Time) (map[polapi.ConfigRef]polapi.ResolvedConfig, error)
	}
}

// industryFacts is the industry member of a task's facts.
type industryFacts struct {
	Profile     string        `json:"profile"`
	TaskProfile string        `json:"task_profile"`
	Plugin      string        `json:"plugin"`
	ObservedAt  string        `json:"observed_at"`
	Context     []contextFact `json:"context"`
	Note        string        `json:"note"`
}

type contextFact struct {
	Subject   string              `json:"subject"`
	Key       string              `json:"key"`
	Freshness string              `json:"freshness"`
	Reason    string              `json:"reason,omitempty"`
	Values    map[string]string   `json:"values,omitempty"`
	Refs      []plugin.ContextRef `json:"refs,omitempty"`
}

const industryNote = "freshness current: read and matching now. stale or conflict: name it and leave the decision to people. " +
	"unconfirmed: nothing was found or nothing could be read; it is never approved, confirmed or satisfied."

// IndustryContext returns the Context function of a profile: it reads, as the agent, the inquiry
// the task targets (its RFQ's lines, the confirmed specification revision of their SKUs, the style
// cells that hold them, their sample approvals with the stage the company requires, and the cost bases
// of the RFQ's cost snapshots), hands them to the plugin's context.provider.v1 and returns its results
// as the facts' industry member. A read that is refused or fails leaves its part unread, which the
// provider tells as unconfirmed.
func IndustryContext(reg plugin.Registration, reads IndustryReads) func(ctx context.Context, v tskapi.TaskView, now time.Time) (any, error) {
	if reg.Context == nil || reg.TaskProfile == nil {
		return nil
	}
	return func(ctx context.Context, v tskapi.TaskView, now time.Time) (any, error) {
		in := plugin.ContextInput{RequiredSampleStage: plugin.DefaultQuotePolicy().RequiredSampleStage}
		unread := func(err error) error {
			// A refusal (not created yet, not readable) is an unread part; anything else fails the turn
			// only when the request itself ended.
			if ctx.Err() != nil {
				return errors.Join(err, ctx.Err())
			}
			return nil
		}
		if v.Target.RfqID != "" && reads.Rfqs != nil {
			rfq, err := reads.Rfqs.GetRfq(ctx, v.Target.RfqID)
			if err != nil {
				if err = unread(err); err != nil {
					return nil, err
				}
			}
			var ids []string
			for _, l := range rfq.Lines {
				if l.SkuID == "" {
					continue
				}
				in.Lines = append(in.Lines, plugin.ContextLine{LineID: l.LineID, SkuID: l.SkuID})
				ids = append(ids, l.SkuID)
			}
			ids = slices.Compact(slices.Sorted(slices.Values(ids)))
			var samples map[string][]plugin.ContextSample
			in.RequiredSampleStage, samples = sampleApprovals(ctx, reads, v, ids, now)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			cells := map[string][]catapi.StyleCell{}
			if reads.Styles != nil && len(ids) > 0 && catapi.ValidateStyleLookup(ids) == nil {
				if cells, err = reads.Styles.ResolveStyleCells(ctx, ids); err != nil {
					if err = unread(err); err != nil {
						return nil, err
					}
					cells = nil
				}
			}
			for i := range in.Lines {
				l := &in.Lines[i]
				l.Samples, l.SamplesRead = samples[l.SkuID]
				if reads.Skus != nil {
					if sku, err := reads.Skus.GetSku(ctx, l.SkuID); err == nil {
						for _, r := range sku.Revisions {
							l.SpecRevision = max(l.SpecRevision, r.Revision)
						}
					} else if err = unread(err); err != nil {
						return nil, err
					}
				}
				for _, c := range cells[l.SkuID] {
					l.Styles = append(l.Styles, plugin.ContextStyle{ItemID: c.ItemID, Revision: c.Revision, ContentHash: c.ContentHash,
						DocumentProfile: c.DocumentProfile, StyleCode: c.StyleCode, ColorCode: c.ColorCode, SizeCode: c.SizeCode, SpecRevision: c.SpecRevision})
				}
			}
			if reads.Snapshots != nil && reads.Estimates != nil {
				bases, err := costBases(ctx, reads, v.Target.RfqID, now)
				if err != nil {
					if err = unread(err); err != nil {
						return nil, err
					}
				}
				in.CostBases = bases
			}
		}
		results, err := reg.Context.Context(in)
		if err != nil {
			return nil, err
		}
		m := reg.Manifest
		out := industryFacts{Profile: string(reg.Context.DocumentProfile()), TaskProfile: reg.TaskProfile.TaskProfile().Ref(),
			Plugin: m.ID + "@" + m.Version, ObservedAt: kernel.FormatTimestamp(now), Context: []contextFact{}, Note: industryNote}
		for _, r := range results {
			if !plugin.ValidFreshness(r.Freshness) {
				// An answer that is no freshness is not taken as one: the platform says unconfirmed.
				r.Freshness, r.Reason = plugin.FreshUnconfirmed, "provider_answer_invalid"
			}
			out.Context = append(out.Context, contextFact{Subject: r.Subject, Key: r.Key, Freshness: r.Freshness, Reason: r.Reason, Values: r.Values, Refs: r.Refs})
		}
		return out, nil
	}
}

// sampleApprovals reads the sample approvals of the SKUs ids and the stage the company requires one at. A
// SKU that is not among the answers was not read. None is when the stage could not be: the plugin's default
// is not taken for it.
func sampleApprovals(ctx context.Context, reads IndustryReads, v tskapi.TaskView, ids []string, now time.Time) (string, map[string][]plugin.ContextSample) {
	stage, known := requiredSampleStage(ctx, reads, v, now)
	if !known || reads.Samples == nil {
		return stage, nil
	}
	out := map[string][]plugin.ContextSample{}
	for _, id := range ids {
		page, err := reads.Samples.ListSampleApprovals(ctx, catapi.SampleApprovalQuery{SkuID: id})
		if err != nil {
			continue
		}
		out[id] = nil
		for _, s := range page.SampleApprovals { // one for each stage at most
			a := plugin.ContextSample{ApprovalID: s.SampleApprovalID, Stage: s.SampleStage, Status: s.Status, Revision: s.LastRevision,
				SpecRevision: s.SpecRevision}
			if !s.ApprovedAt.IsZero() {
				a.Revision, a.SpecRevision, a.ApprovedAt = s.CurrentRevision, s.ApprovedSpecRevision, s.ApprovedAt
			}
			out[id] = append(out[id], a)
		}
	}
	return stage, out
}

// requiredSampleStage returns the sample stage the pricing policy of the task's quote requires: the policy
// the quote's latest revision names, a discarded one aside. It is the plugin's default while there is no
// quote or it names no policy, as TRD judges such a quote. known is false when the agent could not read what
// decides it.
func requiredSampleStage(ctx context.Context, reads IndustryReads, v tskapi.TaskView, now time.Time) (stage string, known bool) {
	stage = plugin.DefaultQuotePolicy().RequiredSampleStage
	id := v.Target.QuoteID
	if v.Binding != nil && v.Binding.State == tskapi.BindingBound {
		id = v.Binding.QuoteID
	}
	if id == "" {
		return stage, true
	}
	if reads.Quotes == nil || reads.Configs == nil {
		return stage, false
	}
	q, err := reads.Quotes.GetQuote(ctx, id)
	if err != nil {
		rej, refused := kernel.AsRejection(err)
		return stage, refused && rej.Code == kernel.CodeNotFound // the task's target before its draft is saved
	}
	for _, r := range slices.Backward(q.Revisions) {
		if r.Status == trdapi.StatusDiscarded {
			continue
		}
		ref := r.Data.PricingPolicyRef
		if ref == nil {
			break
		}
		policy := polapi.ConfigRef{Kind: ref.Kind, ConfigID: ref.ID, Revision: ref.Revision}
		got, err := reads.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{policy}, now)
		if err != nil || got[policy].Data.PricingPolicy == nil {
			return stage, false
		}
		return got[policy].Data.PricingPolicy.ApparelPolicyOf().RequiredSampleStage, true
	}
	return stage, true
}

// costBases returns the cost bases of the cost snapshots of rfq the agent sees, oldest first: the
// cost BOM revision each snapshot's estimate was computed from, one for each style.
func costBases(ctx context.Context, reads IndustryReads, rfq string, now time.Time) ([]plugin.ContextCostBasis, error) {
	list, err := reads.Snapshots.SnapshotsOfRfq(ctx, rfq)
	if err != nil {
		return nil, err
	}
	// A snapshot the agent sees and may not read (Restricted) has no result hash here and no cost
	// basis in the facts: it is not asked about, since a reference without a hash would be resolved.
	list.Snapshots = slices.DeleteFunc(slices.Clone(list.Snapshots), func(s cstapi.RfqSnapshot) bool { return s.Restricted })
	var refs []cstapi.CostSnapshotRef
	for _, s := range list.Snapshots {
		refs = append(refs, cstapi.CostSnapshotRef{SnapshotID: s.SnapshotID, ResultHash: s.ResultHash})
	}
	if len(refs) == 0 || len(refs) > cstapi.MaxSnapshotLookup {
		return nil, nil
	}
	resolved, err := reads.Estimates.ResolveSnapshots(ctx, refs, now)
	if err != nil {
		return nil, err
	}
	var out []plugin.ContextCostBasis
	for _, s := range list.Snapshots {
		r, ok := resolved[cstapi.CostSnapshotRef{SnapshotID: s.SnapshotID, ResultHash: s.ResultHash}]
		if !ok || r.Estimate == nil {
			continue
		}
		basis, err := costBasis(ctx, reads, *r.Estimate)
		if err != nil {
			return nil, err
		}
		basis.SnapshotID, basis.Adoptable = s.SnapshotID, s.Adoptability == cstapi.AdoptionAdoptable
		for _, e := range r.FurtherEstimates {
			further, err := costBasis(ctx, reads, e)
			if err != nil {
				return nil, err
			}
			basis.Further = append(basis.Further, further)
		}
		out = append(out, basis)
	}
	return out, nil
}

// costBasis is the cost basis of the style estimate e of a snapshot is of.
func costBasis(ctx context.Context, reads IndustryReads, e cstapi.EvaluatedEstimate) (plugin.ContextCostBasis, error) {
	basis := plugin.ContextCostBasis{BomID: e.BOM.BomID, Revision: e.BOM.Revision, ContentSHA256: e.BOMHash, StyleID: e.StyleID,
		StyleRevision: e.StyleRev, StyleHash: e.StyleHash, SourcingMode: e.SourcingMode, Unmeasured: slices.Clone(e.Unmeasured)}
	if reads.BOMs == nil {
		return basis, nil
	}
	// The revision the estimate was computed from says from when a sample approval must date. A
	// cost BOM the agent may not read leaves the instant unread (the goal's checks still compare it).
	bom, err := reads.BOMs.GetCostBOM(ctx, e.BOM.BomID)
	if err != nil {
		if ctx.Err() != nil {
			return basis, err
		}
		return basis, nil
	}
	for _, rev := range bom.Revisions {
		if rev.Revision == e.BOM.Revision {
			basis.SampleRequiredFrom = rev.SampleRequiredFrom
		}
	}
	return basis, nil
}
