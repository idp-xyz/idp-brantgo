package executionevidence

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-bento-go/application"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// A person's correction of the charge assumed for a model call of unknown outcome (RuleUnknownCharge;
// migrations/ai/000012): what the provider's bill or log shows takes the assumption's place in what the
// task has used, from the correction on. The call stays unknown to the system, which never learned its
// outcome, and keeps the assumption it was recorded with; the correction stands beside it, once, with
// who made it, on which evidence and why.
//
//	executed      the provider served the call: it costs what the provider charged, more or less than its
//	              reservation, and counts the tokens the provider states, when it states them;
//	not_executed  the provider has no such call: it costs nothing.
//
// Either way it stays one of the task's model calls, as every call reserved does.
const (
	// CommandCorrect records a correction (human-only).
	CommandCorrect = "ai.model_call.correct"
	// StatusCorrected is the status its receipt answers.
	StatusCorrected = "corrected"

	OutcomeExecuted    = "executed"
	OutcomeNotExecuted = "not_executed"

	// MaxEvidence is the most EVD sources a correction cites.
	MaxEvidence = 20
	// MaxCorrectedTokens bounds the tokens a correction states each way.
	MaxCorrectedTokens = 1_000_000_000

	// CodeIndependentReviewRequired: the task's owner does not lower what the task is charged.
	CodeIndependentReviewRequired = "INDEPENDENT_REVIEW_REQUIRED"
)

// CorrectCall corrects call CallID at ExpectedVersion (Call.Version). An executed call names its Cost as
// the provider charged it, in the currency the call was reserved in, and InputTokens and OutputTokens
// when the provider states them (both or neither: absent, the call's tokens stay unknown and uncounted);
// one that was not executed names none of the three. EvidenceIDs are the EVD sources that show it, the
// provider's bill or log.
type CorrectCall struct {
	IdempotencyKey  string
	CallID          string
	ExpectedVersion int64
	Outcome         string
	InputTokens     *int64
	OutputTokens    *int64
	Cost            *Charge
	EvidenceIDs     []string
	Reason          string
}

// Charge is an amount the provider charged: a decimal Amount of Currency, exact to its MinorUnits.
type Charge struct {
	Currency   string
	MinorUnits int
	Amount     string
}

func (c Charge) money() (kernel.Money, error) {
	if !currency.MatchString(c.Currency) {
		return kernel.Money{}, schema("/args/cost/currency")
	}
	if c.MinorUnits < 0 || c.MinorUnits > tskapi.MaxMinorUnits {
		return kernel.Money{}, schema("/args/cost/minor_units")
	}
	cur, err := kernel.NewCurrency(c.Currency, c.MinorUnits)
	if err != nil {
		return kernel.Money{}, schema("/args/cost/currency")
	}
	m, err := kernel.ParseAmount(cur, c.Amount)
	if err != nil {
		return kernel.Money{}, schema("/args/cost/amount")
	}
	return m, nil
}

// Validate checks the closed contract.
func (c CorrectCall) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.CallID):
		return schema("/args/call_id")
	case c.ExpectedVersion < 1:
		return schema("/args/expected_version")
	case c.Outcome != OutcomeExecuted && c.Outcome != OutcomeNotExecuted:
		return schema("/args/outcome")
	case (c.Cost != nil) != (c.Outcome == OutcomeExecuted):
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/cost", "An executed call has a cost, and a call that was not executed has none")
	case c.Outcome == OutcomeNotExecuted && c.InputTokens != nil:
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/input_tokens", "A call that was not executed used no tokens")
	case (c.InputTokens == nil) != (c.OutputTokens == nil):
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/output_tokens", "The tokens are stated both ways or not at all")
	case c.InputTokens != nil && (*c.InputTokens < 0 || *c.InputTokens > MaxCorrectedTokens):
		return schema("/args/input_tokens")
	case c.OutputTokens != nil && (*c.OutputTokens < 0 || *c.OutputTokens > MaxCorrectedTokens):
		return schema("/args/output_tokens")
	case len(c.EvidenceIDs) < 1 || len(c.EvidenceIDs) > MaxEvidence:
		return schema("/args/evidence_ids")
	case !policy.Reason(c.Reason):
		return schema("/args/reason")
	}
	for i, id := range c.EvidenceIDs {
		if !kernel.ValidIdentifier(id) || slices.Index(c.EvidenceIDs, id) != i {
			return schema("/args/evidence_ids/" + strconv.Itoa(i))
		}
	}
	if c.Cost != nil {
		_, err := c.Cost.money()
		return err
	}
	return nil
}

