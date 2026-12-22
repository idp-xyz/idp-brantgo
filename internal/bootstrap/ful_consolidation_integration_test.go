//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// WBS S7-05, FUL part, on PostgreSQL 16: several orders in one container (tactical model
// FUL-AGG-ContainerConsolidation, SM-FUL-CONSOLIDATION, SM-FUL-CONSOLIDATION-REVIEW, FUL-INV-008,
// FUL-INV-009; Context Map R27, R49, R74). Python V0.50 has no fulfilment context: the tests cite the
// WBS row and design IDs.
//
// The world is the shipment documents' (newFulDocWorld: TRD's, POL's, PTY's, CNX's, STL's and QLT's real
// guards, PUR's deliveries on the in-memory port, a verified forwarder) with three orders of customer.1,
// 120 PCS each and all releasable, and POL's container_spec container.40hq of 68 CBM and 26000 KG. The
// role template merchandiser holds the four commands.

type consolidationWorld struct {
	*fulDocWorld
	orders []trdapi.OrderReceipt
	hq     polapi.ConfigRef
}

func newConsolidationWorld(t *testing.T) *consolidationWorld {
	t.Helper()
	w := &consolidationWorld{fulDocWorld: newFulDocWorld(t)}
	w.orders = []trdapi.OrderReceipt{w.order, w.activeOrder("quote.2"), w.activeOrder("quote.3")}
	w.payable(w.orders[1])
	w.payable(w.orders[2])
	w.hq = w.containerSpec("container.40hq", 0, polapi.Container40HQ, "68", "26000")
	return w
}

// containerSpec publishes the next revision of container_spec id, whose root is at expected.
func (w *consolidationWorld) containerSpec(id string, expected int64, containerType, volume, payload string) polapi.ConfigRef {
	w.t.Helper()
	return w.configure(w.author, w.reviewer, polapi.KindContainerSpec, id, expected, w.win.from, time.Time{}, polapi.ConfigData{
		ContainerSpec: &polapi.ContainerSpec{Name: id, ContainerType: containerType, NetVolumeCbm: volume, PayloadKg: payload}}, true)
}

// ofOrder has the merchandiser prepare shipment id of quantity PCS of order i, from a commitment of its
// own.
func (w *consolidationWorld) ofOrder(i int, id, quantity string) {
	w.t.Helper()
	defer w.onOrder(w.orders[i])()
	commitment := "commitment." + id
	_, err := w.prepare(w.merch, id, quantity, w.delivered(commitment, quantity), w.released(commitment, quantity))
	w.must(err)
}

// boxes are cartons of 10 PCS of line S1, each of volume CBM, gross and net KG.
func boxes(cartons int64, volume, gross, net string) fulapi.Package {
	return fulapi.Package{Cartons: cartons, Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "10"}}, GrossWeightKg: gross,
		NetWeightKg: net, VolumeCbm: volume}
}

// measured has ctx record the actual packing ps of shipment id at expected.
func (w *consolidationWorld) measured(id string, expected int64, ps ...fulapi.Package) {
	w.t.Helper()
	next := int64(1)
	for i := range ps {
		ps[i].CartonFrom = next
		next += ps[i].Cartons
	}
	_, err := w.ful.RecordPacking(w.merch, fulapi.RecordPacking{IdempotencyKey: w.key(), ShipmentID: id, ExpectedVersion: expected, Packages: ps,
		EvidenceIDs: []string{"evidence"}})
	w.must(err)
}

// three prepares sh.1, sh.2 and sh.3, 100 PCS of each order, and records their actual packing: 24, 22
// and 22 CBM and 8000, 9000 and 9000 KG, exactly what the 40HQ takes. Each is then at row version 2.
func (w *consolidationWorld) three() []string {
	w.t.Helper()
	for i, p := range []fulapi.Package{boxes(10, "2.4", "800", "780"), boxes(10, "2.2", "900", "880"), boxes(10, "2.2", "900", "880")} {
		id := "sh." + strconvI(int64(i+1))
		w.ofOrder(i, id, "100")
		w.measured(id, 1, p)
	}
	return []string{"sh.1", "sh.2", "sh.3"}
}

func (w *consolidationWorld) planCmd(id string, expected int64, shipments ...string) fulapi.PlanConsolidation {
	return fulapi.PlanConsolidation{IdempotencyKey: w.key(), ConsolidationID: id, ExpectedVersion: expected, ContainerType: polapi.Container40HQ,
		ContainerSpecRef: ref(w.hq), ShipmentIDs: shipments}
}

func (w *consolidationWorld) loadCmd(id string, expected int64) fulapi.RecordConsolidationLoaded {
	return fulapi.RecordConsolidationLoaded{IdempotencyKey: w.key(), ConsolidationID: id, ExpectedVersion: expected, ContainerNo: "CSQU3054383",
		SealNo: "SEAL-7781", LoadedAt: kernel.FormatTimestamp(time.Now().Add(-time.Minute)), EvidenceIDs: []string{"evidence"}}
}

// planned and loaded have the merchandiser do it and require it done.
func (w *consolidationWorld) planned(id string, expected int64, shipments ...string) fulapi.Receipt {
	w.t.Helper()
	r, err := w.ful.PlanConsolidation(w.merch, w.planCmd(id, expected, shipments...))
	w.must(err)
	return r
}

func (w *consolidationWorld) loaded(id string, expected int64) fulapi.Receipt {
	w.t.Helper()
	r, err := w.ful.RecordConsolidationLoaded(w.merch, w.loadCmd(id, expected))
	w.must(err)
	return r
}

func (w *consolidationWorld) settled(id string, expected int64, disposition string) (fulapi.Receipt, error) {
	return w.ful.SettleConsolidationReview(w.merch, fulapi.SettleConsolidationReview{IdempotencyKey: w.key(), ConsolidationID: id,
		ExpectedVersion: expected, Disposition: disposition, Reason: "合成：拼柜复核完成"})
}

func (w *consolidationWorld) consolidation(id string) fulapi.ConsolidationView {
	w.t.Helper()
	v, err := w.ful.GetConsolidation(w.merch, id)
	w.must(err)
	return v
}

// refusedBecause is refusedAt with the reason a person reads.
func refusedBecause(t *testing.T, what string, err error, wantCode, wantPath, wantReason string) {
	t.Helper()
	refusedAt(t, what, err, wantCode, wantPath)
	if got := reason(err); got != wantReason {
		t.Fatalf("%s: %q, want %q", what, got, wantReason)
	}
}

