// Package taskclerk moves on the tasks that wait for the system and for nobody else (brant-worker
// -tasks). TSK decides everything about a task; this package only sends the commands SM-TSK-TASK leaves
// to a system actor when they are due.
//
// In each pass over a company it looks at every manual task and
//
//   - takes a new one (created or scoping) to running;
//   - asks TRD's GoalReadiness, once each time a task has come to running, whether its goal is already
//     reached, and starts its verification if so: the event that starts it otherwise (TSK's consumer of
//     TRD's events) may have passed before the task ran, or while it was paused;
//   - verifies the goal of a verifying one;
//   - finishes a stop (a take-over, a hand-back, a cancellation). TSK first reconciles the task's open
//     actions with the contexts they were sent to and leaves the task stopping while a result is unknown.
//
// An AI task is its agent runner's, which does all this for it. The clerk takes only its verification and
// its stop, and only once nothing changed the task for AgentIdle, so that a company without a runner, or
// with one of other agents, does not leave them hanging. No command gives a runner an external runtime
// (execution.Runner.Runtime) today; one that does has to keep the clerk from finishing the stop of an AI
// task before that runtime has ended its operation.
//
// Several clerks, or a clerk and a runner, may serve one company: each command names the version of the
// task it was decided on, so the second to come is told what the first did or that the task has moved
// (VERSION_CONFLICT), and changes nothing.
//
// The clerk never changes a goal, its assertions or a budget, and a quote root's control only through
// task.finish_stop. Log records name tasks and commands by their IDs, never a business text.
package taskclerk

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Actor is the system actor the clerk acts as. brant-admin tasks grants it exactly Permissions.
const Actor = "system:tsk.clerk"

// Permissions are the clerk's: the four commands it sends, and what they do and read in its name.
// goal.verify reads TRD's records of the goal; task.finish_stop reconciles an action with the context it
// was sent to and moves the quote root's control at TRD.
var Permissions = []string{
	tskapi.CommandScope, tskapi.CommandVerify, tskapi.CommandVerifyGoal, tskapi.CommandFinishStop, tskapi.PermissionRead,
	"evd.read", "inq.read", "sup.read", "cst.read", "trd.read",
	trdapi.CommandEnterManualControl, trdapi.CommandHandoffControl,
}

const (
	// AgentIdle is how long nothing changed a verifying or stopping AI task before the clerk takes it. An
	// agent runner comes back to its tasks every few seconds; what holds it up longest is the model call
	// under way when the task was stopped, 2 minutes at most by default (brant-worker -model-timeout).
	AgentIdle = 2 * time.Minute
	// retryAfter is how long a task whose command was refused is left alone: the reason, such as an
	// action whose result is unknown, seldom goes away in seconds, and every refusal is audited.
	retryAfter = time.Minute
)

// Tasks is what the clerk needs of TSK.
type Tasks interface {
	tskapi.ClerkQueries
	ScopeTask(ctx context.Context, cmd tskapi.ScopeTask) (tskapi.TaskReceipt, error)
	VerifyTask(ctx context.Context, cmd tskapi.VerifyTask) (tskapi.TaskReceipt, error)
	VerifyGoal(ctx context.Context, cmd tskapi.VerifyGoal) (tskapi.TaskReceipt, error)
	FinishStop(ctx context.Context, cmd tskapi.FinishStop) (tskapi.TaskReceipt, error)
}

// Clerk serves the companies Scopes. One goroutine uses it at a time.
type Clerk struct {
	Tasks  Tasks
	Goals  trdapi.GoalQueries
	Scopes []kernel.Scope
	Now    func() time.Time
	Logger *slog.Logger

	left map[kernel.Scope]map[string]leftAlone // by task ID
}

// leftAlone is a task the clerk has nothing more to do for at this version, until again when that is set.
type leftAlone struct {
	version int64
	again   time.Time
}

