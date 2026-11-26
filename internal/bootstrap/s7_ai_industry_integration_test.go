//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// Q01.industry of an apparel quote on PostgreSQL 16 (WBS S7-04, unit s7-04-ai; apparel design 7.2;
// baseline 18.1 outcome.check.v1): GoalReadiness holds what the freeze and the activation of the
// revision hold — SampleGuard v1, CostBOMGuard v1 on the sealed cost basis, the stale-style check
// and the validator's rules — on top of SkuGuard v1, and goal.verify never completes a task on less.

// apparelActive saves, freezes, has approved and activates the fixture's apparel quote as id.
func (w *tskWorld) apparelActive(id string) trdapi.FormalizationReceipt {
	w.t.Helper()
	saved, err := w.saveQuote(w.author, id, 0, w.apparelData())
	w.must(err)
	frozen, err := w.freezeQuote(w.author, id, saved.RowVersion, 1)
	w.must(err)
	_, err = w.submit(w.author, id, frozen.RowVersion, 1, "review."+id)
	w.must(err)
	decided, err := w.c.TRD.DecideReview(w.reviewer, w.approval(id, frozen.RowVersion+1, "review."+id, frozen.BusinessHash, "approval."+id))
	w.must(err)
	active, err := w.c.TRD.Activate(w.author, w.activateCmd(id, decided.RowVersion, 1, "approval."+id))
	w.must(err)
	return active
}

// industryOf asks GoalReadiness for goal on quote as TSK's system actor and returns Q01.industry's
// checks as "check=answer[:code]" with the assessment.
func (w *tskWorld) industryOf(goal, quote string) ([]string, trdapi.GoalAssessment) {
	w.t.Helper()
	a, err := w.c.TRD.GoalReadiness(w.sys, trdapi.GoalQuery{Goal: goal, GoalVersion: 1, QuoteID: quote})
	w.must(err)
	x, ok := a.Assertion(trdapi.AssertionIndustry)
	if !ok {
		w.t.Fatalf("no Q01.industry in %+v", a)
	}
	var out []string
	for _, c := range x.Checks {
		s := c.Check + "=" + c.Answer
		if c.Code != "" {
			s += ":" + c.Code
		}
		out = append(out, s)
	}
	return out, a
}

// apparelVerifying creates a manual task for goal on the apparel quote and moves it to verifying.
func (w *tskWorld) apparelVerifying(id, goal, quote string) tskapi.TaskReceipt {
	w.t.Helper()
	r := w.task(w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: id, GoalCode: goal, ControlMode: tskapi.ModeManual,
		Target: tskapi.Target{QuoteID: quote, RfqID: "rfq.apparel", CustomerID: "customer.1"}}))
	r = w.task(w.c.TSK.ScopeTask(w.sys, tskapi.ScopeTask{IdempotencyKey: w.key(), TaskID: id, ExpectedVersion: r.RowVersion}))
	r = w.task(w.c.TSK.ScopeTask(w.clerk, tskapi.ScopeTask{IdempotencyKey: w.key(), TaskID: id, ExpectedVersion: r.RowVersion, Note: "范围确认"}))
	return w.toVerifying(id, r.RowVersion)
}

// reapproved saves a new revision of sample approval id for specification revision spec of its SKU
// and has it approved: the approval of a SKU and stage is one root, whose current revision binds
// one specification revision.
func (w *tskWorld) reapproved(id, sku string, spec int64, stage string) {
	w.t.Helper()
	v, err := w.c.CAT.GetSampleApproval(w.author, id)
	w.must(err)
	saved, err := w.c.CAT.SaveSample(w.author, catapi.SaveSample{IdempotencyKey: w.key(), SampleApprovalID: id, ExpectedVersion: v.RootVersion, SkuID: sku,
		SpecRevision: spec, SampleStage: stage, TechPackSHA256: strings.Repeat("ef", 32), EvidenceIDs: []string{"evidence"}})
	w.must(err)
	_, err = w.c.CAT.ApproveSample(w.reviewer, catapi.ApproveSample{IdempotencyKey: w.key(), SampleApprovalID: id, ExpectedVersion: saved.RowVersion,
		Revision: v.CurrentRevision + 1, EvidenceIDs: []string{"evidence"}})
	w.must(err)
}

var satisfiedUnion = []string{"industry_plugin=satisfied", "industry_inputs=satisfied", "industry_basis=satisfied", "industry_sample=satisfied",
	"industry=satisfied", "industry_cost_bom=satisfied", "industry_rules=satisfied", "apparel.style_matrix=satisfied", "apparel.rfq_matrix=satisfied", "apparel.sample=satisfied",
	"apparel.cost_bom=satisfied", "apparel.waiver=satisfied"}

