package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-bento-go/application"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/codes"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/gateway"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	"go.idp.xyz/idp-brant/internal/ai/runtime"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// RunnerActor is the system actor the agent runner moves tasks with (task.scope, task.pause,
// task.wait, task.resume, task.verify, goal.verify, task.bind_object): system:ai.runner,
// provisioned like the inbox actors (bootstrap ProvisionAgentRunner, brant-admin agent).
const RunnerActor = "system:ai.runner"

// RunnerPermissions are the permissions of RunnerActor: the system rows of SM-TSK-TASK the runner
// takes, the reads they need (goal.verify reads TRD's GoalReadiness, task.bind_object TRD's quote)
// and TRD's bind.
//
// task.finish_stop completes the stop barrier of a stopping task: TSK reconciles its open actions as
// the caller, so the actor reads every context a task step writes, and it moves the root's control
// at TRD (enter_manual on a take-over, handoff on a hand-back) as the system.
var RunnerPermissions = []string{
	tskapi.CommandScope, tskapi.CommandPause, tskapi.CommandWait, tskapi.CommandResume, tskapi.CommandVerify, tskapi.CommandVerifyGoal,
	tskapi.CommandBindObject, tskapi.CommandFinishStop, tskapi.PermissionRead,
	"evd.read", "inq.read", "sup.read", "cst.read", "trd.read",
	trdapi.CommandBindControl, trdapi.CommandEnterManualControl, trdapi.CommandHandoffControl,
}

// ArrivalApprovalGrant is the kind of what a task waiting for an AI approval grant awaits (task.wait
// approval) and of the arrival its resume records: the approval grant a person issued for the
// agent's proposed call (AI-INV-002).
const ArrivalApprovalGrant = "ai_approval_grant"

// ArrivalProposalDeclined is the kind of what takes a task out of the same wait when a person declined
// the request instead: the declined proposal. The runner then pauses the task for its owner
// (pauseDeclined).
const ArrivalProposalDeclined = "ai_proposal_declined"

// RunnerTasks is what the runner needs of TSK.
type RunnerTasks interface {
	Tasks
	tskapi.Commands
}

// Sources reads a task's EVD source as the agent (EVD re-checks the agent's access now, CT16): the
// source an evd_source task names, or the source a committed source.register of an evd_file task
// registered from the task's file.
type Sources interface {
	GetSource(ctx context.Context, sourceID string) (evdapi.SourceView, error)
}

// Runner is the agent runner (baseline 17.4: a single controlled execution flow; brant-worker
// -agent). For each scope and AI agent it serves, it works on the tasks the agent holds delegations
// for, one turn per task and pass:
//
//   - a new task of its agent (created or scoping, control mode ai) with an active delegation is
//     taken over (start: task.scope to scoping and to running) and goes on as a running one; without
//     one it stays as it is, since a person may still be about to grant it;
//   - a running task in control mode ai whose agent it serves: the ExecutionBundle is checked
//     (EXECUTION_BUNDLE_INCOMPATIBLE: paused, CT14), every open action reconciled first (恢复前核查已有副作用),
//     then the model is asked — with the tools the task's delegations allow and the task's facts —
//     and each tool call runs through the gateway and the Executor; budget and retries are
//     reserved in brant_ai before every model and tool call (AI-INV-003: BUDGET_EXHAUSTED pauses
//     the task; an unavailable model or tool is retried within max_retries, then the task pauses,
//     BC-AT26). A call needing an approval grant without one makes the task wait for approval; a
//     quote root the task's draft created is bound to the task; when the model answers without a
//     tool call the task goes to verification (task.verify, goal.verify), never to completed on the
//     model's word (AI-INV-004);
//   - a task waiting for an approval grant of this runner's proposal resumes once a person issued
//     the grant;
//   - a verifying task is verified (goal.verify);
//   - a stopping task of its agent (a take-over, a hand-back, a cancellation) has its stop barrier
//     completed: open actions reconciled, then task.finish_stop;
//   - a running task without an active delegation is paused for its owner (AN04);
//   - any task the agent sees: a model call an earlier runner reserved for it and never settled is
//     recorded as interrupted once it can no longer be in flight (settleInterrupted).
//
// A task that starts from an uploaded file (source kind evd_file, S4 G2) is told its file; once a
// committed source.register of the task registered that file's extract, the facts name the source
// and carry its bounded text as they do for an evd_source task. When that happens inside a turn the
// runner rebuilds the facts and the model goes on from them (a turn is a replan over what happened,
// decision E-6), so the model reads the inquiry in the call after it registered it.
//
// With an external runtime (Runtime, e.g. EER; WBS S4-05), the stop barrier of a task also waits
// until the runtime's operation of the task (runtime.OperationOf) has ended: the runner asks the
// runtime to cancel it and finishes the stop only once the runtime shows it ended or never had it
// (runtime.Barrier; IG-10).
//
// Told to stop (the context of Run, Pass or Turn ends: brant-worker's SIGTERM), the runner begins
// no new turn, and the turn under way finishes the write in flight and starts no new one: it ends at
// its next stop point (halt) — before a model call, a tool call, the send of an approved request, a
// TSK command or a reconciliation — and a model call under way is cut. What the turn did is read and
// recorded first: its commands, reads, ledger settlements and trace run under a context the stop does
// not cancel (for up to stopGrace). The next turn replans from the records, as after a crash.
type Runner struct {
	Executor Executor
	Tasks    RunnerTasks
	Gateway  gateway.Gateway
	DB       *bentopg.DB // brant_ai: delegations and approval grants
	Evidence executionevidence.Ledger
	Model    model.Port
	Bundle   executionevidence.Bundle
	Prompt   string    // the system prompt template; its SHA-256 is the bundle's
	Accepts  []string  // SHA-256s of earlier bundles this runtime still runs (baseline 17.3)
	Sources  Sources   // optional: the text of the task's source, or of its file's registered extract, goes into the facts
	Trace    *TraceDir // optional, off by default: the local diagnostic trace of every turn (trace.go)
	Scopes   []kernel.Scope
	Agents   []string     // AI actor IDs the runner acts as
	MaxSteps int          // model turns per task and pass (default 8)
	Runtime  runtime.Port // optional external runtime (EER) holding operations of the tasks; nil: none (S4)
	// Rfqs reads the RFQ a task targets, as the task's agent, so the runner never acts for a task
	// whose bundle is of another document profile than its inquiry (checkProfile); nil: not compared.
	Rfqs Inquiries
	// Profiles are the industry task profiles the runner serves beside its own, each under a bundle
	// of its own (industry.go; WBS S7-04). Empty: only Bundle is served, as before.
	Profiles []Profile
	// ModelTimeout is the longest one model call of this runner may take: the model port's own
	// timeout (brant-worker -model-timeout). With it the runner states, on every model call it
	// reserves, until when it may still settle the call itself (settleWithin), which is what lets
	// any runner's later turn tell a reserved call that can no longer be in flight from one that
	// is. Zero: its reservations carry no deadline, and it takes no call without one for
	// interrupted.
	ModelTimeout time.Duration
	Clock        application.Clock
	Logger       *slog.Logger
	ref          executionevidence.Ref
	defaults     executionevidence.Limits
	own          served          // the runner's own task profile
	profiles     []served        // the industry task profiles, in the order of Profiles
	recorded     map[string]bool // industry bundles recorded, by scope and bundle ID
	mu           sync.Mutex
	ended        map[string]bool
	saidAt       time.Time // when it last said which bundles it serves (sayServed)
	initialized  bool
}

// TurnResult reports what one turn did to a task.
type TurnResult struct {
	TaskID     string
	Lifecycle  string // after the turn
	ModelCalls int
	ToolCalls  int
	Receipts   []Receipt
	Refusals   []string // "<tool> <code>" for calls the gateway or a context refused
	Paused     string   // the pause cause when the turn paused the task
	Waiting    string   // the wait when the turn made the task wait
	Verified   bool     // goal.verify ran
	Stopped    bool     // task.finish_stop completed the stop barrier
	Skipped    string   // why nothing was done, or why the turn stopped short
}

// interruptedMargin is what a runner allows, beyond the timeout of its model call and the grace of
// a stop, before a call of its own that is still reserved may be taken for interrupted: a minute.
// It has to cover two things — how far the clock of the worker that looks may be ahead of the clock
// of the worker that reserved (hosts that keep time by NTP differ by far less), and how long the
// settlement itself may wait on the database. A worker held up for longer, or a clock further off,
// has its call taken while it is in flight (settledLate).
const interruptedMargin = time.Minute

// MaxModelTimeout is the longest model timeout a runner may have: the deadline it states with each
// model call (settleWithin) must lie within executionevidence.MaxSettleWithin of the reservation, or
// the ledger refuses the reservation. A day less the stop's grace and the margin: 23h58m50s. Init
// refuses a longer one (brant-worker -model-timeout), so the worker does not start rather than fail
// every model call.
const MaxModelTimeout = executionevidence.MaxSettleWithin - stopGrace - interruptedMargin

// settleWithin is how long after reserving a model call this runner may still settle it itself: the
// port ends the call within ModelTimeout, the settlement follows at once — within stopGrace when
// the runner was told to stop meanwhile — and interruptedMargin is the allowance. The ledger records
// the deadline with the reservation, and every runner goes by it, so workers with different
// timeouts need not agree on anything. Zero when the runner knows no model timeout: its
// reservations carry no deadline.
func (r *Runner) settleWithin() time.Duration {
	if r.ModelTimeout <= 0 {
		return 0
	}
	return r.ModelTimeout + stopGrace + interruptedMargin
}