// memberLoads names what each member of v takes: shipment, packing record, CBM, gross and net KG, cartons,
// pieces.
func memberLoads(v fulapi.ConsolidationView) string {
	var out []string
	for _, m := range v.Members {
		s := m.ShipmentID + " " + m.PackingKind + "/" + strconvI(m.PackingVersion)
		if l := m.Load; l != nil {
			s += " " + strings.Join([]string{l.VolumeCbm, l.GrossWeightKg, l.NetWeightKg, strconvI(l.CartonCount), l.Pieces + l.UnitID}, " ")
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// WBS S7-05 "多单拼装 40HQ 时单柜容积／载重准确校核": an AI agent plans a 40HQ of three orders of one customer. A
// thousandth of a CBM above its net volume is refused with both utilisations and by how much; exactly at
// its volume and its payload it passes, with the plan of a shipment that is not packed yet. Nobody
// confirms a shipment of it before it is loaded, which is a person's to record, needs what was measured of
// every shipment and is judged on that again. What was measured is kept; the three shipments are then
// confirmed, and the container that left is not cancelled. The commands are answered once per key, and a
// new consolidation once per request; nothing new is published.
func TestThreeOrdersFillOneContainerToItsLimit(t *testing.T) {
	w := newConsolidationWorld(t)
	agent := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.load"), DataScope: "company",
		Permissions: []string{fulapi.CommandPlanConsolidation, fulapi.CommandRecordConsolidationLoaded, fulapi.CommandCancelConsolidation,
			fulapi.CommandSettleConsolidationReview, fulapi.PermissionRead, "pol.read", "evd.read"}})
	for i, id := range []string{"sh.1", "sh.2", "sh.3"} {
		w.ofOrder(i, id, "100")
	}
	_, err := w.ful.PlanConsolidation(agent, w.planCmd("ccn.1", 0, "sh.1", "sh.2", "sh.3"))
	refusedBecause(t, "a shipment without a packing", err, kernel.CodeInvalidState, "/args/shipment_ids/0",
		"Shipment sh.1 has no packing with its weights and volume: plan or record it first")
	_, err = w.ful.PlanPacking(w.merch, fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "sh.1", ExpectedVersion: 1,
		Packages: []fulapi.Package{boxes(10, "2.4", "800", "780")}})
	w.must(err)
	w.measured("sh.2", 1, boxes(10, "2.2", "900", "880"))
	w.measured("sh.3", 1, boxes(9, "2.2", "900", "880"), boxes(1, "2.201", "900", "880"))

	_, err = w.ful.PlanConsolidation(agent, w.planCmd("ccn.1", 0, "sh.1", "sh.2", "sh.3"))
	refusedBecause(t, "0.001 CBM above the net volume", err, fulapi.CodeContainerCapacityExceeded, "/args/container_type",
		"30 cartons take 68.001 CBM, 100.00 % of the 68 CBM a 40HQ takes, and weigh 26000 KG gross, 100.00 % of its 26000 KG payload: 0.001 CBM too much")
	if n := w.count("company.A", "brant_ful.container_consolidation"); n != 0 {
		t.Fatalf("a refused plan stored %d consolidations", n)
	}
	w.measured("sh.3", 2, boxes(9, "2.2", "900", "880"), boxes(1, "2.2", "900.5", "880"))
	_, err = w.ful.PlanConsolidation(agent, w.planCmd("ccn.1", 0, "sh.1", "sh.2", "sh.3"))
	refusedBecause(t, "0.5 KG above the payload", err, fulapi.CodeContainerCapacityExceeded, "/args/container_type",
		"30 cartons take 68 CBM, 100.00 % of the 68 CBM a 40HQ takes, and weigh 26000.5 KG gross, 100.00 % of its 26000 KG payload: 0.5 KG too much")

	w.measured("sh.3", 3, boxes(10, "2.2", "900", "880"))
	plan := w.planCmd("ccn.1", 0, "sh.1", "sh.2", "sh.3")
	plan.Note = "合成：三单拼一柜"
	p, err := w.ful.PlanConsolidation(agent, plan)
	if err != nil || p.Status != fulapi.ConsolidationPlanned || p.RowVersion != 1 || p.ObjectID != "ccn.1" || p.Replayed {
		t.Fatalf("exactly at both limits: %+v %v", p, err)
	}
	if again, err := w.ful.PlanConsolidation(agent, plan); err != nil || !again.Replayed || again.ActionID != p.ActionID {
		t.Fatalf("the same key %+v %v", again, err)
	}
	plan.IdempotencyKey = w.key()
	if same, err := w.ful.PlanConsolidation(agent, plan); err != nil || !same.Replayed || same.ActionID == p.ActionID || same.RowVersion != 1 {
		t.Fatalf("the same request under another key %+v %v", same, err)
	}
	_, err = w.ful.PlanConsolidation(agent, w.planCmd("ccn.1", 0, "sh.1", "sh.2"))
	refusedAt(t, "another request under the same ID", err, fulapi.CodeBusinessKeyConflict, "/args/consolidation_id")
	_, err = w.ful.PlanConsolidation(agent, w.planCmd("ccn.1", 7, "sh.1", "sh.2"))
	refusedAt(t, "a plan of another version", err, kernel.CodeVersionConflict, "/args/expected_version")

	v := w.consolidation("ccn.1")
	if v.Status != fulapi.ConsolidationPlanned || v.CustomerID != "customer.1" || v.DocumentProfile != "generic" || v.ContainerType != "40HQ" ||
		v.ContainerSpecRef != plan.ContainerSpecRef || v.NetVolumeCbm != "68" || v.PayloadKg != "26000" || v.PlannedBy.ID != "agent.load" ||
		v.RevisedBy != nil || v.Note != plan.Note || v.Totals == nil || *v.Totals != (fulapi.LoadView{VolumeCbm: "68", GrossWeightKg: "26000",
		NetWeightKg: "25400", CartonCount: 30, Pieces: "300", UnitID: "PCS"}) || v.VolumeUtilisationPct != "100.00" || v.PayloadUtilisationPct != "100.00" ||
		len(v.Reviews) != 0 || v.Loading != nil {
		t.Fatalf("the planned consolidation %+v", v)
	}
	if got := memberLoads(v); got != "sh.1 plan/1 24 8000 7800 10 100PCS; sh.2 actual/1 22 9000 8800 10 100PCS; sh.3 actual/3 22 9000 8800 10 100PCS" {
		t.Fatalf("its members: %s", got)
	}
	for i, m := range v.Members {
		if m.Order != (fulapi.OrderBinding{OrderID: w.orders[i].ObjectID, OrderRevision: 1, OrderHash: w.orders[i].OrderHash}) ||
			m.ShipmentStatus != fulapi.StatusPrepared || m.ShipmentNumber == "" {
			t.Fatalf("member %+v", m)
		}
	}
	if c := w.fulWorld.shipment("sh.2").Consolidation; c == nil || *c != (fulapi.ShipmentConsolidation{ConsolidationID: "ccn.1", Status: "planned", RowVersion: 1}) {
		t.Fatalf("the shipment's read names its consolidation %+v", c)
	}

	// Loading: a person's, on what was measured of every shipment.
	w.granted("sh.2")
	_, err = w.confirm(w.merch, "sh.2", 2)
	refusedBecause(t, "a shipment of a container not loaded", err, fulapi.CodeConsolidationNotReady, "/args/shipment_id",
		"The shipment is in consolidation ccn.1, which is not loaded: record its loading first")
	_, err = w.ful.RecordConsolidationLoaded(agent, w.loadCmd("ccn.1", 1))
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.ful.RecordConsolidationLoaded(w.merch, w.loadCmd("ccn.1", 1))
	refusedBecause(t, "a shipment not measured", err, fulapi.CodeConsolidationNotReady, "/args/consolidation_id",
		"Shipment sh.1 has no actual packing: record what was packed first")
	w.measured("sh.1", 2, boxes(9, "2.4", "800", "780"), boxes(1, "2.401", "800", "780"))
	_, err = w.ful.RecordConsolidationLoaded(w.merch, w.loadCmd("ccn.1", 1))
	refusedBecause(t, "0.001 CBM above as measured", err, fulapi.CodeContainerCapacityExceeded, "/args/consolidation_id",
		"30 cartons take 68.001 CBM, 100.00 % of the 68 CBM a 40HQ takes, and weigh 26000 KG gross, 100.00 % of its 26000 KG payload: 0.001 CBM too much")
	w.measured("sh.1", 3, boxes(10, "2.4", "800", "779.5"))
	mistyped := w.loadCmd("ccn.1", 1)
	mistyped.ContainerNo = "CSQU3054384"
	_, err = w.ful.RecordConsolidationLoaded(w.merch, mistyped)
	refusedBecause(t, "a container number whose check digit fails", err, kernel.CodeInvalidKnownValue, "/args/container_no",
		"The check digit of CSQU305438 is 3, not 4: a letter or digit was mistyped")
	_, err = w.ful.RecordConsolidationLoaded(w.merch, w.loadCmd("ccn.1", 2))
	refusedAt(t, "a loading of another version", err, kernel.CodeVersionConflict, "/args/expected_version")
	unread := w.loadCmd("ccn.1", 1)
	unread.EvidenceIDs = []string{"evidence", "src.none"}
	_, err = w.ful.RecordConsolidationLoaded(w.merch, unread)
	refusedAt(t, "evidence nobody registered", err, kernel.CodeReferenceInvalid, "/args/evidence_ids/1")
	early := w.loadCmd("ccn.1", 1)
	early.LoadedAt = kernel.FormatTimestamp(time.Now().Add(time.Hour))
	_, err = w.ful.RecordConsolidationLoaded(w.merch, early)
	refusedAt(t, "a loading in the future", err, kernel.CodeInvalidKnownValue, "/args/loaded_at")
	load := w.loadCmd("ccn.1", 1)
	l, err := w.ful.RecordConsolidationLoaded(w.merch, load)
	if err != nil || l.Status != fulapi.ConsolidationLoaded || l.RowVersion != 2 {
		t.Fatalf("loaded %+v %v", l, err)
	}
	if again, err := w.ful.RecordConsolidationLoaded(w.merch, load); err != nil || !again.Replayed || again.ActionID != l.ActionID {
		t.Fatalf("the loading under the same key %+v %v", again, err)
	}
	if rec, err := w.ful.Reconcile(w.merch, load); err != nil || rec.State != "committed" || rec.ActionID != l.ActionID || rec.ObjectID != "ccn.1" {
		t.Fatalf("reconciled %+v %v", rec, err)
	}
	_, err = w.ful.PlanConsolidation(w.merch, w.planCmd("ccn.1", 2, "sh.1", "sh.2"))
	refusedBecause(t, "a plan of a loaded container", err, kernel.CodeInvalidState, "/args/consolidation_id",
		"The consolidation is loaded: its members do not change any more; cancel it to load another way")

	v = w.consolidation("ccn.1")
	if got := memberLoads(v); got != "sh.1 actual/2 24 8000 7795 10 100PCS; sh.2 actual/1 22 9000 8800 10 100PCS; sh.3 actual/3 22 9000 8800 10 100PCS" {
		t.Fatalf("what was measured: %s", got)
	}
	if x := v.Loading; x == nil || x.ContainerNo != "CSQU3054383" || x.SealNo != "SEAL-7781" || kernel.FormatTimestamp(x.LoadedAt) != load.LoadedAt ||
		len(x.EvidenceIDs) != 1 || x.RecordedBy.ID != "merch.1" || x.AuthorityEpoch == 0 {
		t.Fatalf("the loading %+v", x)
	}
	for i, id := range []string{"sh.1", "sh.2", "sh.3"} {
		if id != "sh.2" {
			w.granted(id)
		}
		if _, err = w.confirm(w.merch, id, []int64{4, 2, 4}[i]); err != nil {
			t.Fatalf("%s of the loaded container: %v", id, err)
		}
	}
	_, err = w.ful.CancelConsolidation(w.merch, fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.1", ExpectedVersion: 2,
		Reason: "合成"})
	refusedBecause(t, "a container that left", err, kernel.CodeInvalidState, "/args/consolidation_id",
		"Shipment sh.1 was confirmed: the container has left")
	if n, releases := len(w.events("company.A", fulapi.Source)), len(w.fulEventsOf(fulapi.EventCommercialReleaseGranted)); n != 6 || releases != 3 ||
		len(w.fulEvents()) != 3 {
		t.Fatalf("FUL published %d events, want the three releases (%d) and the three confirmations only", n, releases)
	}
}

