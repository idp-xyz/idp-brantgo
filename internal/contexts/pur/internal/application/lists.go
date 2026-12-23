package application

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/allocation"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go), audited under pur.read. Each follows its read by ID:
//
//   - The owner within the caller's data scope decides in the query what the caller sees at all
//     (the read by ID's NOT_FOUND).
//   - What the read by ID asks of TRD and SUP before its transaction — whether the caller reads
//     the order, and for a draft every supply condition it binds — is asked for the rows the list
//     scans, between its own transactions (the read by ID's REFERENCE_INVALID). A row the read by
//     ID would refuse, and a row TRD or SUP answered a refusal about, is restricted:
//     listed with nothing but what identifies it when the query has no filter, and not listed at
//     all when it has one (listquery.Scan: a row the caller may not read matches no filter).
//     A question that could not be asked at all — TRD or SUP failed or timed out — fails the list,
//     filtered or not: a failure to ask is not a refusal, and a worklist must not look finished
//     because another context was down.
//   - The rows are scanned under the list's own permission (the first transaction already asks
//     for it, so a caller without pur.read costs no query and no question), and the page is read
//     again by ID in the audited read, under the decision that is audited: a row that left the
//     caller's sight or the filter in between is not in the answer, and one that is no longer the
//     row that was judged is restricted.

// refuseList audits a list query that failed validation and returns the refusal.
func (s Service) refuseList(ctx context.Context, command string, validation error) error {
	if rej, ok := kernel.AsRejection(validation); ok {
		if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
			return errors.Join(validation, aerr)
		}
	}
	return validation
}

// rejected reports whether err is a context's decided answer — a refusal — rather than a failure
// to ask it.
func rejected(err error) bool {
	_, ok := kernel.AsRejection(err)
	return ok
}