// unstampedAfter is the age at which this runner takes a model call without a deadline of its own
// for interrupted — one reserved before the ledger kept deadlines, or by a runner that knows no
// timeout: its own settleWithin and its ModelTimeout once more, since nothing says what the
// reserving runner's timeout was. Zero: it takes none of them.
func (r *Runner) unstampedAfter() time.Duration {
	if r.ModelTimeout <= 0 {
		return 0
	}
	return r.ModelTimeout + r.settleWithin()
}

// settleInterrupted records the task's model calls that were reserved and never settled — the
// runner that made them was killed, or could not record the outcome — once they can no longer be
// in flight: unknown, cause interrupted, charged by assumption like every call of unknown outcome
// (executionevidence.RuleUnknownCharge). "No longer in flight" is the call's own deadline, which
// its runner stated with the reservation (settleWithin); no claim says which runner holds a task —
// two workers may work on one — so that deadline is all there is to go by. Until then such a call
// counts as open, with the same reservation; it only stops looking like a call in flight for ever.
// Every turn on a task the agent sees does this first, so a call is recorded by the first turn
// after its deadline; a task that gets no further turn (the runner leaves an ended task alone)
// keeps a call whose deadline had not passed at its last one.
func (t *turn) settleInterrupted() error {
	calls, err := t.r.Evidence.SettleInterrupted(t.agent, t.view.TaskID, t.r.Clock.Now(), t.r.unstampedAfter())
	for _, c := range calls {
		t.r.Logger.Info("model call interrupted", "task", t.view.TaskID, "call", c.CallID, "reserved_at", c.ReservedAt)
	}
	return err
}

// settledLate handles the settlement of a model call that another turn had meanwhile taken for
// interrupted: this runner was still in the call when the call's deadline passed by that turn's
// clock. That should not happen — the deadline is this runner's own (settleWithin) — and means the
// workers' clocks differ by more than interruptedMargin or this worker was held up that long. It is
// not an error of the turn: the ledger is right as it stands (the call is charged by assumption;
// the answer that arrived is not used, since the budget already counts the call as unknown and a
// call is settled once), and the turn ends. So that the next passes do not make call after call
// whose answers are discarded the same way, the task pauses for its owner with what to look at,
// unless it left running meanwhile. ok is false for any other error.
func (t *turn) settledLate(call executionevidence.Call, err error) (ok bool, _ error) {
	var settled *executionevidence.SettledError
	if !errors.As(err, &settled) || settled.UnknownCause != executionevidence.CauseInterrupted {
		return false, err
	}
	t.r.Logger.Warn("model call settled late", "task", t.view.TaskID, "call", call.CallID, "reserved_at", call.ReservedAt,
		"settle_by", call.SettleBy)
	if err = t.refresh(); err != nil {
		return true, err
	}
	if t.view.Lifecycle != tskapi.StateRunning {
		t.res.Skipped = "the model call was recorded as interrupted before this runner settled it; its answer is not used"
		return true, nil
	}
	// A runner told to stop meanwhile leaves the pause to the next turn (pause's stop point), and so
	// does a task that changed between this read and the pause (VERSION_CONFLICT, the turn's error):
	// the next turn then asks once more before it comes here again, which is one more call.
	return true, t.pause(tskapi.PauseConflict, kernel.CodeInvalidState+": model call "+call.CallID+" was recorded as interrupted while this runner "+
		"was still in it, and its answer was not used; the call is charged by assumption. The workers' clocks differ by more than a minute, "+
		"or this worker was held up for longer than the call's deadline allows",
		"The workers' clocks agree and none is held up; the owner resumes the task or takes control. The call stays charged.")
}

// stopGrace bounds how long a turn under way goes on once the runner was told to stop: long enough
// to read and record what it did, short of the 15 s a supervisor such as the evaluation harness
// waits after SIGTERM before it kills. A database that does not answer within it ends the turn with
// its error.
const stopGrace = 10 * time.Second

// afterStop returns the context a turn works under: ctx's values without its end. It ends grace
// after ctx ended, or when cancel is called.
func afterStop(ctx context.Context, grace time.Duration) (context.Context, context.CancelFunc) {
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	unregister := context.AfterFunc(ctx, func() {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-work.Done():
		}
	})
	return work, func() {
		unregister()
		cancel()
	}
}

// Init checks the configuration, computes the references of the bundles and says in every scope which
// of them the runner serves there (sayServed), which records them. Run and Pass call it.
func (r *Runner) Init(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.initialized {
		return nil
	}
	switch {
	case r.ModelTimeout > MaxModelTimeout:
		return fmt.Errorf("execution: a model timeout of %s is longer than %s, the longest whose deadline the ledger records", r.ModelTimeout,
			MaxModelTimeout)
	case r.Tasks == nil || r.Model == nil || r.DB == nil || r.Clock == nil || len(r.Scopes) == 0 || len(r.Agents) == 0:
		return errors.New("execution: the runner needs TSK, a model, brant_ai, a clock, scopes and agents")
	case executionevidence.SHA256Hex([]byte(r.Prompt)) != r.Bundle.PromptSHA256:
		return errors.New("execution: the prompt is not the bundle's prompt template")
	}
	ref, err := r.Bundle.Ref()
	if err != nil {
		return err
	}
	if r.defaults, err = r.Bundle.DefaultBudget.Limits("runner"); err != nil {
		return err
	}
	if r.MaxSteps <= 0 {
		r.MaxSteps = 8
	}
	if r.Logger == nil {
		r.Logger = slog.New(slog.DiscardHandler)
	}
	if err = r.initProfiles(ref); err != nil {
		return err
	}
	r.ref, r.ended, r.recorded = ref, map[string]bool{}, map[string]bool{}
	if err = r.sayServed(ctx); err != nil {
		return err
	}
	r.initialized = true
	return nil
}

// saidEvery is how often a runner says again which bundles it serves.
const saidEvery = time.Minute

// sayServed says for every scope and agent of the runner which bundles it serves there, unless it did
// within the last minute (saidEvery): its own, and an industry bundle where the company's activation of
// the plugin is the bundle's; a company without the plugin never holds it. People read there which bundle
// a new AI task names (executionevidence.ListServed). What fails in one scope does not keep the others from
// being told. The caller holds r.mu.
func (r *Runner) sayServed(ctx context.Context) error {
	now := r.Clock.Now()
	if !r.saidAt.IsZero() && now.Sub(r.saidAt) < saidEvery {
		return nil
	}
	var errs []error
	for _, scope := range r.Scopes {
		for _, p := range append([]served{r.own}, r.profiles...) {
			inactive, err := r.inactivePlugin(ctx, scope, p)
			for _, agent := range r.Agents {
				if err != nil || inactive != "" {
					break
				}
				var actx context.Context
				if actx, err = withPrincipal(ctx, kernel.ActorAI, agent, scope); err == nil {
					err = r.Evidence.Serve(actx, p.bundle)
				}
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("execution: saying that %s serves %s: %w", p.ref.BundleID, scope, err))
			}
		}
	}
	if len(errs) == 0 {
		r.saidAt = now
	}
	return errors.Join(errs...)
}

// Ref returns the reference of the runner's bundle (after Init): what an AI task it runs names as
// its execution_bundle.
func (r *Runner) Ref() executionevidence.Ref { return r.ref }