func schema(path string) error { return kernel.Reject(kernel.CodeSchemaInvalid, path, "") }

// Correction is what a person stated of a call of unknown outcome. Cost is zero for one that was not
// executed; the tokens are nil when nothing states them.
type Correction struct {
	Outcome       string
	InputTokens   *int64
	OutputTokens  *int64
	Cost          kernel.Money
	EvidenceIDs   []string
	Reason        string
	CorrectedByID string
	CorrectedAt   time.Time
}

// Version counts what the ledger has recorded of a call: its reservation, its settlement, its correction.
func (c Call) Version() int64 {
	switch {
	case c.Correction != nil:
		return 3
	case c.State != StateReserved:
		return 2
	}
	return 1
}

// correct decides correction cmd of call c by person by; owner is the owner of the call's task. The
// owner answers for what the task spends, so only somebody else charges it less than was assumed.
func (c Call) correct(cmd CorrectCall, by, owner string) (Correction, error) {
	switch {
	case cmd.ExpectedVersion != c.Version():
		return Correction{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	case c.State != StateUnknown || c.Correction != nil:
		return Correction{}, kernel.Reject(kernel.CodeInvalidState, "/args/call_id", "Only a model call of unknown outcome is corrected, and once")
	}
	out := Correction{Outcome: cmd.Outcome, InputTokens: cmd.InputTokens, OutputTokens: cmd.OutputTokens, Cost: zero(c.Reserved.Currency()),
		EvidenceIDs: cmd.EvidenceIDs, Reason: cmd.Reason, CorrectedByID: by}
	if cmd.Cost != nil {
		var err error
		if out.Cost, err = cmd.Cost.money(); err != nil {
			return Correction{}, err
		}
	}
	cmp, err := out.Cost.Cmp(c.Reserved)
	switch {
	case err != nil:
		return Correction{}, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/cost/currency", "The call was reserved in another currency")
	case cmp < 0 && by == owner:
		return Correction{}, kernel.RejectAs(CodeIndependentReviewRequired, kernel.CategoryInvalid, "/args/call_id",
			"The task's owner does not lower what the task is charged; another person corrects the call")
	}
	return out, nil
}

// Sources reads the evidence a correction cites, as the person who corrects (EVD, evd.read).
type Sources interface {
	ResolveSources(ctx context.Context, ids []string) (map[string]evdapi.SourceRef, error)
}

// Corrections runs CommandCorrect on the AI layer's command ledger (brant_ai).
type Corrections struct {
	Ledger  *action.Ledger
	Clock   application.Clock
	Tasks   policy.Tasks
	Sources Sources
}

// ErrNotWired is a Corrections without TSK or EVD asked to correct a call.
var ErrNotWired = errors.New("executionevidence: a correction reads the call's task and its evidence, and nothing here does")

// Correct records a correction. The checks after the ledger's (structure, human-only rule and permission,
// idempotency): the call exists and the person may read its task (NOT_FOUND); the version
// (VERSION_CONFLICT); its outcome is unknown and nobody corrected it (INVALID_STATE); the cost is in the
// call's currency (INVALID_KNOWN_VALUE); the task's owner lowers nothing (INDEPENDENT_REVIEW_REQUIRED); the
// person may read every source cited (REFERENCE_INVALID).
func (s Corrections) Correct(ctx context.Context, cmd CorrectCall) (policy.Receipt, error) {
	if err := cmd.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			err = errors.Join(err, s.Ledger.AuditRejected(ctx, CommandCorrect, cmd.CallID, rej.Code))
		}
		return policy.Receipt{}, err
	}
	r, err := cmd.Request()
	if err != nil {
		return policy.Receipt{}, err
	}
	res, err := s.Ledger.Execute(ctx, action.Command{Name: r.Command, IdempotencyKey: r.IdempotencyKey, RequestHash: r.RequestHash,
		ObjectID: cmd.CallID, Reason: cmd.Reason}, &correctHandler{s: s, cmd: cmd})
	return policy.Receipt(res), err
}

// Request is the ledger identity of c; the expected version is not part of what it asks.
func (c CorrectCall) Request() (kernel.ActionRequest, error) {
	args := c
	args.IdempotencyKey, args.ExpectedVersion = "", 0
	hash, err := action.RequestHash(args)
	return kernel.ActionRequest{Command: CommandCorrect, IdempotencyKey: c.IdempotencyKey, RequestHash: hash}, err
}

