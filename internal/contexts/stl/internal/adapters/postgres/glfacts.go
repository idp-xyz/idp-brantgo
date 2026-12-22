package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	fa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/application"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/charge"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/glexport"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// glFacts is every posting event of the company ($1, $2) with the instant STL recorded it, as domain package glexport
// states what posts: not an application to a payment stage, an opening item or an internal charge. A statement's
// reversal also undoes its confirmed credit notes and payable adjustments, a fund record's the resolutions of its
// difference.
const glFacts = `
	SELECT 'settlement_statement' AS source, s.statement_id AS id, 0 AS seq, 'recorded' AS event, s.confirmed_at AS at
	FROM brant_stl.settlement_statement s WHERE s.tenant_id = $1 AND s.company_id = $2 AND NOT s.opening
	UNION ALL SELECT 'settlement_statement', s.statement_id, 0, 'reversed', r.reversed_at
	FROM brant_stl.settlement_reversal r JOIN brant_stl.settlement_statement s USING (tenant_id, company_id, statement_id)
	WHERE r.tenant_id = $1 AND r.company_id = $2 AND NOT s.opening
	UNION ALL SELECT 'credit_note', n.credit_note_id, 0, 'recorded', n.decided_at
	FROM brant_stl.credit_note n WHERE n.tenant_id = $1 AND n.company_id = $2 AND n.status = 'confirmed'
	UNION ALL SELECT 'credit_note', n.credit_note_id, 0, 'reversed', r.reversed_at
	FROM brant_stl.settlement_reversal r JOIN brant_stl.credit_note n USING (tenant_id, company_id, statement_id)
	WHERE r.tenant_id = $1 AND r.company_id = $2 AND n.status = 'confirmed'
	UNION ALL SELECT 'payable_adjustment', a.adjustment_id, 0, 'recorded', a.decided_at
	FROM brant_stl.payable_adjustment a WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.status = 'confirmed'
	UNION ALL SELECT 'payable_adjustment', a.adjustment_id, 0, 'reversed', r.reversed_at
	FROM brant_stl.settlement_reversal r JOIN brant_stl.payable_adjustment a USING (tenant_id, company_id, statement_id)
	WHERE r.tenant_id = $1 AND r.company_id = $2 AND a.status = 'confirmed'
	UNION ALL SELECT 'fund_record', f.fund_record_id, 0, x.event, x.at
	FROM brant_stl.fund_record f LEFT JOIN brant_stl.fund_reversal r USING (tenant_id, company_id, fund_record_id)
	CROSS JOIN LATERAL (VALUES ('recorded', f.recorded_at), ('reversed', r.reversed_at)) AS x(event, at)
	WHERE f.tenant_id = $1 AND f.company_id = $2 AND x.at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM brant_stl.opening_balance o
		WHERE o.tenant_id = f.tenant_id AND o.company_id = f.company_id AND o.fund_record_id = f.fund_record_id)
	UNION ALL SELECT 'fund_difference', d.fund_record_id, d.seq, 'recorded', d.resolved_at
	FROM brant_stl.fund_difference_resolution d WHERE d.tenant_id = $1 AND d.company_id = $2
	UNION ALL SELECT 'fund_difference', d.fund_record_id, d.seq, 'reversed', r.reversed_at
	FROM brant_stl.fund_reversal r JOIN brant_stl.fund_difference_resolution d USING (tenant_id, company_id, fund_record_id)
	WHERE r.tenant_id = $1 AND r.company_id = $2
	UNION ALL SELECT 'application', a.application_id, 0, 'recorded', a.applied_at
	FROM brant_stl.application a WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.target_kind <> 'order_stage'
	UNION ALL SELECT 'application', a.application_id, 0, 'reversed', u.unapplied_at
	FROM brant_stl.application_unapply u JOIN brant_stl.application a USING (tenant_id, company_id, application_id)
	WHERE u.tenant_id = $1 AND u.company_id = $2 AND a.target_kind <> 'order_stage'
	UNION ALL SELECT 'charge', c.charge_id, 0, 'recorded', c.confirmed_at
	FROM brant_stl.charge c WHERE c.tenant_id = $1 AND c.company_id = $2 AND c.status = 'confirmed' AND c.source_kind <> 'internal'`

