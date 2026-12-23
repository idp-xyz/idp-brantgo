//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
)

// The agent runner told to stop (brant-worker's SIGTERM ends the context of Run, Pass and Turn): the
// turn finishes the write in flight, starts no new one, and records where it left the task.
//
// TestWorkerAgentTraceIsOptInAndHoldsNoCredential failed twice on CI (runs 45833306207 and
// 48294589642) with the trace's end record error_class INTERNAL, lifecycle verifying, verified true:
// the test saw the task waiting_input once goal.verify committed and sent SIGTERM, and the signal
// cancelled the read after the command (context canceled), so the turn ended in error and its record
// named the lifecycle of the read before. The stop is injected here at each kind of point a turn can
// meet it, instead of being raced: after a command, in a tool call, in a model call, before the
// verification, a pause, the send of an approved request, a binding and the stop barrier.

// stopTasks is the runner's TSK with the runner's stop injected: at the atRead-th read of the task
// (GetTask; 1 is the turn's first) or as soon as the command after returned.
type stopTasks struct {
	execution.RunnerTasks
	stop   context.CancelFunc
	atRead int
	after  string
	reads  *int
}

func newStopTasks(r *execution.Runner, stop context.CancelFunc, atRead int, after string) stopTasks {
	return stopTasks{RunnerTasks: r.Tasks, stop: stop, atRead: atRead, after: after, reads: new(int)}
}

func (s stopTasks) GetTask(ctx context.Context, id string) (tskapi.TaskView, error) {
	if *s.reads++; *s.reads == s.atRead {
		s.stop()
	}
	return s.RunnerTasks.GetTask(ctx, id)
}

func (s stopTasks) stopAfter(command string) {
	if s.after == command {
		s.stop()
	}
}

func (s stopTasks) ResumeTask(ctx context.Context, cmd tskapi.ResumeTask) (tskapi.TaskReceipt, error) {
	defer s.stopAfter(tskapi.CommandResume)
	return s.RunnerTasks.ResumeTask(ctx, cmd)
}

func (s stopTasks) VerifyTask(ctx context.Context, cmd tskapi.VerifyTask) (tskapi.TaskReceipt, error) {
	defer s.stopAfter(tskapi.CommandVerify)
	return s.RunnerTasks.VerifyTask(ctx, cmd)
}

func (s stopTasks) VerifyGoal(ctx context.Context, cmd tskapi.VerifyGoal) (tskapi.TaskReceipt, error) {
	defer s.stopAfter(tskapi.CommandVerifyGoal)
	return s.RunnerTasks.VerifyGoal(ctx, cmd)
}

// stopExecutor is the executor's TSK with the runner's stop injected when a step takes the task's
// claim (a tool call or an approved request's send has begun and goes on) or when the task's actions
// are read (a reconciliation has begun and goes on).
type stopExecutor struct {
	execution.Tasks
	stop      context.CancelFunc
	onClaim   bool
	onActions bool
}

func (s stopExecutor) Claim(ctx context.Context, taskID string) (tskapi.Claim, error) {
	if s.onClaim {
		s.stop()
	}
	return s.Tasks.Claim(ctx, taskID)
}

func (s stopExecutor) TaskActions(ctx context.Context, taskID string) ([]tskapi.ActionView, error) {
	if s.onActions {
		s.stop()
	}
	return s.Tasks.TaskActions(ctx, taskID)
}

// stopModel is a model service whose answer comes after the runner was told to stop: it stops the
// runner, then answers as its port does (a reply, or the error err). The stop also cuts the call, on a
// goroutine of its own; this answer was on its way already, so the port does not see the cut. A call
// the stop does cut is TestAgentRunnerStoppedDuringAModelCallCutsItAndEndsTheTurn.
type stopModel struct {
	model.Port
	stop context.CancelFunc
	err  error
}

func (m stopModel) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	m.stop()
	if m.err != nil {
		return model.Response{}, m.err
	}
	return m.Port.Complete(context.WithoutCancel(ctx), req)
}