// Design 7.2 and APP-T06, second half: Q01.industry of an apparel quote is the union of the
// platform's checks and the plugin's, in the freeze's guard order; a sample approval that no longer
// stands for the quoted specification revision leaves it unsatisfied, and the task cannot complete.
func TestQ01IndustryOfAnApparelQuoteIsTheUnionAPPT06(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	w.apparelActive("quote.g1")

	// Everything holds: every platform check and every check the plugin registered answered satisfied.
	checks, a := w.industryOf(trdapi.GoalQuoteReady, "quote.g1")
	if !slices.Equal(checks, satisfiedUnion) || a.Outcome != trdapi.AnswerSatisfied {
		t.Fatalf("Q01.industry of a sound apparel quote = %v, outcome %s %s (%v)", checks, a.Outcome, a.Code, a.Unmet())
	}
	done, err := w.verifyGoal(w.sys, "task.g1", w.apparelVerifying("task.g1", tskapi.GoalQuoteReady, "quote.g1").RowVersion)
	w.must(err)
	if done.Status != tskapi.StateCompleted {
		t.Fatalf("a sound apparel quote leaves its task %s", done.Status)
	}

	// The sample approval is revoked. SkuGuard still accepts the SKU: only the union says no.
	sample, err := w.c.CAT.GetSampleApproval(w.author, "sample.pp.sku1")
	w.must(err)
	_, err = w.c.CAT.RevokeSample(w.reviewer, catapi.RevokeSample{IdempotencyKey: w.key(), SampleApprovalID: "sample.pp.sku1",
		ExpectedVersion: sample.RootVersion, Reason: "面料批次不符"})
	w.must(err)
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.g1")
	if !slices.Contains(checks, "industry=satisfied") || !slices.Contains(checks, "apparel.sample=unsatisfied:"+catapi.CodeSampleApprovalRequired) ||
		a.Outcome != trdapi.AnswerUnsatisfied || !slices.Equal(a.Unmet(), []string{trdapi.AssertionIndustry}) {
		t.Fatalf("after the revocation: %v, outcome %s, unmet %v", checks, a.Outcome, a.Unmet())
	}
	waiting, err := w.verifyGoal(w.sys, "task.g2", w.apparelVerifying("task.g2", tskapi.GoalQuoteReady, "quote.g1").RowVersion)
	w.must(err)
	v, _ := w.lastVerification("task.g2")
	if x := assertionOf(v, trdapi.AssertionIndustry); waiting.Status != tskapi.StateWaitingInput || x.Answer != "unsatisfied" ||
		x.Code != catapi.CodeSampleApprovalRequired || v.Outcome != "unsatisfied" {
		t.Fatalf("task after the revocation: %s, Q01.industry %s %s, outcome %s", waiting.Status, x.Answer, x.Code, v.Outcome)
	}

	// APP-T06: the SKU moves to specification revision 2 and the sample approval follows it, while the
	// quote still binds revision 1: the approval binds another revision than the quoted one.
	sku, err := w.c.CAT.GetSku(w.author, "sku.1")
	w.must(err)
	revised, err := w.c.CAT.ReviseSpec(w.author, catapi.ReviseSpec{IdempotencyKey: w.key(), SkuID: "sku.1", ExpectedVersion: sku.RowVersion, Reason: "面料变更"})
	w.must(err)
	resaved, err := w.c.CAT.SaveSku(w.author, catapi.SaveSku{IdempotencyKey: w.key(), SkuID: "sku.1", ExpectedVersion: revised.RowVersion, Name: "sku.1 r2",
		BaseUnit: catapi.UnitPCS})
	w.must(err)
	_, err = w.c.CAT.ConfirmSku(w.author, catapi.ConfirmSku{IdempotencyKey: w.key(), SkuID: "sku.1", ExpectedVersion: resaved.RowVersion,
		EvidenceIDs: []string{"src.1"}})
	w.must(err)
	w.reapproved("sample.pp.sku1", "sku.1", w.spec+1, catapi.StagePPSample)
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.g1")
	if !slices.Contains(checks, "apparel.sample=unsatisfied:"+catapi.CodeSampleSpecMismatch) || a.Outcome != trdapi.AnswerUnsatisfied {
		t.Fatalf("after the SKU moved to revision 2: %v, outcome %s", checks, a.Outcome)
	}
	x, _ := a.Assertion(trdapi.AssertionIndustry)
	for _, c := range x.Checks {
		if c.Check == "apparel.sample" && c.Path != "/data/lines/0/sample_stage" {
			t.Fatalf("apparel.sample points at %s", c.Path)
		}
	}
	waiting, err = w.verifyGoal(w.sys, "task.g3", w.apparelVerifying("task.g3", tskapi.GoalQuoteReady, "quote.g1").RowVersion)
	w.must(err)
	if waiting.Status != tskapi.StateWaitingInput {
		t.Fatalf("the task is %s on a sample approval of another specification revision", waiting.Status)
	}
	// A task already completed stays completed: completion is the fact that the goal was met when it
	// was judged (BC-AT25).
	if got, err := w.c.TSK.GetTask(w.clerk, "task.g1"); err != nil || got.Lifecycle != tskapi.StateCompleted {
		t.Fatalf("task.g1: %s, %v", got.Lifecycle, err)
	}
}

