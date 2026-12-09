package application

import (
	"context"
	"slices"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/application"
	cc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/customercredit"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	oa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderaccount"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// confirmSettlement runs settlement.confirm (STL-INV-001, R30, R31, D-4; human only). Before the
// transaction it reads the source lines — FUL's shipment lines (ShipmentLineRef v1) or PUR's
// delivery lines (PurchaseSettlementSource v1) — and the evidence (EVD). Inside it, for a sales
// statement, it locks the order account and the fund records of the order's standing stage
// applications FOR UPDATE in ID order (tactical lockOrder: 资金记录根与订单账户或结算单根按 ID 排序), so
// two statements of one order and every application or unapply of its stages commit one after the
// other; then the authority guard. It reads under those locks which source lines a standing statement
// settles and what the order's statements put on each stage, writes the statement, its lines and
// installments, and moves the stage applications to the receivable. Two purchase statements of one
// delivery line race on the source index: the second waits and fails, and the ledger's retry finds
// the line settled (SETTLEMENT_SOURCE_DUPLICATE).
//
// S7-12 batch 4: the statement is confirmed with its formal number, which POL issues in the preparation
// (numbers.go): of document type sales_statement for a sales statement, purchase_statement for a purchase
// statement — the kind of the statement the judgement forms from its sources, never another member.
type confirmSettlement struct {
	s          Service
	cmd        api.ConfirmSettlement
	shipments  map[api.SettlementSourceRef]ShipmentSource
	deliveries map[api.SettlementSourceRef]DeliverySource
	evidence   map[string]bool
	number     string // the statement's number POL issued in the preparation (S7-12 batch 4)
	numbered   string // the kind of the statement the number was taken for

	taken    bool
	orderID  string
	account  *oa.Account
	standing []fa.Application
	stale    bool
	moved    []fa.Move
}

// Prepare reads the source lines (FUL or PUR) and the evidence (EVD), then judges the confirmation with
// judge on STL's own rows as read — the statement ID, the order account (sales), the source lines settled
// and what the order's statements put on its stages, without a lock — and, when it would confirm the
// statement, POL issues its number (S7-12 batch 4; number.issue as the confirming human, NumberIssue v1,
// R33; by the document type of the statement's kind and no sequence: the company's rule in force for the
// type, no other; business reference the statement ID, so a confirmation that does not commit and is sent
// again is confirmed with the same number). A confirmation the state as read refuses takes no number and is
// not refused here: the transaction decides, as before.
func (h *confirmSettlement) Prepare(ctx context.Context) error {
	h.number, h.numbered = "", ""
	var err error
	if h.cmd.StatementKind == api.StatementSales {
		h.shipments, err = h.s.Upstream.Shipments.ResolveShipmentSources(ctx, h.cmd.Sources)
	} else {
		h.deliveries, err = h.s.Upstream.Deliveries.ResolveDeliverySources(ctx, h.cmd.Sources)
	}
	if err != nil {
		return err
	}
	if len(h.cmd.EvidenceIDs) > 0 {
		if h.evidence, err = h.s.resolveEvidence(ctx, h.cmd.EvidenceIDs); err != nil {
			return err
		}
	}
	var st *settlement.Statement
	err = h.s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		existing, err := postgres.LoadStatement(ctx, exec, sc, h.cmd.StatementID, false)
		if err != nil {
			return err
		}
		var account *oa.Account
		if order := h.order(); order != "" {
			if account, err = postgres.LoadAccount(ctx, exec, sc, order, false); err != nil {
				return err
			}
		}
		st, err = h.judge(ctx, exec, d, existing != nil, account, false, kernel.Instant(h.s.Clock.Now()))
		return err
	})
	if err != nil || st == nil {
		return passed(err) // the transaction decides, and takes no number
	}
	if st.Kind == settlement.KindSales {
		h.number, err = h.s.issueNumber(ctx, api.CommandConfirmSettlement, h.cmd.IdempotencyKey, polapi.DocumentTypeSalesStatement, st.ID,
			"/args/statement_id")
	} else {
		h.number, err = h.s.issueNumber(ctx, api.CommandConfirmSettlement, h.cmd.IdempotencyKey, polapi.DocumentTypePurchaseStatement, st.ID,
			"/args/statement_id")
	}
	h.numbered = st.Kind
	return err
}

// order is the order of a sales statement's sources as FUL showed them: the first source line FUL shows
// ("" for a purchase statement, or when FUL shows none).
func (h *confirmSettlement) order() string {
	if h.cmd.StatementKind != api.StatementSales {
		return ""
	}
	for _, ref := range h.cmd.Sources {
		if src, ok := h.shipments[ref]; ok {
			return src.Line.OrderID
		}
	}
	return ""
}

