package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderresult"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads the web workbench still lacked in STL (api/workbench.go; indexes of the migration stl_read_lists), without locks.

// ListAccounts returns the order accounts of the scope the caller sees, each with the stages of its revision, in
// (updated_at, order_id) descending order (index order_account_listing; a customer's through order_account_of_party).
func ListAccounts(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.OrderAccountListQuery, s listquery.Sight) ([]*AccountRow, error) {
	var w listquery.Where
	w.Scope("a", sc)
	w.Is("a.party_id", q.PartyID)
	w.Is("a.order_id", q.OrderID)
	w.Is("a.status", q.Status)
	w.Contains(q.Search, "a.order_id")
	if q.Open {
		w.Add(`EXISTS (SELECT 1 FROM brant_stl.order_account_stage st WHERE st.tenant_id = a.tenant_id AND st.company_id = a.company_id
			AND st.order_id = a.order_id AND st.order_revision = a.order_revision AND st.amount_minor > (SELECT coalesce(sum(p.amount_minor), 0)
				FROM brant_stl.application p WHERE p.tenant_id = a.tenant_id AND p.company_id = a.company_id AND p.order_id = a.order_id
				AND p.stage_id = st.stage_id AND ` + standsOnStage + `))`)
	}
	w.Sees(s, "a.owner_actor_id", "a.owner_team_id")
	accounts, err := listquery.Rows(ctx, exec, &w, s, accountColumns, `brant_stl.order_account a`, "a.updated_at", "a.order_id", scanAccount)
	if err != nil {
		return nil, err
	}
	return accounts, loadStages(ctx, exec, sc, accounts...)
}

// planReviewDigest is what orders the reviews opened at one instant: a review has no ID of its own.
const planReviewDigest = `encode(sha256(convert_to(r.order_id || '/' || r.order_revision, 'UTF8')), 'hex')`

// PlanReviewRow is one payment plan review of a list and the ID it takes in the list's order.
type PlanReviewRow struct {
	api.PaymentPlanReviewSummary
	Digest string
}

// ListPlanReviews returns the payment plan reviews of the order accounts the caller sees, in (opened_at, digest)
// descending order. An order revised after its account was opened has them, one a revision: no index serves the order.
func ListPlanReviews(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.PaymentPlanReviewListQuery, s listquery.Sight) ([]PlanReviewRow, error) {
	var w listquery.Where
	w.Scope("r", sc)
	w.Is("r.order_id", q.OrderID)
	w.Is("r.status", q.Status)
	w.Sees(s, "a.owner_actor_id", "a.owner_team_id")
	return listquery.Rows(ctx, exec, &w, s, planReviewDigest+`, r.order_id, a.party_id, a.currency, a.version, r.order_revision, r.from_revision,
		r.responsible_role, r.status, r.version, (SELECT count(*) FROM brant_stl.payment_plan_review_item i WHERE i.tenant_id = r.tenant_id
			AND i.company_id = r.company_id AND i.order_id = r.order_id AND i.order_revision = r.order_revision), r.opened_by_kind, r.opened_by_id,
		r.opened_at, r.settled_by_kind, r.settled_by_id, r.settled_at, coalesce(r.superseded_by_revision, 0), r.superseded_at`,
		`brant_stl.payment_plan_review r JOIN brant_stl.order_account a ON a.tenant_id = r.tenant_id AND a.company_id = r.company_id
			AND a.order_id = r.order_id`, "r.opened_at", planReviewDigest, func(row pgx.CollectableRow) (PlanReviewRow, error) {
			var r PlanReviewRow
			var openedKind string
			var settledKind, settledID *string
			err := row.Scan(&r.Digest, &r.OrderID, &r.PartyID, &r.Currency, &r.AccountVersion, &r.OrderRevision, &r.FromRevision, &r.ResponsibleRole,
				&r.Status, &r.Version, &r.ItemCount, &openedKind, &r.OpenedBy.ID, listquery.At(&r.OpenedAt), &settledKind, &settledID,
				listquery.At(&r.SettledAt), &r.SupersededBy, listquery.At(&r.SupersededAt))
			r.OpenedBy.Kind = kernel.ActorKind(openedKind)
			if settledID != nil {
				r.SettledBy = &kernel.ActorRef{Kind: kernel.ActorKind(*settledKind), ID: *settledID}
			}
			return r, err
		})
}