// Run passes over the runner's tasks every poll until ctx ends. The turn under way when it ends
// records what it did (Turn); no other begins.
func (r *Runner) Run(ctx context.Context, poll time.Duration) error {
	if err := r.Init(ctx); err != nil {
		return err
	}
	for {
		if _, err := r.Pass(ctx); err != nil && ctx.Err() == nil {
			r.Logger.Error("agent pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// Pass takes one turn on every task of every scope and agent; a failing task does not stop the
// others (its error is logged and returned joined). Once ctx ended it begins no turn and returns
// what it did with ctx's error.
func (r *Runner) Pass(ctx context.Context) ([]TurnResult, error) {
	if err := r.Init(ctx); err != nil {
		return nil, err
	}
	var out []TurnResult
	var errs []error
	r.mu.Lock()
	if err := r.sayServed(ctx); err != nil {
		errs = append(errs, err)
	}
	r.mu.Unlock()
	for _, scope := range r.Scopes {
		for _, agent := range r.Agents {
			if ctx.Err() != nil {
				return out, errors.Join(append(errs, ctx.Err())...)
			}
			tasks, err := r.tasksOf(ctx, scope, agent)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for _, task := range tasks {
				if ctx.Err() != nil {
					return out, errors.Join(append(errs, ctx.Err())...)
				}
				if r.isEnded(scope, task) {
					continue
				}
				res, err := r.Turn(ctx, scope, agent, task)
				if err != nil {
					r.Logger.Warn("agent turn failed", "task", task, "error", errorCode(err))
					errs = append(errs, fmt.Errorf("task %s: %w", task, err))
				}
				out = append(out, res)
			}
		}
	}
	return out, errors.Join(errs...)
}

func (r *Runner) isEnded(scope kernel.Scope, task string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ended[string(scope.Tenant)+"/"+string(scope.Company)+"/"+task]
}

func (r *Runner) setEnded(scope kernel.Scope, task string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ended[string(scope.Tenant)+"/"+string(scope.Company)+"/"+task] = true
}

// tasksOf lists the tasks agent holds delegations for in scope (active, or ended within a
// delegation's lifetime), in order.
func (r *Runner) tasksOf(ctx context.Context, scope kernel.Scope, agent string) ([]string, error) {
	var dels []policy.Delegation
	err := policy.WithinScope(ctx, r.DB, scope, func(ctx context.Context, exec bentopg.Executor) error {
		var err error
		dels, err = policy.OfAgent(ctx, exec, scope, agent, r.Clock.Now().Add(-policy.MaxLifetime))
		return err
	})
	var out []string
	for _, d := range dels {
		if !slices.Contains(out, d.TaskID) {
			out = append(out, d.TaskID)
		}
	}
	return out, err
}

// delegations returns the delegations of agent for task in scope that allow something now.
func (r *Runner) delegations(ctx context.Context, scope kernel.Scope, agent, task string) ([]policy.Delegation, error) {
	var out []policy.Delegation
	now := r.Clock.Now()
	err := policy.WithinScope(ctx, r.DB, scope, func(ctx context.Context, exec bentopg.Executor) error {
		dels, err := policy.OfAgent(ctx, exec, scope, agent, now)
		for _, d := range dels {
			if d.TaskID == task && d.Status == policy.StatusActive && !d.Expired(now) {
				out = append(out, d)
			}
		}
		return err
	})
	return out, err
}

// issuedGrants returns the issued, unexpired approval grants of the delegations.
func (r *Runner) issuedGrants(ctx context.Context, scope kernel.Scope, dels []policy.Delegation) ([]approvalgrant.Grant, error) {
	var out []approvalgrant.Grant
	now := r.Clock.Now()
	err := policy.WithinScope(ctx, r.DB, scope, func(ctx context.Context, exec bentopg.Executor) error {
		for _, d := range dels {
			grants, err := approvalgrant.OfDelegation(ctx, exec, scope, d.DelegationID)
			if err != nil {
				return err
			}
			for _, g := range grants {
				if g.Status == approvalgrant.StatusIssued && now.Before(g.ExpiresAt) {
					out = append(out, g)
				}
			}
		}
		return nil
	})
	return out, err
}

// turn is the state of one turn on one task.
type turn struct {
	r *Runner
	// p is the task profile the turn runs under: the runner's own until the task's bundle named
	// another one the runner serves (servedFor).
	p     served
	scope kernel.Scope
	// agent and system carry the Principals of the AI agent and of RunnerActor on the turn's work
	// context (afterStop): the runner's stop does not cut them. stop is the caller's context: its
	// end stops the turn at its next model call and cuts one under way.
	agent  context.Context
	system context.Context
	stop   context.Context
	view   tskapi.TaskView
	limits executionevidence.Limits
	dels   []policy.Delegation
	res    TurnResult
	// source is the source registered from the file of an evd_file task, once the facts found it;
	// others are the task's committed source.register actions found to be something else.
	source string
	others map[string]bool
	trace  *turnTrace
}

// Turn takes one turn on task as agent in scope.
//
// ctx's end (the worker told to stop) does not cut the turn between a command and the reads and
// records after it: they run on a context that outlives ctx by up to stopGrace. Ended, ctx stops
// the turn at its next stop point (halt) and cuts a model call under way (ask); the turn then reads
// the task once more and ends without an error, Skipped saying what it left to the next turn.
func (r *Runner) Turn(ctx context.Context, scope kernel.Scope, agent, task string) (TurnResult, error) {
	if err := ctx.Err(); err != nil {
		return TurnResult{TaskID: task}, err
	}
	if err := r.Init(ctx); err != nil {
		return TurnResult{}, err
	}
	work, cancel := afterStop(ctx, stopGrace)
	defer cancel()
	t := &turn{r: r, p: r.own, scope: scope, stop: ctx, res: TurnResult{TaskID: task}, others: map[string]bool{}}
	var err error
	if t.agent, err = withPrincipal(work, kernel.ActorAI, agent, scope); err != nil {
		return t.res, err
	}
	if t.system, err = withPrincipal(work, kernel.ActorSystem, RunnerActor, scope); err != nil {
		return t.res, err
	}
	if err = t.refresh(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeNotFound {
			t.res.Skipped = "the agent does not see the task"
			return t.res, nil
		}
		return t.res, err
	}
	err = t.run()
	if errors.Is(err, errStopping) {
		// Told to stop at a stop point: what the write in flight did is read; the rest is the next turn's.
		err = t.refresh()
	}
	t.res.Lifecycle = t.view.Lifecycle
	switch t.view.Lifecycle {
	case tskapi.StateCompleted, tskapi.StateClosedUnfulfilled, tskapi.StateCancelled, tskapi.StateFailed:
		r.setEnded(scope, task)
	}
	if traceErr := t.trace.end(r.Clock.Now(), t.res, err); traceErr != nil {
		// The trace is a diagnostic: losing it does not fail the turn, and it is said.
		r.Logger.Warn("agent trace not written", "task", task, "error", traceErr)
	}
	return t.res, err
}

func (t *turn) refresh() error {
	v, err := t.r.Tasks.GetTask(t.agent, t.res.TaskID)
	if err == nil {
		t.view = v
	}
	return err
}

func (t *turn) run() error {
	v := t.view
	// Whatever the task is doing now — running, waiting, paused, taken over, ended: a model call an
	// earlier runner reserved for it and never settled is the AI layer's own open record, and is
	// closed here once it can no longer be in flight. Not after a stop: that begins no new write.
	if !t.stopping() {
		if err := t.settleInterrupted(); err != nil {
			return err
		}
	}
	if v.Lifecycle == tskapi.StateStopping && v.AgentID == actorID(t.agent) {
		return t.finishStop()
	}
	if v.ControlMode != tskapi.ModeAI || v.AgentID != actorID(t.agent) {
		t.res.Skipped = "not an AI task of this agent"
		return nil
	}
	if v.Lifecycle == tskapi.StateCreated || v.Lifecycle == tskapi.StateScoping {
		started, err := t.start()
		if err != nil || !started {
			return err
		}
		v = t.view
	}
	switch v.Lifecycle {
	case tskapi.StateVerifying:
		return t.verifyGoal()
	case tskapi.StateWaitingApproval:
		if v.Wait == nil || v.Wait.Awaiting == nil || v.Wait.Awaiting.Kind != ArrivalApprovalGrant {
			t.res.Skipped = "waiting for an approval the runner did not ask for"
			return nil
		}
	case tskapi.StateRunning:
	default:
		t.res.Skipped = "the task is " + v.Lifecycle
		return nil
	}
	p, err := t.r.servedFor(v)
	if err != nil {
		return t.pause(tskapi.PauseConflict, reasonOf(err), "A runner whose ExecutionBundle is compatible resumes the task, or the owner takes control (baseline 17.3).")
	}
	t.p = p
	// A task of an industry profile: the plugin the company activated is the one the bundle names,
	// checked before anything is reconciled, sent or asked of a model (ADR-BR-EXT-006, CT14).
	if err = t.checkPlugins(); err != nil {
		if _, refused := kernel.AsRejection(err); !refused {
			return err
		}
		return t.pause(tskapi.PauseConflict, reasonOf(err),
			"The industry plugin the task was started under is active again at that version, or the owner takes control and migrates the task (baseline 17.3).")
	}
	// The inquiry the task targets is of the bundle's document profile, or the runner does nothing for it.
	if err = t.checkProfile(); err != nil {
		if _, refused := kernel.AsRejection(err); !refused {
			return err
		}
		return t.pause(tskapi.PauseConflict, reasonOf(err),
			"The owner starts a task under the bundle of the inquiry's document profile, or points this task at an inquiry of its own profile; "+
				"the agent drafts nothing in the other profile.")
	}
	if t.dels, err = t.r.delegations(t.agent, t.scope, actorID(t.agent), v.TaskID); err != nil {
		return err
	}
	// The owner's delegations first: TSK names the task's owner as the initiator at TRD (D-5), so a
	// tool the owner's delegation lists runs under it; another person's covers the rest (the costing
	// drafts under the costing person's).
	slices.SortStableFunc(t.dels, func(a, b policy.Delegation) int {
		return boolRank(a.InitiatorID != v.OwnerID) - boolRank(b.InitiatorID != v.OwnerID)
	})
	if len(t.dels) == 0 {
		return t.pause(tskapi.PauseConflict, kernel.CodePermissionDenied+": the agent holds no active delegation for the task",
			"The owner delegates the task to its agent again and resumes it, or takes control (AN04).")
	}
	if v.Lifecycle == tskapi.StateWaitingApproval {
		resumed, err := t.resumeOnAnswer()
		if err != nil || !resumed {
			return err
		}
	}
	if paused, err := t.pauseDeclined(); err != nil || paused {
		return err
	}
	if t.limits, err = executionevidence.LimitsOf(v.Budget, t.p.defaults); err != nil {
		return err
	}
	// 恢复前核查已有副作用: what an earlier turn left in flight is settled before the model is asked.
	if err = t.halt("the reconciliation of the task's open actions"); err != nil {
		return err
	}
	actions, err := t.r.Executor.Recover(t.agent, v.TaskID)
	if err != nil {
		return err
	}
	if err = t.bindCreatedRoot(actions); err != nil {
		return err
	}
	// What a person approved is sent by the platform, as the model made it, before the model is
	// asked (S4 G7b); a proposal the owning context refused reaches the model's facts as any refusal.
	sentAny, err := t.sendApproved()
	if errors.Is(err, errInFlight) {
		// Another runner holds the claim and is sending: this one neither asks the model nor ends the
		// task's turn under it (a task that left running refuses the send in flight); the next turn
		// reads what came of it.
		t.res.Skipped = "another runner is sending the approved request; the next turn reads what came of it"
		return nil
	}
	if err != nil || t.view.Lifecycle != tskapi.StateRunning {
		return err
	}
	if sentAny {
		if err = t.halt("the reconciliation of the task's open actions"); err != nil {
			return err
		}
		if actions, err = t.r.Executor.Recover(t.agent, v.TaskID); err != nil {
			return err
		}
	}
	return t.converse(actions)
}

// start takes a new task of the agent over: created → scoping → running, both by task.scope as
// RunnerActor (SM-TSK-TASK: created → scoping is the system's alone, and nobody else sends it). An
// active delegation is what settles the scope of an AI task — who it acts for and what it may do —,
// so a task without one is left as it is: false, Skipped saying why. A turn that ended between the two
// moves leaves the task in scoping, and the next one goes on from there.
func (t *turn) start() (bool, error) {
	dels, err := t.r.delegations(t.agent, t.scope, actorID(t.agent), t.view.TaskID)
	if err != nil {
		return false, err
	}
	if len(dels) == 0 {
		t.res.Skipped = "the task is " + t.view.Lifecycle + " and the agent holds no active delegation for it; a person may still be about to grant one"
		return false, nil
	}
	note := "taken over by the agent runner for " + actorID(t.agent) + ", which holds delegation " + dels[0].DelegationID
	for t.view.Lifecycle == tskapi.StateCreated || t.view.Lifecycle == tskapi.StateScoping {
		if err = t.halt(tskapi.CommandScope); err != nil {
			return false, err
		}
		if _, err = t.r.Tasks.ScopeTask(t.system, tskapi.ScopeTask{IdempotencyKey: commandKey(t.view, "scope"), TaskID: t.view.TaskID,
			ExpectedVersion: t.view.TaskVersion, Note: note}); err != nil {
			return false, err
		}
		if err = t.refresh(); err != nil {
			return false, err
		}
	}
	return true, nil
}

// CheckBundle checks that the runner runs a task's ExecutionBundle: the same bundle, or one whose
// SHA-256 the runner lists as compatible; a task without a bundle is not run (Q01 V0.1
// tests/test_execution.py::test_incompatible_persisted_bundle_stops_actions; CT14).
func (r *Runner) CheckBundle(v tskapi.TaskView) error {
	_, err := r.servedFor(v)
	return err
}

// resumeOnAnswer resumes a task waiting for this runner's proposed approval once a person answered: a
// grant for the request, or a decline of it.
func (t *turn) resumeOnAnswer() (bool, error) {
	awaited := t.view.Wait.Awaiting
	var answer *tskapi.ObjectRef
	p, err := t.r.proposals().Get(t.agent, awaited.ID)
	if err != nil {
		return false, err
	}
	if p != nil && p.Status == proposal.StatusDeclined {
		answer = &tskapi.ObjectRef{Kind: ArrivalProposalDeclined, ID: p.ProposalID, Version: p.ObjectVersion}
	} else {
		grants, err := t.r.issuedGrants(t.agent, t.scope, t.dels)
		if err != nil {
			return false, err
		}
		for _, g := range grants {
			if ProposalID(t.view.TaskID, g.Command, g.RequestHash, g.ObjectVersion) == awaited.ID {
				answer = &tskapi.ObjectRef{Kind: ArrivalApprovalGrant, ID: g.GrantID, Version: g.ObjectVersion}
				break
			}
		}
	}
	if answer == nil {
		t.res.Skipped = "still waiting for the approval grant"
		return false, nil
	}
	if err = t.halt(tskapi.CommandResume); err != nil {
		return false, err
	}
	if _, err = t.r.Tasks.ResumeTask(t.system, tskapi.ResumeTask{IdempotencyKey: commandKey(t.view, "resume"), TaskID: t.view.TaskID,
		ExpectedVersion: t.view.TaskVersion, Arrival: answer}); err != nil {
		return false, err
	}
	return true, t.refresh()
}

// pauseDeclined pauses a task that left its wait because a person declined what its agent asked for,
// and reports whether it did. SM-TSK-TASK pauses a waiting task back into its wait, so the way out is
// two moves, the resume and this one; a turn that ended between them leaves the resume the last entry
// of the task's history, and the next one goes on from there. The owner's resume of the pause is an
// entry after it: the agent goes on, with the decline among its facts.
func (t *turn) pauseDeclined() (bool, error) {
	h := t.view.History
	if len(h) == 0 {
		return false, nil
	}
	last := h[len(h)-1]
	if last.Command != tskapi.CommandResume || last.Arrival == nil || last.Arrival.Kind != ArrivalProposalDeclined {
		return false, nil
	}
	p, err := t.r.proposals().Get(t.agent, last.Arrival.ID)
	if err != nil {
		return false, err
	}
	if p == nil {
		return false, fmt.Errorf("execution: task %s left its wait for proposal %s, which is not there", t.view.TaskID, last.Arrival.ID)
	}
	return true, t.pause(tskapi.PauseRequestDeclined, fmt.Sprintf("%s: %s declined the agent's request %s on %s: %s", codes.RequestDeclined,
		p.DeclinedByID, p.Command, p.ObjectID, p.DeclineReason),
		"The owner resumes the task: the agent then reads what was declined and why and may ask for something else, not for this again; "+
			"or takes control, or closes the task.")
}

// bindCreatedRoot binds the quote root the task's own committed quote.save_draft created, when the
// task has no binding yet (task.bind_object; TSK records the epoch TRD returns, MD-31).
func (t *turn) bindCreatedRoot(actions []tskapi.ActionView) error {
	if t.view.Binding != nil {
		return nil
	}
	for _, a := range actions {
		if a.Target.Context != tskapi.TargetTRD || a.Target.Command != trdapi.CommandSaveDraft || a.State != tskapi.ActionCommitted ||
			a.Result == nil || (t.view.Target.QuoteID != "" && a.Result.ObjectID != t.view.Target.QuoteID) {
			continue
		}
		if err := t.halt(tskapi.CommandBindObject); err != nil {
			return err
		}
		_, err := t.r.Tasks.BindObject(t.system, tskapi.BindObject{IdempotencyKey: commandKey(t.view, "bind"), TaskID: t.view.TaskID,
			ExpectedVersion: t.view.TaskVersion, QuoteID: a.Result.ObjectID})
		if err != nil {
			return err
		}
		return t.refresh()
	}
	return nil
}

// converse asks the model and runs its tool calls until it answers without one, the task leaves
// running, or the turn's steps are used.
func (t *turn) converse(actions []tskapi.ActionView) error {
	tools, toolDel, err := t.tools()
	if err != nil {
		return err
	}
	facts, err := t.facts(actions)
	if err != nil {
		return err
	}
	t.trace = t.r.Trace.begin(t.scope, actorID(t.agent), t.view, traceBundle{BundleID: t.p.ref.BundleID, SHA256: t.p.ref.SHA256,
		Profile: t.p.bundle.Model.ProfileID, Model: t.p.bundle.Model.Model, PromptSHA256: t.p.bundle.PromptSHA256}, t.p.prompt, tools, t.r.Clock.Now())
	t.trace.facts(t.r.Clock.Now(), facts, false)
	messages := []model.Message{{Role: model.RoleSystem, Content: t.p.prompt}, {Role: model.RoleUser, Content: facts}}
	for step := 0; step < t.steps(); step++ {
		resp, stop, err := t.ask(messages, tools)
		if err != nil || stop {
			return err
		}
		if len(resp.Message.ToolCalls) == 0 {
			return t.finish(resp.Message.Content)
		}
		messages = append(messages, resp.Message)
		for _, call := range resp.Message.ToolCalls {
			answer, stop, err := t.toolCall(call, toolDel)
			if err != nil || stop {
				return err
			}
			messages = append(messages, model.Message{Role: model.RoleTool, ToolCallID: call.ID, Content: answer})
		}
		if err = t.refresh(); err != nil {
			return err
		}
		if t.view.Lifecycle != tskapi.StateRunning {
			return nil
		}
		if actions, err = t.r.Executor.Tasks.TaskActions(t.agent, t.view.TaskID); err != nil {
			return err
		}
		if err = t.bindCreatedRoot(actions); err != nil {
			return err
		}
		if t.awaitsExtract(actions) {
			// The task's file may have been registered in this step: the facts are rebuilt, and when
			// they now carry the source and its text the model goes on from them, not from a
			// conversation that never showed it the inquiry (decision E-6: a replan over what happened).
			if facts, err = t.facts(actions); err != nil {
				return err
			}
			if t.source != "" {
				messages = []model.Message{{Role: model.RoleSystem, Content: t.p.prompt}, {Role: model.RoleUser, Content: facts}}
				t.trace.facts(t.r.Clock.Now(), facts, true)
			}
		}
	}
	return nil
}

// awaitsExtract reports whether the task serves an uploaded file whose registered extract the
// facts have not found yet, while a committed source.register of the task has not been looked at.
func (t *turn) awaitsExtract(actions []tskapi.ActionView) bool {
	s := t.view.Source
	if s == nil || s.Kind != tskapi.SourceFile || t.source != "" || t.r.Sources == nil {
		return false
	}
	for _, a := range actions {
		if registersSource(a) && !t.others[a.ActionID] {
			return true
		}
	}
	return false
}

// registersSource reports whether a is a committed source.register with the target's receipt.
func registersSource(a tskapi.ActionView) bool {
	return a.Target.Context == tskapi.TargetEVD && a.Target.Command == evdapi.CommandRegisterSource && a.State == tskapi.ActionCommitted &&
		a.Result != nil
}

// readSource reads a source as the agent; a source the agent may not read (or that is gone) is
// nil, not an error.
func (t *turn) readSource(id string) (*evdapi.SourceView, error) {
	src, err := t.r.Sources.GetSource(t.agent, id)
	if err == nil {
		return &src, nil
	}
	if _, ok := kernel.AsRejection(err); ok {
		return nil, nil
	}
	return nil, err
}

// registeredExtract returns the source of the task's file: the object of the task's oldest
// committed source.register whose source EVD shows, to the agent now, as an extract of that file
// (EVD's record, not the model's word: the action names the source, EVD names the file it was
// read from). Nil until there is one.
func (t *turn) registeredExtract(actions []tskapi.ActionView) (*evdapi.SourceView, error) {
	for _, a := range actions {
		if !registersSource(a) || t.others[a.ActionID] {
			continue
		}
		src, err := t.readSource(a.Result.ObjectID)
		if err != nil {
			return nil, err
		}
		if src != nil && src.Extract != nil && src.Extract.FileID == t.view.Source.ID {
			t.source = src.SourceID
			return src, nil
		}
		t.others[a.ActionID] = true
	}
	return nil, nil
}

// tools returns the tools the task's delegations allow, and for each the delegation that allows it
// (lead decision 2026-11-13: a task may carry several delegations; the step runs under the one
// that covers it).
func (t *turn) tools() ([]model.Tool, map[string]policy.Delegation, error) {
	var out []model.Tool
	by := map[string]policy.Delegation{}
	for _, d := range t.dels {
		tools, err := t.p.gateway.Tools(t.agent, d)
		if err != nil {
			return nil, nil, err
		}
		for _, tool := range tools {
			if _, seen := by[tool.Name]; !seen {
				by[tool.Name] = d
				out = append(out, tool)
			}
		}
	}
	slices.SortFunc(out, func(a, b model.Tool) int { return strings.Compare(a.Name, b.Name) })
	return out, by, nil
}

// ask makes one model call within the budget: reserved first (BUDGET_EXHAUSTED pauses the task),
// settled with what the provider returned; an unavailable model is retried within max_retries,
// then the task pauses (BC-AT26). A call that does not succeed is logged once, with its class and
// the port's status facts, and traced the same way.
//
// A call whose request was sent, or may have been, and whose answer was not read whole — it timed
// out, or the answer broke off or could not be read — is settled unknown and charged its
// reservation by assumption (settleModel). It is retried like an unavailable model: the retry is a
// new request, which the service cannot tell from the first, and it is bounded by max_retries as
// before. A success that is no answer at all (model.ErrNotAnAnswer: a 2xx other than 200) is
// settled unknown and charged once, and not retried: the task pauses as for a request the model
// refused. A call the port says was not sent (model.ErrNotSent: no connection, or the request could
// not be written) is an unavailable model that cost nothing, also when it ended as a timeout.
//
// Once the runner was told to stop (t.stop ended) no call is made (halt; complete checks again after
// the reservation: a call reserved and not sent is settled unavailable, nothing charged), and a call
// under way is cut: the stop cancels it, and a call that ends with that cancellation is settled
// unknown too — the service may have answered and charged — unless the port says the request had
// not been sent yet, which is a call not made: unavailable, nothing charged. Neither is logged or
// traced as the model's failure. A call that failed otherwise keeps its class, also after the stop.
// The turn ends there, Skipped saying why.
func (t *turn) ask(messages []model.Message, tools []model.Tool) (model.Response, bool, error) {
	req := model.Request{Profile: t.p.bundle.Model.ProfileID, Messages: messages, Tools: tools, MaxOutputTokens: t.p.bundle.Model.MaxOutputTokens}
	profile := t.p.bundle.Model
	for retry := false; ; retry = true {
		if err := t.halt("the next model call"); err != nil {
			return model.Response{}, true, err
		}
		call, err := t.r.Evidence.Reserve(t.agent, t.limits, executionevidence.Reservation{TaskID: t.view.TaskID, TaskVersion: t.view.TaskVersion,
			Kind: executionevidence.KindModel, Retry: retry, Bundle: t.p.ref, Profile: &profile, PromptSHA: t.p.bundle.PromptSHA256,
			SettleWithin: t.r.settleWithin()})
		if err != nil {
			return model.Response{}, true, t.exhausted(err, retry, tskapi.PauseModelUnavailable)
		}
		t.res.ModelCalls++
		start := t.r.Clock.Now()
		resp, callErr := t.complete(req)
		latency := t.r.Clock.Now().Sub(start)
		if resp.Latency > 0 {
			latency = resp.Latency
		}
		if stopped := errors.Is(callErr, context.Canceled) && t.stopping(); stopped || errors.Is(callErr, errNotAsked) {
			// cut: the stop ended a call whose request was sent, or may have been.
			cut := stopped && !errors.Is(callErr, model.ErrNotSent)
			if _, err = t.settleModel(call, req, resp, callErr, latency, cut); err != nil {
				// Taken for interrupted meanwhile: recorded already, and the turn is ending anyway.
				var settled *executionevidence.SettledError
				if !errors.As(err, &settled) || settled.UnknownCause != executionevidence.CauseInterrupted {
					return model.Response{}, true, err
				}
			}
			t.res.Skipped = "the runner is stopping; the next model call is left to the next turn"
			if cut {
				t.res.Skipped = "the runner stopped while the model was answering; the call's outcome is unknown and the next turn asks again"
			}
			return model.Response{}, true, errStopping
		}
		// class is the runner's own word (timeout, incomplete, unavailable, refused). The facts are the
		// port's: status, type, code, transport. The log line is what the live harness reads
		// (msg="model call failed"); it never carries the error's text.
		class := modelFailClass(callErr)
		facts, _ := model.FactsOf(callErr)
		if callErr == nil {
			t.trace.reply(t.r.Clock.Now(), resp, latency)
		} else {
			t.trace.modelError(t.r.Clock.Now(), class, retry, facts.Status, facts.Transport)
		}
		out, err := t.settleModel(call, req, resp, callErr, latency, false)
		if err != nil {
			_, err = t.settledLate(call, err)
			return model.Response{}, true, err
		}
		if class != "" {
			t.r.Logger.Info("model call failed",
				"task", t.view.TaskID, "call", out.CallID, "class", class,
				"http_status", facts.Status, "error_type", facts.Type, "error_code", facts.Code, "transport", facts.Transport)
		}
		switch {
		case callErr == nil:
			return resp, false, nil
		case errors.Is(callErr, model.ErrUnavailable):
			continue
		default:
			// A refusal of the request or a broken answer: not retried; the task pauses for people.
			return model.Response{}, true, t.pause(tskapi.PauseModelUnavailable, codes.ToolUnavailable+": the model refused or broke the request",
				"The model service answers the task's requests again and the owner resumes the task, or takes control (BC-AT26).")
		}
	}
}

// stopping reports whether the runner was told to stop: the caller's context of the turn ended.
func (t *turn) stopping() bool { return t.stop.Err() != nil }

// errStopping ends a turn at a stop point: Turn ends it without an error.
var errStopping = errors.New("execution: the runner is stopping")

// halt is a stop point: before the turn begins a model call or a write — a tool call, the send of an
// approved request, a TSK command, a reconciliation — it returns errStopping once the runner was told
// to stop, Skipped naming what is left to the next turn. A write that began goes on to its end.
func (t *turn) halt(next string) error {
	if !t.stopping() {
		return nil
	}
	t.res.Skipped = "the runner is stopping; " + next + " is left to the next turn"
	return errStopping
}

// errNotAsked is a reserved model call the runner did not send because it was told to stop.
var errNotAsked = fmt.Errorf("%w: the runner stopped before the model was asked", model.ErrNotSent)

// complete makes the model call on a context the runner's stop cuts: of what a turn waits for, only
// the model takes long (its timeout is minutes), so it alone does not outlive the stop. A stop that
// came before the call is sent (after ask's halt, during the reservation) sends nothing: errNotAsked.
func (t *turn) complete(req model.Request) (model.Response, error) {
	ctx, cancel := context.WithCancel(t.agent)
	defer cancel()
	defer context.AfterFunc(t.stop, cancel)()
	if t.stopping() {
		return model.Response{}, errNotAsked
	}
	return t.r.Model.Complete(ctx, req)
}

// modelFailClass is the runner's class of a model call that did not succeed: a deadline is
// timeout and a request that was sent and not answered whole is incomplete (both checked before
// ErrUnavailable, and retried because the port wraps them as that; both leave the call's outcome
// unknown; a success that is no answer is incomplete too, and not retried), ErrUnavailable is
// unavailable — and so is every call the port says was not sent, however it ended — and anything
// else — a request the port refuses — is refused.
func modelFailClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, model.ErrNotSent):
		return "unavailable"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, model.ErrIncompleteAnswer), errors.Is(err, model.ErrNotAnAnswer):
		return "incomplete"
	case errors.Is(err, model.ErrUnavailable):
		return "unavailable"
	default:
		return "refused"
	}
}

