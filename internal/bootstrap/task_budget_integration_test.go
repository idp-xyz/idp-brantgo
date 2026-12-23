//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// limitsShown is what GET ai/task_budgets shows of task: the limits its next reservation is held to.
func (w *agentWorld) limitsShown(task string) executionevidence.Limits {
	w.t.Helper()
	b, err := w.c.AI.TaskBudgets(w.clerk, []string{task})
	w.must(err)
	if len(b) != 1 {
		w.t.Fatalf("budgets of %s: %+v", task, b)
	}
	return b[0].Limits
}

func lastEntry(v tskapi.TaskView) tskapi.TransitionView { return v.History[len(v.History)-1] }

// AI-INV-003: a budget that is used up can be raised. The agent's two calls are used and the task is
// paused; the owner, or a colleague who holds task.raise_budget, gives it new totals, nobody else.
// The history shows the change and who made it, the budget read shows it at once, and the task goes on
// by task.resume: the next reservation counts against the new totals, once.
func TestARaisedBudgetLetsTheAgentGoOn(t *testing.T) {
	w := newAgentWorld(t, false)
	src := func(id string) model.Step {
		return calls(tc(id, evdapi.CommandRegisterSource, evdapi.RegisterSource{SourceID: "src." + id, SourceKind: evdapi.KindManualText, ContentText: "合成询价 " + id}))
	}
	m := model.NewScripted("scripted-q01-v1", src("a"), src("b"), src("c"), done("登记完毕。"), done("没有别的事。"))
	r := w.runner(m)
	const task = "task.raise"
	w.aiTask(task, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(2, 1), bundleRef(r), evdapi.CommandRegisterSource)
	if res := w.turnOn(r, task); res.Paused != tskapi.PauseBudgetExhausted || res.ModelCalls != 2 {
		t.Fatalf("turn %+v", res)
	}
	v := w.taskView(task)
	if v.Pause == nil || !strings.Contains(v.Pause.ResumeCondition, "task.raise_budget") || lastEntry(v).Budget != nil {
		t.Fatalf("pause %+v", v.Pause)
	}

	raise := tskapi.RaiseBudget{TaskID: task, ExpectedVersion: v.TaskVersion, Budget: *budgetOf(4, 1), Reason: "还差两份来源"}
	send := func(ctx context.Context, cmd tskapi.RaiseBudget) (tskapi.TaskReceipt, error) {
		if cmd.IdempotencyKey == "" {
			cmd.IdempotencyKey = w.key()
		}
		return w.c.TSK.RaiseBudget(ctx, cmd)
	}
	reader := w.provision(grantOf(w.trdWorld, "clerk.reader", kernel.ActorHuman, "company", tskapi.PermissionRead, tskapi.CommandTakeControl))
	colleague := w.provision(grantOf(w.trdWorld, "clerk.colleague", kernel.ActorHuman, "company", tskapi.PermissionRead, tskapi.CommandRaiseBudget))
	stranger := w.provision(grantOf(w.trdWorld, "clerk.stranger", kernel.ActorHuman, "own", tskapi.PermissionRead, tskapi.CommandRaiseBudget))
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*tskapi.RaiseBudget)
		code string
	}{
		"a person who only sees it":       {reader, nil, kernel.CodePermissionDenied},
		"a person who does not see it":    {stranger, nil, kernel.CodeNotFound},
		"the agent":                       {w.agent, nil, kernel.CodePermissionDenied},
		"a system actor":                  {w.sys, nil, kernel.CodePermissionDenied},
		"at a version it no longer has":   {colleague, func(c *tskapi.RaiseBudget) { c.ExpectedVersion-- }, kernel.CodeVersionConflict},
		"with fewer calls than it has":    {colleague, func(c *tskapi.RaiseBudget) { c.Budget = *budgetOf(1, 5) }, kernel.CodeInvalidKnownValue},
		"with the totals it has":          {colleague, func(c *tskapi.RaiseBudget) { c.Budget = *budgetOf(2, 1) }, kernel.CodeInvalidKnownValue},
		"with more calls than TSK allows": {colleague, func(c *tskapi.RaiseBudget) { c.Budget.MaxModelCalls = tskapi.MaxModelCalls + 1 }, kernel.CodeSchemaInvalid},
	} {
		cmd := raise
		if c.edit != nil {
			c.edit(&cmd)
		}
		if _, err := send(c.ctx, cmd); code(err) != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}

	raise.IdempotencyKey = w.key()
	rec, err := send(colleague, raise)
	w.must(err)
	again, err := send(colleague, raise)
	w.must(err)
	if rec.RowVersion != v.TaskVersion+1 || rec.Status != tskapi.StatePaused || rec.Replayed || !again.Replayed || again.RowVersion != rec.RowVersion {
		t.Fatalf("raised %+v, replayed %+v", rec, again)
	}
	if rc, err := w.c.TSK.Reconcile(colleague, raise); err != nil || rc.State != kernel.ReconcileCommitted {
		t.Fatalf("reconciled %+v %v", rc, err)
	}
	v = w.taskView(task)
	last := lastEntry(v)
	if v.Lifecycle != tskapi.StatePaused || v.Budget.MaxModelCalls != 4 || last.Command != tskapi.CommandRaiseBudget || last.Actor.ID != "clerk.colleague" ||
		last.Reason != raise.Reason || last.Budget == nil || last.Budget.MaxModelCalls != 4 || last.Budget.MaxCost.Amount != "1.00" || v.Pause == nil {
		t.Fatalf("task %+v, last entry %+v", v, last)
	}
	if l := w.limitsShown(task); l.MaxModelCalls != 4 || l.Source != "task" {
		t.Fatalf("limits shown %+v", l)
	}
	if res := w.turnOn(r, task); res.ModelCalls != 0 || res.Skipped == "" {
		t.Fatalf("a paused task got a turn: %+v", res)
	}
	// The owner raises it too, without the permission: one more retry.
	owner := w.provision(grantOf(w.trdWorld, "clerk.ai", kernel.ActorHuman, "company", slices.DeleteFunc(templatePermissions(t, "sales_clerk"),
		func(p string) bool { return p == tskapi.CommandRaiseBudget })...))
	rec, err = send(owner, tskapi.RaiseBudget{TaskID: task, ExpectedVersion: rec.RowVersion, Budget: *budgetOf(4, 2), Reason: "多给一次重试"})
	w.must(err)
	_, err = w.c.TSK.ResumeTask(owner, tskapi.ResumeTask{IdempotencyKey: w.key(), TaskID: task, ExpectedVersion: rec.RowVersion, Reason: "预算已追加"})
	w.must(err)
	if _, err = w.c.AI.Evidence.Reserve(w.agent, executionevidence.Limits{MaxModelCalls: 2, MaxRetries: 1, Currency: kernel.MustCurrency("USD", 2), Source: "task"},
		executionevidence.Reservation{TaskID: task, TaskVersion: 1, Kind: executionevidence.KindModel, Bundle: r.Ref(), Profile: &r.Bundle.Model,
			PromptSHA: r.Bundle.PromptSHA256}); code(err) != "BUDGET_EXHAUSTED" {
		t.Fatalf("a turn that still holds the budget from before the raise: %v", err)
	}
	if res := w.turnOn(r, task); res.ModelCalls != 2 || !res.Verified || m.Remaining() != 1 {
		t.Fatalf("turn after the raise %+v, %d steps left", res, m.Remaining())
	}
	if _, err = w.c.EVD.GetSource(owner, "src.c"); err != nil {
		t.Fatalf("the source of the call after the raise: %v", err)
	}
	spend, _, err := w.c.AI.Evidence.Spend(w.agent, task)
	w.must(err)
	if spend.ModelCalls != 4 || spend.Limits.MaxModelCalls != 4 || spend.Limits.MaxRetries != 2 || spend.Limits.MaxCost.String() != "1.00 USD" {
		t.Fatalf("spend %+v", spend)
	}
}

