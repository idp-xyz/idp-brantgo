package application

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/order"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Q01.industry of a quote or order of an industry document profile (WBS S7-04; apparel design 7.2;
// baseline 18.1, outcome.check.v1): the union of the platform's checks and the plugin's. What a
// freeze and an activation of the revision hold, the goal holds:
//
//	check               who       what
//	industry            platform  CAT's SkuGuard v1 on every SKU specification revision (every profile)
//	industry_plugin     platform  the plugin is active or draining for the company, at the version and manifest
//	                              this process registered
//	industry_inputs     platform  the facts the checks read before the transaction could be read
//	industry_basis      platform  the revision has a sealed cost basis, and the style it was estimated for is
//	                              still the confirmed one (REFERENCE_STALE otherwise)
//	industry_sample     platform  CAT's SampleGuard v1 answered for every stage a line requires
//	industry_cost_bom   platform  CST's CostBOMGuard v1 on the sealed cost basis
//	industry_rules      platform  the profile's validator, run on the same facts as at activation, rejects
//	                              nothing (a rule the plugin answers no check for is still held)
//	<plugin check>      plugin    outcome.check.v1's answers to the checks the plugin registered as required
//	                              (apparel.style_matrix, .rfq_matrix, .sample, .cost_bom, .waiver)
//	industry_approval   platform  an answer that holds only under an approval is covered by the revision's approval
//
// Whether a check is required is the platform's record (plugin.Registry.RequiredChecks): an answer
// that says required false removes nothing, and a registered check without an answer is unknown.
// What cannot be judged is unknown or error, never satisfied: a plugin that is not active or not
// the activated version, a checker this process does not hold, an upstream out of reach. TSK then
// waits (waiting_external) instead of completing. Nothing a model says reaches any of this.
//
// Lock order of the read, as the freeze's (ADR-BR-011): the authority rows (Qualify), then the
// plugin's activation, CAT's SampleGuard, CAT's SkuGuard, CST's AdoptabilityGuard and CostBOMGuard,
// INQ, POL, PTY, each FOR SHARE.

// industryRead is what GoalReadiness read before its transaction for the industry checks of
// revision rev of an industry quote: the facts, or why they could not be read.
type industryRead struct {
	rev   int64
	facts industryFacts
	err   error
}

// readIndustry reads, before the transaction, the facts the industry checks of q need for the
// revision goal gq judges: the one named or the active one, or, once an order holds the root's
// slot, the revision that order converts. Nil for a generic quote and when there is no sealed
// revision to judge. A dependency that does not answer is recorded, not returned: the check that
// needed it answers error.
func (s Service) readIndustry(ctx context.Context, q *quote.Quote, gq api.GoalQuery, at time.Time) (*industryRead, error) {
	if q == nil || q.DocumentProfile != string(plugin.ProfileApparel) {
		return nil, nil
	}
	rev := judged(q, gq.BusinessRevision)
	if gq.Goal == api.GoalOrderActive && q.Slot != nil {
		rev = q.Revision(q.Slot.Revision)
	}
	if rev == nil || rev.Seal == nil {
		return nil, nil
	}
	var basis *quote.PluginBasis
	if frozen := q.PluginSnapshot(rev.Number, quote.StageFreeze); frozen != nil {
		basis = frozen.Basis
	}
	out := &industryRead{rev: rev.Number}
	out.facts, out.err = s.industryFacts(ctx, rev.Data, nil, nil, nil, basis, quote.StageActivate, at)
	if out.err != nil && ctx.Err() != nil {
		// The caller's own request ended: nothing is judged.
		return nil, errors.Join(out.err, ctx.Err())
	}
	return out, nil
}

// industryChecks is the state of the industry checks of one revision between their steps.
type industryChecks struct {
	g     goalJudge
	v     *verdict
	rev   *quote.Revision
	read  *industryRead
	run   industryRun
	ready bool // the plugin answered and the facts were read: the guards and the checker run
	// samples and bom are what SampleGuard and CostBOMGuard answered; bom is nil until the guard
	// judged the sealed basis.
	samples map[int][]plugin.SampleFact
	bom     *plugin.QuoteBOM
}