// settleModel records a model call's outcome; cut is a call the runner's stop cut.
func (t *turn) settleModel(call executionevidence.Call, req model.Request, resp model.Response, callErr error, latency time.Duration,
	cut bool) (executionevidence.Call, error) {
	zero, _ := kernel.NewMoney(t.limits.Currency, 0)
	o := executionevidence.Outcome{Latency: latency, InputSHA256: hashJSON(req)}
	switch {
	case callErr == nil:
		in, out := resp.Usage.InputTokens, resp.Usage.OutputTokens
		cost, err := t.p.bundle.Model.Cost(t.limits.Currency, in, out)
		if err != nil {
			return call, err
		}
		o.State, o.ModelReturned, o.OutputSHA256, o.FinishReason, o.Cost = executionevidence.StateSucceeded, bounded(resp.Model, 200),
			hashJSON(resp.Message), bounded(resp.FinishReason, 40), &cost
		o.InputTokens, o.OutputTokens = &in, &out
	case errors.Is(callErr, model.ErrNotSent):
		// The request certainly did not reach the service — whether the call then ended as a
		// timeout, was cancelled by the stop or was refused a connection: nothing can have been done
		// or charged. An unavailable model, at a known cost of zero.
		o.State, o.Code, o.Cost = executionevidence.StateUnavailable, codes.ToolUnavailable, &zero
	case cut, errors.Is(callErr, context.DeadlineExceeded), errors.Is(callErr, model.ErrIncompleteAnswer),
		errors.Is(callErr, model.ErrNotAnAnswer):
		// Cut by the runner's stop, timed out, or sent and not answered whole: the provider may have
		// worked and charged, and nothing can find that out afterwards. The outcome is recorded as
		// unknown with its cause, and the task pays for the call as if it ran — one of its model
		// calls and the reservation, by assumption — at once; the system gives nothing back and
		// reconciles no call later, and only a person who holds the provider's bill or log corrects
		// the charge (executionevidence.RuleUnknownCharge, CommandCorrect; owner decision 2026-12-10).
		o.State, o.Code = executionevidence.StateUnknown, codes.ToolUnavailable
		switch {
		case cut:
			o.UnknownCause = executionevidence.CauseStop
		case errors.Is(callErr, context.DeadlineExceeded):
			o.UnknownCause = executionevidence.CauseTimeout
		default:
			o.UnknownCause = executionevidence.CauseIncompleteAnswer
		}
	case errors.Is(callErr, model.ErrUnavailable):
		o.State, o.Code, o.Cost = executionevidence.StateUnavailable, codes.ToolUnavailable, &zero
	default:
		o.State, o.Code, o.Cost = executionevidence.StateFailed, codes.ToolUnavailable, &zero
	}
	return t.r.Evidence.Settle(t.agent, call.CallID, o)
}

