//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/transport/taskclerk"
)

// The task clerk (brant-worker -tasks, internal/transport/taskclerk) on PostgreSQL 16 against the composed
// contexts, with exactly the permissions brant-admin tasks gives its system actor. SM-TSK-TASK's system
// moves of a manual task had no sender: created → scoping → running, verifying → completed | waiting_*,
// stopping → paused | cancelled.

var clerkActor = kernel.ActorRef{Kind: kernel.ActorSystem, ID: taskclerk.Actor}

// testClerk is a clerk of company.A whose clock runs ahead of the real one by ahead.
type testClerk struct {
	*taskclerk.Clerk
	ahead time.Duration
	logs  bytes.Buffer
}

func (w *world) taskClerk() *testClerk {
	w.t.Helper()
	_, err := w.platform.ProvisionTaskClerkFor(context.Background(), w.tenant, "company.A")
	w.must(err)
	c := &testClerk{}
	c.Clerk, err = w.c.TaskClerk(w.tenant+"/company.A", slog.New(slog.NewTextHandler(&c.logs, nil)))
	w.must(err)
	c.Now = func() time.Time { return time.Now().Add(c.ahead) }
	return c
}

func (w *world) pass(c *testClerk) {
	w.t.Helper()
	w.must(c.Pass(context.Background()))
}

// trail lists the outcomes of command by actor in the audit trail of company's schema, in order.
func (w *world) trail(company, schema, command, actor string) []string {
	w.t.Helper()
	var out []string
	w.must(w.query(company, `SELECT outcome FROM `+schema+`.audit_event WHERE command = '`+command+`' AND actor_id = '`+actor+`' ORDER BY seq`,
		func(rows pgx.Rows) error {
			var o string
			err := rows.Scan(&o)
			out = append(out, o)
			return err
		}))
	return out
}

