package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads of STL's documents (api/lists.go; indexes of migrations/stl/000013): each returns the rows of the
// scope the caller sees — the row's own owner within the caller's data scope, as the read by ID decides it — in
// (updated_at, ID) descending order, without locks. A filter member narrows when it is set. Amounts are the stored
// integers in minor units as text, as kernel.Money.MinorString writes them.

// equals adds column = value for every pair whose value is set.
func equals(w *listquery.Where, pairs ...[2]string) {
	for _, p := range pairs {
		if p[1] != "" {
			w.Add(p[0] + " = " + w.Arg(p[1]))
		}
	}
}

// within adds from <= column < until for the bounds that are set.
func within(w *listquery.Where, column string, from, until *time.Time) {
	if from != nil {
		w.Add(column + " >= " + w.Arg(*from))
	}
	if until != nil {
		w.Add(column + " < " + w.Arg(*until))
	}
}

func instantOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return kernel.Instant(*t)
}

// StatementFilter narrows a list of statements; an empty member does not narrow. Due bounds the due instant of an
// installment of the statement, Confirmed its confirmation. Open keeps those with something still unpaid.
type StatementFilter struct {
	Kind, Status, CounterpartyID, OrderID, CommitmentID, Number, Currency, Search string
	Open                                                                          bool
	ConfirmedFrom, ConfirmedUntil, DueFrom, DueUntil                              *time.Time
}

// StatementListRow is one statement of a list: its row, and for a purchase statement the orders and commitments of
// its lines.
type StatementListRow struct {
	ID, Number, Kind, Status, CounterpartyID, OrderID, Currency, Net, Tax, Amount, ConfirmedKind, ConfirmedID string
	Version, OrderRevision                                                                                    int64
	MinorUnits                                                                                                int
	Opening                                                                                                   bool
	OrderIDs, CommitmentIDs                                                                                   []string
	ShippedAt, ConfirmedAt, UpdatedAt                                                                         time.Time
}

// A filter that asks another table which rows it keeps names the tenant and the company of that table by arguments
// of their own, never by the outer row's columns: PostgreSQL makes "x IN (SELECT … WHERE t.tenant_id = $n …)" a
// semi-join that starts from the few rows the subquery finds, and runs "… WHERE t.tenant_id = s.tenant_id …" once
// for every row of the outer table (measured on 200,000 statements of one company: 0.4 ms against 500 ms). The
// existing Statements (settlements.go) is written the same way.

// linesOf is the subquery of the statements with a line whose column is the argument: a purchase statement's orders
// and commitments are its lines' (settlement_line_order, 000004; settlement_line_commitment, 000013).
func linesOf(w *listquery.Where, scope kernel.Scope, column, arg string) string {
	return `SELECT l.statement_id FROM brant_stl.settlement_line l WHERE l.tenant_id = ` + w.Arg(string(scope.Tenant)) + `
		AND l.company_id = ` + w.Arg(string(scope.Company)) + ` AND l.` + column + ` = ` + arg
}

// ofOrder adds the statements of order id, as order_settlement.get finds an order's statements: a sales statement by
// its own order (settlement_statement_order, 000004), a purchase statement by its lines'. Without a kind the two are
// found together and each kept by its own rule (a sales statement's lines are of its order, so the lines find it too;
// its own order decides).
func ofOrder(w *listquery.Where, scope kernel.Scope, kind, id string) {
	arg := w.Arg(id)
	switch kind {
	case "sales":
		w.Add(`s.order_id = ` + arg)
	case "purchase":
		w.Add(`s.statement_id IN (` + linesOf(w, scope, "order_id", arg) + `)`)
	default:
		w.Add(`s.statement_id IN (SELECT o.statement_id FROM brant_stl.settlement_statement o WHERE o.tenant_id = ` + w.Arg(string(scope.Tenant)) + `
			AND o.company_id = ` + w.Arg(string(scope.Company)) + ` AND o.kind = 'sales' AND o.order_id = ` + arg + `
			UNION ALL ` + linesOf(w, scope, "order_id", arg) + `)`)
		w.Add(`(s.kind = 'purchase' OR s.order_id = ` + arg + `)`)
	}
}