// Moment is the instant a figure is asked for: the facts STL recorded after it do not count, nor the endings (an
// application unapplied or moved, a document reversed). Nil is now, whatever is recorded.
type Moment = *time.Time

// moment is m as an argument of w.
func moment(w *listquery.Where, m Moment) string {
	return "coalesce(" + w.Arg(m) + "::timestamptz, 'infinity')"
}

// The conditions that a fact stood at the moment at: an application (alias p) made and not yet ended, a statement (s)
// confirmed and not yet reversed, a fund record (alias) recorded and not yet reversed.
func applicationStood(at string) string {
	return `p.applied_at <= ` + at + ` AND (p.status = 'applied' OR p.updated_at > ` + at + `)`
}

func statementStood(at string) string {
	return `s.confirmed_at <= ` + at + ` AND (s.status = 'confirmed' OR EXISTS (SELECT 1 FROM brant_stl.settlement_reversal x
		WHERE x.tenant_id = s.tenant_id AND x.company_id = s.company_id AND x.statement_id = s.statement_id AND x.reversed_at > ` + at + `))`
}

func fundStood(alias, at string) string {
	return alias + `.recorded_at <= ` + at + ` AND (` + alias + `.status <> 'reversed' OR EXISTS (SELECT 1 FROM brant_stl.fund_reversal x
		WHERE x.tenant_id = ` + alias + `.tenant_id AND x.company_id = ` + alias + `.company_id AND x.fund_record_id = ` + alias + `.fund_record_id
		AND x.reversed_at > ` + at + `))`
}

// OpenInstallment is what is owed on an installment of a statement and what stands applied on it.
type OpenInstallment struct {
	CounterpartyID string
	settlement.Installment
	Applied kernel.Money
}

// OpenInstallments returns the installments of the statements of kind the caller sees that are not settled exactly:
// those of a statement that stood at the moment, with what stood applied on each (InstallmentApplied: a payable's
// confirmed adjustments are taken off its first installment). counterparty narrows when it is set.
func OpenInstallments(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, kind, counterparty string, m Moment, d listquery.Sight) ([]OpenInstallment, error) {
	var w listquery.Where
	w.Scope("s", sc)
	w.Is("s.kind", kind)
	w.Is("s.counterparty_id", counterparty)
	at := moment(&w, m)
	w.Add(statementStood(at))
	w.Sees(d, "s.owner_actor_id", "s.owner_team_id")
	w.Add(`i.amount_minor <> coalesce(p.applied, 0) + coalesce(j.adjusted, 0)`)
	t, c := w.Arg(string(sc.Tenant)), w.Arg(string(sc.Company))
	rows, err := exec.Query(ctx, `SELECT s.counterparty_id, s.currency, s.minor_units, i.seq, i.due_at, i.amount_minor::text,
			(coalesce(p.applied, 0) + coalesce(j.adjusted, 0))::text
		FROM brant_stl.settlement_statement s
		JOIN brant_stl.settlement_installment i ON i.tenant_id = s.tenant_id AND i.company_id = s.company_id AND i.statement_id = s.statement_id
		LEFT JOIN (SELECT p.statement_id, p.installment_seq, sum(p.amount_minor) AS applied FROM brant_stl.application p
			WHERE p.tenant_id = `+t+` AND p.company_id = `+c+` AND p.statement_id IS NOT NULL AND `+applicationStood(at)+`
			GROUP BY p.statement_id, p.installment_seq) p ON p.statement_id = i.statement_id AND p.installment_seq = i.seq
		LEFT JOIN (SELECT a.statement_id, sum(a.amount_minor) AS adjusted FROM brant_stl.payable_adjustment a
			WHERE a.tenant_id = `+t+` AND a.company_id = `+c+` AND a.status = 'confirmed' AND a.decided_at <= `+at+`
			GROUP BY a.statement_id) j ON j.statement_id = i.statement_id AND i.seq = 1
		WHERE `+w.SQL()+` ORDER BY s.currency, s.counterparty_id, i.due_at`, w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (OpenInstallment, error) {
		var o OpenInstallment
		var code, amount, applied string
		var units int16
		err := row.Scan(&o.CounterpartyID, &code, &units, &o.Seq, listquery.At(&o.DueAt), &amount, &applied)
		if err != nil {
			return o, err
		}
		cur, err := currency(code, units)
		if err != nil {
			return o, err
		}
		if o.Amount, err = money(cur, amount); err != nil {
			return o, err
		}
		o.Applied, err = money(cur, applied)
		return o, err
	})
}

