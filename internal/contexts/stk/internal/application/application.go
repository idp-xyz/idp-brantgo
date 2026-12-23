// Package application runs STK's commands on the command ledger (WBS S6-01, S6-D02).
//
// Lock order inside STK: the stock balance FOR UPDATE (several balances in key order), then the
// reservation FOR UPDATE when the command names one, then the company authority guard FOR SHARE
// (the ledger), then cost layers FOR UPDATE in FIFO order (received_at, layer_id). STK locks no
// row of FUL. PUR's ReceiptRequest v1 (R28) is read in Prepare, before the transaction.
//
// S7-12: stock.receive, stock.issue and stock.adjust number the movement they record — the goods
// receipt, goods issue or stock adjustment — through POL's NumberIssue v1 (R92) in their
// preparation, before the transaction, after judging the movement on the balance as read (no lock).
// The movements FUL's shipment.confirm writes through StockAvailability v1 and those of a handover
// take no number.
package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"go.idp.xyz/idp-bento-go/application"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/domain/ledger"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	anyActor = []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem}
	humanAI  = []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI}
)

// Rules is STK's authorization policy. stk.module.configure, stock.receive, stock.issue and
// stock.adjust are human only (S6-R0). reservation.place and reservation.release are human or AI.
// material.handover is MFG's command, which has STK record the movement as the same person, on the
// purchaser's stock.issue permission.
func Rules() []authorization.Rule {
	return []authorization.Rule{
		authorization.HumanOnly(api.CommandConfigure, api.CommandConfigure),
		authorization.HumanOnly(api.CommandReceive, api.CommandReceive),
		authorization.HumanOnly(api.CommandIssue, api.CommandIssue),
		authorization.HumanOnly(api.CommandAdjust, api.CommandAdjust),
		{Command: api.CommandPlace, Permission: api.CommandPlace, ActorKinds: humanAI},
		{Command: api.CommandRelease, Permission: api.CommandRelease, ActorKinds: humanAI},
		authorization.HumanOnly(api.CommandHandover, api.CommandIssue),
		{Command: api.CommandGetSetting, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandGetBalance, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandGetReservation, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandListBalances, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandListReservations, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandListMovements, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandGetMovement, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandAudit, Permission: api.PermissionAudit, ActorKinds: anyActor},
	}
}

// Service runs STK's use cases. Receipts is PUR's ReceiptRequest v1 (R28); nil refuses a receipt
// that cites PUR. Numbers is POL's NumberIssue v1 (R92, S7-12), which numbers goods receipts, goods
// issues and stock adjustments.
type Service struct {
	Ledger   *action.Ledger
	Clock    application.Clock
	Receipts purapi.ReceiptRequests
	Skus     Skus
	Numbers  Numbers
}

// Skus is CAT's SkuRef v1 (Context Map R104): the goods the actor sees, by SKU (catapi.Queries
// satisfies it). STK asks before its transaction and locks nothing there.
type Skus interface {
	ResolveSkus(ctx context.Context, ids []string) (map[string]catapi.SkuRef, error)
}

// skuKnown reports whether CAT shows the actor a SKU whose specification was confirmed: one that was
// deactivated since may still lie in a warehouse.
func (s Service) skuKnown(ctx context.Context, id string) (bool, error) {
	refs, err := s.Skus.ResolveSkus(ctx, []string{id})
	return refs[id].SpecRevision > 0, err
}

// errUnknownSku refuses goods CAT does not know: stock would lie there that no order can name.
func errUnknownSku() error {
	return kernel.Reject(kernel.CodeReferenceInvalid, "/args/sku_id", "CAT shows no such SKU with a confirmed specification")
}

// Numbers is POL's NumberIssue v1 (Context Map R92): number.issue, which POL runs as the actor in
// its own transaction before STK's (polapi.Commands satisfies it).
type Numbers interface {
	IssueNumber(ctx context.Context, cmd polapi.IssueNumber) (polapi.NumberReceipt, error)
}

