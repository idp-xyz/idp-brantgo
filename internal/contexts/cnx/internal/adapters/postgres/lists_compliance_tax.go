package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	el "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/exportlicense"
	pin "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/purchaseinvoice"
	tr "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/taxrefund"
	tcc "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/tradecompliancecheck"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads of trade compliance checks, export licences, purchase invoices, tax refund cases and opening refund
// material (api/lists_compliance_tax.go; indexes of migrations/cnx/000013). Each returns up to s.Limit rows of the
// company in (last change, ID) descending order, without locks; a check only when the caller's data scope sees its
// owner (s), as trade_compliance.get decides; the others are company-wide, as their reads by ID are. A filter member
// narrows when it is set.

// CheckFilter narrows a list of checks; an empty member does not narrow. Outcome, RegulationID and ListCode are of
// the check's latest evaluation; From and Until bound its opening.
type CheckFilter struct {
	Status, Outcome, OrderID, RegulationID, ListCode, Search string
	From, Until                                              *time.Time
}

// CheckEvaluationRow is a check's latest evaluation as its row stores it.
type CheckEvaluationRow struct {
	ID         string
	Seq        int
	Outcome    string
	Regulation tcc.RegulationRef
	By         kernel.ActorRef
	At         time.Time
	ValidUntil time.Time
	Lists      []tcc.ListVersion
}

// CheckDecisionRow is a check's latest decision as its row stores it; ValidUntil is zero for a blocked conclusion.
type CheckDecisionRow struct {
	ID, EvaluationID, Conclusion string
	LicenseRequired              bool
	ValidUntil                   time.Time
	By                           kernel.ActorRef
	At                           time.Time
}

// CheckReopeningRow is a check's latest reopening.
type CheckReopeningRow struct {
	ID, Cause string
	By        kernel.ActorRef
	At        time.Time
}

// CheckListRow is one check of a list: its row, when it last changed, its latest evaluation and decision (nil when it
// has none), how many reopenings it has and the latest.
type CheckListRow struct {
	*tcc.Check
	UpdatedAt     time.Time
	Evaluation    *CheckEvaluationRow
	Decision      *CheckDecisionRow
	Reopenings    int
	LastReopening *CheckReopeningRow
}

