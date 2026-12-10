package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// MovementFilter narrows a list of movements; an empty member does not narrow. Kind is one kind,
// Kinds those of a document type: both set, a movement is of both. From and Until bound at, From
// included; nil does not bound (any instant does, the zero instant included).
type MovementFilter struct {
	Kind                                  string
	Kinds                                 []string
	Number, SKU, Location, Batch, Custody string
	SourceKind, SourceID, Search          string
	From, Until                           *time.Time
}

// MovementListRow is one movement of a list: the stored row.
type MovementListRow struct {
	ID, Number, Kind, SKU, Location, Batch, Custody, Quantity, UnitID string
	SourceKind, SourceID, SourceLine, Reason, ActorKind, ActorID      string
	OwnerActor                                                        string
	UnitRevision                                                      int64
	At                                                                time.Time
}

// ListMovementRows returns the movements of the scope the caller sees, in (at, movement_id)
// descending order (index stock_movement_listing, 000003), without locks. A movement is seen through
// its owner, whatever the owner of its balance (the owner's decision of 2026-12-10). The filter's
// members narrow when set: the balance key by stock_movement_of_balance, the
// source by stock_movement_of_source (000003), the number by stock_movement_number (000002); search
// matches the ID or the number.
func ListMovementRows(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f MovementFilter, s listquery.Sight) ([]MovementListRow, error) {
	var w listquery.Where
	w.Scope("m", scope)
	if len(f.Kinds) != 0 {
		w.Add("m.kind = ANY(" + w.Arg(f.Kinds) + ")")
	}
	for _, c := range []struct{ column, value string }{{"m.kind", f.Kind}, {"m.number", f.Number}, {"m.sku_id", f.SKU}, {"m.location_id", f.Location},
		{"m.batch_id", f.Batch}, {"m.custody_kind", f.Custody}, {"m.source_kind", f.SourceKind}, {"m.source_id", f.SourceID}} {
		if c.value != "" {
			w.Add(c.column + " = " + w.Arg(c.value))
		}
	}
	if f.From != nil {
		w.Add("m.at >= " + w.Arg(*f.From))
	}
	if f.Until != nil {
		w.Add("m.at < " + w.Arg(*f.Until))
	}
	if f.Search != "" {
		w.Contains(f.Search, "m.movement_id", "m.number")
	}
	w.Sees(s, "m.owner_actor_id", "m.owner_team_id")
	w.After(s, "m.at", "m.movement_id")
	rows, err := exec.Query(ctx, `SELECT m.movement_id, coalesce(m.number, ''), m.kind, m.sku_id, m.location_id, m.batch_id, m.custody_kind,
		trim_scale(m.quantity)::text, m.unit_id, m.unit_revision, coalesce(m.source_kind, ''), coalesce(m.source_id, ''),
		coalesce(m.source_line_id, ''), coalesce(m.reason, ''), m.actor_kind, m.actor_id, m.owner_actor_id, m.at
		FROM brant_stk.stock_movement m
		WHERE `+w.SQL()+` ORDER BY m.at DESC, m.movement_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (MovementListRow, error) {
		var r MovementListRow
		err := row.Scan(&r.ID, &r.Number, &r.Kind, &r.SKU, &r.Location, &r.Batch, &r.Custody, &r.Quantity, &r.UnitID, &r.UnitRevision,
			&r.SourceKind, &r.SourceID, &r.SourceLine, &r.Reason, &r.ActorKind, &r.ActorID, &r.OwnerActor, &r.At)
		r.At = kernel.Instant(r.At)
		return r, err
	})
}

// MovementLayer is the cost layer an inbound movement opened.
type MovementLayer struct {
	ID, Currency, Basis, Original, Remaining string
	MinorUnits                               int
	UnitCostMinor                            int64
	ReceivedAt                               time.Time
}

// LayerOf returns the cost layer movement id opened, or nil when it opened none (an outbound movement).
func LayerOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*MovementLayer, error) {
	tenant, company := scope2(scope)
	var l MovementLayer
	var minor int16
	err := exec.QueryRow(ctx, `SELECT layer_id, currency, minor_units, unit_cost_minor, trim_scale(price_basis_qty)::text,
		trim_scale(original_qty)::text, trim_scale(remaining_qty)::text, received_at
		FROM brant_stk.cost_layer WHERE tenant_id = $1 AND company_id = $2 AND movement_id = $3
		ORDER BY layer_id LIMIT 1`, tenant, company, id).
		Scan(&l.ID, &l.Currency, &minor, &l.UnitCostMinor, &l.Basis, &l.Original, &l.Remaining, &l.ReceivedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.MinorUnits, l.ReceivedAt = int(minor), kernel.Instant(l.ReceivedAt)
	return &l, nil
}

// MovementAllocation is one cost allocation of an outbound movement, with the minor units of its
// layer's currency and the inbound movement that opened the layer with that movement's owner, for the
// caller to decide whether it may name it.
type MovementAllocation struct {
	Allocation
	MinorUnits                                       int
	LayerMovementID, LayerOwnerActor, LayerOwnerTeam string
}

// AllocationsOf returns the cost allocations of outbound movement id in FIFO order (the layers'
// received_at, then layer_id), none for an inbound movement.
func AllocationsOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) ([]MovementAllocation, error) {
	tenant, company := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT a.allocation_id, a.layer_id, trim_scale(a.quantity)::text, a.amount_minor, a.currency, l.minor_units,
		l.movement_id, r.owner_actor_id, coalesce(r.owner_team_id, '')
		FROM brant_stk.cost_allocation a
		JOIN brant_stk.cost_layer l ON l.tenant_id = a.tenant_id AND l.company_id = a.company_id AND l.layer_id = a.layer_id
		JOIN brant_stk.stock_movement r ON r.tenant_id = l.tenant_id AND r.company_id = l.company_id AND r.movement_id = l.movement_id
		WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.issue_movement_id = $3
		ORDER BY l.received_at, l.layer_id`, tenant, company, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MovementAllocation
	for rows.Next() {
		a := MovementAllocation{Allocation: Allocation{MovementID: id}}
		var qty string
		var minor int16
		if err = rows.Scan(&a.ID, &a.LayerID, &qty, &a.AmountMinor, &a.Currency, &minor, &a.LayerMovementID, &a.LayerOwnerActor,
			&a.LayerOwnerTeam); err != nil {
			return nil, err
		}
		a.MinorUnits = int(minor)
		if a.Quantity, err = parseQty(qty); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
