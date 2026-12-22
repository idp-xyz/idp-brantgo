//go:build integration

package bootstrap_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// milestone_plan.order, milestone_plan.shipment and export_lot.list (owner 2026-12-22): the pages 销售订单 and 出运
// find the plan of an object and the lots of a shipment by the object, not by an ID a person has to know. The
// object's own sight decides who is answered — TRD's for an order, FUL's for a shipment, NOT_FOUND otherwise — and
// what is answered is what the read by ID shows the caller. A plan or a lot outside the caller's data scope is not
// shown but not concealed either: restricted, and held_outside_scope, say exactly what the commands would refuse
// (BUSINESS_KEY_CONFLICT). An invalid ID, a missing permission and every answer are in the audit trail.
func TestPlansAndExportLotsAreFoundByTheirObject(t *testing.T) {
	w := newGoodsFlow(t).withQuality().withShipments()
	m, order := w.c.FUL, w.order.ObjectID
	teamBuy := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "gf.buy.merch"), DataScope: "team", Team: "buy",
		Permissions: []string{"milestone.plan", "export_lot.register", "ful.read", "evd.read"}})

	// plan answers what the lookup says of an object to a caller: the ID of its plan, "none", "restricted" or a refusal.
	plan := func(ctx context.Context, kind, id string) string {
		t.Helper()
		read := m.OrderMilestonePlan
		if kind == fulapi.SubjectShipment {
			read = m.ShipmentMilestonePlan
		}
		v, err := read(ctx, id)
		if err != nil {
			return code(err) + " " + path(err)
		}
		if v.Subject != (fulapi.MilestoneSubject{Kind: kind, ID: id}) {
			t.Errorf("the plan of %s %s is answered for %+v", kind, id, v.Subject)
		}
		switch {
		case v.Plan == nil && v.Restricted:
			return "restricted"
		case v.Plan == nil:
			return "none"
		case v.Restricted:
			t.Errorf("%s %s: a plan that is shown and restricted: %+v", kind, id, v)
		}
		own, err := m.GetMilestonePlan(ctx, v.Plan.PlanID)
		w.must(err)
		own.CheckedAt = v.Plan.CheckedAt
		if !reflect.DeepEqual(own, *v.Plan) || v.Plan.CheckedAt.IsZero() {
			t.Errorf("the plan of %s %s\n%+v\nis not what its read by ID shows\n%+v", kind, id, *v.Plan, own)
		}
		return v.Plan.PlanID
	}
	const unseen = kernel.CodeNotFound + " /id"
	check := func(when string, planned bool) {
		t.Helper()
		orderPlan, shipmentPlan, unshown := "none", "none", "none"
		if planned {
			orderPlan, shipmentPlan, unshown = "plan.order", "plan.b", "restricted"
		}
		for _, c := range []struct {
			who      string
			ctx      context.Context
			kind, id string
			want     string
		}{
			{"the merchandiser", w.merch, fulapi.SubjectOrder, order, orderPlan},
			{"the merchandiser", w.merch, fulapi.SubjectShipment, "sh.b", shipmentPlan},
			{"the merchandiser", w.merch, fulapi.SubjectShipment, "sh.a", "none"},
			{"the merchandiser", w.merch, fulapi.SubjectShipment, "sh.x", "none"}, // a cancelled shipment is still read
			{"the author's team", w.mate, fulapi.SubjectOrder, order, unshown},
			{"the author's team", w.mate, fulapi.SubjectShipment, "sh.b", unseen},
			{"the buyer's team", w.buyMate, fulapi.SubjectShipment, "sh.b", unshown},
			{"the buyer's team", w.buyMate, fulapi.SubjectOrder, order, unseen},
			{"east's team", w.eastMate, fulapi.SubjectShipment, "sh.b", unseen},
			{"an own-scope actor", w.solo, fulapi.SubjectOrder, order, unseen},
			{"another company", w.outside, fulapi.SubjectOrder, order, unseen},
			{"another company", w.outside, fulapi.SubjectShipment, "sh.b", unseen},
			{"the merchandiser", w.merch, fulapi.SubjectOrder, "order.none", unseen},
			{"the merchandiser", w.merch, fulapi.SubjectShipment, "sh.none", unseen},
			{"the merchandiser", w.merch, fulapi.SubjectOrder, "sh.b", unseen}, // a shipment is no order
			{"the merchandiser", w.merch, fulapi.SubjectShipment, order, unseen},
		} {
			if got := plan(c.ctx, c.kind, c.id); got != c.want {
				t.Errorf("%s: %s asks for the plan of %s %s: %s, want %s", when, c.who, c.kind, c.id, got, c.want)
			}
		}
	}
	shipmentPlan := func(id string) fulapi.PlanMilestones {
		return fulapi.PlanMilestones{IdempotencyKey: w.key(), PlanID: id, Subject: fulapi.MilestoneSubject{Kind: fulapi.SubjectShipment, ID: "sh.b"},
			Nodes: []fulapi.MilestoneNode{{NodeID: "loaded", NodeType: fulapi.NodeCargoLoaded, PlannedOn: day(-2)}}}
	}
	check("before a plan", false)
	_, err := m.PlanMilestones(w.merch, w.orderPlan("plan.order"))
	w.must(err)
	_, err = m.PlanMilestones(w.merch, shipmentPlan("plan.b"))
	w.must(err)
	check("planned", true)
	_, err = m.RecordMilestoneActual(w.merch, w.actual("plan.b", 1, "loaded", fulapi.LevelInternalVerified, time.Now().Add(-time.Hour), "evidence"))
	w.must(err)
	check("after an actual", true)
	if v, err := m.ShipmentMilestonePlan(w.merch, "sh.b"); err != nil || v.Plan == nil || v.Plan.RowVersion != 2 || len(v.Plan.Actuals) != 1 {
		t.Errorf("the plan after its actual %+v %v", v.Plan, err)
	}
	// What restricted says is what the command answers.
	if got := plan(teamBuy, fulapi.SubjectShipment, "sh.b"); got != "restricted" {
		t.Errorf("the buyer's merchandiser asks for the plan of sh.b: %s", got)
	}
	_, err = m.PlanMilestones(teamBuy, shipmentPlan("plan.b2"))
	refusedAt(t, "a second plan of a shipment", err, fulapi.CodeBusinessKeyConflict, "/args/subject")

	// The lots of a shipment of two lines, one registered by the merchandiser, one by the buyer's.
	lots := func(ctx context.Context, shipment string) string {
		t.Helper()
		v, err := m.ListShipmentExportLots(ctx, shipment)
		if err != nil {
			return code(err) + " " + path(err)
		}
		if v.ShipmentID != shipment || v.ExportLots == nil || v.HeldOutsideScope == nil {
			t.Errorf("the lots of %s are answered %+v", shipment, v)
		}
		ids := []string{}
		for _, l := range v.ExportLots {
			own, err := m.GetExportLot(ctx, l.ExportLotID)
			w.must(err)
			if !reflect.DeepEqual(own, l) {
				t.Errorf("lot %s\n%+v\nis not what its read by ID shows\n%+v", l.ExportLotID, l, own)
			}
			ids = append(ids, l.ExportLotID+" "+l.Reconciliation)
		}
		return strings.Join(ids, ", ") + " | " + strings.Join(v.HeldOutsideScope, " ")
	}
	two := w.prepareCmd("sh.two", "2", fulapi.DeliveryLineRef{DeliveryID: "dl.a1", LineID: "L1", Version: 1}, "rel.a")
	two.Lines = append(slices.Clone(two.Lines), two.Lines[0])
	two.Lines[1].LineID, two.Lines[1].Quantity = "S2", "1"
	_, err = m.PrepareShipment(w.buyer, two)
	w.must(err)
	for _, c := range []struct {
		who  string
		ctx  context.Context
		want string
	}{{"the merchandiser", w.merch, " | "}, {"the buyer's team", w.buyMate, " | "}, {"east's team", w.eastMate, unseen}} {
		if got := lots(c.ctx, "sh.two"); got != c.want {
			t.Errorf("before a lot: %s lists %q, want %q", c.who, got, c.want)
		}
	}
	register := func(ctx context.Context, id string, line fulapi.ExportLotLine) error {
		_, err := m.RegisterExportLot(ctx, fulapi.RegisterExportLot{IdempotencyKey: w.key(), ExportLotID: id, ShipmentID: "sh.two",
			Lines: []fulapi.ExportLotLine{line}})
		return err
	}
	w.must(register(w.merch, "lot.2", lotLine("E1", "S1", "2")))
	refusedAt(t, "a line of a lot the registrant does not see", register(teamBuy, "lot.x", lotLine("E1", "S1", "1")),
		fulapi.CodeBusinessKeyConflict, "/args/lines/0/shipment_line_id")
	w.must(register(teamBuy, "lot.1", lotLine("E1", "S2", "1")))
	lotsAre := func(when, standing string) {
		t.Helper()
		for _, c := range []struct {
			who  string
			ctx  context.Context
			id   string
			want string
		}{
			{"the merchandiser", w.merch, "sh.two", "lot.1 " + standing + ", lot.2 " + standing + " | "},
			{"the buyer's team", w.buyMate, "sh.two", "lot.1 " + standing + " | S1"},
			{"east's team", w.eastMate, "sh.two", unseen},
			{"another company", w.outside, "sh.two", unseen},
			{"the merchandiser", w.merch, "sh.a", " | "},
			{"the merchandiser", w.merch, "sh.none", unseen},
			{"the merchandiser", w.merch, order, unseen},
		} {
			if got := lots(c.ctx, c.id); got != c.want {
				t.Errorf("%s: %s lists the lots of %s: %q, want %q", when, c.who, c.id, got, c.want)
			}
		}
	}
	lotsAre("registered", fulapi.LotAwaitingConfirmation)
	_, err = m.CancelShipment(w.buyer, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.two", ExpectedVersion: 1, Reason: "合成：客户取消本批"})
	w.must(err)
	lotsAre("cancelled", fulapi.LotReviewRequired)

	// Refusals of the lookups themselves, and the audit trail.
	reads := map[string]func(context.Context, string) error{
		fulapi.CommandOrderMilestonePlan:     func(ctx context.Context, id string) error { _, err := m.OrderMilestonePlan(ctx, id); return err },
		fulapi.CommandShipmentMilestonePlan:  func(ctx context.Context, id string) error { _, err := m.ShipmentMilestonePlan(ctx, id); return err },
		fulapi.CommandListShipmentExportLots: func(ctx context.Context, id string) error { _, err := m.ListShipmentExportLots(ctx, id); return err },
	}
	for command, read := range reads {
		if err := read(w.merch, "a b"); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%s of an invalid ID: %s", command, code(err))
		}
		if err := read(w.none, map[bool]string{true: order, false: "sh.a"}[command == fulapi.CommandOrderMilestonePlan]); code(err) != kernel.CodePermissionDenied {
			t.Errorf("%s without ful.read: %s", command, code(err))
		}
	}
	trail, err := m.Audit(w.provision(goodsGrant(w.world, "gf.lead", "company", "", goodsReaders)))
	w.must(err)
	for command := range reads {
		seen := map[string]int{}
		for _, e := range trail {
			if e.Command == command {
				seen[e.Outcome+" "+e.Code]++
			}
		}
		if seen["read "] == 0 || seen["rejected "+kernel.CodeNotFound] == 0 || seen["rejected "+kernel.CodeSchemaInvalid] != 1 ||
			seen["rejected "+kernel.CodePermissionDenied] != 1 {
			t.Errorf("%s in the audit trail: %v", command, seen)
		}
	}
}