// waitingFacts selects the posting events no standing batch holds, before $3.
const waitingFacts = ` FROM (` + glFacts + `) f WHERE f.at < $3 AND NOT EXISTS (SELECT 1 FROM brant_stl.gl_voucher v WHERE v.tenant_id = $1
	AND v.company_id = $2 AND v.source = f.source AND v.source_id = f.id AND v.source_seq = f.seq AND v.event = f.event AND v.standing)`

// CountWaitingFacts counts what STL recorded, from the first period a standing batch covers until until, that no
// standing batch holds.
func CountWaitingFacts(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, until time.Time) (int, error) {
	t, c := ts(sc)
	n := 0
	err := exec.QueryRow(ctx, `SELECT count(*)`+waitingFacts+` AND f.at >= (SELECT min(b.period_from) FROM brant_stl.gl_export_batch b
		WHERE b.tenant_id = $1 AND b.company_id = $2 AND b.status <> 'discarded')`, t, c, until).Scan(&n)
	return n, err
}

// LoadGLFacts returns what STL recorded in [from, until) that no standing batch holds, in the order of recording, each
// with what it posts; at most limit. A fund record's value date is its calendar date in zone.
func LoadGLFacts(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, from, until time.Time, zone *time.Location, limit int) ([]glexport.Fact, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT f.source, f.id, f.seq, f.event, f.at`+waitingFacts+` AND f.at >= $4 ORDER BY f.at LIMIT $5`, t, c, until, from, limit)
	if err != nil {
		return nil, err
	}
	facts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (glexport.Fact, error) {
		var f glexport.Fact
		err := row.Scan(&f.Key.Source, &f.Key.ID, &f.Key.Seq, &f.Key.Event, &f.At)
		f.At = kernel.Instant(f.At)
		return f, err
	})
	if err != nil {
		return nil, err
	}
	ids := map[string][]string{}
	for _, f := range facts {
		ids[f.Key.Source] = append(ids[f.Key.Source], f.Key.ID)
	}
	posted := map[glexport.Key]glexport.Fact{} // what each source posts, by its recorded event
	for source, load := range map[string]factLoader{glexport.SourceStatement: loadStatementFacts, glexport.SourceCreditNote: loadCreditNoteFacts,
		glexport.SourceAdjustment: loadAdjustmentFacts, glexport.SourceFund: loadFundFacts, glexport.SourceDifference: loadDifferenceFacts,
		glexport.SourceApplication: loadApplicationFacts, glexport.SourceCharge: loadChargeFacts} {
		if len(ids[source]) == 0 {
			continue
		}
		rows, err := exec.Query(ctx, load.sql, t, c, ids[source])
		if err != nil {
			return nil, err
		}
		found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (glexport.Fact, error) { return load.scan(row, zone) })
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			posted[glexport.Key{Source: source, ID: f.Key.ID, Seq: f.Key.Seq, Event: glexport.EventRecorded}] = f
		}
	}
	for i := range facts {
		p, ok := posted[facts[i].Key.Recorded()]
		if !ok {
			return nil, fmt.Errorf("stl: %s %s of a posting event is missing", facts[i].Key.Source, facts[i].Key.ID)
		}
		facts[i].Number, facts[i].Posting = p.Number, p.Posting
		if facts[i].Key.Event == glexport.EventRecorded {
			facts[i].BusinessDate = p.BusinessDate
		}
	}
	glexport.Sort(facts)
	return facts, nil
}

// factLoader reads what the facts of one source ($3, their IDs) post.
type factLoader struct {
	sql  string
	scan func(row pgx.CollectableRow, zone *time.Location) (glexport.Fact, error)
}

// amounts parses stored amounts of one currency into to, in order.
func amounts(code string, units int16, minor []string, to ...*kernel.Money) error {
	cur, err := currency(code, units)
	for i := 0; err == nil && i < len(to); i++ {
		*to[i], err = money(cur, minor[i])
	}
	return err
}

// A purchase statement posts by the order of its lines, in the order of their IDs.
var loadStatementFacts = factLoader{`SELECT s.statement_id, coalesce(s.number, ''), s.kind, s.counterparty_id, coalesce(s.order_id, ''), s.currency,
	s.minor_units, s.net_minor::text, s.tax_minor::text, coalesce(p.orders, '{}'), coalesce(p.net, '{}'), coalesce(p.tax, '{}')
	FROM brant_stl.settlement_statement s
	LEFT JOIN LATERAL (SELECT array_agg(o.order_id ORDER BY o.order_id) AS orders, array_agg(o.net ORDER BY o.order_id) AS net,
			array_agg(o.tax ORDER BY o.order_id) AS tax
		FROM (SELECT l.order_id, sum(l.net_minor)::text AS net, sum(l.tax_minor)::text AS tax FROM brant_stl.settlement_line l
			WHERE l.tenant_id = s.tenant_id AND l.company_id = s.company_id AND l.statement_id = s.statement_id GROUP BY l.order_id) o) p
		ON s.kind = 'purchase'
	WHERE s.tenant_id = $1 AND s.company_id = $2 AND s.statement_id = ANY($3)`,
	func(row pgx.CollectableRow, _ *time.Location) (f glexport.Fact, err error) {
		var kind, party, order, code, net, tax string
		var units int16
		var orders, nets, taxes []string
		if err = row.Scan(&f.Key.ID, &f.Number, &kind, &party, &order, &code, &units, &net, &tax, &orders, &nets, &taxes); err != nil {
			return f, err
		}
		if kind == settlement.KindSales {
			p := glexport.Sale{Customer: party, Order: order}
			err = amounts(code, units, []string{net, tax}, &p.Net, &p.Tax)
			f.Posting = p
			return f, err
		}
		p := glexport.Purchase{Supplier: party, Parts: make([]glexport.OrderPart, len(orders))}
		for i := range orders {
			p.Parts[i].Order = orders[i]
			if err = amounts(code, units, []string{nets[i], taxes[i]}, &p.Parts[i].Net, &p.Parts[i].Tax); err != nil {
				return f, err
			}
		}
		f.Posting = p
		return f, nil
	}}

var loadCreditNoteFacts = factLoader{`SELECT n.credit_note_id, coalesce(n.number, ''), s.counterparty_id, coalesce(n.order_id, ''), n.currency, n.minor_units,
	n.amount_minor::text, s.net_minor::text, s.tax_minor::text, s.amount_minor::text
	FROM brant_stl.credit_note n JOIN brant_stl.settlement_statement s USING (tenant_id, company_id, statement_id)
	WHERE n.tenant_id = $1 AND n.company_id = $2 AND n.credit_note_id = ANY($3)`,
	func(row pgx.CollectableRow, _ *time.Location) (f glexport.Fact, err error) {
		var p glexport.CreditNote
		p.Net, p.Tax, err = scanSplit(row, &f, &p.Customer, &p.Order)
		f.Posting = p
		return f, err
	}}

// The order of a payable adjustment is that of its statement's lines, when they are of one order.
var loadAdjustmentFacts = factLoader{`SELECT a.adjustment_id, coalesce(a.number, ''), s.counterparty_id, coalesce((SELECT min(l.order_id)
		FROM brant_stl.settlement_line l WHERE l.tenant_id = s.tenant_id AND l.company_id = s.company_id AND l.statement_id = s.statement_id
		HAVING count(DISTINCT l.order_id) = 1), ''), a.currency, a.minor_units, a.amount_minor::text, s.net_minor::text, s.tax_minor::text,
	s.amount_minor::text
	FROM brant_stl.payable_adjustment a JOIN brant_stl.settlement_statement s USING (tenant_id, company_id, statement_id)
	WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.adjustment_id = ANY($3)`,
	func(row pgx.CollectableRow, _ *time.Location) (f glexport.Fact, err error) {
		var p glexport.Adjustment
		p.Net, p.Tax, err = scanSplit(row, &f, &p.Supplier, &p.Order)
		f.Posting = p
		return f, err
	}}

// scanSplit reads a credit note or a payable adjustment and splits its amount as the reads of its statement do
// (S5R-D46(2)).
func scanSplit(row pgx.CollectableRow, f *glexport.Fact, party, order *string) (net, tax kernel.Money, err error) {
	var code string
	var units int16
	minor := make([]string, 4)
	if err = row.Scan(&f.Key.ID, &f.Number, party, order, &code, &units, &minor[0], &minor[1], &minor[2], &minor[3]); err != nil {
		return net, tax, err
	}
	var amount kernel.Money
	st := &settlement.Statement{}
	if err = amounts(code, units, minor, &amount, &st.Net, &st.Tax, &st.Amount); err != nil {
		return net, tax, err
	}
	net, tax = settlement.SplitTax(amount, st)
	return net, tax, nil
}

// A refund or a returned remittance gives back what its source received or paid; a conversion sells from the account of
// its source receipt.
var loadFundFacts = factLoader{`SELECT f.fund_record_id, coalesce(f.number, ''), f.kind, coalesce(f.counterparty_id, ''), f.bank_account_id, f.value_date,
	f.currency, f.minor_units, f.received_minor::text, coalesce(o.kind, ''), coalesce(o.bank_account_id, ''), coalesce(f.sold_currency, ''),
	coalesce(f.sold_minor_units, 0), coalesce(f.sold_minor::text, ''), coalesce(f.fee_minor::text, '')
	FROM brant_stl.fund_record f
	LEFT JOIN brant_stl.fund_record o ON o.tenant_id = f.tenant_id AND o.company_id = f.company_id AND o.fund_record_id = f.source_fund_record_id
	WHERE f.tenant_id = $1 AND f.company_id = $2 AND f.fund_record_id = ANY($3)`,
	func(row pgx.CollectableRow, zone *time.Location) (f glexport.Fact, err error) {
		var kind, party, account, code, received, sourceKind, sourceAccount, soldCode, sold, fee string
		var units, soldUnits int16
		var valued time.Time
		if err = row.Scan(&f.Key.ID, &f.Number, &kind, &party, &account, &valued, &code, &units, &received, &sourceKind, &sourceAccount, &soldCode,
			&soldUnits, &sold, &fee); err != nil {
			return f, err
		}
		f.BusinessDate = valued.In(zone).Format(time.DateOnly)
		if kind == fr.KindFXConversion {
			p := glexport.Conversion{SourceAccount: sourceAccount, BankAccount: account}
			if err = amounts(code, units, []string{received, fee}, &p.Received, &p.Fee); err == nil {
				err = amounts(soldCode, soldUnits, []string{sold}, &p.Sold)
			}
			f.Posting = p
			return f, err
		}
		p := glexport.Movement{Party: party, BankAccount: account, NonGoods: sourceKind == fr.KindNonGoods}
		switch kind {
		case fr.KindReceipt:
			p.Kind = glexport.MoveReceipt
		case fr.KindNonGoods:
			p.Kind = glexport.MoveNonGoods
		case fr.KindPayment:
			p.Kind = glexport.MovePayment
		case fr.KindRefund:
			p.Kind = glexport.MoveRefund
		case fr.KindReturnedRemittance:
			if p.Kind = glexport.MoveReturnedReceipt; sourceKind == fr.KindPayment {
				p.Kind = glexport.MoveReturnedPayment
			}
		default:
			return f, fmt.Errorf("stl: no posting rule for a fund record of kind %q", kind)
		}
		err = amounts(code, units, []string{received}, &p.Amount)
		f.Posting = p
		return f, err
	}}

var loadDifferenceFacts = factLoader{`SELECT d.fund_record_id, d.seq, coalesce(f.number, ''), f.counterparty_id, d.resolution, f.currency, f.minor_units,
	d.amount_minor::text
	FROM brant_stl.fund_difference_resolution d JOIN brant_stl.fund_record f USING (tenant_id, company_id, fund_record_id)
	WHERE d.tenant_id = $1 AND d.company_id = $2 AND d.fund_record_id = ANY($3)`,
	func(row pgx.CollectableRow, _ *time.Location) (f glexport.Fact, err error) {
		var p glexport.Difference
		var resolution, code, minor string
		var units int16
		if err = row.Scan(&f.Key.ID, &f.Key.Seq, &f.Number, &p.Customer, &resolution, &code, &units, &minor); err != nil {
			return f, err
		}
		p.Discount = resolution == fr.ResolutionDiscount
		err = amounts(code, units, []string{minor}, &p.Amount)
		f.Posting = p
		return f, err
	}}

// An application takes source_amount in the source's currency when it is between two currencies, and names its documents
// by their formal numbers, else by their IDs.
var loadApplicationFacts = factLoader{`SELECT a.application_id, a.target_kind, a.credit_note_id IS NOT NULL, coalesce(f.counterparty_id, ''),
	coalesce(s.counterparty_id, c.source_party_id, ''), coalesce(s.order_id, ''), coalesce(f.number, n.number, a.fund_record_id, a.credit_note_id),
	coalesce(s.number, c.number, a.statement_id, a.charge_id), a.currency, a.minor_units, a.amount_minor::text, coalesce(a.source_currency, a.currency),
	coalesce(a.source_minor_units, a.minor_units), coalesce(a.source_amount_minor, a.amount_minor)::text, coalesce(a.analysis_currency, ''),
	coalesce(a.analysis_minor_units, 0), coalesce(a.fx_difference_minor::text, '')
	FROM brant_stl.application a
	LEFT JOIN brant_stl.fund_record f ON f.tenant_id = a.tenant_id AND f.company_id = a.company_id AND f.fund_record_id = a.fund_record_id
	LEFT JOIN brant_stl.credit_note n ON n.tenant_id = a.tenant_id AND n.company_id = a.company_id AND n.credit_note_id = a.credit_note_id
	LEFT JOIN brant_stl.settlement_statement s ON s.tenant_id = a.tenant_id AND s.company_id = a.company_id AND s.statement_id = a.statement_id
	LEFT JOIN brant_stl.charge c ON c.tenant_id = a.tenant_id AND c.company_id = a.company_id AND c.charge_id = a.charge_id
	WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.application_id = ANY($3)`,
	func(row pgx.CollectableRow, _ *time.Location) (f glexport.Fact, err error) {
		var p glexport.Application
		var target, party, code, given, takenCode, taken, analysisCode, difference string
		var units, takenUnits, analysisUnits int16
		if err = row.Scan(&f.Key.ID, &target, &p.CreditNote, &p.FundParty, &party, &p.Order, &p.SourceDocument, &p.TargetDocument, &code, &units, &given,
			&takenCode, &takenUnits, &taken, &analysisCode, &analysisUnits, &difference); err != nil {
			return f, err
		}
		switch target {
		case fa.TargetReceivable:
			p.Target, p.Customer = glexport.RoleReceivable, party
		case fa.TargetPayable:
			p.Target, p.Supplier = glexport.RolePayable, party
		case fa.TargetCharge:
			p.Target, p.Supplier = glexport.RoleChargesPayable, party
		default:
			return f, fmt.Errorf("stl: no posting rule for an application to %q", target)
		}
		if err = amounts(code, units, []string{given}, &p.Given); err == nil {
			err = amounts(takenCode, takenUnits, []string{taken}, &p.Taken)
		}
		if err == nil && difference != "" {
			p.Difference = &kernel.Money{}
			err = amounts(analysisCode, analysisUnits, []string{difference}, p.Difference)
		}
		f.Posting = p
		return f, err
	}}

// The order of a charge is the one its beneficiaries are of, when they are of one order.
var loadChargeFacts = factLoader{`SELECT c.charge_id, coalesce(c.number, ''), coalesce(c.source_party_id, ''), coalesce((SELECT min(b.order_id)
		FROM brant_stl.charge_beneficiary b WHERE b.tenant_id = c.tenant_id AND b.company_id = c.company_id AND b.charge_id = c.charge_id
		HAVING count(DISTINCT b.order_id) = 1), ''), c.fee_category_id, c.recharged, c.occurred_on, c.source_kind, c.currency, c.minor_units,
	c.amount_minor::text
	FROM brant_stl.charge c WHERE c.tenant_id = $1 AND c.company_id = $2 AND c.charge_id = ANY($3)`,
	func(row pgx.CollectableRow, _ *time.Location) (f glexport.Fact, err error) {
		var p glexport.Charge
		var occurred time.Time
		var source, code, minor string
		var units int16
		if err = row.Scan(&f.Key.ID, &f.Number, &p.Supplier, &p.Order, &p.FeeCategory, &p.Recharged, &occurred, &source, &code, &units, &minor); err != nil {
			return f, err
		}
		if source == charge.SourceInternal {
			return f, fmt.Errorf("stl: internal charge %s posts nothing", f.Key.ID)
		}
		f.BusinessDate = occurred.Format(time.DateOnly)
		err = amounts(code, units, []string{minor}, &p.Amount)
		f.Posting = p
		return f, err
	}}
