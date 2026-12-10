package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// SubcontractFilter narrows a list of subcontracts; an empty member does not narrow.
type SubcontractFilter struct {
	Status, PlanID, FactoryID, OrderID, CommitmentID, Number, Search string
}

// SubcontractListRow is one subcontract of a list: the stored row, without its progress claims.
type SubcontractListRow struct {
	ID, Number, Status, PlanID, OperationID, FactoryID, SkuID, Quantity, UnitID string
	Currency, FeeMinor, CommitmentID, OrderID, OrderLineID, OwnerActor          string
	RowVersion, SpecRevision, UnitRevision                                      int64
	MinorUnits                                                                  int
	OpenedAt                                                                    time.Time
}

// ListSubcontracts returns the subcontracts of the scope the caller sees, in (opened_at,
// subcontract_id) descending order (index subcontract_order_listing, 000003), without locks. A
// subcontract is seen through its owner, as LoadSubcontract's caller decides it. The filter's
// members narrow when set: plan_id by index subcontract_order_plan (000001), number by
// subcontract_order_number (000002), the factory, the order and the commitment by the indexes of
// 000003; search matches the ID or the number.
func ListSubcontracts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f SubcontractFilter, s listquery.Sight) ([]SubcontractListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	for _, c := range []struct{ column, value string }{{"status", f.Status}, {"plan_id", f.PlanID}, {"factory_party_id", f.FactoryID},
		{"order_id", f.OrderID}, {"commitment_id", f.CommitmentID}, {"number", f.Number}} {
		if c.value != "" {
			w.Add(c.column + " = " + w.Arg(c.value))
		}
	}
	if f.Search != "" {
		w.Contains(f.Search, "subcontract_id", "number")
	}
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "opened_at", "subcontract_id")
	rows, err := exec.Query(ctx, `SELECT subcontract_id, coalesce(number, ''), status, row_version, plan_id, operation_id, factory_party_id,
		sku_id, spec_revision, quantity::text, unit_id, unit_revision, currency_code, minor_units, processing_fee_minor,
		coalesce(commitment_id, ''), order_id, order_line_id, owner_actor_id, opened_at
		FROM brant_mfg.subcontract_order WHERE `+w.SQL()+` ORDER BY opened_at DESC, subcontract_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SubcontractListRow, error) {
		var r SubcontractListRow
		var minor int16
		if err := row.Scan(&r.ID, &r.Number, &r.Status, &r.RowVersion, &r.PlanID, &r.OperationID, &r.FactoryID, &r.SkuID, &r.SpecRevision,
			&r.Quantity, &r.UnitID, &r.UnitRevision, &r.Currency, &minor, &r.FeeMinor, &r.CommitmentID, &r.OrderID, &r.OrderLineID,
			&r.OwnerActor, &r.OpenedAt); err != nil {
			return r, err
		}
		// The quantity as LoadSubcontract's caller states it: the exact decimal of the stored value.
		q, err := quantity(r.Quantity)
		if err != nil {
			return r, err
		}
		r.Quantity, r.MinorUnits, r.OpenedAt = Text(q), int(minor), kernel.Instant(r.OpenedAt)
		return r, nil
	})
}
