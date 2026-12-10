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
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
)

// The agent runner told to stop (brant-worker's SIGTERM ends the context of Run, Pass and Turn).
//
// TestWorkerAgentTraceIsOptInAndHoldsNoCredential failed twice on CI (runs 45833306207 and
// 48294589642) with the trace's end record error_class INTERNAL, lifecycle verifying, verified true:
// the test saw the task waiting_input once goal.verify committed and sent SIGTERM, and the signal
// cancelled the read after the command (context canceled), so the turn ended in error and its record
// named the lifecycle of the read before. The stop is injected here at that point, and in a model
// call, instead of being raced.

// stopAfterGoalVerify is the runner's TSK that stops the runner as soon as goal.verify returned:
// the command committed, the read after it not yet made.
type stopAfterGoalVerify struct {
	execution.RunnerTasks
	stop context.CancelFunc
}

func (s stopAfterGoalVerify) VerifyGoal(ctx context.Context, cmd tskapi.VerifyGoal) (tskapi.TaskReceipt, error) {
	r, err := s.RunnerTasks.VerifyGoal(ctx, cmd)
	s.stop()
	return r, err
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
	r.Tasks = stopAfterGoalVerify{RunnerTasks: r.Tasks, stop: stop}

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
	if strings.Contains(logs.String(), "model call failed") || strings.Contains(logs.String(), "agent turn failed") {
		t.Fatalf("the runner's log:\n%s", logs.String())
	}

	r.Model = model.NewScripted("scripted-q01-v1", done("没有可做的事。"))
	if res = w.turnOn(r, "task.stop.m"); res.Lifecycle != tskapi.StateWaitingInput || res.ModelCalls != 1 || !res.Verified {
		t.Fatalf("the next turn %+v", res)
	}
}
