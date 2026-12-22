//go:build integration

package bootstrap_test

import (
	"context"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/eventing"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reviews of a consolidation (WBS S7-05 "关联订单变更触发拼柜复核"; SM-FUL-CONSOLIDATION-REVIEW,
// FUL-INV-009) on PostgreSQL 16: TRD's own events of the orders in the container, relayed into the
// composed consumer ful.shipment_review, and the changes FUL's own commands make to its shipments.

// changed runs change on order i of the world and relays TRD's events; it returns the event of eventType.
func (w *consolidationWorld) changed(r *fulReview, i int, eventType string, change func(order string)) eventing.Envelope {
	w.t.Helper()
	defer w.onOrder(w.orders[i])()
	change(w.order.ObjectID)
	e := eventOf(r.relayTRD(), eventType)
	if e.ID == "" {
		w.t.Fatalf("TRD published no %s", eventType)
	}
	return e
}

// consolidationReviews names the reviews of v: number, shipment, order revision, cause and state, who opened it and
// how it was settled.
func consolidationReviews(v fulapi.ConsolidationView) string {
	var out []string
	for _, r := range v.Reviews {
		s := strings.Join([]string{strconvI(r.ReviewNo), r.ShipmentID, strconvI(r.OrderRevision), r.Cause, r.Status, "by", r.OpenedBy.ID}, " ")
		if r.SettledBy != nil {
			s += " " + r.Disposition + " by " + r.SettledBy.ID
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// An amendment of one of three orders, relayed to FUL's consumer, opens the shipment review as before and
// a review of the consolidation the order's shipment is in, once however often the event arrives. Until it
// is replanned nobody loads the container or confirms a shipment of it, and neither disposition is taken.
// The merchandiser cancels the stale shipment, prepares it on the new revision, plans the consolidation
// again with it and settles; the container is loaded. A second amendment after the loading holds it the
// same way: its members do not change any more, so it is cancelled, which closes the review, and loaded
// again under another consolidation, whose shipments are confirmed. This time the shipment on the new
// revision is prepared beside the stale one, which is in no consolidation when it is cancelled: no review.
func TestAnAmendedOrderHoldsTheContainerUntilItIsReplanned(t *testing.T) {
	w := newConsolidationWorld(t)
	r := fulReviewOn(t, w.fulWorld, nil)
	w.three()
	r.relayTRD()
	w.planned("ccn.1", 0, "sh.1", "sh.2", "sh.3")
	amended := w.changed(r, 0, trdapi.EventOrderAmended, func(string) { r.amendedTo("amendment.110", "110") })
	const first = "1 sh.1 2 order_amended open by inbox.ful.shipment_review"
	w.must(r.ev.dispatcher.Publish(context.Background(), amended))
	v := w.consolidation("ccn.1")
	if got := consolidationReviews(v); got != first || v.RowVersion != 2 || v.Status != fulapi.ConsolidationPlanned || v.Reviews[0].OrderID != w.orders[0].ObjectID {
		t.Fatalf("after the amendment, delivered twice: %s, %+v", got, v)
	}
	if rs, err := w.ful.ListShipmentReviews(w.merch, w.orders[0].ObjectID); err != nil || len(rs.ShipmentReviews) != 1 {
		t.Fatalf("the shipment review beside it %+v %v", rs, err)
	}
	for _, id := range []string{"sh.1", "sh.3"} {
		if c := w.fulWorld.shipment(id).Consolidation; c == nil || !c.ReviewOpen || c.RowVersion != 2 {
			t.Fatalf("%s says of its consolidation %+v", id, c)
		}
	}

	refused := func() {
		t.Helper()
		_, err := w.ful.RecordConsolidationLoaded(w.merch, w.loadCmd("ccn.1", 2))
		refusedBecause(t, "a loading under review", err, fulapi.CodeConsolidationNotReady, "/args/consolidation_id",
			"The consolidation has an open review of shipment sh.1 (order_amended): settle it first")
		_, err = w.settled("ccn.1", 2, fulapi.ConsolidationUnaffected)
		refusedBecause(t, "unaffected with a stale shipment", err, kernel.CodeInvalidState, "/args/disposition",
			"Shipment sh.1 is stale (REFERENCE_STALE): plan without it")
		_, err = w.settled("ccn.1", 2, fulapi.ConsolidationReplanned)
		refusedBecause(t, "replanned with nothing changed", err, kernel.CodeInvalidState, "/args/disposition",
			"Shipment sh.1, which review 1 is about, is still a member")
		_, err = w.ful.PlanConsolidation(w.merch, w.planCmd("ccn.1", 2, "sh.1", "sh.2", "sh.3"))
		refusedAt(t, "the stale shipment planned again", err, fulapi.CodeReferenceStale, "/args/shipment_ids/0")
	}
	refused()

	// Replanned: sh.1 leaves, sh.4 of revision 2 takes its place. Cancelling sh.1 while it is a member is a
	// review of its own; one settlement takes both.
	r.cancelled("sh.1", 2)
	w.amendedReleasable(w.orders[0].ObjectID)
	w.ofOrder(0, "sh.4", "90")
	w.measured("sh.4", 1, boxes(9, "2.4", "800", "780"))
	_, err := w.settled("ccn.1", 3, fulapi.ConsolidationReplanned)
	refusedAt(t, "replanned before the plan", err, kernel.CodeInvalidState, "/args/disposition")
	w.planned("ccn.1", 3, "sh.4", "sh.2", "sh.3")
	settle := fulapi.SettleConsolidationReview{IdempotencyKey: w.key(), ConsolidationID: "ccn.1", ExpectedVersion: 4,
		Disposition: fulapi.ConsolidationReplanned, Reason: "合成：订单一减量，按修订 2 重排"}
	s, err := w.ful.SettleConsolidationReview(w.merch, settle)
	if err != nil || s.RowVersion != 5 || s.Status != fulapi.ConsolidationPlanned {
		t.Fatalf("settled %+v %v", s, err)
	}
	if again, err := w.ful.SettleConsolidationReview(w.merch, settle); err != nil || !again.Replayed || again.ActionID != s.ActionID {
		t.Fatalf("the settlement under the same key %+v %v", again, err)
	}
	if rec, err := w.ful.Reconcile(w.merch, settle); err != nil || rec.State != "committed" || rec.ActionID != s.ActionID {
		t.Fatalf("the settlement reconciled %+v %v", rec, err)
	}
	v = w.consolidation("ccn.1")
	if got := consolidationReviews(v); got != "1 sh.1 2 order_amended settled by inbox.ful.shipment_review replanned by merch.1; "+
		"2 sh.1 1 shipment_cancelled settled by merch.1 replanned by merch.1" || v.Reviews[0].Reason != settle.Reason || v.RevisedBy == nil || v.RevisedBy.ID != "merch.1" {
		t.Fatalf("the settled reviews %s %+v", got, v)
	}
	if got := memberLoads(v); got != "sh.2 actual/1 22 9000 8800 10 100PCS; sh.3 actual/1 22 9000 8800 10 100PCS; sh.4 actual/1 21.6 7200 7020 9 90PCS" ||
		v.VolumeUtilisationPct != "96.47" || v.PayloadUtilisationPct != "96.92" {
		t.Fatalf("the members after the replanning %s, %s %s", got, v.VolumeUtilisationPct, v.PayloadUtilisationPct)
	}
	if c := w.fulWorld.shipment("sh.1").Consolidation; c != nil {
		t.Fatalf("sh.1 left and still says %+v", c)
	}
	w.loaded("ccn.1", 5)

	// Loaded, and order 2 is amended: the container is cancelled and loaded another way.
	w.granted("sh.3")
	w.changed(r, 1, trdapi.EventOrderAmended, func(string) { r.amendedTo("amendment.100", "100") })
	_, err = w.confirm(w.merch, "sh.3", 2)
	refusedBecause(t, "a confirmation under review", err, fulapi.CodeConsolidationNotReady, "/args/shipment_id",
		"The shipment is in consolidation ccn.1, which has an open review (order_amended): settle it first")
	_, err = w.settled("ccn.1", 7, fulapi.ConsolidationUnaffected)
	refusedBecause(t, "unaffected with a stale shipment loaded", err, kernel.CodeInvalidState, "/args/disposition",
		"Shipment sh.2 is stale (REFERENCE_STALE): cancel the consolidation")
	cancel := fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.1", ExpectedVersion: 7, Reason: "合成：订单二变更，拆柜重装"}
	x, err := w.ful.CancelConsolidation(w.merch, cancel)
	if err != nil || x.Status != fulapi.ConsolidationCancelled || x.RowVersion != 8 {
		t.Fatalf("cancelled %+v %v", x, err)
	}
	if rec, err := w.ful.Reconcile(w.merch, cancel); err != nil || rec.State != "committed" || rec.ActionID != x.ActionID {
		t.Fatalf("the cancellation reconciled %+v %v", rec, err)
	}
	v = w.consolidation("ccn.1")
	if got := consolidationReviews(v); !strings.HasSuffix(got, "3 sh.2 2 order_amended closed by inbox.ful.shipment_review") || v.Cancellation == nil ||
		v.Cancellation.Reason != cancel.Reason || v.Loading == nil || len(v.Members) != 3 || v.Totals == nil || v.Totals.VolumeCbm != "65.6" {
		t.Fatalf("the cancelled consolidation %s %+v", got, v)
	}
	w.amendedReleasable(w.orders[1].ObjectID)
	w.ofOrder(1, "sh.5", "100")
	w.measured("sh.5", 1, boxes(10, "2.2", "900", "880"))
	w.planned("ccn.2", 0, "sh.4", "sh.5", "sh.3")
	r.cancelled("sh.2", 2)
	w.loaded("ccn.2", 1)
	for _, id := range []string{"sh.4", "sh.5", "sh.3"} {
		if id != "sh.3" {
			w.granted(id)
		}
		if _, err = w.confirm(w.merch, id, 2); err != nil {
			t.Fatalf("%s of the container loaded again: %v", id, err)
		}
	}
	if v = w.consolidation("ccn.2"); len(v.Reviews) != 0 || v.Members[2].ShipmentStatus != fulapi.StatusConfirmed {
		t.Fatalf("the container that left %+v", v)
	}
}

// The other ends of an order hold the container the same way: a cancelled order, and one whose remainder
// is closed after a part of it left on its own. A shipment outside any consolidation is confirmed as
// before, also one a cancelled consolidation let go.
func TestAnOrderThatEndsHoldsTheContainer(t *testing.T) {
	w := newConsolidationWorld(t)
	r := fulReviewOn(t, w.fulWorld, nil)
	w.three()
	w.ofOrder(1, "sh.alone", "10")
	w.granted("sh.alone")
	if _, err := w.confirm(w.merch, "sh.alone", 1); err != nil {
		t.Fatalf("a shipment outside any consolidation: %v", err)
	}
	r.relayTRD()
	w.planned("ccn.1", 0, "sh.1", "sh.2", "sh.3")
	w.loaded("ccn.1", 1)
	w.changed(r, 2, trdapi.EventOrderCancelled, func(order string) { _, err := r.endCancel(order); w.must(err) })
	w.changed(r, 1, trdapi.EventOrderRemainderClosed, func(order string) { _, err := r.endShort(order); w.must(err) })
	v := w.consolidation("ccn.1")
	if got := consolidationReviews(v); got != "1 sh.3 1 order_cancelled open by inbox.ful.shipment_review; "+
		"2 sh.2 1 order_remainder_closed open by inbox.ful.shipment_review" || v.RowVersion != 4 {
		t.Fatalf("the reviews of the ended orders %s, version %d", got, v.RowVersion)
	}
	w.granted("sh.1")
	_, err := w.confirm(w.merch, "sh.1", 2)
	refusedAt(t, "a confirmation under two reviews", err, fulapi.CodeConsolidationNotReady, "/args/shipment_id")
	_, err = w.ful.CancelConsolidation(w.merch, fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.1", ExpectedVersion: 4,
		Reason: "合成：两单终止"})
	w.must(err)
	if got := consolidationReviews(w.consolidation("ccn.1")); strings.Count(got, " closed by ") != 2 {
		t.Fatalf("the cancellation closes both: %s", got)
	}
	if _, err = w.confirm(w.merch, "sh.1", 2); err != nil {
		t.Fatalf("a shipment the cancelled consolidation let go: %v", err)
	}
}

// What FUL's own commands change of a member: before the loading a packing recorded again changes the
// load only; after it, it opens a review — also when an AI agent records it —, what was measured at the
// loading stays, and the merchandiser says that the container is unaffected. A member that is cancelled
// is a review in either state, settled as unaffected only once the container has left. Only a person
// settles, once.
func TestAChangedShipmentHoldsTheContainer(t *testing.T) {
	w := newConsolidationWorld(t)
	w.three()
	w.planned("ccn.1", 0, "sh.1", "sh.2", "sh.3")
	w.measured("sh.2", 2, boxes(10, "2.1", "900", "880"))
	v := w.consolidation("ccn.1")
	if v.RowVersion != 1 || len(v.Reviews) != 0 || v.Totals.VolumeCbm != "67" {
		t.Fatalf("a packing recorded again before the loading %+v", v)
	}
	w.loaded("ccn.1", 1)
	measured := memberLoads(w.consolidation("ccn.1"))
	_, err := w.ful.PlanPacking(w.merch, fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "sh.2", ExpectedVersion: 3,
		Packages: []fulapi.Package{boxes(10, "2", "900", "880")}})
	w.must(err)
	if v = w.consolidation("ccn.1"); v.RowVersion != 2 || len(v.Reviews) != 0 {
		t.Fatalf("a plan is not what was packed: %+v", v)
	}
	again := boxes(10, "2.3", "950", "930")
	again.CartonFrom = 1
	_, err = w.ful.RecordPacking(w.agent, fulapi.RecordPacking{IdempotencyKey: w.key(), ShipmentID: "sh.2", ExpectedVersion: 4,
		Packages: []fulapi.Package{again}, EvidenceIDs: []string{"evidence"}})
	w.must(err)
	v = w.consolidation("ccn.1")
	if got := consolidationReviews(v); got != "1 sh.2 1 packing_recorded_again open by agent.ful" || v.RowVersion != 3 || memberLoads(v) != measured ||
		v.Totals.VolumeCbm != "67" {
		t.Fatalf("a packing recorded again after the loading %s %+v", got, v)
	}
	w.granted("sh.1")
	_, err = w.confirm(w.merch, "sh.1", 2)
	refusedBecause(t, "a confirmation under review", err, fulapi.CodeConsolidationNotReady, "/args/shipment_id",
		"The shipment is in consolidation ccn.1, which has an open review (packing_recorded_again): settle it first")
	_, err = w.settled("ccn.1", 3, fulapi.ConsolidationReplanned)
	refusedAt(t, "replanned, and the shipment is still a member", err, kernel.CodeInvalidState, "/args/disposition")
	_, err = w.settled("ccn.1", 2, fulapi.ConsolidationUnaffected)
	refusedAt(t, "a settlement of another version", err, kernel.CodeVersionConflict, "/args/expected_version")
	_, err = w.ful.SettleConsolidationReview(w.agent, fulapi.SettleConsolidationReview{IdempotencyKey: w.key(), ConsolidationID: "ccn.1",
		ExpectedVersion: 3, Disposition: fulapi.ConsolidationUnaffected, Reason: "x"})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.settled("ccn.1", 3, fulapi.ConsolidationUnaffected)
	w.must(err)
	_, err = w.settled("ccn.1", 4, fulapi.ConsolidationUnaffected)
	refusedBecause(t, "a second settlement", err, kernel.CodeInvalidState, "/args/consolidation_id", "The consolidation has no open review")
	if _, err = w.confirm(w.merch, "sh.1", 2); err != nil {
		t.Fatalf("confirmed once the review is settled: %v", err)
	}

	// A member cancelled after another was confirmed: the container has left. It holds the third shipment
	// until the merchandiser has looked at it, and is then settled as unaffected; its freight is still split
	// by what was measured of all three.
	_, err = w.ful.CancelShipment(w.merch, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.3", ExpectedVersion: 2, Reason: "合成：客户撤货"})
	w.must(err)
	v = w.consolidation("ccn.1")
	if got := consolidationReviews(v); !strings.HasSuffix(got, "2 sh.3 1 shipment_cancelled open by merch.1") || v.RowVersion != 5 ||
		v.Members[2].ShipmentStatus != fulapi.StatusCancelled {
		t.Fatalf("a member cancelled %s %+v", got, v)
	}
	w.granted("sh.2")
	_, err = w.confirm(w.merch, "sh.2", 5)
	refusedBecause(t, "a confirmation while the third is under review", err, fulapi.CodeConsolidationNotReady, "/args/shipment_id",
		"The shipment is in consolidation ccn.1, which has an open review (shipment_cancelled): settle it first")
	_, err = w.ful.CancelConsolidation(w.merch, fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.1", ExpectedVersion: 5,
		Reason: "合成：已开走"})
	refusedBecause(t, "a container that has left cancelled", err, kernel.CodeInvalidState, "/args/consolidation_id",
		"Shipment sh.1 was confirmed: the container has left")
	_, err = w.settled("ccn.1", 5, fulapi.ConsolidationReplanned)
	refusedAt(t, "a container that has left replanned", err, kernel.CodeInvalidState, "/args/disposition")
	_, err = w.settled("ccn.1", 5, fulapi.ConsolidationUnaffected)
	w.must(err)
	if _, err = w.confirm(w.merch, "sh.2", 5); err != nil {
		t.Fatalf("the shipment the review held: %v", err)
	}
	if v = w.consolidation("ccn.1"); memberLoads(v) != measured || v.RowVersion != 6 {
		t.Fatalf("the container that left %+v", v)
	}

	// The same while it is planned: planned without it, and settled as replanned.
	for i, id := range []string{"sh.a", "sh.b", "sh.c"} {
		w.ofOrder(i, id, "10")
		w.measured(id, 1, boxes(1, "2", "100", "90"))
	}
	w.planned("ccn.2", 0, "sh.a", "sh.b", "sh.c")
	_, err = w.ful.CancelShipment(w.merch, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.c", ExpectedVersion: 2, Reason: "合成：客户撤货"})
	w.must(err)
	_, err = w.settled("ccn.2", 2, fulapi.ConsolidationUnaffected)
	refusedBecause(t, "unaffected with a cancelled member planned", err, kernel.CodeInvalidState, "/args/disposition",
		"Shipment sh.c is cancelled and still a member: plan without it")
	w.planned("ccn.2", 2, "sh.b", "sh.a")
	if _, err = w.settled("ccn.2", 3, fulapi.ConsolidationReplanned); err != nil {
		t.Fatalf("replanned without it: %v", err)
	}
	if v = w.consolidation("ccn.2"); memberLoads(v) != "sh.a actual/1 2 100 90 1 10PCS; sh.b actual/1 2 100 90 1 10PCS" || v.RowVersion != 4 {
		t.Fatalf("what is left %+v", v)
	}
}
