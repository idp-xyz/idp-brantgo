//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The shipment's formal number (S7-12 batch 3; POL document type shipment; Context Map R49): booking
// needs it, so shipment.prepare has POL issue it in its preparation, before FUL's transaction, and the
// shipment is prepared with it.

// shipmentReady releases and delivers 100 of the order's line L1 on commitment.1 for the world's
// shipments, and returns the delivery line and the release.
func (w *fulWorld) shipmentReady() (fulapi.DeliveryLineRef, string) {
	return w.delivered("commitment.1", "100"), w.released("commitment.1", "100")
}

// A shipment is prepared with its number, from the company's rule in force for shipments (the
// fixture's SH-<year>-NNNNN), for its ID as business reference, and keeps it through its packing,
// its confirmation and its cancellation. The read by ID, the order's fulfilment and the event that
// announces the confirmed shipment show it; the catalogue says shipment.prepare takes it. A
// preparation refused — above what the delivery verified, of an order the preparer does not see,
// another request under a taken ID — takes no number, and a preparation answered from the stored
// shipment (the same command again, or the same request under another key: a re-prepare) takes no
// second one.
func TestAShipmentIsPreparedWithItsNumber(t *testing.T) {
	w := newFulWorld(t)
	d, rel := w.shipmentReady()
	_, err := w.prepare(w.merch, "shipment.over", "101", d, rel)
	if code(err) == "" {
		t.Fatal("a shipment above the verified delivery was prepared")
	}
	stranger := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "merch.own"),
		Permissions: []string{fulapi.CommandPrepareShipment, fulapi.PermissionRead, "trd.read", "qlt.read", "number.issue"},
		DataScope:   authorizationScope("own")})
	_, err = w.prepare(stranger, "shipment.stranger", "10", d, rel)
	w.want(err, kernel.CodeReferenceInvalid)
	if n := w.issuedOf(polapi.DocumentTypeShipment); n != 0 {
		t.Fatalf("refused preparations took %d numbers", n)
	}
	cmd := w.prepareCmd("shipment.1", "50", d, rel)
	first, err := w.ful.PrepareShipment(w.merch, cmd)
	w.must(err)
	again, err := w.ful.PrepareShipment(w.merch, cmd)
	w.must(err)
	cmd.IdempotencyKey = w.key()
	answered, err := w.ful.PrepareShipment(w.merch, cmd)
	w.must(err)
	_, err = w.prepare(w.merch, "shipment.1", "40", d, rel)
	w.want(err, fulapi.CodeBusinessKeyConflict)
	if first.Replayed || !again.Replayed || !answered.Replayed || w.shipment("shipment.1").Number != numberOf("SH-", 1) ||
		w.issuedOf(polapi.DocumentTypeShipment) != 1 {
		t.Fatalf("shipment.1: %+v %+v %+v, %q, %d numbers", first, again, answered, w.shipment("shipment.1").Number,
			w.issuedOf(polapi.DocumentTypeShipment))
	}
	_, err = w.prepare(w.merch, "shipment.2", "20", d, rel)
	w.must(err)
	_, err = w.ful.CancelShipment(w.merch, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "shipment.2", ExpectedVersion: 1, Reason: "客户推迟"})
	w.must(err)
	w.granted("shipment.1")
	_, err = w.confirm(w.merch, "shipment.1", 1)
	w.must(err)
	one, two := w.shipment("shipment.1"), w.shipment("shipment.2")
	if one.Status != fulapi.StatusConfirmed || one.Number != numberOf("SH-", 1) || two.Status != fulapi.StatusCancelled || two.Number != numberOf("SH-", 2) {
		t.Fatalf("after confirmation and cancellation: %s %q, %s %q", one.Status, one.Number, two.Status, two.Number)
	}
	f, err := w.ful.GetFulfilment(w.merch, w.order.ObjectID)
	w.must(err)
	var listed []string
	for _, s := range f.Shipments {
		listed = append(listed, s.ShipmentID+"="+s.Number)
	}
	if !slices.Equal(listed, []string{"shipment.1=" + numberOf("SH-", 1), "shipment.2=" + numberOf("SH-", 2)}) {
		t.Fatalf("the order's shipments: %v", listed)
	}
	if e := w.eventOf(fulapi.Source, fulapi.EventShipmentConfirmed, "shipment_id", "shipment.1"); e == nil || e["number"] != numberOf("SH-", 1) {
		t.Fatalf("the event: %v", e)
	}
	if got := w.numbersFor(w.merch, polapi.DocumentTypeShipment, "shipment.1"); !slices.Equal(got, []string{numberOf("SH-", 1)}) {
		t.Fatalf("POL's record: %v", got)
	}
	if by := w.numberedBy(w.merch, polapi.DocumentTypeShipment); !slices.Equal(by, []string{fulapi.CommandPrepareShipment}) {
		t.Fatalf("the catalogue: %v", by)
	}
}