// unread records why the facts of check could not be read: a refusal is unknown with its code; an
// error that is no refusal — a dependency that did not answer, a timeout, a failed read — is an
// error answer with REQUIRED_CHECK_UNKNOWN at path. Either way the goal is not decided, and the
// task waits for an external answer.
func (v *verdict) unread(check string, cause error, path string) error {
	if _, refused := kernel.AsRejection(cause); refused {
		return v.check(check, cause, api.AnswerUnknown)
	}
	v.a.Checks = append(v.a.Checks, api.GoalCheck{Check: check, Answer: api.AnswerError, Code: api.CodeRequiredCheckUnknown, Path: path})
	return nil
}

// industryStart begins the industry checks of rev inside the read's transaction, before CAT's
// SkuGuard: the plugin's activation FOR SHARE, the facts read before the transaction, the sealed
// cost basis and the style, then CAT's SampleGuard. It returns nil for a generic quote.
//
// ord, when not nil, is the order an order_active goal judges: the sample stage the policy
// requires is then judged on the order's current lines (orderSamples), not on the lines of the
// revision the order converts, which an amendment may have left behind.
func (g goalJudge) industryStart(v *verdict, rev *quote.Revision, read *industryRead, ord *order.Order) (*industryChecks, error) {
	if g.q.DocumentProfile != string(plugin.ProfileApparel) || rev == nil || rev.Seal == nil {
		return nil, nil
	}
	if read == nil || read.rev != rev.Number {
		// The revision to judge is not the one whose facts were read: the root moved under the read.
		return nil, errMoved
	}
	c := &industryChecks{g: g, v: v, rev: rev, read: read}
	const profile = "/data/document_profile"
	// The plugin: active or draining for the company, and the registered implementation is the
	// version and manifest the company activated. Otherwise its rules cannot run: unknown.
	run, err := g.s.industryActive(g.ctx, g.exec, quote.StageActivate, profile)
	if err != nil {
		if _, refused := kernel.AsRejection(err); !refused {
			return nil, err
		}
		return c, v.check(api.CheckIndustryPlugin, err, api.AnswerUnknown)
	}
	_ = v.check(api.CheckIndustryPlugin, nil, "")
	c.run = run
	if read.err != nil {
		return c, v.unread(api.CheckIndustryInputs, read.err, "/data")
	}
	_ = v.check(api.CheckIndustryInputs, nil, "")
	if read.facts.refusal != nil {
		// No sealed cost basis, or the style changed since the cost was estimated.
		return c, v.check(api.CheckIndustryBasis, read.facts.refusal("/data"), api.AnswerUnsatisfied)
	}
	_ = v.check(api.CheckIndustryBasis, nil, "")
	if ord != nil {
		if cur, err := ord.Revision(); err == nil && cur != nil {
			if c.samples, err = c.orderSamples(ord, cur); err != nil {
				return nil, err
			}
			c.ready = true
			return c, nil
		}
	}
	samples, err := guardSamples(g.ctx, g.exec, rev.Data, read.facts.policy.RequiredSampleStage, "/data")
	if err != nil {
		// An unknown or inactive SKU: the sample stages of the other lines were not all read.
		return c, v.check(api.CheckIndustrySample, err, api.AnswerUnsatisfied)
	}
	_ = v.check(api.CheckIndustrySample, nil, "")
	c.samples, c.ready = samples, true
	return c, nil
}