// numberKey is the idempotency key of POL's number.issue for STK command name sent with key: the
// same command sent again replays POL's action, and another command for the same movement gets the
// number its business reference has.
func numberKey(name, key string) string {
	sum := sha256.Sum256([]byte(name + "\n" + key))
	return "stk." + hex.EncodeToString(sum[:])[:56]
}

// passed is what a preparation does with its judgement of a command on the state as read: a
// refusal is not answered there — the transaction judges again on what it locks, and refuses as it
// always did — so it passes as nil; an error that is not a refusal is returned.
func passed(err error) error {
	if _, refused := kernel.AsRejection(err); refused {
		return nil
	}
	return err
}

func scope(ctx context.Context) kernel.Scope {
	s, _ := bento.ScopeFromContext(ctx)
	return s
}

// Visible reports whether d's actor sees the object a stored result names.
func Visible(ctx context.Context, exec bentopg.Executor, d authorization.Decision, command, id string) (bool, error) {
	sc := scope(ctx)
	switch command {
	case api.CommandConfigure:
		st, err := postgres.LoadSetting(ctx, exec, sc, postgres.NoLock)
		return err == nil && st != nil && d.Sees(st.ActorID, ""), err
	case api.CommandPlace, api.CommandRelease:
		r, err := postgres.LoadReservation(ctx, exec, sc, id, postgres.NoLock)
		return err == nil && r != nil && d.Sees(r.OwnerActor, r.OwnerTeam), err
	default:
		m, err := postgres.LoadMovement(ctx, exec, sc, id)
		return err == nil && m != nil && d.Sees(m.OwnerActor, m.OwnerTeam), err
	}
}

func (s Service) run(ctx context.Context, cmd action.Command, req api.Command, validation error, h action.Handler) (api.Receipt, error) {
	if validation != nil {
		if rej, ok := kernel.AsRejection(validation); ok {
			if err := s.Ledger.AuditRejected(ctx, cmd.Name, cmd.ObjectID, rej.Code); err != nil {
				return api.Receipt{}, errors.Join(validation, err)
			}
		}
		return api.Receipt{}, validation
	}
	_, _, args := request(req)
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Receipt{}, err
	}
	cmd.RequestHash = hash
	res, err := s.Ledger.Execute(ctx, cmd, h)
	return api.Receipt(res), err
}

// request returns the name, the idempotency key and the business arguments. The key and the
// expected version are not part of the request hash.
func request(cmd api.Command) (name, key string, args any) {
	switch c := cmd.(type) {
	case api.ConfigureModule:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandConfigure, key, c
	case api.ReceiveStock:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandReceive, key, c
	case api.IssueStock:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandIssue, key, c
	case api.AdjustStock:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandAdjust, key, c
	case api.PlaceReservation:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandPlace, key, c
	case api.ReleaseReservation:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandRelease, key, c
	case api.RecordHandover:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandHandover, key, c
	}
	return "", "", nil
}

// Reconcile reports what became of cmd without executing it.
func (s Service) Reconcile(ctx context.Context, cmd api.Command) (api.Reconciliation, error) {
	name, key, args := request(cmd)
	if name == "" {
		return api.Reconciliation{}, kernel.Reject(kernel.CodeSchemaInvalid, "/command", "")
	}
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Reconciliation{}, err
	}
	r, err := s.Ledger.Reconcile(ctx, name, key, hash)
	if err != nil {
		return api.Reconciliation{}, err
	}
	out := api.Reconciliation{State: r.State, ActionID: r.ActionID, ObjectID: r.ObjectID}
	if r.Result != nil {
		receipt := api.Receipt(*r.Result)
		out.Receipt = &receipt
	}
	return out, nil
}