// toolCall runs one tool call of the model: reserved, decoded and admitted by the gateway under the
// delegation that allows it, run through the Executor; it returns the answer the model sees.
func (t *turn) toolCall(call model.ToolCall, toolDel map[string]policy.Delegation) (string, bool, error) {
	name := auditName(call.Name)
	for retry := false; ; retry = true {
		if err := t.halt("the tool call " + name); err != nil {
			return "", true, err
		}
		reserved, err := t.r.Evidence.Reserve(t.agent, t.limits, executionevidence.Reservation{TaskID: t.view.TaskID,
			TaskVersion: t.view.TaskVersion, Kind: executionevidence.KindTool, Retry: retry, Bundle: t.p.ref, ToolCommand: name})
		if err != nil {
			return "", true, t.exhausted(err, retry, tskapi.PauseToolUnavailable)
		}
		t.res.ToolCalls++
		answer, rcpt, runErr := t.runTool(call, toolDel)
		zero, _ := kernel.NewMoney(t.limits.Currency, 0)
		o := executionevidence.Outcome{State: executionevidence.StateSucceeded, Cost: &zero, ActionID: rcpt.ActionID}
		switch {
		case runErr == nil:
		case errors.Is(runErr, errWaiting):
			// A wait is not a refusal (D1 finding 5): the call did not run, and it is not GRANT_INVALID.
			o.State, o.Code = executionevidence.StateWaiting, executionevidence.CodeWaitingApproval
		case errors.Is(runErr, errInFlight):
			// Another runner is sending the request: nothing was sent here and nothing is asked.
			o.State, o.Code = executionevidence.StateUnavailable, codes.ToolUnavailable
		case errors.Is(runErr, model.ErrUnavailable):
			o.State, o.Code = executionevidence.StateUnavailable, codes.ToolUnavailable
		default:
			o.State, o.Code = executionevidence.StateFailed, errorCode(runErr)
			if _, ok := kernel.AsRejection(runErr); ok {
				// A refusal: the model is told where and why, and the ledger keeps it for the facts of
				// the next turn (S4 G3; refusal.go).
				answer, o.RefusalPath, o.RefusalReason = t.refused(call, runErr)
			}
		}
		if t.isRead(call.Name) {
			// A read is recorded as hashes, never as the records it returned (E-6).
			o.InputSHA256 = executionevidence.SHA256Hex(call.Arguments)
			o.OutputSHA256 = executionevidence.SHA256Hex([]byte(answer))
		}
		if o.ActionID != "" && !kernel.ValidIdentifier(o.ActionID) {
			o.ActionID = ""
		}
		if _, err = t.r.Evidence.Settle(t.agent, reserved.CallID, o); err != nil {
			return "", true, err
		}
		switch {
		case runErr == nil:
			t.trace.toolResult(t.r.Clock.Now(), call, answer, "")
			return answer, false, nil
		case errors.Is(runErr, errWaiting):
			t.trace.toolEnded(t.r.Clock.Now(), "tool_wait", call, "")
			return "", true, nil
		case errors.Is(runErr, errInFlight):
			t.trace.toolEnded(t.r.Clock.Now(), "tool_error", call, "in_flight")
			return "", true, nil
		case errors.Is(runErr, model.ErrUnavailable):
			t.trace.toolEnded(t.r.Clock.Now(), "tool_error", call, "unavailable")
			continue
		}
		if _, ok := kernel.AsRejection(runErr); !ok {
			t.trace.toolEnded(t.r.Clock.Now(), "tool_error", call, "internal")
			return "", true, runErr
		}
		t.res.Refusals = append(t.res.Refusals, name+" "+errorCode(runErr))
		t.trace.toolResult(t.r.Clock.Now(), call, answer, errorCode(runErr))
		return answer, false, nil
	}
}

