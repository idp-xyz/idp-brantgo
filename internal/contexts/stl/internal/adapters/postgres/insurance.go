package postgres

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/insurance"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Export credit insurance (migrations/stl/000018_stl_credit_insurance.sql): the policies and the buyer limits with their
// entries, the declarations of what left under a buyer limit, and what it left on credit, which only
// brant_stl.guard_credit_insurance_v1 writes.

// percentFormat is the form insured percents are stored in.
var percentFormat = kernel.DecimalFormat{IntDigits: 3, Scale: 6}

func optInstant(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// moveRoot moves row id of table, whose version counts what was recorded of it, to version at at.
func moveRoot(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, table, key, id string, version int64, at time.Time) error {
	t, c := ts(sc)
	tag, err := exec.Exec(ctx, `UPDATE brant_stl.`+table+` SET row_version = $4, updated_at = $5 WHERE tenant_id = $1 AND company_id = $2
		AND `+key+` = $3 AND row_version = $4 - 1`, t, c, id, version, at)
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrConflict
	}
	return err
}

// one returns the only row of list, nil when it has none.
func one[T any](list []T, err error) (*T, error) {
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// entriesOf returns the entries of the roots in currencies, by the root's ID, from table. columns are those of the terms;
// terms returns where a row of them goes and what makes terms of them in the root's currency.
func entriesOf[T any](ctx context.Context, exec bentopg.Executor, sc kernel.Scope, table, key string, currencies map[string]kernel.Currency,
	columns string, terms func() (dest []any, in func(kernel.Currency) (T, error))) (map[string]insurance.Entries[T], error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT `+key+`, version, ended, effective_from, valid_from, valid_until, coalesce(reason, ''), evidence_ids,
		recorded_by_kind, recorded_by_id, record_epoch, recorded_at, `+columns+` FROM brant_stl.`+table+` WHERE tenant_id = $1 AND company_id = $2
		AND `+key+` = ANY($3) ORDER BY `+key+`, version`, t, c, slices.Collect(maps.Keys(currencies)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]insurance.Entries[T]{}
	for rows.Next() {
		var e insurance.Entry[T]
		var root, reason, kind, by string
		var ended bool
		var from, until *time.Time
		var epoch int64
		var at time.Time
		dest, termsIn := terms()
		if err = rows.Scan(append([]any{&root, &e.Version, &ended, &e.From, &from, &until, &reason, &e.EvidenceIDs, &kind, &by, &epoch, &at},
			dest...)...); err != nil {
			return nil, err
		}
		e.From, e.ValidFrom, e.Until, e.By = kernel.Instant(e.From), instantOf(from), instantOf(until), frAct(kind, by, epoch, at, reason)
		if !ended {
			x, err := termsIn(currencies[root])
			if err != nil {
				return nil, err
			}
			e.Terms = &x
		}
		out[root] = append(out[root], e)
	}
	return out, rows.Err()
}

// policies returns the policies w holds for on alias p, with their entries, in the order of tail, which may lock their
// own rows.
func policies(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, w *listquery.Where, tail string) ([]insurance.Policy, error) {
	rows, err := exec.Query(ctx, `SELECT p.policy_id, p.policy_number, coalesce(p.insurer_party_id, ''), coalesce(p.insurer_name, ''), p.currency,
		p.minor_units, p.currency_revision FROM brant_stl.credit_insurance_policy p WHERE `+w.SQL()+tail, w.Args...)
	if err != nil {
		return nil, err
	}
	currencies := map[string]kernel.Currency{}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (insurance.Policy, error) {
		var p insurance.Policy
		var code string
		var units int16
		if err := row.Scan(&p.ID, &p.Number, &p.InsurerPartyID, &p.InsurerName, &code, &units, &p.CurrencyRevision); err != nil {
			return p, err
		}
		var err error
		p.Currency, err = currency(code, units)
		currencies[p.ID] = p.Currency
		return p, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	entries, err := entriesOf(ctx, exec, sc, "credit_insurance_policy_version", "policy_id", currencies, `coalesce(commercial_percent, 0)::text,
		coalesce(political_percent, 0)::text, coalesce(maximum_liability_minor, 0)::text, coalesce(declare_within_days, 0), coalesce(report_within_days, 0)`,
		func() ([]any, func(kernel.Currency) (insurance.PolicyTerms, error)) {
			var x insurance.PolicyTerms
			var commercial, political, liability string
			return []any{&commercial, &political, &liability, &x.DeclareWithin, &x.ReportWithin}, func(c kernel.Currency) (insurance.PolicyTerms, error) {
				var errs [3]error
				x.Commercial, errs[0] = kernel.ParseDecimal(commercial, percentFormat)
				x.Political, errs[1] = kernel.ParseDecimal(political, percentFormat)
				x.MaximumLiability, errs[2] = money(c, liability)
				return x, errors.Join(errs[:]...)
			}
		})
	for i := range out {
		out[i].Entries = entries[out[i].ID]
	}
	return out, err
}

// LoadPolicy returns policy id with its entries, or nil, its row read with lock (NoLock, ForShare, ForUpdate).
func LoadPolicy(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id, lock string) (*insurance.Policy, error) {
	var w listquery.Where
	w.Scope("p", sc)
	w.Add("p.policy_id = " + w.Arg(id))
	return one(policies(ctx, exec, sc, &w, lock))
}

// LoadPolicies returns the policies ids, by ID.
func LoadPolicies(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, ids []string) (map[string]*insurance.Policy, error) {
	var w listquery.Where
	w.Scope("p", sc)
	w.Add("p.policy_id = ANY(" + w.Arg(ids) + ")")
	list, err := policies(ctx, exec, sc, &w, "")
	out := map[string]*insurance.Policy{}
	for i := range list {
		out[list[i].ID] = &list[i]
	}
	return out, err
}

// PolicyByNumber returns the policy that has number, "" when none has.
func PolicyByNumber(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, number string) (string, error) {
	t, c := ts(sc)
	var id string
	err := exec.QueryRow(ctx, `SELECT policy_id FROM brant_stl.credit_insurance_policy WHERE tenant_id = $1 AND company_id = $2 AND policy_number = $3`,
		t, c, number).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SavePolicy writes the last entry of p, and p itself with its first.
func SavePolicy(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, p *insurance.Policy) error {
	t, c := ts(sc)
	e := p.Entries.Last()
	kind, by, epoch, at := fact(e.By)
	var err error
	if e.Version == 1 {
		_, err = exec.Exec(ctx, `INSERT INTO brant_stl.credit_insurance_policy (tenant_id, company_id, policy_id, policy_number, insurer_party_id,
			insurer_name, currency, minor_units, currency_revision, row_version, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 1,
			$10, $10)`, t, c, p.ID, p.Number, nullable(p.InsurerPartyID), nullable(p.InsurerName), p.Currency.Code(), int16(p.Currency.MinorUnits()),
			p.CurrencyRevision, at)
	} else {
		err = moveRoot(ctx, exec, sc, "credit_insurance_policy", "policy_id", p.ID, e.Version, at)
	}
	if err != nil {
		return err
	}
	var commercial, political, liability *string
	var declare, report *int
	if x := e.Terms; x != nil {
		values := [3]string{x.Commercial.String(), x.Political.String(), x.MaximumLiability.MinorString()}
		commercial, political, liability, declare, report = &values[0], &values[1], &values[2], &x.DeclareWithin, &x.ReportWithin
	}
	_, err = exec.Exec(ctx, `INSERT INTO brant_stl.credit_insurance_policy_version (tenant_id, company_id, policy_id, version, ended, effective_from,
		valid_from, valid_until, commercial_percent, political_percent, maximum_liability_minor, declare_within_days, report_within_days, reason,
		evidence_ids, recorded_by_kind, recorded_by_id, record_epoch, recorded_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::text::numeric,
		$10::text::numeric, $11::text::numeric, $12, $13, $14, $15, $16, $17, $18, $19)`, t, c, p.ID, e.Version, e.Terms == nil, e.From,
		optInstant(e.ValidFrom), optInstant(e.Until), commercial, political, liability, declare, report, nullable(e.By.Reason), e.EvidenceIDs, kind, by,
		epoch, at)
	return err
}

// buyerLimits returns the buyer limits w holds for on alias l, with their entries, in the order of tail.
func buyerLimits(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, w *listquery.Where, tail string) ([]insurance.BuyerLimit, error) {
	rows, err := exec.Query(ctx, `SELECT l.insured_limit_id, l.policy_id, l.party_id, l.currency, l.minor_units, l.currency_revision, l.owner_actor_id,
		coalesce(l.owner_team_id, '') FROM brant_stl.insured_buyer_limit l WHERE `+w.SQL()+tail, w.Args...)
	if err != nil {
		return nil, err
	}
	currencies := map[string]kernel.Currency{}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (insurance.BuyerLimit, error) {
		var l insurance.BuyerLimit
		var code string
		var units int16
		if err := row.Scan(&l.ID, &l.PolicyID, &l.PartyID, &code, &units, &l.CurrencyRevision, &l.OwnerActor, &l.OwnerTeam); err != nil {
			return l, err
		}
		var err error
		l.Currency, err = currency(code, units)
		currencies[l.ID] = l.Currency
		return l, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	entries, err := entriesOf(ctx, exec, sc, "insured_buyer_limit_version", "insured_limit_id", currencies, `coalesce(approved_minor, 0)::text,
		coalesce(max_term_days, 0), payment_modes, coalesce(approval_number, ''), coalesce(conditions, '')`,
		func() ([]any, func(kernel.Currency) (insurance.LimitTerms, error)) {
			var x insurance.LimitTerms
			var approved string
			return []any{&approved, &x.MaxTermDays, &x.PaymentModes, &x.ApprovalNumber, &x.Conditions}, func(c kernel.Currency) (insurance.LimitTerms, error) {
				var err error
				x.Approved, err = money(c, approved)
				return x, err
			}
		})
	for i := range out {
		out[i].Entries = entries[out[i].ID]
	}
	return out, err
}

// LoadBuyerLimit returns buyer limit id with its entries, or nil, its row read with lock.
func LoadBuyerLimit(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id, lock string) (*insurance.BuyerLimit, error) {
	var w listquery.Where
	w.Scope("l", sc)
	w.Add("l.insured_limit_id = " + w.Arg(id))
	return one(buyerLimits(ctx, exec, sc, &w, lock))
}

// LoadInsured returns buyer limit id with the policy it is under, both nil when there is none, their rows read with lock:
// the policy's first, as every command and CreditInsuranceGuard v1 lock them.
func LoadInsured(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id, lock string) (*insurance.Policy, *insurance.BuyerLimit, error) {
	l, err := LoadBuyerLimit(ctx, exec, sc, id, NoLock)
	if err != nil || l == nil {
		return nil, nil, err
	}
	p, err := LoadPolicy(ctx, exec, sc, l.PolicyID, lock)
	if err != nil || lock == NoLock {
		return p, l, err
	}
	l, err = LoadBuyerLimit(ctx, exec, sc, id, lock)
	return p, l, err
}

// BuyerLimitsOf returns the buyer limits under policy policyID, of customer partyID unless that is "", by ID.
func BuyerLimitsOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, policyID, partyID string) ([]insurance.BuyerLimit, error) {
	var w listquery.Where
	w.Scope("l", sc)
	equals(&w, [2]string{"l.policy_id", policyID}, [2]string{"l.party_id", partyID})
	return buyerLimits(ctx, exec, sc, &w, " ORDER BY l.insured_limit_id")
}

// SaveBuyerLimit writes the last entry of l, and l itself with its first.
func SaveBuyerLimit(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, l *insurance.BuyerLimit) error {
	t, c := ts(sc)
	e := l.Entries.Last()
	kind, by, epoch, at := fact(e.By)
	var err error
	if e.Version == 1 {
		_, err = exec.Exec(ctx, `INSERT INTO brant_stl.insured_buyer_limit (tenant_id, company_id, insured_limit_id, policy_id, party_id, currency,
			minor_units, currency_revision, row_version, owner_actor_id, owner_team_id, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 1,
			$9, $10, $11, $11)`, t, c, l.ID, l.PolicyID, l.PartyID, l.Currency.Code(), int16(l.Currency.MinorUnits()), l.CurrencyRevision, l.OwnerActor,
			team(l.OwnerTeam), at)
	} else {
		err = moveRoot(ctx, exec, sc, "insured_buyer_limit", "insured_limit_id", l.ID, e.Version, at)
	}
	if err != nil {
		return err
	}
	var approved, number, conditions *string
	var days *int
	var modes []string
	if x := e.Terms; x != nil {
		minor := x.Approved.MinorString()
		approved, days, modes, number, conditions = &minor, &x.MaxTermDays, x.PaymentModes, &x.ApprovalNumber, nullable(x.Conditions)
	}
	_, err = exec.Exec(ctx, `INSERT INTO brant_stl.insured_buyer_limit_version (tenant_id, company_id, insured_limit_id, version, ended, effective_from,
		valid_from, valid_until, approved_minor, max_term_days, payment_modes, approval_number, conditions, reason, evidence_ids, recorded_by_kind,
		recorded_by_id, record_epoch, recorded_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::text::numeric, $10, $11, $12, $13, $14, $15, $16, $17, $18,
		$19)`, t, c, l.ID, e.Version, e.Terms == nil, e.From, optInstant(e.ValidFrom), optInstant(e.Until), approved, days, modes, number, conditions,
		nullable(e.By.Reason), e.EvidenceIDs, kind, by, epoch, at)
	return err
}

// InsuredShipment is a shipment that left under a buyer limit and what of it is open: in the order's currency and in the
// limit's.
type InsuredShipment struct {
	insurance.Shipment
	Open, LimitOpen kernel.Money
}

const insuredShipmentColumns = `i.shipment_id, i.order_id, i.order_revision, i.party_id, i.insured_limit_id, i.limit_version, i.policy_id,
	i.policy_version, i.currency, i.minor_units, i.on_credit_minor::text, i.shipped_at`

// scanInsuredShipment reads insuredShipmentColumns and the columns after them into more.
func scanInsuredShipment(row pgx.Row, more ...any) (insurance.Shipment, error) {
	var s insurance.Shipment
	var code, onCredit string
	var units int16
	if err := row.Scan(append([]any{&s.ID, &s.OrderID, &s.OrderRevision, &s.PartyID, &s.LimitID, &s.LimitVersion, &s.PolicyID, &s.PolicyVersion, &code,
		&units, &onCredit, &s.ShippedAt}, more...)...); err != nil {
		return s, err
	}
	s.ShippedAt = kernel.Instant(s.ShippedAt)
	c, err := currency(code, units)
	if err == nil {
		s.OnCredit, err = money(c, onCredit)
	}
	return s, err
}

// LoadInsuredShipment returns what CreditInsuranceGuard v1 wrote of shipment id, nil when it left on no insured credit.
func LoadInsuredShipment(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) (*insurance.Shipment, error) {
	t, c := ts(sc)
	s, err := scanInsuredShipment(exec.QueryRow(ctx, `SELECT `+insuredShipmentColumns+` FROM brant_stl.insured_shipment i WHERE i.tenant_id = $1
		AND i.company_id = $2 AND i.shipment_id = $3`, t, c, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// InsuredShipments returns the shipments that left under buyer limit limitID, only shipmentID unless that is "", the last
// first, with what is open of each.
func InsuredShipments(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, limitID, shipmentID string) ([]InsuredShipment, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT `+insuredShipmentColumns+`, o.open_minor::text, i.limit_currency, i.limit_minor_units, o.limit_open_minor::text
		FROM brant_stl.insured_shipment i JOIN brant_stl.insured_open($1, $2, $3) o ON o.shipment_id = i.shipment_id
		WHERE i.tenant_id = $1 AND i.company_id = $2 AND i.shipment_id = coalesce($4, i.shipment_id)
		ORDER BY i.shipped_at DESC, i.shipment_id DESC`, t, c, limitID, nullable(shipmentID))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (InsuredShipment, error) {
		var s InsuredShipment
		var open, code, limitOpen string
		var units int16
		var err error
		if s.Shipment, err = scanInsuredShipment(row, &open, &code, &units, &limitOpen); err != nil {
			return s, err
		}
		limitCurrency, err := currency(code, units)
		if err != nil {
			return s, err
		}
		if s.Open, err = money(s.OnCredit.Currency(), open); err != nil {
			return s, err
		}
		s.LimitOpen, err = money(limitCurrency, limitOpen)
		return s, err
	})
}

