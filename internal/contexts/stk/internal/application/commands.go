package application

import (
	"context"
	"errors"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/domain/batchlineage"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/domain/ledger"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/domain/reservation"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func (s Service) ConfigureModule(ctx context.Context, cmd api.ConfigureModule) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandConfigure, IdempotencyKey: cmd.IdempotencyKey, ObjectID: "module"}, cmd, cmd.Validate(), &configureCmd{s: s, cmd: cmd})
}

// ReceiveStock records a goods receipt (stock.receive) with its formal number (S7-12; POL document
// type stock_receipt).
func (s Service) ReceiveStock(ctx context.Context, cmd api.ReceiveStock) (api.Receipt, error) {
	return s.numbered(ctx, api.CommandReceive, cmd.MovementID, func() (api.Receipt, error) {
		return s.run(ctx, action.Command{Name: api.CommandReceive, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.MovementID}, cmd, cmd.Validate(),
			&receiveCmd{s: s, cmd: cmd})
	})
}

// IssueStock records a goods issue (stock.issue) with its formal number (S7-12; POL document type
// stock_issue).
func (s Service) IssueStock(ctx context.Context, cmd api.IssueStock) (api.Receipt, error) {
	return s.numbered(ctx, api.CommandIssue, cmd.MovementID, func() (api.Receipt, error) {
		return s.run(ctx, action.Command{Name: api.CommandIssue, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.MovementID}, cmd, cmd.Validate(),
			&issueCmd{s: s, cmd: cmd})
	})
}

// AdjustStock records a stock adjustment (stock.adjust) with its formal number (S7-12; POL document
// type stock_adjustment), in either direction.
func (s Service) AdjustStock(ctx context.Context, cmd api.AdjustStock) (api.Receipt, error) {
	return s.numbered(ctx, api.CommandAdjust, cmd.MovementID, func() (api.Receipt, error) {
		return s.run(ctx, action.Command{Name: api.CommandAdjust, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.MovementID}, cmd, cmd.Validate(),
			&adjustCmd{s: s, cmd: cmd})
	})
}

// errNumberNotPrepared is how the transaction of stock.receive, stock.issue or stock.adjust says that
// it would record the movement and its preparation took no number, because the balance as read was
// one the movement would be refused on and a command that committed meanwhile changed that (stock
// received into it, say). It never leaves the command: the command is prepared again on what was
// committed.
var errNumberNotPrepared = errors.New("stk: the movement is recorded without the number its preparation was to take")

// numbered runs a command that numbers its movement (S7-12), prepared again when its transaction
// would record a movement its preparation took no number for (errNumberNotPrepared): what made the
// movement pass has committed by then — the transaction read after it under the balance's lock — so
// the next preparation reads it. A third finding is not expected; it is answered as the conflict a
// caller retries on.
func (s Service) numbered(ctx context.Context, name, movementID string, run func() (api.Receipt, error)) (api.Receipt, error) {
	for attempt := 1; ; attempt++ {
		res, err := run()
		if errors.Is(err, errNumberNotPrepared) {
			if attempt < 3 {
				continue
			}
			err = kernel.Reject(kernel.CodeVersionConflict, "/args/movement_id", "")
			if auditErr := s.Ledger.AuditRejected(ctx, name, movementID, kernel.CodeVersionConflict); auditErr != nil {
				err = errors.Join(err, auditErr)
			}
		}
		return res, err
	}
}

// prepareNumber judges a movement command with judge on the balance as read — STK's own rows, read
// without a lock — and, when the command would record the movement, POL issues its number (S7-12;
// number.issue as the actor, NumberIssue v1, R92; documentType and no sequence: the company's rule in
// force for the type, no other; business reference the movement ID, so a command that does not
// commit and is sent again is recorded with the same number). A movement the state as read refuses
// takes no number and is not refused here: the transaction decides, as before.
func (s Service) prepareNumber(ctx context.Context, name, key, documentType, movementID string,
	judge func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error) (string, error) {
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		return judge(ctx, exec, d)
	})
	if err != nil {
		return "", passed(err) // the transaction decides, and takes no number
	}
	issued, err := s.Numbers.IssueNumber(ctx, polapi.IssueNumber{IdempotencyKey: numberKey(name, key), DocumentType: documentType,
		BusinessRef: movementID})
	if err != nil {
		return "", polapi.AtDocument(err, "/args/movement_id")
	}
	return issued.ObjectID, nil
}

func (s Service) PlaceReservation(ctx context.Context, cmd api.PlaceReservation) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandPlace, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ReservationID}, cmd, cmd.Validate(), &placeCmd{s: s, cmd: cmd})
}

func (s Service) ReleaseReservation(ctx context.Context, cmd api.ReleaseReservation) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandRelease, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ReservationID}, cmd, cmd.Validate(), &releaseCmd{s: s, cmd: cmd})
}

func (s Service) RecordHandover(ctx context.Context, cmd api.RecordHandover) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandHandover, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.MovementID}, cmd, cmd.Validate(), &handoverCmd{s: s, cmd: cmd})
}

type configureCmd struct {
	s   Service
	cmd api.ConfigureModule
	cur *postgres.Setting
}

func (h *configureCmd) Lock(ctx context.Context, exec bentopg.Executor) error {
	st, err := postgres.LoadSetting(ctx, exec, scope(ctx), postgres.ForUpdate)
	h.cur = st
	return err
}

