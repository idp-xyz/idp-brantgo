package executionevidence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-bento-go/application"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/codes"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Kinds of a ledger row.
const (
	KindModel = "model"
	KindTool  = "tool"
)

// States of a ledger row.
const (
	StateReserved    = "reserved"
	StateSucceeded   = "succeeded"
	StateFailed      = "failed"
	StateUnavailable = "unavailable"
	StateUnknown     = "unknown"
	// StateWaiting is a tool call that did not run because it waits for a person's approval grant
	// (S4 G1, D1 finding 5). It is not a refusal: CodeWaitingApproval names the wait, and a refusal
	// stays state failed with its own code.
	StateWaiting = "waiting"
	// CodeWaitingApproval is the ledger code of StateWaiting. It is not an error-catalog rejection.
	CodeWaitingApproval = "WAITING_APPROVAL"
)

// What a call of unknown outcome is charged (owner decision 2026-12-10; product baseline 17.4
// "未知费用留待对账…标识为估算…实际推理与工具费用全部计量", 17.2 and 18.2 "不把超时当未发生"; AI-INV-003;
// migrations/ai/000007).
//
// A call is settled unknown when its request was sent, or may have been, and its answer was not
// read whole — or when the runner that made it ended without recording what came of it. The system
// cannot find out afterwards whether the provider did the work and charged: the request carries no
// identifier the provider could be asked about and the provider offers no such question. The system
// reconciles no such call later, so the rule is applied when it is recorded:
//
//	the task pays for the call as if it ran — one of its allowed model calls and the cost reserved
//	for it — from then on, until a person corrects it. The system gives nothing back, whatever the
//	cause, the runner's own stop included.
//
// The charge is an assumption and the row says so: it stays StateUnknown with no cost, and records
// its cause, ChargeAssumedReservation, RuleUnknownCharge and when the assumption was made. Spend
// counts it as Assumed, apart from what is settled at a known cost and from what is still open.
//
// Nothing settles a call out of unknown: Settle refuses it and so does the table's guard. A person who
// holds the provider's bill or log states beside the call what it shows (CommandCorrect,
// correction.go), and that takes the assumption's place in what the task has used.
const (
	// RuleUnknownCharge names the rule on every row it charged.
	RuleUnknownCharge = "ai.unknown_call_charge.v1"
	// ChargeAssumedReservation is the basis of the charge of an unknown call: its reservation, by
	// assumption, not a cost the provider reported.
	ChargeAssumedReservation = "assumed_reservation"

	// CauseTimeout: the client's deadline passed without an answer.
	CauseTimeout = "timeout"
	// CauseStop: the runner's stop cut the call while the model was answering.
	CauseStop = "stop"
	// CauseIncompleteAnswer: the request was sent and the answer broke off or could not be read.
	CauseIncompleteAnswer = "incomplete_answer"
	// CauseInterrupted: the call was reserved and the runner that made it never settled it — it was
	// killed, or its settlement failed. SettleInterrupted records it once the call can no longer be
	// in flight (its own deadline, Call.SettleBy, has passed); Settle does not take it.
	CauseInterrupted = "interrupted"
	// CauseNotRecorded is the cause of a call settled unknown before migrations/ai/000007: the ledger
	// did not keep it then. Only that migration writes it.
	CauseNotRecorded = "not_recorded"
)

// Reservation asks for one model or tool call of a task before it is made. Retry marks a call that
// repeats an unavailable one (it counts against MaxRetries). A model call names its profile and the
// SHA-256 of the prompt template; a tool call the command the model asked for ("invalid" when the
// name is not shaped like a command).
type Reservation struct {
	TaskID      string
	TaskVersion int64
	Kind        string
	Retry       bool
	Bundle      Ref
	Profile     *ModelProfile // model calls
	PromptSHA   string        // model calls
	ToolCommand string        // tool calls
	// SettleWithin is how long after the reservation the caller may still settle a model call
	// itself: the longest the call can take and what its settlement may add, at most
	// MaxSettleWithin. The ledger records the deadline with the reservation (Call.SettleBy); a call
	// still reserved past it was never settled by its runner (SettleInterrupted). Zero: no deadline
	// is recorded.
	SettleWithin time.Duration
}

// MaxSettleWithin is the longest a model call's deadline may lie after its reservation (the table's
// check, migrations/ai/000007): a deadline that never comes would leave the call reserved for ever.
const MaxSettleWithin = 24 * time.Hour