// Run passes over the companies every poll until ctx ends. The command under way then is finished.
func (c *Clerk) Run(ctx context.Context, poll time.Duration) error {
	for {
		if err := c.Pass(ctx); err != nil && ctx.Err() == nil {
			c.Logger.Error("task pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// Pass moves on every task that is due. A task or a company that fails does not stop the others.
func (c *Clerk) Pass(ctx context.Context) error {
	var errs []error
	for _, scope := range c.Scopes {
		if err := c.pass(ctx, scope); err != nil {
			errs = append(errs, fmt.Errorf("%s/%s: %w", scope.Tenant, scope.Company, err))
		}
	}
	return errors.Join(errs...)
}

func (c *Clerk) pass(stop context.Context, scope kernel.Scope) error {
	ctx, err := identity.WithPrincipal(context.WithoutCancel(stop), identity.Principal{Actor: kernel.ActorRef{Kind: kernel.ActorSystem, ID: Actor}, Scope: scope})
	if err != nil {
		return err
	}
	now := c.Now()
	before, left := c.left[scope], map[string]leftAlone{}
	var errs []error
	for after := ""; ; {
		page, err := c.Tasks.TasksForClerk(ctx, tskapi.ClerkQuery{AgentIdleSince: now.Add(-AgentIdle), After: after, Limit: kernel.MaxListPage})
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		for _, t := range page {
			if stop.Err() != nil {
				return errors.Join(append(errs, stop.Err())...)
			}
			if l, ok := before[t.TaskID]; ok && l.version == t.TaskVersion && (l.again.IsZero() || now.Before(l.again)) {
				left[t.TaskID] = l
				continue
			}
			command, err := c.move(ctx, t)
			log := c.Logger.With("tenant", scope.Tenant, "company", scope.Company, "task", t.TaskID, "task_version", t.TaskVersion, "command", command)
			rej, refused := kernel.AsRejection(err)
			switch {
			case err == nil && command == "":
				left[t.TaskID] = leftAlone{version: t.TaskVersion}
			case err == nil:
				log.Info("task moved on")
			case refused && rej.Code == kernel.CodeVersionConflict:
				// Another worker or a person was first; the next pass sees what became of the task.
			case refused:
				log.Warn("task not moved on", "error", err)
				left[t.TaskID] = leftAlone{version: t.TaskVersion, again: now.Add(retryAfter)}
			default:
				errs = append(errs, fmt.Errorf("task %s: %s: %w", t.TaskID, command, err))
			}
		}
		if len(page) < kernel.MaxListPage {
			break
		}
		after = page[len(page)-1].TaskID
	}
	if c.left == nil {
		c.left = map[kernel.Scope]map[string]leftAlone{}
	}
	c.left[scope] = left
	return errors.Join(errs...)
}

// move sends the command t's state asks for and returns its name, "" when there is nothing to do for the
// task at this version.
func (c *Clerk) move(ctx context.Context, t tskapi.ClerkTask) (command string, err error) {
	id, version := t.TaskID, t.TaskVersion
	switch t.Lifecycle {
	case tskapi.StateCreated, tskapi.StateScoping:
		const note = "started by the task clerk"
		if t.Lifecycle == tskapi.StateCreated {
			r, err := c.Tasks.ScopeTask(ctx, tskapi.ScopeTask{IdempotencyKey: key(id, tskapi.CommandScope, version), TaskID: id, ExpectedVersion: version, Note: note})
			if err != nil {
				return tskapi.CommandScope, err
			}
			version = r.RowVersion
		}
		_, err = c.Tasks.ScopeTask(ctx, tskapi.ScopeTask{IdempotencyKey: key(id, tskapi.CommandScope, version), TaskID: id, ExpectedVersion: version, Note: note})
		return tskapi.CommandScope, err
	case tskapi.StateRunning:
		reached, err := c.reached(ctx, t)
		if err != nil {
			return trdapi.QueryGoalReadiness, err
		}
		if !reached {
			return "", nil
		}
		_, err = c.Tasks.VerifyTask(ctx, tskapi.VerifyTask{IdempotencyKey: key(id, tskapi.CommandVerify, version), TaskID: id, ExpectedVersion: version})
		return tskapi.CommandVerify, err
	case tskapi.StateVerifying:
		_, err = c.Tasks.VerifyGoal(ctx, tskapi.VerifyGoal{IdempotencyKey: key(id, tskapi.CommandVerifyGoal, version), TaskID: id, ExpectedVersion: version})
		return tskapi.CommandVerifyGoal, err
	default: // stopping
		_, err = c.Tasks.FinishStop(ctx, tskapi.FinishStop{IdempotencyKey: key(id, tskapi.CommandFinishStop, version), TaskID: id, ExpectedVersion: version})
		return tskapi.CommandFinishStop, err
	}
}

// reached asks TRD whether t's goal is reached now. A task without a target quote, or whose quote does not
// exist yet, has not reached it.
func (c *Clerk) reached(ctx context.Context, t tskapi.ClerkTask) (bool, error) {
	if t.Target.QuoteID == "" {
		return false, nil
	}
	a, err := c.Goals.GoalReadiness(ctx, trdapi.GoalQuery{Goal: t.GoalCode, GoalVersion: t.GoalVersion, QuoteID: t.Target.QuoteID,
		CustomerID: t.Target.CustomerID, RfqID: t.Target.RfqID})
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeNotFound {
		return false, nil
	}
	return err == nil && a.Outcome == trdapi.AnswerSatisfied, err
}

// key is the idempotency key of command on the task at version, the same for every clerk.
func key(task, command string, version int64) string {
	sum := sha256.Sum256([]byte(task + "\x1f" + command + "\x1f" + strconv.FormatInt(version, 10)))
	return "tc." + hex.EncodeToString(sum[:20])
}