// A manual task starts and completes by itself. One created while its quote is a draft is taken to
// running and TRD is asked once whether its goal is reached; TRD's event then starts its verification and
// the clerk completes it. One created after the quote became active, whose event has passed, is
// verified as soon as it runs. One without a quote runs and stays. A verification that fails leaves what
// is missing on the task. The order_active task completes when the order is active.
func TestTheTaskClerkStartsAndCompletesManualTasks(t *testing.T) {
	w := newProgressWorld(t)
	subs := w.c.TSK.Subscriptions()
	ev := newOrderEvents(t, subs...)
	if _, err := w.platform.ProvisionInbox(context.Background(), w.scope("company.A"), subs); err != nil {
		t.Fatal(err)
	}
	create := func(id, goal, quote string) {
		t.Helper()
		w.task(w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: id, GoalCode: goal, ControlMode: tskapi.ModeManual,
			Target: tskapi.Target{RfqID: "rfq.1", QuoteID: quote, CustomerID: "customer.1"}}))
	}
	_, d := w.approved("quote.1")
	create("task.before", tskapi.GoalQuoteReady, "quote.1")
	create("task.order", tskapi.GoalOrderActive, "quote.1")
	create("task.none", tskapi.GoalQuoteReady, "")
	create("task.later", tskapi.GoalQuoteReady, "quote.not.there.yet")
	all := []string{"task.before", "task.order", "task.none", "task.later"}

	c := w.taskClerk()
	w.pass(c)
	if got := w.states(all...); !slices.Equal(got, []string{"task.before=running", "task.order=running", "task.none=running", "task.later=running"}) {
		t.Fatalf("after the first pass: %v", got)
	}
	for _, h := range w.taskView("task.before").History[1:] {
		if h.Command != tskapi.CommandScope || h.Actor != clerkActor || h.Reason != "started by the task clerk" {
			t.Fatalf("started by %+v", h)
		}
	}
	for range 3 {
		w.pass(c)
	}
	asked := func(outcome string) int {
		return len(slices.DeleteFunc(w.trail("company.A", "brant_trd", trdapi.QueryGoalReadiness, taskclerk.Actor), func(o string) bool { return o != outcome }))
	}
	if n, missing := asked("read"), asked("rejected"); n != 2 || missing != 1 {
		t.Fatalf("four passes asked TRD %d times about quote.1 and %d times about a quote that does not exist, want 2 and 1", n, missing)
	}

	// TRD's event starts the verification, the clerk does it.
	a, err := w.c.TRD.Activate(w.author, w.activateCmd("quote.1", d.RowVersion, 1, "approval.quote.1"))
	w.must(err)
	w.relayTRD(ev)
	create("task.after", tskapi.GoalQuoteReady, "quote.1")
	w.pass(c)
	if got := w.states("task.before", "task.after", "task.order"); !slices.Equal(got, []string{"task.before=completed", "task.after=running", "task.order=running"}) {
		t.Fatalf("after the activation: %v", got)
	}
	if v := w.taskView("task.before"); v.CompletionActor != tskapi.CompletionManual || w.last("task.before").Actor != clerkActor {
		t.Fatalf("%+v", v)
	}
	w.pass(c)
	w.pass(c)
	if got := w.states("task.after"); !slices.Equal(got, []string{"task.after=completed"}) {
		t.Fatalf("the task whose event had passed: %v", got)
	}

	// PL-06: the order becomes active.
	_, err = w.c.TRD.RecordResponse(w.author, w.full("response.quote.1", "quote.1", 1, a.BusinessHash))
	w.must(err)
	acc, err := w.c.TRD.VerifyResponse(w.reviewer, w.verification("response.quote.1", "acceptance.quote.1", 1, a.BusinessHash))
	w.must(err)
	// A verification before there is an order leaves what is missing on the task.
	create("task.early", tskapi.GoalOrderActive, "quote.1")
	w.pass(c)
	v := w.taskView("task.early")
	w.task(w.c.TSK.VerifyTask(w.sys, tskapi.VerifyTask{IdempotencyKey: w.key(), TaskID: "task.early", ExpectedVersion: v.TaskVersion}))
	w.pass(c)
	if v = w.taskView("task.early"); v.Lifecycle != tskapi.StateWaitingInput || v.Wait == nil || !slices.Contains(v.Wait.Items, trdapi.AssertionOrder) ||
		v.Wait.ResponsibleID != "clerk.1" {
		t.Fatalf("a failed verification: %+v %+v", v, v.Wait)
	}
	o, err := w.c.TRD.PrepareOrder(w.author, w.prepareCmd("order.quote.1", acc))
	w.must(err)
	od := w.reviewed(o, "order.review.1")
	_, err = w.c.TRD.ActivateOrder(w.author, w.activateOrderCmd(o.ObjectID, od.RowVersion, "order.review.1"))
	w.must(err)
	w.relayTRD(ev)
	w.pass(c)
	if got := w.states("task.order", "task.early", "task.none", "task.later"); !slices.Equal(got, []string{"task.order=completed", "task.early=completed",
		"task.none=running", "task.later=running"}) {
		t.Fatalf("after the order's activation: %v", got)
	}
	if strings.Contains(c.logs.String(), "level=WARN") {
		t.Fatalf("the clerk was refused:\n%s", c.logs.String())
	}
}

// Q01.industry of an apparel quote reads CAT, POL, INQ and CST as the verifying actor: the clerk's
// permissions are enough for it to complete.
func TestTheTaskClerkCompletesAnApparelTask(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	w.apparelActive("quote.g1")
	w.task(w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: "task.g1", GoalCode: tskapi.GoalQuoteReady, ControlMode: tskapi.ModeManual,
		Target: tskapi.Target{QuoteID: "quote.g1", RfqID: "rfq.apparel", CustomerID: "customer.1"}}))
	c := w.taskClerk()
	for range 3 {
		w.pass(c)
	}
	v, _ := w.lastVerification("task.g1")
	if v.Lifecycle != tskapi.StateCompleted || v.Actor != clerkActor || len(v.Unmet) != 0 {
		t.Fatalf("%+v", v)
	}
}