func (h *configureCmd) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	kind, id, _, epoch := actorOf(d)
	now := h.s.Clock.Now()
	next := postgres.Setting{Enabled: h.cmd.Enabled, ActorKind: kind, ActorID: id, Epoch: epoch, UpdatedAt: now}
	switch {
	case h.cmd.ExpectedVersion == 0 && h.cur == nil:
		next.RowVersion = 1
		if err := postgres.InsertSetting(ctx, exec, scope(ctx), next); err != nil {
			return action.Outcome{}, err
		}
	case h.cur == nil || h.cur.RowVersion != h.cmd.ExpectedVersion:
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	default:
		next.RowVersion = h.cur.RowVersion + 1
		if err := postgres.SaveSetting(ctx, exec, scope(ctx), next, h.cur.RowVersion); err != nil {
			return action.Outcome{}, stockErr(err)
		}
	}
	status := api.StatusDisabled
	if next.Enabled {
		status = api.StatusEnabled
	}
	return action.Outcome{ObjectID: "module", RowVersion: next.RowVersion, Status: status}, nil
}

type receiveCmd struct {
	s      Service
	cmd    api.ReceiveStock
	bal    *ledger.Balance
	fact   *purapi.ReceiptRequest
	known  bool   // the SKU, to PUR in the line it bought or else to CAT
	number string // the goods receipt's number POL issued in the preparation (S7-12)
}

// Prepare reads the company switch and PUR's ReceiptRequest v1 (no lock), refusing as before; then
// the goods receipt's number (prepareNumber, S7-12).
func (h *receiveCmd) Prepare(ctx context.Context) error {
	h.number = ""
	if err := h.prepareFacts(ctx); err != nil {
		return err
	}
	var err error
	h.number, err = h.s.prepareNumber(ctx, api.CommandReceive, h.cmd.IdempotencyKey, polapi.DocumentTypeStockReceipt, h.cmd.MovementID,
		func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			b, err := postgres.LoadBalance(ctx, exec, scope(ctx), keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind), postgres.NoLock)
			if err != nil {
				return err
			}
			_, err = h.judge(ctx, exec, d, b)
			return err
		})
	return err
}

func (h *receiveCmd) prepareFacts(ctx context.Context) error {
	kind := h.cmd.SourceKind
	if kind != api.SourceCommitment && kind != api.SourceHoldForReuse {
		err := stockErr(ledger.ReceiptSource(kind, false, false))
		if err == nil {
			h.known, err = h.s.skuKnown(ctx, h.cmd.SkuID)
		}
		return err
	}
	on, err := h.s.moduleEnabled(ctx)
	if err != nil {
		return err
	}
	if !on {
		return api.Reject(api.CodeDependencyNotSupported, "/", "")
	}
	if h.s.Receipts == nil {
		return api.Reject(api.CodeDependencyNotSupported, "/args/source_id", "")
	}
	fact, err := h.s.Receipts.ResolveReceiptRequest(ctx, h.cmd.SourceID, h.cmd.SourceLineID)
	if err != nil {
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeNotFound {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/source_id", "")
		}
		return err
	}
	if fact.Code != "" {
		return kernel.Reject(kernel.CodeInvalidState, "/args/source_id", "")
	}
	if fact.SkuID != h.cmd.SkuID || fact.UnitID != h.cmd.UnitID || fact.UnitRevision != h.cmd.UnitRevision ||
		fact.Currency != h.cmd.Currency || fact.MinorUnits != h.cmd.MinorUnits {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/sku_id", "")
	}
	h.fact, h.known = &fact, true
	return stockErr(ledger.ReceiptSource(kind, fact.DirectShip, fact.HoldForReuse))
}

func (h *receiveCmd) Lock(ctx context.Context, exec bentopg.Executor) error {
	b, err := postgres.LoadBalance(ctx, exec, scope(ctx), keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind), postgres.ForUpdate)
	h.bal = b
	if err != nil || h.fact == nil {
		return err
	}
	return postgres.LockReceiptsOfLine(ctx, exec, scope(ctx), h.cmd.SourceKind, h.cmd.SourceID, h.cmd.SourceLineID)
}

// withinLine refuses a receipt of qty that, with the other receipts of the purchase line it cites,
// takes in more than PUR allows for it: what the line buys, the limit of its supplier deliveries too
// (PUR-INV-008), or what of it was approved to be held for reuse.
func (h *receiveCmd) withinLine(ctx context.Context, exec bentopg.Executor, qty kernel.Decimal) error {
	allows, limit := " buys ", h.fact.OrderedQuantity
	if h.cmd.SourceKind == api.SourceHoldForReuse {
		allows, limit = " holds for reuse ", h.fact.HoldForReuseQuantity
	}
	most, err := qtyOf(limit)
	if err != nil {
		return err
	}
	received, err := postgres.ReceivedOfLine(ctx, exec, scope(ctx), h.cmd.SourceKind, h.cmd.SourceID, h.cmd.SourceLineID)
	if err != nil {
		return err
	}
	if received.Add(qty).Cmp(most) > 0 {
		return api.Reject(api.CodeSupplierDeliveryExceeded, "/args/quantity",
			"Line "+h.cmd.SourceLineID+allows+textDec(most)+"; its other receipts took in "+textDec(received))
	}
	return nil
}