// statementOpen is the condition that something is unpaid on statement s, as Statement.Open adds it up from
// InstallmentApplied: nothing is due on a reversed one, and a payable's confirmed adjustments count as paid.
const statementOpen = `s.status = 'confirmed' AND s.amount_minor > (SELECT coalesce(sum(p.amount_minor), 0) FROM brant_stl.application p
		WHERE p.tenant_id = s.tenant_id AND p.company_id = s.company_id AND p.statement_id = s.statement_id AND p.status = 'applied')
	+ (SELECT coalesce(sum(j.amount_minor), 0) FROM brant_stl.payable_adjustment j
		WHERE j.tenant_id = s.tenant_id AND j.company_id = s.company_id AND j.statement_id = s.statement_id AND j.status = 'confirmed')`

// ListStatements returns the statements of the scope the caller sees, in (updated_at, statement_id) descending order
// (index settlement_statement_listing). The order narrows as ofOrder says. The counterparty is found through
// settlement_statement_party (000004), the number through settlement_statement_number (000012). The orders and
// commitments of a purchase statement's lines are read for the rows of the page only, by the lines' primary key.
func ListStatements(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f StatementFilter, s listquery.Sight) ([]StatementListRow, error) {
	var w listquery.Where
	w.Scope("s", scope)
	equals(&w, [2]string{"s.kind", f.Kind}, [2]string{"s.status", f.Status}, [2]string{"s.counterparty_id", f.CounterpartyID},
		[2]string{"s.number", f.Number}, [2]string{"s.currency", f.Currency})
	if f.Open {
		w.Add(statementOpen)
	}
	if f.OrderID != "" {
		ofOrder(&w, scope, f.Kind, f.OrderID)
	}
	if f.CommitmentID != "" {
		// A commitment's statements are the purchase statements with a line of it. A sales statement's line records the
		// commitment its goods came from as well (a direct shipment); the list does not find a sales statement by it.
		w.Add(`s.kind = 'purchase'`)
		w.Add(`s.statement_id IN (` + linesOf(&w, scope, "commitment_id", w.Arg(f.CommitmentID)) + `)`)
	}
	within(&w, "s.confirmed_at", f.ConfirmedFrom, f.ConfirmedUntil)
	if f.DueFrom != nil || f.DueUntil != nil {
		due := ""
		if f.DueFrom != nil {
			due += " AND i.due_at >= " + w.Arg(*f.DueFrom)
		}
		if f.DueUntil != nil {
			due += " AND i.due_at < " + w.Arg(*f.DueUntil)
		}
		// Joined on its key, this EXISTS is a semi-join as it stands (settlement_installment_due, 000013).
		w.Add(`EXISTS (SELECT 1 FROM brant_stl.settlement_installment i WHERE i.tenant_id = s.tenant_id AND i.company_id = s.company_id
			AND i.statement_id = s.statement_id` + due + `)`)
	}
	if f.Search != "" {
		w.Contains(f.Search, "s.statement_id", "s.number")
	}
	w.Sees(s, "s.owner_actor_id", "s.owner_team_id")
	w.After(s, "s.updated_at", "s.statement_id")
	lines := func(column string) string {
		return `(SELECT coalesce(array_agg(DISTINCT l.` + column + ` ORDER BY l.` + column + `), '{}') FROM brant_stl.settlement_line l
			WHERE l.tenant_id = s.tenant_id AND l.company_id = s.company_id AND l.statement_id = s.statement_id AND s.kind = 'purchase'
			AND l.` + column + ` IS NOT NULL)`
	}
	rows, err := exec.Query(ctx, `SELECT s.statement_id, coalesce(s.number, ''), s.kind, s.status, s.version, s.counterparty_id,
		coalesce(s.order_id, ''), coalesce(s.order_revision, 0), s.shipped_at, s.currency, s.minor_units, s.net_minor::text, s.tax_minor::text,
		s.amount_minor::text, s.opening, s.confirmed_by_kind, s.confirmed_by_id, s.confirmed_at, s.updated_at, `+lines("order_id")+`, `+
		lines("commitment_id")+`
		FROM brant_stl.settlement_statement s WHERE `+w.SQL()+` ORDER BY s.updated_at DESC, s.statement_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (StatementListRow, error) {
		var r StatementListRow
		var shipped *time.Time
		var minor int16
		err := row.Scan(&r.ID, &r.Number, &r.Kind, &r.Status, &r.Version, &r.CounterpartyID, &r.OrderID, &r.OrderRevision, &shipped, &r.Currency,
			&minor, &r.Net, &r.Tax, &r.Amount, &r.Opening, &r.ConfirmedKind, &r.ConfirmedID, &r.ConfirmedAt, &r.UpdatedAt, &r.OrderIDs,
			&r.CommitmentIDs)
		r.MinorUnits, r.ShippedAt, r.ConfirmedAt, r.UpdatedAt = int(minor), instantOf(shipped), kernel.Instant(r.ConfirmedAt), kernel.Instant(r.UpdatedAt)
		return r, err
	})
}

// InstallmentListRow is an installment of a listed statement as stored.
type InstallmentListRow struct {
	Seq, Days                                            int
	StageID, Trigger, ReleaseControl, Instrument, Amount string
	DueAt                                                time.Time
}

// ListInstallments returns the installments of the statements ids name, by statement, each in the order of its
// sequence.
func ListInstallments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string][]InstallmentListRow, error) {
	out := map[string][]InstallmentListRow{}
	if len(ids) == 0 {
		return out, nil
	}
	t, c := ts(scope)
	rows, err := exec.Query(ctx, `SELECT i.statement_id, i.seq, coalesce(i.stage_id, ''), coalesce(i.stage_trigger, ''), coalesce(i.days, 0),
		coalesce(i.release_control, ''), `+installmentInstrument+`, i.amount_minor::text, i.due_at FROM brant_stl.settlement_installment i
		WHERE i.tenant_id = $1 AND i.company_id = $2 AND i.statement_id = ANY($3) ORDER BY i.statement_id, i.seq`, t, c, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r InstallmentListRow
		if err = rows.Scan(&id, &r.Seq, &r.StageID, &r.Trigger, &r.Days, &r.ReleaseControl, &r.Instrument, &r.Amount, &r.DueAt); err != nil {
			return nil, err
		}
		r.DueAt = kernel.Instant(r.DueAt)
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}

// FundFilter narrows a list of fund records; an empty member does not narrow. From and Until bound the value date.
type FundFilter struct {
	Direction, Kind, Status, CounterpartyID, Number, Currency, ClaimID, Search string
	From, Until                                                                *time.Time
}

// FundListRow is one fund record of a list: its row.
type FundListRow struct {
	ID, Number, Kind, Direction, Status, CounterpartyID, Currency, Received, Remitted, BankCharges string
	BankAccountID, BankReference, SourceID, RecordedKind, RecordedID                               string
	Version, BankAccountRevision                                                                   int64
	MinorUnits                                                                                     int
	ValueDate, RecordedAt, UpdatedAt                                                               time.Time
}

// ListFunds returns the fund records of the scope the caller sees, in (updated_at, fund_record_id) descending order
// (index fund_record_listing). The counterparty is found through fund_record_of_counterparty (000013), the number
// through fund_record_number (000012); search matches the ID, the number or the bank's reference.
func ListFunds(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f FundFilter, s listquery.Sight) ([]FundListRow, error) {
	var w listquery.Where
	w.Scope("f", scope)
	equals(&w, [2]string{"f.direction", f.Direction}, [2]string{"f.kind", f.Kind}, [2]string{"f.status", f.Status},
		[2]string{"f.counterparty_id", f.CounterpartyID}, [2]string{"f.number", f.Number}, [2]string{"f.currency", f.Currency})
	within(&w, "f.value_date", f.From, f.Until)
	settles(&w, scope, "f.fund_record_id", "refund", f.ClaimID)
	if f.Search != "" {
		w.Contains(f.Search, "f.fund_record_id", "f.number", "f.bank_reference")
	}
	w.Sees(s, "f.owner_actor_id", "f.owner_team_id")
	w.After(s, "f.updated_at", "f.fund_record_id")
	rows, err := exec.Query(ctx, `SELECT f.fund_record_id, coalesce(f.number, ''), f.kind, f.direction, f.status, f.version,
		coalesce(f.counterparty_id, ''), f.currency, f.minor_units, f.received_minor::text, f.remitted_minor::text, f.bank_charges_minor::text,
		f.bank_account_id, f.bank_account_revision, f.bank_reference, f.value_date, coalesce(f.source_fund_record_id, ''), f.recorded_by_kind,
		f.recorded_by_id, f.recorded_at, f.updated_at
		FROM brant_stl.fund_record f WHERE `+w.SQL()+` ORDER BY f.updated_at DESC, f.fund_record_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (FundListRow, error) {
		var r FundListRow
		var minor int16
		err := row.Scan(&r.ID, &r.Number, &r.Kind, &r.Direction, &r.Status, &r.Version, &r.CounterpartyID, &r.Currency, &minor, &r.Received,
			&r.Remitted, &r.BankCharges, &r.BankAccountID, &r.BankAccountRevision, &r.BankReference, &r.ValueDate, &r.SourceID, &r.RecordedKind,
			&r.RecordedID, &r.RecordedAt, &r.UpdatedAt)
		r.MinorUnits, r.ValueDate, r.RecordedAt, r.UpdatedAt = int(minor), kernel.Instant(r.ValueDate), kernel.Instant(r.RecordedAt),
			kernel.Instant(r.UpdatedAt)
		return r, err
	})
}

