//go:build integration

package bootstrap_test

import (
	"context"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// A reservation serves the order line it was made for (StockAvailability v2, R29): a shipment that
// names goods held for another order, or for another line of its own order, is refused as it is
// confirmed, says so at the reservation, and moves no stock; one made for the line, and one made for
// no order, ship.
func TestAReservationServesTheOrderLineItWasMadeFor(t *testing.T) {
	w := newFulWorld(t)
	w.useStock()
	admin := w.stockAdmin()
	w.must(enable(w.world, admin))
	w.stockReceive(admin, "mv.goods", "100", "1000", "2026-01-01T00:00:00.000000Z")
	for _, x := range []struct {
		name, order, line string
		ships             bool
	}{{"other", "order.other", "L1", false}, {"line", w.order.ObjectID, "L2", false}, {"own", w.order.ObjectID, "L1", true}, {"house", "", "", true}} {
		reservation, shipment := "res."+x.name, "shipment."+x.name
		_, err := w.c.STK.PlaceReservation(admin, stkapi.PlaceReservation{IdempotencyKey: w.key(), ReservationID: reservation,
			SkuID: w.line.Sku.SkuID, LocationID: "loc.1", BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse, Quantity: "10",
			UnitID: w.line.UnitRef.ID, UnitRevision: w.line.UnitRef.Revision, OrderID: x.order, OrderLineID: x.line})
		w.must(err)
		prepared, err := w.prepareStockLine(shipment, "10", reservation)
		w.must(err)
		w.granted(shipment)
		before := w.stockBalance(admin)
		_, err = w.confirm(w.merch, shipment, prepared.RowVersion)
		if x.ships {
			w.must(err)
			continue
		}
		if code(err) != fulapi.CodeStockReservationConflict || path(err) != "/shipment/lines/0/reservation_id" ||
			reasonOf(err) != "The reservation holds the goods for another order line: name one of this order line, one made for no order, or none" {
			t.Fatalf("a shipment from the reservation %s: %s at %s (%s)", x.name, code(err), path(err), reasonOf(err))
		}
		if after := w.stockBalance(admin); after != before {
			t.Fatalf("a refused shipment moved stock: %+v, before %+v", after, before)
		}
	}
	if bal := w.stockBalance(admin); !sameQty(t, bal.OnHand, "80") || !sameQty(t, bal.Reserved, "20") {
		t.Fatalf("two of the four shipped: %+v", bal)
	}
}

// StockAvailability v2 answers what v1 answers in every other case: a company without STK, and a line
// issued before, whatever its reservation was made for. v1 still asks for no order.
func TestStockAvailabilityV2AnswersWhatV1Answers(t *testing.T) {
	s := newStkWorld(t)
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	s.must(err)
	issue := func(company, shipmentID, reservation, order string) stkapi.StockAvailabilityVerdict {
		t.Helper()
		in := stkapi.StockIssue{ShipmentID: shipmentID, ShipmentLineID: "S1", OrderID: order, OrderLineID: "L1", SkuID: "sku.1", LocationID: "loc.1",
			BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse, ReservationID: reservation, Quantity: "2", UnitID: "PCS", UnitRevision: 1,
			ActorKind: "human", ActorID: "stk.keeper", Epoch: 1, At: time.Now()}
		var v stkapi.StockAvailabilityVerdict
		s.must(bento.ScopeTransactor{DB: db, Scope: s.scope(company)}.WithinTransaction(context.Background(), func(ctx context.Context) error {
			exec, err := db.RequireExecutor(ctx)
			if err != nil {
				return err
			}
			v, err = stkapi.ScanStockAvailability(exec.QueryRow(ctx, stkapi.StockAvailabilityV2SQL, stkapi.StockAvailabilityV2Args(in)...).Scan)
			return err
		}))
		return v
	}
	_, err = s.c.STK.ReceiveStock(s.keeper, receive("mv.r1", "sku.1", "10", "100", "1", ""))
	s.must(err)
	_, err = s.c.STK.PlaceReservation(s.keeper, stkapi.PlaceReservation{IdempotencyKey: s.key(), ReservationID: "res.1", SkuID: "sku.1", LocationID: "loc.1",
		BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse, Quantity: "6", UnitID: "PCS", UnitRevision: 1, OrderID: "order.1", OrderLineID: "L1"})
	s.must(err)

	if v := issue("company.A", "ship.1", "res.1", "order.2"); v.Status != stkapi.AvailabilityOtherOrder || v.Code != stkapi.CodeStockReservationConflict {
		t.Fatalf("goods held for order.1 shipped for order.2: %+v", v)
	}
	first := issue("company.A", "ship.1", "res.1", "order.1")
	if !first.OK() || first.Replayed || first.TotalCostMinor != 200 {
		t.Fatalf("goods held for order.1 shipped for it: %+v", first)
	}
	if again := issue("company.A", "ship.1", "res.1", "order.2"); !again.Replayed || again.MovementID != first.MovementID {
		t.Fatalf("a line issued before: %+v", again)
	}
	if v := callIssue(t, db, s.scope("company.A"), shipment("ship.2", "S1", "sku.1", "res.1", "2")); !v.OK() {
		t.Fatalf("v1 names no order: %+v", v)
	}
	if v := issue("company.A", "ship.3", "", "order.2"); !v.OK() {
		t.Fatalf("goods held for nobody: %+v", v)
	}
	if v := issue("company.A", "ship.4", "res.none", "order.2"); v.Status != stkapi.AvailabilityConflict {
		t.Fatalf("an unknown reservation: %+v", v)
	}
	if v := issue("company.B", "ship.5", "res.1", "order.2"); v.Status != stkapi.AvailabilityDisabled {
		t.Fatalf("a company without STK: %+v", v)
	}
}