// judge judges the receipt into bal — the balance as read, or as locked — every check of the command
// in its order, and returns what it writes.
func (h *receiveCmd) judge(ctx context.Context, exec bentopg.Executor, d authorization.Decision, bal *ledger.Balance) (inPlan, error) {
	if err := h.s.requireEnabled(ctx, exec); err != nil {
		return inPlan{}, err
	}
	if taken, err := postgres.LoadMovement(ctx, exec, scope(ctx), h.cmd.MovementID); err != nil || taken != nil {
		if err != nil {
			return inPlan{}, err
		}
		return inPlan{}, api.Reject(api.CodeBusinessKeyConflict, "/args/movement_id", "")
	}
	qty, err := qtyOf(h.cmd.Quantity)
	if err != nil {
		return inPlan{}, err
	}
	if h.fact != nil {
		if err = h.withinLine(ctx, exec, qty); err != nil {
			return inPlan{}, err
		}
	}
	return h.s.judgeIn(ctx, exec, d, inbound{
		id: h.cmd.MovementID, key: keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind),
		kind: ledger.KindReceive, qty: qty, unit: h.cmd.UnitID, revision: h.cmd.UnitRevision,
		currency: h.cmd.Currency, minor: h.cmd.MinorUnits, cost: h.cmd.UnitCostMinor, basis: h.cmd.PriceBasisQty,
		sourceKind: h.cmd.SourceKind, sourceID: h.cmd.SourceID, sourceLine: h.cmd.SourceLineID, reason: h.cmd.Reason,
		at: h.cmd.ReceivedAt, atPath: "/args/received_at", known: h.known, links: h.cmd.Lineage, bal: bal, event: api.EventStockReceived,
	})
}

func (h *receiveCmd) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	plan, err := h.judge(ctx, exec, d, h.bal)
	if err != nil {
		return action.Outcome{}, err
	}
	if !ledger.DocumentNumber(h.number) {
		return action.Outcome{}, errNumberNotPrepared
	}
	plan.in.number = h.number
	return h.s.writeIn(ctx, exec, d, plan)
}

type issueCmd struct {
	s      Service
	cmd    api.IssueStock
	bal    *ledger.Balance
	res    *reservation.Reservation
	number string // the goods issue's number POL issued in the preparation (S7-12)
}

// Prepare judges the issue on the balance and the reservation as read, and takes the goods issue's
// number (prepareNumber, S7-12). Before S7-12 stock.issue had no preparation.
func (h *issueCmd) Prepare(ctx context.Context) error {
	var err error
	h.number, err = h.s.prepareNumber(ctx, api.CommandIssue, h.cmd.IdempotencyKey, polapi.DocumentTypeStockIssue, h.cmd.MovementID,
		func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			b, r, err := h.load(ctx, exec, postgres.NoLock)
			if err != nil {
				return err
			}
			_, err = h.judge(ctx, exec, d, b, r, postgres.NoLock)
			return err
		})
	return err
}

func (h *issueCmd) load(ctx context.Context, exec bentopg.Executor, lock postgres.Lock) (*ledger.Balance, *reservation.Reservation, error) {
	b, err := postgres.LoadBalance(ctx, exec, scope(ctx), keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind), lock)
	if err != nil || h.cmd.ReservationID == "" {
		return b, nil, err
	}
	r, err := postgres.LoadReservation(ctx, exec, scope(ctx), h.cmd.ReservationID, lock)
	return b, r, err
}

func (h *issueCmd) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	h.bal, h.res, err = h.load(ctx, exec, postgres.ForUpdate)
	return err
}

// judge judges the issue from bal under res — as read, or as locked, the cost layers read with lock —
// every check of the command in its order, and returns what it writes.
func (h *issueCmd) judge(ctx context.Context, exec bentopg.Executor, d authorization.Decision, bal *ledger.Balance, res *reservation.Reservation,
	lock postgres.Lock) (outPlan, error) {
	if err := h.s.requireEnabled(ctx, exec); err != nil {
		return outPlan{}, err
	}
	if err := stockErr(ledger.IssueSource(h.cmd.SourceKind)); err != nil {
		return outPlan{}, err
	}
	qty, err := qtyOf(h.cmd.Quantity)
	if err != nil {
		return outPlan{}, err
	}
	return h.s.judgeOut(ctx, exec, d, outbound{
		id: h.cmd.MovementID, key: keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind),
		kind: ledger.KindIssue, qty: qty, unit: h.cmd.UnitID, revision: h.cmd.UnitRevision,
		sourceKind: h.cmd.SourceKind, sourceID: h.cmd.SourceID, sourceLine: h.cmd.SourceLineID,
		reason: h.cmd.Reason, at: h.cmd.IssuedAt, atPath: "/args/issued_at", bal: bal, res: res, reservationID: h.cmd.ReservationID,
		event: api.EventStockIssued,
	}, lock)
}

func (h *issueCmd) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	plan, err := h.judge(ctx, exec, d, h.bal, h.res, postgres.ForUpdate)
	if err != nil {
		return action.Outcome{}, err
	}
	if !ledger.DocumentNumber(h.number) {
		return action.Outcome{}, errNumberNotPrepared
	}
	plan.out.number = h.number
	return h.s.writeOut(ctx, exec, d, plan)
}

type adjustCmd struct {
	s      Service
	cmd    api.AdjustStock
	bal    *ledger.Balance
	known  bool   // the SKU, to CAT; asked for an adjustment in
	number string // the stock adjustment's number POL issued in the preparation (S7-12)
}

// Prepare judges the adjustment on the balance as read, and takes the stock adjustment's number
// (prepareNumber, S7-12). Before S7-12 stock.adjust had no preparation.
func (h *adjustCmd) Prepare(ctx context.Context) error {
	var err error
	if h.cmd.Direction == api.AdjustIn {
		if h.known, err = h.s.skuKnown(ctx, h.cmd.SkuID); err != nil {
			return err
		}
	}
	h.number, err = h.s.prepareNumber(ctx, api.CommandAdjust, h.cmd.IdempotencyKey, polapi.DocumentTypeStockAdjustment, h.cmd.MovementID,
		func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			b, err := postgres.LoadBalance(ctx, exec, scope(ctx), keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind), postgres.NoLock)
			if err != nil {
				return err
			}
			_, _, err = h.judge(ctx, exec, d, b, postgres.NoLock)
			return err
		})
	return err
}