// Outcome settles a reserved call. A model call reports what the provider returned; Cost is the
// actual cost (nil: unknown, then State must be unknown and UnknownCause says why: CauseTimeout,
// CauseStop or CauseIncompleteAnswer; the call is then charged its reservation by assumption,
// RuleUnknownCharge). Code is the refusal or failure code
// (failed, unavailable). RefusalPath and RefusalReason are a refused tool call's (state failed; S4
// G3): the request member the rejection points at and the reason the refusing context stated. The
// ledger keeps a path only of plain pointer characters (RefusalPathOK) and whatever reason its
// caller hands it, which is a static text of the product (capability.StatedReason) or nothing.
type Outcome struct {
	State         string
	ModelReturned string
	InputSHA256   string
	OutputSHA256  string
	InputTokens   *int64
	OutputTokens  *int64
	Latency       time.Duration
	FinishReason  string
	ActionID      string
	Code          string
	RefusalPath   string
	RefusalReason string
	Cost          *kernel.Money
	UnknownCause  string
}

// refusalPath is the form of a refusal's path the ledger keeps: a JSON Pointer of the characters
// the contracts' member names and indexes use, at most 200. A path that carries anything else —
// a member name a model made up — is not kept.
var refusalPath = regexp.MustCompile(`^/[A-Za-z0-9_.:~/-]{0,199}$`)

// RefusalPathOK reports whether the ledger keeps path as a refusal's path.
func RefusalPathOK(path string) bool { return refusalPath.MatchString(path) }

// Call is one row of the ledger.
type Call struct {
	CallID         string
	TaskID         string
	Seq            int
	Kind           string
	Retry          bool
	State          string
	ActorID        string
	TaskVersion    int64
	Bundle         Ref
	ProfileID      string
	Provider       string
	ModelRequested string
	PromptSHA256   string
	ToolCommand    string
	Reserved       kernel.Money
	ReservedAt     time.Time
	SettleBy       time.Time // a model call's own deadline (Reservation.SettleWithin); zero: none recorded
	ModelReturned  string
	InputSHA256    string
	OutputSHA256   string
	InputTokens    *int64
	OutputTokens   *int64
	LatencyMS      *int64
	FinishReason   string
	ActionID       string
	Code           string
	RefusalPath    string
	RefusalReason  string
	Cost           *kernel.Money
	SettledAt      time.Time
	// The assumed charge of a call of unknown outcome (RuleUnknownCharge): why its outcome is
	// unknown, the basis and the rule of the charge and when the assumption was made. Empty and
	// zero for every other call.
	UnknownCause string
	ChargeBasis  string
	ChargeRule   string
	AssumedAt    time.Time
	// Correction is what a person stated of a call of unknown outcome; nil: nobody did.
	Correction *Correction
}

// AssumedCharge returns what a call of unknown outcome was charged by assumption: its reservation
// (RuleUnknownCharge), which counts until a person corrects it (Correction). ok is false for every
// other call: one still reserved is open, and one of a known outcome has its cost.
func (c Call) AssumedCharge() (charge kernel.Money, ok bool) {
	if c.State != StateUnknown {
		return kernel.Money{}, false
	}
	return c.Reserved, true
}

// Spend is what a task has used of its budget: its limits, the model calls, tool calls and retries
// reserved so far (whatever their outcome), and its cost in three parts that are never mixed —
// Settled, the known cost of the calls of a known outcome and of the CorrectedCalls calls whose cost a
// person stated (Correction); Assumed, the reservations of the UnknownCalls calls whose outcome is
// unknown and nobody corrected, charged by assumption (RuleUnknownCharge); Open, the reservations of the
// calls not yet settled.
type Spend struct {
	Limits         Limits
	ModelCalls     int
	ToolCalls      int
	Retries        int
	UnknownCalls   int
	CorrectedCalls int
	Settled        kernel.Money
	Assumed        kernel.Money
	Open           kernel.Money
	Tokens         int64
}

// Total returns the cost counted against the budget: settled plus assumed plus open.
func (s Spend) Total() kernel.Money {
	t, _ := s.Settled.Add(s.Assumed)
	t, _ = t.Add(s.Open)
	return t
}

// Ledger records bundles, budgets and calls in brant_ai, on the AI layer's transaction owner, in the
// scope of the Principal of each call.
type Ledger struct {
	DB    *bentopg.DB
	Clock application.Clock
}

func (l Ledger) within(ctx context.Context, fn func(context.Context, bentopg.Executor, identity.Principal) error) error {
	p, err := identity.FromContext(ctx)
	if err != nil {
		return err
	}
	return policy.WithinScope(ctx, l.DB, p.Scope, func(ctx context.Context, exec bentopg.Executor) error {
		return fn(ctx, exec, p)
	})
}