// InsuredOpen returns what is open under buyer limit l, as CreditInsuranceGuard v1 counts it.
func InsuredOpen(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, l *insurance.BuyerLimit) (kernel.Money, error) {
	t, c := ts(sc)
	var open string
	if err := exec.QueryRow(ctx, `SELECT coalesce(sum(o.limit_open_minor), 0)::text FROM brant_stl.insured_open($1, $2, $3) o`, t, c, l.ID).
		Scan(&open); err != nil {
		return kernel.Money{}, err
	}
	return money(l.Currency, open)
}

// declarations returns the declarations w holds for on alias d and their shipments on i, with what was declared, in the
// order of tail.
func declarations(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, w *listquery.Where, tail string) ([]insurance.Declaration, error) {
	rows, err := exec.Query(ctx, `SELECT `+insuredShipmentColumns+`, d.status, d.row_version, d.time_zone, d.shipped_on, d.declare_by, d.overdue_from,
		d.owner_actor_id, coalesce(d.owner_team_id, ''), d.opened_by_kind, d.opened_by_id, d.open_epoch, d.opened_at, d.dismissed_by_kind,
		d.dismissed_by_id, d.dismiss_epoch, d.dismissed_at, coalesce(d.dismiss_reason, ''), d.dismiss_evidence
		FROM brant_stl.insurance_declaration d JOIN brant_stl.insured_shipment i ON i.tenant_id = d.tenant_id AND i.company_id = d.company_id
			AND i.shipment_id = d.shipment_id WHERE `+w.SQL()+tail, w.Args...)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (insurance.Declaration, error) {
		var d insurance.Declaration
		var zone, kind, by, reason string
		var epoch int64
		var opened time.Time
		var dKind, dBy *string
		var dEpoch *int64
		var dAt *time.Time
		var err error
		if d.Shipment, err = scanInsuredShipment(row, &d.Status, &d.Version, &zone, &d.ShippedOn, &d.DeclareBy, &d.OverdueFrom, &d.OwnerActor, &d.OwnerTeam,
			&kind, &by, &epoch, &opened, &dKind, &dBy, &dEpoch, &dAt, &reason, &d.DismissEvidence); err != nil {
			return d, err
		}
		d.OverdueFrom, d.Opened = kernel.Instant(d.OverdueFrom), frAct(kind, by, epoch, opened, "")
		if dKind != nil && dBy != nil && dEpoch != nil && dAt != nil {
			a := frAct(*dKind, *dBy, *dEpoch, *dAt, reason)
			d.Dismissed = &a
		}
		at[d.Shipment.ID] = len(at)
		d.Zone, err = time.LoadLocation(zone)
		return d, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	t, c := ts(sc)
	rows, err = exec.Query(ctx, `SELECT shipment_id, version, declared_on, declaration_number, amount_minor::text, coalesce(reason, ''), evidence_ids,
		recorded_by_kind, recorded_by_id, record_epoch, recorded_at FROM brant_stl.insurance_declaration_version WHERE tenant_id = $1 AND company_id = $2
		AND shipment_id = ANY($3) ORDER BY shipment_id, version`, t, c, slices.Collect(maps.Keys(at)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e insurance.Declared
		var id, amount, reason, kind, by string
		var epoch int64
		var recorded time.Time
		if err = rows.Scan(&id, &e.Version, &e.On, &e.Number, &amount, &reason, &e.EvidenceIDs, &kind, &by, &epoch, &recorded); err != nil {
			return nil, err
		}
		d := &out[at[id]]
		e.By = frAct(kind, by, epoch, recorded, reason)
		if e.Amount, err = money(d.Shipment.OnCredit.Currency(), amount); err != nil {
			return nil, err
		}
		d.Entries = append(d.Entries, e)
	}
	return out, rows.Err()
}

// LoadDeclaration returns the declaration of shipment id, or nil; forUpdate locks its row.
func LoadDeclaration(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, forUpdate bool) (*insurance.Declaration, error) {
	var w listquery.Where
	w.Scope("d", sc)
	w.Add("d.shipment_id = " + w.Arg(id))
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE OF d"
	}
	return one(declarations(ctx, exec, sc, &w, lock))
}

// InsertDeclaration writes a declaration just opened.
func InsertDeclaration(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, d *insurance.Declaration) error {
	t, c := ts(sc)
	kind, by, epoch, at := fact(d.Opened)
	_, err := exec.Exec(ctx, `INSERT INTO brant_stl.insurance_declaration (tenant_id, company_id, shipment_id, status, row_version, time_zone, shipped_on,
		declare_by, overdue_from, owner_actor_id, owner_team_id, opened_by_kind, opened_by_id, open_epoch, opened_at, updated_at) VALUES ($1, $2, $3, $4,
		$5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15)`, t, c, d.Shipment.ID, d.Status, d.Version, d.Zone.String(), d.ShippedOn, d.DeclareBy,
		d.OverdueFrom, d.OwnerActor, team(d.OwnerTeam), kind, by, epoch, at)
	return err
}

// SaveDeclaration writes what moved d last: what was declared, or its dismissal.
func SaveDeclaration(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, d *insurance.Declaration) error {
	t, c := ts(sc)
	var kind, by, reason *string
	var epoch *int64
	var at *time.Time
	if a := d.Dismissed; a != nil {
		k := string(a.By.Kind)
		kind, by, reason, epoch, at = &k, &a.By.ID, &a.Reason, &a.Epoch, &a.At
	}
	tag, err := exec.Exec(ctx, `UPDATE brant_stl.insurance_declaration SET status = $4, row_version = $5, dismissed_by_kind = $6, dismissed_by_id = $7,
		dismiss_epoch = $8, dismissed_at = $9, dismiss_reason = $10, dismiss_evidence = $11, updated_at = $12 WHERE tenant_id = $1 AND company_id = $2
		AND shipment_id = $3 AND row_version = $5 - 1`, t, c, d.Shipment.ID, d.Status, d.Version, kind, by, epoch, at, reason, d.DismissEvidence, d.Changed())
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrConflict
	}
	if err != nil || d.Dismissed != nil {
		return err
	}
	e := d.Entries[len(d.Entries)-1]
	rKind, rBy, rEpoch, rAt := fact(e.By)
	_, err = exec.Exec(ctx, `INSERT INTO brant_stl.insurance_declaration_version (tenant_id, company_id, shipment_id, version, declared_on,
		declaration_number, amount_minor, reason, evidence_ids, recorded_by_kind, recorded_by_id, record_epoch, recorded_at) VALUES ($1, $2, $3, $4, $5, $6,
		$7::text::numeric, $8, $9, $10, $11, $12, $13)`, t, c, d.Shipment.ID, e.Version, e.On, e.Number, e.Amount.MinorString(), nullable(e.By.Reason),
		e.EvidenceIDs, rKind, rBy, rEpoch, rAt)
	return err
}