// ListChecks returns the checks of the scope s sees in (updated_at, check_id) descending order (index
// trade_compliance_check_listing), each with its latest evaluation (by its sequence), its latest decision and its
// reopenings (by when they were made). The order is found through trade_compliance_check_order (000001); the
// evaluation through its unique key of (check, seq), the decisions and reopenings through their check's key. A list
// code is one the latest evaluation used (trade_compliance_list_used); search matches the ID or the order ID.
func ListChecks(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CheckFilter, s listquery.Sight) ([]CheckListRow, error) {
	var w listquery.Where
	w.Scope("c", scope)
	w.Sees(s, "c.owner_actor_id", "c.owner_team_id")
	equals(&w, [2]string{"c.status", f.Status}, [2]string{"c.order_id", f.OrderID}, [2]string{"e.outcome", f.Outcome},
		[2]string{"e.regulation_id", f.RegulationID})
	if f.ListCode != "" {
		w.Add(`EXISTS (SELECT 1 FROM brant_cnx.trade_compliance_list_used u WHERE u.tenant_id = c.tenant_id AND u.company_id = c.company_id
			AND u.evaluation_id = e.evaluation_id AND u.list_code = ` + w.Arg(f.ListCode) + `)`)
	}
	within(&w, "c.opened_at", f.From, f.Until)
	if f.Search != "" {
		w.Contains(f.Search, "c.check_id", "c.order_id")
	}
	w.After(s, "c.updated_at", "c.check_id")
	rows, err := exec.Query(ctx, `SELECT c.check_id, c.order_id, c.order_revision, c.order_hash, c.status, c.row_version,
		coalesce(c.current_evaluation_id, ''), coalesce(c.current_decision_id, ''), coalesce(c.previous_check_id, ''), c.owner_actor_id,
		coalesce(c.owner_team_id, ''), c.opened_by_kind, c.opened_by_id, c.open_epoch, c.opened_at, c.updated_at,
		e.evaluation_id, e.seq, e.outcome, e.regulation_id, e.regulation_revision, e.regulation_hash, e.evaluated_by_kind, e.evaluated_by_id,
		e.evaluated_at, e.valid_until,
		d.decision_id, d.evaluation_id, d.conclusion, d.license_required, d.valid_until, d.decided_by_kind, d.decided_by_id, d.decided_at,
		coalesce(r.n, 0), r.reopening_id, r.cause, r.reopened_by_kind, r.reopened_by_id, r.reopened_at
		FROM brant_cnx.trade_compliance_check c
		LEFT JOIN LATERAL (SELECT e.evaluation_id, e.seq, e.outcome, e.regulation_id, e.regulation_revision, e.regulation_hash,
				e.evaluated_by_kind, e.evaluated_by_id, e.evaluated_at, e.valid_until
			FROM brant_cnx.trade_compliance_evaluation e WHERE e.tenant_id = c.tenant_id AND e.company_id = c.company_id
				AND e.check_id = c.check_id ORDER BY e.seq DESC LIMIT 1) e ON true
		LEFT JOIN LATERAL (SELECT d.decision_id, d.evaluation_id, d.conclusion, d.license_required, d.valid_until, d.decided_by_kind,
				d.decided_by_id, d.decided_at
			FROM brant_cnx.trade_compliance_decision d WHERE d.tenant_id = c.tenant_id AND d.company_id = c.company_id
				AND d.check_id = c.check_id ORDER BY d.decided_at DESC, d.decision_id DESC LIMIT 1) d ON true
		LEFT JOIN LATERAL (SELECT count(*) OVER () AS n, r.reopening_id, r.cause, r.reopened_by_kind, r.reopened_by_id, r.reopened_at
			FROM brant_cnx.trade_compliance_reopening r WHERE r.tenant_id = c.tenant_id AND r.company_id = c.company_id
				AND r.check_id = c.check_id ORDER BY r.reopened_at DESC, r.reopening_id DESC LIMIT 1) r ON true
		WHERE `+w.SQL()+` ORDER BY c.updated_at DESC, c.check_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanCheckListRow)
	if err != nil {
		return nil, err
	}
	return out, listsUsedOf(ctx, exec, scope, out)
}

func scanCheckListRow(row pgx.CollectableRow) (CheckListRow, error) {
	var c tcc.Check
	var out CheckListRow
	var status, kind string
	var e struct {
		id, outcome, regulation, hash, kind, by *string
		seq                                     *int
		revision                                *int64
		at, until                               *time.Time
	}
	var d struct {
		id, evaluation, conclusion, kind, by *string
		license                              *bool
		until, at                            *time.Time
	}
	var r struct {
		id, cause, kind, by *string
		at                  *time.Time
	}
	if err := row.Scan(&c.ID, &c.Binding.OrderID, &c.Binding.OrderRevision, &c.Binding.OrderHash, &status, &c.RowVersion, &c.Evaluation,
		&c.Decision, &c.Previous, &c.OwnerActor, &c.OwnerTeam, &kind, &c.OpenedBy.ID, &c.OpenEpoch, &c.OpenedAt, &out.UpdatedAt,
		&e.id, &e.seq, &e.outcome, &e.regulation, &e.revision, &e.hash, &e.kind, &e.by, &e.at, &e.until,
		&d.id, &d.evaluation, &d.conclusion, &d.license, &d.until, &d.kind, &d.by, &d.at,
		&out.Reopenings, &r.id, &r.cause, &r.kind, &r.by, &r.at); err != nil {
		return out, err
	}
	c.Status, c.OpenedBy.Kind, c.OpenedAt = tcc.Status(status), kernel.ActorKind(kind), kernel.Instant(c.OpenedAt)
	out.Check, out.UpdatedAt = &c, kernel.Instant(out.UpdatedAt)
	if e.id != nil {
		out.Evaluation = &CheckEvaluationRow{ID: *e.id, Seq: *e.seq, Outcome: *e.outcome,
			Regulation: tcc.RegulationRef{ID: *e.regulation, Revision: *e.revision, ContentHash: *e.hash},
			By:         kernel.ActorRef{Kind: kernel.ActorKind(*e.kind), ID: *e.by}, At: kernel.Instant(*e.at), ValidUntil: kernel.Instant(*e.until)}
	}
	if d.id != nil {
		out.Decision = &CheckDecisionRow{ID: *d.id, EvaluationID: *d.evaluation, Conclusion: *d.conclusion, LicenseRequired: *d.license,
			By: kernel.ActorRef{Kind: kernel.ActorKind(*d.kind), ID: *d.by}, At: kernel.Instant(*d.at)}
		if d.until != nil {
			out.Decision.ValidUntil = kernel.Instant(*d.until)
		}
	}
	if r.id != nil {
		out.LastReopening = &CheckReopeningRow{ID: *r.id, Cause: *r.cause, By: kernel.ActorRef{Kind: kernel.ActorKind(*r.kind), ID: *r.by},
			At: kernel.Instant(*r.at)}
	}
	return out, nil
}

// listsUsedOf reads, in one query, the programme list versions the latest evaluation of each row used, by list code.
func listsUsedOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, page []CheckListRow) error {
	of := map[string]*CheckEvaluationRow{}
	ids := []string{}
	for _, r := range page {
		if r.Evaluation != nil {
			of[r.Evaluation.ID] = r.Evaluation
			ids = append(ids, r.Evaluation.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := exec.Query(ctx, `SELECT evaluation_id, list_code, jurisdiction, version, content_hash FROM brant_cnx.trade_compliance_list_used
		WHERE tenant_id = $1 AND company_id = $2 AND evaluation_id = ANY($3) ORDER BY evaluation_id, list_code`, scoped(scope, ids)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var v tcc.ListVersion
		if err := rows.Scan(&id, &v.ListCode, &v.Jurisdiction, &v.Version, &v.ContentHash); err != nil {
			return err
		}
		of[id].Lists = append(of[id].Lists, v)
	}
	return rows.Err()
}

// LicenseFilter narrows a list of licences; an empty member does not narrow. State is judged at At; From and Until
// keep the licences whose validity overlaps the period.
type LicenseFilter struct {
	State, Number, Destination, ShipmentID, Search string
	From, Until                                    *time.Time
	At                                             time.Time
}

// LicenseListRow is one licence of a list: its row, when it last changed and how many allocations it has.
type LicenseListRow struct {
	*el.License
	UpdatedAt   time.Time
	Allocations int
}

// ListLicenses returns the licences of the scope in (updated_at, license_id) descending order (index
// export_license_listing). A state is the licence's validity at f.At as the domain judges it (valid from valid_from
// included to valid_until excluded); the shipment is an allocation's target shipment or the shipment of its export lot
// (export_license_allocation's unique key of the target, export_license_allocation_shipment of 000008); search
// matches the ID, the licence number, the issuer or the holder.
func ListLicenses(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f LicenseFilter, s listquery.Sight) ([]LicenseListRow, error) {
	var w listquery.Where
	w.Scope("l", scope)
	equals(&w, [2]string{"l.license_number", f.Number}, [2]string{"l.destination", f.Destination})
	switch f.State {
	case el.Valid:
		at := w.Arg(kernel.Instant(f.At))
		w.Add("l.valid_from <= " + at + " AND l.valid_until > " + at)
	case el.NotYetValid:
		w.Add("l.valid_from > " + w.Arg(kernel.Instant(f.At)))
	case el.Expired:
		w.Add("l.valid_until <= " + w.Arg(kernel.Instant(f.At)))
	}
	if f.From != nil {
		w.Add("l.valid_until > " + w.Arg(*f.From))
	}
	if f.Until != nil {
		w.Add("l.valid_from < " + w.Arg(*f.Until))
	}
	if f.ShipmentID != "" {
		tenant, company, shipment := w.Arg(string(scope.Tenant)), w.Arg(string(scope.Company)), w.Arg(f.ShipmentID)
		w.Add(`l.license_id IN (SELECT a.license_id FROM brant_cnx.export_license_allocation a WHERE a.tenant_id = ` + tenant + `
			AND a.company_id = ` + company + ` AND a.target_kind = 'shipment' AND a.target_id = ` + shipment + `
			UNION ALL SELECT a.license_id FROM brant_cnx.export_license_allocation a WHERE a.tenant_id = ` + tenant + `
			AND a.company_id = ` + company + ` AND a.shipment_id = ` + shipment + `)`)
	}
	if f.Search != "" {
		w.Contains(f.Search, "l.license_id", "l.license_number", "l.issuer", "l.holder")
	}
	w.After(s, "l.updated_at", "l.license_id")
	rows, err := exec.Query(ctx, `SELECT `+licenseColumns+`, l.updated_at, (SELECT count(*) FROM brant_cnx.export_license_allocation a
		WHERE a.tenant_id = l.tenant_id AND a.company_id = l.company_id AND a.license_id = l.license_id)
		FROM brant_cnx.export_license l WHERE `+w.SQL()+` ORDER BY l.updated_at DESC, l.license_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (LicenseListRow, error) {
		var out LicenseListRow
		l, err := scanLicense(appended{row, []any{&out.UpdatedAt, &out.Allocations}})
		out.License, out.UpdatedAt = l, kernel.Instant(out.UpdatedAt)
		return out, err
	})
}

