package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/adapters/postgres"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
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
		DeliveryID: q.DeliveryID, ReleaseID: q.QualityReleaseID, Number: q.Number, Search: q.Search, Awaiting: q.AwaitingRelease}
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
				LineCount: r.LineCount, Packing: r.Packing, ShipmentRelease: r.ShipmentRelease, DocumentsRelease: r.DocumentsRelease,
				OwnerActorID: r.OwnerActor, PreparedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.PreparedKind), ID: r.PreparedID},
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
		Search: q.Search, Awaiting: q.AwaitingHandover}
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
				CustomerID: r.CustomerID, DocumentsRelease: r.DocumentsRelease, IssueCount: r.IssueCount, OwnerActorID: r.OwnerActor,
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

// ListReleases returns a page of the commercial releases of the shipments the caller sees, most
// recently opened first, audited as commercial_release.list (api/lists.go). A query that fails
// validation is refused and audited.
func (s Service) ListReleases(ctx context.Context, q api.ReleaseListQuery) (api.ReleasePage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, api.CommandListShipmentReleases, "", rej.Code); aerr != nil {
				return api.ReleasePage{}, errors.Join(err, aerr)
			}
		}
		return api.ReleasePage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.ReleaseFilter{Status: q.Status, Scope: q.Scope, ShipmentID: q.ShipmentID, OrderID: q.OrderID, PaymentBlocked: q.PaymentBlocked}
	var out api.ReleasePage
	err := s.Ledger.Read(ctx, api.CommandListShipmentReleases, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListReleases(ctx, exec, scope(ctx), f, listquery.SightOf(d, pos, size+1))
		if err != nil {
			return err
		}
		out = api.ReleasePage{Releases: []api.ReleaseSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].OpenedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.ReleaseSummary{ReleaseID: r.ID, ShipmentID: r.ShipmentID, ShipmentNumber: r.ShipmentNumber, ShipmentStatus: r.ShipmentStatus,
				Scope: r.Scope, Status: r.Status, RowVersion: r.RowVersion, OrderID: r.OrderID, OrderRevision: r.OrderRevision, CustomerID: r.CustomerID, Guard: r.Guard,
				Code: r.Code, Reason: r.Reason, Gates: gateViews(r.Gates), PaymentBlocked: r.PaymentBlocked,
				EvaluatedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.EvaluatedKind), ID: r.EvaluatedID}, EvaluatedAt: r.EvaluatedAt,
				CallerInvolved: r.Involved, OwnerActorID: r.OwnerActor, OpenedAt: r.OpenedAt}
			if r.PaymentBlocked {
				e.Payment = &api.ReleaseShortfall{Reason: r.PaymentReason, StageID: r.StageID, Currency: r.Currency, ShortfallMinor: r.ShortfallMinor}
			}
			out.Releases = append(out.Releases, e)
		}
		return nil
	})
	if err != nil {
		return api.ReleasePage{}, err
	}
	return out, nil
}

// errNoOrderSightSet is shipment_review.list's failure when FUL's port to TRD gives no readable order set.
var errNoOrderSightSet = errors.New("ful: shipment_review.list needs TRD's readable order set (OrderSightSet), which the port does not give")

// readableOrderSet asks TRD, before FUL's audited read, for every order the caller reads. A caller without
// command's permission costs TRD no question: the audited read refuses it and records that. TRD refusing
// the caller is no order at all; a question that could not be asked is an error, and the list fails rather
// than answer as if the caller read none.
func (s Service) readableOrderSet(ctx context.Context, command string) (trdapi.ReadableOrderSet, error) {
	err := s.Ledger.Lookup(ctx, command, func(context.Context, bentopg.Executor, authorization.Decision) error { return nil })
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
		return trdapi.ReadableOrderSet{}, nil
	}
	if err != nil {
		return trdapi.ReadableOrderSet{}, err
	}
	sight, ok := s.Upstream.Orders.(OrderSightSet)
	if !ok {
		return trdapi.ReadableOrderSet{}, errNoOrderSightSet
	}
	set, err := sight.ReadableOrderSet(ctx)
	if _, refused := kernel.AsRejection(err); refused {
		return trdapi.ReadableOrderSet{}, nil
	}
	return set, err
}

// ListReviews returns a page of the shipment reviews of the orders the caller reads, most recently opened
// first, audited as shipment_review.list (api/lists.go). A review is in it exactly when
// shipment_review.get shows it to the caller: the orders TRD shows the caller go into the list's own
// query, so no row of another order is read, counted or named in a cursor. A query that fails validation is
// refused and audited.
func (s Service) ListReviews(ctx context.Context, q api.ShipmentReviewListQuery) (api.ShipmentReviewPage, error) {
	const command = api.CommandListShipmentReviews
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
				return api.ShipmentReviewPage{}, errors.Join(err, aerr)
			}
		}
		return api.ShipmentReviewPage{}, err
	}
	set, err := s.readableOrderSet(ctx, command)
	if err != nil {
		return api.ShipmentReviewPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.ReviewFilter{AllOrders: set.All, Orders: set.OrderIDs, Status: q.Status, Cause: q.Cause, OrderID: q.OrderID}
	var out api.ShipmentReviewPage
	err = s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		rows, err := postgres.ListReviews(ctx, exec, scope(ctx), f, listquery.Sight{After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		out = api.ShipmentReviewPage{ShipmentReviews: []api.ShipmentReviewSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].OpenedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.ShipmentReviewSummary{ReviewID: r.ID, OrderID: r.OrderID, OrderRevision: r.OrderRevision, Cause: r.Cause, Status: r.Status,
				RowVersion: r.RowVersion, ResponsibleRole: r.Role, ItemCount: r.ItemCount, OpenedAt: r.OpenedAt, SettledAt: r.SettledAt,
				SupersededBy: r.SupersededBy, SupersededAt: r.SupersededAt}
			if r.SettledID != "" {
				e.SettledBy = &kernel.ActorRef{Kind: kernel.ActorKind(r.SettledKind), ID: r.SettledID}
			}
			out.ShipmentReviews = append(out.ShipmentReviews, e)
		}
		return nil
	})
	if err != nil {
		return api.ShipmentReviewPage{}, err
	}
	return out, nil
}