// PutBundle records b in the caller's scope once and returns its reference; recording the same
// bundle again changes nothing.
func (l Ledger) PutBundle(ctx context.Context, b Bundle) (Ref, error) {
	raw, err := b.Canonical()
	if err != nil {
		return Ref{}, err
	}
	ref, err := b.Ref()
	if err != nil {
		return Ref{}, err
	}
	// plugins_json restates the plugins member of the content (migrations/ai/000006): the column's
	// CHECK holds it to the hashed document, so it can be read and indexed but never differ.
	plugins, err := pluginsJSON(raw)
	if err != nil {
		return Ref{}, err
	}
	err = l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		_, err := exec.Exec(ctx, `INSERT INTO brant_ai.execution_bundle (tenant_id, company_id, bundle_id, sha256, content, plugins_json,
			recorded_by_id, recorded_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT DO NOTHING`, string(p.Scope.Tenant),
			string(p.Scope.Company), ref.BundleID, ref.SHA256, string(raw), plugins, p.Actor.ID, kernel.Instant(l.Clock.Now()))
		return err
	})
	return ref, err
}

// pluginsJSON returns the plugins member of a bundle's canonical JSON as stored in plugins_json:
// the array as the canonical JSON writes it, or [] for a bundle that names no plugin.
func pluginsJSON(canonical []byte) (string, error) {
	var doc struct {
		Plugins json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(canonical, &doc); err != nil {
		return "", err
	}
	if len(doc.Plugins) == 0 {
		return "[]", nil
	}
	return string(doc.Plugins), nil
}

// GetBundle returns the bundle ref names as recorded in the caller's scope, or nil.
func (l Ledger) GetBundle(ctx context.Context, ref Ref) (*Bundle, error) {
	var out *Bundle
	err := l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		var err error
		out, err = LoadBundle(ctx, exec, p.Scope, ref)
		return err
	})
	return out, err
}

// LoadBundle reads a recorded bundle through exec; nil when there is none. The content's SHA-256 is
// checked against its reference.
func LoadBundle(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ref Ref) (*Bundle, error) {
	var raw string
	err := exec.QueryRow(ctx, `SELECT content::text FROM brant_ai.execution_bundle WHERE tenant_id = $1 AND company_id = $2
		AND bundle_id = $3 AND sha256 = $4`, string(scope.Tenant), string(scope.Company), ref.BundleID, ref.SHA256).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b Bundle
	if err = json.Unmarshal([]byte(raw), &b); err != nil {
		return nil, err
	}
	got, err := b.Ref()
	if err != nil {
		return nil, fmt.Errorf("executionevidence: bundle %s/%s: %w", ref.BundleID, ref.SHA256, err)
	}
	if got != ref {
		return nil, fmt.Errorf("executionevidence: bundle %s/%s does not hash to its reference", ref.BundleID, ref.SHA256)
	}
	return &b, nil
}

