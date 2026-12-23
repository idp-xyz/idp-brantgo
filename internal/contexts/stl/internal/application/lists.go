package application

import (
	"context"
	"errors"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/application"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads of STL's documents (api/lists.go). Each is an audited read under stl.read: a query that fails
// validation is refused and audited with its code; the page holds the objects the caller sees — the object's own
// owner within the caller's data scope, in the query, as the read by ID decides it.

// listed runs the audited list read command: valid is the query's validation, rows asks for the page from the
// position after and tells the cursor of each row it returned. It returns the Next of the page.
func listed[R any](ctx context.Context, s Service, command string, valid error, after string, limit int,
	rows func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]R, error), cursor func(R) kernel.ListCursor,
	add func(ctx context.Context, exec bentopg.Executor, page []R) error) (string, error) {
	if valid != nil {
		if rej, ok := kernel.AsRejection(valid); ok {
			if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
				return "", errors.Join(valid, aerr)
			}
		}
		return "", valid
	}
	pos, _ := kernel.ListPosition(after, limit) // the validation accepted it
	size := kernel.ListSize(limit)
	next := ""
	err := s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		page, err := rows(ctx, exec, listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		next = ""
		if len(page) > size {
			page = page[:size]
			next = cursor(page[size-1]).String()
		}
		return add(ctx, exec, page)
	})
	return next, err
}

func actorRef(kind, id string) kernel.ActorRef {
	return kernel.ActorRef{Kind: kernel.ActorKind(kind), ID: id}
}

// openingOf is a statement's OpeningID as the read by ID states it: its own ID when it is an opening statement.
func openingOf(r postgres.StatementListRow) string {
	if r.Opening {
		return r.ID
	}
	return ""
}

func statementFilter(kind, status, counterparty, order, commitment, number, search string) postgres.StatementFilter {
	return postgres.StatementFilter{Kind: kind, Status: status, CounterpartyID: counterparty, OrderID: order, CommitmentID: commitment,
		Number: number, Search: search}
}

func statementCursor(r postgres.StatementListRow) kernel.ListCursor {
	return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
}

// ListStatements returns a page of the settlement statements the caller sees (settlement_statement.list).
func (s Service) ListStatements(ctx context.Context, q api.StatementListQuery) (api.StatementPage, error) {
	out := api.StatementPage{}
	f := statementFilter(q.Kind, q.Status, q.CounterpartyID, q.OrderID, q.CommitmentID, q.Number, q.Search)
	f.ConfirmedFrom, f.ConfirmedUntil = q.Period()
	next, err := listed(ctx, s, api.CommandListStatements, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.StatementListRow, error) {
			return postgres.ListStatements(ctx, exec, scope(ctx), f, sight)
		}, statementCursor,
		func(_ context.Context, _ bentopg.Executor, page []postgres.StatementListRow) error {
			out.Statements = []api.StatementSummary{}
			for _, r := range page {
				out.Statements = append(out.Statements, api.StatementSummary{StatementID: r.ID, Number: r.Number, Kind: r.Kind, Status: r.Status,
					Version: r.Version, CounterpartyID: r.CounterpartyID, OrderID: r.OrderID, OrderRevision: r.OrderRevision, OrderIDs: r.OrderIDs,
					CommitmentIDs: r.CommitmentIDs, ShippedAt: r.ShippedAt, Currency: r.Currency, MinorUnits: r.MinorUnits, NetMinor: r.Net,
					TaxMinor: r.Tax, AmountMinor: r.Amount, OpeningID: openingOf(r), ConfirmedBy: actorRef(r.ConfirmedKind, r.ConfirmedID),
					ConfirmedAt: r.ConfirmedAt, UpdatedAt: r.UpdatedAt})
			}
			return nil
		})
	if err != nil {
		return api.StatementPage{}, err
	}
	out.Next = next
	return out, nil
}

// balances returns a page of the receivables (kind sales) or payables (kind purchase) the caller sees, each with its
// installments as stored: add takes each statement of the page with its installments.
func (s Service) balances(ctx context.Context, command, kind string, q api.BalanceListQuery, start func(),
	add func(postgres.StatementListRow, []postgres.InstallmentListRow)) (string, error) {
	valid := q.Validate()
	if valid == nil && kind == settlement.KindSales && q.CommitmentID != "" {
		valid = kernel.Reject(kernel.CodeSchemaInvalid, "/commitment_id", "")
	}
	f := statementFilter(kind, q.Status, q.CounterpartyID, q.OrderID, q.CommitmentID, q.Number, q.Search)
	f.Currency, f.Open = q.Currency, q.Open
	f.DueFrom, f.DueUntil = q.DuePeriod()
	return listed(ctx, s, command, valid, q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.StatementListRow, error) {
			return postgres.ListStatements(ctx, exec, scope(ctx), f, sight)
		}, statementCursor,
		func(ctx context.Context, exec bentopg.Executor, page []postgres.StatementListRow) error {
			ids := make([]string, 0, len(page))
			for _, r := range page {
				ids = append(ids, r.ID)
			}
			installments, err := postgres.ListInstallments(ctx, exec, scope(ctx), ids)
			if err != nil {
				return err
			}
			start()
			for _, r := range page {
				add(r, installments[r.ID])
			}
			return nil
		})
}