// orderSamples calls CAT's SampleGuard v1 for an active order: for every line of the order's
// current revision cur, the stage the company's policy requires at the line's own SKU
// specification revision, and for the lines of the converted revision the stages they name
// themselves, each guard once in (SKU, stage, specification) order. It records industry_sample
// with the verdict order.activate gives (order_industry.go): an approval of another revision, an
// unknown SKU, and a missing approval under the blocking policy are unsatisfied at the order's
// line; a missing approval the policy lets a person accept holds only when the review that
// activated the order acknowledged it at that line. It returns the facts for the plugin's own
// sample check, by line of the converted revision: a line the order still has is judged at the
// specification revision the order has now.
func (c *industryChecks) orderSamples(o *order.Order, cur *orderrev.Revision) (map[int][]plugin.SampleFact, error) {
	policy := c.read.facts.policy
	stage := policy.RequiredSampleStage
	required := stage != "" && stage != polapi.ApparelSampleNone
	ordered := map[string]quote.SkuRef{}
	for _, l := range cur.Lines {
		ordered[l.LineID] = l.Sku
	}
	var refs []catapi.SampleRef
	ref := func(sku quote.SkuRef, stage string) catapi.SampleRef {
		r := catapi.SampleRef{SkuID: sku.SkuID, SpecRevision: sku.SpecRevision, Stage: stage}
		refs = append(refs, r)
		return r
	}
	type named struct {
		index      int
		ref        catapi.SampleRef
		fromPolicy bool
		fallback   bool
	}
	var facts []named
	for i, l := range c.rev.Data.Lines {
		sku := l.Sku
		if now, ok := ordered[l.LineID]; ok {
			sku = now
		}
		if required {
			facts = append(facts, named{index: i, ref: ref(sku, stage), fromPolicy: true})
		}
		if l.SampleStage != "" && l.SampleStage != stage {
			facts = append(facts, named{index: i, ref: ref(sku, l.SampleStage)})
		}
		if !required && l.SampleStage == "" {
			// As guardSamples does for a quote: a line of which neither the policy nor the line requires
			// a stage is asked for the default stage, which the plugin reads only when the cost BOM
			// came from a substitution with sample impact (design 4.3).
			facts = append(facts, named{index: i, ref: ref(sku, plugin.DefaultSampleStage), fallback: true})
		}
	}
	if required {
		for _, l := range cur.Lines {
			ref(l.Sku, stage)
		}
	}
	slices.SortFunc(refs, func(a, b catapi.SampleRef) int {
		return cmp.Or(cmp.Compare(a.SkuID, b.SkuID), cmp.Compare(a.Stage, b.Stage), cmp.Compare(a.SpecRevision, b.SpecRevision))
	})
	verdicts := map[catapi.SampleRef]catapi.SampleGuardVerdict{}
	for _, r := range slices.Compact(refs) {
		v, err := catapi.ScanSampleGuard(r, c.g.exec.QueryRow(c.g.ctx, catapi.SampleGuardSQL, catapi.SampleGuardArgs(r)...).Scan)
		if err != nil {
			return nil, err
		}
		verdicts[r] = v
	}
	out := map[int][]plugin.SampleFact{}
	for _, f := range facts {
		v := verdicts[f.ref]
		out[f.index] = append(out[f.index], plugin.SampleFact{Stage: f.ref.Stage, FromPolicy: f.fromPolicy, Approved: v.Approved && v.Code == "",
			Code: v.Code, ApprovedSpecRevision: v.ApprovedSpec, SampleApprovalID: v.ApprovalID, ApprovedAt: v.ApprovedAt, Fallback: f.fallback})
	}
	held := true
	if required {
		review := o.Review(o.ActivatedReview)
		for i, l := range cur.Lines {
			v := verdicts[catapi.SampleRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, Stage: stage}]
			path := index("/order/lines", i) + "/sku_ref"
			accepted := v.Code == catapi.CodeSampleApprovalRequired && policy.SampleMissing == polapi.ApparelRequiresApproval && review != nil &&
				slices.ContainsFunc(review.Acknowledged, func(r order.Risk) bool { return r.Code == v.Code && r.Path == path })
			if (v.Approved && v.Code == "") || accepted {
				continue
			}
			held = false
			if err := c.v.check(api.CheckIndustrySample, v.Check(path), api.AnswerUnsatisfied); err != nil {
				return nil, err
			}
		}
	}
	if held {
		_ = c.v.check(api.CheckIndustrySample, nil, "")
	}
	return out, nil
}

// bind makes guards call CostBOMGuard v1 on the sealed cost basis at its place among the upstream
// guards (after CST's AdoptabilityGuard): its refusal is an answer of industry_cost_bom, and the
// other guards go on.
func (c *industryChecks) bind(guards *guarded) {
	if c == nil || !c.ready {
		return
	}
	guards.bindCostBOM(c.read.facts, c.rev.Data)
	guards.bomRefused = func(refusal error) error { return c.v.check(api.CheckIndustryCostBOM, refusal, api.AnswerUnsatisfied) }
	guards.bomJudged = func(b plugin.QuoteBOM) {
		c.bom = &b
		_ = c.v.check(api.CheckIndustryCostBOM, nil, "")
	}
}