// Reserve records a call of a task before it is made, under the task's budget (AI-INV-003; baseline
// 17.4): the budget row is created with limits on the task's first reservation and locked FOR UPDATE
// for every later one, so concurrent reservations of a task are counted one after the other and
// never exceed it. A limit the task's budget has meanwhile been raised to (task.raise_budget) counts
// from this reservation on; the row never holds a lower one. Refusals, BUDGET_EXHAUSTED at the limit
// that is used up:
//
//   - a model call beyond max_model_calls (/budget/max_model_calls);
//   - a retry beyond max_retries (/budget/max_retries);
//   - a reservation that would take the settled, assumed and open cost beyond the cost cap
//     (/budget/max_cost), or a model whose prices are in another currency (/budget/max_cost/currency).
//
// Every call reserved counts, whatever became of it: a call of unknown outcome keeps its place among
// the model calls for good and its reservation among the cost until a person corrects it
// (RuleUnknownCharge).
//
// The caller's actor is recorded as the call's actor.
func (l Ledger) Reserve(ctx context.Context, limits Limits, r Reservation) (Call, error) {
	if err := r.check(); err != nil {
		return Call{}, err
	}
	reserve := zero(limits.Currency)
	if r.Kind == KindModel {
		var err error
		if reserve, err = r.Profile.Reservation(limits.Currency); err != nil {
			return Call{}, codes.Reject(codes.BudgetExhausted, "/budget/max_cost/currency")
		}
	}
	var out Call
	err := l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		stored, err := lockBudget(ctx, exec, p.Scope, r.TaskID, limits, l.Clock.Now())
		if err != nil {
			return err
		}
		spend, seq, err := spendOf(ctx, exec, p.Scope, r.TaskID, stored)
		if err != nil {
			return err
		}
		switch {
		case r.Kind == KindModel && spend.ModelCalls+1 > stored.MaxModelCalls:
			return codes.Reject(codes.BudgetExhausted, "/budget/max_model_calls")
		case r.Retry && spend.Retries+1 > stored.MaxRetries:
			return codes.Reject(codes.BudgetExhausted, "/budget/max_retries")
		}
		if stored.MaxCost != nil {
			after, err := spend.Total().Add(reserve)
			if err != nil {
				return err
			}
			if c, err := after.Cmp(*stored.MaxCost); err != nil || c > 0 {
				return codes.Reject(codes.BudgetExhausted, "/budget/max_cost")
			}
		}
		out = Call{CallID: CallID(r.TaskID, seq+1), TaskID: r.TaskID, Seq: seq + 1, Kind: r.Kind, Retry: r.Retry, State: StateReserved,
			ActorID: p.Actor.ID, TaskVersion: r.TaskVersion, Bundle: r.Bundle, ToolCommand: r.ToolCommand, Reserved: reserve,
			ReservedAt: kernel.Instant(l.Clock.Now())}
		var settleBy *time.Time
		if r.Kind == KindModel {
			out.ProfileID, out.Provider, out.ModelRequested, out.PromptSHA256 = r.Profile.ProfileID, r.Profile.Provider, r.Profile.Model, r.PromptSHA
			if r.SettleWithin > 0 {
				out.SettleBy = kernel.Instant(out.ReservedAt.Add(r.SettleWithin))
				settleBy = &out.SettleBy
			}
		}
		_, err = exec.Exec(ctx, `INSERT INTO brant_ai.model_call (tenant_id, company_id, call_id, task_id, seq, kind, retry, state, actor_id,
			task_version, bundle_id, bundle_sha256, profile_id, provider, model_requested, prompt_sha256, tool_command, currency, minor_units,
			reserved_minor, reserved_at, settle_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, nullif($13, ''), nullif($14, ''),
			nullif($15, ''), nullif($16, ''), nullif($17, ''), $18, $19, $20::numeric, $21, $22)`,
			string(p.Scope.Tenant), string(p.Scope.Company), out.CallID, out.TaskID, out.Seq, out.Kind, out.Retry, out.State, out.ActorID,
			out.TaskVersion, out.Bundle.BundleID, out.Bundle.SHA256, out.ProfileID, out.Provider, out.ModelRequested, out.PromptSHA256,
			out.ToolCommand, reserve.Currency().Code(), reserve.Currency().MinorUnits(), reserve.MinorString(), out.ReservedAt, settleBy)
		return err
	})
	return out, err
}

func (r Reservation) check() error {
	bad := func(what string) error { return fmt.Errorf("%w: reservation: %s", ErrInvalid, what) }
	switch {
	case !kernel.ValidIdentifier(r.TaskID) || r.TaskVersion < 1:
		return bad("task")
	case !kernel.ValidIdentifier(r.Bundle.BundleID) || !hex64(r.Bundle.SHA256):
		return bad("bundle")
	case r.Kind == KindModel && (r.Profile == nil || !hex64(r.PromptSHA) || r.ToolCommand != ""):
		return bad("a model call names its profile and prompt template")
	case r.Kind == KindTool && (r.Profile != nil || r.ToolCommand == ""):
		return bad("a tool call names its command")
	case r.Kind != KindModel && r.Kind != KindTool:
		return bad("kind")
	case r.SettleWithin < 0 || (r.SettleWithin > 0 && r.Kind != KindModel):
		return bad("only a model call has a deadline for its settlement")
	case r.SettleWithin > MaxSettleWithin:
		return bad("the deadline for the settlement is more than a day after the reservation")
	}
	if r.Profile != nil {
		return r.Profile.Validate()
	}
	return nil
}

// CallID returns the ID of the seq-th call of task.
func CallID(task string, seq int) string {
	sum := sha256.Sum256([]byte("brant.ai.call\x1f" + task + "\x1f" + strconv.Itoa(seq)))
	return "aic." + hex.EncodeToString(sum[:20])
}

