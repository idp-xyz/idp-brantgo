package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// movementSeen reports whether d's actor sees movement m: its own owner (as Visible decides for the
// stored result of the command that recorded it), or the owner of its balance (as ListMovements
// decides for the movements of a balance). ListMovementRows applies the same rule in SQL.
func movementSeen(ctx context.Context, exec bentopg.Executor, d authorization.Decision, m *postgres.Movement) (bool, error) {
	if d.Sees(m.OwnerActor, m.OwnerTeam) {
		return true, nil
	}
	b, err := postgres.LoadBalance(ctx, exec, scope(ctx), m.Key, postgres.NoLock)
	return err == nil && b != nil && d.Sees(b.OwnerActor, b.OwnerTeam), err
}

// GetMovement returns one movement the actor sees, with its cost, audited as stock.movement.get.
// A movement the actor does not see is NOT_FOUND, as a missing one. Like the other reads it answers
// whether the company has enabled STK or not: what was recorded stays readable.
func (s Service) GetMovement(ctx context.Context, id string) (api.MovementDetail, error) {
	if !kernel.ValidIdentifier(id) {
		return api.MovementDetail{}, kernel.Reject(kernel.CodeSchemaInvalid, "/movement_id", "")
	}
	var view api.MovementDetail
	err := s.Ledger.Read(ctx, api.CommandGetMovement, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		m, err := postgres.LoadMovement(ctx, exec, scope(ctx), id)
		if err != nil {
			return err
		}
		seen := false
		if m != nil {
			if seen, err = movementSeen(ctx, exec, d, m); err != nil {
				return err
			}
		}
		if !seen {
			return kernel.Reject(kernel.CodeNotFound, "/movement_id", "")
		}
		view = api.MovementDetail{MovementID: m.ID, Number: m.Number, Kind: m.Kind, SkuID: m.Key.SKU, LocationID: m.Key.Location,
			BatchID: m.Key.Batch, CustodyKind: m.Key.Custody, Quantity: textDec(m.Quantity), UnitID: m.UnitID, UnitRevision: m.UnitRev,
			SourceKind: m.SourceKind, SourceID: m.SourceID, SourceLineID: m.SourceLine, Reason: m.Reason,
			RecordedBy: kernel.ActorRef{Kind: kernel.ActorKind(m.ActorKind), ID: m.ActorID}, OwnerActorID: m.OwnerActor, At: m.At}
		layer, err := postgres.LayerOf(ctx, exec, scope(ctx), id)
		if err != nil {
			return err
		}
		if layer != nil {
			view.CostLayer = &api.MovementCostLayer{LayerID: layer.ID, Currency: layer.Currency, MinorUnits: layer.MinorUnits,
				UnitCostMinor: layer.UnitCostMinor, PriceBasisQuantity: layer.Basis, OriginalQuantity: layer.Original,
				RemainingQuantity: layer.Remaining, ReceivedAt: layer.ReceivedAt}
		}
		allocations, err := postgres.AllocationsOf(ctx, exec, scope(ctx), id)
		if err != nil || len(allocations) == 0 {
			return err
		}
		var total int64
		for _, a := range allocations {
			view.Allocations = append(view.Allocations, api.MovementAllocation{LayerID: a.LayerID, Quantity: textDec(a.Quantity),
				AmountMinor: a.AmountMinor, Currency: a.Currency, MinorUnits: a.MinorUnits})
			total += a.AmountMinor
		}
		view.TotalCostMinor = &total
		return nil
	})
	return view, err
}

// ListMovementPage returns a page of the movements the actor sees, audited as stock.movement.list
// (api/lists.go). A movement is in it exactly when GetMovement shows it to the caller. A query that
// fails validation is refused and audited.
func (s Service) ListMovementPage(ctx context.Context, q api.MovementListQuery) (api.MovementPage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, api.CommandListMovements, "", rej.Code); aerr != nil {
				return api.MovementPage{}, errors.Join(err, aerr)
			}
		}
		return api.MovementPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.MovementFilter{Kind: q.Kind, Kinds: api.MovementDocuments[q.DocumentType], Number: q.Number, SKU: q.SkuID,
		Location: q.LocationID, Batch: q.BatchID, Custody: q.CustodyKind, SourceKind: q.SourceKind, SourceID: q.SourceID, Search: q.Search}
	f.From, f.Until = q.Period()
	out := api.MovementPage{Movements: []api.MovementSummary{}}
	err := s.Ledger.Read(ctx, api.CommandListMovements, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListMovementRows(ctx, exec, scope(ctx), f,
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].At, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			out.Movements = append(out.Movements, api.MovementSummary{MovementID: r.ID, Number: r.Number, Kind: r.Kind, SkuID: r.SKU,
				LocationID: r.Location, BatchID: r.Batch, CustodyKind: r.Custody, Quantity: r.Quantity, UnitID: r.UnitID,
				UnitRevision: r.UnitRevision, SourceKind: r.SourceKind, SourceID: r.SourceID, SourceLineID: r.SourceLine, Reason: r.Reason,
				RecordedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.ActorKind), ID: r.ActorID}, OwnerActorID: r.OwnerActor, At: r.At})
		}
		return nil
	})
	if err != nil {
		return api.MovementPage{}, err
	}
	return out, nil
}