// guardBOM calls CostBOMGuard v1 on the sealed cost basis itself, for a goal that does not run the
// other upstream guards (order_active).
func (c *industryChecks) guardBOM() error {
	if c == nil || !c.ready {
		return nil
	}
	var g guarded
	g.bindCostBOM(c.read.facts, c.rev.Data)
	if g.costBOM == nil {
		return nil
	}
	judged, err := guardCostBOM(c.g.ctx, c.g.exec, *g.costBOM, g.bomSizes, "/data"+g.bomPath)
	if err != nil {
		return c.v.check(api.CheckIndustryCostBOM, err, api.AnswerUnsatisfied)
	}
	judged.Path = g.bomPath
	c.bom = &judged
	return c.v.check(api.CheckIndustryCostBOM, nil, "")
}

// finish asks outcome.check.v1 for the plugin's required checks on the facts the guards answered
// and records the platform's reading of the answers (plugin.MergeOutcome): every registered check,
// whatever its answer says about being required; unknown where there is no answer. An answer that
// holds only under an approval must be one approval covers (APPROVAL_STALE otherwise).
func (c *industryChecks) finish(calculation *quote.Calculation, approval *quote.Approval) error {
	if c == nil {
		return nil
	}
	required := c.g.s.Plugins.RequiredChecks(plugin.ProfileApparel)
	var answers []plugin.CheckResult
	var in plugin.QuoteValidationInput
	checker, registered := c.g.s.Plugins.OutcomeCheckerFor(plugin.ProfileApparel)
	var snapshot *quote.PluginSnapshot
	if c.ready {
		var err error
		if in, err = c.run.input(c.rev.Data, calculation, quote.StageActivate, "/data", c.read.facts, c.samples, c.bom); err != nil {
			if _, refused := kernel.AsRejection(err); !refused {
				return err
			}
			return c.v.check(api.CheckIndustryInputs, err, api.AnswerError)
		}
		// The validator itself, on the same facts, as the activation runs it: what it rejects is
		// unsatisfied here whatever outcome.check.v1 answers, so a rule the plugin maps to no check
		// (or a checker that leaves a finding out) cannot leave the goal satisfied where the
		// activation refuses.
		if snapshot, err = c.run.validate(c.g.q.ID, c.rev.Number, c.rev.Seal.BusinessHash, quote.StageActivate, c.read.facts, in); err != nil {
			return fmt.Errorf("trd: the industry findings of revision %d: %w", c.rev.Number, err)
		}
		var rejected error
		if x := snapshot.Rejection(); x != nil {
			rejected = findingRejection(*x, "/data")
		}
		if err = c.v.check(api.CheckIndustryRules, rejected, api.AnswerUnsatisfied); err != nil {
			return err
		}
		if registered {
			if answers, err = checker.Outcome.CheckOutcome(plugin.OutcomeInput{Goal: c.g.gq.Goal, Quote: in}); err != nil {
				// The checker refused its input, or a rule has no check: its checks are not answered.
				answers = nil
			}
		}
	}
	if len(required) == 0 {
		// No plugin registered a check for the profile in this process: the industry's part of the
		// union cannot be judged, which is never a pass.
		c.v.a.Checks = append(c.v.a.Checks, api.GoalCheck{Check: api.CheckIndustryPlugin, Answer: api.AnswerUnknown, Code: api.CodeRequiredCheckUnknown,
			Path: "/data/document_profile"})
		return nil
	}
	needsApproval := false
	for _, r := range plugin.MergeOutcome(required, answers) {
		path := r.Path
		if path != "" && !strings.HasPrefix(path, "/data") {
			path = "/data" + path
		}
		needsApproval = needsApproval || r.NeedsApproval
		c.v.a.Checks = append(c.v.a.Checks, api.GoalCheck{Check: r.CheckID, Answer: r.Result, Code: codeOfResult(r), Path: path})
	}
	if !needsApproval {
		return nil
	}
	// What holds only under an approval: the validator's findings of this revision now must be ones
	// the revision's approval covers, as at its activation.
	if snapshot == nil {
		return nil
	}
	return c.v.check(api.CheckIndustryApproval, c.g.q.CoversPlugin(approval, snapshot, "/data"), api.AnswerUnsatisfied)
}

// codeOfResult is the code a check's answer carries: none when satisfied, the plugin's code, or
// REQUIRED_CHECK_UNKNOWN for an answer that names none.
func codeOfResult(r plugin.CheckResult) string {
	switch {
	case r.Result == plugin.ResultSatisfied:
		return ""
	case r.Code != "":
		return r.Code
	}
	return api.CodeRequiredCheckUnknown
}