// readableOrders asks TRD, between PUR's transactions, which of the orders ids the caller reads
// (orderReadable for the orders of a page): the sight alone when the port offers it (OrderSight),
// otherwise the orders' facts.
//
// A refusal and a failure are told apart. An order TRD decided not to show, or answered a refusal
// about, is not readable: when TRD refuses a batch, its orders are asked one by one, so that only
// the one it refuses is left out, and refused says that TRD refused every order it was asked about
// (three one after the other end the asking). A question that could not be asked — TRD failed,
// timed out — is an error: nobody decided that the caller may not read those orders, and the list
// fails rather than answer as if somebody had.
func (s Service) readableOrders(ctx context.Context, ids []string) (readable map[string]bool, refused bool, err error) {
	ask := func(ids []string) (map[string]bool, error) {
		if sight, ok := s.Upstream.Orders.(OrderSight); ok {
			return sight.ReadableOrders(ctx, ids)
		}
		orders, err := s.Upstream.Orders.ResolveOrders(ctx, ids)
		out := map[string]bool{}
		for id := range orders {
			out[id] = true
		}
		return out, err
	}
	slices.Sort(ids)
	readable = map[string]bool{}
	for chunk := range slices.Chunk(slices.Compact(ids), trdapi.MaxOrderRefs) {
		got, err := ask(chunk)
		switch {
		case err == nil:
			for id, ok := range got {
				readable[id] = readable[id] || ok
			}
		case !rejected(err):
			return nil, false, err
		case len(chunk) == 1:
			refused = true
		default:
			answered := false
			for n, id := range chunk {
				one, err := ask([]string{id})
				if err != nil && !rejected(err) {
					return nil, false, err
				}
				if answered = answered || err == nil; err == nil && one[id] {
					readable[id] = true
				}
				if n == 2 && !answered {
					break // three orders refused one after the other: TRD refuses the caller
				}
			}
			refused = refused || !answered
		}
	}
	return readable, refused, nil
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
	f := postgres.CommitmentFilter{Status: q.Status, SupplierID: q.SupplierID, OrderID: q.OrderID, DraftID: q.DraftID, Number: q.Number,
		Search: q.Search}
	f.From, f.Until = q.Period()
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[postgres.CommitmentListRow]{Command: api.CommandGetOrderCommitments,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.CommitmentListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]postgres.CommitmentListRow, error) {
			by := f
			by.IDs = ids
			return postgres.ListCommitments(ctx, exec, scope(ctx), by, sight)
		},
		Judge: func(ctx context.Context, rows []postgres.CommitmentListRow) ([]bool, bool, error) {
			orderIDs := make([]string, len(rows))
			for i, r := range rows {
				orderIDs[i] = r.OrderID
			}
			readable, refused, err := s.readableOrders(ctx, orderIDs)
			full := make([]bool, len(rows))
			for i, r := range rows {
				full[i] = readable[r.OrderID]
			}
			return full, refused, err // every row rests on an order: TRD refusing the caller decides for all
		},
		Same: func(judged, now postgres.CommitmentListRow) bool { return judged.OrderID == now.OrderID },
		Key: func(r postgres.CommitmentListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		},
	})
	if err != nil {
		return api.CommitmentPage{}, err
	}
	out := api.CommitmentPage{Commitments: []api.CommitmentSummary{}, Next: next}
	for _, l := range rows {
		r := l.Row
		e := api.CommitmentSummary{CommitmentID: r.ID, Restricted: !l.Full, OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt}
		if l.Full {
			e.PONumber, e.Status, e.RowVersion, e.Revision, e.DraftID, e.OrderID = r.PONumber, r.Status, version(r.RowVersion), version(r.Revision), r.DraftID, r.OrderID
			e.SupplierID, e.Currency, e.SupplyValidUntil, e.ValidUntil, e.RequestedAt = r.SupplierID, r.Currency, r.SupplyValidUntil, r.ValidUntil, r.RequestedAt
			e.DecidedAt, e.IssuedAt, e.SentAt, e.CancelledAt = r.DecidedAt, r.IssuedAt, r.SentAt, r.Cancelled
			e.RequestedBy, e.CallerInvolved = actorOf(r.RequestedKind, r.RequestedID), &r.Involved
			e.GrossMinor, e.MinorUnits = r.Total.GrossMinor, &r.Total.MinorUnits
		}
		out.Commitments = append(out.Commitments, e)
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
	f := postgres.DeliveryFilter{Status: q.Status, Pending: q.Pending, CommitmentID: q.CommitmentID, SupplierID: q.SupplierID,
		OrderID: q.OrderID, Number: q.Number, Search: q.Search}
	f.From, f.Until = q.Period()
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[postgres.DeliveryListRow]{Command: api.CommandGetCommitmentDeliveries,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.DeliveryListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]postgres.DeliveryListRow, error) {
			by := f
			by.IDs = ids
			return postgres.ListDeliveries(ctx, exec, scope(ctx), by, sight)
		},
		Judge: func(ctx context.Context, rows []postgres.DeliveryListRow) ([]bool, bool, error) {
			orderIDs := make([]string, len(rows))
			for i, r := range rows {
				orderIDs[i] = r.OrderID
			}
			readable, refused, err := s.readableOrders(ctx, orderIDs)
			full := make([]bool, len(rows))
			for i, r := range rows {
				full[i] = readable[r.OrderID]
			}
			return full, refused, err // every row rests on an order: TRD refusing the caller decides for all
		},
		Same: func(judged, now postgres.DeliveryListRow) bool { return judged.OrderID == now.OrderID },
		Key: func(r postgres.DeliveryListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		},
	})
	if err != nil {
		return api.DeliveryPage{}, err
	}
	out := api.DeliveryPage{Deliveries: []api.DeliverySummary{}, Next: next}
	for _, l := range rows {
		r := l.Row
		e := api.DeliverySummary{DeliveryID: r.ID, Restricted: !l.Full, OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt}
		if l.Full {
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
	return out, nil
}

// draftRow is a draft of a list with, while it is scanned, the stored draft it is judged on.
type draftRow struct {
	postgres.DraftListRow
	stored *draft.Draft
}

// ListDrafts returns a page of the drafts the caller sees, most recently prepared first, audited
// as purchase.draft.list (api/lists.go). A query that fails validation is refused and audited.
//
// What purchase.draft.get re-checks of one draft is checked for the drafts the list scans: that
// the record is intact, and that the caller reads its order and every supply condition its
// document binds. A draft passes under the hash its document had then; a draft row never changes
// but for its voiding, so the hash the audited read finds is the one that was judged. The drafts
// of a round are loaded in two statements, and TRD and SUP are asked once each for all of them.
func (s Service) ListDrafts(ctx context.Context, q api.DraftListQuery) (api.DraftPage, error) {
	if err := q.Validate(); err != nil {
		return api.DraftPage{}, s.refuseList(ctx, api.CommandListDrafts, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	f := postgres.DraftFilter{Status: q.Status, SupplierID: q.SupplierID, OrderID: q.OrderID, Search: q.Search}
	f.From, f.Until = q.Period()
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[draftRow]{Command: api.CommandListDrafts,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.DraftListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]draftRow, error) {
			by := f
			by.IDs = ids
			sc := scope(ctx)
			rows, err := postgres.ListDrafts(ctx, exec, sc, by, sight)
			if err != nil {
				return nil, err
			}
			out := make([]draftRow, len(rows))
			for i, r := range rows {
				out[i].DraftListRow = r
			}
			if ids != nil {
				return out, nil // the audited read compares hashes and judges nothing
			}
			load := make([]string, len(rows))
			for i, r := range rows {
				load[i] = r.ID
			}
			stored, err := postgres.LoadDrafts(ctx, exec, sc, load)
			for i := range out {
				// A record that is not intact is judged like one that is not there.
				if dr := stored[out[i].ID]; dr != nil && dr.Verify(sc, "/id") == nil {
					out[i].stored = dr
				}
			}
			return out, err
		},
		Judge: s.readableDrafts,
		Same:  func(judged, now draftRow) bool { return judged.Hash == now.Hash },
		Key:   func(r draftRow) kernel.ListCursor { return kernel.ListCursor{At: r.PreparedAt, ID: r.ID} },
	})
	if err != nil {
		return api.DraftPage{}, err
	}
	out := api.DraftPage{Drafts: []api.DraftSummary{}, Next: next}
	for _, l := range rows {
		r := l.Row
		e := api.DraftSummary{DraftID: r.ID, Restricted: !l.Full, OwnerActorID: r.OwnerActor, PreparedAt: r.PreparedAt}
		if l.Full {
			e.Status, e.RowVersion, e.OrderID, e.OrderRevision, e.SupplierID = r.Status, version(r.RowVersion), r.OrderID, version(r.OrderRevision), r.SupplierID
			e.Currency, e.LineCount, e.SupplyValidUntil, e.VoidedAt = r.Currency, version(r.LineCount), r.SupplyValidUntil, r.VoidedAt
		}
		out.Drafts = append(out.Drafts, e)
	}
	return out, nil
}

