package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/commitment"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go). Each returns the rows of the scope the caller sees — the owner
// within the caller's data scope, as the read by ID decides it before it asks TRD about the order; for
// an allocation review, which has no owner, the orders TRD shows the caller — without locks; a filter
// that is not set is not in the statement.

func instant(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return kernel.Instant(*t)
}

// equals adds column = value for every pair whose value is set.
func equals(w *listquery.Where, pairs ...[2]string) {
	for _, p := range pairs {
		if p[1] != "" {
			w.Add(p[0] + " = " + w.Arg(p[1]))
		}
	}
}

// within adds the half-open period [from, until) on column.
func within(w *listquery.Where, column string, from, until *time.Time) {
	if from != nil {
		w.Add(column + " >= " + w.Arg(*from))
	}
	if until != nil {
		w.Add(column + " < " + w.Arg(*until))
	}
}

// among keeps the rows whose column is one of ids, when ids is not nil.
func among(w *listquery.Where, column string, ids []string) {
	if ids != nil {
		w.Add(column + " = ANY (" + w.Arg(ids) + ")")
	}
}

// LoadDrafts returns the drafts ids that exist, each with its lines, in two statements: what
// LoadDraft returns of each, for the drafts of a page.
func LoadDrafts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string]*draft.Draft, error) {
	out := map[string]*draft.Draft{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT `+draftColumns+` FROM brant_pur.purchase_draft WHERE tenant_id = $1 AND company_id = $2
		AND draft_id = ANY ($3)`, string(scope.Tenant), string(scope.Company), ids)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for rows.Next() {
		d, n, err := scanDraft(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out[d.ID], counts[d.ID] = d, n
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = exec.Query(ctx, `SELECT draft_id, order_line_id, quantity::text, overbuy::text, source_kind, source_id, source_revision,
		condition_line_id FROM brant_pur.purchase_draft_line WHERE tenant_id = $1 AND company_id = $2 AND draft_id = ANY ($3)
		ORDER BY draft_id, line_no`, string(scope.Tenant), string(scope.Company), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		l, err := scanDraftLine(rows, &id)
		if err != nil {
			return nil, err
		}
		if d := out[id]; d != nil {
			d.Lines = append(d.Lines, l)
		}
	}
	for id, d := range out {
		if len(d.Lines) != counts[id] {
			// As LoadDraft: a record whose claims are not all there is not intact; Verify refuses it.
			d.Lines = append(d.Lines, draft.Line{})
		}
	}
	return out, rows.Err()
}

// DraftFilter narrows a list of drafts; an empty member does not narrow.
type DraftFilter struct {
	Status, SupplierID, OrderID, Search string
	From, Until                         *time.Time
	// IDs, when not nil, keeps the rows with these IDs: the audited read of a page that was scanned.
	IDs []string
}

// DraftListRow is one draft of a list: the stored row without its request and document.
type DraftListRow struct {
	ID, Status, OrderID, SupplierID, Currency, Hash, OwnerActor string
	RowVersion, OrderRevision, LineCount                        int64
	SupplyValidUntil, PreparedAt, VoidedAt                      time.Time
}

// ListDrafts returns the drafts of the scope the caller sees, in (prepared_at, draft_id) descending
// order (index purchase_draft_listing, 000009). The order narrows by purchase_draft_order (000001),
// the supplier by purchase_draft_of_supplier (000009); search matches the ID.
func ListDrafts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f DraftFilter, s listquery.Sight) ([]DraftListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"status", f.Status}, [2]string{"supplier_id", f.SupplierID}, [2]string{"order_id", f.OrderID})
	if f.Search != "" {
		w.Contains(f.Search, "draft_id")
	}
	within(&w, "prepared_at", f.From, f.Until)
	among(&w, "draft_id", f.IDs)
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "prepared_at", "draft_id")
	rows, err := exec.Query(ctx, `SELECT draft_id, status, row_version, order_id, order_revision, supplier_id, currency, line_count,
		draft_hash, supply_valid_until, owner_actor_id, prepared_at, voided_at
		FROM brant_pur.purchase_draft WHERE `+w.SQL()+` ORDER BY prepared_at DESC, draft_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DraftListRow, error) {
		var r DraftListRow
		var voided *time.Time
		err := row.Scan(&r.ID, &r.Status, &r.RowVersion, &r.OrderID, &r.OrderRevision, &r.SupplierID, &r.Currency, &r.LineCount, &r.Hash,
			&r.SupplyValidUntil, &r.OwnerActor, &r.PreparedAt, &voided)
		r.SupplyValidUntil, r.PreparedAt, r.VoidedAt = kernel.Instant(r.SupplyValidUntil), kernel.Instant(r.PreparedAt), instant(voided)
		return r, err
	})
}