func (h *adjustCmd) Lock(ctx context.Context, exec bentopg.Executor) error {
	b, err := postgres.LoadBalance(ctx, exec, scope(ctx), keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind), postgres.ForUpdate)
	h.bal = b
	return err
}

// judge judges the adjustment of bal — as read, or as locked, the cost layers of an adjustment out
// read with lock — every check of the command in its order, and returns what it writes: in or out.
func (h *adjustCmd) judge(ctx context.Context, exec bentopg.Executor, d authorization.Decision, bal *ledger.Balance,
	lock postgres.Lock) (*inPlan, *outPlan, error) {
	if err := h.s.requireEnabled(ctx, exec); err != nil {
		return nil, nil, err
	}
	qty, err := qtyOf(h.cmd.Quantity)
	if err != nil {
		return nil, nil, err
	}
	key := keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind)
	if h.cmd.Direction == api.AdjustIn {
		in, err := h.s.judgeIn(ctx, exec, d, inbound{
			id: h.cmd.MovementID, key: key, kind: ledger.KindAdjustIn, qty: qty, unit: h.cmd.UnitID, revision: h.cmd.UnitRevision,
			currency: h.cmd.Currency, minor: h.cmd.MinorUnits, cost: h.cmd.UnitCostMinor, basis: h.cmd.PriceBasisQty,
			reason: h.cmd.Reason, at: h.cmd.AdjustedAt, atPath: "/args/adjusted_at", known: h.known, bal: bal,
			event: api.EventStockAdjusted,
		})
		if err != nil {
			return nil, nil, err
		}
		return &in, nil, nil
	}
	out, err := h.s.judgeOut(ctx, exec, d, outbound{
		id: h.cmd.MovementID, key: key, kind: ledger.KindAdjustOut, qty: qty, unit: h.cmd.UnitID, revision: h.cmd.UnitRevision,
		reason: h.cmd.Reason, at: h.cmd.AdjustedAt, atPath: "/args/adjusted_at", bal: bal, event: api.EventStockAdjusted,
	}, lock)
	if err != nil {
		return nil, nil, err
	}
	return nil, &out, nil
}

func (h *adjustCmd) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	in, out, err := h.judge(ctx, exec, d, h.bal, postgres.ForUpdate)
	if err != nil {
		return action.Outcome{}, err
	}
	if !ledger.DocumentNumber(h.number) {
		return action.Outcome{}, errNumberNotPrepared
	}
	if in != nil {
		in.in.number = h.number
		return h.s.writeIn(ctx, exec, d, *in)
	}
	out.out.number = h.number
	return h.s.writeOut(ctx, exec, d, *out)
}

type placeCmd struct {
	s   Service
	cmd api.PlaceReservation
	bal *ledger.Balance
}

func (h *placeCmd) Lock(ctx context.Context, exec bentopg.Executor) error {
	b, err := postgres.LoadBalance(ctx, exec, scope(ctx), keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind), postgres.ForUpdate)
	h.bal = b
	return err
}

func (h *placeCmd) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.s.requireEnabled(ctx, exec); err != nil {
		return action.Outcome{}, err
	}
	if taken, err := postgres.LoadReservation(ctx, exec, scope(ctx), h.cmd.ReservationID, postgres.NoLock); err != nil || taken != nil {
		if err != nil {
			return action.Outcome{}, err
		}
		return action.Outcome{}, api.Reject(api.CodeBusinessKeyConflict, "/args/reservation_id", "")
	}
	if h.bal == nil {
		return action.Outcome{}, api.Reject(api.CodeStockInsufficient, "/args/quantity", "available "+textDec(kernel.Decimal{}))
	}
	qty, err := qtyOf(h.cmd.Quantity)
	if err != nil {
		return action.Outcome{}, err
	}
	if h.bal.UnitID != h.cmd.UnitID || h.bal.UnitRevision != h.cmd.UnitRevision {
		return action.Outcome{}, stockErr(ledger.ErrUnit)
	}
	next, err := ledger.Place(h.bal.OnHand, h.bal.Reserved, qty)
	if err != nil {
		return action.Outcome{}, api.Reject(api.CodeStockInsufficient, "/args/quantity", "available "+textDec(h.bal.Available()))
	}
	expected := h.bal.RowVersion
	h.bal.Reserved = next
	h.bal.RowVersion++
	if err = postgres.SaveBalance(ctx, exec, scope(ctx), *h.bal, expected); err != nil {
		return action.Outcome{}, stockErr(err)
	}
	kind, id, team, _ := actorOf(d)
	res := reservation.Reservation{ID: h.cmd.ReservationID, SKU: h.cmd.SkuID, Location: h.cmd.LocationID, Batch: h.cmd.BatchID,
		Custody: h.cmd.CustodyKind, OrderID: h.cmd.OrderID, OrderLineID: h.cmd.OrderLineID, Quantity: qty, Remaining: qty,
		Status: reservation.StatusActive, UnitID: h.cmd.UnitID, UnitRevision: h.cmd.UnitRevision, RowVersion: 1,
		OwnerActor: id, OwnerTeam: team}
	if err = postgres.InsertReservation(ctx, exec, scope(ctx), res); err != nil {
		return action.Outcome{}, err
	}
	_ = kind
	return action.Outcome{ObjectID: res.ID, RowVersion: 1, Status: api.StatusActive, Events: []action.Event{{
		Type: api.EventReservationPlaced, AggregateType: "Reservation", AggregateID: res.ID, AggregateVersion: 1,
		Fields: map[string]any{
			"reservation_id": res.ID, "sku_id": res.SKU, "location_id": res.Location, "batch_id": res.Batch,
			"quantity": textDec(qty), "unit_id": res.UnitID, "order_id": res.OrderID, "order_line_id": res.OrderLineID,
		},
	}}}, nil
}

