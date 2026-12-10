package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/clm/api"
	"go.idp.xyz/idp-brant/internal/contexts/clm/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListClaims returns a page of the claims the caller sees, audited as claim.list (api/lists.go). A
// claim is in it exactly when claim.get shows it to the caller: its owner within the caller's data
// scope, in the query. A query that fails validation is refused and audited.
func (s Service) ListClaims(ctx context.Context, q api.ClaimListQuery) (api.ClaimPage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, api.CommandListClaims, "", rej.Code); aerr != nil {
				return api.ClaimPage{}, errors.Join(err, aerr)
			}
		}
		return api.ClaimPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	out := api.ClaimPage{Claims: []api.ClaimSummary{}}
	err := s.Ledger.Read(ctx, api.CommandListClaims, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListClaims(ctx, exec, scopeOf(ctx), postgres.ClaimFilter{Status: q.Status, OrderID: q.OrderID, CustomerID: q.CustomerID,
			ShipmentID: q.ShipmentID, Number: q.Number, Search: q.Search},
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].OpenedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			out.Claims = append(out.Claims, api.ClaimSummary{ClaimID: r.ID, Number: r.Number, Status: r.Status, RowVersion: r.RowVersion,
				OrderID: r.OrderID, CustomerID: r.CustomerID, ShipmentID: r.ShipmentID, ShipmentLineID: r.LineID, OrderLineID: r.OrderLineID,
				SkuID: r.SkuID, ShippedQuantity: r.Shipped, UnitID: r.UnitID, Currency: r.Currency, MinorUnits: r.MinorUnits, Reason: r.Reason, RemedyKind: r.RemedyKind,
				RemedyAmountMinor: r.RemedyAmount, OpenedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.OpenedKind), ID: r.OpenedID},
				OwnerActorID: r.OwnerActor, OpenedAt: r.OpenedAt, ClosedAt: r.ClosedAt})
		}
		return nil
	})
	if err != nil {
		return api.ClaimPage{}, err
	}
	return out, nil
}
