//go:build integration

package bootstrap_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// readsAnswerBut reads each path of each read by ID of reads and fails unless the members the
// route's schema names and no answer held are exactly those of but: what the fixtures of this test
// do not reach is written down, and the test fails when the list is no longer true either way — a
// member not listed that no answer held, or a listed one that an answer held. A name that ends in *
// stands for every member the schema names that begins with it, and claims that no answer held any
// of them: it fails as soon as one of them is held, and when the schema names none.
func readsAnswerBut(t *testing.T, p *schemaProbe, reads map[string][]string, but map[string][]string) {
	t.Helper()
	for route, paths := range reads {
		for _, path := range paths {
			p.get(route, path)
		}
		expected := map[string]bool{}
		for _, pin := range but[route] {
			prefix, wild := strings.CutSuffix(pin, "*")
			covered := 0
			for name := range p.named[route] {
				if name == pin || (wild && strings.HasPrefix(name, prefix)) {
					covered++
					expected[name] = true
					if p.met[route][name] {
						t.Errorf("GET %s: the test expects no answer to hold %s (%s), and one did", route, name, pin)
					}
				}
			}
			if covered == 0 {
				t.Errorf("GET %s: the test expects no answer to hold %s, which the schema does not name", route, pin)
			}
		}
		for _, name := range p.unmet(route) {
			if !expected[name] {
				t.Errorf("GET %s: its schema names %s, which no answer held and the test does not expect", route, name)
			}
		}
	}
}