// Settle records the outcome of a reserved call, once. An unknown outcome (Outcome.UnknownCause) is
// final here: the row records the assumed charge (RuleUnknownCharge), and nobody settles a call out of
// unknown. What a person finds out later is a correction beside it (CommandCorrect).
func (l Ledger) Settle(ctx context.Context, callID string, o Outcome) (Call, error) {
	if err := o.check(); err != nil {
		return Call{}, err
	}
	var out Call
	err := l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		calls, err := loadCalls(ctx, exec, p.Scope, `call_id = $3 FOR UPDATE OF c`, callID)
		if err != nil {
			return err
		}
		if len(calls) == 0 {
			return fmt.Errorf("executionevidence: no call %s", callID)
		}
		c := calls[0]
		if c.State != StateReserved {
			return &SettledError{CallID: callID, State: c.State, UnknownCause: c.UnknownCause}
		}
		cost := ""
		if o.Cost != nil {
			if o.Cost.Currency() != c.Reserved.Currency() {
				return ErrCurrency
			}
			cost = o.Cost.MinorString()
		}
		var latency *int64
		if o.Latency > 0 || o.State == StateSucceeded {
			ms := o.Latency.Milliseconds()
			latency = &ms
		}
		// The assumed charge is written with the settlement to unknown, in the one statement, its time
		// the settlement's (the table's guard and its check take nothing else); a known outcome has
		// none of the four.
		basis, rule := "", ""
		if o.State == StateUnknown {
			basis, rule = ChargeAssumedReservation, RuleUnknownCharge
		}
		now := kernel.Instant(l.Clock.Now())
		_, err = exec.Exec(ctx, `UPDATE brant_ai.model_call SET state = $4, model_returned = nullif($5, ''), input_sha256 = nullif($6, ''),
			output_sha256 = nullif($7, ''), input_tokens = $8, output_tokens = $9, latency_ms = $10, finish_reason = nullif($11, ''),
			action_id = nullif($12, ''), code = nullif($13, ''), cost_minor = nullif($14, '')::numeric, settled_at = $15,
			refusal_path = nullif($16, ''), refusal_reason = nullif($17, ''),
			unknown_cause = nullif($18, ''), charge_basis = nullif($19, ''), charge_rule = nullif($20, ''),
			assumed_at = CASE WHEN $18 <> '' THEN $15::timestamptz END
			WHERE tenant_id = $1 AND company_id = $2 AND call_id = $3`, string(p.Scope.Tenant), string(p.Scope.Company), callID,
			o.State, o.ModelReturned, o.InputSHA256, o.OutputSHA256, o.InputTokens, o.OutputTokens, latency, o.FinishReason, o.ActionID,
			o.Code, cost, now, o.RefusalPath, o.RefusalReason, o.UnknownCause, basis, rule)
		if err != nil {
			return err
		}
		calls, err = loadCalls(ctx, exec, p.Scope, `call_id = $3`, callID)
		if err == nil {
			out = calls[0]
		}
		return err
	})
	return out, err
}

// SettledError is a settlement of a call that is not reserved any more: it was settled before, and
// a call is settled once. UnknownCause is the cause of a call found unknown — CauseInterrupted when
// a turn took the call for one its runner would never settle (SettleInterrupted).
type SettledError struct {
	CallID       string
	State        string
	UnknownCause string
}

func (e *SettledError) Error() string {
	return fmt.Sprintf("executionevidence: call %s is already %s", e.CallID, e.State)
}

// SettleInterrupted settles the model calls of a task that are still reserved and can no longer be
// in flight as unknown, cause CauseInterrupted, charged by assumption (RuleUnknownCharge), and
// returns them. Such a call was never settled by the runner that made it: the process was killed
// during the call or before it recorded the outcome, or its settlement failed. Whether the provider
// served it cannot be learned, and until it is settled the row looks like a call in flight for ever.
// The task's budget does not move: the call and its reservation were counted as open and are
// counted as assumed.
//
// No longer in flight, at now: the call's own deadline has passed (Call.SettleBy, which its runner
// stated with the reservation); or, for a call without one, the reservation is older than
// unstamped — the caller's own bound for such calls; zero takes none of them.
//
// Should a runner settle its call after all — its clock is far behind, or it was held up past its
// own deadline — its settlement finds the call already unknown and is refused (SettledError), as
// any second settlement is: the row keeps the assumed charge. Each call is settled by one
// statement or by none, whatever runs beside it.
func (l Ledger) SettleInterrupted(ctx context.Context, taskID string, now time.Time, unstamped time.Duration) ([]Call, error) {
	var out []Call
	err := l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		settled := kernel.Instant(l.Clock.Now())
		rows, err := exec.Query(ctx, `UPDATE brant_ai.model_call SET state = $4, code = $5, settled_at = $6, unknown_cause = $7,
			charge_basis = $8, charge_rule = $9, assumed_at = $6
			WHERE tenant_id = $1 AND company_id = $2 AND task_id = $3 AND kind = $10 AND state = $11
				AND (settle_by < $12 OR (settle_by IS NULL AND $13 AND reserved_at < $14))
			RETURNING call_id`, string(p.Scope.Tenant), string(p.Scope.Company), taskID, StateUnknown, codes.ToolUnavailable, settled,
			CauseInterrupted, ChargeAssumedReservation, RuleUnknownCharge, KindModel, StateReserved, kernel.Instant(now), unstamped > 0,
			kernel.Instant(now.Add(-unstamped)))
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(ids) == 0 {
			return err
		}
		calls, err := LoadCalls(ctx, exec, p.Scope, taskID)
		if err != nil {
			return err
		}
		for _, c := range calls {
			if slices.Contains(ids, c.CallID) {
				out = append(out, c)
			}
		}
		return nil
	})
	return out, err
}