// CommitmentFilter narrows a list of commitments; an empty member does not narrow.
type CommitmentFilter struct {
	Status, SupplierID, OrderID, DraftID, Number, Search string
	From, Until                                          *time.Time
	// IDs, when not nil, keeps the rows with these IDs: the audited read of a page that was scanned.
	IDs []string
	// Open keeps the commitments that are issued or confirmed (commitment.IsOpen).
	Open bool
}

// CommitmentListRow is one commitment of a list: the stored row without its decision's reason,
// acknowledgements and evidence.
type CommitmentListRow struct {
	ID, PONumber, Status, DraftID, OrderID, SupplierID, Currency, OwnerActor          string
	RowVersion, Revision                                                              int64
	SupplyValidUntil, ValidUntil, RequestedAt, DecidedAt, IssuedAt, SentAt, Cancelled time.Time
	UpdatedAt                                                                         time.Time
	RequestedKind, RequestedID                                                        string
	Involved                                                                          bool // the caller prepared the draft or requested it
	Total                                                                             *CommitmentTotal
}

// CommitmentTotal is what the document of a commitment's revision in force adds up to.
type CommitmentTotal struct {
	GrossMinor string `json:"gross_minor"`
	MinorUnits int    `json:"minor_units"`
}

// commitmentTotal is the CommitmentTotal of a row of purchase_commitment, from the document
// Commitment.Document takes: the last change's up to the revision in force, or the draft's. OFFSET 0
// has the document parsed once.
const commitmentTotal = `(SELECT jsonb_build_object('gross_minor', t.doc #> '{totals,gross_minor}', 'minor_units', t.doc -> 'minor_units')
	FROM (SELECT coalesce((SELECT n.document FROM brant_pur.purchase_commitment_revision n WHERE n.tenant_id = purchase_commitment.tenant_id
			AND n.company_id = purchase_commitment.company_id AND n.commitment_id = purchase_commitment.commitment_id AND n.kind = 'change'
			AND n.revision <= purchase_commitment.revision ORDER BY n.revision DESC LIMIT 1),
		(SELECT d.document FROM brant_pur.purchase_draft d WHERE d.tenant_id = purchase_commitment.tenant_id
			AND d.company_id = purchase_commitment.company_id AND d.draft_id = purchase_commitment.draft_id))::jsonb AS doc OFFSET 0) t)`

// commitmentNumbered is the purchase order number a commitment has, or the empty text while it has none: that of its issue, or, before
// it is recorded as sent, the one its paper was printed with (000012; the two are one number).
const commitmentNumbered = `coalesce(purchase_commitment.po_number, (SELECT min(n.number) FROM brant_pur.purchase_commitment_document n
	WHERE n.tenant_id = purchase_commitment.tenant_id AND n.company_id = purchase_commitment.company_id
	AND n.commitment_id = purchase_commitment.commitment_id), '')`

