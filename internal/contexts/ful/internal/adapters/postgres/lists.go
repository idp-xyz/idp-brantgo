package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/release"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	docs "go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipmentdocumentset"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// releaseOf reads, as r, the commercial release of scope of the shipment the table with alias of names: one at most.
func releaseOf(of, scope string) string {
	return " FROM brant_ful.commercial_release r WHERE r.tenant_id = " + of + ".tenant_id AND r.company_id = " + of +
		".company_id AND r.shipment_id = " + of + ".shipment_id AND r.scope = '" + scope + "'"
}

// ShipmentFilter narrows a list of shipments; an empty member does not narrow. CommitmentID,
// DeliveryID and ReleaseID keep the shipments with a line that names them, Awaiting the prepared ones
// whose shipment release is not granted.
type ShipmentFilter struct {
	Status, Route, OrderID, CustomerID, CommitmentID, DeliveryID, ReleaseID, Number, Search string
	From, Until                                                                             *time.Time
	Awaiting                                                                                bool
}

// ShipmentListRow is one shipment of a list: the stored row, without its lines, parties and packages,
// how far it is packed and the status of its releases (empty: never evaluated).
type ShipmentListRow struct {
	ID, Number, Profile, Status, Route, OrderID, CustomerID, OwnerActor, PreparedKind, PreparedID string
	Packing, ShipmentRelease, DocumentsRelease                                                    string
	RowVersion, OrderRevision, LineCount                                                          int64
	PreparedAt, ConfirmedAt, CancelledAt                                                          time.Time
}

