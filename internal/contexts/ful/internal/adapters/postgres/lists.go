package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ShipmentFilter narrows a list of shipments; an empty member does not narrow. CommitmentID,
// DeliveryID and ReleaseID keep the shipments with a line that names them.
type ShipmentFilter struct {
	Status, Route, OrderID, CustomerID, CommitmentID, DeliveryID, ReleaseID, Number, Search string
	From, Until                                                                             *time.Time
}

// ShipmentListRow is one shipment of a list: the stored row, without its lines, parties and packing.
type ShipmentListRow struct {
	ID, Number, Profile, Status, Route, OrderID, CustomerID, OwnerActor, PreparedKind, PreparedID string
	RowVersion, OrderRevision, LineCount                                                          int64
	PreparedAt, ConfirmedAt, CancelledAt                                                          time.Time
}

// ListShipments returns the shipments of the scope the caller sees, in (prepared_at, shipment_id)
// descending order (index shipment_listing, 000016), without locks. A shipment is seen through its
// owner, as GetShipment decides it. The filter's members narrow when set: the order by
// shipment_order (000001), the number by shipment_number (000015), the customer by
// shipment_of_customer (000016); a line's commitment, delivery and quality release by
// shipment_line_commitment (000010), shipment_line_delivery and shipment_line_release (000001);
// search matches the ID or the number.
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
		s.cancelled_at
		FROM brant_ful.shipment s WHERE `+w.SQL()+` ORDER BY s.prepared_at DESC, s.shipment_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ShipmentListRow, error) {
		var r ShipmentListRow
		var confirmed, cancelled *time.Time
		err := row.Scan(&r.ID, &r.Number, &r.Profile, &r.Status, &r.RowVersion, &r.Route, &r.OrderID, &r.OrderRevision, &r.CustomerID, &r.LineCount,
			&r.OwnerActor, &r.PreparedKind, &r.PreparedID, &r.PreparedAt, &confirmed, &cancelled)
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