// The same preparation after a transaction that did not commit is prepared with the number POL issued
// the first time (the real preparation: the derived key, no rule named); two preparations of one new
// shipment at once, under two keys, prepare it once — the second is answered from it — with one
// number.
func TestAShipmentsNumberAcrossARollbackAndARace(t *testing.T) {
	w := newFulWorld(t)
	d, rel := w.shipmentReady()
	cmd := w.prepareCmd("shipment.1", "30", d, rel)
	drop := failInsertIn(w.world, "brant_ful.action_result")
	_, err := w.ful.PrepareShipment(w.merch, cmd)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the preparation whose transaction fails: %v", err)
	}
	if _, err = w.ful.GetShipment(w.merch, "shipment.1"); code(err) != kernel.CodeNotFound || w.issuedOf(polapi.DocumentTypeShipment) != 1 {
		t.Fatalf("after the rollback: %v, %d numbers", err, w.issuedOf(polapi.DocumentTypeShipment))
	}
	drop()
	r, err := w.ful.PrepareShipment(w.merch, cmd)
	w.must(err)
	if r.Replayed || w.shipment("shipment.1").Number != numberOf("SH-", 1) || w.issuedOf(polapi.DocumentTypeShipment) != 1 {
		t.Fatalf("the retry: %q (replayed %v)", w.shipment("shipment.1").Number, r.Replayed)
	}
	race := w.prepareCmd("shipment.race", "30", d, rel)
	var wg sync.WaitGroup
	receipts := make([]fulapi.ShipmentReceipt, 2)
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := race
			c.IdempotencyKey = w.key()
			receipts[i], errs[i] = w.ful.PrepareShipment(w.merch, c)
		}()
	}
	wg.Wait()
	w.must(errs[0])
	w.must(errs[1])
	if receipts[0].Replayed == receipts[1].Replayed || w.shipment("shipment.race").Number != numberOf("SH-", 2) ||
		w.issuedOf(polapi.DocumentTypeShipment) != 2 {
		t.Fatalf("one shipment prepared at once twice: %+v, %q, %d numbers", receipts, w.shipment("shipment.race").Number,
			w.issuedOf(polapi.DocumentTypeShipment))
	}
}

// The preparation asks for the number before it locks anything of another context (design 3.8):
// with TRD's order row held by another transaction, the number is issued and the preparation then
// waits in its own transaction, at OrderGuard v1, after FUL's own roots.
func TestTheShipmentsNumberIsTakenWithoutLockingUpstream(t *testing.T) {
	w := newFulWorld(t)
	d, rel := w.shipmentReady()
	held := holdRow(t, w.world, "brant_trd.sales_order", "order_id = '"+w.order.ObjectID+"'")
	w.must(numberedWhileHeld(t, w.world, polapi.DocumentTypeShipment, held, func() error {
		_, err := w.prepare(w.merch, "shipment.1", "30", d, rel)
		return err
	}))
	if n := w.shipment("shipment.1").Number; n != numberOf("SH-", 1) {
		t.Fatalf("the shipment: %q", n)
	}
}

// Without the company's rule, or by a preparer without number.issue, a shipment is not prepared:
// POL's refusal at /args/shipment_id, nothing prepared, nothing taken.
func TestAShipmentWithoutARuleIsRefused(t *testing.T) {
	w := newFulWorld(t)
	d, rel := w.shipmentReady()
	refusedByTheRule(t, w.world, ruleRefusals{docType: polapi.DocumentTypeShipment, fixture: "shipment.seq", path: "/args/shipment_id",
		actor: w.merch, bare: withoutNumberIssue(w.world, "merch.bare", fulapi.CommandPrepareShipment, fulapi.PermissionRead, "qlt.read"),
		run: func(ctx context.Context) error {
			_, err := w.prepare(ctx, "shipment.x", "10", d, rel)
			return err
		},
		written: func() bool {
			_, err := w.ful.GetShipment(w.merch, "shipment.x")
			return code(err) != kernel.CodeNotFound
		}})
}

// A shipment prepared before shipments were numbered has none and keeps none: it is confirmed as
// before, and the event of its confirmation names no number.
func TestAShipmentFromBeforeShipmentsWereNumbered(t *testing.T) {
	w := newFulWorld(t)
	d, rel := w.shipmentReady()
	_, err := w.prepare(w.merch, "shipment.old", "30", d, rel)
	w.must(err)
	unnumbered(w.world, "brant_ful.shipment", "shipment_id", "shipment.old")
	w.granted("shipment.old")
	_, err = w.confirm(w.merch, "shipment.old", 1)
	w.must(err)
	if v := w.shipment("shipment.old"); v.Status != fulapi.StatusConfirmed || v.Number != "" {
		t.Fatalf("the shipment from before: %s %q", v.Status, v.Number)
	}
	if e := w.eventOf(fulapi.Source, fulapi.EventShipmentConfirmed, "shipment_id", "shipment.old"); e == nil || e["number"] != nil {
		t.Fatalf("the event: %v", e)
	}
	if w.issuedOf(polapi.DocumentTypeShipment) != 1 {
		t.Fatalf("numbers: %d", w.issuedOf(polapi.DocumentTypeShipment))
	}
}