// otherCustomer answers for order id as if customer had placed it.
type otherCustomer struct {
	ful.Orders
	id, customer string
}

func (o otherCustomer) ResolveActiveOrders(ctx context.Context, ids []string) (map[string]trdapi.ActiveOrderFact, error) {
	out, err := o.Orders.ResolveActiveOrders(ctx, ids)
	if f, ok := out[o.id]; ok {
		f.CustomerRef.PartyID = o.customer
		out[o.id] = f
	}
	return out, err
}

// "允许同模板同客户多订单拼柜并严禁跨模板混装": a shipment of an apparel order among generic ones is refused —
// apparel shipments share a container of their own —, and one of another customer. So are a shipment the
// planner does not see, one that is not prepared, one in another standing consolidation, bookings that
// contradict the container or one another, and a container specification that is unknown, of another
// container or replaced meanwhile. Each refusal names the shipment; nothing is stored.
func TestWhatDoesNotGoIntoOneContainer(t *testing.T) {
	w := newConsolidationWorld(t)
	ids := w.three()
	plan := func(shipments ...string) error {
		_, err := w.ful.PlanConsolidation(w.merch, w.planCmd("ccn.x", 0, shipments...))
		return err
	}

	generic := w.line
	_, err := w.c.EXT.Enable(w.author, plugin.EnablePlugin{IdempotencyKey: w.key(), PluginID: plugin.ApparelPluginID})
	w.must(err)
	w.apparelOrder("apparel", nil)
	for _, id := range []string{"sh.apparel", "sh.apparel.2"} {
		_, err = w.prepare(w.merch, id, "50", w.delivered("commitment."+id, "50"), w.released("commitment."+id, "50"))
		w.must(err)
		_, err = w.c.FUL.PlanPacking(w.merch, fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: id, ExpectedVersion: 1,
			Packages: []fulapi.Package{boxes(5, "0.05", "8", "7")}})
		w.must(err)
	}
	w.order, w.line = w.orders[0], generic
	refusedBecause(t, "an apparel shipment among generic ones", plan("sh.1", "sh.2", "sh.apparel"), fulapi.CodeConsolidationProfileMismatch,
		"/args/shipment_ids/2", "Shipment sh.apparel is apparel, shipment sh.1 is generic; plan a container for each")
	w.planned("ccn.apparel", 0, "sh.apparel", "sh.apparel.2")
	if v := w.consolidation("ccn.apparel"); v.DocumentProfile != "apparel" || v.Totals.VolumeCbm != "0.5" || v.VolumeUtilisationPct != "0.74" {
		t.Fatalf("two apparel shipments in one container %+v", v)
	}

	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	up := w.ful.Upstream
	up.Orders = otherCustomer{Orders: up.Orders, id: w.orders[1].ObjectID, customer: "customer.2"}
	other, err := ful.New(db, up)
	w.must(err)
	func() {
		defer w.onOrder(w.orders[1])()
		_, err = other.PrepareShipment(w.merch, w.prepareCmd("sh.other", "10", w.delivered("commitment.other", "10"), w.released("commitment.other", "10")))
		w.must(err)
	}()
	refusedBecause(t, "a shipment of another customer", plan("sh.1", "sh.other"), fulapi.CodeConsolidationCustomerMismatch, "/args/shipment_ids/1",
		"Shipment sh.other is of customer customer.2, shipment sh.1 of customer customer.1")

	refusedBecause(t, "an unknown shipment", plan("sh.1", "sh.none"), kernel.CodeReferenceInvalid, "/args/shipment_ids/1", "No shipment the actor sees")
	w.ofOrder(0, "sh.gone", "10")
	_, err = w.ful.CancelShipment(w.merch, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.gone", ExpectedVersion: 1, Reason: "合成"})
	w.must(err)
	refusedBecause(t, "a cancelled shipment", plan("sh.gone", "sh.2"), kernel.CodeInvalidState, "/args/shipment_ids/0",
		"Shipment sh.gone is cancelled; only a prepared shipment is consolidated")

	w.planned("ccn.1", 0, ids[:2]...)
	refusedBecause(t, "a shipment of another consolidation", plan("sh.3", "sh.2"), fulapi.CodeShipmentAlreadyConsolidated, "/args/shipment_ids/1",
		"Shipment sh.2 is in consolidation ccn.1: take it out there first")
	_, err = w.ful.CancelConsolidation(w.merch, fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.1", ExpectedVersion: 1,
		Reason: "合成：改为单独装柜"})
	w.must(err)

	book := func(id string, expected int64, containerType, loading, discharge string) {
		t.Helper()
		b := w.bookingCmd(id, expected, w.forwarder, discharge)
		b.ContainerType, b.PortOfLoading = containerType, loading
		if expected > 0 {
			b.Reason = "合成：货代更正"
		}
		_, err := w.ful.RecordBooking(w.merch, b)
		w.must(err)
	}
	book("sh.1", 0, "40HQ", "CNSHA", "DEHAM")
	book("sh.3", 0, "40GP", "CNSHA", "DEHAM")
	refusedBecause(t, "a booking of another container", plan(ids...), kernel.CodeInvalidKnownValue, "/args/shipment_ids/2",
		"Shipment sh.3 is booked in a 40GP, the consolidation is a 40HQ")
	book("sh.3", 1, "40HQ", "CNNGB", "DEHAM")
	refusedBecause(t, "a booking from another port", plan(ids...), kernel.CodeInvalidKnownValue, "/args/shipment_ids/2",
		"Shipment sh.3 is booked from CNNGB, shipment sh.1 from CNSHA")
	book("sh.3", 2, "40HQ", "CNSHA", "NLRTM")
	refusedBecause(t, "a booking to another port", plan(ids...), kernel.CodeInvalidKnownValue, "/args/shipment_ids/2",
		"Shipment sh.3 is booked to NLRTM, shipment sh.1 to DEHAM")
	book("sh.3", 3, "40HQ", "CNSHA", "DEHAM")

	hq := w.hq
	w.hq.ConfigID = "container.none"
	refusedAt(t, "an unknown container specification", plan(ids...), kernel.CodeReferenceInvalid, "/args/container_spec_ref")
	w.hq = w.containerSpec("container.20gp", 0, polapi.Container20GP, "28", "21000")
	refusedBecause(t, "the specification of another container", plan(ids...), kernel.CodeReferenceInvalid, "/args/container_spec_ref",
		"The container specification is of a 20GP, the command names a 40HQ")
	w.hq = hq
	w.containerSpec("container.40hq", w.rootVersion(polapi.KindContainerSpec, "container.40hq"), polapi.Container40HQ, "67", "26000")
	refusedBecause(t, "a specification that was replaced", plan(ids...), polapi.CodeConfigNotActive, "/args/container_spec_ref",
		"The container specification is not in force: name the revision that is")
	if n := w.count("company.A", "brant_ful.container_consolidation"); n != 2 {
		t.Fatalf("%d consolidations stored, only ccn.apparel and ccn.1 were", n)
	}
}