// A stop finishes by itself (SM-TSK-TASK task.finish_stop): a cancelled manual task at the next pass; the
// stop of an AI task, which is its agent runner's, only once nothing changed the task for AgentIdle, its
// open action reconciled first and the root put under manual control at TRD; the hand-back of the task,
// manual until then, at the next pass. An AI task that waits to be verified is taken in the same way.
// New and running AI tasks are never the clerk's.
func TestTheTaskClerkFinishesStops(t *testing.T) {
	w := newTakeoverWorld(t)
	w.activated("quote.1")
	w.drafted("quote.2")
	c := w.taskClerk()
	state := func(id string) tskapi.TaskView {
		t.Helper()
		v, err := w.c.TSK.GetTask(w.clerk, id)
		w.must(err)
		return v
	}

	r := w.task(w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: "task.cancel", GoalCode: tskapi.GoalQuoteReady,
		ControlMode: tskapi.ModeManual}))
	w.task(w.c.TSK.CancelTask(w.clerk, tskapi.CancelTask{IdempotencyKey: w.key(), TaskID: "task.cancel", ExpectedVersion: r.RowVersion, Reason: "客户撤回"}))
	w.task(w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: "ai.new", GoalCode: tskapi.GoalQuoteReady, ControlMode: tskapi.ModeAI,
		AgentID: "agent.1"}))
	w.running("ai.running", tskapi.GoalQuoteReady, tskapi.ModeAI, "quote.1")
	w.toVerifying("ai.verifying", w.running("ai.verifying", tskapi.GoalQuoteReady, tskapi.ModeAI, "quote.1").RowVersion)
	r = w.bound("ai.taken", "quote.2")
	_, claim := w.claimed("ai.taken")
	open := w.record(w.agent, "ai.taken", "intent.1", claim.ControlEpoch, trdapi.UpdateMetadata{QuoteID: "quote.2", ExpectedVersion: 1, Labels: []string{"ai-step"}})
	r = w.task(w.c.TSK.TakeControl(w.clerk, tskapi.TakeControl{IdempotencyKey: w.key(), TaskID: "ai.taken", ExpectedVersion: r.RowVersion, Reason: "人工接管"}))

	w.pass(c)
	if v := state("task.cancel"); v.Lifecycle != tskapi.StateCancelled || v.History[len(v.History)-1].Actor != clerkActor {
		t.Fatalf("the cancelled task: %+v", v)
	}
	if v := state("ai.taken"); v.TaskVersion != r.RowVersion || state("ai.verifying").Lifecycle != tskapi.StateVerifying {
		t.Fatalf("the clerk took a task from its runner at once: %+v", v)
	}
	c.ahead = taskclerk.AgentIdle + time.Second
	w.pass(c)
	v := state("ai.taken")
	if v.Lifecycle != tskapi.StatePaused || v.ControlMode != tskapi.ModeManual || v.ControlEpoch != 3 || w.getQuote("quote.2").Control.State != trdapi.ControlManual {
		t.Fatalf("the take-over: %+v, TRD %+v", v, w.getQuote("quote.2").Control)
	}
	if a := w.action(open.ObjectID); a.State != tskapi.ActionNotCommitted || a.Log[len(a.Log)-1].Actor != clerkActor {
		t.Fatalf("the open action: %+v", a)
	}
	if got := state("ai.verifying"); got.Lifecycle != tskapi.StateCompleted || got.CompletionActor != tskapi.CompletionAIWithRequiredReview {
		t.Fatalf("the idle verification: %+v", got)
	}
	if state("ai.new").Lifecycle != tskapi.StateCreated || state("ai.running").Lifecycle != tskapi.StateRunning {
		t.Fatal("the clerk moved an AI task that is not verifying or stopping")
	}

	c.ahead = 0
	w.task(w.c.TSK.Handoff(w.clerk, tskapi.Handoff{IdempotencyKey: w.key(), TaskID: "ai.taken", ExpectedVersion: v.TaskVersion, Reason: "交还代理"}))
	w.pass(c)
	if v = state("ai.taken"); v.Lifecycle != tskapi.StatePaused || v.ControlMode != tskapi.ModeAI || w.getQuote("quote.2").Control.State != trdapi.ControlBound {
		t.Fatalf("the hand-back: %+v, TRD %+v", v, w.getQuote("quote.2").Control)
	}
}