// lenient answers outcome.check.v1 as the apparel plugin does and then calls every answer not
// required: a plugin trying to take a check out of the goal.
type lenient struct{ plugin.OutcomeChecker }

func (l lenient) CheckOutcome(in plugin.OutcomeInput) ([]plugin.CheckResult, error) {
	out, err := l.OutcomeChecker.CheckOutcome(in)
	for i := range out {
		out[i].Required = false
	}
	return out, err
}

// forgetful answers every check satisfied whatever the facts: a checker that leaves a finding out,
// as one would whose rule has no check.
type forgetful struct{ plugin.OutcomeChecker }

func (f forgetful) CheckOutcome(in plugin.OutcomeInput) ([]plugin.CheckResult, error) {
	out, err := f.OutcomeChecker.CheckOutcome(in)
	for i := range out {
		out[i].Result, out[i].Code, out[i].NeedsApproval = plugin.ResultSatisfied, "", false
	}
	return out, err
}

// silent answers nothing: the checker is there and says nothing about any check.
type silent struct{ plugin.OutcomeChecker }

func (silent) CheckOutcome(plugin.OutcomeInput) ([]plugin.CheckResult, error) { return nil, nil }

// usePlugins replaces TRD's plugin registry with one whose apparel registration answers
// outcome.check.v1 through wrap, and returns a function that restores it.
func (w *tskWorld) usePlugins(wrap func(plugin.OutcomeChecker) plugin.OutcomeChecker) func() {
	w.t.Helper()
	original := w.c.Plugins
	reg, ok := original.IndustryFor(plugin.ProfileApparel)
	if !ok {
		w.t.Fatal("no apparel registration")
	}
	reg.Outcome = wrap(reg.Outcome)
	registry := plugin.NewRegistry()
	w.must(registry.Register(reg))
	w.c.TRD.UsePlugins(registry, w.c.CAT)
	return func() { w.c.TRD.UsePlugins(original, w.c.CAT) }
}

// timeoutStyles is CAT's style lookup out of reach: every read ends on a deadline.
type timeoutStyles struct{}

func (timeoutStyles) ResolveStyleCells(context.Context, []string) (map[string][]catapi.StyleCell, error) {
	return nil, context.DeadlineExceeded
}

