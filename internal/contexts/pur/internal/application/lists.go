package application

import (
	"context"
	"errors"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/adapters/postgres"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go), audited under pur.read. Each follows its read by ID in two steps:
// the owner within the caller's data scope decides in the query what is listed at all (the read by
// ID's NOT_FOUND), and what the read by ID asks of TRD and SUP before its transaction — whether
// the caller still reads the order, and for a draft every supply condition it binds — is asked for
// the objects of the page before the audited read (the read by ID's REFERENCE_INVALID): an object
// refused there, or one whose order (for a draft: the draft itself) was not asked about because it
// entered the page in between, is listed restricted.

// refuseList audits a list query that failed validation and returns the refusal.
func (s Service) refuseList(ctx context.Context, command string, validation error) error {
	if rej, ok := kernel.AsRejection(validation); ok {
		if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
			return errors.Join(validation, aerr)
		}
	}
	return validation
}

// sightOf is d as a list query applies it.
func sightOf(d authorization.Decision, after *kernel.ListCursor, limit int) listquery.Sight {
	return listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: after, Limit: limit}
}

// readableOrders asks TRD, before PUR's read transaction, which of the orders ids the caller reads
// (orderReadable for the orders of a page).
func (s Service) readableOrders(ctx context.Context, ids []string) (map[string]bool, error) {
	slices.Sort(ids)
	out := map[string]bool{}
	for chunk := range slices.Chunk(slices.Compact(ids), trdapi.MaxOrderRefs) {
		orders, err := s.Upstream.Orders.ResolveOrders(ctx, chunk)
		if err != nil {
			return nil, err
		}
		for id := range orders {
			out[id] = true
		}
	}
	return out, nil
}

func version(n int64) *int64 { return &n }

// ListCommitments returns a page of the commitments the caller sees, most recently changed first,
// audited as purchase.commitment.list (api/lists.go). A query that fails validation is refused and
// audited.
func (s Service) ListCommitments(ctx context.Context, q api.CommitmentListQuery) (api.CommitmentPage, error) {
	if err := q.Validate(); err != nil {
		return api.CommitmentPage{}, s.refuseList(ctx, api.CommandGetOrderCommitments, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.CommitmentFilter{Status: q.Status, SupplierID: q.SupplierID, OrderID: q.OrderID, DraftID: q.DraftID, Number: q.Number,
		Search: q.Search}
	f.From, f.Until = q.Period()
	var orderIDs []string
	if err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListCommitments(ctx, exec, scope(ctx), f, sightOf(d, pos, size))
		for _, r := range rows {
			orderIDs = append(orderIDs, r.OrderID)
		}
		return err
	}); err != nil {
		return api.CommitmentPage{}, err
	}
	readable, err := s.readableOrders(ctx, orderIDs)
	if err != nil {
		return api.CommitmentPage{}, err
	}
	var out api.CommitmentPage
	err = s.Ledger.Read(ctx, api.CommandGetOrderCommitments, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListCommitments(ctx, exec, scope(ctx), f, sightOf(d, pos, size+1))
		if err != nil {
			return err
		}
		out = api.CommitmentPage{Commitments: []api.CommitmentSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.CommitmentSummary{CommitmentID: r.ID, Restricted: !readable[r.OrderID], OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt}
			if !e.Restricted {
				e.PONumber, e.Status, e.RowVersion, e.Revision, e.DraftID, e.OrderID = r.PONumber, r.Status, version(r.RowVersion), version(r.Revision), r.DraftID, r.OrderID
				e.SupplierID, e.Currency, e.SupplyValidUntil, e.ValidUntil, e.RequestedAt = r.SupplierID, r.Currency, r.SupplyValidUntil, r.ValidUntil, r.RequestedAt
				e.DecidedAt, e.IssuedAt, e.SentAt, e.CancelledAt = r.DecidedAt, r.IssuedAt, r.SentAt, r.Cancelled
			}
			out.Commitments = append(out.Commitments, e)
		}
		return nil
	})
	if err != nil {
		return api.CommitmentPage{}, err
	}
	return out, nil
}

