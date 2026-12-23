package taskclerk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// fakeTSK lists its tasks and records what is sent for them; answer decides each command's error. What the
// commands do to a task is TSK's, and is tested on the composed contexts (internal/bootstrap).
type fakeTSK struct {
	tasks  []tskapi.ClerkTask
	sent   []string // "task command@version"
	keys   []string
	answer func(ctx context.Context, task, command string) error
}

func (f *fakeTSK) TasksForClerk(_ context.Context, q tskapi.ClerkQuery) ([]tskapi.ClerkTask, error) {
	var out []tskapi.ClerkTask
	for _, t := range f.tasks {
		if t.TaskID > q.After && len(out) < q.Limit {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeTSK) send(ctx context.Context, task, command, key string, version int64) (tskapi.TaskReceipt, error) {
	f.sent = append(f.sent, fmt.Sprintf("%s %s@%d", task, command, version))
	f.keys = append(f.keys, key)
	if f.answer != nil {
		if err := f.answer(ctx, task, command); err != nil {
			return tskapi.TaskReceipt{}, err
		}
	}
	return tskapi.TaskReceipt{Receipt: tskapi.Receipt{ObjectID: task, RowVersion: version + 1}}, nil
}

func (f *fakeTSK) ScopeTask(ctx context.Context, c tskapi.ScopeTask) (tskapi.TaskReceipt, error) {
	return f.send(ctx, c.TaskID, tskapi.CommandScope, c.IdempotencyKey, c.ExpectedVersion)
}

func (f *fakeTSK) VerifyTask(ctx context.Context, c tskapi.VerifyTask) (tskapi.TaskReceipt, error) {
	return f.send(ctx, c.TaskID, tskapi.CommandVerify, c.IdempotencyKey, c.ExpectedVersion)
}

func (f *fakeTSK) VerifyGoal(ctx context.Context, c tskapi.VerifyGoal) (tskapi.TaskReceipt, error) {
	return f.send(ctx, c.TaskID, tskapi.CommandVerifyGoal, c.IdempotencyKey, c.ExpectedVersion)
}

func (f *fakeTSK) FinishStop(ctx context.Context, c tskapi.FinishStop) (tskapi.TaskReceipt, error) {
	return f.send(ctx, c.TaskID, tskapi.CommandFinishStop, c.IdempotencyKey, c.ExpectedVersion)
}

// fakeGoals answers outcome for every goal and counts the questions.
type fakeGoals struct {
	outcome string
	asked   int
}

func (g *fakeGoals) GoalReadiness(context.Context, trdapi.GoalQuery) (trdapi.GoalAssessment, error) {
	g.asked++
	return trdapi.GoalAssessment{Outcome: g.outcome}, nil
}

func newClerk(f *fakeTSK, g *fakeGoals, now *time.Time) (*Clerk, *bytes.Buffer) {
	logs := &bytes.Buffer{}
	return &Clerk{Tasks: f, Goals: g, Scopes: []kernel.Scope{{Tenant: "t", Company: "c"}}, Now: func() time.Time { return *now },
		Logger: slog.New(slog.NewTextHandler(logs, nil))}, logs
}

func task(id, state string, version int64) tskapi.ClerkTask {
	return tskapi.ClerkTask{TaskID: id, GoalCode: tskapi.GoalQuoteReady, GoalVersion: 1, Lifecycle: state, ControlMode: tskapi.ModeManual, TaskVersion: version,
		Target: tskapi.Target{QuoteID: "quote.1"}}
}

// Each state asks for its own command, a new task for two; a running task that has not reached its goal is
// asked about once per version, and every clerk sends a command of a version under one key.
func TestAPassSendsWhatEachStateAsksFor(t *testing.T) {
	now := time.Now()
	f := &fakeTSK{tasks: []tskapi.ClerkTask{task("a", tskapi.StateCreated, 1), task("b", tskapi.StateScoping, 2), task("c", tskapi.StateRunning, 3),
		task("d", tskapi.StateVerifying, 4), task("e", tskapi.StateStopping, 5)}}
	g := &fakeGoals{outcome: trdapi.AnswerUnknown}
	c, _ := newClerk(f, g, &now)
	for range 2 {
		if err := c.Pass(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"a task.scope@1", "a task.scope@2", "b task.scope@2", "d goal.verify@4", "e task.finish_stop@5"}
	if !slices.Equal(f.sent, append(slices.Clone(want), want...)) || g.asked != 1 {
		t.Fatalf("sent %v, asked %d times", f.sent, g.asked)
	}
	if n := len(want); !slices.Equal(f.keys[:n], f.keys[n:]) || len(slices.Compact(slices.Sorted(slices.Values(f.keys)))) != n || !kernel.ValidIdentifier(f.keys[0]) {
		t.Fatalf("keys %v", f.keys)
	}
	g.outcome, f.sent, f.tasks = trdapi.AnswerSatisfied, nil, []tskapi.ClerkTask{task("c", tskapi.StateRunning, 6)}
	if err := c.Pass(context.Background()); err != nil || !slices.Equal(f.sent, []string{"c task.verify@6"}) {
		t.Fatalf("a task running again at another version: %v %v", f.sent, err)
	}
}

// A pass goes through every page. A refused task is said in the log and left alone for a minute, one that
// another worker moved first is neither; a failure is returned with its task and tried again at once.
// None of them stops the others.
func TestAPassGoesThroughEveryTask(t *testing.T) {
	now := time.Now()
	f := &fakeTSK{answer: func(_ context.Context, task, _ string) error {
		switch task {
		case "t0001":
			return tskapi.Reject(tskapi.CodeExternalResultUnknown, "/args/task_id", "open action")
		case "t0002":
			return kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
		case "t0003":
			return errors.New("connection reset")
		}
		return nil
	}}
	const n = 2*kernel.MaxListPage + 5
	for i := range n {
		f.tasks = append(f.tasks, task(fmt.Sprintf("t%04d", i), tskapi.StateStopping, 7))
	}
	c, logs := newClerk(f, &fakeGoals{}, &now)
	sent := func() (int, error) {
		f.sent = nil
		err := c.Pass(context.Background())
		return len(f.sent), err
	}
	if k, err := sent(); k != n || err == nil || !strings.Contains(err.Error(), "t/c: task t0003: task.finish_stop: connection reset") {
		t.Fatalf("%d of %d tasks, %v", k, n, err)
	}
	if said := logs.String(); strings.Count(said, "level=WARN") != 1 || !strings.Contains(said, "task=t0001") || strings.Contains(said, "t0002") {
		t.Fatalf("the log:\n%s", said)
	}
	if k, _ := sent(); k != n-1 || slices.ContainsFunc(f.sent, func(s string) bool { return strings.HasPrefix(s, "t0001 ") }) {
		t.Fatalf("within the minute: %d of %d tasks", k, n)
	}
	now = now.Add(retryAfter)
	if k, _ := sent(); k != n {
		t.Fatalf("after the minute: %d of %d tasks", k, n)
	}
}

// Told to stop, the clerk finishes the command under way and begins no other.
func TestAStopLetsTheCommandUnderWayFinish(t *testing.T) {
	now := time.Now()
	ctx, stop := context.WithCancel(context.Background())
	f := &fakeTSK{tasks: []tskapi.ClerkTask{task("a", tskapi.StateVerifying, 1), task("b", tskapi.StateVerifying, 1)}}
	f.answer = func(ctx context.Context, _, _ string) error {
		stop()
		return ctx.Err()
	}
	c, logs := newClerk(f, &fakeGoals{}, &now)
	if err := c.Run(ctx, time.Hour); !errors.Is(err, context.Canceled) || !slices.Equal(f.sent, []string{"a goal.verify@1"}) {
		t.Fatalf("%v, sent %v", err, f.sent)
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("the log:\n%s", logs)
	}
}