// ListShipments returns the shipments of the scope the caller sees, in (prepared_at, shipment_id)
// descending order (index shipment_listing, 000016), without locks. A shipment is seen through its
// owner, as GetShipment decides it. The filter's members narrow when set: the order by
// shipment_order (000001), the number by shipment_number (000015), the customer by
// shipment_of_customer (000016); a line's commitment, delivery and quality release by
// shipment_line_commitment (000010), shipment_line_delivery and shipment_line_release (000001);
// what waits for its release by shipment_prepared (000019); search matches the ID or the number.
func ListShipments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ShipmentFilter, s listquery.Sight) ([]ShipmentListRow, error) {
	var w listquery.Where
	w.Scope("s", scope)
	for _, c := range []struct{ column, value string }{{"s.status", f.Status}, {"s.route", f.Route}, {"s.order_id", f.OrderID},
		{"s.customer_id", f.CustomerID}, {"s.number", f.Number}} {
		if c.value != "" {
			w.Add(c.column + " = " + w.Arg(c.value))
		}
	}
	for _, c := range []struct{ column, value string }{{"commitment_id", f.CommitmentID}, {"delivery_id", f.DeliveryID},
		{"quality_release_id", f.ReleaseID}} {
		if c.value != "" {
			w.Add(`EXISTS (SELECT 1 FROM brant_ful.shipment_line l WHERE l.tenant_id = s.tenant_id AND l.company_id = s.company_id
				AND l.shipment_id = s.shipment_id AND l.` + c.column + " = " + w.Arg(c.value) + ")")
		}
	}
	if f.Awaiting {
		w.Add("s.status = 'prepared' AND NOT EXISTS (SELECT 1" + releaseOf("s", release.ScopeShipment) + " AND r.status = 'granted')")
	}
	if f.Search != "" {
		w.Contains(f.Search, "s.shipment_id", "s.number")
	}
	if f.From != nil {
		w.Add("s.prepared_at >= " + w.Arg(*f.From))
	}
	if f.Until != nil {
		w.Add("s.prepared_at < " + w.Arg(*f.Until))
	}
	w.Sees(s, "s.owner_actor_id", "s.owner_team_id")
	w.After(s, "s.prepared_at", "s.shipment_id")
	rows, err := exec.Query(ctx, `SELECT s.shipment_id, coalesce(s.number, ''), s.document_profile, s.status, s.row_version, s.route, s.order_id,
		s.order_revision, s.customer_id, s.line_count, s.owner_actor_id, s.prepared_by_kind, s.prepared_by_id, s.prepared_at, s.confirmed_at,
		s.cancelled_at, CASE WHEN s.packing_records = 0 THEN 'none' WHEN EXISTS (SELECT 1 FROM brant_ful.shipment_packing p
			WHERE p.tenant_id = s.tenant_id AND p.company_id = s.company_id AND p.shipment_id = s.shipment_id AND p.kind = 'actual')
			THEN 'actual' ELSE 'planned' END,
		coalesce((SELECT r.status`+releaseOf("s", release.ScopeShipment)+`), ''),
		coalesce((SELECT r.status`+releaseOf("s", release.ScopeDocuments)+`), '')
		FROM brant_ful.shipment s WHERE `+w.SQL()+` ORDER BY s.prepared_at DESC, s.shipment_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ShipmentListRow, error) {
		var r ShipmentListRow
		var confirmed, cancelled *time.Time
		err := row.Scan(&r.ID, &r.Number, &r.Profile, &r.Status, &r.RowVersion, &r.Route, &r.OrderID, &r.OrderRevision, &r.CustomerID, &r.LineCount,
			&r.OwnerActor, &r.PreparedKind, &r.PreparedID, &r.PreparedAt, &confirmed, &cancelled, &r.Packing, &r.ShipmentRelease, &r.DocumentsRelease)
		r.PreparedAt = kernel.Instant(r.PreparedAt)
		if confirmed != nil {
			r.ConfirmedAt = kernel.Instant(*confirmed)
		}
		if cancelled != nil {
			r.CancelledAt = kernel.Instant(*cancelled)
		}
		return r, err
	})
}

// DocumentSetFilter narrows a list of document sets; an empty member does not narrow. Awaiting keeps
// those whose issued bill of lading waits to be handed over.
type DocumentSetFilter struct {
	Status, ShipmentID, OrderID, CustomerID, Number, Search string
	From, Until                                             *time.Time
	Awaiting                                                bool
}

// DocumentListRow is a draft or issued document version of a listed set.
type DocumentListRow struct {
	Kind, Status, Number string
	Version              int64
	PreparedAt, IssuedAt time.Time
}

// DocumentSetListRow is one document set of a list with its shipment's number, status, customer and
// documents release (empty: never evaluated).
type DocumentSetListRow struct {
	ID, ShipmentID, ShipmentNumber, ShipmentStatus, OrderID, CustomerID, OwnerActor, CreatedKind, CreatedID string
	DocumentsRelease                                                                                        string
	RowVersion, OrderRevision, IssueCount                                                                   int64
	CreatedAt                                                                                               time.Time
	Documents                                                                                               []DocumentListRow
}

// ListDocumentSets returns the document sets of the scope the caller sees, in (created_at,
// document_set_id) descending order, without locks. A set is seen through its shipment's owner or its
// own, as GetDocumentSet decides it. A company has one set per shipment at most, so the page is sorted
// without an index of its own.
func ListDocumentSets(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f DocumentSetFilter, s listquery.Sight) ([]DocumentSetListRow, error) {
	const documentsOf = `SELECT 1 FROM brant_ful.shipment_document d WHERE d.tenant_id = s.tenant_id AND d.company_id = s.company_id
		AND d.document_set_id = s.document_set_id AND `
	var w listquery.Where
	w.Scope("s", scope)
	for _, c := range []struct{ column, value string }{{"s.shipment_id", f.ShipmentID}, {"s.order_id", f.OrderID}, {"sh.customer_id", f.CustomerID}} {
		if c.value != "" {
			w.Add(c.column + " = " + w.Arg(c.value))
		}
	}
	switch f.Status {
	case docs.Draft:
		w.Add("EXISTS (" + documentsOf + "d.status = 'draft')")
	case docs.Issued:
		w.Add("NOT EXISTS (" + documentsOf + "d.status = 'draft')")
	}
	if f.Awaiting {
		w.Add("sh.status <> 'cancelled' AND EXISTS (" + documentsOf + "d.document_kind = 'bill_of_lading' AND d.status = 'issued')" +
			" AND NOT EXISTS (SELECT 1" + releaseOf("s", release.ScopeDocuments) + " AND r.status = 'consumed')")
	}
	if f.Number != "" {
		w.Add("EXISTS (" + documentsOf + "d.number = " + w.Arg(f.Number) + ")")
	}
	if f.Search != "" {
		w.Contains(f.Search, "s.document_set_id", "s.shipment_id", "sh.number", `(SELECT string_agg(d.number, chr(10))
			FROM brant_ful.shipment_document d WHERE d.tenant_id = s.tenant_id AND d.company_id = s.company_id
			AND d.document_set_id = s.document_set_id)`)
	}
	if f.From != nil {
		w.Add("s.created_at >= " + w.Arg(*f.From))
	}
	if f.Until != nil {
		w.Add("s.created_at < " + w.Arg(*f.Until))
	}
	if c := w.SeesClause(s, "sh.owner_actor_id", "sh.owner_team_id"); c != "" {
		w.Add("(" + c + " OR " + w.SeesClause(s, "s.owner_actor_id", "s.owner_team_id") + ")")
	}
	w.After(s, "s.created_at", "s.document_set_id")
	rows, err := exec.Query(ctx, `SELECT s.document_set_id, s.shipment_id, coalesce(sh.number, ''), sh.status, s.order_id, sh.customer_id,
		s.owner_actor_id, s.created_by_kind, s.created_by_id, s.row_version, s.order_revision, s.issue_count, s.created_at,
		coalesce((SELECT r.status`+releaseOf("s", release.ScopeDocuments)+`), '')
		FROM brant_ful.shipment_document_set s JOIN brant_ful.shipment sh ON sh.tenant_id = s.tenant_id AND sh.company_id = s.company_id
			AND sh.shipment_id = s.shipment_id
		WHERE `+w.SQL()+` ORDER BY s.created_at DESC, s.document_set_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DocumentSetListRow, error) {
		var r DocumentSetListRow
		err := row.Scan(&r.ID, &r.ShipmentID, &r.ShipmentNumber, &r.ShipmentStatus, &r.OrderID, &r.CustomerID, &r.OwnerActor, &r.CreatedKind,
			&r.CreatedID, &r.RowVersion, &r.OrderRevision, &r.IssueCount, &r.CreatedAt, &r.DocumentsRelease)
		r.CreatedAt = kernel.Instant(r.CreatedAt)
		return r, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	return out, listedDocuments(ctx, exec, scope, out)
}

// listedDocuments fills the draft and issued document versions of sets, in kind order,
// then version.
func listedDocuments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, sets []DocumentSetListRow) error {
	at := make(map[string]*DocumentSetListRow, len(sets))
	ids := make([]string, 0, len(sets))
	for i := range sets {
		at[sets[i].ID] = &sets[i]
		ids = append(ids, sets[i].ID)
	}
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT document_set_id, document_kind, version, status, number, prepared_at, issued_at
		FROM brant_ful.shipment_document WHERE tenant_id = $1 AND company_id = $2 AND document_set_id = ANY($3) AND status <> 'superseded'
		ORDER BY document_set_id, array_position($4, document_kind), version`, t, c, ids, docs.Kinds())
	if err != nil {
		return err
	}
	var id string
	var d DocumentListRow
	var issued *time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &d.Kind, &d.Version, &d.Status, &d.Number, &d.PreparedAt, &issued}, func() error {
		r := d
		r.PreparedAt = kernel.Instant(d.PreparedAt)
		if issued != nil {
			r.IssuedAt = kernel.Instant(*issued)
		}
		at[id].Documents = append(at[id].Documents, r)
		return nil
	})
	return err
}

// ReleaseFilter narrows a list of commercial releases; an empty member does not narrow.
type ReleaseFilter struct {
	Status, Scope, ShipmentID, OrderID string
	PaymentBlocked                     bool
}

// ReleaseListRow is one commercial release of a list, with its shipment's number, status, customer and
// owner and its latest evaluation (Gates nil for one recorded before 000019). Involved says the caller
// recorded one of its evaluations.
type ReleaseListRow struct {
	ID, ShipmentID, ShipmentNumber, ShipmentStatus   string
	Scope, Status, OrderID, CustomerID, OwnerActor   string
	Guard, Code, Reason, EvaluatedKind, EvaluatedID  string
	PaymentReason, StageID, Currency, ShortfallMinor string
	RowVersion, OrderRevision                        int64
	PaymentBlocked, Involved                         bool
	EvaluatedAt, OpenedAt                            time.Time
	Gates                                            release.Gates
}

// ListReleases returns the commercial releases of the shipments of the scope the caller sees, in
// (opened_at, release_id) descending order, without locks. A release is seen through its shipment's
// owner, as GetRelease decides it. Its latest evaluation is the one of its number of evaluations.
func ListReleases(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ReleaseFilter, s listquery.Sight) ([]ReleaseListRow, error) {
	var w listquery.Where
	w.Scope("r", scope)
	for _, c := range []struct{ column, value string }{{"r.status", f.Status}, {"r.scope", f.Scope}, {"r.shipment_id", f.ShipmentID},
		{"r.order_id", f.OrderID}} {
		if c.value != "" {
			w.Add(c.column + " = " + w.Arg(c.value))
		}
	}
	blocked := "(r.status = 'blocked' AND e.outcome = 'blocked' AND e.guard = " + w.Arg(shipment.GuardPaymentCondition) + ")"
	if f.PaymentBlocked {
		w.Add(blocked)
	}
	w.Sees(s, "s.owner_actor_id", "s.owner_team_id")
	w.After(s, "r.opened_at", "r.release_id")
	me := w.Arg(s.ActorID)
	rows, err := exec.Query(ctx, `SELECT r.release_id, r.shipment_id, coalesce(s.number, ''), s.status, r.scope, r.status, r.row_version, r.order_id,
		r.order_revision, s.customer_id, s.owner_actor_id, coalesce(e.guard, ''), coalesce(e.code, ''), coalesce(e.reason, ''),
		coalesce(`+blocked+`, false), coalesce(e.bindings #>> '{payment_condition,reason}', ''),
		coalesce(e.bindings #>> '{payment_condition,stage_id}', ''), coalesce(e.bindings #>> '{payment_condition,currency}', ''),
		coalesce(e.bindings #>> '{payment_condition,shortfall_minor}', ''), e.evaluated_by_kind, e.evaluated_by_id, e.evaluated_at,
		EXISTS (SELECT 1 FROM brant_ful.commercial_release_evaluation m WHERE m.tenant_id = r.tenant_id AND m.company_id = r.company_id
			AND m.release_id = r.release_id AND m.evaluated_by_id = `+me+`), r.opened_at, e.gates::text
		FROM brant_ful.commercial_release r
		JOIN brant_ful.shipment s ON s.tenant_id = r.tenant_id AND s.company_id = r.company_id AND s.shipment_id = r.shipment_id
		JOIN brant_ful.commercial_release_evaluation e ON e.tenant_id = r.tenant_id AND e.company_id = r.company_id
			AND e.release_id = r.release_id AND e.seq = r.evaluations
		WHERE `+w.SQL()+` ORDER BY r.opened_at DESC, r.release_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReleaseListRow, error) {
		var r ReleaseListRow
		var stored *string
		err := row.Scan(&r.ID, &r.ShipmentID, &r.ShipmentNumber, &r.ShipmentStatus, &r.Scope, &r.Status, &r.RowVersion, &r.OrderID, &r.OrderRevision,
			&r.CustomerID, &r.OwnerActor, &r.Guard, &r.Code, &r.Reason, &r.PaymentBlocked, &r.PaymentReason, &r.StageID, &r.Currency, &r.ShortfallMinor,
			&r.EvaluatedKind, &r.EvaluatedID, &r.EvaluatedAt, &r.Involved, &r.OpenedAt, &stored)
		r.EvaluatedAt, r.OpenedAt = kernel.Instant(r.EvaluatedAt), kernel.Instant(r.OpenedAt)
		if err == nil {
			r.Gates, err = gates(stored)
		}
		return r, err
	})
}

// ReviewFilter narrows a list of shipment reviews: Orders are the orders the caller reads (every order
// with AllOrders), the other members narrow when set.
type ReviewFilter struct {
	AllOrders              bool
	Orders                 []string
	Status, Cause, OrderID string
}

// ReviewListRow is one shipment review of a list: the stored row, without its items.
type ReviewListRow struct {
	ID, OrderID, Cause, Status, Role, SettledKind, SettledID, SupersededBy string
	OrderRevision, RowVersion, ItemCount                                   int64
	OpenedAt, SettledAt, SupersededAt                                      time.Time
}

// ListReviews returns the shipment reviews of the scope whose orders f names, in (opened_at, review_id)
// descending order, without locks. An order has one review per revision and cause that touched what FUL
// holds of it, so the reviews of a company are few and the page is sorted without an index of its own.
func ListReviews(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ReviewFilter, s listquery.Sight) ([]ReviewListRow, error) {
	if !f.AllOrders && len(f.Orders) == 0 {
		return nil, nil
	}
	var w listquery.Where
	w.Scope("r", scope)
	if !f.AllOrders {
		w.Add("r.order_id = ANY(" + w.Arg(f.Orders) + ")")
	}
	for _, c := range []struct{ column, value string }{{"r.status", f.Status}, {"r.cause", f.Cause}, {"r.order_id", f.OrderID}} {
		if c.value != "" {
			w.Add(c.column + " = " + w.Arg(c.value))
		}
	}
	w.After(s, "r.opened_at", "r.review_id")
	rows, err := exec.Query(ctx, `SELECT r.review_id, r.order_id, r.order_revision, r.cause, r.status, r.row_version, r.responsible_role,
		r.item_count, r.opened_at, coalesce(r.settled_by_kind, ''), coalesce(r.settled_by_id, ''), r.settled_at, coalesce(r.superseded_by, ''),
		r.superseded_at
		FROM brant_ful.shipment_review r WHERE `+w.SQL()+` ORDER BY r.opened_at DESC, r.review_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReviewListRow, error) {
		var r ReviewListRow
		var settled, superseded *time.Time
		err := row.Scan(&r.ID, &r.OrderID, &r.OrderRevision, &r.Cause, &r.Status, &r.RowVersion, &r.Role, &r.ItemCount, &r.OpenedAt,
			&r.SettledKind, &r.SettledID, &settled, &r.SupersededBy, &superseded)
		r.OpenedAt = kernel.Instant(r.OpenedAt)
		if settled != nil {
			r.SettledAt = kernel.Instant(*settled)
		}
		if superseded != nil {
			r.SupersededAt = kernel.Instant(*superseded)
		}
		return r, err
	})
}