type releaseCmd struct {
	s   Service
	cmd api.ReleaseReservation
	bal *ledger.Balance
	res *reservation.Reservation
}

func (h *releaseCmd) Lock(ctx context.Context, exec bentopg.Executor) error {
	// The balance key is read with no lock. The balance is then locked before the reservation,
	// the same order as reservation.place, stock.issue and StockAvailability v1.
	r, err := postgres.LoadReservation(ctx, exec, scope(ctx), h.cmd.ReservationID, postgres.NoLock)
	if err != nil || r == nil {
		h.res = r
		return err
	}
	b, err := postgres.LoadBalance(ctx, exec, scope(ctx), keyOf(r.SKU, r.Location, r.Batch, r.Custody), postgres.ForUpdate)
	if err != nil {
		return err
	}
	h.bal = b
	h.res, err = postgres.LoadReservation(ctx, exec, scope(ctx), h.cmd.ReservationID, postgres.ForUpdate)
	return err
}

func (h *releaseCmd) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.s.requireEnabled(ctx, exec); err != nil {
		return action.Outcome{}, err
	}
	if h.res == nil || h.bal == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/reservation_id", "")
	}
	if h.res.RowVersion != h.cmd.ExpectedVersion {
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	expectedRes := h.res.RowVersion
	back, ok := h.res.Release()
	if !ok {
		return action.Outcome{}, api.Reject(api.CodeStockReservationConflict, "/args/reservation_id", "")
	}
	if h.bal.Reserved.Cmp(back) < 0 {
		return action.Outcome{}, api.Reject(api.CodeStockReservationConflict, "/args/reservation_id", "")
	}
	expectedBal := h.bal.RowVersion
	h.bal.Reserved = h.bal.Reserved.Sub(back)
	h.bal.RowVersion++
	if err := postgres.SaveBalance(ctx, exec, scope(ctx), *h.bal, expectedBal); err != nil {
		return action.Outcome{}, stockErr(err)
	}
	if err := postgres.SaveReservation(ctx, exec, scope(ctx), *h.res, expectedRes); err != nil {
		return action.Outcome{}, stockErr(err)
	}
	_ = d
	return action.Outcome{ObjectID: h.res.ID, RowVersion: h.res.RowVersion, Status: api.StatusReleased, Events: []action.Event{{
		Type: api.EventReservationReleased, AggregateType: "Reservation", AggregateID: h.res.ID, AggregateVersion: h.res.RowVersion,
		Fields: map[string]any{
			"reservation_id": h.res.ID, "sku_id": h.res.SKU, "quantity": textDec(back), "unit_id": h.res.UnitID,
			"released_at": kernel.FormatTimestamp(h.s.Clock.Now()),
		},
	}}}, nil
}

type handoverCmd struct {
	s    Service
	cmd  api.RecordHandover
	from *ledger.Balance
	to   *ledger.Balance
}

func (h *handoverCmd) Lock(ctx context.Context, exec bentopg.Executor) error {
	from := keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind)
	to := keyOf(h.cmd.SkuID, h.cmd.ToLocationID, h.cmd.ToBatchID, h.cmd.ToCustodyKind)
	keys := []ledger.Key{from}
	if h.cmd.Kind == api.HandoverTransfer || h.cmd.Kind == api.HandoverReturn {
		if to.Less(from) {
			keys = []ledger.Key{to, from}
		} else {
			keys = []ledger.Key{from, to}
		}
	}
	for _, k := range keys {
		b, err := postgres.LoadBalance(ctx, exec, scope(ctx), k, postgres.ForUpdate)
		if err != nil {
			return err
		}
		if k.Same(from) {
			h.from = b
		} else {
			h.to = b
		}
	}
	return nil
}

func (h *handoverCmd) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.s.requireEnabled(ctx, exec); err != nil {
		return action.Outcome{}, err
	}
	out, in, err := ledger.HandoverMoves(h.cmd.Kind)
	if err != nil {
		return action.Outcome{}, stockErr(err)
	}
	qty, err := qtyOf(h.cmd.Quantity)
	if err != nil {
		return action.Outcome{}, err
	}
	from := keyOf(h.cmd.SkuID, h.cmd.LocationID, h.cmd.BatchID, h.cmd.CustodyKind)
	var total int64
	posted, err := h.s.postOut(ctx, exec, d, outbound{
		id: h.cmd.MovementID, key: from, kind: h.cmd.Kind, qty: qty, unit: h.cmd.UnitID, revision: h.cmd.UnitRevision,
		sourceKind: ledger.SourceHandover, sourceID: h.cmd.MovementID, sourceLine: "out", reason: h.cmd.Reason,
		bal: h.from, event: api.EventStockIssued, total: &total,
	})
	if err != nil || !in {
		_ = out
		return posted, err
	}
	// The inbound layer is priced so issuing the whole quantity returns the same minor total.
	// Both movements are one transaction. The receipt names the outbound movement and carries
	// both facts, so a transfer or a return is not only the departure.
	if h.from == nil {
		return action.Outcome{}, api.Reject(api.CodeStockInsufficient, "/args/quantity", "available "+textDec(kernel.Decimal{}))
	}
	arrived, err := h.s.postIn(ctx, exec, d, inbound{
		id: h.cmd.CounterMovementID, key: keyOf(h.cmd.SkuID, h.cmd.ToLocationID, h.cmd.ToBatchID, h.cmd.ToCustodyKind),
		kind: h.cmd.Kind, qty: qty, unit: h.cmd.UnitID, revision: h.cmd.UnitRevision,
		currency: h.from.Currency, minor: h.from.MinorUnits, minorUnits: h.from.MinorUnits,
		costMinor: total, basisQty: qty,
		sourceKind: ledger.SourceHandover, sourceID: h.cmd.MovementID, sourceLine: "in", reason: h.cmd.Reason,
		bal: h.to, known: true, event: api.EventStockReceived,
	})
	if err != nil {
		return action.Outcome{}, err
	}
	posted.Events = append(posted.Events, arrived.Events...)
	return posted, nil
}