// stoppedTurn takes one turn of r on task with a context the injected stop ends.
func (w *agentWorld) stoppedTurn(r *execution.Runner, ctx context.Context, task string) execution.TurnResult {
	w.t.Helper()
	res, err := r.Turn(ctx, w.scope("company.A"), agentID, task)
	if err != nil {
		w.t.Fatalf("the stopped turn on %s: %+v, %v", task, res, err)
	}
	return res
}

// modelCalls counts the task's model calls in the ledger by state.
func (w *agentWorld) modelCalls(task string) map[string]int {
	w.t.Helper()
	out := map[string]int{}
	for _, c := range w.ledger(task) {
		if c.Kind == executionevidence.KindModel {
			out[c.State]++
		}
	}
	return out
}

// A runner stopped after a command reads and records where the turn left the task: the turn ends
// without an error, its result and the trace's end record name the lifecycle goal.verify moved the
// task to, and the pass begins no other turn; the next pass takes it.
func TestAgentRunnerStoppedAfterACommandRecordsWhereTheTurnLeftTheTask(t *testing.T) {
	w := newAgentWorld(t, false)
	m := model.NewScripted("scripted-q01-v1", done("没有可做的事。"), done("没有可做的事。"))
	r := w.runner(m)
	traces := t.TempDir()
	td, err := execution.NewTraceDir(traces)
	w.must(err)
	r.Trace = td
	for _, id := range []string{"task.stop.1", "task.stop.2"} {
		w.aiTask(id, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r), evdapi.CommandRegisterSource)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.Tasks = newStopTasks(r, stop, 0, tskapi.CommandVerifyGoal)

	res, err := r.Pass(ctx)
	if !errors.Is(err, context.Canceled) || err.Error() != context.Canceled.Error() || len(res) != 1 {
		t.Fatalf("the stopped pass: %+v, %v", res, err)
	}
	turn := res[0]
	if turn.Lifecycle != tskapi.StateWaitingInput || !turn.Verified || turn.ModelCalls != 1 || turn.Skipped != "" || turn.Paused != "" {
		t.Fatalf("the turn %+v", turn)
	}
	other := "task.stop.2"
	if turn.TaskID == other {
		other = "task.stop.1"
	}
	if v := w.taskView(turn.TaskID); v.Lifecycle != tskapi.StateWaitingInput {
		t.Fatalf("%s is %s", turn.TaskID, v.Lifecycle)
	}
	if v := w.taskView(other); v.Lifecycle != tskapi.StateRunning || m.Remaining() != 1 {
		t.Fatalf("the stopped pass began a turn on %s: %s, %d steps left", other, v.Lifecycle, m.Remaining())
	}
	files := filesUnder(t, filepath.Join(traces, string(w.scope("company.A").Tenant), "company.A", turn.TaskID))
	if len(files) != 1 {
		t.Fatalf("trace files %v", files)
	}
	recs := traceRecords(t, files[0])
	if end := recs[len(recs)-1]; end["record"] != "end" || end["lifecycle"] != tskapi.StateWaitingInput || end["verified"] != true ||
		end["model_calls"] != float64(1) || end["error_class"] != nil {
		t.Fatalf("the end record %v", end)
	}

	res, err = r.Pass(context.Background())
	w.must(err)
	if v := w.taskView(other); len(res) != 2 || v.Lifecycle != tskapi.StateWaitingInput || m.Remaining() != 0 {
		t.Fatalf("the next pass %+v: %s is %s", res, other, v.Lifecycle)
	}
}

// waitingModel is a model service still answering when the runner is told to stop: it answers once
// its call's context ended, as the OpenAI-compatible adapter does (ErrUnavailable wrapping the
// context's error).
type waitingModel struct{ asked chan struct{} }