// ListReceivables returns a page of the receivables the caller sees (receivable.list).
func (s Service) ListReceivables(ctx context.Context, q api.BalanceListQuery) (api.ReceivablePage, error) {
	out := api.ReceivablePage{}
	next, err := s.balances(ctx, api.CommandListReceivables, settlement.KindSales, q, func() { out.Receivables = []api.ReceivableSummary{} },
		func(r postgres.StatementListRow, installments []postgres.InstallmentListRow) {
			b := api.ReceivableSummary{StatementID: r.ID, Number: r.Number, Kind: fa.TargetOf(r.Kind), Status: r.Status,
				CounterpartyID: r.CounterpartyID, OrderID: r.OrderID, OrderRevision: r.OrderRevision, Currency: r.Currency, MinorUnits: r.MinorUnits,
				AmountMinor: r.Amount, Installments: []api.InstallmentSummary{}, OpeningID: openingOf(r), ConfirmedAt: r.ConfirmedAt,
				UpdatedAt: r.UpdatedAt}
			for _, i := range installments {
				b.Installments = append(b.Installments, api.InstallmentSummary{Seq: i.Seq, StageID: i.StageID, Trigger: i.Trigger, Days: i.Days,
					ReleaseControl: i.ReleaseControl, Instrument: i.Instrument, AmountMinor: i.Amount, DueAt: i.DueAt})
			}
			out.Receivables = append(out.Receivables, b)
		})
	if err != nil {
		return api.ReceivablePage{}, err
	}
	out.Next = next
	return out, nil
}

// ListPayables returns a page of the payables the caller sees (payable.list).
func (s Service) ListPayables(ctx context.Context, q api.BalanceListQuery) (api.PayablePage, error) {
	out := api.PayablePage{}
	next, err := s.balances(ctx, api.CommandListPayables, settlement.KindPurchase, q, func() { out.Payables = []api.PayableSummary{} },
		func(r postgres.StatementListRow, installments []postgres.InstallmentListRow) {
			b := api.PayableSummary{StatementID: r.ID, Number: r.Number, Kind: fa.TargetOf(r.Kind), Status: r.Status, CounterpartyID: r.CounterpartyID,
				OrderIDs: r.OrderIDs, CommitmentIDs: r.CommitmentIDs, Currency: r.Currency, MinorUnits: r.MinorUnits, AmountMinor: r.Amount,
				Installments: []api.PayableInstallmentSummary{}, OpeningID: openingOf(r), ConfirmedAt: r.ConfirmedAt, UpdatedAt: r.UpdatedAt}
			for _, i := range installments {
				b.Installments = append(b.Installments, api.PayableInstallmentSummary{Seq: i.Seq, AmountMinor: i.Amount, DueAt: i.DueAt})
			}
			out.Payables = append(out.Payables, b)
		})
	if err != nil {
		return api.PayablePage{}, err
	}
	out.Next = next
	return out, nil
}