type inbound struct {
	id, kind, unit, currency, cost, basis, sourceKind, sourceID, sourceLine, reason, at, atPath, event string
	revision                                                                                           int64
	minor, minorUnits                                                                                  int
	qty, basisQty                                                                                      kernel.Decimal
	costMinor                                                                                          int64
	key                                                                                                ledger.Key
	links                                                                                              []api.LineageLink
	bal                                                                                                *ledger.Balance // nil: goods that did not lie there before
	known                                                                                              bool            // whether they are a SKU of CAT; asked where bal is nil
	number                                                                                             string          // the movement's formal number (S7-12); "" for a handover
}

type outbound struct {
	id, kind, unit, sourceKind, sourceID, sourceLine, reason, at, atPath, event, reservationID string
	revision                                                                                   int64
	qty                                                                                        kernel.Decimal
	key                                                                                        ledger.Key
	bal                                                                                        *ledger.Balance
	res                                                                                        *reservation.Reservation
	total                                                                                      *int64
	number                                                                                     string // the movement's formal number (S7-12); "" for a handover
}

func keyOf(sku, location, batch, custody string) ledger.Key {
	return ledger.Key{SKU: sku, Location: location, Batch: batch, Custody: custody}
}

// inPlan is an inbound movement as judgeIn judged it: what writeIn writes. bal is the balance after
// the movement, a copy; expected its row version before (0: a new balance).
type inPlan struct {
	in       inbound
	when     time.Time
	cost     int64
	basis    kernel.Decimal
	bal      ledger.Balance
	expected int64
	links    []batchlineage.Link
}

