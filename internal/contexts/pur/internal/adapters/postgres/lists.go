package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go). Each returns the rows of the scope the caller sees — the owner
// within the caller's data scope, as the read by ID decides it before it asks TRD about the order —
// without locks; a filter that is not set is not in the statement.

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
}

// CommitmentListRow is one commitment of a list: the stored row without its decision's reason,
// acknowledgements and evidence.
type CommitmentListRow struct {
	ID, PONumber, Status, DraftID, OrderID, SupplierID, Currency, OwnerActor          string
	RowVersion, Revision                                                              int64
	SupplyValidUntil, ValidUntil, RequestedAt, DecidedAt, IssuedAt, SentAt, Cancelled time.Time
	UpdatedAt                                                                         time.Time
}

// ListCommitments returns the commitments of the scope the caller sees, in (updated_at,
// commitment_id) descending order (index purchase_commitment_listing, 000009). The order narrows by
// purchase_commitment_order and the purchase order number by purchase_commitment_po_number (000002),
// the supplier by purchase_commitment_of_supplier (000009); search matches the ID or the purchase
// order number.
func ListCommitments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CommitmentFilter, s listquery.Sight) ([]CommitmentListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"status", f.Status}, [2]string{"supplier_id", f.SupplierID}, [2]string{"order_id", f.OrderID},
		[2]string{"draft_id", f.DraftID}, [2]string{"po_number", f.Number})
	if f.Search != "" {
		w.Contains(f.Search, "commitment_id", "po_number")
	}
	within(&w, "requested_at", f.From, f.Until)
	among(&w, "commitment_id", f.IDs)
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "updated_at", "commitment_id")
	rows, err := exec.Query(ctx, `SELECT commitment_id, coalesce(po_number, ''), status, row_version, revision, draft_id, order_id, supplier_id,
		currency, supply_valid_until, valid_until, owner_actor_id, requested_at, decided_at, issued_at, sent_at, cancelled_at, updated_at
		FROM brant_pur.purchase_commitment WHERE `+w.SQL()+` ORDER BY updated_at DESC, commitment_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CommitmentListRow, error) {
		var r CommitmentListRow
		var valid, decided, issued, sent, cancelled *time.Time
		err := row.Scan(&r.ID, &r.PONumber, &r.Status, &r.RowVersion, &r.Revision, &r.DraftID, &r.OrderID, &r.SupplierID, &r.Currency,
			&r.SupplyValidUntil, &valid, &r.OwnerActor, &r.RequestedAt, &decided, &issued, &sent, &cancelled, &r.UpdatedAt)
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