// ListFundRecords returns a page of the fund records the caller sees (fund_record.list).
func (s Service) ListFundRecords(ctx context.Context, q api.FundRecordListQuery) (api.FundRecordPage, error) {
	out := api.FundRecordPage{}
	f := postgres.FundFilter{Direction: q.Direction, Kind: q.Kind, Status: q.Status, CounterpartyID: q.CounterpartyID, Number: q.Number,
		Currency: q.Currency, ClaimID: q.ClaimID, Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandListFundRecords, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.FundListRow, error) {
			return postgres.ListFunds(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.FundListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(_ context.Context, _ bentopg.Executor, page []postgres.FundListRow) error {
			out.FundRecords = []api.FundRecordSummary{}
			for _, r := range page {
				out.FundRecords = append(out.FundRecords, api.FundRecordSummary{FundRecordID: r.ID, Number: r.Number, Kind: r.Kind,
					Direction: r.Direction, Status: r.Status, Version: r.Version, CounterpartyID: r.CounterpartyID, Currency: r.Currency,
					MinorUnits: r.MinorUnits, ReceivedMinor: r.Received, RemittedMinor: r.Remitted, BankChargesMinor: r.BankCharges,
					BankAccount:   api.ConfigRef{Kind: api.KindBankAccount, ConfigID: r.BankAccountID, Revision: r.BankAccountRevision},
					BankReference: r.BankReference, ValueDate: r.ValueDate, SourceFundRecordID: r.SourceID,
					RecordedBy: actorRef(r.RecordedKind, r.RecordedID), RecordedAt: r.RecordedAt, UpdatedAt: r.UpdatedAt})
			}
			return nil
		})
	if err != nil {
		return api.FundRecordPage{}, err
	}
	out.Next = next
	return out, nil
}

// ListCreditNotes returns a page of the credit notes the caller sees (credit_note.list).
func (s Service) ListCreditNotes(ctx context.Context, q api.CreditNoteListQuery) (api.CreditNotePage, error) {
	out := api.CreditNotePage{}
	f := postgres.CreditNoteFilter{Kind: q.Kind, Status: q.Status, StatementID: q.StatementID, OrderID: q.OrderID,
		CounterpartyID: q.CounterpartyID, Number: q.Number, ClaimID: q.ClaimID, Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandListCreditNotes, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.CreditNoteListRow, error) {
			return postgres.ListCreditNotes(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.CreditNoteListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		},
		func(_ context.Context, _ bentopg.Executor, page []postgres.CreditNoteListRow) error {
			out.CreditNotes = []api.CreditNoteSummary{}
			for _, r := range page {
				n := api.CreditNoteSummary{CreditNoteID: r.ID, Number: r.Number, CreditKind: r.Kind, Status: r.Status, Version: r.Version,
					StatementID: r.StatementID, OrderID: r.OrderID, CounterpartyID: r.CounterpartyID, Currency: r.Currency, MinorUnits: r.MinorUnits,
					AmountMinor: r.Amount, Basis: r.Basis, RequestedBy: actorRef(r.RequestedKind, r.RequestedID), RequestedAt: r.RequestedAt,
					DecidedAt: r.DecidedAt, UpdatedAt: r.UpdatedAt}
				if r.DecidedID != "" {
					n.DecidedBy = actorRef(r.DecidedKind, r.DecidedID)
				}
				out.CreditNotes = append(out.CreditNotes, n)
			}
			return nil
		})
	if err != nil {
		return api.CreditNotePage{}, err
	}
	out.Next = next
	return out, nil
}

func optionalActor(kind, id string, at time.Time) (kernel.ActorRef, time.Time) {
	if id == "" {
		return kernel.ActorRef{}, time.Time{}
	}
	return actorRef(kind, id), at
}

// ListCharges returns a page of the charges the caller sees, each with its beneficiaries (charge.list).
func (s Service) ListCharges(ctx context.Context, q api.ChargeListQuery) (api.ChargePage, error) {
	out := api.ChargePage{}
	f := postgres.ChargeFilter{Status: q.Status, SourceKind: q.SourceKind, SourcePartyID: q.SourcePartyID, OrderID: q.OrderID,
		CostComponent: q.CostComponent, Number: q.Number, Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandListCharges, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.ChargeListRow, error) {
			return postgres.ListCharges(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.ChargeListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(ctx context.Context, exec bentopg.Executor, page []postgres.ChargeListRow) error {
			ids := make([]string, 0, len(page))
			for _, r := range page {
				ids = append(ids, r.ID)
			}
			beneficiaries, err := postgres.ListBeneficiaries(ctx, exec, scope(ctx), ids)
			if err != nil {
				return err
			}
			out.Charges = []api.ChargeSummary{}
			for _, r := range page {
				c := api.ChargeSummary{ChargeID: r.ID, Number: r.Number, Status: r.Status, Version: r.Version,
					Source:            api.ChargeSource{Kind: r.SourceKind, PartyID: r.SourcePartyID, Reference: r.SourceReference},
					EstimateReference: r.EstimateReference,
					FeeCategory:       api.ConfigRef{Kind: api.KindFeeCategory, ConfigID: r.FeeCategoryID, Revision: r.FeeCategoryRevision},
					Currency:          r.Currency, MinorUnits: r.MinorUnits, EstimateMinor: r.Estimate, AmountMinor: r.Amount, CostComponent: r.CostComponent,
					Recharged: r.Recharged, OccurredOn: api.FormatDate(r.OccurredOn), AnalysisOn: api.FormatDate(r.AnalysisOn),
					Beneficiaries: []api.ChargeTarget{}, AllocationSeq: r.AllocationSeq, RecordedBy: actorRef(r.RecordedKind, r.RecordedID),
					RecordedAt: r.RecordedAt, UpdatedAt: r.UpdatedAt}
				c.BilledBy, c.BilledAt = optionalActor(r.BilledKind, r.BilledID, r.BilledAt)
				c.ConfirmedBy, c.ConfirmedAt = optionalActor(r.ConfirmedKind, r.ConfirmedID, r.ConfirmedAt)
				for _, b := range beneficiaries[r.ID] {
					c.Beneficiaries = append(c.Beneficiaries, api.ChargeTarget{Kind: b.Kind, OrderID: b.OrderID, ShipmentID: b.ShipmentID})
				}
				out.Charges = append(out.Charges, c)
			}
			return nil
		})
	if err != nil {
		return api.ChargePage{}, err
	}
	out.Next = next
	return out, nil
}