// holdConsolidation locks consolidation id in a transaction of the schema owner until release, or the end of
// the test: the commands that lock it then wait in the order they came.
func (w *consolidationWorld) holdConsolidation(pool *pgxpool.Pool, id string) (release func()) {
	w.t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	w.must(err)
	release = func() { _ = tx.Rollback(ctx) }
	w.t.Cleanup(release)
	_, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
	w.must(err)
	_, err = tx.Exec(ctx, `SELECT 1 FROM brant_ful.container_consolidation WHERE consolidation_id = $1 FOR UPDATE`, id)
	w.must(err)
	return release
}

// Two plans that both saw a shipment free are decided by the database: the one that commits second is
// refused with the consolidation the shipment is in. Of many plans at once, each naming its shipments in an
// order of its own, no two take the same shipment and none waits for another for good, while the packings
// of those shipments are recorded again. A confirmation and the cancellation of the consolidation meet in
// both orders: the cancellation that comes second finds the container gone, the confirmation that comes
// second a shipment on its own.
func TestConsolidationsRaceForAShipment(t *testing.T) {
	w := newConsolidationWorld(t)
	pool := pgtest.MigratorPool(t)
	w.three()
	w.ofOrder(0, "sh.4", "10")
	w.measured("sh.4", 1, boxes(1, "2", "100", "90"))
	plan := func(id string, shipments ...string) func() error {
		cmd := w.planCmd(id, 0, shipments...)
		return func() error { _, err := w.ful.PlanConsolidation(w.merch, cmd); return err }
	}
	confirm := func(id string, version int64) func() error {
		cmd := w.confirmCmd(id, version)
		return func() error { _, err := w.ful.ConfirmShipment(w.merch, cmd); return err }
	}
	cancel := func(id string, version int64) func() error {
		cmd := fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: id, ExpectedVersion: version, Reason: "并发取消"}
		return func() error { _, err := w.ful.CancelConsolidation(w.merch, cmd); return err }
	}

	w.hold.set("order")
	first := async(plan("ccn.1", "sh.1", "sh.2"))
	w.hold.wait(t, first)
	w.must(plan("ccn.2", "sh.3", "sh.2")())
	w.hold.open()
	refusedBecause(t, "the plan that commits second", <-first, fulapi.CodeShipmentAlreadyConsolidated, "/args/shipment_ids/1",
		"Shipment sh.2 is in consolidation ccn.2: take it out there first")
	w.must(plan("ccn.1", "sh.1", "sh.4")())

	w.loaded("ccn.2", 1)
	w.granted("sh.2")
	w.hold.set("release")
	c := async(confirm("sh.2", 2))
	w.hold.wait(t, c)
	x := async(cancel("ccn.2", 2))
	awaitWaiters(t, pool, "brant_ful.container_consolidation", 1)
	w.hold.open()
	w.must(<-c)
	refusedBecause(t, "a cancellation after the confirmation", <-x, kernel.CodeInvalidState, "/args/consolidation_id",
		"Shipment sh.2 was confirmed: the container has left")

	w.granted("sh.4")
	release := w.holdConsolidation(pool, "ccn.1")
	x = async(cancel("ccn.1", 1))
	awaitWaiters(t, pool, "brant_ful.container_consolidation", 1)
	c = async(confirm("sh.4", 2))
	awaitWaiters(t, pool, "brant_ful.container_consolidation", 2)
	release()
	w.must(<-x)
	if err := <-c; err != nil {
		t.Fatalf("a confirmation after the cancellation of the consolidation that was not loaded: %v", err)
	}

	ids := []string{"sh.a", "sh.b", "sh.c", "sh.d", "sh.e", "sh.f"}
	for i, id := range ids {
		w.ofOrder(i%3, id, "10")
		w.measured(id, 1, boxes(1, "2", "100", "90"))
	}
	var racing []<-chan error
	for n := range 12 {
		racing = append(racing, async(plan("ccn.race."+strconvI(int64(n)), ids[n%6], ids[(n+3+n/6)%6], ids[(n+1)%6])))
	}
	repack := make([]<-chan error, len(ids))
	for i, id := range ids {
		p := boxes(1, "2", "100", "90")
		p.CartonFrom = 1
		cmd := fulapi.RecordPacking{IdempotencyKey: w.key(), ShipmentID: id, ExpectedVersion: 2, Packages: []fulapi.Package{p}, EvidenceIDs: []string{"evidence"}}
		repack[i] = async(func() error { _, err := w.ful.RecordPacking(w.merch, cmd); return err })
	}
	planned := 0
	for n, done := range racing {
		switch err := <-done; code(err) {
		case "OK":
			planned++
		case fulapi.CodeShipmentAlreadyConsolidated, kernel.CodeVersionConflict:
		default:
			t.Errorf("plan %d: %v", n, err)
		}
	}
	for i, done := range repack {
		if err := <-done; err != nil {
			t.Errorf("the packing of %s: %v", ids[i], err)
		}
	}
	in := map[string]bool{}
	for _, id := range ids {
		if s := w.fulWorld.shipment(id).Consolidation; s != nil {
			in[s.ConsolidationID] = true
		}
	}
	if planned == 0 || planned > 2 || len(in) != planned {
		t.Fatalf("%d plans of three of six shipments were taken, which hold %v", planned, in)
	}
}