// ListDeliveries returns a page of the deliveries the caller sees, most recently changed first,
// audited as supplier_delivery.list (api/lists.go). A query that fails validation is refused and
// audited.
func (s Service) ListDeliveries(ctx context.Context, q api.DeliveryListQuery) (api.DeliveryPage, error) {
	if err := q.Validate(); err != nil {
		return api.DeliveryPage{}, s.refuseList(ctx, api.CommandGetCommitmentDeliveries, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.DeliveryFilter{Status: q.Status, Pending: q.Pending, CommitmentID: q.CommitmentID, SupplierID: q.SupplierID,
		OrderID: q.OrderID, Number: q.Number, Search: q.Search}
	f.From, f.Until = q.Period()
	var orderIDs []string
	if err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListDeliveries(ctx, exec, scope(ctx), f, sightOf(d, pos, size))
		for _, r := range rows {
			orderIDs = append(orderIDs, r.OrderID)
		}
		return err
	}); err != nil {
		return api.DeliveryPage{}, err
	}
	readable, err := s.readableOrders(ctx, orderIDs)
	if err != nil {
		return api.DeliveryPage{}, err
	}
	var out api.DeliveryPage
	err = s.Ledger.Read(ctx, api.CommandGetCommitmentDeliveries, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListDeliveries(ctx, exec, scope(ctx), f, sightOf(d, pos, size+1))
		if err != nil {
			return err
		}
		out = api.DeliveryPage{Deliveries: []api.DeliverySummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.DeliverySummary{DeliveryID: r.ID, Restricted: !readable[r.OrderID], OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt}
			if !e.Restricted {
				e.Number, e.Status, e.RowVersion, e.CommitmentID, e.PONumber, e.OrderID = r.Number, r.LatestStatus, version(r.RowVersion), r.CommitmentID, r.PONumber, r.OrderID
				e.SupplierID, e.LatestVersion, e.HandoverPlace, e.HandedOverAt = r.SupplierID, version(r.LatestVersion), r.HandoverPlace, r.HandedOverAt
				e.SupplierReference, e.CreatedAt = r.SupplierReference, r.CreatedAt
				if r.VerifiedVersion > 0 {
					e.Status, e.VerifiedVersion = api.DeliveryVerified, version(r.VerifiedVersion)
				}
				if r.LatestStatus == api.DeliveryRecorded {
					e.PendingVersion = version(r.LatestVersion)
				}
			}
			out.Deliveries = append(out.Deliveries, e)
		}
		return nil
	})
	if err != nil {
		return api.DeliveryPage{}, err
	}
	return out, nil
}

// ListDrafts returns a page of the drafts the caller sees, most recently prepared first, audited
// as purchase.draft.list (api/lists.go). A query that fails validation is refused and audited.
//
// What purchase.draft.get re-checks of one draft is checked for the drafts of the page before the
// audited read: that the record is intact, and that the caller reads its order and every supply
// condition its document binds. A draft passes under the hash its document had then; a draft row
// never changes but for its voiding, so the hash the audited read finds is the one that was judged.
func (s Service) ListDrafts(ctx context.Context, q api.DraftListQuery) (api.DraftPage, error) {
	if err := q.Validate(); err != nil {
		return api.DraftPage{}, s.refuseList(ctx, api.CommandListDrafts, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.DraftFilter{Status: q.Status, SupplierID: q.SupplierID, OrderID: q.OrderID, Search: q.Search}
	f.From, f.Until = q.Period()
	type bound struct {
		hash, orderID string
		supply        []supapi.SupplyConditionRef
	}
	intact := map[string]bound{}
	var orderIDs []string
	var refs []supapi.SupplyConditionRef
	if err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		rows, err := postgres.ListDrafts(ctx, exec, sc, f, sightOf(d, pos, size))
		if err != nil {
			return err
		}
		for _, r := range rows {
			dr, err := postgres.LoadDraft(ctx, exec, sc, r.ID, postgres.NoLock)
			if err != nil {
				return err
			}
			if dr == nil || dr.Verify(sc, "/id") != nil {
				continue
			}
			doc, err := dr.Decode()
			if err != nil {
				continue
			}
			b := bound{hash: dr.Hash, orderID: dr.OrderID}
			for _, src := range doc.Sources {
				b.supply = append(b.supply, supapi.SupplyConditionRef{Kind: src.Kind, ID: src.ID, Revision: src.Revision})
				if o := src.Origin; o != nil {
					b.supply = append(b.supply, supapi.SupplyConditionRef{Kind: o.Kind, ID: o.ID, Revision: o.Revision})
				}
			}
			intact[r.ID], orderIDs = b, append(orderIDs, dr.OrderID)
			for _, ref := range b.supply {
				if !slices.Contains(refs, ref) {
					refs = append(refs, ref)
				}
			}
		}
		return nil
	}); err != nil {
		return api.DraftPage{}, err
	}
	orders, err := s.readableOrders(ctx, orderIDs)
	if err != nil {
		return api.DraftPage{}, err
	}
	supply, err := s.resolveSupply(ctx, refs, s.Clock.Now())
	if err != nil {
		return api.DraftPage{}, err
	}
	reads := func(id, hash string) bool {
		b, asked := intact[id]
		if !asked || b.hash != hash || !orders[b.orderID] {
			return false
		}
		for _, ref := range b.supply {
			if _, ok := supply[ref]; !ok {
				return false
			}
		}
		return true
	}
	var out api.DraftPage
	err = s.Ledger.Read(ctx, api.CommandListDrafts, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListDrafts(ctx, exec, scope(ctx), f, sightOf(d, pos, size+1))
		if err != nil {
			return err
		}
		out = api.DraftPage{Drafts: []api.DraftSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].PreparedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.DraftSummary{DraftID: r.ID, Restricted: !reads(r.ID, r.Hash), OwnerActorID: r.OwnerActor, PreparedAt: r.PreparedAt}
			if !e.Restricted {
				e.Status, e.RowVersion, e.OrderID, e.OrderRevision, e.SupplierID = r.Status, version(r.RowVersion), r.OrderID, version(r.OrderRevision), r.SupplierID
				e.Currency, e.LineCount, e.SupplyValidUntil, e.VoidedAt = r.Currency, version(r.LineCount), r.SupplyValidUntil, r.VoidedAt
			}
			out.Drafts = append(out.Drafts, e)
		}
		return nil
	})
	if err != nil {
		return api.DraftPage{}, err
	}
	return out, nil
}