// A task created without a budget runs under its runner's default. TSK learns it with the pause, shows
// it from then on, and a person raises it like any other.
func TestATaskWithoutABudgetIsToldTheRunnersDefault(t *testing.T) {
	w := newAgentWorld(t, false)
	m := model.NewScripted("scripted-q01-v1", calls(tc("c1", evdapi.CommandRegisterSource, evdapi.RegisterSource{SourceID: "src.d", SourceKind: evdapi.KindManualText,
		ContentText: "合成询价"})), done("登记完毕。"))
	budget := execution.Q01DefaultBudget()
	budget.MaxModelCalls = 1
	r, err := w.c.AI.Runner(ai.RunnerConfig{Scopes: []kernel.Scope{w.scope("company.A")}, Agents: []string{agentID}, Model: m,
		Profile: execution.ScriptedProfile("scripted-q01-v1"), Budget: budget, Sources: w.c.EVD})
	w.must(err)
	w.must(r.Init(context.Background()))
	const task = "task.default"
	at := w.aiTask(task, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil, bundleRef(r), evdapi.CommandRegisterSource)
	more := tskapi.Budget{MaxModelCalls: 3, MaxRetries: 3, MaxCost: &tskapi.CostCap{Currency: "USD", MinorUnits: 2, Amount: "3.00"}}
	_, err = w.c.TSK.RaiseBudget(w.clerk, tskapi.RaiseBudget{IdempotencyKey: w.key(), TaskID: task, ExpectedVersion: at.RowVersion, Budget: more, Reason: "多给几次"})
	w.want(err, kernel.CodeInvalidState)
	if res := w.turnOn(r, task); res.Paused != tskapi.PauseBudgetExhausted || res.ModelCalls != 1 {
		t.Fatalf("turn %+v", res)
	}
	v := w.taskView(task)
	want := tskapi.Budget{MaxModelCalls: 1, MaxRetries: 3}
	for name, b := range map[string]*tskapi.Budget{"the task": v.Budget, "the pause": lastEntry(v).Budget} {
		if b == nil || b.MaxModelCalls != want.MaxModelCalls || b.MaxRetries != want.MaxRetries || b.MaxCost == nil || b.MaxCost.Amount != "3.00" || b.MaxCost.Currency != "USD" {
			t.Fatalf("%s shows %+v", name, b)
		}
	}
	if l := w.limitsShown(task); l.Source != "runner" || l.MaxModelCalls != 1 {
		t.Fatalf("limits before the raise %+v", l)
	}
	rec, err := w.c.TSK.RaiseBudget(w.clerk, tskapi.RaiseBudget{IdempotencyKey: w.key(), TaskID: task, ExpectedVersion: v.TaskVersion, Budget: more, Reason: "多给几次"})
	w.must(err)
	if l := w.limitsShown(task); l.Source != "task" || l.MaxModelCalls != 3 {
		t.Fatalf("limits after the raise %+v", l)
	}
	_, err = w.c.TSK.ResumeTask(w.clerk, tskapi.ResumeTask{IdempotencyKey: w.key(), TaskID: task, ExpectedVersion: rec.RowVersion, Reason: "预算已追加"})
	w.must(err)
	if res := w.turnOn(r, task); res.ModelCalls != 1 || !res.Verified {
		t.Fatalf("turn after the raise %+v", res)
	}
	// A task whose budget is known is not told one again.
	_, err = w.c.TSK.PauseTask(w.clerk, tskapi.PauseTask{IdempotencyKey: w.key(), TaskID: task, ExpectedVersion: w.taskView(task).TaskVersion,
		Cause: tskapi.PauseOperator, Reason: "人工暂停", ResumeCondition: "人工恢复", Budget: &more})
	w.want(err, kernel.CodePermissionDenied)

	// The database holds the same: no limit falls, nothing is raised without its history row, and the
	// ledger's budget rises only to what the task's own allows.
	for _, stmt := range []string{
		`UPDATE brant_tsk.business_task SET budget_max_model_calls = 2, task_version = task_version + 1 WHERE task_id = '` + task + `'`,
		`UPDATE brant_tsk.business_task SET budget_max_model_calls = 9, task_version = task_version + 1 WHERE task_id = '` + task + `'`,
		`UPDATE brant_tsk.business_task SET budget_cost_minor = NULL, budget_cost_currency = NULL, budget_cost_minor_units = NULL,
			task_version = task_version + 1 WHERE task_id = '` + task + `'`,
		`UPDATE brant_ai.task_budget SET max_model_calls = 2 WHERE task_id = '` + task + `'`,
		`UPDATE brant_ai.task_budget SET max_model_calls = 9, source = 'runner' WHERE task_id = '` + task + `'`,
		`UPDATE brant_ai.task_budget SET source = 'task' WHERE task_id = '` + task + `'`,
	} {
		if err := policy.WithinScope(context.Background(), w.c.AI.Evidence.DB, w.scope("company.A"), func(ctx context.Context, exec bentopg.Executor) error {
			_, err := exec.Exec(ctx, stmt)
			return err
		}); err == nil {
			t.Errorf("the database accepted %s", stmt)
		}
	}
}
