package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListShipments returns a page of the shipments the caller sees, most recently prepared first,
// audited as shipment.list (api/lists.go). A shipment is in it exactly when shipment.get shows it to
// the caller: its owner within the caller's data scope, in the query. A query that fails validation
// is refused and audited.
func (s Service) ListShipments(ctx context.Context, q api.ShipmentListQuery) (api.ShipmentPage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, api.CommandListShipments, "", rej.Code); aerr != nil {
				return api.ShipmentPage{}, errors.Join(err, aerr)
			}
		}
		return api.ShipmentPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.ShipmentFilter{Status: q.Status, Route: q.Route, OrderID: q.OrderID, CustomerID: q.CustomerID, CommitmentID: q.CommitmentID,
		DeliveryID: q.DeliveryID, ReleaseID: q.QualityReleaseID, Number: q.Number, Search: q.Search}
	f.From, f.Until = q.Period()
	var out api.ShipmentPage
	err := s.Ledger.Read(ctx, api.CommandListShipments, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListShipments(ctx, exec, scope(ctx), f,
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		out = api.ShipmentPage{Shipments: []api.ShipmentSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].PreparedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			out.Shipments = append(out.Shipments, api.ShipmentSummary{ShipmentID: r.ID, Number: r.Number, DocumentProfile: r.Profile, Status: r.Status,
				RowVersion: r.RowVersion, Route: r.Route, OrderID: r.OrderID, OrderRevision: r.OrderRevision, CustomerID: r.CustomerID,
				LineCount: r.LineCount, OwnerActorID: r.OwnerActor, PreparedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.PreparedKind), ID: r.PreparedID},
				PreparedAt: r.PreparedAt, ConfirmedAt: r.ConfirmedAt, CancelledAt: r.CancelledAt})
		}
		return nil
	})
	if err != nil {
		return api.ShipmentPage{}, err
	}
	return out, nil
}