// InvoiceFilter narrows a list of purchase invoices; an empty member does not narrow. Kind, Colour and Number are the
// invoice row's (which follow its facts: the verified ones once verified, the candidate before); SupplierID and From
// and Until (dates YYYY-MM-DD, until excluded) are what those facts state of the supplier and the issue date.
type InvoiceFilter struct {
	Status, Kind, Colour, SupplierID, Number, CommitmentID, From, Until, Search string
}

// InvoiceListRow is one invoice of a list: its row, when it last changed and the purchase commitments its matches name.
type InvoiceListRow struct {
	*pin.Invoice
	UpdatedAt     time.Time
	CommitmentIDs []string
}

// invoiceFacts is the facts an invoice row's list reads: the verified ones once verified, the candidate before.
const invoiceFacts = `coalesce(i.verified, i.candidate)::jsonb`

// ListInvoices returns the purchase invoices of the scope in (updated_at, purchase_invoice_id) descending order
// (index purchase_invoice_listing). The commitment is found through purchase_invoice_match_line (000003); search
// matches the ID, the invoice number or the supplier's name its facts state.
func ListInvoices(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f InvoiceFilter, s listquery.Sight) ([]InvoiceListRow, error) {
	var w listquery.Where
	w.Scope("i", scope)
	equals(&w, [2]string{"i.status", f.Status}, [2]string{"i.invoice_kind", f.Kind}, [2]string{"i.colour", f.Colour},
		[2]string{"i.invoice_number", f.Number}, [2]string{"(" + invoiceFacts + " -> 'supplier' ->> 'party_id')", f.SupplierID})
	if f.From != "" {
		w.Add("(" + invoiceFacts + " ->> 'issued_on') >= " + w.Arg(f.From))
	}
	if f.Until != "" {
		w.Add("(" + invoiceFacts + " ->> 'issued_on') < " + w.Arg(f.Until))
	}
	if f.CommitmentID != "" {
		w.Add(`i.purchase_invoice_id IN (SELECT m.purchase_invoice_id FROM brant_cnx.purchase_invoice_match m WHERE m.tenant_id = ` +
			w.Arg(string(scope.Tenant)) + ` AND m.company_id = ` + w.Arg(string(scope.Company)) + ` AND m.commitment_id = ` + w.Arg(f.CommitmentID) + `)`)
	}
	if f.Search != "" {
		w.Contains(f.Search, "i.purchase_invoice_id", "i.invoice_number", "("+invoiceFacts+" -> 'supplier' ->> 'name')")
	}
	w.After(s, "i.updated_at", "i.purchase_invoice_id")
	rows, err := exec.Query(ctx, `SELECT i.purchase_invoice_id, i.status, i.row_version, i.file_id, i.file_sha256, i.candidate, i.imported_by_kind,
		i.imported_by_id, i.import_epoch, i.imported_at, coalesce(i.verified, ''), coalesce(i.decision, ''), coalesce(i.decision_reason, ''),
		coalesce(i.decided_by_kind, ''), coalesce(i.decided_by_id, ''), coalesce(i.decide_epoch, 0), i.decided_at, coalesce(i.red_of_invoice_id, ''),
		coalesce(i.reversed_by_invoice_id, ''), i.updated_at,
		ARRAY(SELECT DISTINCT m.commitment_id FROM brant_cnx.purchase_invoice_match m WHERE m.tenant_id = i.tenant_id AND m.company_id = i.company_id
			AND m.purchase_invoice_id = i.purchase_invoice_id ORDER BY m.commitment_id)
		FROM brant_cnx.purchase_invoice i WHERE `+w.SQL()+` ORDER BY i.updated_at DESC, i.purchase_invoice_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (InvoiceListRow, error) {
		var out InvoiceListRow
		i, err := scanInvoice(appended{row, []any{&out.UpdatedAt, &out.CommitmentIDs}})
		out.Invoice, out.UpdatedAt = i, kernel.Instant(out.UpdatedAt)
		return out, err
	})
}

// TaxCaseFilter narrows a list of tax refund cases; an empty member does not narrow. TaxPeriod is that of the case's
// latest planned stage; From and Until bound its export date.
type TaxCaseFilter struct {
	Status, ExportLotID, OrderID, TaxPeriod, Search string
	From, Until                                     *time.Time
}

// TaxCaseListRow is one case of a list: its row, when it last changed and how many evidence allocations it has.
type TaxCaseListRow struct {
	*tr.Case
	UpdatedAt   time.Time
	Allocations int
}

// latestPlanned is the tax period of a case's latest planned stage (a stage is the latest by when it was recorded,
// then its ID, as TaxResults orders them).
const latestPlanned = `(SELECT r.tax_period FROM brant_cnx.tax_refund_result r WHERE r.tenant_id = c.tenant_id AND r.company_id = c.company_id
	AND r.case_id = c.case_id AND r.stage = 'planned' ORDER BY r.recorded_at DESC, r.result_id DESC LIMIT 1)`

// ListTaxCases returns the tax refund cases of the scope in (updated_at, case_id) descending order (index
// tax_refund_case_listing). The export lot is found through the unique key of (export_lot_id, attempt), the order
// through tax_refund_case_order (000013), a stage's tax period through tax_refund_result_case (000003); search matches
// the ID, the export lot or the order ID.
func ListTaxCases(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f TaxCaseFilter, s listquery.Sight) ([]TaxCaseListRow, error) {
	var w listquery.Where
	w.Scope("c", scope)
	equals(&w, [2]string{"c.status", f.Status}, [2]string{"c.export_lot_id", f.ExportLotID}, [2]string{"c.order_id", f.OrderID},
		[2]string{latestPlanned, f.TaxPeriod})
	within(&w, "c.exported_at", f.From, f.Until)
	if f.Search != "" {
		w.Contains(f.Search, "c.case_id", "c.export_lot_id", "c.order_id")
	}
	w.After(s, "c.updated_at", "c.case_id")
	rows, err := exec.Query(ctx, `SELECT c.case_id, c.export_lot_id, c.attempt, c.order_id, c.exported_at, c.policy_id, c.policy_revision,
		c.policy_hash, c.refund_method, c.policy_valid_from, c.policy_valid_until, c.status, c.row_version, c.opened_by_kind, c.opened_by_id,
		c.authority_epoch, c.opened_at, c.opening, c.updated_at, (SELECT count(*) FROM brant_cnx.tax_evidence_allocation a
			WHERE a.tenant_id = c.tenant_id AND a.company_id = c.company_id AND a.case_id = c.case_id)
		FROM brant_cnx.tax_refund_case c WHERE `+w.SQL()+` ORDER BY c.updated_at DESC, c.case_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TaxCaseListRow, error) {
		var out TaxCaseListRow
		c, err := scanCase(appended{row, []any{&out.UpdatedAt, &out.Allocations}})
		out.Case, out.UpdatedAt = c, kernel.Instant(out.UpdatedAt)
		return out, err
	})
}