func (m waitingModel) Complete(ctx context.Context, _ model.Request) (model.Response, error) {
	select {
	case m.asked <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return model.Response{}, &model.CallError{Err: fmt.Errorf("%w: %w", model.ErrUnavailable, ctx.Err()),
		Facts: model.CallFacts{Transport: model.TransportOther}}
}

// A runner stopped while the model is answering cuts the call and ends the turn: the call is in the
// ledger with an unknown outcome, as a timed-out one (the service may have answered and charged); it
// is not retried, not logged as the model's failure and does not pause the task; the turn ends
// without an error, and the next turn asks the model again.
func TestAgentRunnerStoppedDuringAModelCallCutsItAndEndsTheTurn(t *testing.T) {
	w := newAgentWorld(t, false)
	m := waitingModel{asked: make(chan struct{}, 1)}
	r := w.runner(m)
	var logs bytes.Buffer
	r.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	w.aiTask("task.stop.m", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r), evdapi.CommandRegisterSource)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() {
		<-m.asked
		stop()
	}()

	start := time.Now()
	res, err := r.Turn(ctx, w.scope("company.A"), agentID, "task.stop.m")
	if err != nil || res.ModelCalls != 1 || res.Paused != "" || res.Lifecycle != tskapi.StateRunning ||
		!strings.Contains(res.Skipped, "stopped while the model was answering") {
		t.Fatalf("the turn %+v: %v", res, err)
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Fatalf("the stopped turn took %s", took)
	}
	if v := w.taskView("task.stop.m"); v.Lifecycle != tskapi.StateRunning {
		t.Fatalf("the task is %s", v.Lifecycle)
	}
	calls := w.ledger("task.stop.m")
	if len(calls) != 1 || calls[0].Kind != executionevidence.KindModel || calls[0].State != executionevidence.StateUnknown ||
		calls[0].Code != "TOOL_UNAVAILABLE" || calls[0].Cost != nil || calls[0].Retry {
		t.Fatalf("ledger %+v", calls)
	}
	// Cut by our own stop, the call is paid by the task like any call of unknown outcome: it keeps its
	// place among the model calls and its reservation is charged by assumption (owner decision
	// 2026-12-10, point 2).
	if charge, charged := calls[0].AssumedCharge(); !charged || !charge.IsZero() || calls[0].UnknownCause != executionevidence.CauseStop ||
		calls[0].ChargeBasis != executionevidence.ChargeAssumedReservation || calls[0].ChargeRule != executionevidence.RuleUnknownCharge ||
		!calls[0].AssumedAt.Equal(calls[0].SettledAt) {
		t.Fatalf("the cut call %+v", calls[0])
	}
	if spend, ok, err := w.c.AI.Evidence.Spend(w.agent, "task.stop.m"); err != nil || !ok || spend.ModelCalls != 1 || spend.UnknownCalls != 1 {
		t.Fatalf("spend %+v, %v", spend, err)
	}
	if strings.Contains(logs.String(), "model call failed") || strings.Contains(logs.String(), "agent turn failed") {
		t.Fatalf("the runner's log:\n%s", logs.String())
	}

	r.Model = model.NewScripted("scripted-q01-v1", done("没有可做的事。"))
	if res = w.turnOn(r, "task.stop.m"); res.Lifecycle != tskapi.StateWaitingInput || res.ModelCalls != 1 || !res.Verified {
		t.Fatalf("the next turn %+v", res)
	}
}