// ListCommitments returns the commitments of the scope the caller sees, in (updated_at,
// commitment_id) descending order (index purchase_commitment_listing, 000009). The order narrows by
// purchase_commitment_order and the purchase order number by purchase_commitment_po_number (000002), or, of an order whose
// paper was printed and that is not recorded as sent, by purchase_commitment_document_number (000012),
// the supplier by purchase_commitment_of_supplier (000009); search matches the ID or the purchase
// order number. The total is read with the rows of the answer alone (f.IDs), not with those scanned
// to find them.
func ListCommitments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CommitmentFilter, s listquery.Sight) ([]CommitmentListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"status", f.Status}, [2]string{"supplier_id", f.SupplierID}, [2]string{"order_id", f.OrderID},
		[2]string{"draft_id", f.DraftID})
	if f.Number != "" {
		of := " WHERE tenant_id = " + w.Arg(string(scope.Tenant)) + " AND company_id = " + w.Arg(string(scope.Company)) + " AND "
		n := w.Arg(f.Number)
		w.Add("commitment_id IN (SELECT commitment_id FROM brant_pur.purchase_commitment" + of + "po_number = " + n +
			" UNION ALL SELECT commitment_id FROM brant_pur.purchase_commitment_document" + of + "number = " + n + ")")
	}
	if f.Open {
		w.Add("status IN (" + w.Arg(commitment.StatusIssued) + ", " + w.Arg(commitment.StatusConfirmed) + ")")
	}
	if f.Search != "" {
		w.Contains(f.Search, "commitment_id", commitmentNumbered)
	}
	within(&w, "requested_at", f.From, f.Until)
	among(&w, "commitment_id", f.IDs)
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "updated_at", "commitment_id")
	me := w.Arg(s.ActorID)
	total := "NULL::jsonb"
	if f.IDs != nil {
		total = commitmentTotal
	}
	rows, err := exec.Query(ctx, `SELECT commitment_id, `+commitmentNumbered+`, status, row_version, revision, draft_id, order_id, supplier_id,
		currency, supply_valid_until, valid_until, owner_actor_id, requested_at, decided_at, issued_at, sent_at, cancelled_at, updated_at,
		requested_by_kind, requested_by_id, requested_by_id = `+me+` OR EXISTS (SELECT 1 FROM brant_pur.purchase_draft d
			WHERE d.tenant_id = purchase_commitment.tenant_id AND d.company_id = purchase_commitment.company_id
			AND d.draft_id = purchase_commitment.draft_id AND d.prepared_by_id = `+me+`), `+total+`
		FROM brant_pur.purchase_commitment WHERE `+w.SQL()+` ORDER BY updated_at DESC, commitment_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CommitmentListRow, error) {
		var r CommitmentListRow
		var valid, decided, issued, sent, cancelled *time.Time
		err := row.Scan(&r.ID, &r.PONumber, &r.Status, &r.RowVersion, &r.Revision, &r.DraftID, &r.OrderID, &r.SupplierID, &r.Currency,
			&r.SupplyValidUntil, &valid, &r.OwnerActor, &r.RequestedAt, &decided, &issued, &sent, &cancelled, &r.UpdatedAt,
			&r.RequestedKind, &r.RequestedID, &r.Involved, &r.Total)
		r.SupplyValidUntil, r.RequestedAt, r.UpdatedAt = kernel.Instant(r.SupplyValidUntil), kernel.Instant(r.RequestedAt), kernel.Instant(r.UpdatedAt)
		r.ValidUntil, r.DecidedAt, r.IssuedAt, r.SentAt, r.Cancelled = instant(valid), instant(decided), instant(issued), instant(sent), instant(cancelled)
		return r, err
	})
}

// DeliveryFilter narrows a list of deliveries; an empty member does not narrow. Pending keeps the
// deliveries whose latest version awaits its verification.
type DeliveryFilter struct {
	Status, CommitmentID, SupplierID, OrderID, Number, Search string
	Pending                                                   bool
	From, Until                                               *time.Time
	// IDs, when not nil, keeps the rows with these IDs: the audited read of a page that was scanned.
	IDs []string
}

// DeliveryListRow is one delivery of a list: the root row, its commitment's purchase order number
// and what its latest version states of the hand-over. VerifiedVersion is 0 while none is verified.
type DeliveryListRow struct {
	ID, Number, LatestStatus, CommitmentID, PONumber, OrderID, SupplierID, HandoverPlace, SupplierReference, OwnerActor string
	RowVersion, LatestVersion, VerifiedVersion                                                                          int64
	HandedOverAt, CreatedAt, UpdatedAt                                                                                  time.Time
}

// ListDeliveries returns the deliveries of the scope the caller sees, in (updated_at, delivery_id)
// descending order (index supplier_delivery_listing, 000009), each with its latest version (by its
// primary key) and its commitment's purchase order number (by its primary key; a delivery has its
// commitment's owner, so who sees the one sees the other). The commitment narrows by
// supplier_delivery_commitment (000003), the number by supplier_delivery_number (000008), the
// supplier and the order by the indexes of 000009; search matches the ID or the number. A delivery's
// status is verified while a version of it is the verified one, otherwise its latest version's.
func ListDeliveries(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f DeliveryFilter, s listquery.Sight) ([]DeliveryListRow, error) {
	var w listquery.Where
	w.Scope("d", scope)
	equals(&w, [2]string{"d.commitment_id", f.CommitmentID}, [2]string{"d.supplier_id", f.SupplierID}, [2]string{"d.order_id", f.OrderID},
		[2]string{"d.number", f.Number})
	switch f.Status {
	case "":
	case "verified":
		w.Add("d.verified_version IS NOT NULL")
	default:
		w.Add("d.verified_version IS NULL AND v.status = " + w.Arg(f.Status))
	}
	if f.Pending {
		w.Add("v.status = 'recorded'")
	}
	if f.Search != "" {
		w.Contains(f.Search, "d.delivery_id", "d.number")
	}
	within(&w, "v.handed_over_at", f.From, f.Until)
	among(&w, "d.delivery_id", f.IDs)
	w.Sees(s, "d.owner_actor_id", "d.owner_team_id")
	w.After(s, "d.updated_at", "d.delivery_id")
	rows, err := exec.Query(ctx, `SELECT d.delivery_id, coalesce(d.number, ''), v.status, d.row_version, d.commitment_id, coalesce(c.po_number, ''),
		d.order_id, d.supplier_id, d.latest_version, coalesce(d.verified_version, 0), v.handover_place, v.handed_over_at,
		coalesce(v.supplier_reference, ''), d.owner_actor_id, d.created_at, d.updated_at
		FROM brant_pur.supplier_delivery d
		JOIN brant_pur.supplier_delivery_version v ON v.tenant_id = d.tenant_id AND v.company_id = d.company_id
			AND v.delivery_id = d.delivery_id AND v.version = d.latest_version
		JOIN brant_pur.purchase_commitment c ON c.tenant_id = d.tenant_id AND c.company_id = d.company_id AND c.commitment_id = d.commitment_id
		WHERE `+w.SQL()+` ORDER BY d.updated_at DESC, d.delivery_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DeliveryListRow, error) {
		var r DeliveryListRow
		err := row.Scan(&r.ID, &r.Number, &r.LatestStatus, &r.RowVersion, &r.CommitmentID, &r.PONumber, &r.OrderID, &r.SupplierID,
			&r.LatestVersion, &r.VerifiedVersion, &r.HandoverPlace, &r.HandedOverAt, &r.SupplierReference, &r.OwnerActor, &r.CreatedAt, &r.UpdatedAt)
		r.HandedOverAt, r.CreatedAt, r.UpdatedAt = kernel.Instant(r.HandedOverAt), kernel.Instant(r.CreatedAt), kernel.Instant(r.UpdatedAt)
		return r, err
	})
}