// errWaiting ends a turn whose task now waits for a person.
var errWaiting = errors.New("execution: the task waits")

// isRead reports whether name is a registered read. An unregistered name is not.
func (t *turn) isRead(name string) bool {
	if t.p.gateway.Registry == nil {
		return false
	}
	c, err := t.p.gateway.Registry.Lookup(t.scope.Tenant, name, "/command")
	return err == nil && c.SideEffect == capability.Read
}

// readCall admits and runs a read. The answer is the bounded projection; the ledger keeps its
// hashes. There is no TSK action and no approval grant.
func (t *turn) readCall(b gateway.Binding, c gateway.Call) (string, Receipt, error) {
	admitted, err := t.p.gateway.Admit(t.agent, b, c, "rd.1")
	if err != nil {
		return "", Receipt{}, err
	}
	res, err := admitted.Run(t.agent)
	if err != nil {
		return "", Receipt{}, err
	}
	body := map[string]any{"ok": true, "read": c.Capability.Command, "result": res.Detail}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", Receipt{}, err
	}
	if len(raw) > capability.MaxReadBytes {
		body["result"] = map[string]any{"object_id": res.ObjectID, "truncated": true,
			"omitted": "the result exceeded 16384 bytes and was left out"}
		raw, err = json.Marshal(body)
		if err != nil {
			return "", Receipt{}, err
		}
	}
	return string(raw), Receipt{}, nil
}

func (t *turn) runTool(call model.ToolCall, toolDel map[string]policy.Delegation) (string, Receipt, error) {
	d, ok := toolDel[call.Name]
	if !ok {
		d = t.dels[0] // the gateway refuses the call and audits it under this delegation's agent
	}
	b := gateway.Binding{TaskID: t.view.TaskID, DelegationID: d.DelegationID}
	c, err := t.p.gateway.Decode(t.agent, b, call)
	if err != nil {
		return "", Receipt{}, err
	}
	if c.Capability.SideEffect == capability.Read {
		// A read changes nothing, so it is not an ActionExecution (TSK-INV-003, D-2). The gateway
		// still admits it: the delegation and both grants, and never an approval grant.
		return t.readCall(b, c)
	}
	if c.NeedsGrant() {
		// Settle the intent with its target before asking for a grant (D1 finding 2, AN05). A
		// committed intent replays from TSK's record of the target's ledger; nothing is sent and no
		// new grant is used. An intent the target has not committed still needs its grant.
		intent := IntentOf(t.view.TaskID, c.Capability.Command, c.Object.ID, c.RequestHash)
		if rcpt, ok, err := t.r.Executor.Settled(t.agent, t.view.TaskID, intent); err != nil {
			return "", Receipt{}, err
		} else if ok {
			t.res.Receipts = append(t.res.Receipts, rcpt)
			if err := t.closeSent(ProposalID(t.view.TaskID, c.Capability.Command, c.RequestHash, c.Object.Version), rcpt); err != nil {
				return "", rcpt, err
			}
			return answerOf(rcpt), rcpt, nil
		}
		// The owning context judges the request, writing nothing, before a person is asked to approve
		// it (S4 G7b): a refusal is the call's, in this turn, with no proposal, no wait and no grant.
		if err := t.p.gateway.Judge(t.agent, c); err != nil {
			return "", Receipt{}, err
		}
		p, err := t.propose(d, c)
		if err != nil {
			return "", Receipt{}, err
		}
		g, err := t.r.grantMatching(t.agent, t.scope, d.DelegationID, t.matchOf(c, p.Sends > 0))
		if err != nil {
			return "", Receipt{}, err
		}
		switch {
		case g == nil && p.Status == proposal.StatusSending && !p.Stale(t.r.Clock.Now()):
			return "", Receipt{}, errInFlight
		case g == nil:
			return "", Receipt{}, t.waitForGrant(c)
		}
		// A grant is there for the request: it is sent as a proposal is, claimed first.
		res, err := t.dispatch(p.ProposalID, d, *g, c, nil)
		switch {
		case err != nil:
			return "", res.Receipt, err
		case !res.Claimed:
			return "", Receipt{}, errInFlight
		case res.Err != nil:
			return "", res.Receipt, res.Err
		}
		t.res.Receipts = append(t.res.Receipts, res.Receipt)
		return answerOf(res.Receipt), res.Receipt, nil
	}
	var admitted gateway.Admitted
	rcpt, err := t.r.Executor.Run(t.agent, t.stepOf(b, c, &admitted))
	if err != nil {
		return "", rcpt, err
	}
	t.res.Receipts = append(t.res.Receipts, rcpt)
	return answerOf(rcpt), rcpt, nil
}