// APP-T08 (baseline 18.1, 18.3 #4 to #7): a required industry check that answers unknown or errors
// puts the task in waiting_external, never completed; an answer of required=false removes no
// check; a plugin that is not the activated one, or not active, leaves its checks unknown.
func TestARequiredIndustryCheckThatCannotAnswerMakesTheTaskWaitAPPT08(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	w.apparelActive("quote.h1")
	waitsExternally := func(task, check string) {
		t.Helper()
		r, err := w.verifyGoal(w.sys, task, w.apparelVerifying(task, tskapi.GoalQuoteReady, "quote.h1").RowVersion)
		w.must(err)
		v, _ := w.lastVerification(task)
		x := assertionOf(v, trdapi.AssertionIndustry)
		if r.Status != tskapi.StateWaitingExternal || v.Code != trdapi.CodeRequiredCheckUnknown || (x.Answer != "unknown" && x.Answer != "error") {
			t.Fatalf("%s: task %s, outcome %s %s, Q01.industry %s %s", task, r.Status, v.Outcome, v.Code, x.Answer, x.Code)
		}
		if !slices.ContainsFunc(x.Checks, func(c tskapi.GoalCheck) bool { return strings.HasPrefix(c.Check+"="+c.Answer, check) }) {
			t.Fatalf("%s: no %s among %+v", task, check, x.Checks)
		}
	}

	// required=false on every answer, the sample approval revoked: the check is still required and
	// still unsatisfied. Without the revocation the same lenient answers leave the goal satisfied.
	restore := w.usePlugins(func(c plugin.OutcomeChecker) plugin.OutcomeChecker { return lenient{c} })
	if checks, a := w.industryOf(trdapi.GoalQuoteReady, "quote.h1"); a.Outcome != trdapi.AnswerSatisfied || !slices.Equal(checks, satisfiedUnion) {
		t.Fatalf("lenient answers on a sound quote: %v, %s", checks, a.Outcome)
	}
	sample, err := w.c.CAT.GetSampleApproval(w.author, "sample.pp.sku1")
	w.must(err)
	_, err = w.c.CAT.RevokeSample(w.reviewer, catapi.RevokeSample{IdempotencyKey: w.key(), SampleApprovalID: "sample.pp.sku1",
		ExpectedVersion: sample.RootVersion, Reason: "撤销"})
	w.must(err)
	checks, a := w.industryOf(trdapi.GoalQuoteReady, "quote.h1")
	if !slices.Contains(checks, "apparel.sample=unsatisfied:"+catapi.CodeSampleApprovalRequired) || a.Outcome != trdapi.AnswerUnsatisfied {
		t.Fatalf("required=false took the check out of the goal: %v, outcome %s", checks, a.Outcome)
	}
	restore()
	// Review of S7-04, point 6: a checker that answers every check satisfied while the sample is
	// revoked. The validator itself runs in the goal as at activation, and what it rejects is
	// unsatisfied whatever the checker says.
	restore = w.usePlugins(func(c plugin.OutcomeChecker) plugin.OutcomeChecker { return forgetful{c} })
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h1")
	if !slices.Contains(checks, "industry_rules=unsatisfied:"+catapi.CodeSampleApprovalRequired) || !slices.Contains(checks, "apparel.sample=satisfied") ||
		a.Outcome != trdapi.AnswerUnsatisfied {
		t.Fatalf("a checker that leaves the finding out: %v, outcome %s", checks, a.Outcome)
	}
	restore()
	w.reapproved("sample.pp.sku1", "sku.1", w.spec, catapi.StagePPSample)
	if checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h1"); a.Outcome != trdapi.AnswerSatisfied {
		t.Fatalf("with a new approval: %v, %s", checks, a.Outcome)
	}

	// The checker answers nothing: every registered check is unknown, the task waits externally.
	restore = w.usePlugins(func(c plugin.OutcomeChecker) plugin.OutcomeChecker { return silent{c} })
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h1")
	if a.Outcome != trdapi.AnswerUnknown || a.Code != trdapi.CodeRequiredCheckUnknown ||
		!slices.Contains(checks, "apparel.sample=unknown:"+trdapi.CodeRequiredCheckUnknown) || !slices.Contains(checks, "industry_sample=satisfied") {
		t.Fatalf("a checker that answers nothing: %v, outcome %s %s", checks, a.Outcome, a.Code)
	}
	waitsExternally("task.h1", "apparel.cost_bom=unknown")
	restore()

	// A dependency out of reach: CAT's style lookup times out. The check is an error, not a pass,
	// and not a refusal of the read either: the task waits for an external answer.
	w.c.TRD.UsePlugins(w.c.Plugins, timeoutStyles{})
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h1")
	if a.Outcome != trdapi.AnswerError || a.Code != trdapi.CodeRequiredCheckUnknown || !slices.Contains(checks, "industry_inputs=error:"+trdapi.CodeRequiredCheckUnknown) {
		t.Fatalf("a style lookup that times out: %v, outcome %s %s", checks, a.Outcome, a.Code)
	}
	for _, c := range checks {
		if strings.HasPrefix(c, "apparel.") && !strings.Contains(c, "=unknown") {
			t.Fatalf("a plugin check answered without its facts: %s", c)
		}
	}
	waitsExternally("task.h2", "industry_inputs=error")
	w.c.TRD.UsePlugins(w.c.Plugins, w.c.CAT)

	// The process registered another plugin version than the company activated (0.2.0 against the
	// activated 0.1.0): its rules do not run, and nothing is taken as satisfied.
	restore = w.usePlugins(func(c plugin.OutcomeChecker) plugin.OutcomeChecker { return c })
	upgraded := plugin.NewRegistry()
	reg, _ := w.c.Plugins.IndustryFor(plugin.ProfileApparel)
	reg.Manifest.Version = "0.2.0"
	w.must(upgraded.Register(reg))
	w.c.TRD.UsePlugins(upgraded, w.c.CAT)
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h1")
	if a.Outcome != trdapi.AnswerUnknown || !slices.Contains(checks, "industry_plugin=unknown:"+plugin.CodePluginVersionIncompatible) ||
		!slices.Contains(checks, "apparel.sample=unknown:"+trdapi.CodeRequiredCheckUnknown) {
		t.Fatalf("another plugin version than the activated one: %v, outcome %s", checks, a.Outcome)
	}
	waitsExternally("task.h3", "industry_plugin=unknown")
	restore()

	// The whole registry is gone (a process without the plugin): unknown again, never the SkuGuard alone.
	w.c.TRD.UsePlugins(plugin.NewRegistry(), w.c.CAT)
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h1")
	if a.Outcome != trdapi.AnswerUnknown || !slices.Contains(checks, "industry=satisfied") || !slices.Contains(checks, "industry_plugin=unknown:"+plugin.CodePluginNotEnabled) {
		t.Fatalf("a process without the plugin: %v, outcome %s", checks, a.Outcome)
	}
	w.c.TRD.UsePlugins(w.c.Plugins, w.c.CAT)
	if checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h1"); a.Outcome != trdapi.AnswerSatisfied || !slices.Equal(checks, satisfiedUnion) {
		t.Fatalf("restored: %v, %s", checks, a.Outcome)
	}

	// A generic quote is judged as before: SkuGuard alone, no industry check added.
	w.activated("quote.h2")
	if checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.h2"); a.Outcome != trdapi.AnswerSatisfied || !slices.Equal(checks, []string{"industry=satisfied"}) {
		t.Fatalf("a generic quote: %v, %s", checks, a.Outcome)
	}
}