// PartyAmount is an amount of a counterparty.
type PartyAmount struct {
	CounterpartyID string
	Amount         kernel.Money
}

func partyAmounts(ctx context.Context, exec bentopg.Executor, sql string, args []any) ([]PartyAmount, error) {
	rows, err := exec.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (PartyAmount, error) {
		var a PartyAmount
		var code, amount string
		var units int16
		err := row.Scan(&a.CounterpartyID, &code, &units, &amount)
		if err != nil {
			return a, err
		}
		cur, err := currency(code, units)
		if err != nil {
			return a, err
		}
		a.Amount, err = money(cur, amount)
		return a, err
	})
}

// UnappliedFunds returns, by counterparty and currency, what the fund records of kind the caller sees still have
// available (FundRecord.Available) at the moment: what the bank received with the resolved differences, less what
// stands applied from it and what refunds and returned remittances drew. counterparty narrows when it is set.
func UnappliedFunds(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, kind, counterparty string, m Moment, s listquery.Sight) ([]PartyAmount, error) {
	var w listquery.Where
	w.Scope("f", sc)
	w.Is("f.kind", kind)
	w.Is("f.counterparty_id", counterparty)
	at := moment(&w, m)
	w.Add(fundStood("f", at))
	w.Sees(s, "f.owner_actor_id", "f.owner_team_id")
	of := func(alias string) string {
		return alias + `.tenant_id = f.tenant_id AND ` + alias + `.company_id = f.company_id AND ` + alias + `.`
	}
	return partyAmounts(ctx, exec, `SELECT u.counterparty_id, u.currency, u.minor_units, sum(u.available)::text FROM (
		SELECT f.counterparty_id, f.currency, f.minor_units, f.received_minor
			+ (SELECT coalesce(sum(r.amount_minor), 0) FROM brant_stl.fund_difference_resolution r
				WHERE `+of("r")+`fund_record_id = f.fund_record_id AND r.resolved_at <= `+at+`)
			- (SELECT coalesce(sum(coalesce(p.source_amount_minor, p.amount_minor)), 0) FROM brant_stl.application p
				WHERE `+of("p")+`fund_record_id = f.fund_record_id AND `+applicationStood(at)+`)
			- (SELECT coalesce(sum(d.received_minor), 0) FROM brant_stl.fund_record d
				WHERE `+of("d")+`source_fund_record_id = f.fund_record_id AND d.kind <> 'fx_conversion' AND `+fundStood("d", at)+`) AS available
		FROM brant_stl.fund_record f WHERE `+w.SQL()+`) u
		WHERE u.available <> 0 GROUP BY u.counterparty_id, u.currency, u.minor_units`, w.Args)
}