// root is an aggregate root to lock FOR UPDATE; roots lock in ID order (kind breaks a tie).
type root struct {
	id, kind string
}

func sortRoots(roots []root) {
	slices.SortFunc(roots, func(a, b root) int {
		if a.id != b.id {
			if a.id < b.id {
				return -1
			}
			return 1
		}
		if a.kind < b.kind {
			return -1
		}
		if a.kind > b.kind {
			return 1
		}
		return 0
	})
}

const (
	rootFund      = "fund_record"
	rootAccount   = "order_account"
	rootStatement = "settlement_statement"
)

func (h *confirmSettlement) Lock(ctx context.Context, exec bentopg.Executor) error {
	sc := scope(ctx)
	h.taken, h.orderID, h.account, h.standing, h.stale, h.moved = false, "", nil, nil, false, nil
	st, err := postgres.LoadStatement(ctx, exec, sc, h.cmd.StatementID, false)
	if err != nil {
		return err
	}
	h.taken = st != nil
	if h.orderID = h.order(); h.orderID == "" {
		return nil
	}
	pre, err := postgres.StandingStageApplications(ctx, exec, sc, h.orderID, 1<<62)
	if err != nil {
		return err
	}
	roots := []root{{id: h.orderID, kind: rootAccount}}
	locked := map[string]bool{}
	for _, x := range pre {
		if !locked[x.FundRecordID] {
			locked[x.FundRecordID] = true
			roots = append(roots, root{id: x.FundRecordID, kind: rootFund})
		}
	}
	sortRoots(roots)
	for _, r := range roots {
		if r.kind == rootAccount {
			if h.account, err = postgres.LoadAccount(ctx, exec, sc, r.id, true); err != nil {
				return err
			}
		} else if _, err = postgres.LoadFund(ctx, exec, sc, r.id, true); err != nil {
			return err
		}
	}
	if h.account == nil {
		return nil
	}
	if h.standing, err = postgres.StandingStageApplications(ctx, exec, sc, h.orderID, h.account.OrderRevision); err != nil {
		return err
	}
	for _, x := range h.standing {
		if !locked[x.FundRecordID] {
			// A stage application on another fund committed between the read and the account lock.
			h.stale = true
		}
	}
	return nil
}

// judge judges the confirmation by d's actor at now on STL's own rows read through exec — under the
// transaction's locks, or as read in the preparation — every check of the command in its order: the
// statement ID not taken, the evidence, each source line and its upstream's verdict, the lines settled by
// a standing statement and, for a sales statement, the order's applications unchanged since the account was
// locked (stale; never in the preparation, which locks nothing), the order account and what the order's
// statements put on its stages. It returns the statement the command confirms, without its number.
func (h *confirmSettlement) judge(ctx context.Context, exec bentopg.Executor, d authorization.Decision, taken bool, account *oa.Account, stale bool,
	now time.Time) (*settlement.Statement, error) {
	sc, c := scope(ctx), h.cmd
	if taken {
		return nil, kernel.Reject(kernel.CodeInvalidState, "/args/statement_id", "The statement ID is taken")
	}
	if err := evidenceFound(h.evidence, c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return nil, err
	}
	keys := make([]settlement.SourceKey, 0, len(c.Sources))
	for i, ref := range c.Sources {
		p := "/args/sources/" + strconv.Itoa(i)
		var check func(string) error
		if c.StatementKind == api.StatementSales {
			src, ok := h.shipments[ref]
			if !ok {
				return nil, kernel.Reject(kernel.CodeReferenceInvalid, p, "FUL shows no such shipment line")
			}
			check = src.Check
			keys = append(keys, settlement.SourceKey{Kind: settlement.SourceShipmentLine, ID: ref.ShipmentID, LineID: ref.LineID})
		} else {
			src, ok := h.deliveries[ref]
			if !ok {
				return nil, kernel.Reject(kernel.CodeReferenceInvalid, p, "PUR shows no such supplier delivery line")
			}
			check = src.Check
			keys = append(keys, settlement.SourceKey{Kind: settlement.SourceDeliveryLine, ID: ref.DeliveryID, LineID: ref.LineID})
		}
		if check != nil {
			if err := check(p); err != nil {
				return nil, err
			}
		}
	}
	settled, err := postgres.SettledSources(ctx, exec, sc, keys)
	if err != nil {
		return nil, err
	}
	by := fundAct(d, now, "")
	if c.StatementKind != api.StatementSales {
		lines := make([]settlement.DeliveryLine, 0, len(c.Sources))
		for _, ref := range c.Sources {
			lines = append(lines, h.deliveries[ref].Line)
		}
		return settlement.Purchase(settlement.PurchaseInput{ID: c.StatementID, Lines: lines, Settled: settled, EvidenceIDs: c.EvidenceIDs,
			By: by, Team: d.Team})
	}
	if stale {
		return nil, kernel.Reject(kernel.CodeVersionConflict, "/args/sources", "The order's applications changed: send it again")
	}
	lines := make([]settlement.ShipmentLine, 0, len(c.Sources))
	for _, ref := range c.Sources {
		lines = append(lines, h.shipments[ref].Line)
	}
	var prior map[string]kernel.Money
	if account != nil {
		if prior, err = postgres.SettledByStage(ctx, exec, sc, account.OrderID, account.Currency()); err != nil {
			return nil, err
		}
	}
	return settlement.Sales(settlement.SalesInput{ID: c.StatementID, Account: account, Lines: lines, Settled: settled, Prior: prior,
		EvidenceIDs: c.EvidenceIDs, By: by, Team: d.Team})
}