// Stopped while a tool call runs, the runner lets that call finish and begins no other: of a reply's
// two source.register calls the first commits, the second is neither reserved nor sent, the model is
// not asked again; the next turn asks the model again.
func TestAgentRunnerStoppedDuringAToolCallBeginsNoOther(t *testing.T) {
	w := newAgentWorld(t, false)
	first := evdapi.RegisterSource{SourceID: "src.stop.1", SourceKind: evdapi.KindManualText, ContentText: "合成询价：120件 sku.1，请报价。"}
	second := evdapi.RegisterSource{SourceID: "src.stop.2", SourceKind: evdapi.KindManualText, ContentText: "合成询价：80件 sku.1，请报价。"}
	m := model.NewScripted("scripted-q01-v1", calls(tc("c1", evdapi.CommandRegisterSource, first), tc("c2", evdapi.CommandRegisterSource, second)),
		done("没有可做的事。"))
	r := w.runner(m)
	w.aiTask("task.stop.tools", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r),
		evdapi.CommandRegisterSource)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.Executor.Tasks = stopExecutor{Tasks: r.Executor.Tasks, stop: stop, onClaim: true}

	res := w.stoppedTurn(r, ctx, "task.stop.tools")
	if res.ModelCalls != 1 || res.ToolCalls != 1 || len(res.Receipts) != 1 || res.Lifecycle != tskapi.StateRunning ||
		res.Skipped != "the runner is stopping; the tool call "+evdapi.CommandRegisterSource+" is left to the next turn" || m.Remaining() != 1 {
		t.Fatalf("the stopped turn %+v, %d steps left", res, m.Remaining())
	}
	actions, err := w.c.TSK.TaskActions(w.clerk, "task.stop.tools")
	w.must(err)
	if len(actions) != 1 || actions[0].State != tskapi.ActionCommitted || actions[0].Result == nil || actions[0].Result.ObjectID != "src.stop.1" {
		t.Fatalf("actions %+v", actions)
	}
	if calls := w.ledger("task.stop.tools"); len(calls) != 2 {
		t.Fatalf("ledger %+v", calls)
	}
	if res = w.turnOn(r, "task.stop.tools"); res.ModelCalls != 1 || res.Lifecycle != tskapi.StateWaitingInput || m.Remaining() != 0 {
		t.Fatalf("the next turn %+v", res)
	}
}

// Stopped after a tool call finished, the runner makes no model call — none reserved, none sent —
// and the next turn asks the model.
func TestAgentRunnerStoppedAfterAToolCallAsksTheModelNothingMore(t *testing.T) {
	w := newAgentWorld(t, false)
	src := evdapi.RegisterSource{SourceID: "src.stop.m", SourceKind: evdapi.KindManualText, ContentText: "合成询价：120件 sku.1，请报价。"}
	m := model.NewScripted("scripted-q01-v1", calls(tc("c1", evdapi.CommandRegisterSource, src)), done("没有可做的事。"))
	r := w.runner(m)
	w.aiTask("task.stop.ask", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r),
		evdapi.CommandRegisterSource)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.Executor.Tasks = stopExecutor{Tasks: r.Executor.Tasks, stop: stop, onClaim: true}

	res := w.stoppedTurn(r, ctx, "task.stop.ask")
	if res.ModelCalls != 1 || res.ToolCalls != 1 || res.Lifecycle != tskapi.StateRunning ||
		res.Skipped != "the runner is stopping; the next model call is left to the next turn" || m.Remaining() != 1 {
		t.Fatalf("the stopped turn %+v, %d steps left", res, m.Remaining())
	}
	if calls := w.modelCalls("task.stop.ask"); len(calls) != 1 || calls[executionevidence.StateSucceeded] != 1 {
		t.Fatalf("model calls %v", calls)
	}
	if res = w.turnOn(r, "task.stop.ask"); res.ModelCalls != 1 || res.Lifecycle != tskapi.StateWaitingInput || m.Remaining() != 0 {
		t.Fatalf("the next turn %+v", res)
	}
}