type correctHandler struct {
	s       Corrections
	cmd     CorrectCall
	task    *tskapi.TaskView // nil: there is no such call, or TSK shows the person no such task
	sources map[string]evdapi.SourceRef
	call    Call
}

// Prepare reads the call's task and the evidence as the person who corrects. A call never changes its
// task, nor a task its owner.
func (h *correctHandler) Prepare(ctx context.Context) error {
	if h.s.Tasks == nil || h.s.Sources == nil {
		return ErrNotWired
	}
	p, err := identity.FromContext(ctx)
	if err != nil {
		return err
	}
	var calls []Call
	err = policy.WithinScope(ctx, h.s.Ledger.DB, p.Scope, func(ctx context.Context, exec bentopg.Executor) error {
		calls, err = loadCalls(ctx, exec, p.Scope, `call_id = $3`, h.cmd.CallID)
		return err
	})
	if err != nil || len(calls) == 0 {
		return err
	}
	view, err := h.s.Tasks.GetTask(ctx, calls[0].TaskID)
	if _, refused := kernel.AsRejection(err); refused {
		return nil
	}
	if err != nil {
		return err
	}
	h.task = &view
	h.sources, err = h.s.Sources.ResolveSources(ctx, h.cmd.EvidenceIDs)
	if _, refused := kernel.AsRejection(err); refused {
		return nil // the person reads no source at all: none is found
	}
	return err
}

// Lock locks the task's budget, as every reservation of the task does, and reads the call under it: of two
// corrections one finds the other's, and a reservation counts the call either as assumed or as corrected.
// An unknown call itself no longer changes.
func (h *correctHandler) Lock(ctx context.Context, exec bentopg.Executor) error {
	if h.task == nil {
		return nil
	}
	p, err := identity.FromContext(ctx)
	if err != nil {
		return err
	}
	if _, _, err = loadBudget(ctx, exec, p.Scope, h.task.TaskID, " FOR UPDATE"); err != nil {
		return err
	}
	calls, err := loadCalls(ctx, exec, p.Scope, `call_id = $3`, h.cmd.CallID)
	if err == nil {
		h.call = calls[0]
	}
	return err
}

func (h *correctHandler) Apply(ctx context.Context, exec bentopg.Executor, dec authorization.Decision) (action.Outcome, error) {
	if h.task == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/call_id", "")
	}
	c, err := h.call.correct(h.cmd, dec.Actor.ID, h.task.OwnerID)
	if err != nil {
		return action.Outcome{}, err
	}
	for i, id := range c.EvidenceIDs {
		if _, ok := h.sources[id]; !ok {
			return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/evidence_ids/"+strconv.Itoa(i), "No source of this ID that you may read")
		}
	}
	p, err := identity.FromContext(ctx)
	if err != nil {
		return action.Outcome{}, err
	}
	if _, err = exec.Exec(ctx, `INSERT INTO brant_ai.model_call_correction (tenant_id, company_id, call_id, outcome, input_tokens,
		output_tokens, cost_minor, evidence_ids, reason, corrected_by_id, owner_team_id, corrected_epoch, corrected_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::numeric, $8, $9, $10, nullif($11, ''), $12, $13)`, string(p.Scope.Tenant),
		string(p.Scope.Company), h.call.CallID, c.Outcome, c.InputTokens, c.OutputTokens, c.Cost.MinorString(), c.EvidenceIDs, c.Reason,
		c.CorrectedByID, dec.Team, dec.Epoch, kernel.Instant(h.s.Clock.Now())); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: h.call.CallID, RowVersion: h.call.Version() + 1, Status: StatusCorrected}, nil
}

// CorrectionVisible reports whether the actor of d sees the correction of call id, for replays and
// reconciliations of CommandCorrect: who made it, and a reader whose data scope covers them.
func CorrectionVisible(ctx context.Context, exec bentopg.Executor, d authorization.Decision, id string) (bool, error) {
	p, err := identity.FromContext(ctx)
	if err != nil {
		return false, err
	}
	var by, team string
	err = exec.QueryRow(ctx, `SELECT corrected_by_id, coalesce(owner_team_id, '') FROM brant_ai.model_call_correction
		WHERE tenant_id = $1 AND company_id = $2 AND call_id = $3`, string(p.Scope.Tenant), string(p.Scope.Company), id).Scan(&by, &team)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && d.Sees(by, team), err
}