// UnappliedCredits returns, by customer and currency, what the confirmed credit notes the caller sees still give at the
// moment (CreditNote.Rest) on statements that stood. counterparty narrows when it is set.
func UnappliedCredits(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, counterparty string, m Moment, d listquery.Sight) ([]PartyAmount, error) {
	var w listquery.Where
	w.Scope("n", sc)
	w.Is("n.status", settlement.CreditConfirmed)
	w.Is("s.counterparty_id", counterparty)
	at := moment(&w, m)
	w.Add(`n.decided_at <= ` + at)
	w.Add(statementStood(at))
	w.Sees(d, "n.owner_actor_id", "n.owner_team_id")
	return partyAmounts(ctx, exec, `SELECT u.counterparty_id, u.currency, u.minor_units, sum(u.rest)::text FROM (
		SELECT s.counterparty_id, n.currency, n.minor_units, n.amount_minor - (SELECT coalesce(sum(p.amount_minor), 0) FROM brant_stl.application p
			WHERE p.tenant_id = n.tenant_id AND p.company_id = n.company_id AND p.credit_note_id = n.credit_note_id AND `+applicationStood(at)+`) AS rest
		FROM brant_stl.credit_note n
		JOIN brant_stl.settlement_statement s ON s.tenant_id = n.tenant_id AND s.company_id = n.company_id AND s.statement_id = n.statement_id
		WHERE `+w.SQL()+`) u
		WHERE u.rest <> 0 GROUP BY u.counterparty_id, u.currency, u.minor_units`, w.Args)
}

// ClosedResult is a settled order result: when it was last closed and the confirmed figures of that closing.
type ClosedResult struct {
	ClosedAt time.Time
	orderresult.Total
}

// ClosedResults returns the order results that are settled and whose last closing falls in the period, of the orders
// f names (all of them with AllOrders), by that instant. customer keeps the orders whose account names it. A closing
// before S5R-D42 states no written-off cost: it had none.
func ClosedResults(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, f ResultFilter, customer string) ([]ClosedResult, error) {
	if !f.AllOrders && len(f.Orders) == 0 {
		return nil, nil
	}
	var w listquery.Where
	w.Scope("sn", sc)
	if !f.AllOrders {
		w.Add("sn.order_id = ANY(" + w.Arg(f.Orders) + ")")
	}
	within(&w, "sn.closed_at", f.ClosedFrom, f.ClosedUntil)
	w.Is("r.status", f.Status)
	w.Is("a.party_id", customer)
	w.Add(`NOT EXISTS (SELECT 1 FROM brant_stl.order_result_snapshot later WHERE later.tenant_id = sn.tenant_id
		AND later.company_id = sn.company_id AND later.order_id = sn.order_id AND later.seq > sn.seq)`)
	figure := func(name string) string { return `sn.content #>> '{Figures,Confirmed,` + name + `}'` }
	rows, err := exec.Query(ctx, `SELECT sn.closed_at, sn.currency, sn.minor_units, `+figure("NetSalesMinor")+`, `+figure("CreditsMinor")+`, `+
		figure("PurchaseCostMinor")+`, coalesce(nullif(`+figure("WriteOffCostMinor")+`, ''), '0'), `+figure("DirectChargesMinor")+`, `+
		figure("ResultMinor")+`
		FROM brant_stl.order_result_snapshot sn
		JOIN brant_stl.order_result r ON r.tenant_id = sn.tenant_id AND r.company_id = sn.company_id AND r.order_id = sn.order_id
		LEFT JOIN brant_stl.order_account a ON a.tenant_id = sn.tenant_id AND a.company_id = sn.company_id AND a.order_id = sn.order_id
		WHERE `+w.SQL()+` ORDER BY sn.closed_at`, w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ClosedResult, error) {
		r := ClosedResult{Total: orderresult.Total{Orders: 1}}
		var code string
		var units int16
		var minor [6]string
		err := row.Scan(listquery.At(&r.ClosedAt), &code, &units, &minor[0], &minor[1], &minor[2], &minor[3], &minor[4], &minor[5])
		if err != nil {
			return r, err
		}
		cur, err := currency(code, units)
		if err != nil {
			return r, err
		}
		for i, to := range []*kernel.Money{&r.NetSales, &r.Credits, &r.PurchaseCost, &r.WriteOffCost, &r.DirectCharges, &r.Result} {
			if *to, err = money(cur, minor[i]); err != nil {
				return r, err
			}
		}
		return r, nil
	})
}