// readableDrafts says of each scanned draft whether purchase.draft.get would show it to the caller:
// its record is intact (decided when it was loaded), its document decodes, and the caller reads its
// order in TRD and every supply condition its document binds in SUP — each asked once for all the
// drafts. A refusal leaves the drafts that depend on it not readable, and none says that TRD or SUP
// refused the caller outright; a question that could not be asked is an error.
func (s Service) readableDrafts(ctx context.Context, rows []draftRow) (full []bool, none bool, err error) {
	bound := make([][]supapi.SupplyConditionRef, len(rows))
	var orderIDs []string
	var refs []supapi.SupplyConditionRef
	for i, r := range rows {
		if r.stored == nil {
			continue
		}
		doc, err := r.stored.Decode()
		if err != nil {
			continue
		}
		bound[i] = []supapi.SupplyConditionRef{}
		for _, src := range doc.Sources {
			bound[i] = append(bound[i], supapi.SupplyConditionRef{Kind: src.Kind, ID: src.ID, Revision: src.Revision})
			if o := src.Origin; o != nil {
				bound[i] = append(bound[i], supapi.SupplyConditionRef{Kind: o.Kind, ID: o.ID, Revision: o.Revision})
			}
		}
		orderIDs = append(orderIDs, r.OrderID)
		for _, ref := range bound[i] {
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	// Every intact draft rests on an order and on supply conditions: TRD or SUP refusing the caller
	// decides for all of them; TRD or SUP failing fails the list.
	orders, none, err := s.readableOrders(ctx, orderIDs)
	if err != nil {
		return nil, false, err
	}
	supply, err := s.resolveSupply(ctx, refs, s.Clock.Now())
	if err != nil && !rejected(err) {
		return nil, false, err
	}
	if err != nil {
		supply, none = nil, true
	}
	full = make([]bool, len(rows))
	for i, r := range rows {
		full[i] = bound[i] != nil && orders[r.OrderID]
		for _, ref := range bound[i] {
			if _, ok := supply[ref]; !ok {
				full[i] = false
			}
		}
	}
	return full, none, nil
}

// actorOf is the actor of a stored act, nil when nobody has acted.
func actorOf(kind, id string) *kernel.ActorRef {
	if id == "" {
		return nil
	}
	return &kernel.ActorRef{Kind: kernel.ActorKind(kind), ID: id}
}

// judgeOrders is the Judge of a list whose rows rest on one order each: a row is full when TRD says
// the caller reads its order.
func judgeOrders[R any](s Service, order func(R) string) func(context.Context, []R) ([]bool, bool, error) {
	return func(ctx context.Context, rows []R) ([]bool, bool, error) {
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = order(r)
		}
		readable, refused, err := s.readableOrders(ctx, ids)
		full := make([]bool, len(rows))
		for i, r := range rows {
			full[i] = readable[order(r)]
		}
		return full, refused, err
	}
}

// ListChanges returns a page of the changes of the commitments the caller sees, most recently
// prepared first, audited as purchase.commitment.change.list (api/lists.go). A query that fails
// validation is refused and audited.
func (s Service) ListChanges(ctx context.Context, q api.ChangeListQuery) (api.ChangePage, error) {
	if err := q.Validate(); err != nil {
		return api.ChangePage{}, s.refuseList(ctx, api.CommandGetCommitmentChanges, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	f := postgres.ChangeFilter{Status: q.Status, CommitmentID: q.CommitmentID, SupplierID: q.SupplierID, OrderID: q.OrderID, Number: q.Number}
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[postgres.ChangeListRow]{Command: api.CommandGetCommitmentChanges,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.ChangeListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]postgres.ChangeListRow, error) {
			by := f
			by.IDs = ids
			return postgres.ListChanges(ctx, exec, scope(ctx), by, sight)
		},
		Judge: judgeOrders(s, func(r postgres.ChangeListRow) string { return r.OrderID }),
		Same:  func(judged, now postgres.ChangeListRow) bool { return judged.OrderID == now.OrderID },
		Key: func(r postgres.ChangeListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.PreparedAt, ID: r.ID}
		},
	})
	if err != nil {
		return api.ChangePage{}, err
	}
	out := api.ChangePage{Changes: []api.ChangeSummary{}, Next: next}
	for _, l := range rows {
		r := l.Row
		e := api.ChangeSummary{ChangeID: r.ID, Restricted: true, OwnerActorID: r.OwnerActor, PreparedAt: r.PreparedAt}
		if l.Full {
			e = api.ChangeSummary{ChangeID: r.ID, Number: r.Number, CommitmentID: r.CommitmentID, PONumber: r.PONumber, Status: r.Status,
				RowVersion: version(r.RowVersion), BaseRevision: version(r.BaseRevision), OrderID: r.OrderID, SupplierID: r.SupplierID,
				Currency: r.Currency, Reason: r.Reason, PreparedBy: actorOf(r.PreparedKind, r.PreparedID),
				DecidedBy: actorOf(r.DecidedKind, r.DecidedID), DecidedAt: r.DecidedAt, AppliedAt: r.AppliedAt, CallerInvolved: &r.Involved,
				OwnerActorID: r.OwnerActor, PreparedAt: r.PreparedAt}
		}
		out.Changes = append(out.Changes, e)
	}
	return out, nil
}