// Stopped while the tool call that drafts a quote root runs, the runner does not bind the root in
// that turn (task.bind_object is a write of its own); the next turn binds it before it asks the model.
func TestAgentRunnerStoppedAfterADraftLeavesItsBindingToTheNextTurn(t *testing.T) {
	w := newAgentWorld(t, false)
	m := model.NewScripted("scripted-q01-v1", calls(tc("c1", trdapi.CommandSaveDraft, trdapi.SaveDraft{QuoteID: "quote.stop", Data: w.data()})),
		done("报价草稿已保存。"))
	r := w.runner(m)
	w.aiTask("task.stop.bind", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r),
		trdapi.CommandSaveDraft)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.Executor.Tasks = stopExecutor{Tasks: r.Executor.Tasks, stop: stop, onClaim: true}

	res := w.stoppedTurn(r, ctx, "task.stop.bind")
	if res.ToolCalls != 1 || res.Lifecycle != tskapi.StateRunning ||
		res.Skipped != "the runner is stopping; "+tskapi.CommandBindObject+" is left to the next turn" {
		t.Fatalf("the stopped turn %+v", res)
	}
	if v := w.taskView("task.stop.bind"); v.Binding != nil {
		t.Fatalf("the stopped turn bound %+v", v.Binding)
	}
	res = w.turnOn(r, "task.stop.bind")
	if v := w.taskView("task.stop.bind"); v.Binding == nil || v.Binding.QuoteID != "quote.stop" || v.Binding.State != tskapi.BindingBound ||
		res.ModelCalls != 1 || m.Remaining() != 0 {
		t.Fatalf("the next turn %+v, binding %+v", res, v.Binding)
	}
}

// Stopped before it verifies, the runner leaves the verification to the next turn: when the model's
// last answer comes after the stop, task.verify is not begun (the next turn asks the model again and
// verifies); when the stop comes after task.verify, goal.verify is not begun (the next turn verifies
// the goal without asking the model).
func TestAgentRunnerStoppedBeforeTheVerificationLeavesItToTheNextTurn(t *testing.T) {
	w := newAgentWorld(t, false)
	m := model.NewScripted("scripted-q01-v1", done("没有可做的事。"), done("没有可做的事。"), done("没有可做的事。"))
	r := w.runner(m)
	for _, id := range []string{"task.stop.verify", "task.stop.goal"} {
		w.aiTask(id, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r), evdapi.CommandRegisterSource)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	scripted := r.Model
	r.Model = stopModel{Port: scripted, stop: stop}
	res := w.stoppedTurn(r, ctx, "task.stop.verify")
	if res.ModelCalls != 1 || res.Verified || res.Lifecycle != tskapi.StateRunning ||
		res.Skipped != "the runner is stopping; "+tskapi.CommandVerify+" is left to the next turn" {
		t.Fatalf("stopped by the last answer: %+v", res)
	}
	r.Model = scripted
	if res = w.turnOn(r, "task.stop.verify"); res.ModelCalls != 1 || !res.Verified || res.Lifecycle != tskapi.StateWaitingInput {
		t.Fatalf("the next turn %+v", res)
	}

	ctx, stop = context.WithCancel(context.Background())
	defer stop()
	tasks := r.Tasks
	r.Tasks = newStopTasks(r, stop, 0, tskapi.CommandVerify)
	res = w.stoppedTurn(r, ctx, "task.stop.goal")
	if res.ModelCalls != 1 || res.Verified || res.Lifecycle != tskapi.StateVerifying ||
		res.Skipped != "the runner is stopping; "+tskapi.CommandVerifyGoal+" is left to the next turn" {
		t.Fatalf("stopped after task.verify: %+v", res)
	}
	r.Tasks = tasks
	if res = w.turnOn(r, "task.stop.goal"); res.ModelCalls != 0 || !res.Verified || res.Lifecycle != tskapi.StateWaitingInput || m.Remaining() != 0 {
		t.Fatalf("the next turn %+v", res)
	}
}