func (h *confirmSettlement) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, now := scope(ctx), kernel.Instant(h.s.Clock.Now())
	st, err := h.judge(ctx, exec, d, h.taken, h.account, h.stale, now)
	if err != nil {
		return action.Outcome{}, err
	}
	if !numberPrepared(h.number, h.numbered, st.Kind) {
		return action.Outcome{}, errNumberNotPrepared
	}
	st.Number = h.number
	if st.Kind == settlement.KindSales {
		h.moved = fa.MoveToReceivable(st, h.standing, func() string { return action.NewID("app", now) }, fundAct(d, now, ""), d.Team)
	}
	if err = postgres.InsertStatement(ctx, exec, sc, st); err != nil {
		return action.Outcome{}, err
	}
	moved := make([]map[string]any, 0, len(h.moved))
	for _, m := range h.moved {
		if err = postgres.SaveMoved(ctx, exec, sc, m.From, now); err != nil {
			return action.Outcome{}, err
		}
		entry := map[string]any{"application_id": m.From.ID, "application_version": m.From.Version, "replacement_id": m.Replacement.ID}
		for _, x := range []*fa.Application{m.Replacement, m.Remainder} {
			if x == nil {
				continue
			}
			if err = postgres.InsertApplication(ctx, exec, sc, x); err != nil {
				return action.Outcome{}, err
			}
		}
		if m.Remainder != nil {
			entry["remainder_id"] = m.Remainder.ID
		}
		moved = append(moved, entry)
	}
	fields := map[string]any{"statement_id": st.ID, "statement_version": st.Version, "kind": st.Kind, "counterparty_id": st.CounterpartyID,
		"moved": moved, "number": st.Number} // number: the statement's formal number (S7-12 batch 4)
	if st.OrderID != "" {
		fields["order_id"], fields["order_revision"] = st.OrderID, st.OrderRevision
	}
	return action.Outcome{ObjectID: st.ID, RowVersion: st.Version, Status: st.Status, Events: []action.Event{{Type: api.EventSettlementConfirmed,
		AggregateType: "SettlementStatement", AggregateID: st.ID, AggregateVersion: st.Version, Fields: fields}}}, nil
}

// ConfirmSettlement confirms a sales or purchase settlement statement (settlement.confirm) with its formal
// number (S7-12 batch 4; POL document type sales_statement or purchase_statement). Human only. Prepared
// again when the transaction would confirm a statement its preparation took no number for (runNumbered).
func (s Service) ConfirmSettlement(ctx context.Context, cmd api.ConfirmSettlement) (api.StatementReceipt, error) {
	res, err := s.runNumbered(ctx, api.CommandConfirmSettlement, cmd.StatementID, "/args/statement_id", func() (api.Receipt, error) {
		h := &confirmSettlement{s: s, cmd: cmd}
		return s.run(ctx, action.Command{Name: api.CommandConfirmSettlement, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.StatementID}, cmd,
			cmd.Validate(), h)
	})
	if err != nil {
		return api.StatementReceipt{}, err
	}
	out := api.StatementReceipt{Receipt: res}
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc := scope(ctx)
		st, err := postgres.LoadStatement(ctx, exec, sc, res.ObjectID, false)
		if err != nil || st == nil {
			return err
		}
		applied, err := postgres.InstallmentApplied(ctx, exec, sc, st)
		if err != nil {
			return err
		}
		out.StatementKind, out.CounterpartyID, out.OrderID, out.Currency = st.Kind, st.CounterpartyID, st.OrderID, st.Currency().Code()
		out.AmountMinor, out.OpenMinor, out.Lines, out.Installments = st.Amount.MinorString(), st.Open(applied).MinorString(), len(st.Lines),
			len(st.Installments)
		apps, err := postgres.StatementApplications(ctx, exec, sc, st.ID)
		for _, x := range apps {
			if x.MovedFrom != "" {
				out.MovedApplications = append(out.MovedApplications, x.MovedFrom)
			}
		}
		return err
	})
	if err != nil || out.StatementKind != settlement.KindPurchase {
		return out, err
	}
	// S5R-D20: a purchase statement's confirmation shows its invoice_reversed flag (CNX, read after the commit).
	inv, err := s.invoicesOf(ctx, "", out.ObjectID)
	if err != nil {
		return out, err
	}
	f := inv[out.ObjectID]
	out.InvoicesShown = f.shown
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		st, err := postgres.LoadStatement(ctx, exec, scope(ctx), out.ObjectID, false)
		if err == nil && st != nil {
			out.InvoiceReversed, _ = invoiceFlag(st, f)
		}
		return err
	})
	return out, err
}