// A stop whose open action no one can answer for stays: TSK refuses it (EXTERNAL_RESULT_UNKNOWN), the clerk
// says so in its log and leaves the task alone for a minute, so it does not fill the audit trail; then
// it tries again. Without its grant the clerk moves nothing and says why.
func TestTheTaskClerkWaitsForAnUnknownResult(t *testing.T) {
	w := newTakeoverWorld(t)
	w.drafted("quote.1")
	c := w.taskClerk()
	refusals := func() int {
		return len(slices.DeleteFunc(w.trail("company.A", "brant_tsk", tskapi.CommandFinishStop, taskclerk.Actor), func(o string) bool { return o != "rejected" }))
	}
	// An actor that may do everything but read TRD cannot learn what became of the action.
	provision := func(permissions []string) {
		w.provision(grantOf(w.trdWorld, taskclerk.Actor, kernel.ActorSystem, "company", permissions...))
	}
	provision(slices.DeleteFunc(slices.Clone(taskclerk.Permissions), func(p string) bool { return p == "trd.read" }))
	r := w.bound("task.1", "quote.1")
	_, claim := w.claimed("task.1")
	w.record(w.agent, "task.1", "intent.1", claim.ControlEpoch, trdapi.UpdateMetadata{QuoteID: "quote.1", ExpectedVersion: 1, Labels: []string{"ai-step"}})
	r = w.task(w.c.TSK.TakeControl(w.clerk, tskapi.TakeControl{IdempotencyKey: w.key(), TaskID: "task.1", ExpectedVersion: r.RowVersion, Reason: "人工接管"}))

	c.ahead = taskclerk.AgentIdle + time.Second
	w.pass(c)
	w.pass(c)
	if v, err := w.c.TSK.GetTask(w.clerk, "task.1"); err != nil || v.TaskVersion != r.RowVersion || refusals() != 1 {
		t.Fatalf("%+v %v, %d refusals", v, err, refusals())
	}
	if logs := c.logs.String(); !strings.Contains(logs, "task not moved on") || !strings.Contains(logs, tskapi.CodeExternalResultUnknown) {
		t.Fatalf("the clerk's log:\n%s", logs)
	}
	provision(taskclerk.Permissions)
	c.ahead += 61 * time.Second
	w.pass(c)
	if v, err := w.c.TSK.GetTask(w.clerk, "task.1"); err != nil || v.Lifecycle != tskapi.StatePaused || v.ControlMode != tskapi.ModeManual {
		t.Fatalf("%+v %v", v, err)
	}

	provision(nil)
	if err := c.Pass(context.Background()); err == nil || !strings.Contains(err.Error(), kernel.CodePermissionDenied) || !strings.Contains(err.Error(), w.tenant+"/company.A") {
		t.Fatalf("a clerk without a grant: %v", err)
	}
}