// Stopped before it pauses a task, the runner leaves the pause to the next turn: a task of another
// bundle is paused for the conflict by the turn after.
func TestAgentRunnerStoppedBeforeAPauseLeavesItToTheNextTurn(t *testing.T) {
	w := newAgentWorld(t, false)
	r := w.runner(model.NewScripted("scripted-q01-v1"))
	w.aiTask("task.stop.bundle", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil,
		&tskapi.BundleRef{BundleID: execution.Q01BundleID, SHA256: strings.Repeat("ab", 32)}, evdapi.CommandRegisterSource)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	tasks := r.Tasks
	r.Tasks = newStopTasks(r, stop, 1, "")
	res := w.stoppedTurn(r, ctx, "task.stop.bundle")
	if res.Paused != "" || res.Lifecycle != tskapi.StateRunning ||
		res.Skipped != "the runner is stopping; the pause ("+tskapi.PauseConflict+") is left to the next turn" {
		t.Fatalf("stopped before the pause: %+v", res)
	}
	r.Tasks = tasks
	if res = w.turnOn(r, "task.stop.bundle"); res.Paused != tskapi.PauseConflict || res.Lifecycle != tskapi.StatePaused {
		t.Fatalf("the next turn %+v", res)
	}
}

// A model failure that comes back after the runner was told to stop keeps its class: only a call the
// stop itself cancelled is cut (unknown). A refusal is failed and logged as the model's failure, and
// the pause it calls for is the next turn's; an unavailable model is unavailable and not retried.
func TestAgentRunnerKeepsTheClassOfAModelFailureAfterTheStop(t *testing.T) {
	w := newAgentWorld(t, false)
	r := w.runner(model.NewScripted("scripted-q01-v1"))
	var logs bytes.Buffer
	r.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	refused := &model.CallError{Err: fmt.Errorf("%w: status 400 invalid_request_error", model.ErrInvalidRequest),
		Facts: model.CallFacts{Status: 400, Type: "invalid_request_error"}}
	w.aiTask("task.stop.refused", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r),
		evdapi.CommandRegisterSource)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.Model = stopModel{stop: stop, err: refused}
	res := w.stoppedTurn(r, ctx, "task.stop.refused")
	if res.Paused != "" || res.Lifecycle != tskapi.StateRunning || res.ModelCalls != 1 ||
		res.Skipped != "the runner is stopping; the pause ("+tskapi.PauseModelUnavailable+") is left to the next turn" {
		t.Fatalf("refused after the stop: %+v", res)
	}
	if calls := w.modelCalls("task.stop.refused"); len(calls) != 1 || calls[executionevidence.StateFailed] != 1 {
		t.Fatalf("model calls %v", calls)
	}
	if !strings.Contains(logs.String(), `msg="model call failed"`) || !strings.Contains(logs.String(), "class=refused") {
		t.Fatalf("the runner's log:\n%s", logs.String())
	}
	r.Model = model.NewScripted("scripted-q01-v1", model.Step{Err: refused})
	if res = w.turnOn(r, "task.stop.refused"); res.Paused != tskapi.PauseModelUnavailable || res.Lifecycle != tskapi.StatePaused {
		t.Fatalf("the next turn %+v", res)
	}

	// The model is unavailable after the stop: the call is unavailable, not cut, and not retried.
	w.aiTask("task.stop.down", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r),
		evdapi.CommandRegisterSource)
	ctx, stop = context.WithCancel(context.Background())
	defer stop()
	r.Model = stopModel{stop: stop, err: &model.CallError{Err: fmt.Errorf("%w: status 503", model.ErrUnavailable), Facts: model.CallFacts{Status: 503}}}
	res = w.stoppedTurn(r, ctx, "task.stop.down")
	if res.Paused != "" || res.Lifecycle != tskapi.StateRunning || res.ModelCalls != 1 ||
		res.Skipped != "the runner is stopping; the next model call is left to the next turn" {
		t.Fatalf("unavailable after the stop: %+v", res)
	}
	if calls := w.modelCalls("task.stop.down"); len(calls) != 1 || calls[executionevidence.StateUnavailable] != 1 {
		t.Fatalf("model calls %v", calls)
	}
}