// TaxOpeningFilter narrows a list of opening items; an empty member does not narrow.
type TaxOpeningFilter struct {
	Kind, PurchaseInvoiceID, CaseID, SourceDocument, Search string
	CutoffAt                                                *time.Time
}

// ListTaxOpenings returns the opening items of the scope in (recorded_at, opening_id) descending order (index
// tax_opening_listing): an item never changes, so when it was recorded is when it last changed. The cutoff is found
// through tax_opening_cutoff, the invoice, the case and the source document through their unique keys (000006);
// search matches the ID, the source document or the export reference.
func ListTaxOpenings(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f TaxOpeningFilter, s listquery.Sight) ([]*tr.Opening, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"kind", f.Kind}, [2]string{"purchase_invoice_id", f.PurchaseInvoiceID}, [2]string{"case_id", f.CaseID},
		[2]string{"source_document", f.SourceDocument})
	if f.CutoffAt != nil {
		w.Add("cutoff_at = " + w.Arg(*f.CutoffAt))
	}
	if f.Search != "" {
		w.Contains(f.Search, "opening_id", "source_document", "export_reference")
	}
	w.After(s, "recorded_at", "opening_id")
	rows, err := exec.Query(ctx, `SELECT `+taxOpeningColumns+` FROM brant_cnx.tax_opening WHERE `+w.SQL()+`
		ORDER BY recorded_at DESC, opening_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*tr.Opening, error) { return scanTaxOpening(row) })
}

// TaxResultsOf returns, in one query, the results of each of the cases ids, each case's oldest first as TaxResults
// returns them.
func TaxResultsOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string][]*tr.Result, error) {
	out := map[string][]*tr.Result{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT `+taxResultColumns+`, case_id FROM brant_cnx.tax_refund_result WHERE tenant_id = $1 AND company_id = $2
		AND case_id = ANY($3) ORDER BY case_id, recorded_at, result_id`, scoped(scope, ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		r, err := scanTaxResult(rows, &id)
		if err != nil {
			return nil, err
		}
		r.CaseID = id
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}

// CasesOf returns, in one query, the cases of ids that exist, by ID, as LoadCase returns each without a lock.
func CasesOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string]*tr.Case, error) {
	out := map[string]*tr.Case{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT `+caseColumns+` FROM brant_cnx.tax_refund_case WHERE tenant_id = $1 AND company_id = $2
		AND case_id = ANY($3)`, scoped(scope, ids)...)
	if err != nil {
		return nil, err
	}
	cases, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*tr.Case, error) { return scanCase(row) })
	for _, c := range cases {
		out[c.ID] = c
	}
	return out, err
}

// ConsumptionsOf returns, in one query, the opening consumption of each of the invoices ids, by invoice, each per
// line and purpose as Consumptions returns it.
func ConsumptionsOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string][]tr.Consumption, error) {
	out := map[string][]tr.Consumption{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT purchase_invoice_id, opening_id, line_no, purpose, trim_scale(consumed)::text, unit
		FROM brant_cnx.tax_evidence_opening WHERE tenant_id = $1 AND company_id = $2 AND purchase_invoice_id = ANY($3)
		ORDER BY purchase_invoice_id, line_no, purpose`, scoped(scope, ids)...)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (tr.Consumption, error) {
		var c tr.Consumption
		var q, unit string
		if err := row.Scan(&c.InvoiceID, &c.OpeningID, &c.LineNo, &c.Purpose, &q, &unit); err != nil {
			return c, err
		}
		c.Unit = kernel.UnitCode(unit)
		var err error
		c.Consumed, err = decimal(q)
		return c, err
	})
	for _, c := range all {
		out[c.InvoiceID] = append(out[c.InvoiceID], c)
	}
	return out, err
}