func (o Outcome) check() error {
	bad := func(what string) error { return fmt.Errorf("%w: outcome: %s", ErrInvalid, what) }
	switch o.State {
	case StateSucceeded, StateFailed, StateUnavailable, StateWaiting:
		if o.Cost == nil {
			return bad("a known outcome has a known cost")
		}
	case StateUnknown:
		if o.Cost != nil {
			return bad("an unknown outcome has no cost")
		}
		if o.UnknownCause != CauseTimeout && o.UnknownCause != CauseStop && o.UnknownCause != CauseIncompleteAnswer {
			return bad("an unknown outcome names its cause: " + CauseTimeout + ", " + CauseStop + " or " + CauseIncompleteAnswer)
		}
	default:
		return bad("state " + o.State)
	}
	if o.State != StateUnknown && o.UnknownCause != "" {
		return bad("only an unknown outcome has a cause of being unknown")
	}
	if (o.State == StateFailed || o.State == StateUnavailable) && o.Code == "" {
		return bad("a failed or unavailable call has a code")
	}
	if o.State == StateWaiting && o.Code != CodeWaitingApproval {
		return bad("a wait is " + CodeWaitingApproval)
	}
	switch {
	case (o.RefusalPath != "" || o.RefusalReason != "") && o.State != StateFailed:
		return bad("only a refused call has a refusal's path and reason")
	case o.RefusalPath != "" && !RefusalPathOK(o.RefusalPath):
		return bad("the refusal's path is not a plain pointer")
	case utf8.RuneCountInString(o.RefusalReason) > 200:
		return bad("the refusal's reason is longer than 200 characters")
	}
	if o.Cost != nil && o.Cost.Sign() < 0 {
		return bad("negative cost")
	}
	return nil
}

// Calls returns the calls of a task in order.
func (l Ledger) Calls(ctx context.Context, taskID string) ([]Call, error) {
	var out []Call
	err := l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		var err error
		out, err = LoadCalls(ctx, exec, p.Scope, taskID)
		return err
	})
	return out, err
}

// LoadCalls reads the calls of a task through exec, in order.
func LoadCalls(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, taskID string) ([]Call, error) {
	return loadCalls(ctx, exec, scope, `task_id = $3 ORDER BY seq`, taskID)
}

// Spend returns what a task has used of its budget; ok is false before its first reservation.
func (l Ledger) Spend(ctx context.Context, taskID string) (Spend, bool, error) {
	var out Spend
	var ok bool
	err := l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		limits, found, err := loadBudget(ctx, exec, p.Scope, taskID, "")
		if err != nil || !found {
			return err
		}
		ok = true
		out, _, err = spendOf(ctx, exec, p.Scope, taskID, limits)
		return err
	})
	return out, ok, err
}

func zero(c kernel.Currency) kernel.Money {
	m, _ := kernel.NewMoney(c, 0)
	return m
}