// Stopped before it sends what a person approved, the runner sends nothing in that turn — stopped
// before the resume on the grant, after it, or while it reconciles the task's actions — and the next
// turn sends exactly the approved request.
func TestAgentRunnerStoppedBeforeAnApprovedSendLeavesItToTheNextTurn(t *testing.T) {
	for _, c := range []struct {
		name, skipped, lifecycle string
		inject                   func(r *execution.Runner, stop context.CancelFunc)
	}{
		{"before the resume", tskapi.CommandResume, tskapi.StateWaitingApproval, func(r *execution.Runner, stop context.CancelFunc) {
			r.Tasks = newStopTasks(r, stop, 1, "")
		}},
		{"after the resume", "the reconciliation of the task's open actions", tskapi.StateRunning, func(r *execution.Runner, stop context.CancelFunc) {
			r.Tasks = newStopTasks(r, stop, 0, tskapi.CommandResume)
		}},
		{"in the reconciliation", "the send of the approved request ", tskapi.StateRunning, func(r *execution.Runner, stop context.CancelFunc) {
			r.Executor.Tasks = stopExecutor{Tasks: r.Executor.Tasks, stop: stop, onActions: true}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newProposed(t, "task.stop.send", "order.stop")
			p.grant("grant.stop", time.Now().Add(time.Hour))
			m := model.NewScripted("scripted-q01-v1", done("订单草稿已准备。"))
			r := p.runner(m)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			c.inject(r, stop)
			res := p.stoppedTurn(r, ctx, p.task)
			if res.ToolCalls != 0 || res.ModelCalls != 0 || res.Lifecycle != c.lifecycle ||
				!strings.HasPrefix(res.Skipped, "the runner is stopping; "+c.skipped) || !strings.HasSuffix(res.Skipped, " is left to the next turn") {
				t.Fatalf("the stopped turn %+v", res)
			}
			p.noOrder(p.order)
			if pr := p.onlyProposal(p.task); pr.Status != proposal.StatusPending || pr.Sends != 0 || p.grantStatus("grant.stop") != "issued" {
				t.Fatalf("proposal %+v, grant %s", pr, p.grantStatus("grant.stop"))
			}
			res = p.turnOn(p.runner(m), p.task)
			if res.ToolCalls != 1 || len(res.Receipts) != 1 || p.getOrder(p.order).PreparedBy.ID != agentID ||
				p.onlyProposal(p.task).Status != proposal.StatusSent || p.grantStatus("grant.stop") != "used" {
				t.Fatalf("the next turn %+v", res)
			}
		})
	}
}

// Stopped while it settles a stopping task's open actions, the runner does not finish the stop
// barrier in that turn (task.finish_stop is a write of its own); the next turn finishes it.
func TestAgentRunnerStoppedInTheStopBarrierLeavesFinishStopToTheNextTurn(t *testing.T) {
	w := newAgentWorld(t, false)
	r := w.runner(model.NewScripted("scripted-q01-v1"))
	created := w.aiTask("task.stop.barrier", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r),
		evdapi.CommandRegisterSource)
	_, err := w.c.TSK.TakeControl(w.clerk, tskapi.TakeControl{IdempotencyKey: w.key(), TaskID: "task.stop.barrier",
		ExpectedVersion: w.taskView("task.stop.barrier").TaskVersion, Reason: "人工接管"})
	w.must(err)
	if v := w.taskView("task.stop.barrier"); v.Lifecycle != tskapi.StateStopping {
		t.Fatalf("the taken-over task %s (created %+v)", v.Lifecycle, created)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.Executor.Tasks = stopExecutor{Tasks: r.Executor.Tasks, stop: stop, onActions: true}
	res := w.stoppedTurn(r, ctx, "task.stop.barrier")
	if res.Stopped || res.Lifecycle != tskapi.StateStopping ||
		res.Skipped != "the runner is stopping; "+tskapi.CommandFinishStop+" is left to the next turn" {
		t.Fatalf("the stopped turn %+v", res)
	}
	if res = w.turnOn(r, "task.stop.barrier"); !res.Stopped || res.Lifecycle != tskapi.StatePaused {
		t.Fatalf("the next turn %+v", res)
	}
}