// judgeIn judges inbound movement in on in.bal — the balance as read or as locked, which it does not
// change — and returns what writeIn writes.
func (s Service) judgeIn(ctx context.Context, exec bentopg.Executor, d authorization.Decision, in inbound) (inPlan, error) {
	if taken, err := postgres.LoadMovement(ctx, exec, scope(ctx), in.id); err != nil || taken != nil {
		if err != nil {
			return inPlan{}, err
		}
		return inPlan{}, api.Reject(api.CodeBusinessKeyConflict, "/args/movement_id", "")
	}
	if in.bal == nil && !in.known {
		return inPlan{}, errUnknownSku()
	}
	when, err := instant(s.Clock, in.at, in.atPath)
	if err != nil {
		return inPlan{}, err
	}
	var cost int64
	var basis kernel.Decimal
	if in.basisQty.Sign() > 0 {
		cost, basis = in.costMinor, in.basisQty
	} else {
		cost, err = minorOf(in.currency, in.minor, in.cost)
		if err != nil {
			return inPlan{}, err
		}
		basis, err = qtyOf(in.basis)
		if err != nil {
			return inPlan{}, err
		}
		in.minorUnits = in.minor
	}
	_, actor, team, _ := actorOf(d)
	bal := ledger.Balance{Key: in.key, UnitID: in.unit, UnitRevision: in.revision, Currency: in.currency, MinorUnits: in.minorUnits, OwnerActor: actor,
		OwnerTeam: team}
	if in.bal != nil {
		bal = *in.bal
	}
	expected := bal.RowVersion
	if err = ledger.Receive(&bal, in.qty, in.unit, in.revision, in.currency, in.minorUnits); err != nil {
		return inPlan{}, stockErr(err)
	}
	links := make([]batchlineage.Link, 0, len(in.links))
	for _, link := range in.links {
		norm, err := batchlineage.Normalize(link.InputBatchID, link.OutputBatchID, link.ShipmentID, link.ShipmentLineID, link.Quantity, in.unit, in.revision)
		if err != nil {
			return inPlan{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/lineage", "")
		}
		links = append(links, norm)
	}
	return inPlan{in: in, when: when, cost: cost, basis: basis, bal: bal, expected: expected, links: links}, nil
}

// postIn judges and writes inbound movement in.
func (s Service) postIn(ctx context.Context, exec bentopg.Executor, d authorization.Decision, in inbound) (action.Outcome, error) {
	plan, err := s.judgeIn(ctx, exec, d, in)
	if err != nil {
		return action.Outcome{}, err
	}
	return s.writeIn(ctx, exec, d, plan)
}

// writeIn writes the inbound movement judgeIn judged: the balance, the movement with its number, its
// cost layer and its lineage, and its event.
func (s Service) writeIn(ctx context.Context, exec bentopg.Executor, d authorization.Decision, plan inPlan) (action.Outcome, error) {
	in, when, cost, basis, bal := plan.in, plan.when, plan.cost, plan.basis, plan.bal
	var err error
	if plan.expected == 0 {
		bal.RowVersion = 1
		if err = postgres.InsertBalance(ctx, exec, scope(ctx), bal); err != nil {
			return action.Outcome{}, err
		}
	} else {
		bal.RowVersion = plan.expected + 1
		if err = postgres.SaveBalance(ctx, exec, scope(ctx), bal, plan.expected); err != nil {
			return action.Outcome{}, stockErr(err)
		}
	}
	if in.bal != nil {
		*in.bal = bal
	}
	kind, actor, team, epoch := actorOf(d)
	if err = postgres.InsertMovement(ctx, exec, scope(ctx), postgres.Movement{
		ID: in.id, Kind: in.kind, Key: in.key, Quantity: in.qty, UnitID: in.unit, UnitRev: in.revision,
		SourceKind: in.sourceKind, SourceID: in.sourceID, SourceLine: in.sourceLine, Reason: in.reason, At: when,
		ActorKind: kind, ActorID: actor, Epoch: epoch, OwnerActor: actor, OwnerTeam: team, Number: in.number,
	}); err != nil {
		return action.Outcome{}, err
	}
	layerID := action.NewID("lay", when)
	if err = postgres.InsertLayer(ctx, exec, scope(ctx), ledger.Layer{
		ID: layerID, MovementID: in.id, Key: in.key, Currency: in.currency, MinorUnits: in.minorUnits, UnitCostMinor: cost,
		Basis: basis, Original: in.qty, Remaining: in.qty, ReceivedAt: when,
	}); err != nil {
		return action.Outcome{}, err
	}
	if err = writeLineage(ctx, exec, in.id, plan.links, in.unit, in.revision, when); err != nil {
		return action.Outcome{}, err
	}
	fields := map[string]any{
		"movement_id": in.id, "sku_id": in.key.SKU, "location_id": in.key.Location, "batch_id": in.key.Batch,
		"custody_kind": in.key.Custody, "quantity": textDec(in.qty), "unit_id": in.unit, "unit_cost_minor": cost,
		"currency": in.currency, "layer_id": layerID, "received_at": kernel.FormatTimestamp(when),
		"source_kind": in.sourceKind, "source_id": in.sourceID,
	}
	if in.event == api.EventStockAdjusted {
		fields = map[string]any{
			"movement_id": in.id, "sku_id": in.key.SKU, "location_id": in.key.Location, "batch_id": in.key.Batch,
			"custody_kind": in.key.Custody, "quantity_delta": textDec(in.qty), "unit_id": in.unit,
			"reason": in.reason, "adjusted_at": kernel.FormatTimestamp(when),
		}
	}
	if in.number != "" {
		fields["number"] = in.number // the goods receipt's or the stock adjustment's formal number (S7-12)
	}
	return action.Outcome{ObjectID: in.id, RowVersion: bal.RowVersion, Status: statusOf(in.kind), Events: []action.Event{{
		Type: in.event, AggregateType: "StockLedger", AggregateID: in.id, AggregateVersion: bal.RowVersion, Fields: fields,
	}}}, nil
}

// outPlan is an outbound movement as judgeOut judged it: what writeOut writes. bal and res are the
// balance and the reservation after the movement, copies; takes are the cost layers it allocates.
type outPlan struct {
	out         outbound
	when        time.Time
	bal         ledger.Balance
	expected    int64
	res         *reservation.Reservation
	resExpected int64
	layers      []ledger.Layer
	takes       []ledger.Take
}

// judgeOut judges outbound movement out on out.bal and out.res — as read or as locked, which it does
// not change — and the balance's cost layers, read with lock, and returns what writeOut writes.
func (s Service) judgeOut(ctx context.Context, exec bentopg.Executor, _ authorization.Decision, out outbound, lock postgres.Lock) (outPlan, error) {
	if taken, err := postgres.LoadMovement(ctx, exec, scope(ctx), out.id); err != nil || taken != nil {
		if err != nil {
			return outPlan{}, err
		}
		return outPlan{}, api.Reject(api.CodeBusinessKeyConflict, "/args/movement_id", "")
	}
	if out.bal == nil {
		return outPlan{}, api.Reject(api.CodeStockInsufficient, "/args/quantity", "available "+textDec(kernel.Decimal{}))
	}
	bal := *out.bal
	if bal.UnitID != out.unit || bal.UnitRevision != out.revision {
		return outPlan{}, stockErr(ledger.ErrUnit)
	}
	when, err := instant(s.Clock, out.at, out.atPath)
	if err != nil {
		return outPlan{}, err
	}
	plan := outPlan{out: out, when: when, expected: bal.RowVersion}
	if out.reservationID != "" {
		matched := out.res != nil && out.res.Status == reservation.StatusActive && out.res.SKU == out.key.SKU &&
			out.res.Location == out.key.Location && out.res.Batch == out.key.Batch && out.res.Custody == out.key.Custody
		if !matched {
			return outPlan{}, api.Reject(api.CodeStockReservationConflict, "/args/reservation_id", "")
		}
		if err = stockErr(ledger.IssueReservation(out.res.OrderID)); err != nil {
			return outPlan{}, err
		}
		if out.res.Remaining.Cmp(out.qty) < 0 {
			return outPlan{}, api.Reject(api.CodeStockReservationConflict, "/args/reservation_id", "")
		}
		res := *out.res
		plan.res, plan.resExpected = &res, res.RowVersion
		on, reserved, _, err := ledger.ReservedIssue(bal.OnHand, bal.Reserved, res.Remaining, out.qty)
		if err != nil {
			return outPlan{}, api.Reject(api.CodeStockInsufficient, "/args/quantity", "available "+textDec(bal.Available()))
		}
		if !res.Consume(out.qty) {
			return outPlan{}, api.Reject(api.CodeStockReservationConflict, "/args/reservation_id", "")
		}
		bal.OnHand, bal.Reserved = on, reserved
	} else {
		on, err := ledger.UnreservedIssue(bal.OnHand, bal.Reserved, out.qty)
		if err != nil {
			return outPlan{}, api.Reject(api.CodeStockInsufficient, "/args/quantity", "available "+textDec(bal.Available()))
		}
		bal.OnHand = on
	}
	if plan.layers, err = postgres.LoadLayers(ctx, exec, scope(ctx), out.key, lock); err != nil {
		return outPlan{}, err
	}
	if plan.takes, err = ledger.AllocateFIFO(plan.layers, out.qty); err != nil {
		return outPlan{}, stockErr(err)
	}
	plan.bal = bal
	return plan, nil
}

// postOut judges and writes outbound movement out.
func (s Service) postOut(ctx context.Context, exec bentopg.Executor, d authorization.Decision, out outbound) (action.Outcome, error) {
	plan, err := s.judgeOut(ctx, exec, d, out, postgres.ForUpdate)
	if err != nil {
		return action.Outcome{}, err
	}
	return s.writeOut(ctx, exec, d, plan)
}

// writeOut writes the outbound movement judgeOut judged: the balance, the reservation, the cost
// layers it takes from, the movement with its number and its allocations, and its event.
func (s Service) writeOut(ctx context.Context, exec bentopg.Executor, d authorization.Decision, plan outPlan) (action.Outcome, error) {
	out, when, bal, layers, takes := plan.out, plan.when, plan.bal, plan.layers, plan.takes
	if out.total != nil {
		*out.total = ledger.TotalMinor(takes)
	}
	bal.RowVersion = plan.expected + 1
	if err := postgres.SaveBalance(ctx, exec, scope(ctx), bal, plan.expected); err != nil {
		return action.Outcome{}, stockErr(err)
	}
	*out.bal = bal
	if plan.res != nil {
		if err := postgres.SaveReservation(ctx, exec, scope(ctx), *plan.res, plan.resExpected); err != nil {
			return action.Outcome{}, stockErr(err)
		}
		*out.res = *plan.res
	}
	for _, take := range takes {
		for i := range layers {
			if layers[i].ID == take.LayerID {
				if err := postgres.SaveLayerRemaining(ctx, exec, scope(ctx), layers[i].ID, layers[i].Remaining.Sub(take.Quantity)); err != nil {
					return action.Outcome{}, err
				}
			}
		}
	}
	kind, actor, team, epoch := actorOf(d)
	if err := postgres.InsertMovement(ctx, exec, scope(ctx), postgres.Movement{
		ID: out.id, Kind: out.kind, Key: out.key, Quantity: out.qty, UnitID: out.unit, UnitRev: out.revision,
		SourceKind: out.sourceKind, SourceID: out.sourceID, SourceLine: out.sourceLine, Reason: out.reason, At: when,
		ActorKind: kind, ActorID: actor, Epoch: epoch, OwnerActor: actor, OwnerTeam: team, Number: out.number,
	}); err != nil {
		return action.Outcome{}, err
	}
	currency := bal.Currency
	for _, take := range takes {
		cur := currency
		for _, layer := range layers {
			if layer.ID == take.LayerID {
				cur = layer.Currency
			}
		}
		if err := postgres.InsertAllocation(ctx, exec, scope(ctx), postgres.Allocation{
			ID: action.NewID("alc", when), MovementID: out.id, LayerID: take.LayerID, Quantity: take.Quantity,
			AmountMinor: take.AmountMinor, Currency: cur,
		}); err != nil {
			return action.Outcome{}, err
		}
	}
	fields := map[string]any{
		"movement_id": out.id, "sku_id": out.key.SKU, "location_id": out.key.Location, "batch_id": out.key.Batch,
		"custody_kind": out.key.Custody, "quantity": textDec(out.qty), "unit_id": out.unit,
		"reservation_id": out.reservationID, "shipment_id": "", "shipment_line_id": "",
	}
	if out.event == api.EventStockAdjusted {
		fields = map[string]any{
			"movement_id": out.id, "sku_id": out.key.SKU, "location_id": out.key.Location, "batch_id": out.key.Batch,
			"custody_kind": out.key.Custody, "quantity_delta": "-" + textDec(out.qty), "unit_id": out.unit,
			"reason": out.reason, "adjusted_at": kernel.FormatTimestamp(when),
		}
	}
	if out.number != "" {
		fields["number"] = out.number // the goods issue's or the stock adjustment's formal number (S7-12)
	}
	return action.Outcome{ObjectID: out.id, RowVersion: bal.RowVersion, Status: statusOf(out.kind), Events: []action.Event{{
		Type: out.event, AggregateType: "StockLedger", AggregateID: out.id, AggregateVersion: bal.RowVersion, Fields: fields,
	}}}, nil
}

func writeLineage(ctx context.Context, exec bentopg.Executor, movementID string, links []batchlineage.Link, unit string, revision int64, at time.Time) error {
	for _, norm := range links {
		if err := postgres.InsertLineage(ctx, exec, scope(ctx), postgres.Lineage{
			ID: action.NewID("lin", at), MovementID: movementID, InputBatchID: norm.InputBatchID, OutputKind: norm.OutputKind,
			OutputBatchID: norm.OutputBatchID, OutputID: norm.OutputID, OutputLineID: norm.OutputLineID,
			Quantity: norm.Quantity, UnitID: unit, UnitRevision: revision, At: at,
		}); err != nil {
			return err
		}
	}
	return nil
}

func statusOf(kind string) string {
	switch kind {
	case ledger.KindReceive:
		return api.StatusReceived
	case ledger.KindIssue, ledger.KindShipmentIssue:
		return api.StatusIssued
	case ledger.KindAdjustIn, ledger.KindAdjustOut:
		return api.StatusAdjusted
	default:
		return kind
	}
}