// settles keeps, for a claimID, the rows whose id settles a remedy of the claim by kind (claim_remedy_settlement's key begins
// with the claim).
func settles(w *listquery.Where, scope kernel.Scope, id, kind, claimID string) {
	if claimID == "" {
		return
	}
	t, c := ts(scope)
	w.Add(id + " IN (SELECT settlement_id FROM brant_stl.claim_remedy_settlement WHERE tenant_id = " + w.Arg(t) + " AND company_id = " + w.Arg(c) +
		" AND claim_id = " + w.Arg(claimID) + " AND kind = " + w.Arg(kind) + ")")
}

// CreditNoteFilter narrows a list of credit notes; an empty member does not narrow. From and Until bound the request.
type CreditNoteFilter struct {
	Kind, Status, StatementID, OrderID, CounterpartyID, Number, ClaimID, Search string
	From, Until                                                                 *time.Time
}

// CreditNoteListRow is one credit note of a list: its row and its statement's counterparty.
type CreditNoteListRow struct {
	ID, Number, Kind, Status, StatementID, OrderID, CounterpartyID, Currency, Amount, Basis string
	RequestedKind, RequestedID, DecidedKind, DecidedID                                      string
	Version                                                                                 int64
	MinorUnits                                                                              int
	RequestedAt, DecidedAt, UpdatedAt                                                       time.Time
}

