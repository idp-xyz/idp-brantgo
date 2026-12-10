package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ClaimFilter narrows a list of claims; an empty member does not narrow.
type ClaimFilter struct {
	Status, OrderID, CustomerID, ShipmentID, Number, Search string
}

// ClaimListRow is one claim of a list: the claim row and the kind and amount of its remedy.
type ClaimListRow struct {
	ID, Number, Status, OrderID, CustomerID, ShipmentID, LineID, OrderLineID, SkuID, Shipped, UnitID string
	Currency, Reason, RemedyKind, RemedyAmount, OpenedKind, OpenedID, OwnerActor                     string
	RowVersion                                                                                       int64
	MinorUnits                                                                                       int
	OpenedAt, ClosedAt                                                                               time.Time
}

// ListClaims returns the claims of the scope the caller sees, in (opened_at, claim_id) descending
// order (index claim_case_listing, 000003), without locks. A claim is seen through its owner, as
// GetClaim decides it; its remedy is joined for its kind and amount. The filter's members narrow when
// set: the order by claim_case_order and the shipment by claim_case_shipment_line (000001), the
// number by claim_case_number (000002), the customer by claim_case_of_customer (000003); search
// matches the ID or the number.
func ListClaims(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ClaimFilter, s listquery.Sight) ([]ClaimListRow, error) {
	var w listquery.Where
	w.Scope("c", scope)
	for _, x := range []struct{ column, value string }{{"c.status", f.Status}, {"c.order_id", f.OrderID}, {"c.customer_party_id", f.CustomerID},
		{"c.shipment_id", f.ShipmentID}, {"c.number", f.Number}} {
		if x.value != "" {
			w.Add(x.column + " = " + w.Arg(x.value))
		}
	}
	if f.Search != "" {
		w.Contains(f.Search, "c.claim_id", "c.number")
	}
	w.Sees(s, "c.owner_actor_id", "c.owner_team_id")
	w.After(s, "c.opened_at", "c.claim_id")
	rows, err := exec.Query(ctx, `SELECT c.claim_id, coalesce(c.number, ''), c.status, c.row_version, c.order_id, c.customer_party_id,
		c.shipment_id, c.shipment_line_id, c.order_line_id, c.sku_id, c.shipped_quantity::text, c.unit_id, c.currency_code, c.minor_units, c.reason,
		coalesce(r.kind, ''), coalesce(r.amount_minor, ''), c.opened_by_kind, c.opened_by_id, c.owner_actor_id, c.opened_at, c.closed_at
		FROM brant_clm.claim_case c
		LEFT JOIN brant_clm.claim_remedy r ON r.tenant_id = c.tenant_id AND r.company_id = c.company_id AND r.claim_id = c.claim_id
		WHERE `+w.SQL()+` ORDER BY c.opened_at DESC, c.claim_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ClaimListRow, error) {
		var r ClaimListRow
		var closed *time.Time
		var minor int16
		if err := row.Scan(&r.ID, &r.Number, &r.Status, &r.RowVersion, &r.OrderID, &r.CustomerID, &r.ShipmentID, &r.LineID, &r.OrderLineID,
			&r.SkuID, &r.Shipped, &r.UnitID, &r.Currency, &minor, &r.Reason, &r.RemedyKind, &r.RemedyAmount, &r.OpenedKind, &r.OpenedID, &r.OwnerActor,
			&r.OpenedAt, &closed); err != nil {
			return r, err
		}
		// The shipped quantity as GetClaim states it: the exact decimal of the stored value.
		q, err := quantity(r.Shipped)
		if err != nil {
			return r, err
		}
		r.Shipped, r.MinorUnits, r.OpenedAt = Text(q), int(minor), kernel.Instant(r.OpenedAt)
		if closed != nil {
			r.ClosedAt = kernel.Instant(*closed)
		}
		return r, nil
	})
}