// waitForGrant makes the task wait for a person's approval grant for exactly call (task.wait
// approval; AI-INV-002, D-7): the wait names the proposal and its items the command, request hash
// and object the grant must bind.
func (t *turn) waitForGrant(c gateway.Call) error {
	id := ProposalID(t.view.TaskID, c.Capability.Command, c.RequestHash, c.Object.Version)
	items := []string{"command " + c.Capability.Command, "request_hash " + c.RequestHash,
		fmt.Sprintf("object %s %s version %d", c.Object.Type, c.Object.ID, c.Object.Version), "proposal " + id}
	_, err := t.r.Tasks.WaitTask(t.system, tskapi.WaitTask{IdempotencyKey: commandKey(t.view, "wait."+id), TaskID: t.view.TaskID,
		ExpectedVersion: t.view.TaskVersion, Wait: tskapi.WaitApproval, ResponsibleID: t.view.OwnerID, Items: items,
		Reason: bounded("The agent proposes "+c.Capability.Command+" on "+c.Object.ID+"; it needs a person's approval grant (ai.approval_grant.issue) "+
			"for exactly this request, which ai.proposal.get shows, before the platform sends it.", tskapi.MaxReason),
		Awaiting: &tskapi.ObjectRef{Kind: ArrivalApprovalGrant, ID: id, Version: c.Object.Version}})
	if err != nil {
		return err
	}
	t.res.Waiting = tskapi.WaitApproval
	if err = t.refresh(); err != nil {
		return err
	}
	return errWaiting
}

// finish moves a running task whose model answered without a tool call to verification and has its
// goal verified against the authoritative records (TSK-INV-001; the model's word completes
// nothing). What the model said is kept with the transition: when the goal is not reached, the person
// the task waits for reads there what the agent wants decided.
func (t *turn) finish(said string) error {
	if t.view.Lifecycle != tskapi.StateRunning {
		return nil
	}
	if err := t.halt(tskapi.CommandVerify); err != nil {
		return err
	}
	_, err := t.r.Tasks.VerifyTask(t.system, tskapi.VerifyTask{IdempotencyKey: commandKey(t.view, "verify"), TaskID: t.view.TaskID,
		ExpectedVersion: t.view.TaskVersion, Note: note(said)})
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == tskapi.CodeExternalResultUnknown {
		t.res.Skipped = "an action is still open; the next turn reconciles it"
		return nil
	}
	if err != nil {
		return err
	}
	if err = t.refresh(); err != nil {
		return err
	}
	return t.verifyGoal()
}

// RuntimeStopReason is the reason the runner gives an external runtime when it cancels the
// operation of a stopping task (no task ID, scope or person: the operation ID correlates).
const RuntimeStopReason = "IDP Brant stop barrier: the task is stopping (take-over, hand-back or cancellation); " +
	"the runtime takes no further step of this operation"