// Design 7.2 ("报价／订单"): order_active holds the same union for the revision an apparel order
// converts. A cost BOM withdrawn after the order became active leaves Q01.industry unsatisfied
// through CostBOMGuard on the sealed cost basis, which SkuGuard alone never saw.
func TestQ01IndustryOfAnApparelOrderHoldsTheSealedCostBasis(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	w.activeOrderFrom("quote.o1", w.apparelData())
	checks, a := w.industryOf(trdapi.GoalOrderActive, "quote.o1")
	if !slices.Equal(checks, satisfiedUnion) || a.Outcome != trdapi.AnswerSatisfied {
		t.Fatalf("Q01.industry of a sound apparel order = %v, outcome %s %s (%v)", checks, a.Outcome, a.Code, a.Unmet())
	}
	basis := snapshotOf(t, w.getQuote("quote.o1"), 1, "freeze").CostBasis
	if basis == nil || basis.BomID == "" {
		t.Fatalf("no sealed cost basis: %+v", basis)
	}
	_, err := w.c.CST.WithdrawCostBOM(w.reviewer, cstapi.WithdrawCostBOM{IdempotencyKey: w.key(), BomID: basis.BomID, ExpectedVersion: 2, Revision: basis.Revision, Reason: "面料停产"})
	w.must(err)
	checks, a = w.industryOf(trdapi.GoalOrderActive, "quote.o1")
	if !slices.Contains(checks, "industry_cost_bom=unsatisfied:"+cstapi.CodeBOMUnverified) || !slices.Contains(checks, "industry=satisfied") ||
		!slices.Contains(checks, "apparel.cost_bom=unknown:"+trdapi.CodeRequiredCheckUnknown) || a.Outcome != trdapi.AnswerUnsatisfied {
		t.Fatalf("after the cost BOM was withdrawn: %v, outcome %s", checks, a.Outcome)
	}
	// The same on the quote's own goal: the guard runs at its place among the upstream guards there.
	if checks, _ = w.industryOf(trdapi.GoalQuoteReady, "quote.o1"); !slices.Contains(checks, "industry_cost_bom=unsatisfied:"+cstapi.CodeBOMUnverified) {
		t.Fatalf("quote_ready after the cost BOM was withdrawn: %v", checks)
	}
}