// ListDispositions returns a page of the dispositions of the commitments the caller sees, most
// recently requested first, audited as purchase.commitment.disposition.list (api/lists.go). A query
// that fails validation is refused and audited.
func (s Service) ListDispositions(ctx context.Context, q api.DispositionListQuery) (api.DispositionPage, error) {
	if err := q.Validate(); err != nil {
		return api.DispositionPage{}, s.refuseList(ctx, api.CommandListDispositions, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	f := postgres.DispositionFilter{Status: q.Status, CommitmentID: q.CommitmentID, OrderID: q.OrderID}
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[postgres.DispositionListRow]{Command: api.CommandListDispositions,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.DispositionListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]postgres.DispositionListRow, error) {
			by := f
			by.IDs = ids
			return postgres.ListDispositions(ctx, exec, scope(ctx), by, sight)
		},
		Judge: judgeOrders(s, func(r postgres.DispositionListRow) string { return r.OrderID }),
		Same:  func(judged, now postgres.DispositionListRow) bool { return judged.OrderID == now.OrderID },
		Key: func(r postgres.DispositionListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.RequestedAt, ID: r.ID}
		},
	})
	if err != nil {
		return api.DispositionPage{}, err
	}
	out := api.DispositionPage{Dispositions: []api.DispositionSummary{}, Next: next}
	for _, l := range rows {
		r := l.Row
		e := api.DispositionSummary{DispositionID: r.ID, Restricted: true, OwnerActorID: r.OwnerActor, RequestedAt: r.RequestedAt}
		if l.Full {
			e = api.DispositionSummary{DispositionID: r.ID, CommitmentID: r.CommitmentID, PONumber: r.PONumber, Status: r.Status,
				RowVersion: version(r.RowVersion), OrderID: r.OrderID, OrderLineID: r.OrderLineID, SupplierID: r.SupplierID, Disposition: r.Kind,
				Quantity: r.Quantity, UnitID: r.UnitID, Reason: r.Reason, RequestedBy: actorOf(r.RequestedKind, r.RequestedID),
				DecidedBy: actorOf(r.DecidedKind, r.DecidedID), DecidedAt: r.DecidedAt, CallerInvolved: &r.Involved,
				OwnerActorID: r.OwnerActor, RequestedAt: r.RequestedAt}
		}
		out.Dispositions = append(out.Dispositions, e)
	}
	return out, nil
}