// InvoiceUsageOf returns, in one query, per line and purpose what counting allocations take of each of the invoices
// ids, by invoice, as InvoiceUsage returns it.
func InvoiceUsageOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string][]Balance, error) {
	out := map[string][]Balance{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT a.purchase_invoice_id, a.line_no, a.purpose, trim_scale(sum(a.quantity))::text
		FROM brant_cnx.tax_evidence_allocation a WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.purchase_invoice_id = ANY($3) AND `+counts+`
		GROUP BY a.purchase_invoice_id, a.line_no, a.purpose ORDER BY a.purchase_invoice_id, a.line_no, a.purpose`, scoped(scope, ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, q string
		var b Balance
		if err := rows.Scan(&id, &b.LineNo, &b.Purpose, &q); err != nil {
			return nil, err
		}
		if b.Used, err = decimal(q); err != nil {
			return nil, err
		}
		out[id] = append(out[id], b)
	}
	return out, rows.Err()
}

// InvoiceLinesOf is InvoiceLines in one query: each line of refs that exists, with the quantity it evidences now.
func InvoiceLinesOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, refs []tr.InvoiceLineRef) (map[tr.InvoiceLineRef]tr.InvoiceLine, error) {
	out := map[tr.InvoiceLineRef]tr.InvoiceLine{}
	invoices, numbers := []string{}, []int32{}
	seen := map[tr.InvoiceLineRef]bool{}
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			invoices, numbers = append(invoices, r.InvoiceID), append(numbers, int32(r.LineNo))
		}
	}
	if len(invoices) == 0 {
		return out, nil
	}
	// The quantity a line evidences now: printed, less what verified red invoices reversed of it (S5R-D20).
	rows, err := exec.Query(ctx, `SELECT l.purchase_invoice_id, l.line_no, i.status, i.colour, i.invoice_kind, i.invoice_number, l.unit,
		trim_scale(l.quantity - brant_cnx.purchase_invoice_line_reversed(l.tenant_id, l.company_id, l.purchase_invoice_id, l.line_no))::text
		FROM unnest($3::text[], $4::integer[]) AS r(purchase_invoice_id, line_no)
		JOIN brant_cnx.purchase_invoice_line l ON l.tenant_id = $1 AND l.company_id = $2 AND l.purchase_invoice_id = r.purchase_invoice_id
			AND l.line_no = r.line_no
		JOIN brant_cnx.purchase_invoice i ON i.tenant_id = l.tenant_id AND i.company_id = l.company_id AND i.purchase_invoice_id = l.purchase_invoice_id`,
		scoped(scope, invoices, numbers)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l tr.InvoiceLine
		var unit, q string
		if err := rows.Scan(&l.InvoiceID, &l.LineNo, &l.InvoiceStatus, &l.Colour, &l.Kind, &l.Number, &unit, &q); err != nil {
			return nil, err
		}
		l.Unit = kernel.UnitCode(unit)
		if l.Quantity, err = decimal(q); err != nil {
			return nil, err
		}
		out[tr.InvoiceLineRef{InvoiceID: l.InvoiceID, LineNo: l.LineNo}] = l
	}
	return out, rows.Err()
}