// lockStatementRoots locks the roots an application to statement st touches FOR UPDATE in ID order:
// its fund record (none for a credit note, an entity of the statement: C8), the statement and, for a
// receivable, the order account (the receivable application counts for the account's stage, which
// PaymentConditionGuard v1 reads under the account's lock). It returns the fund record and the
// statement read under their locks. settlement.reverse and the credit note commands lock the same
// roots without a fund.
func lockStatementRoots(ctx context.Context, exec bentopg.Executor, fundID string, st *settlement.Statement) (*fr.FundRecord, *settlement.Statement, error) {
	sc := scope(ctx)
	roots := []root{{id: st.ID, kind: rootStatement}}
	if fundID != "" {
		roots = append(roots, root{id: fundID, kind: rootFund})
	}
	if st.OrderID != "" {
		roots = append(roots, root{id: st.OrderID, kind: rootAccount})
	}
	sortRoots(roots)
	var f *fr.FundRecord
	var locked *settlement.Statement
	var err error
	for _, r := range roots {
		switch r.kind {
		case rootFund:
			f, err = postgres.LoadFund(ctx, exec, sc, r.id, true)
		case rootStatement:
			locked, err = postgres.LoadStatement(ctx, exec, sc, r.id, true)
		default:
			_, err = postgres.LoadAccount(ctx, exec, sc, r.id, true)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return f, locked, nil
}

// applyStatement runs application.apply to a receivable or payable (STL-INV-002; human only): inside
// the transaction it locks the fund record, the statement and — for a receivable — the order account
// FOR UPDATE in ID order, derives the fund's available balance and what stands on each installment
// from the immutable applications under those locks (D-3), and writes the application.
type applyStatement struct {
	s         Service
	cmd       api.Apply
	order     *Order
	rate      settlementRate
	settle    settlementRate // S5R-D19: the settlement rate into the order's analysis currency it names
	permitted int64          // S5R-D21: the customer's trading profile revision when it permits the fund's payer
	fund      *fr.FundRecord
	statement *settlement.Statement
	taken     bool
}

// Prepare reads, for a receivable paid by another party than its customer, whether the customer's
// trading profile permits the payer (PTY, S5R-D21), and, for a cross-currency application (C8,
// STL-INV-007), the fund's and the statement's currencies, POL's settlement rate and TRD's analysis
// rate of the statement's order.
func (h *applyStatement) Prepare(ctx context.Context) error {
	var from, to, order, payer, customer string
	err := h.s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc := scope(ctx)
		f, err := postgres.LoadFund(ctx, exec, sc, h.cmd.FundRecordID, false)
		if err != nil || f == nil {
			return err
		}
		st, err := postgres.LoadStatement(ctx, exec, sc, h.cmd.Target.StatementID, false)
		if err != nil || st == nil {
			return err
		}
		from, to, order, payer, customer = f.Currency().Code(), st.Currency().Code(), st.OrderID, f.CounterpartyID, st.CounterpartyID
		return nil
	})
	if err != nil {
		return err
	}
	if h.cmd.Target.Kind == api.TargetReceivable && payer != "" && payer != customer {
		if h.permitted, err = h.s.permittedBy(ctx, payer, customer); err != nil {
			return err
		}
	}
	if h.cmd.FXRate == nil && h.cmd.SettlementFXRate == nil {
		return nil
	}
	if order != "" {
		orders, err := h.s.Upstream.Orders.ResolveOrders(ctx, []string{order})
		if err != nil {
			return err
		}
		if o, ok := orders[order]; ok {
			h.order = &o
		}
	}
	if h.settle, err = h.s.settlementLookup(ctx, h.cmd.SettlementFXRate, h.order); err != nil {
		return err
	}
	h.rate, err = h.s.lookupRate(ctx, h.cmd.FXRate, from, to)
	return err
}