// The response schemas of the reads the pages 采购, 供应商交货, 检验与放行 and 出运 are built on (owner
// 2026-12-15) say what the handlers write: the workbench's types are generated from them. Every
// answer of the six list reads — whole, narrowed by every filter at once, empty, a page at a time,
// and with restricted entries — and of the reads by ID of PUR, QLT and FUL satisfies its schema: no
// member the schema does not name, none it requires absent, every value of the type it says. Every
// member a list entry names appears in a real entry. Of the reads by ID, the members the fixtures do
// not reach are listed in the test, and nothing else is missing. An object the caller does not see
// is answered exactly as one that does not exist.
func TestGoodsFlowReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	const api = "/api/brant/v1"
	w := newGoodsFlow(t).withQuality().withShipments()
	m, author, east := w.c.PUR, w.author, w.east
	w.provision(goodsGrant(w.world, "gf.lead", "company", "", goodsReaders))

	// More states than the list tests need: east's commitment is approved and revoked, and
	// another of its draft is issued and cancelled; the author's commitment is changed to 36 PCS and
	// 2 PCS of its verified goods are written off; an inspection by an external agency; a booking, a
	// milestone plan with an actual and an export lot of the confirmed shipment.
	ack := purapi.Acknowledgement{OrderLineID: "L1", Kind: purapi.DeviationSourceDiffers, Reason: "合成：分批采购，起订量较低的报盘"}
	_, err := w.px.p.approve(w.reviewer, "c.c", 1, w.hash["draft.c"], ack)
	w.must(err)
	_, err = w.px.p.revoke(w.reviewer, "c.c", 2)
	w.must(err)
	_, err = w.px.p.request(east, "c.x", "draft.c", w.hash["draft.c"])
	w.must(err)
	_, err = w.px.p.approve(w.reviewer, "c.x", 1, w.hash["draft.c"], ack)
	w.must(err)
	filedIssue := w.px.p.issueCmd("c.x", 2)
	filedIssue.FileID = "report" // the purchase order as it was sent
	_, err = m.IssueCommitment(east, filedIssue)
	w.must(err)
	_, err = m.CancelCommitment(east, purapi.CancelCommitment{IdempotencyKey: w.key(), CommitmentID: "c.x", ExpectedVersion: 3,
		Reason: "合成：工厂停产，双方确认取消", Evidence: purChangeEvidence})
	w.must(err)
	change := &purChange{w: w.scenWorld, m: func() *pur.Module { return w.c.PUR }, x: w.px}
	da, err := m.GetDraft(author, "draft.a")
	w.must(err)
	offer := da.Lines[0].Source.ID
	ch, err := change.prepare(author, "chg.a", "c.a", 1, changeLine("36", offer, ""))
	w.must(err)
	_, err = change.approve(w.reviewer, "chg.a", 1, ch.ChangeHash, ack)
	w.must(err)
	_, err = change.apply(author, "chg.a", 2)
	w.must(err)
	papers := papersOf(change) // the revision in force on paper, as the supplier gets it
	papers.generated("c.a", 2, papers.en)
	rejected, err := change.prepare(author, "chg.a2", "c.a", 2, changeLine("30", offer, ""))
	w.must(err)
	_, err = m.DecideCommitmentChange(w.reviewer, purapi.DecideCommitmentChange{IdempotencyKey: w.key(), ChangeID: "chg.a2", ExpectedVersion: 1,
		ChangeHash: rejected.ChangeHash, Decision: purapi.DecisionReject, Reason: "合成：数量低于已核实交货"})
	w.must(err)
	dispose := purDispose{w: w.scenWorld, m: func() *pur.Module { return w.c.PUR }}
	_, err = dispose.dispose(author, "disp.a", "c.a", purapi.DispositionReturnToSupplier, "2")
	w.must(err)
	_, err = dispose.decide(w.reviewer, "disp.a", 1, purapi.DecisionApprove, "合成：破损，退回工厂")
	w.must(err)
	// The buyer's supplier confirms with a deviation; the correction of dl.a1 is verified on further
	// evidence (version 1 is superseded), and a delivery is recorded with a file.
	_, err = w.px.p.confirm(w.buyer, "c.b", 3, "合成：交期顺延三天")
	w.must(err)
	verify := w.px.verifyCmd("dl.a1", 3, "32")
	verify.Evidence = purHandover
	_, err = m.VerifySupplierDelivery(author, verify)
	w.must(err)
	_, err = w.px.correct(w.merch, "dl.a1", "c.a", "33", 4) // a second correction awaits its verification
	w.must(err)
	filed := w.px.claim("dl.a3", "c.a", "1")
	filed.FileIDs = []string{"report"}
	_, err = m.RecordSupplierDelivery(w.merch, filed)
	w.must(err)

	from := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Second)
	w.staffParty(author, "agency.1", []string{ptyapi.RoleSupplier})
	role := func(id, kind string, expected int64) {
		t.Helper()
		_, err := w.c.PTY.VerifyServiceRole(author, ptyapi.VerifyServiceRole{IdempotencyKey: w.key(), PartyID: "agency.1", ExpectedVersion: expected,
			ServiceRoleID: id, Role: kind, ServiceCode: id + ".service", Origin: "CNSHA", Destination: "DEHAM", ValidFrom: kernel.FormatTimestamp(from),
			ValidUntil: kernel.FormatTimestamp(from.Add(60 * 24 * time.Hour)), EvidenceIDs: []string{"evidence"}})
		w.must(err)
	}
	role("sea", ptyapi.ServiceForwarder, 2)
	role("qc", ptyapi.ServiceInspection, 3)
	_, err = w.c.QLT.RecordInspection(w.qc, qltapi.RecordInspection{IdempotencyKey: w.key(), InspectionID: "insp.agency",
		Subject:           qltapi.SubjectRef{Kind: qltapi.SubjectCommitmentLine, ID: "c.b", LineID: "L1"},
		InspectedQuantity: "40", ConformingQuantity: "40", NonconformingQuantity: "0",
		Sampling: qltapi.Sampling{Method: qltapi.SamplingSample, SampleSize: "8", Plan: "AQL 2.5 II"}, Standard: qltapi.StandardRef{SourceID: "standard"},
		Inspector:    qltapi.Inspector{Kind: qltapi.InspectorAgency, Agency: &qltapi.AgencyRef{PartyID: "agency.1", ServiceRoleID: "qc", Revision: 1}},
		ReportFileID: "report", InspectedAt: kernel.FormatTimestamp(time.Now().Add(-time.Hour)), SupersedesInspectionID: "insp.b", Reason: "合成：第三方复验",
		EvidenceIDs: []string{"evidence"}})
	w.must(err)
	fl := w.c.FUL
	_, err = fl.RecordBooking(w.merch, fulapi.RecordBooking{IdempotencyKey: w.key(), ShipmentID: "sh.b", ExpectedVersion: 0,
		ServiceRole: fulapi.ServiceRoleRef{PartyID: "agency.1", ServiceRoleID: "sea", Revision: 1}, BookingNumber: "SHA2611001", Vessel: "SYNTHETIC STAR",
		Voyage: "026E", ETD: "2026-12-20", CutOff: "2026-12-18T10:00:00.000000Z", ContainerType: "40HQ", ContainerCount: 1, PortOfLoading: "CNSHA",
		PortOfDischarge: "DEHAM", EvidenceIDs: []string{"evidence"}})
	w.must(err)
	_, err = fl.PlanPacking(w.merch, fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "sh.b", ExpectedVersion: 1, EvidenceIDs: []string{"evidence"},
		Packages: []fulapi.Package{{Cartons: 1, CartonFrom: 1, Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "5"}},
			GrossWeightKg: "4.5", NetWeightKg: "4", VolumeCbm: "0.02"}}})
	w.must(err)
	ago := time.Now().Add(-48 * time.Hour)
	for id, subject := range map[string]fulapi.MilestoneSubject{"plan.1": {Kind: fulapi.SubjectOrder, ID: w.order.ObjectID},
		"plan.2": {Kind: fulapi.SubjectShipment, ID: "sh.a"}} {
		planned := w.orderPlan(id)
		planned.Subject = subject
		plan, err := fl.PlanMilestones(w.merch, planned)
		w.must(err)
		for i, level := range []string{fulapi.LevelSupplierClaim, fulapi.LevelInternalVerified, fulapi.LevelAccepted} {
			actual := w.actual(id, plan.RowVersion+int64(i), "prod", level, ago.Add(time.Duration(i)*time.Hour), "evidence")
			actual.Note = "合成：工厂来电确认"
			_, err = fl.RecordMilestoneActual(w.merch, actual)
			w.must(err)
		}
	}
	correction := fulapi.RecordBooking{IdempotencyKey: w.key(), ShipmentID: "sh.b", ExpectedVersion: 1,
		ServiceRole: fulapi.ServiceRoleRef{PartyID: "agency.1", ServiceRoleID: "sea", Revision: 1}, BookingNumber: "SHA2611002", Vessel: "SYNTHETIC STAR",
		Voyage: "027E", ETD: "2026-12-27", CutOff: "2026-12-25T10:00:00.000000Z", ContainerType: "40HQ", ContainerCount: 1, PortOfLoading: "CNSHA",
		PortOfDischarge: "DEHAM", EvidenceIDs: []string{"evidence"}, Reason: "合成：甩柜，改下一航次"}
	_, err = fl.RecordBooking(w.merch, correction)
	w.must(err)
	_, err = fl.RegisterExportLot(w.merch, fulapi.RegisterExportLot{IdempotencyKey: w.key(), ExportLotID: "lot.a", ShipmentID: "sh.a",
		Lines: []fulapi.ExportLotLine{lotLine("E1", "S1", "9")}})
	w.must(err)
	w.grantedOn(fl, "sh.a", fulapi.ScopeDocuments)

	p := documentProbe(t, w.platform, w.tenant, "gf.lead")
	order := w.order.ObjectID
	one := func(route string) map[string]any { return p.get(route, route) }
	entry := func(out map[string]any, member, key, id string) map[string]any {
		t.Helper()
		for _, e := range out[member].([]any) {
			if e.(map[string]any)[key] == id {
				return e.(map[string]any)
			}
		}
		t.Fatalf("%s is not among %v", id, out[member])
		return nil
	}
	ca := entry(one(api+"/pur/purchase_commitments"), "commitments", "commitment_id", "c.a")
	dl := entry(one(api+"/pur/supplier_deliveries"), "deliveries", "delivery_id", "dl.a1")
	insp := entry(one(api+"/qlt/inspections"), "inspections", "inspection_id", "insp.b")
	sh := entry(one(api+"/ful/shipments"), "shipments", "shipment_id", "sh.a")
	supplier, customer := ca["supplier_id"].(string), sh["customer_id"].(string)
	period := "&from=2026-01-01T00:00:00Z&until=2999-01-01T00:00:00.000000Z"
	listsAnswer(t, p, map[string][]string{
		api + "/pur/purchase_drafts": {"", "?status=voided&supplier_id=" + supplier + "&order_id=" + order + "&q=draft" + period, "?q=nothing", "?limit=1"},
		api + "/pur/purchase_commitments": {"", "?status=" + ca["status"].(string) + "&supplier_id=" + supplier + "&order_id=" + order + "&draft_id=draft.a&number=" +
			ca["po_number"].(string) + "&q=c.a" + period, "?status=requested", "?limit=1"}, // no commitment is requested any more: an empty page
		api + "/pur/supplier_deliveries": {"", "?status=verified&pending=true&commitment_id=c.a&supplier_id=" + supplier + "&order_id=" + order +
			"&number=" + dl["number"].(string) + "&q=dl" + period, "?q=nothing", "?limit=1"},
		api + "/qlt/inspections": {"", "?status=superseded&nonconforming=true&subject_kind=purchase_commitment_line&subject_id=c.b&subject_line_id=L1&supplier_id=" +
			supplier + "&order_id=" + order + "&number=" + insp["number"].(string) + "&q=insp" + period, "?q=nothing", "?limit=1"},
		api + "/qlt/quality_releases": {"", "?status=revoked&subject_kind=purchase_commitment_line&subject_id=c.b&subject_line_id=L1&supplier_id=" + supplier +
			"&order_id=" + order + "&inspection_id=insp.b&q=rel", "?q=nothing", "?limit=1"},
		api + "/ful/shipments": {"", "?status=confirmed&route=supplier_direct&order_id=" + order + "&customer_id=" + customer +
			"&commitment_id=c.a&delivery_id=dl.a1&quality_release_id=rel.a&number=" + sh["number"].(string) + "&q=sh" + period, "?q=nothing", "?limit=1"},
	})
	// A page narrowed by every filter at once holds the object the filters were taken from, and a
	// query that finds nothing is an empty page: neither is the unfiltered list.
	for route, c := range map[string]struct{ query, member, key, id string }{
		api + "/pur/purchase_drafts":      {"?status=voided&supplier_id=" + supplier + "&order_id=" + order + "&q=draft" + period, "drafts", "draft_id", "draft.v"},
		api + "/pur/purchase_commitments": {"?status=" + ca["status"].(string) + "&draft_id=draft.a&number=" + ca["po_number"].(string) + "&q=c.a" + period, "commitments", "commitment_id", "c.a"},
		api + "/qlt/inspections": {"?status=superseded&nonconforming=true&subject_id=c.b&subject_line_id=L1&number=" + insp["number"].(string) + period, "inspections",
			"inspection_id", "insp.b"},
		api + "/qlt/quality_releases": {"?status=revoked&subject_id=c.b&inspection_id=insp.b&q=rel", "releases", "release_id", "rel.b"},
		api + "/ful/shipments":        {"?status=confirmed&delivery_id=dl.a1&quality_release_id=rel.a&number=" + sh["number"].(string) + period, "shipments", "shipment_id", "sh.a"},
	} {
		out := p.get(route, route+c.query)
		if es, _ := out[c.member].([]any); len(es) != 1 || es[0].(map[string]any)[c.key] != c.id {
			t.Errorf("GET %s%s: %v", route, c.query, out)
		}
		if out := p.get(route, route+"?q=nothing"); out[c.member] != nil || out["next"] != nil {
			t.Errorf("GET %s?q=nothing: %v", route, out)
		}
	}
	// The narrowed lists hold the one object asked for.
	if out := p.get(api+"/pur/supplier_deliveries", api+"/pur/supplier_deliveries?status=verified&pending=true&number="+dl["number"].(string)); out["next"] != nil ||
		entry(out, "deliveries", "delivery_id", "dl.a1")["pending_version"] != float64(3) {
		t.Errorf("the delivery by its number: %v", out)
	}

	// Restricted entries satisfy the schemas too, and hold four members.
	eastMate, buyMate := documentProbe(t, w.platform, w.tenant, "gf.eastmate"), documentProbe(t, w.platform, w.tenant, "gf.buymate")
	for _, c := range []struct {
		probe         *schemaProbe
		route, member string
	}{{eastMate, api + "/pur/purchase_drafts", "drafts"}, {eastMate, api + "/pur/purchase_commitments", "commitments"},
		{buyMate, api + "/pur/supplier_deliveries", "deliveries"}, {eastMate, api + "/qlt/inspections", "inspections"},
		{eastMate, api + "/qlt/quality_releases", "releases"}} {
		out := c.probe.get(c.route, c.route)
		es, _ := out[c.member].([]any)
		if len(es) == 0 {
			t.Errorf("GET %s lists nothing restricted: %v", c.route, out)
		}
		for _, e := range es {
			if e := e.(map[string]any); e["restricted"] != true || len(e) != 4 || e["owner_actor_id"] == nil {
				t.Errorf("GET %s: the restricted entry %v", c.route, e)
			}
		}
	}

	// The reads by ID. unreached are the members no answer of this test holds: what the generic
	// fixture does not do — apparel checks, packing and cartons (the apparel plugin), the stock route, a
	// commercial release that was blocked or excepted, an export licence, a bill of lading,
	// an overbuy, a re-planned milestone plan, a guard found not wired, a container shared with other
	// shipments (TestConsolidationsOverHTTP), a letter of credit (TestAnOrderPaidByLetterOfCreditOverHTTP).
	apparelPacking := []string{"actual_packing.apparel*", "carton_measurements*", "packing_plan.apparel*", "actual_packing.packages[].contents[].dye_lot_no",
		"packing_plan.packages[].contents[].dye_lot_no"}
	blocked := []string{"consumption.bill_of_lading*", "consumption.release_kind", "evaluations[].bindings.export_license*", "evaluations[].bindings.payment_condition.letter_of_credit_ids",
		"evaluations[].bindings.payment_condition.presentation_ids", "evaluations[].bindings.payment_condition.reason",
		"evaluations[].bindings.payment_condition.secured_minor", "evaluations[].bindings.payment_condition.shortfall_minor",
		"evaluations[].bindings.payment_condition.stage_id",
		"evaluations[].code", "evaluations[].gates[].code", "evaluations[].gates[].reason",
		"evaluations[].guard", "evaluations[].reason", "exceptions*"}
	listed := make([]string, len(blocked))
	for i, name := range blocked {
		listed[i] = "releases[]." + name
	}
	unreached := map[string][]string{
		api + "/pur/purchase_drafts/{id}":               {"lines[].overbuy_reason"},
		api + "/qlt/inspections/{id}":                   {"apparel*"},
		api + "/ful/shipments/{id}":                     append([]string{"confirmation.unchecked_guards", "consolidation*", "lines[].stock*"}, apparelPacking...),
		api + "/ful/shipments/{id}/commercial_releases": listed,
		api + "/ful/commercial_releases/{id}":           blocked,
		api + "/ful/milestone_plans/{id}":               {"revision_reason"},
		api + "/ful/orders/{id}/milestone_plan":         {"plan.revision_reason"},
		api + "/ful/shipments/{id}/milestone_plan":      {"plan.revision_reason"},
		api + "/ful/shipments/{id}/export_lots":         {"held_outside_scope"}, // gf.lead sees every lot
	}
	readsAnswerBut(t, p, map[string][]string{
		api + "/pur/purchase_drafts/{id}": {api + "/pur/purchase_drafts/draft.a", api + "/pur/purchase_drafts/draft.v", api + "/pur/purchase_drafts/draft.c"},
		api + "/pur/purchase_commitments/{id}": {api + "/pur/purchase_commitments/c.a", api + "/pur/purchase_commitments/c.a0",
			api + "/pur/purchase_commitments/c.b", api + "/pur/purchase_commitments/c.c", api + "/pur/purchase_commitments/c.x"},
		api + "/pur/purchase_commitments/{id}/revisions/{revision}/documents/{language}": {api + "/pur/purchase_commitments/c.a/revisions/2/documents/en"},
		api + "/pur/purchase_commitments/{id}/changes":                                   {api + "/pur/purchase_commitments/c.a/changes", api + "/pur/purchase_commitments/c.b/changes"},
		api + "/pur/purchase_commitments/{id}/deliveries":                                {api + "/pur/purchase_commitments/c.a/deliveries", api + "/pur/purchase_commitments/c.b/deliveries"},
		api + "/pur/purchase_commitment_changes/{id}":                                    {api + "/pur/purchase_commitment_changes/chg.a", api + "/pur/purchase_commitment_changes/chg.a2"},
		api + "/pur/supplier_deliveries/{id}":                                            {api + "/pur/supplier_deliveries/dl.a1", api + "/pur/supplier_deliveries/dl.a2", api + "/pur/supplier_deliveries/dl.b1", api + "/pur/supplier_deliveries/dl.a3"},
		api + "/pur/orders/{id}/commitments":                                             {api + "/pur/orders/" + order + "/commitments"},
		api + "/pur/orders/{id}/allocations":                                             {api + "/pur/orders/" + order + "/allocations"},
		api + "/qlt/inspections/{id}":                                                    {api + "/qlt/inspections/insp.a", api + "/qlt/inspections/insp.b0", api + "/qlt/inspections/insp.b", api + "/qlt/inspections/insp.agency"},
		api + "/qlt/quality_releases/{id}":                                               {api + "/qlt/quality_releases/rel.a", api + "/qlt/quality_releases/rel.b", api + "/qlt/quality_releases/rel.e"},
		api + "/qlt/subjects/{kind}/{id}/lines/{line_id}":                                {api + "/qlt/subjects/purchase_commitment_line/c.a/lines/L1", api + "/qlt/subjects/purchase_commitment_line/c.b/lines/L1"},
		api + "/ful/shipments/{id}":                                                      {api + "/ful/shipments/sh.a", api + "/ful/shipments/sh.x", api + "/ful/shipments/sh.b"},
		api + "/ful/shipments/{id}/bookings":                                             {api + "/ful/shipments/sh.b/bookings"},
		api + "/ful/shipments/{id}/commercial_releases":                                  {api + "/ful/shipments/sh.a/commercial_releases", api + "/ful/shipments/sh.b/commercial_releases"},
		api + "/ful/orders/{id}/fulfilment":                                              {api + "/ful/orders/" + order + "/fulfilment"},
		api + "/ful/milestone_plans/{id}":                                                {api + "/ful/milestone_plans/plan.1"},
		api + "/ful/export_lots/{id}":                                                    {api + "/ful/export_lots/lot.a"},
		api + "/ful/orders/{id}/milestone_plan":                                          {api + "/ful/orders/" + order + "/milestone_plan"},
		api + "/ful/shipments/{id}/milestone_plan":                                       {api + "/ful/shipments/sh.a/milestone_plan", api + "/ful/shipments/sh.x/milestone_plan"},
		api + "/ful/shipments/{id}/export_lots":                                          {api + "/ful/shipments/sh.a/export_lots", api + "/ful/shipments/sh.x/export_lots"},
	}, unreached)
	// What the buyer's team is told of a plan and a lot of its shipment that the merchandiser owns.
	_, err = fl.RegisterExportLot(w.merch, fulapi.RegisterExportLot{IdempotencyKey: w.key(), ExportLotID: "lot.b", ShipmentID: "sh.b",
		Lines: []fulapi.ExportLotLine{lotLine("E1", "S1", "5")}})
	w.must(err)
	hidden := w.orderPlan("plan.3")
	hidden.Subject = fulapi.MilestoneSubject{Kind: fulapi.SubjectShipment, ID: "sh.b"}
	_, err = fl.PlanMilestones(w.merch, hidden)
	w.must(err)
	if v := buyMate.get(api+"/ful/shipments/{id}/milestone_plan", api+"/ful/shipments/sh.b/milestone_plan"); v["restricted"] != true || v["plan"] != nil {
		t.Errorf("a plan outside the data scope is answered %v", v)
	}
	if v := buyMate.get(api+"/ful/shipments/{id}/export_lots", api+"/ful/shipments/sh.b/export_lots"); v["export_lots"] != nil ||
		!reflect.DeepEqual(v["held_outside_scope"], []any{"S1"}) {
		t.Errorf("a lot outside the data scope is answered %v", v)
	}
	// The commercial releases of the confirmed shipment, each by its ID.
	var releases []string
	for _, r := range p.get(api+"/ful/shipments/{id}/commercial_releases", api+"/ful/shipments/sh.a/commercial_releases")["releases"].([]any) {
		releases = append(releases, api+"/ful/commercial_releases/"+r.(map[string]any)["release_id"].(string))
	}
	if len(releases) == 0 {
		t.Fatal("the confirmed shipment has no commercial release")
	}
	readsAnswerBut(t, p, map[string][]string{api + "/ful/commercial_releases/{id}": releases}, unreached)

	// An object the caller does not see is answered as one that does not exist: every read by ID
	// with a sight rule — of the object, of its commitment, shipment or order — and every list
	// narrowed to the object.
	solo := documentProbe(t, w.platform, w.tenant, "gf.solo")
	release := strings.TrimPrefix(releases[0], api+"/ful/commercial_releases/")
	unseenAsMissing(t, solo.client, [][2]string{
		{api + "/pur/purchase_drafts/draft.a", api + "/pur/purchase_drafts/draft.none"},
		{api + "/pur/purchase_commitments/c.a", api + "/pur/purchase_commitments/c.none"},
		{api + "/pur/purchase_commitments/c.a/changes", api + "/pur/purchase_commitments/c.none/changes"},
		{api + "/pur/purchase_commitments/c.a/deliveries", api + "/pur/purchase_commitments/c.none/deliveries"},
		{api + "/pur/purchase_commitment_changes/chg.a", api + "/pur/purchase_commitment_changes/chg.none"},
		{api + "/pur/supplier_deliveries/dl.a1", api + "/pur/supplier_deliveries/dl.none"},
		{api + "/pur/orders/" + order + "/commitments", api + "/pur/orders/order.none/commitments"},
		{api + "/pur/orders/" + order + "/allocations", api + "/pur/orders/order.none/allocations"},
		{api + "/qlt/inspections/insp.a", api + "/qlt/inspections/insp.none"},
		{api + "/qlt/quality_releases/rel.a", api + "/qlt/quality_releases/rel.none"},
		{api + "/qlt/subjects/purchase_commitment_line/c.a/lines/L1", api + "/qlt/subjects/purchase_commitment_line/c.none/lines/L1"},
		{api + "/ful/shipments/sh.a", api + "/ful/shipments/sh.none"},
		{api + "/ful/shipments/sh.b/bookings", api + "/ful/shipments/sh.none/bookings"},
		{api + "/ful/shipments/sh.a/commercial_releases", api + "/ful/shipments/sh.none/commercial_releases"},
		{api + "/ful/commercial_releases/" + release, api + "/ful/commercial_releases/release.none"},
		{api + "/ful/orders/" + order + "/fulfilment", api + "/ful/orders/order.none/fulfilment"},
		{api + "/ful/milestone_plans/plan.1", api + "/ful/milestone_plans/plan.none"},
		{api + "/ful/export_lots/lot.a", api + "/ful/export_lots/lot.none"},
		{api + "/ful/orders/" + order + "/milestone_plan", api + "/ful/orders/order.none/milestone_plan"},
		{api + "/ful/shipments/sh.a/milestone_plan", api + "/ful/shipments/sh.none/milestone_plan"},
		{api + "/ful/shipments/sh.a/export_lots", api + "/ful/shipments/sh.none/export_lots"},
		{api + "/pur/purchase_drafts?q=draft.a", api + "/pur/purchase_drafts?q=draft.none"},
		{api + "/pur/purchase_commitments?draft_id=draft.a", api + "/pur/purchase_commitments?draft_id=draft.none"},
		{api + "/pur/supplier_deliveries?commitment_id=c.a", api + "/pur/supplier_deliveries?commitment_id=c.none"},
		{api + "/qlt/inspections?subject_id=c.a", api + "/qlt/inspections?subject_id=c.none"},
		{api + "/qlt/quality_releases?subject_id=c.a", api + "/qlt/quality_releases?subject_id=c.none"},
		{api + "/ful/shipments?delivery_id=dl.a1", api + "/ful/shipments?delivery_id=dl.none"},
	})
	if status, out := solo.client.do("GET", api+"/pur/purchase_commitments/c.a", nil); status != http.StatusNotFound || out["code"] != "NOT_FOUND" {
		t.Errorf("an own-scope actor reads the author's commitment: %d %v", status, out)
	}
}