// Audit returns STK's audit trail.
func (s Service) Audit(ctx context.Context) ([]kernel.AuditEntry, error) {
	return s.Ledger.Audit(ctx, api.CommandAudit)
}

// AuditPage returns a page of that trail, most recently recorded first.
func (s Service) AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error) {
	return s.Ledger.AuditPage(ctx, api.CommandAudit, q)
}

// AuditRejected records a refusal an adapter made before the command ran.
func (s Service) AuditRejected(ctx context.Context, command, objectID, code string) error {
	return s.Ledger.AuditRejected(ctx, command, objectID, code)
}

func (s Service) requireEnabled(ctx context.Context, exec bentopg.Executor) error {
	on, err := enabled(ctx, exec)
	if err != nil || on {
		return err
	}
	return api.Reject(api.CodeDependencyNotSupported, "/", "")
}

// moduleEnabled reads the company switch before a write. stock.receive calls it before PUR's
// ReceiptRequest v1, so a company that has not enabled STK is refused DEPENDENCY_NOT_SUPPORTED
// and the upstream lookup does not run (STK-INV-004). The read commits on its own; Apply checks
// the switch again inside the stock transaction.
func (s Service) moduleEnabled(ctx context.Context) (bool, error) {
	var on bool
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		var err error
		on, err = enabled(ctx, exec)
		return err
	})
	return on, err
}

func enabled(ctx context.Context, exec bentopg.Executor) (bool, error) {
	st, err := postgres.LoadSetting(ctx, exec, scope(ctx), postgres.NoLock)
	if err != nil || st == nil {
		return false, err
	}
	return st.Enabled, nil
}

func stockErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ledger.ErrShort), errors.Is(err, ledger.ErrLayers):
		return api.Reject(api.CodeStockInsufficient, "/args/quantity", "")
	case errors.Is(err, ledger.ErrDirect):
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/source_kind", "")
	case errors.Is(err, ledger.ErrShipment):
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/source_kind", "")
	case errors.Is(err, ledger.ErrHold):
		return kernel.Reject(kernel.CodeInvalidState, "/args/source_kind", "")
	case errors.Is(err, ledger.ErrOrderHold):
		return api.Reject(api.CodeStockReservationConflict, "/args/reservation_id", "")
	case errors.Is(err, ledger.ErrSource):
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/source_kind", "")
	case errors.Is(err, ledger.ErrUnit), errors.Is(err, ledger.ErrCurrency):
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/unit_id", "")
	case errors.Is(err, postgres.ErrConflict):
		return kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	default:
		return err
	}
}

func qtyOf(s string) (kernel.Decimal, error) {
	return kernel.ParseDecimal(s, kernel.QuantityFormat)
}

func minorOf(currency string, units int, amount string) (int64, error) {
	cur, err := kernel.NewCurrency(currency, units)
	if err != nil {
		return 0, err
	}
	m, err := kernel.ParseMinor(cur, amount)
	if err != nil {
		return 0, err
	}
	if m.Sign() < 0 || !m.Minor().IsInt64() {
		return 0, kernel.ErrAmountOutOfRange
	}
	return m.Minor().Int64(), nil
}

// instant returns when a movement took place: now when it does not say, and never later (path).
func instant(clock application.Clock, s, path string) (time.Time, error) {
	now := clock.Now()
	if s == "" {
		return now, nil
	}
	t, err := kernel.ParseTimestamp(s)
	if err != nil {
		return time.Time{}, err
	}
	if t.After(now) {
		return time.Time{}, kernel.Reject(kernel.CodeInvalidKnownValue, path, "The movement is dated after now")
	}
	return kernel.Instant(t), nil
}

func textDec(d kernel.Decimal) string {
	s, ok := d.Exact()
	if !ok {
		return d.String()
	}
	return s
}

func actorOf(d authorization.Decision) (kind, id, team string, epoch int64) {
	return string(d.Actor.Kind), d.Actor.ID, d.Team, d.Epoch
}