// ChangeFilter narrows a list of commitment changes; an empty member does not narrow.
type ChangeFilter struct {
	Status, CommitmentID, SupplierID, OrderID, Number string
	// IDs, when not nil, keeps the rows with these IDs: the audited read of a page that was scanned.
	IDs []string
}

// ChangeListRow is one commitment change of a list, with its commitment's purchase order number and
// owner. Involved says the caller prepared it or requested the commitment.
type ChangeListRow struct {
	ID, Number, CommitmentID, PONumber, Status, OrderID, SupplierID, Currency, Reason, OwnerActor string
	PreparedKind, PreparedID, DecidedKind, DecidedID                                              string
	RowVersion, BaseRevision                                                                      int64
	Involved                                                                                      bool
	PreparedAt, DecidedAt, AppliedAt                                                              time.Time
}

// ListChanges returns the changes of the commitments of the scope the caller sees, in (prepared_at,
// change_id) descending order. The commitment narrows by purchase_commitment_change_commitment
// (000004), the number by purchase_commitment_change_number (000008).
func ListChanges(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ChangeFilter, s listquery.Sight) ([]ChangeListRow, error) {
	var w listquery.Where
	w.Scope("x", scope)
	equals(&w, [2]string{"x.status", f.Status}, [2]string{"x.commitment_id", f.CommitmentID}, [2]string{"x.supplier_id", f.SupplierID},
		[2]string{"x.order_id", f.OrderID}, [2]string{"x.number", f.Number})
	among(&w, "x.change_id", f.IDs)
	w.Sees(s, "c.owner_actor_id", "c.owner_team_id")
	w.After(s, "x.prepared_at", "x.change_id")
	me := w.Arg(s.ActorID)
	rows, err := exec.Query(ctx, `SELECT x.change_id, coalesce(x.number, ''), x.commitment_id, coalesce(c.po_number, ''), x.status, x.row_version,
		x.base_revision, x.order_id, x.supplier_id, x.currency, x.reason, c.owner_actor_id, x.prepared_by_kind, x.prepared_by_id,
		coalesce(x.decided_by_kind, ''), coalesce(x.decided_by_id, ''), x.prepared_by_id = `+me+` OR c.requested_by_id = `+me+`,
		x.prepared_at, x.decided_at, x.applied_at
		FROM brant_pur.purchase_commitment_change x
		JOIN brant_pur.purchase_commitment c ON c.tenant_id = x.tenant_id AND c.company_id = x.company_id AND c.commitment_id = x.commitment_id
		WHERE `+w.SQL()+` ORDER BY x.prepared_at DESC, x.change_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ChangeListRow, error) {
		var r ChangeListRow
		var decided, applied *time.Time
		err := row.Scan(&r.ID, &r.Number, &r.CommitmentID, &r.PONumber, &r.Status, &r.RowVersion, &r.BaseRevision, &r.OrderID, &r.SupplierID,
			&r.Currency, &r.Reason, &r.OwnerActor, &r.PreparedKind, &r.PreparedID, &r.DecidedKind, &r.DecidedID, &r.Involved, &r.PreparedAt,
			&decided, &applied)
		r.PreparedAt, r.DecidedAt, r.AppliedAt = kernel.Instant(r.PreparedAt), instant(decided), instant(applied)
		return r, err
	})
}

// DispositionFilter narrows a list of dispositions; an empty member does not narrow.
type DispositionFilter struct {
	Status, CommitmentID, OrderID string
	// IDs, when not nil, keeps the rows with these IDs: the audited read of a page that was scanned.
	IDs []string
}

// DispositionListRow is one disposition of a list, with its commitment's purchase order number,
// supplier and owner. Involved says the caller requested it.
type DispositionListRow struct {
	ID, CommitmentID, PONumber, Status, OrderID, OrderLineID, SupplierID, Kind, Quantity, UnitID, Reason, OwnerActor string
	RequestedKind, RequestedID, DecidedKind, DecidedID                                                               string
	RowVersion                                                                                                       int64
	Involved                                                                                                         bool
	RequestedAt, DecidedAt                                                                                           time.Time
}

// ListDispositions returns the dispositions of the commitments of the scope the caller sees, in
// (requested_at, disposition_id) descending order. The commitment and the order narrow by the indexes
// of 000006.
func ListDispositions(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f DispositionFilter, s listquery.Sight) ([]DispositionListRow, error) {
	var w listquery.Where
	w.Scope("x", scope)
	equals(&w, [2]string{"x.status", f.Status}, [2]string{"x.commitment_id", f.CommitmentID}, [2]string{"x.order_id", f.OrderID})
	among(&w, "x.disposition_id", f.IDs)
	w.Sees(s, "c.owner_actor_id", "c.owner_team_id")
	w.After(s, "x.requested_at", "x.disposition_id")
	me := w.Arg(s.ActorID)
	rows, err := exec.Query(ctx, `SELECT x.disposition_id, x.commitment_id, coalesce(c.po_number, ''), x.status, x.row_version, x.order_id,
		x.order_line_id, c.supplier_id, x.kind, x.quantity::text, x.unit_id, x.reason, c.owner_actor_id, x.requested_by_kind, x.requested_by_id,
		coalesce(x.decided_by_kind, ''), coalesce(x.decided_by_id, ''), x.requested_by_id = `+me+`, x.requested_at, x.decided_at
		FROM brant_pur.purchase_commitment_disposition x
		JOIN brant_pur.purchase_commitment c ON c.tenant_id = x.tenant_id AND c.company_id = x.company_id AND c.commitment_id = x.commitment_id
		WHERE `+w.SQL()+` ORDER BY x.requested_at DESC, x.disposition_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DispositionListRow, error) {
		var r DispositionListRow
		var decided *time.Time
		var stored string
		if err := row.Scan(&r.ID, &r.CommitmentID, &r.PONumber, &r.Status, &r.RowVersion, &r.OrderID, &r.OrderLineID, &r.SupplierID, &r.Kind,
			&stored, &r.UnitID, &r.Reason, &r.OwnerActor, &r.RequestedKind, &r.RequestedID, &r.DecidedKind, &r.DecidedID, &r.Involved,
			&r.RequestedAt, &decided); err != nil {
			return r, err
		}
		q, err := quantity(stored)
		if err != nil {
			return r, err
		}
		r.Quantity, _ = q.Exact()
		r.RequestedAt, r.DecidedAt = kernel.Instant(r.RequestedAt), instant(decided)
		return r, nil
	})
}