// finishStop completes the stop barrier of a stopping task of the runner's agent — a take-over, a
// hand-back or a cancellation (SM-TSK-TASK task.finish_stop, system): the agent reconciles the task's
// open actions with their targets first (action.reconcile admits the task's agent in any state),
// then RunnerActor finishes the stop, which TSK refuses (EXTERNAL_RESULT_UNKNOWN) while an action is
// still open; the next pass tries again, or a person reconciles.
func (t *turn) finishStop() error {
	if t.r.Runtime != nil {
		// The runtime half of the barrier first: the runtime takes no further step of the task.
		if err := t.halt("the runtime half of the stop barrier"); err != nil {
			return err
		}
		st, err := runtime.Barrier(t.system, t.r.Runtime, runtime.OperationOf(t.scope, t.view.TaskID), RuntimeStopReason)
		if err != nil {
			return fmt.Errorf("the stop barrier cannot settle the runtime's operation: %w", err)
		}
		if !st.Settled {
			t.res.Skipped = "the stop barrier waits for the runtime's operation to end (" + string(st.Operation.State) + ")"
			return nil
		}
	}
	if err := t.halt("the reconciliation of the task's open actions"); err != nil {
		return err
	}
	if _, err := t.r.Executor.Recover(t.agent, t.view.TaskID); err != nil {
		if _, ok := kernel.AsRejection(err); !ok {
			return err
		}
	}
	if err := t.halt(tskapi.CommandFinishStop); err != nil {
		return err
	}
	_, err := t.r.Tasks.FinishStop(t.system, tskapi.FinishStop{IdempotencyKey: commandKey(t.view, "finish_stop"), TaskID: t.view.TaskID,
		ExpectedVersion: t.view.TaskVersion})
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == tskapi.CodeExternalResultUnknown {
		t.res.Skipped = "the stop barrier waits for an open action"
		return nil
	}
	if err != nil {
		return err
	}
	t.res.Stopped = true
	return t.refresh()
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (t *turn) verifyGoal() error {
	if err := t.halt(tskapi.CommandVerifyGoal); err != nil {
		return err
	}
	_, err := t.r.Tasks.VerifyGoal(t.system, tskapi.VerifyGoal{IdempotencyKey: commandKey(t.view, "goal"), TaskID: t.view.TaskID,
		ExpectedVersion: t.view.TaskVersion})
	if err != nil {
		return err
	}
	t.res.Verified = true
	return t.refresh()
}

// exhausted pauses the task for a refused reservation: BUDGET_EXHAUSTED for calls or cost; an
// exhausted retry budget after an unavailable model or tool is TOOL_UNAVAILABLE (cause).
func (t *turn) exhausted(err error, retry bool, cause string) error {
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != codes.BudgetExhausted {
		return err
	}
	if retry && rej.Fields[0].Path == "/budget/max_retries" {
		return t.pause(cause, codes.ToolUnavailable+": still unavailable when the retries of the budget were used ("+reasonOf(err)+")",
			"The model service or tool answers again; the owner resumes the task or takes control (AI-INV-003, BC-AT26).")
	}
	return t.pause(tskapi.PauseBudgetExhausted, reasonOf(err),
		"The owner reviews the spend, raises the budget (task.raise_budget) and resumes the task, or takes control or closes it (AI-INV-003).")
}

// pause pauses the task as RunnerActor for cause, naming the code, the spend and the condition to
// resume (AI-INV-003: 暂停并记录原因、成本与恢复条件). A task without a budget of its own is told the one
// its calls were counted under, which a person can then see and raise.
func (t *turn) pause(cause, why, condition string) error {
	if err := t.halt("the pause (" + cause + ")"); err != nil {
		return err
	}
	reason := "paused by the agent runner: " + why
	var budget *tskapi.Budget
	if spend, ok, err := t.r.Evidence.Spend(t.agent, t.view.TaskID); err == nil && ok {
		if t.view.Budget == nil {
			budget = spend.Limits.Budget()
		}
		reason += fmt.Sprintf("; spent %d model calls, %d tool calls, %d retries, %d tokens, cost %s settled", spend.ModelCalls,
			spend.ToolCalls, spend.Retries, spend.Tokens, spend.Settled)
		if spend.UnknownCalls > 0 {
			// Named apart and as what it is: an assumption, not a cost the provider reported.
			reason += fmt.Sprintf(", %s assumed for %d calls of unknown outcome", spend.Assumed, spend.UnknownCalls)
		}
		reason += fmt.Sprintf(" and %s open", spend.Open)
		if spend.Limits.MaxCost != nil {
			reason += " of " + spend.Limits.MaxCost.String()
		}
		reason += fmt.Sprintf(" (limits %d model calls, %d retries, %s budget)", spend.Limits.MaxModelCalls, spend.Limits.MaxRetries, spend.Limits.Source)
	}
	_, err := t.r.Tasks.PauseTask(t.system, tskapi.PauseTask{IdempotencyKey: commandKey(t.view, "pause."+cause), TaskID: t.view.TaskID,
		ExpectedVersion: t.view.TaskVersion, Cause: cause, Reason: bounded(reason, tskapi.MaxReason), ResponsibleID: t.view.OwnerID,
		ResumeCondition: bounded(condition, tskapi.MaxReason), Budget: budget})
	if err != nil {
		return err
	}
	t.res.Paused = cause
	return t.refresh()
}

// facts is the user message of a turn: the task as TSK and the owning contexts record it now — not
// a stored conversation (decision E-6; baseline 17.3: a turn is a replan over what happened).
//
// The source: a task that names an EVD source (evd_source) gets that source's text, read as the
// agent and cut at 2000 characters (source_text; source_truncated and source_sha256 when cut). A
// task that names an uploaded file (evd_file, S4 G2) is told the file (source_file_id); it has no
// text until the task registered the file's extract — then registered_source_id names the source a
// committed source.register of the task created and source_text carries its text the same way.
//
// What a turn cannot see in the records it is told here (S4 G3):
//
//   - now, the platform's clock, so an instant a draft states (a quote's ExpiresAt) is one after it;
//   - arrivals, what the task was resumed with, oldest first, as TSK recorded each on the history
//     row of its task.resume (kind, id, version): the ready RFQ, the source of the customer's
//     reply, the verified acceptance; and what a person said on resuming it, marked as a person's,
//     alone or beside the source that arrived (arrivalFacts). A system's reason is never one;
//   - declined_requests, what a person declined of what the agent asked for (ai.proposal.decline), the
//     last maxDeclinedFacts, with the request as the agent made it, the person's reason and when; the
//     rules then say that none of them is asked again;
//   - refusals, the task's refused tool calls a new turn would otherwise repeat (refusalFacts):
//     tool, code, path, the member of the tool's arguments, what it needs and the values it takes,
//     the refusing context's static reason, and how often the refusal was met. They come from the
//     ledger of the task's calls (brant_ai.model_call), which has every refused tool call — the
//     gateway's and a read's too, which are no actions in TSK. A rejected action is therefore not
//     listed among the actions: its refusal says more.
func (t *turn) facts(actions []tskapi.ActionView) (string, error) {
	v := t.view
	type actionFact struct {
		Command    string `json:"command"`
		State      string `json:"state"`
		ObjectID   string `json:"object_id,omitempty"`
		RowVersion int64  `json:"row_version,omitempty"`
		Status     string `json:"status,omitempty"`
	}
	type grantFact struct {
		Command  string `json:"command"`
		ObjectID string `json:"object_id"`
		Version  int64  `json:"object_version"`
	}
	type declinedFact struct {
		Command    string          `json:"command"`
		ObjectID   string          `json:"object_id"`
		Version    int64           `json:"object_version"`
		Arguments  json.RawMessage `json:"arguments"`
		Reason     string          `json:"reason"`
		DeclinedAt string          `json:"declined_at"`
	}
	f := struct {
		TaskID             string            `json:"task_id"`
		Goal               string            `json:"goal"`
		Now                string            `json:"now"`
		Target             tskapi.Target     `json:"target"`
		Source             *tskapi.SourceRef `json:"source,omitempty"`
		SourceFileID       string            `json:"source_file_id,omitempty"`
		RegisteredSourceID string            `json:"registered_source_id,omitempty"`
		SourceText         string            `json:"source_text,omitempty"`
		SourceTruncated    bool              `json:"source_truncated,omitempty"`
		SourceSHA256       string            `json:"source_sha256,omitempty"`
		BoundQuote         string            `json:"bound_quote,omitempty"`
		Arrivals           []arrivalFact     `json:"arrivals,omitempty"`
		Actions            []actionFact      `json:"actions"`
		Refusals           []refusalNote     `json:"refusals,omitempty"`
		ApprovalGrants     []grantFact       `json:"approval_grants,omitempty"`
		Declined           []declinedFact    `json:"declined_requests,omitempty"`
		Industry           any               `json:"industry,omitempty"`
		Rules              string            `json:"rules"`
	}{TaskID: v.TaskID, Goal: v.GoalCode, Now: kernel.FormatTimestamp(t.r.Clock.Now()), Target: v.Target, Source: v.Source,
		Arrivals: arrivalFacts(v.History),
		Rules: "Use only the tools offered; their arguments are the members the tool's schema names, an unknown one left out. " +
			"Scope, actor, task, epoch and grants are the platform's. " +
			"Drafts are reviewed and made effective by people. Answer without a tool call when nothing is left for you to do; the platform then verifies the goal."}
	if v.Binding != nil && v.Binding.State == tskapi.BindingBound {
		f.BoundQuote = v.Binding.QuoteID
	}
	for _, a := range actions {
		if a.State == tskapi.ActionRejected {
			continue // told with its code, path and reason among the refusals
		}
		af := actionFact{Command: a.Target.Command, State: a.State}
		if a.Result != nil {
			af.ObjectID, af.RowVersion, af.Status = a.Result.ObjectID, a.Result.RowVersion, a.Result.Status
		}
		f.Actions = append(f.Actions, af)
	}
	calls, err := t.r.Evidence.Calls(t.agent, v.TaskID)
	if err != nil {
		return "", err
	}
	f.Refusals = t.refusalFacts(calls)
	grants, err := t.r.issuedGrants(t.agent, t.scope, t.dels)
	if err != nil {
		return "", err
	}
	for _, g := range grants {
		f.ApprovalGrants = append(f.ApprovalGrants, grantFact{Command: g.Command, ObjectID: g.ObjectID, Version: g.ObjectVersion})
	}
	proposed, err := t.r.proposals().OfTask(t.agent, v.TaskID)
	if err != nil {
		return "", err
	}
	declined := slices.DeleteFunc(proposed, func(p proposal.Proposal) bool { return p.Status != proposal.StatusDeclined })
	slices.SortStableFunc(declined, func(a, b proposal.Proposal) int { return a.SettledAt.Compare(b.SettledAt) })
	for _, p := range declined[max(0, len(declined)-maxDeclinedFacts):] {
		f.Declined = append(f.Declined, declinedFact{Command: p.Command, ObjectID: p.ObjectID, Version: p.ObjectVersion, Arguments: p.Arguments,
			Reason: p.DeclineReason, DeclinedAt: kernel.FormatTimestamp(p.SettledAt)})
	}
	if len(declined) > 0 {
		f.Rules += " A person declined each of declined_requests: do not ask for it again; what you ask for next answers the reason."
	}
	if v.Source != nil && v.Source.Kind == tskapi.SourceFile {
		f.SourceFileID = v.Source.ID
	}
	if t.r.Sources != nil && v.Source != nil {
		var src *evdapi.SourceView
		switch v.Source.Kind {
		case tskapi.SourceEVD:
			src, err = t.readSource(v.Source.ID)
		case tskapi.SourceFile:
			if src, err = t.registeredExtract(actions); src != nil {
				f.RegisteredSourceID = src.SourceID
			}
		}
		if err != nil {
			return "", err
		}
		if src != nil {
			// The full extract is source.get. The fact carries a bounded excerpt so a turn stays
			// within what one model call can hold (S4 G1).
			text, cut := clipRunes(src.ContentText, 2000)
			f.SourceText = text
			if cut {
				f.SourceTruncated = true
				f.SourceSHA256 = src.ContentSHA256
			}
		}
	}
	if p := t.p.industry; p != nil && p.Context != nil {
		// What the platform read for the agent of the industry's records, with its freshness
		// (context.provider.v1): read now, as the agent, on every turn.
		if f.Industry, err = p.Context(t.agent, v, t.r.Clock.Now()); err != nil {
			return "", err
		}
	}
	raw, err := json.Marshal(f)
	return string(raw), err
}

// maxArrivalFacts bounds the arrivals a turn's facts carry: the last five objects, and beside them
// the last five words of people that came with none. A Q01 task is resumed on the ready RFQ, the
// activated quote, the customer's reply and the verified acceptance; five keeps the reply and the
// acceptance in sight until the order is prepared, however often people spoke.
const maxArrivalFacts = 5

// arrivalFact is one resume of the task as the agent is told it. Instruction is what the person who
// resumed the task said, From then "person".
type arrivalFact struct {
	Kind        string `json:"kind,omitempty"`
	ID          string `json:"id,omitempty"`
	Version     int64  `json:"version,omitempty"`
	From        string `json:"from,omitempty"`
	Instruction string `json:"instruction,omitempty"`
}

// arrivalFacts lists the resumes of history the agent is told, oldest first. The runner's own resume
// on an approval grant or a decline is not news to the agent: the grant is listed among the approval
// grants while it is issued, the decline among the declined requests.
func arrivalFacts(history []tskapi.TransitionView) []arrivalFact {
	var out []arrivalFact
	objects, words := 0, 0
	for _, h := range slices.Backward(history) {
		if h.Command != tskapi.CommandResume {
			continue
		}
		var a arrivalFact
		if h.Arrival != nil && h.Arrival.Kind != ArrivalApprovalGrant && h.Arrival.Kind != ArrivalProposalDeclined {
			a.Kind, a.ID, a.Version = h.Arrival.Kind, h.Arrival.ID, h.Arrival.Version
		}
		if h.Actor.Kind == kernel.ActorHuman {
			a.From, a.Instruction = "person", h.Reason
		}
		n := &objects
		if a.Kind == "" {
			n = &words
		}
		if a == (arrivalFact{}) || *n == maxArrivalFacts {
			continue
		}
		*n++
		out = append(out, a)
	}
	slices.Reverse(out)
	return out
}

// maxDeclinedFacts bounds the declined requests a turn's facts carry. A request a person declines
// pauses the task each time, so five are more than an owner lets an agent collect.
const maxDeclinedFacts = 5

// commandKey is the runner's idempotency key of a TSK command on a task at the version it saw.
func commandKey(v tskapi.TaskView, what string) string {
	return "ar." + IntentOf(v.TaskID, what, "", fmt.Sprint(v.TaskVersion))[3:]
}

func withPrincipal(ctx context.Context, kind kernel.ActorKind, id string, scope kernel.Scope) (context.Context, error) {
	actor, err := kernel.NewActorRef(kind, id)
	if err != nil {
		return nil, err
	}
	return identity.WithPrincipal(ctx, identity.Principal{Actor: actor, Scope: scope})
}

func actorID(ctx context.Context) string {
	p, _ := identity.FromContext(ctx)
	return p.Actor.ID
}

// answerOf is what the model sees of a step's receipt.
func answerOf(r Receipt) string {
	a := map[string]any{"ok": true, "receipt": r.Stage, "replayed": r.Replayed}
	switch {
	case r.Stored != nil:
		a["object_id"], a["row_version"], a["status"] = r.Stored.ObjectID, r.Stored.RowVersion, r.Stored.Status
	case r.Result != nil:
		a["object_id"], a["row_version"], a["status"] = r.Result.ObjectID, r.Result.RowVersion, r.Result.Status
	}
	raw, _ := json.Marshal(a)
	return string(raw)
}

func errorCode(err error) string {
	if rej, ok := kernel.AsRejection(err); ok {
		return rej.Code
	}
	if errors.Is(err, model.ErrUnavailable) {
		return codes.ToolUnavailable
	}
	return "INTERNAL"
}

func reasonOf(err error) string {
	code := errorCode(err)
	if rej, ok := kernel.AsRejection(err); ok && len(rej.Fields) > 0 {
		return code + " at " + rej.Fields[0].Path
	}
	return code
}

func auditName(name string) string {
	if len(name) <= 64 && tskapi.CommandName(name) {
		return name
	}
	return "invalid"
}

func hashJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return executionevidence.SHA256Hex(raw)
}

// note is what an agent said as a transition of the task keeps it: one line of at most MaxReason
// characters, "" for an answer without words.
func note(said string) string {
	words := strings.FieldsFunc(strings.ToValidUTF8(said, ""), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	return bounded(strings.Join(words, " "), tskapi.MaxReason)
}

func bounded(s string, max int) string {
	text, _ := clipRunes(s, max)
	return text
}

func clipRunes(s string, max int) (string, bool) {
	if utf8.RuneCountInString(s) <= max {
		return s, false
	}
	return string([]rune(s)[:max]), true
}