// A consolidation is seen by whoever sees every shipment that is or was in it, and by nobody else — by the
// read, the list, its commands and ConsolidationLoadRef v1 alike —, so it never names an order to a caller
// its shipment is not shown to: a team does not see one that holds, or held, a shipment of another; a
// company sees nothing of another's. The list states what the read shows, each filter narrows it, and its
// cursor pages to the end.
func TestAConsolidationIsSeenWithAllItsShipments(t *testing.T) {
	w := newConsolidationWorld(t)
	owners := append([]string{fulapi.CommandPrepareShipment, fulapi.CommandRecordPacking, fulapi.CommandPlanConsolidation,
		fulapi.CommandRecordConsolidationLoaded, fulapi.CommandCancelConsolidation, fulapi.CommandSettleConsolidationReview, "number.issue", "pol.read",
		"source.register"}, goodsReaders...)
	// An actor of the east team prepares its shipments while it reads the company's orders, and has the team's
	// scope since.
	east := w.provision(goodsGrant(w.world, "ccs.east", "company", "east", owners))
	merch := w.merch
	prepare := func(ctx context.Context, i int, ids ...string) {
		t.Helper()
		w.merch = ctx
		for _, id := range ids {
			w.ofOrder(i, id, "10")
			w.measured(id, 1, boxes(1, "2", "100", "90"))
		}
		w.merch = merch
	}
	prepare(east, 0, "sh.e1", "sh.e3", "sh.e5")
	prepare(east, 1, "sh.e2", "sh.e4", "sh.e6")
	prepare(merch, 2, "sh.m1", "sh.m2")
	prepare(merch, 1, "sh.m3")
	east = w.provision(goodsGrant(w.world, "ccs.east", "team", "east", owners))
	_, err := w.ful.PlanConsolidation(east, w.planCmd("ccn.east", 0, "sh.e1", "sh.e2"))
	w.must(err)
	w.planned("ccn.mixed", 0, "sh.e3", "sh.m1")
	w.planned("ccn.was", 0, "sh.e4", "sh.e5", "sh.m2")
	w.planned("ccn.was", 1, "sh.e4", "sh.e5")
	w.planned("ccn.gone", 0, "sh.e6", "sh.m3")
	_, err = w.ful.CancelConsolidation(merch, fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.gone", ExpectedVersion: 1, Reason: "合成"})
	w.must(err)
	w.source(east, "evidence.east", "合成：装柜照片与封条记录")
	load := w.loadCmd("ccn.east", 1)
	load.EvidenceIDs = []string{"evidence.east"}
	_, err = w.ful.RecordConsolidationLoaded(east, load)
	w.must(err)
	_, err = w.ful.CancelShipment(merch, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.m1", ExpectedVersion: 2, Reason: "合成"})
	w.must(err)

	lead := w.provision(goodsGrant(w.world, "ccs.lead", "company", "", goodsReaders))
	callers := append([]listCaller{{"the merchandiser", merch}, {"a company reader", lead}, {"east's team", east},
		{"another team", w.provision(goodsGrant(w.world, "ccs.west", "team", "west", owners))},
		{"an own-scope actor", w.provision(goodsGrant(w.world, "ccs.solo", "own", "east", goodsReaders))},
		{"another company", w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "ccs.outside"), Permissions: owners,
			DataScope: "company"})}}, otherCallers(w.world, "ccs", goodsReaders)...)
	list := func(ctx context.Context, q fulapi.ConsolidationListQuery) []string {
		t.Helper()
		p, err := w.ful.ListConsolidations(ctx, q)
		w.must(err)
		return rdIDs(p.Consolidations, func(e fulapi.ConsolidationSummary) string { return e.ConsolidationID })
	}
	everything := []string{"ccn.gone", "ccn.was", "ccn.mixed", "ccn.east"}
	sameSight(t, "consolidation", callers, everything, func(ctx context.Context) []string { return list(ctx, fulapi.ConsolidationListQuery{}) },
		func(ctx context.Context, id string) error { _, err := w.ful.GetConsolidation(ctx, id); return err })
	for name, want := range map[string][]string{"the merchandiser": everything, "a company reader": everything, "a system actor": everything,
		"east's team": {"ccn.east"}, "an AI actor of the east team": {"ccn.east"}, "another team": {}, "an own-scope actor": {}, "another company": {},
		"another tenant": {}} {
		for _, c := range callers {
			if c.name != name {
				continue
			}
			if got := list(c.ctx, fulapi.ConsolidationListQuery{}); !slices.Equal(got, want) {
				t.Errorf("%s lists %v, want %v", name, got, want)
			}
			for _, id := range everything {
				ref, err := w.ful.ResolveConsolidationLoad(c.ctx, id)
				if loaded := id == "ccn.east" && len(want) > 0; err != nil || (ref != nil) != loaded {
					t.Errorf("ConsolidationLoadRef v1 of %s for %s: %+v %v", id, name, ref, err)
				}
			}
		}
	}
	// The shipment's own read names its consolidation to whoever sees the shipment, and nothing of it.
	if v, err := w.ful.GetShipment(east, "sh.e3"); err != nil || v.Consolidation == nil || *v.Consolidation != (fulapi.ShipmentConsolidation{
		ConsolidationID: "ccn.mixed", Status: "planned", RowVersion: 2, ReviewOpen: true}) {
		t.Errorf("sh.e3 for its team: %+v %v", v.Consolidation, err)
	}
	// Commands of a caller who does not see it, or one of the shipments it names.
	for what, err := range map[string]error{
		"consolidation.plan": func() error {
			_, err := w.ful.PlanConsolidation(east, w.planCmd("ccn.mixed", 2, "sh.e3", "sh.e4"))
			return err
		}(),
		"consolidation.plan of a new one": func() error {
			_, err := w.ful.PlanConsolidation(east, w.planCmd("ccn.mixed", 0, "sh.e3", "sh.e4"))
			return err
		}(),
		"consolidation.record_loaded": func() error { _, err := w.ful.RecordConsolidationLoaded(east, w.loadCmd("ccn.mixed", 2)); return err }(),
		"consolidation.cancel": func() error {
			_, err := w.ful.CancelConsolidation(east, fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.mixed", ExpectedVersion: 2, Reason: "x"})
			return err
		}(),
		"consolidation.settle_review": func() error {
			_, err := w.ful.SettleConsolidationReview(east, fulapi.SettleConsolidationReview{IdempotencyKey: w.key(), ConsolidationID: "ccn.mixed",
				ExpectedVersion: 2, Disposition: fulapi.ConsolidationReplanned, Reason: "x"})
			return err
		}(),
	} {
		refusedAt(t, what+" of a consolidation east does not see", err, kernel.CodeNotFound, "/args/consolidation_id")
	}
	_, err = w.ful.PlanConsolidation(east, w.planCmd("ccn.new", 0, "sh.e6", "sh.m3"))
	refusedAt(t, "a shipment east does not see", err, kernel.CodeReferenceInvalid, "/args/shipment_ids/1")
	_, err = w.ful.CancelConsolidation(lead, fulapi.CancelConsolidation{IdempotencyKey: w.key(), ConsolidationID: "ccn.was", ExpectedVersion: 2, Reason: "x"})
	w.want(err, kernel.CodePermissionDenied)
	for _, table := range []string{"container_consolidation", "container_consolidation_member", "container_consolidation_review"} {
		if a, b := w.count("company.A", "brant_ful."+table), w.count("company.B", "brant_ful."+table); a == 0 || b != 0 {
			t.Errorf("%s: %d rows in company.A, %d in company.B", table, a, b)
		}
	}

	// Every entry states what the read by ID shows.
	page, err := w.ful.ListConsolidations(merch, fulapi.ConsolidationListQuery{})
	w.must(err)
	for _, e := range page.Consolidations {
		v := w.consolidation(e.ConsolidationID)
		var orders []string
		for _, m := range v.Members {
			orders = append(orders, m.Order.OrderID)
		}
		slices.Sort(orders)
		open := slices.ContainsFunc(v.Reviews, func(r fulapi.ConsolidationReviewView) bool { return r.Status == fulapi.ReviewOpen })
		var loading fulapi.ConsolidationLoadingView
		if v.Loading != nil {
			loading = *v.Loading
		}
		var cancelled time.Time
		if v.Cancellation != nil {
			cancelled = v.Cancellation.CancelledAt
		}
		if e.Status != v.Status || e.RowVersion != v.RowVersion || e.CustomerID != v.CustomerID || e.DocumentProfile != v.DocumentProfile ||
			e.ContainerType != v.ContainerType || e.ContainerNo != loading.ContainerNo || e.SealNo != loading.SealNo || !e.LoadedAt.Equal(loading.LoadedAt) ||
			e.ShipmentCount != int64(len(v.Members)) || !slices.Equal(e.OrderIDs, slices.Compact(orders)) || e.ReviewOpen != open || e.PlannedBy != v.PlannedBy ||
			!e.PlannedAt.Equal(v.PlannedAt) || !e.CancelledAt.Equal(cancelled) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	for _, c := range []struct {
		q    fulapi.ConsolidationListQuery
		want []string
	}{
		{fulapi.ConsolidationListQuery{Status: "planned"}, []string{"ccn.was", "ccn.mixed"}},
		{fulapi.ConsolidationListQuery{Status: "loaded"}, []string{"ccn.east"}},
		{fulapi.ConsolidationListQuery{Status: "cancelled"}, []string{"ccn.gone"}},
		{fulapi.ConsolidationListQuery{CustomerID: "customer.1"}, everything},
		{fulapi.ConsolidationListQuery{CustomerID: "customer.none"}, []string{}},
		{fulapi.ConsolidationListQuery{OrderID: w.orders[2].ObjectID}, []string{"ccn.mixed"}},
		{fulapi.ConsolidationListQuery{OrderID: w.orders[1].ObjectID}, []string{"ccn.gone", "ccn.was", "ccn.east"}},
		{fulapi.ConsolidationListQuery{ShipmentID: "sh.e6"}, []string{"ccn.gone"}},
		{fulapi.ConsolidationListQuery{ShipmentID: "sh.m2"}, []string{}},
		{fulapi.ConsolidationListQuery{ReviewOpen: true}, []string{"ccn.mixed"}},
		{fulapi.ConsolidationListQuery{Search: "CCN.W"}, []string{"ccn.was"}},
		{fulapi.ConsolidationListQuery{Search: "csqu305"}, []string{"ccn.east"}},
		{fulapi.ConsolidationListQuery{Search: "seal-77"}, []string{"ccn.east"}},
		{fulapi.ConsolidationListQuery{Search: "_"}, []string{}},
		{fulapi.ConsolidationListQuery{Status: "planned", CustomerID: "customer.1", OrderID: w.orders[2].ObjectID, ShipmentID: "sh.m1", ReviewOpen: true,
			Search: "mixed"}, []string{"ccn.mixed"}},
	} {
		if got := list(merch, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	if got := rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
		p, err := w.ful.ListConsolidations(merch, fulapi.ConsolidationListQuery{After: after, Limit: limit})
		return rdIDs(p.Consolidations, func(e fulapi.ConsolidationSummary) string { return e.ConsolidationID }), p.Next, err
	}, nil); !slices.Equal(got, everything) {
		t.Errorf("one at a time: %v", got)
	}
	bad := []fulapi.ConsolidationListQuery{{Status: "open"}, {CustomerID: "a b"}, {OrderID: "-o"}, {ShipmentID: "s/1"}, {Search: "a\x01"}, {After: "x"}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.ful.ListConsolidations(merch, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	trail, err := w.ful.Audit(lead)
	w.must(err)
	if refused, read := auditedList(trail, fulapi.CommandListConsolidations); refused != len(bad) || read == 0 {
		t.Errorf("%d refused (want %d) and %d answered list entries in the audit trail", refused, len(bad), read)
	}
}

// The four commands and the two reads over HTTP on the composed process: the merchandiser plans the
// container, plans it again, records its loading, settles its review and cancels another; a repeated key
// answers the first receipt and the reconcile route what became of it; a refusal is 422 with its reason
// or 409; no command takes an AI actor, whatever it holds. Every answer of the two reads, and of a
// shipment in a container, is what its schema says, and every member the schemas name appears in one.
func TestConsolidationsOverHTTP(t *testing.T) {
	const at = "/api/brant/v1/ful/commands/"
	w := newConsolidationWorld(t)
	w.three()
	for i, id := range []string{"sh.a", "sh.b"} {
		w.ofOrder(i, id, "10")
		w.measured(id, 1, boxes(1, "2", "100", "90"))
	}
	for _, id := range []string{"sh.1", "sh.2"} {
		_, err := w.ful.RecordBooking(w.merch, w.bookingCmd(id, 0, w.forwarder, "DEHAM"))
		w.must(err)
	}
	corrected := w.bookingCmd("sh.1", 1, w.forwarder, "DEHAM")
	corrected.BookingNumber, corrected.Reason = "SHA2611002", "合成：甩柜，改下一航次"
	_, err := w.ful.RecordBooking(w.merch, corrected)
	w.must(err)
	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	merch := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "merch.1", "human")}
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.load"), DataScope: "company", Permissions: []string{
		fulapi.CommandPlanConsolidation, fulapi.CommandRecordConsolidationLoaded, fulapi.CommandCancelConsolidation, fulapi.CommandSettleConsolidationReview,
		fulapi.PermissionRead, "pol.read"}})
	agent := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "agent.load", "ai"), n: 500}

	plan := func(id string, expected int64, containerType string, shipments ...string) map[string]any {
		return map[string]any{"consolidation_id": id, "expected_version": expected, "container_type": containerType, "container_spec_ref": map[string]any{
			"kind": w.hq.Kind, "id": w.hq.ConfigID, "revision": w.hq.Revision}, "shipment_ids": shipments, "note": "合成：三单拼一柜"}
	}
	loading := map[string]any{"consolidation_id": "ccn.http", "expected_version": 2, "container_no": "CSQU3054383", "seal_no": "SEAL-7781",
		"loaded_at": kernel.FormatTimestamp(time.Now().Add(-time.Minute)), "evidence_ids": []string{"evidence"}}
	settle := func(id string, expected int64, disposition string) map[string]any {
		return map[string]any{"consolidation_id": id, "expected_version": expected, "disposition": disposition, "reason": "合成：复核完成"}
	}
	cancel := map[string]any{"consolidation_id": "ccn.other", "expected_version": 1, "reason": "合成：客户改期"}
	for command, args := range map[string]map[string]any{fulapi.CommandPlanConsolidation: plan("ccn.ai", 0, "40HQ", "sh.1", "sh.2"),
		fulapi.CommandRecordConsolidationLoaded: loading, fulapi.CommandCancelConsolidation: cancel,
		fulapi.CommandSettleConsolidationReview: settle("ccn.http", 1, fulapi.ConsolidationUnaffected)} {
		if status, out := agent.try("ful", fulapi.Contract, command, args); status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
			t.Errorf("%s by an AI actor: %d %v", command, status, out)
		}
	}

	status, out := merch.try("ful", fulapi.Contract, fulapi.CommandPlanConsolidation, plan("ccn.http", 0, "40GP", "sh.1", "sh.2"))
	if status != http.StatusUnprocessableEntity || out["code"] != kernel.CodeReferenceInvalid {
		t.Fatalf("the specification of another container %d %v", status, out)
	}
	if p := merch.command("ful", fulapi.Contract, fulapi.CommandPlanConsolidation, plan("ccn.http", 0, "40HQ", "sh.1", "sh.2")); p["status"] != "planned" ||
		p["object_id"] != "ccn.http" || p["row_version"] != float64(1) {
		t.Fatalf("planned %v", p)
	}
	status, out = merch.try("ful", fulapi.Contract, fulapi.CommandPlanConsolidation, plan("ccn.other", 0, "40HQ", "sh.2", "sh.3"))
	if status != http.StatusConflict || out["code"] != fulapi.CodeShipmentAlreadyConsolidated {
		t.Fatalf("a shipment of another consolidation %d %v", status, out)
	}
	merch.command("ful", fulapi.Contract, fulapi.CommandPlanConsolidation, plan("ccn.http", 1, "40HQ", "sh.1", "sh.2", "sh.3"))
	body := map[string]any{"contract": fulapi.Contract, "command": fulapi.CommandRecordConsolidationLoaded, "idempotency_key": "ccn.http.load", "args": loading}
	status, l := merch.do("POST", at+fulapi.CommandRecordConsolidationLoaded, body)
	if status != http.StatusOK || l["status"] != "loaded" || l["row_version"] != float64(3) {
		t.Fatalf("loaded %d %v", status, l)
	}
	if status, again := merch.do("POST", at+fulapi.CommandRecordConsolidationLoaded, body); status != http.StatusOK || again["replayed"] != true ||
		again["action_id"] != l["action_id"] {
		t.Fatalf("the same key %d %v", status, again)
	}
	if status, rec := merch.do("POST", at+fulapi.CommandRecordConsolidationLoaded+"/reconcile", body); status != http.StatusOK || rec["state"] != "committed" ||
		rec["action_id"] != l["action_id"] {
		t.Fatalf("reconciled %d %v", status, rec)
	}
	probe := documentProbe(t, w.platform, w.tenant, "merch.1")
	const shipments = "/api/brant/v1/ful/shipments/{id}"
	probe.get(shipments, strings.Replace(shipments, "{id}", "sh.1", 1))
	w.measured("sh.2", 2, boxes(10, "2.2", "900", "870"))
	merch.command("ful", fulapi.Contract, fulapi.CommandSettleConsolidationReview, settle("ccn.http", 4, fulapi.ConsolidationUnaffected))
	merch.command("ful", fulapi.Contract, fulapi.CommandPlanConsolidation, plan("ccn.other", 0, "40HQ", "sh.a", "sh.b"))
	merch.command("ful", fulapi.Contract, fulapi.CommandCancelConsolidation, cancel)

	const one, many = "/api/brant/v1/ful/container_consolidations/{id}", "/api/brant/v1/ful/container_consolidations"
	readsAnswer(t, probe, map[string][]string{one: {strings.Replace(one, "{id}", "ccn.http", 1), strings.Replace(one, "{id}", "ccn.other", 1)}})
	listsAnswer(t, probe, map[string][]string{many: {"", "?status=loaded&customer_id=customer.1&order_id=" + w.orders[0].ObjectID + "&shipment_id=sh.1&q=ccn",
		"?review_open=true", "?limit=1"}})
	if c, _ := probe.get(shipments, strings.Replace(shipments, "{id}", "sh.1", 1))["consolidation"].(map[string]any); c["consolidation_id"] != "ccn.http" ||
		c["status"] != "loaded" || c["row_version"] != float64(5) || c["review_open"] != false {
		t.Fatalf("the shipment's consolidation %v", c)
	}
	if status, out = merch.do("GET", strings.Replace(one, "{id}", "ccn.none", 1), nil); status != http.StatusNotFound {
		t.Fatalf("an unknown consolidation %d %v", status, out)
	}
}