// Design 4.3 (S7-03 unit C's rule) in Q01.industry: the goal hands SampleGuard's approved_at and
// CostBOMGuard's sample_required_from to the checks as the freeze and the activation do, so it
// never accepts a sample the freeze refuses. A sample approved before a substitution with sample
// impact does not count for the revision that substitution made.
func TestQ01IndustryRequiresASampleApprovedAfterTheSubstitution(t *testing.T) {
	// The default policy (a missing sample approval blocks). With only the old approval the quote
	// does not freeze, so no formal revision exists and the goal is not met; with an approval given
	// after the decision it freezes, activates, and every check of the union is satisfied.
	w := newGoalWorld(t)
	w.enableApparel()
	d, sample, _ := w.substitutedChain("s1")
	saved, err := w.saveQuote(w.author, "quote.s1", 0, d)
	w.must(err)
	_, err = w.freezeQuote(w.author, "quote.s1", saved.RowVersion, 1)
	w.want(err, catapi.CodeSampleApprovalRequired)
	if _, a := w.industryOf(trdapi.GoalQuoteReady, "quote.s1"); a.Outcome != trdapi.AnswerUnsatisfied || !slices.Contains(a.Unmet(), trdapi.AssertionIndustry) {
		t.Fatalf("a quote that cannot freeze on the old sample: %s, unmet %v", a.Outcome, a.Unmet())
	}
	w.newSample("sample.s1", "sku.s1", sample.RowVersion)
	frozen, err := w.freezeQuote(w.author, "quote.s1", saved.RowVersion, 1)
	w.must(err)
	_, err = w.submit(w.author, "quote.s1", frozen.RowVersion, 1, "review.s1")
	w.must(err)
	decided, err := w.c.TRD.DecideReview(w.reviewer, w.approval("quote.s1", frozen.RowVersion+1, "review.s1", frozen.BusinessHash, "approval.s1"))
	w.must(err)
	_, err = w.c.TRD.Activate(w.author, w.activateCmd("quote.s1", decided.RowVersion, 1, "approval.s1"))
	w.must(err)
	if checks, a := w.industryOf(trdapi.GoalQuoteReady, "quote.s1"); !slices.Equal(checks, satisfiedUnion) || a.Outcome != trdapi.AnswerSatisfied {
		t.Fatalf("with a sample approved after the substitution: %v, %s", checks, a.Outcome)
	}

	// The one way a formal quote rests on the old approval alone: the company's policy lets a
	// reviewer accept a missing sample, and the reviewer did. The goal sees the same finding the
	// activation saw: it holds only under that approval.
	w.policy = w.configure(w.author, w.reviewer, polapi.KindPricingPolicy, "policy.lenient", 0, w.win.from, time.Time{}, polapi.ConfigData{
		PricingPolicy: &polapi.PricingPolicy{Name: "lenient apparel policy", CalculationCurrency: "USD", MinimumMargin: "0.1", QuoteValidDays: 7,
			MaxFXAgeSeconds: 3600, TaxProfile: w.tax, Apparel: &polapi.ApparelPolicy{RequiredSampleStage: "pp_sample",
				SampleMissing: polapi.ApparelRequiresApproval, Unmeasured: polapi.ApparelBlock}}}, true)
	d, sample, _ = w.substitutedChain("s2")
	saved, err = w.saveQuote(w.author, "quote.s2", 0, d)
	w.must(err)
	frozen, err = w.freezeQuote(w.author, "quote.s2", saved.RowVersion, 1)
	w.must(err)
	_, err = w.submit(w.author, "quote.s2", frozen.RowVersion, 1, "review.s2")
	w.must(err)
	approve := w.approval("quote.s2", frozen.RowVersion+1, "review.s2", frozen.BusinessHash, "approval.s2")
	approve.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: snapshotOf(t, w.getQuote("quote.s2"), 1, "freeze").SnapshotSHA256,
		RuleIDs: []string{"APP-VAL-03"}}
	decided, err = w.c.TRD.DecideReview(w.reviewer, approve)
	w.must(err)
	_, err = w.c.TRD.Activate(w.author, w.activateCmd("quote.s2", decided.RowVersion, 1, "approval.s2"))
	w.must(err)
	checks, a := w.industryOf(trdapi.GoalQuoteReady, "quote.s2")
	if a.Outcome != trdapi.AnswerSatisfied || !slices.Contains(checks, "apparel.sample=satisfied") || !slices.Contains(checks, "industry_approval=satisfied") {
		t.Fatalf("the old sample accepted by the reviewer: %v, %s (%v)", checks, a.Outcome, a.Unmet())
	}
	// Without the approval that covers it, the old sample satisfies nothing: Q01.industry is unsatisfied.
	_, err = w.c.TRD.RevokeApproval(w.reviewer, trdapi.RevokeApproval{IdempotencyKey: w.key(), QuoteID: "quote.s2", ApprovalID: "approval.s2",
		ExpectedEffectivityVersion: 1, Reason: "复核撤销", Evidence: w.proof})
	w.must(err)
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.s2")
	x, _ := a.Assertion(trdapi.AssertionIndustry)
	if x.Answer != trdapi.AnswerUnsatisfied || !slices.Contains(checks, "industry_approval=unsatisfied:"+trdapi.CodeApprovalStale) {
		t.Fatalf("the old sample with no approval covering it: Q01.industry %s, %v", x.Answer, checks)
	}
	// An approval given after the decision: the sample counts by itself, and nothing needs approval.
	w.newSample("sample.s2", "sku.s2", sample.RowVersion)
	checks, a = w.industryOf(trdapi.GoalQuoteReady, "quote.s2")
	if x, _ = a.Assertion(trdapi.AssertionIndustry); x.Answer != trdapi.AnswerSatisfied || !slices.Equal(checks, satisfiedUnion) {
		t.Fatalf("with a sample approved after the substitution: Q01.industry %s, %v", x.Answer, checks)
	}
}

// revokeSample revokes sample approval id at its current version.
func (w *tskWorld) revokeSample(id string) {
	w.t.Helper()
	v, err := w.c.CAT.GetSampleApproval(w.author, id)
	w.must(err)
	_, err = w.c.CAT.RevokeSample(w.reviewer, catapi.RevokeSample{IdempotencyKey: w.key(), SampleApprovalID: id, ExpectedVersion: v.RootVersion, Reason: "复核撤销"})
	w.must(err)
}

