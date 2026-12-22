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

// ListDocumentSets returns a page of the document sets the caller sees, most recently created first,
// audited as shipment_document_set.list (api/lists.go). A set is in it exactly when
// shipment_document_set.get shows it to the caller (seenSet), in the query. A query that fails
// validation is refused and audited.
func (s Service) ListDocumentSets(ctx context.Context, q api.DocumentSetListQuery) (api.DocumentSetPage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, api.CommandListDocumentSets, "", rej.Code); aerr != nil {
				return api.DocumentSetPage{}, errors.Join(err, aerr)
			}
		}
		return api.DocumentSetPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.DocumentSetFilter{Status: q.Status, ShipmentID: q.ShipmentID, OrderID: q.OrderID, CustomerID: q.CustomerID, Number: q.Number,
		Search: q.Search}
	f.From, f.Until = q.Period()
	var out api.DocumentSetPage
	err := s.Ledger.Read(ctx, api.CommandListDocumentSets, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListDocumentSets(ctx, exec, scope(ctx), f,
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		out = api.DocumentSetPage{DocumentSets: []api.DocumentSetSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].CreatedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.DocumentSetSummary{DocumentSetID: r.ID, Status: api.DocumentIssued, RowVersion: r.RowVersion, ShipmentID: r.ShipmentID,
				ShipmentNumber: r.ShipmentNumber, ShipmentStatus: r.ShipmentStatus, OrderID: r.OrderID, OrderRevision: r.OrderRevision,
				CustomerID: r.CustomerID, IssueCount: r.IssueCount, OwnerActorID: r.OwnerActor,
				CreatedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.CreatedKind), ID: r.CreatedID}, CreatedAt: r.CreatedAt}
			for _, d := range r.Documents {
				if d.Status == api.DocumentDraft {
					e.Status = api.DocumentDraft
				}
				e.Documents = append(e.Documents, api.DocumentSummary{DocumentKind: d.Kind, Version: d.Version, Status: d.Status, Number: d.Number,
					PreparedAt: d.PreparedAt, IssuedAt: d.IssuedAt})
			}
			out.DocumentSets = append(out.DocumentSets, e)
		}
		return nil
	})
	if err != nil {
		return api.DocumentSetPage{}, err
	}
	return out, nil
}