// lockBudget creates the task's budget with limits when it has none, locks it FOR UPDATE and raises it
// to the limits that are higher (Limits.Raised); it returns the limits it then holds.
func lockBudget(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, task string, limits Limits, now time.Time) (Limits, error) {
	if limits.MaxModelCalls < 1 || limits.MaxRetries < 0 || limits.Currency.IsZero() || (limits.Source != "task" && limits.Source != "runner") {
		return Limits{}, fmt.Errorf("%w: limits %+v", ErrInvalid, limits)
	}
	maxCost := ""
	if limits.MaxCost != nil {
		if limits.MaxCost.Currency() != limits.Currency {
			return Limits{}, fmt.Errorf("%w: the cost cap is not in the budget's currency", ErrInvalid)
		}
		maxCost = limits.MaxCost.MinorString()
	}
	if _, err := exec.Exec(ctx, `INSERT INTO brant_ai.task_budget (tenant_id, company_id, task_id, max_model_calls, max_retries, currency,
		minor_units, max_cost_minor, source, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, '')::numeric, $9, $10)
		ON CONFLICT DO NOTHING`, string(scope.Tenant), string(scope.Company), task, limits.MaxModelCalls, limits.MaxRetries,
		limits.Currency.Code(), limits.Currency.MinorUnits(), maxCost, limits.Source, kernel.Instant(now)); err != nil {
		return Limits{}, err
	}
	stored, _, err := loadBudget(ctx, exec, scope, task, " FOR UPDATE")
	if err != nil {
		return Limits{}, err
	}
	limits, raised := stored.Raised(limits)
	if !raised {
		return stored, nil
	}
	if maxCost = ""; limits.MaxCost != nil {
		maxCost = limits.MaxCost.MinorString()
	}
	_, err = exec.Exec(ctx, `UPDATE brant_ai.task_budget SET max_model_calls = $4, max_retries = $5, max_cost_minor = nullif($6, '')::numeric,
		source = $7 WHERE tenant_id = $1 AND company_id = $2 AND task_id = $3`, string(scope.Tenant), string(scope.Company), task,
		limits.MaxModelCalls, limits.MaxRetries, maxCost, limits.Source)
	return limits, err
}

const selectBudget = `SELECT task_id, max_model_calls, max_retries, currency, minor_units, max_cost_minor::text, source
	FROM brant_ai.task_budget WHERE tenant_id = $1 AND company_id = $2 AND `

func loadBudget(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, task, lock string) (Limits, bool, error) {
	_, l, err := scanBudget(exec.QueryRow(ctx, selectBudget+`task_id = $3`+lock, string(scope.Tenant), string(scope.Company), task))
	if errors.Is(err, pgx.ErrNoRows) {
		return Limits{}, false, nil
	}
	return l, err == nil, err
}

func scanBudget(row pgx.Row) (task string, l Limits, err error) {
	var code string
	var units int
	var maxCost *string
	if err = row.Scan(&task, &l.MaxModelCalls, &l.MaxRetries, &code, &units, &maxCost, &l.Source); err != nil {
		return "", Limits{}, err
	}
	if l.Currency, err = kernel.NewCurrency(code, units); err != nil {
		return "", Limits{}, err
	}
	if maxCost != nil {
		m, err := minor(l.Currency, *maxCost)
		if err != nil {
			return "", Limits{}, err
		}
		l.MaxCost = &m
	}
	return task, l, nil
}

// TaskSpend is what task TaskID has used of its budget.
type TaskSpend struct {
	TaskID string
	Spend
}

// LoadSpends reads through exec what each of tasks has used of its budget, in the order of their IDs;
// a task without a budget (no call was ever reserved for it) is absent.
func LoadSpends(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, tasks []string) ([]TaskSpend, error) {
	rows, err := exec.Query(ctx, selectBudget+`task_id = ANY($3::text[]) ORDER BY task_id`, string(scope.Tenant), string(scope.Company), tasks)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (TaskSpend, error) {
		task, limits, err := scanBudget(row)
		return TaskSpend{TaskID: task, Spend: Spend{Limits: limits}}, err
	})
	if err != nil {
		return nil, err
	}
	calls, err := loadCalls(ctx, exec, scope, `task_id = ANY($3::text[]) ORDER BY task_id, seq`, tasks)
	if err != nil {
		return nil, err
	}
	of := map[string][]Call{}
	for _, c := range calls {
		of[c.TaskID] = append(of[c.TaskID], c)
	}
	for i, t := range out {
		if out[i].Spend, _, err = sumCalls(of[t.TaskID], t.Limits); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// spendOf sums a task's calls under limits and returns the highest sequence number.
func spendOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, task string, limits Limits) (Spend, int, error) {
	calls, err := LoadCalls(ctx, exec, scope, task)
	if err != nil {
		return Spend{}, 0, err
	}
	return sumCalls(calls, limits)
}

func sumCalls(calls []Call, limits Limits) (Spend, int, error) {
	var err error
	s := Spend{Limits: limits, Settled: zero(limits.Currency), Assumed: zero(limits.Currency), Open: zero(limits.Currency)}
	seq := 0
	for _, c := range calls {
		seq = max(seq, c.Seq)
		switch c.Kind {
		case KindModel:
			s.ModelCalls++
		case KindTool:
			s.ToolCalls++
		}
		if c.Retry {
			s.Retries++
		}
		in, out := c.InputTokens, c.OutputTokens
		if c.Correction != nil {
			in, out = c.Correction.InputTokens, c.Correction.OutputTokens
		}
		if in != nil {
			s.Tokens += *in
		}
		if out != nil {
			s.Tokens += *out
		}
		// The cost: what is known is settled, by the call's own settlement or a person's correction; an
		// unknown call's reservation is charged by assumption (RuleUnknownCharge), whenever it was
		// recorded; a call not yet settled holds its reservation.
		assumed, unknown := c.AssumedCharge()
		switch {
		case c.Cost != nil:
			s.Settled, err = s.Settled.Add(*c.Cost)
		case c.Correction != nil:
			s.CorrectedCalls++
			s.Settled, err = s.Settled.Add(c.Correction.Cost)
		case unknown:
			s.UnknownCalls++
			s.Assumed, err = s.Assumed.Add(assumed)
		default:
			s.Open, err = s.Open.Add(c.Reserved)
		}
		if err != nil {
			return Spend{}, 0, err
		}
	}
	return s, seq, nil
}

