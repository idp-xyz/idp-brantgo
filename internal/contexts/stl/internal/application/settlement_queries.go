package application

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/application"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of settlement statements (S5-04b): settlement_statement.get, receivable.get,
// payable.get and order_settlement.get, audited, with stl.read. A statement is owned by its
// confirmer (and team); outside the caller's data scope it is NOT_FOUND.

// overdueDays is how many whole days at is after due, -1 when it is not.
func overdueDays(due, at time.Time) int {
	if !due.Before(at) {
		return -1
	}
	return int(at.Sub(due) / (24 * time.Hour))
}

func zeroIn(c kernel.Currency) kernel.Money {
	z, _ := kernel.NewMoney(c, 0)
	return z
}

func installmentViews(st *settlement.Statement, applied map[int]kernel.Money, now time.Time) []api.InstallmentView {
	out := []api.InstallmentView{}
	for _, i := range st.Installments {
		a, ok := applied[i.Seq]
		if !ok {
			a = zeroIn(st.Currency())
		}
		open := settlement.OpenOf(i, a)
		if st.Status != settlement.StatusConfirmed {
			open = zeroIn(st.Currency()) // C8: nothing is due on a reversed statement
		}
		v := api.InstallmentView{Seq: i.Seq, StageID: i.StageID, Trigger: i.Trigger, Days: i.Days, ReleaseControl: i.ReleaseControl, Instrument: i.Instrument,
			AmountMinor: i.Amount.MinorString(), AppliedMinor: a.MinorString(), OpenMinor: open.MinorString(), DueAt: i.DueAt, OverdueDays: -1}
		if open.Sign() > 0 {
			v.OverdueDays = overdueDays(i.DueAt, now)
		}
		out = append(out, v)
	}
	return out
}

// balance is statement st's receivable or payable now, with the applications d sees; a payable also with its
// adjustments and its invoice_reversed flag from inv, what CNX showed before the read (S5R-D20).
func balance(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, st *settlement.Statement, d authorization.Decision, now time.Time,
	inv invoiceFacts) (api.BalanceView, error) {
	applied, err := postgres.InstallmentApplied(ctx, exec, sc, st)
	if err != nil {
		return api.BalanceView{}, err
	}
	apps, err := postgres.StatementApplications(ctx, exec, sc, st.ID)
	if err != nil {
		return api.BalanceView{}, err
	}
	adjusted, err := postgres.Adjusted(ctx, exec, sc, st)
	if err != nil {
		return api.BalanceView{}, err
	}
	open := balanceOpen(st, applied)
	// S5R-D20: what payments put on the installments, the payable's confirmed adjustments apart.
	payments := map[int]kernel.Money{}
	for seq, a := range applied {
		payments[seq] = a
	}
	if adjusted.Sign() > 0 && len(st.Installments) > 0 {
		seq := st.Installments[0].Seq
		payments[seq], _ = payments[seq].Sub(adjusted)
	}
	paid := zeroIn(st.Currency())
	for _, a := range payments {
		paid, _ = paid.Add(a)
	}
	v := api.BalanceView{StatementID: st.ID, Number: st.Number, Kind: fa.TargetOf(st.Kind), Status: st.Status, CounterpartyID: st.CounterpartyID, OrderID: st.OrderID,
		OrderRevision: st.OrderRevision, Currency: st.Currency().Code(), AmountMinor: st.Amount.MinorString(), AppliedMinor: paid.MinorString(),
		OpenMinor: open.MinorString(), Installments: installmentViews(st, applied, now), Applications: []api.AllocationView{},
		AdjustedMinor: adjusted.MinorString(), Adjustments: []api.PayableAdjustmentView{}, Invoices: []api.PurchaseInvoiceView{},
		ConfirmedAt: st.Confirmed.At, CheckedAt: now}
	if st.Kind == settlement.KindPurchase {
		list, err := postgres.Adjustments(ctx, exec, sc, st.ID)
		if err != nil {
			return api.BalanceView{}, err
		}
		v.Adjustments = adjustmentViews(list, st, d)
		v.InvoicesShown = inv.shown
		v.InvoiceReversed, v.Invoices = invoiceFlag(st, inv)
	}
	if adjusted.Sign() > 0 {
		// An installment's applied amount shows its payments; its open amount is net of the adjustments as well.
		for i := range v.Installments {
			x := &v.Installments[i]
			if p, ok := payments[x.Seq]; ok {
				x.AppliedMinor = p.MinorString()
			}
		}
	}
	for _, i := range v.Installments {
		if i.OpenMinor != "0" && (v.EarliestDueAt.IsZero() || i.DueAt.Before(v.EarliestDueAt)) {
			v.EarliestDueAt = i.DueAt
		}
	}
	for i := range apps {
		if x := &apps[i]; d.Sees(x.OwnerActor, x.OwnerTeam) {
			v.Applications = append(v.Applications, allocationView(x))
		}
	}
	return v, nil
}

