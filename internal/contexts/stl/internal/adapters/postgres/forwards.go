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
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fxforward"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Forward exchange contracts (migrations/stl/000019_stl_fx_forwards.sql). What was delivered under one are the fund records
// of kind fx_conversion that name it.

// forwards returns the contracts w holds for on alias f, with their lists of orders and close-outs, in the order of tail,
// which may lock their own rows.
func forwards(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, w *listquery.Where, tail string) ([]fxforward.Contract, error) {
	rows, err := exec.Query(ctx, `SELECT f.forward_id, f.contract_number, coalesce(f.bank_account_id, ''), coalesce(f.bank_account_revision, 0),
		coalesce(f.bank_name, ''), f.sold_currency, f.sold_minor_units, f.sold_currency_revision, f.sold_minor::text, f.bought_currency,
		f.bought_minor_units, f.bought_currency_revision, f.rate::text, f.trade_date, f.deliver_from, f.deliver_until, f.time_zone, f.evidence_ids,
		f.row_version, coalesce(f.owner_team_id, ''), f.recorded_by_kind, f.recorded_by_id, f.record_epoch, f.recorded_at,
		(SELECT coalesce(sum(d.sold_minor), 0) FROM brant_stl.fund_record d WHERE d.tenant_id = f.tenant_id AND d.company_id = f.company_id
			AND d.fx_forward_id = f.forward_id AND d.status <> 'reversed')::text
		FROM brant_stl.fx_forward f WHERE `+w.SQL()+tail, w.Args...)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (fxforward.Contract, error) {
		var x fxforward.Contract
		var soldCode, sold, boughtCode, rate, zone, kind, by, delivered string
		var soldUnits, boughtUnits int16
		var epoch int64
		var recorded time.Time
		if err := row.Scan(&x.ID, &x.Number, &x.Bank.AccountID, &x.Bank.AccountRevision, &x.Bank.Name, &soldCode, &soldUnits, &x.SoldRevision, &sold,
			&boughtCode, &boughtUnits, &x.BoughtRevision, &rate, &x.Traded, &x.From, &x.Until, &zone, &x.EvidenceIDs, &x.Version, &x.OwnerTeam, &kind, &by,
			&epoch, &recorded, &delivered); err != nil {
			return x, err
		}
		x.Recorded = frAct(kind, by, epoch, recorded, "")
		at[x.ID] = len(at)
		c, err := currency(soldCode, soldUnits)
		if err != nil {
			return x, err
		}
		if x.Bought, err = currency(boughtCode, boughtUnits); err != nil {
			return x, err
		}
		if x.Sold, err = money(c, sold); err != nil {
			return x, err
		}
		if x.Delivered, err = money(c, delivered); err != nil {
			return x, err
		}
		if x.Rate, err = kernel.ParseDecimal(rate, rateFormat); err != nil {
			return x, err
		}
		x.Zone, err = time.LoadLocation(zone)
		return x, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	t, c := ts(sc)
	ids := slices.Collect(maps.Keys(at))
	rows, err = exec.Query(ctx, `SELECT a.forward_id, a.version, coalesce(a.reason, ''), a.assigned_by_kind, a.assigned_by_id, a.assign_epoch, a.assigned_at,
		coalesce((SELECT array_agg(o.order_id ORDER BY o.order_id) FROM brant_stl.fx_forward_order o WHERE o.tenant_id = a.tenant_id
			AND o.company_id = a.company_id AND o.forward_id = a.forward_id AND o.version = a.version), '{}'),
		coalesce((SELECT array_agg(o.amount_minor::text ORDER BY o.order_id) FROM brant_stl.fx_forward_order o WHERE o.tenant_id = a.tenant_id
			AND o.company_id = a.company_id AND o.forward_id = a.forward_id AND o.version = a.version), '{}')
		FROM brant_stl.fx_forward_assignment a WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.forward_id = ANY($3)
		ORDER BY a.forward_id, a.version`, t, c, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a fxforward.Assignment
		var id, reason, kind, by string
		var epoch int64
		var assigned time.Time
		var orders, amounts []string
		if err = rows.Scan(&id, &a.Version, &reason, &kind, &by, &epoch, &assigned, &orders, &amounts); err != nil {
			return nil, err
		}
		x := &out[at[id]]
		a.By = frAct(kind, by, epoch, assigned, reason)
		for i, o := range orders {
			m, err := money(x.Sold.Currency(), amounts[i])
			if err != nil {
				return nil, err
			}
			a.Orders = append(a.Orders, fxforward.Hedge{OrderID: o, Amount: m})
		}
		x.Assignments = append(x.Assignments, a)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = exec.Query(ctx, `SELECT forward_id, seq, amount_minor::text, gain_loss_minor::text, evidence_ids, reason, closed_by_kind, closed_by_id,
		close_epoch, closed_at FROM brant_stl.fx_forward_close_out WHERE tenant_id = $1 AND company_id = $2 AND forward_id = ANY($3)
		ORDER BY forward_id, seq`, t, c, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o fxforward.CloseOut
		var id, amount, gain, reason, kind, by string
		var epoch int64
		var closed time.Time
		if err = rows.Scan(&id, &o.Seq, &amount, &gain, &o.EvidenceIDs, &reason, &kind, &by, &epoch, &closed); err != nil {
			return nil, err
		}
		x := &out[at[id]]
		o.By = frAct(kind, by, epoch, closed, reason)
		if o.Amount, err = money(x.Sold.Currency(), amount); err != nil {
			return nil, err
		}
		if o.GainLoss, err = money(x.Bought, gain); err != nil {
			return nil, err
		}
		x.CloseOuts = append(x.CloseOuts, o)
	}
	return out, rows.Err()
}

// LoadForward returns contract id, or nil. With forUpdate its row is locked first, so that what was delivered under it is
// what the transactions before this one left.
func LoadForward(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, forUpdate bool) (*fxforward.Contract, error) {
	if forUpdate {
		t, c := ts(sc)
		if _, err := exec.Exec(ctx, `SELECT 1 FROM brant_stl.fx_forward WHERE tenant_id = $1 AND company_id = $2 AND forward_id = $3 FOR UPDATE`, t, c,
			id); err != nil {
			return nil, err
		}
	}
	var w listquery.Where
	w.Scope("f", sc)
	w.Add("f.forward_id = " + w.Arg(id))
	return one(forwards(ctx, exec, sc, &w, ""))
}

// ForwardByNumber returns the contract of bank b with number, "" when there is none.
func ForwardByNumber(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, b fxforward.Bank, number string) (string, error) {
	t, c := ts(sc)
	var id string
	err := exec.QueryRow(ctx, `SELECT forward_id FROM brant_stl.fx_forward WHERE tenant_id = $1 AND company_id = $2
		AND coalesce(bank_account_id, '') = $3 AND coalesce(bank_name, '') = $4 AND contract_number = $5`, t, c, b.AccountID, b.Name, number).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// InsertForward writes a contract just recorded with the orders it hedges.
func InsertForward(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, x *fxforward.Contract) error {
	t, c := ts(sc)
	kind, by, epoch, at := fact(x.Recorded)
	if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.fx_forward (tenant_id, company_id, forward_id, contract_number, bank_account_id,
		bank_account_revision, bank_name, sold_currency, sold_minor_units, sold_currency_revision, sold_minor, bought_currency, bought_minor_units,
		bought_currency_revision, rate, trade_date, deliver_from, deliver_until, time_zone, evidence_ids, row_version, owner_actor_id, owner_team_id,
		recorded_by_kind, recorded_by_id, record_epoch, recorded_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::text::numeric, $12,
		$13, $14, $15::text::numeric, $16, $17, $18, $19, $20, 1, $22, $21, $23, $22, $24, $25, $25)`, t, c, x.ID, x.Number, nullable(x.Bank.AccountID),
		optInt64(x.Bank.AccountRevision), nullable(x.Bank.Name), x.Sold.Currency().Code(), int16(x.Sold.Currency().MinorUnits()), x.SoldRevision,
		x.Sold.MinorString(), x.Bought.Code(), int16(x.Bought.MinorUnits()), x.BoughtRevision, x.Rate.String(), x.Traded, x.From, x.Until, x.Zone.String(),
		x.EvidenceIDs, team(x.OwnerTeam), by, kind, epoch, at); err != nil {
		return err
	}
	return insertAssignment(ctx, exec, sc, x)
}

// insertAssignment writes the last list of orders of x.
func insertAssignment(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, x *fxforward.Contract) error {
	t, c := ts(sc)
	a := x.Assignments[len(x.Assignments)-1]
	kind, by, epoch, at := fact(a.By)
	if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.fx_forward_assignment (tenant_id, company_id, forward_id, version, order_count, reason,
		assigned_by_kind, assigned_by_id, assign_epoch, assigned_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, t, c, x.ID, a.Version, len(a.Orders),
		nullable(a.By.Reason), kind, by, epoch, at); err != nil {
		return err
	}
	for _, o := range a.Orders {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.fx_forward_order (tenant_id, company_id, forward_id, version, order_id, amount_minor)
			VALUES ($1, $2, $3, $4, $5, $6::text::numeric)`, t, c, x.ID, a.Version, o.OrderID, o.Amount.MinorString()); err != nil {
			return err
		}
	}
	return nil
}

// SaveAssignment writes the last list of orders of x and moves x to its version.
func SaveAssignment(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, x *fxforward.Contract) error {
	if err := moveRoot(ctx, exec, sc, "fx_forward", "forward_id", x.ID, x.Version, x.Changed()); err != nil {
		return err
	}
	return insertAssignment(ctx, exec, sc, x)
}

// SaveCloseOut writes the last close-out of x and moves x to its version.
func SaveCloseOut(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, x *fxforward.Contract) error {
	if err := moveRoot(ctx, exec, sc, "fx_forward", "forward_id", x.ID, x.Version, x.Changed()); err != nil {
		return err
	}
	t, c := ts(sc)
	o := x.CloseOuts[len(x.CloseOuts)-1]
	kind, by, epoch, at := fact(o.By)
	_, err := exec.Exec(ctx, `INSERT INTO brant_stl.fx_forward_close_out (tenant_id, company_id, forward_id, seq, amount_minor, gain_loss_minor, reason,
		evidence_ids, closed_by_kind, closed_by_id, close_epoch, closed_at) VALUES ($1, $2, $3, $4, $5::text::numeric, $6::text::numeric, $7, $8, $9, $10,
		$11, $12)`, t, c, x.ID, o.Seq, o.Amount.MinorString(), o.GainLoss.MinorString(), o.By.Reason, o.EvidenceIDs, kind, by, epoch, at)
	return err
}

// ForwardDeliveries returns the conversions under contract id, reversed ones included, in the order they were recorded.
func ForwardDeliveries(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) ([]*fr.FundRecord, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT `+fundColumns+` FROM brant_stl.fund_record WHERE tenant_id = $1 AND company_id = $2 AND fx_forward_id = $3
		ORDER BY recorded_at, fund_record_id`, t, c, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*fr.FundRecord, error) { return scanFund(row) })
}

// ListForwards returns the contracts of the scope that s sees and q keeps at now, the last changed first.
func ListForwards(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.FXForwardListQuery, now time.Time,
	s listquery.Sight) ([]fxforward.Contract, error) {
	var w listquery.Where
	w.Scope("f", sc)
	w.Is("f.bank_account_id", q.BankAccountID)
	w.Is("f.sold_currency", q.SoldCurrency)
	if q.State != "" {
		// fxforward.Contract.State, on the day it is in the contract's time zone.
		day := "(" + w.Arg(now) + "::timestamptz AT TIME ZONE f.time_zone)::date"
		w.Add(`(CASE WHEN brant_stl.fx_forward_left(f.tenant_id, f.company_id, f.forward_id) = 0 THEN CASE WHEN EXISTS (SELECT 1
				FROM brant_stl.fx_forward_close_out c WHERE c.tenant_id = f.tenant_id AND c.company_id = f.company_id AND c.forward_id = f.forward_id)
				THEN 'closed_out' ELSE 'delivered' END
			WHEN ` + day + ` < f.deliver_from THEN 'pending' WHEN ` + day + ` > f.deliver_until THEN 'lapsed' ELSE 'deliverable' END) = ` + w.Arg(q.State))
	}
	if before := q.Delivered(); before != nil {
		w.Add("f.deliver_until < " + w.Arg(*before))
	}
	w.Contains(q.Search, "f.forward_id", "f.contract_number", "f.bank_name")
	w.Sees(s, "f.owner_actor_id", "f.owner_team_id")
	w.After(s, "f.updated_at", "f.forward_id")
	return forwards(ctx, exec, sc, &w, " ORDER BY f.updated_at DESC, f.forward_id DESC LIMIT "+w.Arg(s.Limit))
}

// OrderForwards returns the contracts of the scope that s sees and that hedge order orderID now, by ID.
func OrderForwards(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, orderID string, s listquery.Sight) ([]fxforward.Contract, error) {
	var w listquery.Where
	w.Scope("f", sc)
	w.Add(`EXISTS (SELECT 1 FROM brant_stl.fx_forward_order o WHERE o.tenant_id = f.tenant_id AND o.company_id = f.company_id
		AND o.forward_id = f.forward_id AND o.order_id = ` + w.Arg(orderID) + ` AND o.version = (SELECT max(a.version)
			FROM brant_stl.fx_forward_assignment a WHERE a.tenant_id = f.tenant_id AND a.company_id = f.company_id AND a.forward_id = f.forward_id))`)
	w.Sees(s, "f.owner_actor_id", "f.owner_team_id")
	return forwards(ctx, exec, sc, &w, " ORDER BY f.forward_id")
}