// The database keeps a consolidation what the commands made it (FUL-INV-008, FUL-INV-009), even when it is
// written around the application: its composition and capacity, a member's figures, a review's end and the
// confirmation of a member. The application role changes only what the commands change, and nothing of
// another company's.
func TestTheDatabaseKeepsAConsolidation(t *testing.T) {
	w := newConsolidationWorld(t)
	w.three()
	for i, id := range []string{"sh.a", "sh.b", "sh.c"} {
		w.ofOrder(i, id, "10")
		w.measured(id, 1, boxes(1, "2", "100", "90"))
	}
	w.planned("ccn.1", 0, "sh.1", "sh.2", "sh.3")
	w.loaded("ccn.1", 1)
	w.measured("sh.1", 2, boxes(10, "2.4", "800", "770"))
	_, err := w.settled("ccn.1", 3, fulapi.ConsolidationUnaffected)
	w.must(err)
	w.planned("ccn.2", 0, "sh.a", "sh.b")
	member := func(consolidation, shipment, version string) string {
		return `INSERT INTO brant_ful.container_consolidation_member (tenant_id, company_id, consolidation_id, shipment_id, joined_version)
			SELECT tenant_id, company_id, consolidation_id, '` + shipment + `', ` + version + ` FROM brant_ful.container_consolidation
			WHERE consolidation_id = '` + consolidation + `'`
	}
	load := func(volume string) string {
		return `UPDATE brant_ful.container_consolidation SET status = 'loaded', row_version = 2, container_no = 'CSQU3054383', seal_no = 'S', loaded_at = now(),
			load_evidence_ids = '{evidence}', load_recorded_by_kind = 'human', load_recorded_by_id = 'x', load_record_epoch = 1, load_recorded_at = now()
			WHERE consolidation_id = 'ccn.2'; UPDATE brant_ful.container_consolidation_member SET packing_seq = 1, volume_cbm = ` + volume + `,
			gross_weight_kg = 100, net_weight_kg = 90, carton_count = 1, pieces = 10, unit_id = 'PCS' WHERE consolidation_id = 'ccn.2'`
	}
	if err := w.world.asOwner("company.A", load("2")); err != nil {
		t.Fatalf("what the packings state is accepted: %v", err)
	}
	for _, c := range []struct{ what, sql, refusal string }{
		{"a shipment added to a loaded container", member("ccn.1", "sh.c", "row_version"), "joins a planned consolidation"},
		{"a shipment in two standing consolidations", member("ccn.2", "sh.1", "row_version"), "container_consolidation_member_standing"},
		{"a member without a plan of its own", member("ccn.2", "sh.c", "row_version + 1"), "joins a planned consolidation"},
		{"a measured figure changed", `UPDATE brant_ful.container_consolidation_member SET volume_cbm = 1 WHERE consolidation_id = 'ccn.1' AND shipment_id = 'sh.1'`,
			"is measured once"},
		{"a member of a loaded container let go", `UPDATE brant_ful.container_consolidation_member SET left_version = 9 WHERE consolidation_id = 'ccn.1'`,
			"leaves once"},
		{"figures other than the packing's", load("1.999999"), "(FUL-INV-008)"},
		{"one shipment only", `UPDATE brant_ful.container_consolidation SET row_version = 2 WHERE consolidation_id = 'ccn.2';
			UPDATE brant_ful.container_consolidation_member SET left_version = 2 WHERE consolidation_id = 'ccn.2' AND shipment_id = 'sh.a'`, "(FUL-INV-008)"},
		{"another document profile", `UPDATE brant_ful.container_consolidation SET row_version = 2, document_profile = 'apparel' WHERE consolidation_id = 'ccn.2'`,
			"(FUL-INV-008)"},
		{"another container after the loading", `UPDATE brant_ful.container_consolidation SET row_version = 5, container_no = 'MSKU0000000'
			WHERE consolidation_id = 'ccn.1'`, "does not change so"},
		{"a version skipped", `UPDATE brant_ful.container_consolidation SET row_version = 9 WHERE consolidation_id = 'ccn.1'`, "does not change so"},
		{"a consolidation deleted", `DELETE FROM brant_ful.container_consolidation WHERE consolidation_id = 'ccn.2'`, "never deleted"},
		{"a member deleted", `DELETE FROM brant_ful.container_consolidation_member WHERE consolidation_id = 'ccn.2'`, "never deleted"},
		{"a settled review settled again", `UPDATE brant_ful.container_consolidation_review SET disposition = 'replanned'`, "ends once"},
		{"a review deleted", `DELETE FROM brant_ful.container_consolidation_review`, "ends once"},
		{"a member of a planned container confirmed", `UPDATE brant_ful.shipment SET status = 'confirmed' WHERE shipment_id = 'sh.a'`, "(FUL-INV-009)"},
		{"a cancelled consolidation that holds its shipments", `UPDATE brant_ful.container_consolidation SET status = 'cancelled', row_version = 2,
			cancelled_by_kind = 'human', cancelled_by_id = 'x', cancel_epoch = 1, cancelled_at = now(), cancel_reason = 'x' WHERE consolidation_id = 'ccn.2'`,
			"(FUL-INV-008)"},
	} {
		if err := w.world.asOwner("company.A", c.sql); err == nil || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("%s: %v, want %q", c.what, err, c.refusal)
		}
	}
	for _, sql := range []string{`DELETE FROM brant_ful.container_consolidation`, `DELETE FROM brant_ful.container_consolidation_member`,
		`DELETE FROM brant_ful.container_consolidation_review`, `UPDATE brant_ful.container_consolidation SET consolidation_id = 'ccn.x'`,
		`UPDATE brant_ful.container_consolidation_member SET shipment_id = 'sh.c'`, `UPDATE brant_ful.container_consolidation_review SET cause = 'order_amended'`} {
		if err := w.exec("company.A", sql); sqlCode(err) != "42501" {
			t.Errorf("as brant_app %s: %v", sql, err)
		}
	}
	if err := w.exec("company.B", `INSERT INTO brant_ful.container_consolidation (tenant_id, company_id, consolidation_id, status, row_version, customer_id,
		document_profile, container_type, container_spec_id, container_spec_revision, container_spec_hash, net_volume_cbm, payload_kg, request_hash,
		planned_by_kind, planned_by_id, plan_epoch, planned_at) VALUES ('`+w.tenant+`', 'company.A', 'ccn.x', 'planned', 1, 'customer.1', 'generic', '40HQ',
		'container.40hq', 1, repeat('0', 64), 68, 26000, repeat('0', 64), 'human', 'x', 1, now())`); err == nil ||
		!strings.Contains(err.Error(), "row-level security") {
		t.Errorf("a consolidation of company.A written from company.B: %v", err)
	}
	if v := w.consolidation("ccn.1"); v.RowVersion != 4 || memberLoads(v) != "sh.1 actual/1 24 8000 7800 10 100PCS; sh.2 actual/1 22 9000 8800 10 100PCS; "+
		"sh.3 actual/1 22 9000 8800 10 100PCS" {
		t.Fatalf("after the refused edits %+v", v)
	}
}