// visibleStatement loads statement id for a read, NOT_FOUND when d does not see it.
func visibleStatement(ctx context.Context, exec bentopg.Executor, id string, d authorization.Decision) (*settlement.Statement, error) {
	st, err := postgres.LoadStatement(ctx, exec, scope(ctx), id, false)
	if err != nil {
		return nil, err
	}
	if st == nil || !d.Sees(st.OwnerActor, st.OwnerTeam) {
		return nil, kernel.Reject(kernel.CodeNotFound, "/id", "")
	}
	return st, nil
}

// invoicesOf asks CNX, before a read's transaction, for the invoices of the purchase statements ids name, or of
// order orderID's purchase statements (S5R-D20, R55: no lock).
func (s Service) invoicesOf(ctx context.Context, orderID string, ids ...string) (map[string]invoiceFacts, error) {
	out := map[string]invoiceFacts{}
	if s.Upstream.Invoices == nil {
		return out, nil
	}
	var list []*settlement.Statement
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc := scope(ctx)
		if orderID != "" {
			var err error
			list, err = postgres.Statements(ctx, exec, sc, settlement.KindPurchase, orderID)
			return err
		}
		for _, id := range ids {
			if !kernel.ValidIdentifier(id) {
				continue
			}
			st, err := postgres.LoadStatement(ctx, exec, sc, id, false)
			if err != nil {
				return err
			}
			if st != nil {
				list = append(list, st)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, st := range list {
		if st.Kind != settlement.KindPurchase {
			continue
		}
		if out[st.ID], err = s.statementInvoices(ctx, st); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetStatement returns a settlement statement (settlement_statement.get).
func (s Service) GetStatement(ctx context.Context, id string) (api.StatementView, error) {
	var v api.StatementView
	inv, err := s.invoicesOf(ctx, "", id)
	if err != nil {
		return v, err
	}
	err = s.read(ctx, api.CommandGetStatement, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		st, err := visibleStatement(ctx, exec, id, d)
		if err != nil {
			return err
		}
		b, err := balance(ctx, exec, sc, st, d, now, inv[st.ID])
		if err != nil {
			return err
		}
		v = api.StatementView{StatementID: st.ID, Number: st.Number, Kind: st.Kind, Status: st.Status, Version: st.Version, CounterpartyID: st.CounterpartyID,
			OrderID: st.OrderID, OrderRevision: st.OrderRevision, OrderHash: st.OrderHash, ShippedAt: st.ShippedAt, Currency: b.Currency,
			NetMinor: st.Net.MinorString(), TaxMinor: st.Tax.MinorString(), AmountMinor: b.AmountMinor, AppliedMinor: b.AppliedMinor,
			OpenMinor: b.OpenMinor, EvidenceIDs: st.EvidenceIDs, Lines: []api.StatementLineView{}, Installments: b.Installments,
			Applications: b.Applications, CreditNotes: []api.CreditNoteRef{}, ConfirmedBy: st.Confirmed.By, ConfirmedAt: st.Confirmed.At, CheckedAt: now,
			AdjustedMinor: b.AdjustedMinor, Adjustments: b.Adjustments, InvoiceReversed: b.InvoiceReversed, InvoicesShown: b.InvoicesShown,
			Invoices: b.Invoices}
		if st.Opening {
			v.OpeningID = st.ID
		}
		credited, err := creditsOf(ctx, exec, st, d, &v.CreditNotes)
		if err != nil {
			return err
		}
		v.CreditedMinor = credited.MinorString()
		r, err := postgres.LoadReversal(ctx, exec, sc, st.ID)
		if err != nil {
			return err
		}
		if r != nil {
			v.Reversal = &api.ReversalView{Reason: r.Reason, EvidenceIDs: r.EvidenceIDs, ReversedBy: r.By.By, ReversedAt: r.By.At}
		}
		for _, l := range st.Lines {
			v.Lines = append(v.Lines, api.StatementLineView{Seq: l.Seq, SourceKind: l.Source.Kind, SourceID: l.Source.ID, SourceLineID: l.Source.LineID,
				SourceVersion: l.SourceVersion, OrderID: l.OrderID, OrderRevision: l.OrderRevision, OrderHash: l.OrderHash, OrderLineID: l.OrderLineID,
				CommitmentID: l.CommitmentID, SupplierID: l.SupplierID, SkuID: l.SkuID, SpecRevision: l.SpecRevision, UnitID: l.UnitID,
				UnitRevision: l.UnitRevision, Quantity: l.Quantity.String(), BasisQuantity: l.BasisQuantity.String(), UnitPrice: l.UnitPrice,
				BasisNetMinor: l.BasisNet.MinorString(), BasisTaxMinor: l.BasisTax.MinorString(), NetMinor: l.Net.MinorString(),
				TaxMinor: l.Tax.MinorString(), AmountMinor: l.Amount.MinorString(), OccurredAt: l.OccurredAt, Status: l.Status})
		}
		return nil
	})
	return v, err
}

func (s Service) getBalance(ctx context.Context, command, kind, id string) (api.BalanceView, error) {
	var v api.BalanceView
	var inv map[string]invoiceFacts
	if kind == settlement.KindPurchase {
		var err error
		if inv, err = s.invoicesOf(ctx, "", id); err != nil {
			return v, err
		}
	}
	err := s.read(ctx, command, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		st, err := visibleStatement(ctx, exec, id, d)
		if err != nil {
			return err
		}
		if st.Kind != kind {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v, err = balance(ctx, exec, scope(ctx), st, d, kernel.Instant(s.Clock.Now()), inv[st.ID])
		return err
	})
	return v, err
}

// GetReceivable returns the business receivable of a sales statement (receivable.get).
func (s Service) GetReceivable(ctx context.Context, id string) (api.BalanceView, error) {
	return s.getBalance(ctx, api.CommandGetReceivable, settlement.KindSales, id)
}

// GetPayable returns the business payable of a purchase statement (payable.get).
func (s Service) GetPayable(ctx context.Context, id string) (api.BalanceView, error) {
	return s.getBalance(ctx, api.CommandGetPayable, settlement.KindPurchase, id)
}

// GetOrderSettlement returns an order's settlement position (order_settlement.get): the account's
// stages with what stands prepaid, settled and paid on each; the order's receivables; the purchase
// statement lines of the order and their payables.
//
// The position is the order account's, in its currency, on its revision and stages: a caller reads it exactly when it
// reads the account (order_account.get: the account's owner within its data scope), and is answered NOT_FOUND
// otherwise, as for an order that has no account (stl-read-followups: until then a caller who saw a statement of the
// order and not its account was answered the part it saw — no revision, currency or stages; its statements of the
// order are in the lists, narrowed by order_id). The account's own figures — its revision, currency, the stages with
// what stands paid on each, as the account's read shows them — are given to every reader of the account; a sum over
// documents of other owners is given only to a caller who sees every document it counts and is withheld otherwise
// (absent, never zero; SumsWithheld): what is settled and unsettled on each stage counts the order's standing sales
// statements, what stands prepaid on each stage and in all counts the stage applications and the fund records or
// credit notes they come from (stageSums). The receivables, the purchase lines with their payables and the
// cross-currency applications are those the caller sees, each as its own read shows it, and the totals of settled,
// applied, open, overdue, credited and net sales add up the receivables listed.
func (s Service) GetOrderSettlement(ctx context.Context, orderID string) (api.OrderSettlementView, error) {
	var v api.OrderSettlementView
	var inv map[string]invoiceFacts
	if kernel.ValidIdentifier(orderID) {
		var err error
		if inv, err = s.invoicesOf(ctx, orderID); err != nil {
			return v, err
		}
	}
	err := s.read(ctx, api.CommandGetOrderSettlement, orderID, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		v = api.OrderSettlementView{OrderID: orderID, Stages: []api.StagePositionView{}, Receivables: []api.BalanceView{},
			PurchaseLines: []api.PurchasePositionView{}, Payables: []api.BalanceView{}, CheckedAt: now}
		a, err := postgres.LoadAccount(ctx, exec, sc, orderID, false)
		if err != nil {
			return err
		}
		if a == nil || !d.Sees(a.OwnerActor, a.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		sales, err := postgres.Statements(ctx, exec, sc, settlement.KindSales, orderID)
		if err != nil {
			return err
		}
		c := a.Currency()
		v.OrderRevision, v.Currency = a.OrderRevision, c.Code()
		var prepaid, settledBy, paidBy map[string]kernel.Money
		if prepaid, err = postgres.StagePrepaid(ctx, exec, sc, orderID, a.OrderRevision, c); err != nil {
			return err
		}
		if settledBy, err = postgres.SettledByStage(ctx, exec, sc, orderID, c); err != nil {
			return err
		}
		if paidBy, err = postgres.StageApplied(ctx, exec, sc, a); err != nil {
			return err
		}
		settledSeen, prepaidSeen, err := stageSums(ctx, exec, sales, orderID, a.OrderRevision, d)
		if err != nil {
			return err
		}
		v.SumsWithheld = !settledSeen || !prepaidSeen
		total := zeroIn(c)
		for _, m := range prepaid {
			total, _ = total.Add(m)
		}
		if prepaidSeen {
			v.PrepaidMinor = total.MinorString()
		}
		for _, st := range a.Stages {
			get := func(m map[string]kernel.Money) kernel.Money {
				if x, ok := m[st.StageID]; ok {
					return x
				}
				return zeroIn(c)
			}
			unsettled, _ := st.Amount.Sub(get(settledBy))
			p := api.StagePositionView{StageID: st.StageID, Seq: st.Seq, Trigger: st.Trigger, ReleaseControl: st.ReleaseControl,
				Instrument: st.Instrument, AmountMinor: st.Amount.MinorString(), PaidMinor: get(paidBy).MinorString()}
			if prepaidSeen {
				p.PrepaidMinor = get(prepaid).MinorString()
			}
			if settledSeen {
				p.SettledMinor, p.UnsettledMinor = get(settledBy).MinorString(), unsettled.MinorString()
			}
			v.Stages = append(v.Stages, p)
		}
		var settledSum, appliedSum, openSum, overdueSum, netSum, creditedSum kernel.Money
		for _, st := range sales {
			if !d.Sees(st.OwnerActor, st.OwnerTeam) {
				continue
			}
			b, err := balance(ctx, exec, sc, st, d, now, invoiceFacts{})
			if err != nil {
				return err
			}
			v.Receivables = append(v.Receivables, b)
			if settledSum.Currency().IsZero() {
				settledSum, appliedSum, openSum, overdueSum = zeroIn(st.Currency()), zeroIn(st.Currency()), zeroIn(st.Currency()), zeroIn(st.Currency())
				netSum, creditedSum = zeroIn(st.Currency()), zeroIn(st.Currency())
			}
			if st.Status != settlement.StatusConfirmed {
				continue // C8: a reversed statement settles nothing
			}
			credited, err := creditsOf(ctx, exec, st, d, nil)
			if err != nil {
				return err
			}
			netCredited, err := netCreditsOf(ctx, exec, st)
			if err != nil {
				return err
			}
			netSum, _ = netSum.Add(st.Net)
			netSum, _ = netSum.Sub(netCredited) // S5R-D46(2): net sales lose a credit note's net part
			creditedSum, _ = creditedSum.Add(credited)
			applied, err := postgres.InstallmentApplied(ctx, exec, sc, st)
			if err != nil {
				return err
			}
			open := st.Open(applied)
			paid, _ := st.Amount.Sub(open)
			settledSum, _ = settledSum.Add(st.Amount)
			appliedSum, _ = appliedSum.Add(paid)
			openSum, _ = openSum.Add(open)
			for _, i := range st.Installments {
				if o := settlement.OpenOf(i, applied[i.Seq]); o.Sign() > 0 && i.DueAt.Before(now) {
					overdueSum, _ = overdueSum.Add(o)
				}
			}
		}
		if !settledSum.Currency().IsZero() {
			v.SettledMinor, v.AppliedMinor, v.OpenMinor, v.OverdueMinor = settledSum.MinorString(), appliedSum.MinorString(), openSum.MinorString(),
				overdueSum.MinorString()
			v.CreditedMinor, v.NetSalesMinor = creditedSum.MinorString(), netSum.MinorString()
		} else {
			v.SettledMinor, v.AppliedMinor, v.OpenMinor, v.OverdueMinor, v.CreditedMinor, v.NetSalesMinor = "0", "0", "0", "0", "0", "0"
		}
		if v.FXDifferences, err = fxDifferences(ctx, exec, orderID, d); err != nil {
			return err
		}
		letters, err := postgres.OrderLetters(ctx, exec, sc, orderID)
		if err != nil {
			return err
		}
		for _, l := range letters {
			v.LettersOfCredit = append(v.LettersOfCredit, api.LetterRef{LetterOfCreditID: l.ID, Number: l.Number, Status: l.Status, Currency: l.Currency,
				CoveredMinor: l.Covered, DrawnMinor: l.Drawn, LatestShipmentOn: l.LatestShipment, ExpiresOn: l.ExpiresOn})
		}
		if v.Presentations, err = presentationRefs(ctx, exec, sc, api.PresentationListQuery{OrderID: orderID}, companyWide); err != nil {
			return err
		}
		purchases, err := postgres.Statements(ctx, exec, sc, settlement.KindPurchase, orderID)
		if err != nil {
			return err
		}
		for _, st := range purchases {
			if !d.Sees(st.OwnerActor, st.OwnerTeam) {
				continue
			}
			for _, l := range st.Lines {
				if l.OrderID != orderID || st.Status != settlement.StatusConfirmed {
					continue // C8: a reversed purchase statement settles none of its lines
				}
				v.PurchaseLines = append(v.PurchaseLines, api.PurchasePositionView{StatementID: st.ID, Seq: l.Seq, SupplierID: st.CounterpartyID,
					Currency: st.Currency().Code(), CommitmentID: l.CommitmentID, SourceID: l.Source.ID, OrderLineID: l.OrderLineID,
					Quantity: l.Quantity.String(), AmountMinor: l.Amount.MinorString()})
			}
			b, err := balance(ctx, exec, sc, st, d, now, inv[st.ID])
			if err != nil {
				return err
			}
			v.Payables = append(v.Payables, b)
		}
		v.Forwards, err = orderForwards(ctx, exec, orderID, d, now)
		return err
	})
	return v, err
}

// stageSums reports whether d sees every document the sums of order orderID's stages count: settled, every standing
// sales statement of sales (the order's: SettledByStage counts their installments); prepaid, every stage application
// standing at revision or before (StagePrepaid) and the fund record or credit note it comes from.
func stageSums(ctx context.Context, exec bentopg.Executor, sales []*settlement.Statement, orderID string, revision int64,
	d authorization.Decision) (settled, prepaid bool, err error) {
	settled = true
	for _, st := range sales {
		if st.Status == settlement.StatusConfirmed && !d.Sees(st.OwnerActor, st.OwnerTeam) {
			settled = false
		}
	}
	sc := scope(ctx)
	apps, err := postgres.StandingStageApplications(ctx, exec, sc, orderID, revision)
	if err != nil {
		return false, false, err
	}
	for i := range apps {
		x := &apps[i]
		if !d.Sees(x.OwnerActor, x.OwnerTeam) {
			return settled, false, nil
		}
		if x.CreditNoteID != "" {
			n, err := postgres.LoadCreditNote(ctx, exec, sc, x.CreditNoteID)
			if err != nil || n == nil || !d.Sees(n.OwnerActor, n.OwnerTeam) {
				return settled, false, err
			}
			continue
		}
		f, err := postgres.LoadFund(ctx, exec, sc, x.FundRecordID, false)
		if err != nil || f == nil || !d.Sees(f.OwnerActor, f.OwnerTeam) {
			return settled, false, err
		}
	}
	return settled, true, nil
}

// creditsOf is the sum of statement st's effective credit notes (confirmed, the statement standing; baseline
// 4.5); with views set, it appends the credit notes d sees.
func creditsOf(ctx context.Context, exec bentopg.Executor, st *settlement.Statement, d authorization.Decision, views *[]api.CreditNoteRef) (kernel.Money, error) {
	sum := zeroIn(st.Currency())
	notes, err := postgres.CreditNotes(ctx, exec, scope(ctx), st.ID, "")
	if err != nil {
		return sum, err
	}
	for i := range notes {
		n := &notes[i]
		if n.Effective(st) {
			sum, _ = sum.Add(n.Amount)
		}
		if views != nil && d.Sees(n.OwnerActor, n.OwnerTeam) {
			r, err := creditNoteRef(ctx, exec, n, st, d)
			if err != nil {
				return sum, err
			}
			*views = append(*views, r)
		}
	}
	return sum, nil
}

// netCreditsOf is the sum of the net parts of statement st's effective credit notes (S5R-D46(2)).
func netCreditsOf(ctx context.Context, exec bentopg.Executor, st *settlement.Statement) (kernel.Money, error) {
	sum := zeroIn(st.Currency())
	notes, err := postgres.CreditNotes(ctx, exec, scope(ctx), st.ID, "")
	if err != nil {
		return sum, err
	}
	for i := range notes {
		if n := &notes[i]; n.Effective(st) {
			net, _ := n.Split(st)
			sum, _ = sum.Add(net)
		}
	}
	return sum, nil
}

// fxDifferences are order orderID's cross-currency applications d sees (STL-INV-007), with their business
// settlement FX differences.
func fxDifferences(ctx context.Context, exec bentopg.Executor, orderID string, d authorization.Decision) ([]api.FXDifferenceView, error) {
	apps, err := postgres.OrderConversions(ctx, exec, scope(ctx), orderID)
	out := []api.FXDifferenceView{}
	for i := range apps {
		x := &apps[i]
		if !d.Sees(x.OwnerActor, x.OwnerTeam) {
			continue
		}
		out = append(out, api.FXDifferenceView{ApplicationID: x.ID, TargetKind: x.TargetKind, StatementID: x.StatementID, StageID: x.StageID,
			Currency: x.Amount.Currency().Code(), AmountMinor: x.Amount.MinorString(), Status: x.Status, ConversionView: *conversionView(x.Conversion)})
	}
	return out, err
}