const selectCall = `SELECT call_id, task_id, seq, kind, retry, state, actor_id, task_version, bundle_id, bundle_sha256,
	coalesce(profile_id, ''), coalesce(provider, ''), coalesce(model_requested, ''), coalesce(prompt_sha256, ''), coalesce(tool_command, ''),
	currency, minor_units, reserved_minor::text, reserved_at, coalesce(model_returned, ''), coalesce(input_sha256, ''),
	coalesce(output_sha256, ''), c.input_tokens, c.output_tokens, latency_ms, coalesce(finish_reason, ''), coalesce(action_id, ''),
	coalesce(code, ''), c.cost_minor::text, settled_at, coalesce(refusal_path, ''), coalesce(refusal_reason, ''),
	coalesce(unknown_cause, ''), coalesce(charge_basis, ''), coalesce(charge_rule, ''), assumed_at, settle_by,
	coalesce(x.outcome, ''), x.input_tokens, x.output_tokens, coalesce(x.cost_minor, 0)::text, x.evidence_ids, coalesce(x.reason, ''),
	coalesce(x.corrected_by_id, ''), x.corrected_at
	FROM brant_ai.model_call c LEFT JOIN brant_ai.model_call_correction x USING (tenant_id, company_id, call_id)
	WHERE tenant_id = $1 AND company_id = $2 AND `

func loadCalls(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, where string, arg any) ([]Call, error) {
	rows, err := exec.Query(ctx, selectCall+where, string(scope.Tenant), string(scope.Company), arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Call, error) {
		var c Call
		var code, reserved string
		var units int
		var cost *string
		var settled, assumed, settleBy, correctedAt *time.Time
		var x Correction
		var corrected string
		err := row.Scan(&c.CallID, &c.TaskID, &c.Seq, &c.Kind, &c.Retry, &c.State, &c.ActorID, &c.TaskVersion, &c.Bundle.BundleID,
			&c.Bundle.SHA256, &c.ProfileID, &c.Provider, &c.ModelRequested, &c.PromptSHA256, &c.ToolCommand, &code, &units, &reserved,
			&c.ReservedAt, &c.ModelReturned, &c.InputSHA256, &c.OutputSHA256, &c.InputTokens, &c.OutputTokens, &c.LatencyMS,
			&c.FinishReason, &c.ActionID, &c.Code, &cost, &settled, &c.RefusalPath, &c.RefusalReason,
			&c.UnknownCause, &c.ChargeBasis, &c.ChargeRule, &assumed, &settleBy,
			&x.Outcome, &x.InputTokens, &x.OutputTokens, &corrected, &x.EvidenceIDs, &x.Reason, &x.CorrectedByID, &correctedAt)
		if err != nil {
			return Call{}, err
		}
		cur, err := kernel.NewCurrency(code, units)
		if err != nil {
			return Call{}, err
		}
		if c.Reserved, err = minor(cur, reserved); err != nil {
			return Call{}, err
		}
		if cost != nil {
			m, err := minor(cur, *cost)
			if err != nil {
				return Call{}, err
			}
			c.Cost = &m
		}
		c.ReservedAt = c.ReservedAt.UTC()
		if settled != nil {
			c.SettledAt = settled.UTC()
		}
		if assumed != nil {
			c.AssumedAt = assumed.UTC()
		}
		if settleBy != nil {
			c.SettleBy = settleBy.UTC()
		}
		if correctedAt != nil {
			if x.Cost, err = minor(cur, corrected); err != nil {
				return Call{}, err
			}
			x.CorrectedAt = correctedAt.UTC()
			c.Correction = &x
		}
		return c, nil
	})
}

func minor(c kernel.Currency, s string) (kernel.Money, error) {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return kernel.Money{}, fmt.Errorf("executionevidence: minor units %q", s)
	}
	return kernel.MoneyFromMinor(c, v)
}
