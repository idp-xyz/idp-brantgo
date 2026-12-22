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
		// Seen through its owner, as every read of a movement decides (the owner's decision of
		// 2026-12-10); one the caller does not see is answered as a missing one.
		if m == nil || !d.Sees(m.OwnerActor, m.OwnerTeam) {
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
			e := api.MovementAllocation{LayerID: a.LayerID, Quantity: textDec(a.Quantity), AmountMinor: a.AmountMinor, Currency: a.Currency,
				MinorUnits: a.MinorUnits}
			if d.Sees(a.LayerOwnerActor, a.LayerOwnerTeam) {
				e.LayerMovementID = a.LayerMovementID // a reference, and only to the movement the caller reads
			}
			view.Allocations = append(view.Allocations, e)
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

// ListBalances returns a page of the balances the actor sees, audited as stock.balance.list. Like the other reads it
// answers whether the company has enabled STK or not.
func (s Service) ListBalances(ctx context.Context, q api.BalanceListQuery) (api.BalancePage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListBalances, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.BalanceSummary, error) {
			return postgres.ListBalances(ctx, exec, scope(ctx), q, sight)
		}, func(b api.BalanceSummary) kernel.ListCursor {
			return postgres.BalanceCursor(api.BalanceKey{SkuID: b.SkuID, LocationID: b.LocationID, BatchID: b.BatchID, CustodyKind: b.CustodyKind}, b.UpdatedAt)
		})
	return api.BalancePage{Balances: rows, Next: next}, err
}

// ListReservations returns a page of the reservations the actor sees, audited as reservation.list.
func (s Service) ListReservations(ctx context.Context, q api.ReservationListQuery) (api.ReservationPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListReservations, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.ReservationSummary, error) {
			return postgres.ListReservations(ctx, exec, scope(ctx), q, sight)
		}, func(r api.ReservationSummary) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ReservationID}
		})
	return api.ReservationPage{Reservations: rows, Next: next}, err
}