// errNoOrderSightSet is allocation_review.list's failure when PUR's port to TRD gives no readable order set.
var errNoOrderSightSet = errors.New("pur: allocation_review.list needs TRD's readable order set (OrderSightSet), which the port does not give")

// mayRead reports, unaudited, whether the caller holds command's permission: a caller without it costs TRD
// no question, and the audited read refuses it and records that.
func (s Service) mayRead(ctx context.Context, command string) (bool, error) {
	err := s.Ledger.Lookup(ctx, command, func(context.Context, bentopg.Executor, authorization.Decision) error { return nil })
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
		return false, nil
	}
	return err == nil, err
}

// readableOrderSet asks TRD, before PUR's audited read, for every order the caller reads. TRD refusing the
// caller is no order at all; a question that could not be asked is an error, and the list fails rather
// than answer as if the caller read none.
func (s Service) readableOrderSet(ctx context.Context, command string) (OrderSet, error) {
	may, err := s.mayRead(ctx, command)
	if err != nil || !may {
		return OrderSet{}, err
	}
	sight, ok := s.Upstream.Orders.(OrderSightSet)
	if !ok {
		return OrderSet{}, errNoOrderSightSet
	}
	set, err := sight.ReadableOrderSet(ctx)
	if rejected(err) {
		return OrderSet{}, nil
	}
	return set, err
}