// OverdueInstallment is an installment past its due date with something of it unpaid.
type OverdueInstallment struct {
	StatementID, StageID, Amount, Open string // amounts in minor units
	DueAt                              time.Time
}

// OverdueOnCredit returns the installments of the standing sales statements that settle shipment shipmentID which fell due
// before now, are on a stage on credit or beyond the plan, and are not paid in full.
func OverdueOnCredit(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, shipmentID string, now time.Time) ([]OverdueInstallment, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT x.statement_id, x.stage_id, x.amount_minor::text, x.open_minor::text, x.due_at
		FROM (SELECT n.statement_id, coalesce(n.stage_id, '') AS stage_id, n.seq, n.amount_minor, n.due_at, n.amount_minor
				- (SELECT coalesce(sum(a.amount_minor), 0) FROM brant_stl.application a WHERE a.tenant_id = n.tenant_id AND a.company_id = n.company_id
					AND a.statement_id = n.statement_id AND a.installment_seq = n.seq AND a.status = 'applied') AS open_minor
			FROM brant_stl.settlement_installment n
			JOIN brant_stl.settlement_statement s ON s.tenant_id = n.tenant_id AND s.company_id = n.company_id AND s.statement_id = n.statement_id
			JOIN brant_stl.insured_shipment i ON i.tenant_id = n.tenant_id AND i.company_id = n.company_id AND i.shipment_id = $3
			WHERE n.tenant_id = $1 AND n.company_id = $2 AND s.kind = 'sales' AND s.status = 'confirmed' AND n.due_at < $4
				AND (n.stage_id IS NULL OR brant_stl.stage_on_credit(n.stage_trigger, n.release_control, i.documents_secured))
				AND n.statement_id IN (SELECT l.statement_id FROM brant_stl.settlement_line l WHERE l.tenant_id = $1 AND l.company_id = $2
					AND l.source_kind = 'shipment_line' AND l.source_id = $3 AND l.status = 'settled')) x
		WHERE x.open_minor > 0 ORDER BY x.due_at, x.statement_id, x.seq`, t, c, shipmentID, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (OverdueInstallment, error) {
		var o OverdueInstallment
		err := row.Scan(&o.StatementID, &o.StageID, &o.Amount, &o.Open, &o.DueAt)
		o.DueAt = kernel.Instant(o.DueAt)
		return o, err
	})
}

// stands adds that a root of alias, whose entries are in table under key, stands in state at now and that its terms, as
// Entries.Shown shows them then, are valid until before ending, each when it is set.
func stands(w *listquery.Where, alias, table, key, state string, ending *time.Time, now time.Time) {
	if state == "" && ending == nil {
		return
	}
	of := ` FROM brant_stl.` + table + ` e WHERE e.tenant_id = ` + alias + `.tenant_id AND e.company_id = ` + alias + `.company_id AND e.` + key + ` = ` +
		alias + `.` + key
	at := w.Arg(now) + `::timestamptz`
	if state != "" {
		w.Add(`coalesce((SELECT brant_stl.insurance_state(e.ended, e.valid_until, ` + at + `)` + of + ` AND e.effective_from <= ` + at + `
			ORDER BY e.version DESC LIMIT 1), 'not_yet_valid') = ` + w.Arg(state))
	}
	if ending != nil {
		w.Add(`(SELECT e.valid_until` + of + ` AND NOT e.ended ORDER BY e.effective_from <= ` + at + ` DESC,
			CASE WHEN e.effective_from <= ` + at + ` THEN -e.version ELSE e.version END LIMIT 1) < ` + w.Arg(*ending))
	}
}

// ListPolicies returns the policies of the scope q keeps at now, the last recorded or ended first.
func ListPolicies(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.InsurancePolicyListQuery, now time.Time,
	s listquery.Sight) ([]insurance.Policy, error) {
	var w listquery.Where
	w.Scope("p", sc)
	stands(&w, "p", "credit_insurance_policy_version", "policy_id", q.State, q.Ending(), now)
	w.Contains(q.Search, "p.policy_id", "p.policy_number", "p.insurer_party_id", "p.insurer_name")
	w.After(s, "p.updated_at", "p.policy_id")
	return policies(ctx, exec, sc, &w, " ORDER BY p.updated_at DESC, p.policy_id DESC LIMIT "+w.Arg(s.Limit))
}

// ListBuyerLimits returns the buyer limits of the scope q keeps at now, the last recorded or ended first.
func ListBuyerLimits(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.BuyerLimitListQuery, now time.Time,
	s listquery.Sight) ([]insurance.BuyerLimit, error) {
	var w listquery.Where
	w.Scope("l", sc)
	w.Is("l.policy_id", q.PolicyID)
	w.Is("l.party_id", q.PartyID)
	stands(&w, "l", "insured_buyer_limit_version", "insured_limit_id", q.State, q.Ending(), now)
	w.Contains(q.Search, "l.insured_limit_id", "l.party_id", `(SELECT string_agg(e.approval_number, ' ') FROM brant_stl.insured_buyer_limit_version e
		WHERE e.tenant_id = l.tenant_id AND e.company_id = l.company_id AND e.insured_limit_id = l.insured_limit_id)`)
	w.After(s, "l.updated_at", "l.insured_limit_id")
	return buyerLimits(ctx, exec, sc, &w, " ORDER BY l.updated_at DESC, l.insured_limit_id DESC LIMIT "+w.Arg(s.Limit))
}

// ListDeclarations returns the declarations of the scope that s sees and q keeps at now, the last changed first.
func ListDeclarations(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.DeclarationListQuery, now time.Time,
	s listquery.Sight) ([]insurance.Declaration, error) {
	var w listquery.Where
	w.Scope("d", sc)
	w.Is("i.party_id", q.PartyID)
	w.Is("i.order_id", q.OrderID)
	switch q.State {
	case insurance.DeclarationOpen:
		w.Add("d.status = 'open' AND d.overdue_from > " + w.Arg(now))
	case insurance.StateOverdue:
		w.Add("d.status = 'open' AND d.overdue_from <= " + w.Arg(now))
	default:
		w.Is("d.status", q.State)
	}
	if due := q.Due(); due != nil {
		w.Add("d.declare_by < " + w.Arg(*due))
	}
	w.Contains(q.Search, "d.shipment_id", "i.order_id", `(SELECT string_agg(e.declaration_number, ' ') FROM brant_stl.insurance_declaration_version e
		WHERE e.tenant_id = d.tenant_id AND e.company_id = d.company_id AND e.shipment_id = d.shipment_id)`)
	w.Sees(s, "d.owner_actor_id", "d.owner_team_id")
	w.After(s, "d.updated_at", "d.shipment_id")
	return declarations(ctx, exec, sc, &w, " ORDER BY d.updated_at DESC, d.shipment_id DESC LIMIT "+w.Arg(s.Limit))
}