func (h *applyStatement) Lock(ctx context.Context, exec bentopg.Executor) error {
	sc := scope(ctx)
	h.fund, h.statement, h.taken = nil, nil, false
	st, err := postgres.LoadStatement(ctx, exec, sc, h.cmd.Target.StatementID, false)
	if err != nil {
		return err
	}
	if st == nil {
		h.fund, err = postgres.LoadFund(ctx, exec, sc, h.cmd.FundRecordID, true)
	} else {
		h.fund, h.statement, err = lockStatementRoots(ctx, exec, h.cmd.FundRecordID, st)
	}
	if err != nil {
		return err
	}
	x, err := postgres.LoadApplication(ctx, exec, sc, h.cmd.ApplicationID, false)
	h.taken = x != nil
	return err
}

func (h *applyStatement) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, c, f, st, now := scope(ctx), h.cmd, h.fund, h.statement, kernel.Instant(h.s.Clock.Now())
	switch {
	case h.taken:
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/application_id", "The application ID is taken")
	case f == nil || !d.Sees(f.OwnerActor, f.OwnerTeam):
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/fund_record_id", "")
	case st == nil || !d.Sees(st.OwnerActor, st.OwnerTeam):
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/target/statement_id", "")
	case fa.TargetOf(st.Kind) != c.Target.Kind:
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/target/kind", "Statement "+st.ID+" forms a "+fa.TargetOf(st.Kind))
	}
	amount, err := amountIn(f.Currency(), c.Amount, "/args/amount")
	if err != nil {
		return action.Outcome{}, err
	}
	entries, err := postgres.FundEntries(ctx, exec, sc, f)
	if err != nil {
		return action.Outcome{}, err
	}
	applied, err := postgres.InstallmentApplied(ctx, exec, sc, st)
	if err != nil {
		return action.Outcome{}, err
	}
	fx, err := h.rate.input(ctx, exec, now, basisOf(h.order, f.Currency(), st.Currency()))
	if err != nil {
		return action.Outcome{}, err
	}
	settle, err := h.settle.settlementInput(ctx, exec, now, h.order)
	if err != nil {
		return action.Outcome{}, err
	}
	verified, err := postgres.PayerVerifications(ctx, exec, sc, f.ID)
	if err != nil {
		return action.Outcome{}, err
	}
	x, err := fa.ApplyToStatement(fa.StatementInput{ID: c.ApplicationID, Fund: f, FundEntries: entries, Statement: st, StageID: c.Target.StageID,
		Applied: applied, Amount: amount, FX: fx, Settlement: settle, Payers: fa.Payers{Verified: verified, Permitted: h.permitted},
		By: fundAct(d, now, ""), Team: d.Team})
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.InsertApplication(ctx, exec, sc, x); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: x.ID, RowVersion: x.Version, Status: x.Status, Events: []action.Event{appEvent(api.EventApplied, x)}}, nil
}

// lockApplicationRoots locks the roots application x touches FOR UPDATE in ID order, before x itself:
// its fund record and order account for a stage application (B2a), its fund record, statement and
// (receivable) order account for an application to a statement.
func lockApplicationRoots(ctx context.Context, exec bentopg.Executor, x *fa.Application) error {
	if x.ChargeID != "" {
		_, _, err := lockChargeRoots(ctx, exec, x.FundRecordID, x.ChargeID)
		return err
	}
	if x.StatementID == "" {
		_, _, err := lockRoots(ctx, exec, x.FundRecordID, x.OrderID)
		return err
	}
	st, err := postgres.LoadStatement(ctx, exec, scope(ctx), x.StatementID, false)
	if err != nil || st == nil {
		return err
	}
	_, _, err = lockStatementRoots(ctx, exec, x.FundRecordID, st)
	return err
}

// receivablesOf is what customer party owes on business receivables as the credit exposure counts
// it in the limit currency c (D-4, STL-INV-004), read under the credit root's lock: the installments
// of its confirmed sales statements (and opening receivables) and what stands applied on them, those
// in another currency than c converted at the credit rates of rates (S5R-D22).
func receivablesOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, party string, c kernel.Currency, rates cc.Rates) (cc.Receivables, error) {
	owed, err := postgres.OwedInstallments(ctx, exec, sc, party)
	if err != nil {
		return cc.Receivables{}, err
	}
	return cc.ReceivablesOf(c, owed, rates)
}