// ListCreditNotes returns the credit notes of the scope the caller sees, in (updated_at, credit_note_id) descending
// order (index credit_note_listing). A credit note is seen through its own owner, as credit_note.get decides it; its
// statement is joined for the counterparty the read by ID states (a credit note always has its statement). The
// statement and the order are found through credit_note_statement and credit_note_order (000005), the number through
// credit_note_number (000012), the counterparty through settlement_statement_party (000004).
func ListCreditNotes(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CreditNoteFilter, s listquery.Sight) ([]CreditNoteListRow, error) {
	var w listquery.Where
	w.Scope("n", scope)
	equals(&w, [2]string{"n.kind", f.Kind}, [2]string{"n.status", f.Status}, [2]string{"n.statement_id", f.StatementID},
		[2]string{"n.order_id", f.OrderID}, [2]string{"st.counterparty_id", f.CounterpartyID}, [2]string{"n.number", f.Number})
	within(&w, "n.requested_at", f.From, f.Until)
	settles(&w, scope, "n.credit_note_id", "credit_note", f.ClaimID)
	if f.Search != "" {
		w.Contains(f.Search, "n.credit_note_id", "n.number")
	}
	w.Sees(s, "n.owner_actor_id", "n.owner_team_id")
	w.After(s, "n.updated_at", "n.credit_note_id")
	rows, err := exec.Query(ctx, `SELECT n.credit_note_id, coalesce(n.number, ''), n.kind, n.status, n.version, n.statement_id,
		coalesce(n.order_id, ''), st.counterparty_id, n.currency, n.minor_units, n.amount_minor::text, n.basis, n.requested_by_kind,
		n.requested_by_id, n.requested_at, coalesce(n.decided_by_kind, ''), coalesce(n.decided_by_id, ''), n.decided_at, n.updated_at
		FROM brant_stl.credit_note n
		JOIN brant_stl.settlement_statement st ON st.tenant_id = n.tenant_id AND st.company_id = n.company_id AND st.statement_id = n.statement_id
		WHERE `+w.SQL()+` ORDER BY n.updated_at DESC, n.credit_note_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CreditNoteListRow, error) {
		var r CreditNoteListRow
		var minor int16
		var decided *time.Time
		err := row.Scan(&r.ID, &r.Number, &r.Kind, &r.Status, &r.Version, &r.StatementID, &r.OrderID, &r.CounterpartyID, &r.Currency, &minor,
			&r.Amount, &r.Basis, &r.RequestedKind, &r.RequestedID, &r.RequestedAt, &r.DecidedKind, &r.DecidedID, &decided, &r.UpdatedAt)
		r.MinorUnits, r.RequestedAt, r.DecidedAt, r.UpdatedAt = int(minor), kernel.Instant(r.RequestedAt), instantOf(decided), kernel.Instant(r.UpdatedAt)
		return r, err
	})
}

// ChargeFilter narrows a list of charges; an empty member does not narrow. From and Until bound the day the charge
// occurred on.
type ChargeFilter struct {
	Status, SourceKind, SourcePartyID, OrderID, CostComponent, Number, Search string
	From, Until                                                               *time.Time
}

// ChargeListRow is one charge of a list: its row.
type ChargeListRow struct {
	ID, Number, Status, SourceKind, SourcePartyID, SourceReference, EstimateReference, FeeCategoryID, Currency  string
	Estimate, Amount, CostComponent, RecordedKind, RecordedID, BilledKind, BilledID, ConfirmedKind, ConfirmedID string
	Version, FeeCategoryRevision                                                                                int64
	MinorUnits, AllocationSeq                                                                                   int
	Recharged                                                                                                   bool
	OccurredOn, AnalysisOn, RecordedAt, BilledAt, ConfirmedAt, UpdatedAt                                        time.Time
}

// ListCharges returns the charges of the scope the caller sees, in (updated_at, charge_id) descending order (index
// charge_listing). The order narrows to the charges that benefit it (charge_beneficiary_order, 000006), the source
// party through charge_of_source_party (000013), the number through charge_number (000012); search matches the ID,
// the number or the issuer's reference.
func ListCharges(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ChargeFilter, s listquery.Sight) ([]ChargeListRow, error) {
	var w listquery.Where
	w.Scope("c", scope)
	equals(&w, [2]string{"c.status", f.Status}, [2]string{"c.source_kind", f.SourceKind}, [2]string{"c.source_party_id", f.SourcePartyID},
		[2]string{"c.cost_component", f.CostComponent}, [2]string{"c.number", f.Number})
	if f.OrderID != "" {
		w.Add(`c.charge_id IN (SELECT b.charge_id FROM brant_stl.charge_beneficiary b WHERE b.tenant_id = ` + w.Arg(string(scope.Tenant)) + `
			AND b.company_id = ` + w.Arg(string(scope.Company)) + ` AND b.order_id = ` + w.Arg(f.OrderID) + `)`)
	}
	if f.From != nil {
		w.Add("c.occurred_on >= " + w.Arg(*f.From) + "::date")
	}
	if f.Until != nil {
		w.Add("c.occurred_on < " + w.Arg(*f.Until) + "::date")
	}
	if f.Search != "" {
		w.Contains(f.Search, "c.charge_id", "c.number", "c.source_reference")
	}
	w.Sees(s, "c.owner_actor_id", "c.owner_team_id")
	w.After(s, "c.updated_at", "c.charge_id")
	rows, err := exec.Query(ctx, `SELECT c.charge_id, coalesce(c.number, ''), c.status, c.version, c.source_kind, coalesce(c.source_party_id, ''),
		coalesce(c.source_reference, ''), coalesce(c.estimate_reference, ''), c.fee_category_id, c.fee_category_revision, c.currency, c.minor_units,
		coalesce(c.estimate_minor::text, ''), c.amount_minor::text, c.cost_component, c.recharged, c.occurred_on, c.analysis_on, c.allocation_seq,
		c.recorded_by_kind, c.recorded_by_id, c.recorded_at, coalesce(c.billed_by_kind, ''), coalesce(c.billed_by_id, ''), c.billed_at,
		coalesce(c.confirmed_by_kind, ''), coalesce(c.confirmed_by_id, ''), c.confirmed_at, c.updated_at
		FROM brant_stl.charge c WHERE `+w.SQL()+` ORDER BY c.updated_at DESC, c.charge_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ChargeListRow, error) {
		var r ChargeListRow
		var minor int16
		var billed, confirmed *time.Time
		err := row.Scan(&r.ID, &r.Number, &r.Status, &r.Version, &r.SourceKind, &r.SourcePartyID, &r.SourceReference, &r.EstimateReference,
			&r.FeeCategoryID, &r.FeeCategoryRevision, &r.Currency, &minor, &r.Estimate, &r.Amount, &r.CostComponent, &r.Recharged, &r.OccurredOn,
			&r.AnalysisOn, &r.AllocationSeq, &r.RecordedKind, &r.RecordedID, &r.RecordedAt, &r.BilledKind, &r.BilledID, &billed, &r.ConfirmedKind,
			&r.ConfirmedID, &confirmed, &r.UpdatedAt)
		r.MinorUnits, r.OccurredOn, r.AnalysisOn = int(minor), r.OccurredOn.UTC(), r.AnalysisOn.UTC()
		r.RecordedAt, r.BilledAt, r.ConfirmedAt, r.UpdatedAt = kernel.Instant(r.RecordedAt), instantOf(billed), instantOf(confirmed), kernel.Instant(r.UpdatedAt)
		return r, err
	})
}

// BeneficiaryListRow is an order or a shipment of an order a listed charge benefits.
type BeneficiaryListRow struct{ Kind, OrderID, ShipmentID string }

// ListBeneficiaries returns the beneficiaries of the charges ids name, by charge, each in the order they were
// recorded.
func ListBeneficiaries(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string][]BeneficiaryListRow, error) {
	out := map[string][]BeneficiaryListRow{}
	if len(ids) == 0 {
		return out, nil
	}
	t, c := ts(scope)
	rows, err := exec.Query(ctx, `SELECT charge_id, kind, order_id, coalesce(shipment_id, '') FROM brant_stl.charge_beneficiary
		WHERE tenant_id = $1 AND company_id = $2 AND charge_id = ANY($3) ORDER BY charge_id, seq`, t, c, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r BeneficiaryListRow
		if err = rows.Scan(&id, &r.Kind, &r.OrderID, &r.ShipmentID); err != nil {
			return nil, err
		}
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}