// Two clerks on the same tasks do each move once: every task ends completed after exactly the five
// versions of its way, and neither clerk fails. A task of another company is not theirs.
func TestTwoTaskClerksMoveATaskOnce(t *testing.T) {
	w := newProgressWorld(t)
	w.activated("quote.1")
	other := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "clerk.b"},
		Permissions: tskPermissions, DataScope: "company"})
	w.task(w.c.TSK.CreateTask(other, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: "task.b", GoalCode: tskapi.GoalQuoteReady, ControlMode: tskapi.ModeManual}))
	var ids []string
	for i := range 8 {
		id := "task." + string(rune('1'+i))
		ids = append(ids, id)
		w.task(w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: id, GoalCode: tskapi.GoalQuoteReady, ControlMode: tskapi.ModeManual,
			Target: tskapi.Target{RfqID: "rfq.1", QuoteID: "quote.1", CustomerID: "customer.1"}}))
	}
	clerks := []*testClerk{w.taskClerk(), w.taskClerk()}
	errs := make(chan error, 2)
	var both sync.WaitGroup
	for _, c := range clerks {
		both.Go(func() {
			for range 6 {
				if err := c.Pass(context.Background()); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	both.Wait()
	close(errs)
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if v := w.taskView(id); v.Lifecycle != tskapi.StateCompleted || v.TaskVersion != 5 || len(v.History) != 5 {
			t.Errorf("%s: %s at version %d after %d moves", id, v.Lifecycle, v.TaskVersion, len(v.History))
		}
	}
	for _, c := range clerks {
		if strings.Contains(c.logs.String(), "level=WARN") {
			t.Errorf("a clerk was refused:\n%s", c.logs.String())
		}
	}
	if v, err := w.c.TSK.GetTask(other, "task.b"); err != nil || v.Lifecycle != tskapi.StateCreated {
		t.Fatalf("the other company's task: %+v %v", v, err)
	}
}

// As an operator runs it: brant-admin tasks provisions the clerk's actor, brant-worker -tasks moves a task
// and ends well on SIGTERM; a scope it cannot read or a poll of nothing stops it before it begins.
func TestTheTaskClerkServesAsAProcess(t *testing.T) {
	w := newProgressWorld(t)
	w.activated("quote.1")
	dir := t.TempDir()
	for _, name := range []string{"brant-admin", "brant-worker"} {
		if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, name), "go.idp.xyz/idp-brant/cmd/"+name).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
	}
	out, err := exec.Command(filepath.Join(dir, "brant-admin"), "tasks", "-tenant", w.tenant, "-company", "company.A").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "DONE tasks "+w.tenant+"/company.A, authority epoch ") {
		t.Fatalf("brant-admin tasks: %v\n%s", err, out)
	}
	for _, wrong := range [][]string{{"-tasks"}, {"-tasks", "-task-scope", w.tenant + "/company.A", "-task-poll", "0s"}} {
		if out, err = exec.Command(filepath.Join(dir, "brant-worker"), wrong...).CombinedOutput(); err == nil {
			t.Fatalf("brant-worker %v ran:\n%s", wrong, out)
		}
	}
	w.task(w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: "task.1", GoalCode: tskapi.GoalQuoteReady, ControlMode: tskapi.ModeManual,
		Target: tskapi.Target{RfqID: "rfq.1", QuoteID: "quote.1", CustomerID: "customer.1"}}))
	var logs bytes.Buffer
	worker := exec.Command(filepath.Join(dir, "brant-worker"), "-tasks", "-task-scope", w.tenant+"/company.A", "-task-poll", "100ms")
	worker.Stdout, worker.Stderr = &logs, &logs
	w.must(worker.Start())
	ended := make(chan error, 1)
	go func() { ended <- worker.Wait() }()
	defer func() { _ = worker.Process.Kill() }()
	for deadline := time.Now().Add(30 * time.Second); w.taskView("task.1").Lifecycle != tskapi.StateCompleted; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = worker.Process.Kill()
			t.Fatalf("the task is %s after 30 s: %v\n%s", w.taskView("task.1").Lifecycle, <-ended, logs.String())
		}
	}
	w.must(worker.Process.Signal(syscall.SIGTERM))
	select {
	case err = <-ended:
	case <-time.After(30 * time.Second):
		err = errors.New("SIGTERM does not end the worker")
	}
	if said := logs.String(); err != nil || !strings.Contains(said, "msg=stopped") || !strings.Contains(said, "command=goal.verify") {
		t.Fatalf("%v\n%s", err, said)
	}
}