// moveSkuToRevision2 revises and confirms sku.1's specification: revision 2 is the confirmed one.
func (w *tskWorld) moveSkuToRevision2() {
	w.t.Helper()
	sku, err := w.c.CAT.GetSku(w.author, "sku.1")
	w.must(err)
	revised, err := w.c.CAT.ReviseSpec(w.author, catapi.ReviseSpec{IdempotencyKey: w.key(), SkuID: "sku.1", ExpectedVersion: sku.RowVersion, Reason: "面料变更"})
	w.must(err)
	resaved, err := w.c.CAT.SaveSku(w.author, catapi.SaveSku{IdempotencyKey: w.key(), SkuID: "sku.1", ExpectedVersion: revised.RowVersion, Name: "sku.1 r2",
		BaseUnit: catapi.UnitPCS})
	w.must(err)
	_, err = w.c.CAT.ConfirmSku(w.author, catapi.ConfirmSku{IdempotencyKey: w.key(), SkuID: "sku.1", ExpectedVersion: resaved.RowVersion, EvidenceIDs: []string{"src.1"}})
	w.must(err)
}

// Review of S7-04, point 3 (APP-T06 订单生效, APP-D01): an apparel order becomes active only while
// the sample stage the company's policy requires is approved for the specification revision of
// its lines; an amendment that moves a line to another specification revision is applied only
// with the approval for that revision; and order_active judges the sample on the order's current
// lines, not on the lines of the quote revision the order converted.
func TestAnApparelOrderHoldsTheSampleOfItsCurrentLinesAPPT06(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	a := w.acceptedOn("quote.oa", w.apparelData())
	o, err := w.c.TRD.PrepareOrder(w.author, w.prepareCmd("order.quote.oa", a))
	w.must(err)
	decided := w.reviewed(o, "review.oa")
	// The sample approval is revoked before the order is activated: a person's order.activate is
	// refused, and order.check says so beforehand. No order approval overrides it.
	w.revokeSample("sample.pp.sku1")
	_, err = w.c.TRD.ActivateOrder(w.author, w.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.oa"))
	wantRefused(t, "order.activate without the pp_sample approval", err, catapi.CodeSampleApprovalRequired, "/order/lines/0/sku_ref")
	if check, err := w.c.TRD.CheckOrder(w.author, o.ObjectID, "review.oa"); err != nil || check.Activatable || check.Code != catapi.CodeSampleApprovalRequired {
		t.Fatalf("order.check without the sample approval: %+v, %v", check, err)
	}
	w.reapproved("sample.pp.sku1", "sku.1", w.spec, catapi.StagePPSample)
	active, err := w.c.TRD.ActivateOrder(w.author, w.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.oa"))
	if err != nil {
		t.Fatalf("order.activate with the sample approved: %v", err)
	}
	if checks, g := w.industryOf(trdapi.GoalOrderActive, "quote.oa"); !slices.Equal(checks, satisfiedUnion) || g.Outcome != trdapi.AnswerSatisfied {
		t.Fatalf("order_active of the active apparel order: %v, %s (%v)", checks, g.Outcome, g.Unmet())
	}

	// The SKU moves to specification revision 2; the approval still binds revision 1. An amendment
	// that moves the order's line to revision 2 is approved, and its application is refused.
	w.moveSkuToRevision2()
	w.spec = 2
	amended := w.approvedAmendment(o.ObjectID, "amend.oa", 1, active.OrderHash, "120")
	_, err = w.c.TRD.ApplyAmendment(w.author, w.applyCmd(o.ObjectID, "amend.oa", amended.RowVersion))
	wantRefused(t, "applying an amendment to a revision without its sample", err, catapi.CodeSampleSpecMismatch, "/proposal/lines/0/sku_ref")
	// With the sample approved for revision 2 it is applied, and the goal judges revision 2: the
	// approval no longer binds revision 1, which the converted quote revision still names.
	w.reapproved("sample.pp.sku1", "sku.1", 2, catapi.StagePPSample)
	if _, err = w.c.TRD.ApplyAmendment(w.author, w.applyCmd(o.ObjectID, "amend.oa", amended.RowVersion)); err != nil {
		t.Fatalf("applying the amendment with the sample of revision 2: %v", err)
	}
	checks, _ := w.industryOf(trdapi.GoalOrderActive, "quote.oa")
	for _, want := range []string{"industry_sample=satisfied", "apparel.sample=satisfied", "industry=satisfied"} {
		if !slices.Contains(checks, want) {
			t.Fatalf("order_active after the amendment moved the line to revision 2: no %s in %v", want, checks)
		}
	}
	// And when that approval is revoked the order's goal says so at the order's line.
	w.revokeSample("sample.pp.sku1")
	_, g := w.industryOf(trdapi.GoalOrderActive, "quote.oa")
	x, _ := g.Assertion(trdapi.AssertionIndustry)
	if !slices.ContainsFunc(x.Checks, func(c trdapi.GoalCheck) bool {
		return c.Check == trdapi.CheckIndustrySample && c.Answer == trdapi.AnswerUnsatisfied && c.Code == catapi.CodeSampleApprovalRequired &&
			c.Path == "/order/lines/0/sku_ref"
	}) || x.Answer != trdapi.AnswerUnsatisfied {
		t.Fatalf("order_active after the sample of revision 2 was revoked: %+v", x.Checks)
	}
}

// The policy that lets a person accept a missing sample (APP-D01): at order activation it is a risk
// of the order, which the order approval must acknowledge; the goal then holds it as accepted.
func TestAMissingSampleIsAnAcknowledgedRiskUnderTheLenientPolicy(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	w.policy = w.configure(w.author, w.reviewer, polapi.KindPricingPolicy, "policy.lenient", 0, w.win.from, time.Time{}, polapi.ConfigData{
		PricingPolicy: &polapi.PricingPolicy{Name: "lenient apparel policy", CalculationCurrency: "USD", MinimumMargin: "0.1", QuoteValidDays: 7,
			MaxFXAgeSeconds: 3600, TaxProfile: w.tax, Apparel: &polapi.ApparelPolicy{RequiredSampleStage: "pp_sample",
				SampleMissing: polapi.ApparelRequiresApproval, Unmeasured: polapi.ApparelBlock}}}, true)
	a := w.acceptedOn("quote.ol", w.apparelData())
	o, err := w.c.TRD.PrepareOrder(w.author, w.prepareCmd("order.quote.ol", a))
	w.must(err)
	w.revokeSample("sample.pp.sku1")
	r, err := w.c.TRD.RequestOrderReview(w.author, w.requestCmd(o.ObjectID, w.orderVersion(o.ObjectID), "review.ol"))
	w.must(err)
	_, err = w.c.TRD.DecideOrderReview(w.reviewer, w.decideCmd(o.ObjectID, r.RowVersion, "review.ol", o.OrderHash))
	w.want(err, trdapi.CodeOrderRiskUnacknowledged)
	decided, err := w.c.TRD.DecideOrderReview(w.reviewer, w.decideCmd(o.ObjectID, r.RowVersion, "review.ol", o.OrderHash,
		trdapi.RiskAcknowledgement{Path: "/order/lines/0/sku_ref", Code: catapi.CodeSampleApprovalRequired, Detail: "pp_sample"}))
	w.must(err)
	w.readyToActivate(o.ObjectID)
	if _, err = w.c.TRD.ActivateOrder(w.author, w.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.ol")); err != nil {
		t.Fatalf("order.activate with the missing sample acknowledged: %v", err)
	}
	checks, _ := w.industryOf(trdapi.GoalOrderActive, "quote.ol")
	if !slices.Contains(checks, "industry_sample=satisfied") {
		t.Fatalf("order_active with the missing sample acknowledged by the order approval: %v", checks)
	}
}

// Review of S7-04 (missing test): the style a cost was estimated for is confirmed again with
// another size for the SKU after the quote became effective. industry_basis is unsatisfied
// (REFERENCE_STALE) and the plugin's checks, whose facts no longer hold together, are not answered.
func TestQ01IndustryRefusesAStaleStyle(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	w.apparelActive("quote.b1")
	item, err := w.c.CAT.GetItem(w.author, "item.st01")
	w.must(err)
	param := func(value, unit string) catapi.MeasuredValue {
		return catapi.MeasuredValue{Value: value, Unit: unit, Measured: true, SourceEvidenceID: "src.1"}
	}
	resaved, err := w.c.CAT.SaveItem(w.author, catapi.SaveItem{IdempotencyKey: w.key(), ItemID: "item.st01", ExpectedVersion: item.RootVersion,
		DocumentProfile: catapi.ProfileApparel, StyleCode: "ST01", FabricComposition: "棉针织", FabricWidth: param("150", catapi.UnitCentimetre),
		FabricGSM: param("180", catapi.UnitGSM), WarpShrinkage: param("3", catapi.UnitPercent), WeftShrinkage: param("2", catapi.UnitPercent),
		DyeLotPolicy: catapi.DyeLotNone, SizeChartEvidenceID: "src.1",
		Variants: []catapi.ItemVariant{{ColorCode: "red", SizeCode: "3XL", SkuID: "sku.1", SpecRevision: w.spec}}})
	w.must(err)
	_, err = w.c.CAT.ConfirmItem(w.reviewer, catapi.ConfirmItem{IdempotencyKey: w.key(), ItemID: "item.st01", ExpectedVersion: resaved.RowVersion,
		Revision: 2, EvidenceIDs: []string{"src.1"}})
	w.must(err)
	checks, a := w.industryOf(trdapi.GoalQuoteReady, "quote.b1")
	if a.Outcome != trdapi.AnswerUnsatisfied || !slices.Contains(checks, "industry_basis=unsatisfied:"+trdapi.CodeReferenceStale) ||
		!slices.Contains(checks, "apparel.sample=unknown:"+trdapi.CodeRequiredCheckUnknown) {
		t.Fatalf("a style confirmed again with another size: %v, %s", checks, a.Outcome)
	}
}
