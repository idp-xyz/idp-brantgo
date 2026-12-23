//go:build integration

package bootstrap_test

import (
	"context"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	stkmod "go.idp.xyz/idp-brant/internal/contexts/stk"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// The goods received for one purchase line are capped together (PUR-INV-008): commitment.1 buys 120
// of L1, and its receipts — whatever balances they go to — take in no more. A receipt above that is
// SUPPLIER_DELIVERY_EXCEEDED, as PUR refuses the line's supplier deliveries, and says what the line
// buys and what its other receipts took in; the same command again counts once. Two receipts of the
// line to two balances, which share no row, come one after the other: the second waits for the first
// to commit and is judged with it.
func TestReceiptsOfOnePurchaseLineAreCappedTogether(t *testing.T) {
	w := newFulPurWorld(t)
	w.must(enable(w.world, w.assign("admin.stk", "administrator")))
	buyer := w.assign("buyer.stk", "purchaser")
	cmd := func(id, location, qty string) stkapi.ReceiveStock {
		c := receive(id, w.line.Sku.SkuID, qty, "500", "1", "2026-01-01T00:00:00.000000Z")
		c.LocationID, c.UnitID, c.UnitRevision = location, w.line.UnitRef.ID, w.line.UnitRef.Revision
		c.SourceKind, c.SourceID, c.SourceLineID = stkapi.SourceCommitment, "commitment.1", "L1"
		return c
	}
	take := func(c stkapi.ReceiveStock) error { _, err := w.c.STK.ReceiveStock(buyer, c); return err }
	refused := func(err error, reason string) {
		t.Helper()
		if code(err) != stkapi.CodeSupplierDeliveryExceeded || path(err) != "/args/quantity" || reasonOf(err) != reason {
			t.Fatalf("got %s at %s (%s), want %s: %s", code(err), path(err), reasonOf(err), stkapi.CodeSupplierDeliveryExceeded, reason)
		}
	}

	refused(take(cmd("mv.whole", "loc.1", "120.000001")), "Line L1 buys 120; its other receipts took in 0")
	first := cmd("mv.first", "loc.1", "70")
	w.must(take(first))
	w.must(take(first))
	refused(take(cmd("mv.again", "loc.2", "70")), "Line L1 buys 120; its other receipts took in 70")

	one, two := cmd("mv.one", "loc.2", "30"), cmd("mv.two", "loc.3", "30")
	pid, release := ledgerBlocker(w.world, "brant_stk", stkapi.CommandReceive, one.IdempotencyKey)
	oneDone, twoDone := make(chan error, 1), make(chan error, 1)
	go func() { oneDone <- take(one) }()
	if !awaitInHold(t, "the first receipt holds the line", func() bool { return blockedOn(w.world, pid, 1) > 0 }, oneDone) {
		t.FailNow()
	}
	go func() { twoDone <- take(two) }()
	if !awaitInHold(t, "the second receipt waits for the first", func() bool { return blockedOn(w.world, pid, 2) > 0 }, twoDone) {
		t.FailNow()
	}
	release()
	w.must(<-oneDone)
	refused(<-twoDone, "Line L1 buys 120; its other receipts took in 100")
	w.must(take(cmd("mv.last", "loc.3", "20")))
	refused(take(cmd("mv.more", "loc.1", "0.000001")), "Line L1 buys 120; its other receipts took in 120")
}

// What of a line was approved to be held for reuse caps the receipts that cite it as such, together.
func TestReceiptsOfAHoldForReuseAreCappedTogether(t *testing.T) {
	s := newStkWorld(t)
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	s.must(err)
	stock, err := stkmod.New(db, s.c.CAT, fakeReceipts{req: purapi.ReceiptRequest{CommitmentID: "c.1", OrderLineID: "L1", Status: "issued", SkuID: "sku.1",
		UnitID: "PCS", UnitRevision: 1, OrderedQuantity: "120", Currency: "USD", MinorUnits: 2, DirectShip: true, HoldForReuse: true,
		HoldForReuseQuantity: "10"}}, s.c.POL)
	s.must(err)
	take := func(ctx context.Context, id, qty string) error {
		c := receive(id, "sku.1", qty, "100", "1", "")
		c.SourceKind, c.SourceID, c.SourceLineID = stkapi.SourceHoldForReuse, "c.1", "L1"
		_, err := stock.ReceiveStock(ctx, c)
		return err
	}
	s.must(take(s.keeper, "mv.h1", "6"))
	if err = take(s.keeper, "mv.h2", "6"); code(err) != stkapi.CodeSupplierDeliveryExceeded || path(err) != "/args/quantity" ||
		reasonOf(err) != "Line L1 holds for reuse 10; its other receipts took in 6" {
		t.Fatalf("a hold of 10 received twice by 6: %s at %s (%s)", code(err), path(err), reasonOf(err))
	}
	s.must(take(s.keeper, "mv.h3", "4"))
}