// ReviewFilter narrows a list of allocation reviews: Orders are the orders the caller reads (every order
// with AllOrders), the other members narrow when set.
type ReviewFilter struct {
	AllOrders              bool
	Orders                 []string
	Status, Cause, OrderID string
}

// ReviewListRow is one allocation review of a list: the stored row, without its items.
type ReviewListRow struct {
	ID, OrderID, Cause, Status, Role, SettledKind, SettledID, SupersededBy string
	OrderRevision, RowVersion, ItemCount                                   int64
	OpenedAt, SettledAt, SupersededAt                                      time.Time
}

// ListReviews returns the allocation reviews of the scope whose orders f names, in (opened_at, review_id)
// descending order. An order has one review per revision and cause that touched what PUR holds of it, so
// the reviews of a company are few and the page is sorted without an index of its own; those of one order
// are found through allocation_review_order (000005).
func ListReviews(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ReviewFilter, s listquery.Sight) ([]ReviewListRow, error) {
	if !f.AllOrders && len(f.Orders) == 0 {
		return nil, nil
	}
	var w listquery.Where
	w.Scope("r", scope)
	if !f.AllOrders {
		w.Add("r.order_id = ANY(" + w.Arg(f.Orders) + ")")
	}
	equals(&w, [2]string{"r.status", f.Status}, [2]string{"r.cause", f.Cause}, [2]string{"r.order_id", f.OrderID})
	w.After(s, "r.opened_at", "r.review_id")
	rows, err := exec.Query(ctx, `SELECT r.review_id, r.order_id, r.order_revision, r.cause, r.status, r.row_version, r.responsible_role,
		r.item_count, r.opened_at, coalesce(r.settled_by_kind, ''), coalesce(r.settled_by_id, ''), r.settled_at, coalesce(r.superseded_by, ''),
		r.superseded_at
		FROM brant_pur.allocation_review r WHERE `+w.SQL()+` ORDER BY r.opened_at DESC, r.review_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReviewListRow, error) {
		var r ReviewListRow
		var settled, superseded *time.Time
		err := row.Scan(&r.ID, &r.OrderID, &r.OrderRevision, &r.Cause, &r.Status, &r.RowVersion, &r.Role, &r.ItemCount, &r.OpenedAt,
			&r.SettledKind, &r.SettledID, &settled, &r.SupersededBy, &superseded)
		r.OpenedAt, r.SettledAt, r.SupersededAt = kernel.Instant(r.OpenedAt), instant(settled), instant(superseded)
		return r, err
	})
}
