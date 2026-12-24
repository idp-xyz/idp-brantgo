//go:build eerlive

package eer_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/adapters/eer"
	"go.idp.xyz/idp-brant/internal/ai/adapters/eer/eerlive"
	"go.idp.xyz/idp-brant/internal/ai/runtime"
)

// Live runs on an EER of the run's own (WBS S4-05; IG-10 恢复, on EER's side): what a run may not do
// to a platform others work with. Without one each of them says NOT EXECUTED.

func TestMain(m *testing.M) {
	stop, err := eerlive.StartConnector()
	if err != nil {
		fmt.Fprintln(os.Stderr, "the synthetic connector:", err)
		os.Exit(1)
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

func ended(o runtime.Operation) bool { return o.State.Ended() || o.State == runtime.Failed }

// EER's worker dies after a step took effect and before its answer was read: the step's outcome is
// unknown to EER. The worker comes back, asks again under the same idempotency key and learns that
// the step is done; every step takes effect once and the execution completes once.
func TestLiveWorkerCrashRepeatsNoEffect(t *testing.T) {
	ctx := context.Background()
	own := eerlive.OwnRuntime(t)
	c := eerlive.Client(t, nil)
	op, task := liveOp(t, "crash")
	taken := own.Connector.HoldFirst(eer.ExecutionID(op))
	if _, err := c.Submit(ctx, eerlive.Submission(op, task, true, time.Now())); err != nil {
		t.Fatal(err)
	}
	defer end(t, c, op)
	eerlive.Await(ctx, t, c, op, 30*time.Second, waiting)
	if _, err := c.Decide(ctx, op, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-taken:
	case <-time.After(30 * time.Second):
		t.Fatal("no step reached the connector")
	}
	own.Kill(t)
	first := own.Connector.Calls(eer.ExecutionID(op))
	if len(first) != 1 || first[0].Deduplicated {
		t.Fatalf("before the crash: %+v", first)
	}
	t.Logf("step %s took effect, its answer is held, the worker is killed", first[0].Step)
	time.Sleep(3 * time.Second)
	if got, err := c.Lookup(ctx, op); err != nil || ended(got) {
		t.Fatalf("while the worker is dead: %+v %v", got, err)
	} else {
		logOp(t, "while the worker is dead", got)
	}

	own.Start(t)
	done := eerlive.Await(ctx, t, c, op, 90*time.Second, ended)
	logOp(t, "after the worker came back", done)
	if done.State != runtime.Completed {
		t.Fatalf("ended as %+v", done)
	}
	calls := own.Connector.Calls(eer.ExecutionID(op))
	effects, repeats := map[string]string{}, 0
	for _, x := range calls {
		t.Logf("connector: step=%s attempt=%d deduplicated=%t", x.Step, x.Attempt, x.Deduplicated)
		if x.Deduplicated {
			repeats++
			continue
		}
		if key, twice := effects[x.Step]; twice {
			t.Errorf("step %s took effect twice: %s and %s", x.Step, key, x.Key)
		}
		effects[x.Step] = x.Key
	}
	if repeats == 0 || calls[1].Key != first[0].Key || !calls[1].Deduplicated {
		t.Errorf("the interrupted step was not asked again under its own key: %+v", calls)
	}
	inv, err := c.Invocations(ctx, op)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv) != len(effects) {
		t.Errorf("EER records %d invocations, the connector %d effects", len(inv), len(effects))
	}
	for _, i := range inv {
		if i.StepID == first[0].Step && i.DeliveryAttempt < 2 {
			t.Errorf("EER does not show that step %s was delivered again: %+v", i.StepID, i)
		}
	}
}

// A person takes a task over while EER's worker is dead: Brant asks for the stop and does not count
// it as settled until EER is back and shows the execution cancelled. No step was taken.
func TestLiveStopWaitsForADeadWorker(t *testing.T) {
	ctx := context.Background()
	own := eerlive.OwnRuntime(t)
	c := eerlive.Client(t, nil)
	op, task := liveOp(t, "stop-dead")
	if _, err := c.Submit(ctx, eerlive.Submission(op, task, true, time.Now())); err != nil {
		t.Fatal(err)
	}
	defer end(t, c, op)
	eerlive.Await(ctx, t, c, op, 30*time.Second, waiting)
	own.Kill(t)
	const reason = "IDP Brant stop barrier: taken over while the runtime's worker is dead"
	for i := range 8 {
		st, err := runtime.Barrier(ctx, c, op, reason)
		if err != nil {
			t.Fatal(err)
		}
		if st.Settled {
			t.Fatalf("call %d: settled by a runtime that is not running: %+v", i+1, st.Operation)
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Log("8 calls of the barrier, none settled while the worker is dead")
	own.Start(t)
	deadline := time.Now().Add(60 * time.Second)
	for {
		st, err := runtime.Barrier(ctx, c, op, reason)
		if err != nil {
			t.Fatal(err)
		}
		if st.Settled {
			logOp(t, "settled after the worker came back", st.Operation)
			if st.Operation.State != runtime.Cancelled {
				t.Errorf("settled as %+v", st.Operation)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not settled: %+v", st)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if calls := own.Connector.Calls(eer.ExecutionID(op)); len(calls) != 0 {
		t.Errorf("a stopped execution took steps: %+v", calls)
	}
}

// Nobody decides: the wait ends by itself, the execution ends without a step, and a late approval is
// refused. Silence is never an approval.
func TestLiveApprovalExpires(t *testing.T) {
	ctx := context.Background()
	own := eerlive.OwnRuntime(t)
	c := eerlive.Client(t, nil)
	op, task := liveOp(t, "expiry")
	if _, err := c.Submit(ctx, eerlive.Submission(op, task, true, time.Now())); err != nil {
		t.Fatal(err)
	}
	defer end(t, c, op)
	from := time.Now()
	eerlive.Await(ctx, t, c, op, 30*time.Second, waiting)
	got := eerlive.Await(ctx, t, c, op, 2*time.Minute, ended)
	logOp(t, fmt.Sprintf("nobody decided for %s", time.Since(from).Round(time.Second)), got)
	if got.Outcome == "" || got.Outcome == "completed" || got.State == runtime.Cancelled {
		t.Errorf("ended as state %s outcome %q", got.State, got.Outcome)
	}
	if _, err := c.Decide(ctx, op, true); err == nil {
		t.Error("a late approval was accepted")
	} else {
		t.Logf("late approval: %v", err)
	}
	if calls := own.Connector.Calls(eer.ExecutionID(op)); len(calls) != 0 {
		t.Errorf("an execution nobody approved took steps: %+v", calls)
	}
}

// Human tasks, written: opened once however often it is asked for, claimed and completed or rejected
// by the person EER's configuration allows, each step in its history. The task decides nothing: the
// execution it belongs to still waits for its approval.
func TestLiveHumanTaskIsWorkedOn(t *testing.T) {
	ctx := context.Background()
	c := eerlive.Client(t, nil)
	person, actor := eerlive.Person(t)
	op, task := liveOp(t, "human")
	if _, err := c.Submit(ctx, eerlive.Submission(op, task, true, time.Now())); err != nil {
		t.Fatal(err)
	}
	defer end(t, c, op)
	eerlive.Await(ctx, t, c, op, 30*time.Second, waiting)
	for _, x := range []struct{ name, status, last string }{{"done", eer.TaskCompleted, "completed"}, {"refused", eer.TaskRejected, "rejected"}} {
		n := eer.NewHumanTask{TaskID: "task:" + op + "-" + x.name, OperationID: op, ActorID: actor, DueAt: time.Now().Add(10 * time.Minute).UTC().Truncate(time.Second),
			Payload: map[string]any{"question": "synthetic question of a live run"}}
		opened, created, err := c.CreateHumanTask(ctx, n)
		if err != nil || !created || opened.Status != eer.TaskOpen {
			t.Fatalf("%s: opened %+v created=%t %v", x.name, opened, created, err)
		}
		if again, created, err := c.CreateHumanTask(ctx, n); err != nil || created || again.TaskID != opened.TaskID {
			t.Fatalf("%s: asked for again %+v created=%t %v", x.name, again, created, err)
		}
		if got, err := person.ClaimHumanTask(ctx, n.TaskID, actor); err != nil || got.Status != eer.TaskClaimed {
			t.Fatalf("%s: claimed %+v %v", x.name, got, err)
		}
		finish := person.CompleteHumanTask
		if x.status == eer.TaskRejected {
			finish = person.RejectHumanTask
		}
		if got, err := finish(ctx, n.TaskID, actor, map[string]any{"answer": "synthetic answer"}); err != nil || got.Status != x.status {
			t.Fatalf("%s: finished %+v %v", x.name, got, err)
		}
		events, err := c.HumanTaskEvents(ctx, n.TaskID)
		if err != nil || len(events) < 3 {
			t.Fatalf("%s: history %+v %v", x.name, events, err)
		}
		kinds := make([]string, 0, len(events))
		for _, e := range events {
			kinds = append(kinds, e.EventType)
		}
		t.Logf("human task %s: %v", x.name, kinds)
	}
	if got, err := c.Lookup(ctx, op); err != nil || got.State != runtime.WaitingApproval {
		t.Fatalf("the human tasks moved the execution: %+v %v", got, err)
	}
}