// ListAllocationReviews returns a page of the allocation reviews of the orders the caller reads, most
// recently opened first, audited as allocation_review.list (api/lists.go). A review is in it exactly when
// allocation_review.get shows it to the caller: the orders TRD shows the caller go into the list's own
// query, so no row of another order is read, counted or named in a cursor.
func (s Service) ListAllocationReviews(ctx context.Context, q api.AllocationReviewListQuery) (api.AllocationReviewPage, error) {
	const command = api.CommandGetAllocationReviews
	if err := q.Validate(); err != nil {
		return api.AllocationReviewPage{}, s.refuseList(ctx, command, err)
	}
	set, err := s.readableOrderSet(ctx, command)
	if err != nil {
		return api.AllocationReviewPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.ReviewFilter{AllOrders: set.All, Orders: set.OrderIDs, Status: q.Status, Cause: q.Cause, OrderID: q.OrderID}
	var out api.AllocationReviewPage
	err = s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		rows, err := postgres.ListReviews(ctx, exec, scope(ctx), f, listquery.Sight{After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		out = api.AllocationReviewPage{AllocationReviews: []api.AllocationReviewSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].OpenedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			out.AllocationReviews = append(out.AllocationReviews, api.AllocationReviewSummary{ReviewID: r.ID, OrderID: r.OrderID, OrderRevision: r.OrderRevision,
				Cause: r.Cause, Status: r.Status, RowVersion: r.RowVersion, ResponsibleRole: r.Role, ItemCount: r.ItemCount, OpenedAt: r.OpenedAt,
				SettledBy: actorOf(r.SettledKind, r.SettledID), SettledAt: r.SettledAt, SupersededBy: r.SupersededBy, SupersededAt: r.SupersededAt})
		}
		return nil
	})
	if err != nil {
		return api.AllocationReviewPage{}, err
	}
	return out, nil
}

// OrderCoverage says how far the asked orders the caller reads are allocated, audited as
// demand_allocation.coverage (api/lists.go). TRD is asked for the orders once, before PUR's audited read:
// what it says of them — whether the caller reads each, and its lines at the current revision — decides,
// and PUR sets its allocations against it (allocation.Cover). TRD refusing the caller shows no order;
// TRD failing fails the read.
func (s Service) OrderCoverage(ctx context.Context, q api.OrderCoverageQuery) (api.OrderCoverage, error) {
	const command = api.CommandOrderCoverage
	if err := q.Validate(); err != nil {
		return api.OrderCoverage{}, s.refuseList(ctx, command, err)
	}
	may, err := s.mayRead(ctx, command)
	if err != nil {
		return api.OrderCoverage{}, err
	}
	var orders map[string]Order
	if may {
		if orders, err = s.Upstream.Orders.ResolveOrders(ctx, q.OrderIDs); err != nil && !rejected(err) {
			return api.OrderCoverage{}, err
		}
	}
	ids := slices.Sorted(maps.Keys(orders))
	var out api.OrderCoverage
	err = s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		roots, err := postgres.AllocationsOfOrders(ctx, exec, scope(ctx), ids)
		if err != nil {
			return err
		}
		out = api.OrderCoverage{Orders: []api.CoveredOrder{}}
		for _, id := range ids {
			e, err := coveredOrder(orders[id], roots[id])
			if err != nil {
				return err
			}
			out.Orders = append(out.Orders, e)
		}
		return nil
	})
	if err != nil {
		return api.OrderCoverage{}, err
	}
	return out, nil
}

// coveredOrder counts o's lines by what roots allocate of them. An order whose record TRD does not find
// intact states no lines: nothing is counted.
func coveredOrder(o Order, roots []*allocation.Allocation) (api.CoveredOrder, error) {
	v := api.CoveredOrder{OrderID: o.Binding.OrderID, OrderRevision: o.Binding.OrderRevision, Code: o.Code}
	if o.Code == kernel.CodeReferenceInvalid {
		return v, nil
	}
	needs := make([]allocation.Need, len(o.Lines))
	for i, l := range o.Lines {
		q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
		if err != nil {
			return v, fmt.Errorf("pur: TRD states %q of line %s of order %s: %w", l.Quantity, l.LineID, v.OrderID, err)
		}
		needs[i] = allocation.Need{LineID: l.LineID, Quantity: q, Unit: allocation.Unit{ID: l.Unit.ID, Revision: l.Unit.Revision}}
	}
	c := allocation.Cover(needs, roots)
	v.LineCount, v.AllocatedLines, v.PartlyLines, v.UnallocatedLines = int64(len(needs)), int64(c.Full), int64(c.Partly), int64(c.None)
	v.ExcessLines, v.RemovedLines = int64(c.Excess), int64(c.Removed)
	return v, nil
}
