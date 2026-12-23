//go:build integration

package bootstrap_test

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
	refapi "go.idp.xyz/idp-brant/internal/reference/api"
)

// The lists the web workbench still lacked in SUP, CST, CAT, the reference data, STK and MFG (S7-06), over HTTP: each shows a
// caller what the read by ID shows it.

func TestLogisticsOfferList(t *testing.T) {
	s := newSupWorld(t)
	own, mate, lead := creator(s.world, "sup.own", "trade"), creator(s.world, "sup.mate", "trade"), creator(s.world, "sup.lead", "")
	provider := s.staffParty(s.author, "provider.2", []string{ptyapi.RoleSupplier})
	_, err := s.verifyRole(s.author, "provider.2", provider.RowVersion, "role.2", s.win.from, s.win.until, "evidence")
	s.must(err)
	eur := s.currency(s.author, s.reviewer, "EUR", s.win)
	service := s.configure(s.author, s.reviewer, polapi.KindTaxApplication, "tax.service.2", 0, s.win.from, time.Time{},
		polapi.ConfigData{TaxApplication: &polapi.TaxApplication{Name: "service", Side: polapi.TaxSidePurchase, SubjectKind: polapi.SubjectFeeCategory,
			SubjectID: "freight", PartyID: "provider.2", TaxProfile: s.tax, Jurisdiction: "CN", BasisNote: "synthetic"}}, true)
	seal := func(id string, expected, working, supersedes int64) {
		t.Helper()
		_, err := s.seal(s.reviewer, supapi.KindLogisticsOffer, id, expected, working, supersedes)
		s.must(err)
	}
	save := func(ctx context.Context, id string, edit func(*supapi.LogisticsOffer)) {
		t.Helper()
		d := s.logistics()
		edit(&d)
		_, err := s.save(ctx, supapi.KindLogisticsOffer, id, 0, d)
		s.must(err)
	}
	// An offer in force with a draft of its next revision; one ended; a draft in two currencies; one with nothing yet.
	save(own, "log.own.1", func(*supapi.LogisticsOffer) {})
	seal("log.own.1", 1, 1, 0)
	_, err = s.revise(own, supapi.KindLogisticsOffer, "log.own.1", 2, 1)
	s.must(err)
	save(own, "log.own.2", func(d *supapi.LogisticsOffer) {
		d.ServiceRoleRef = &supapi.ServiceRoleRef{PartyID: "provider.2", ServiceRoleID: "role.2", Revision: 1}
		d.Fees[0].TaxApplicationRef = cref(service)
	})
	seal("log.own.2", 1, 1, 0)
	_, err = s.end(s.reviewer, supapi.KindLogisticsOffer, "log.own.2", 2, 1)
	s.must(err)
	save(mate, "log.mate.1", func(d *supapi.LogisticsOffer) {
		fee := s.fee()
		fee.ID, fee.ObligationID, fee.CurrencyRef = "F2", "freight.2", cref(eur)
		d.Destination, d.Fees = "NLRTM", append(d.Fees, fee)
	})
	save(lead, "log.lead.1", func(d *supapi.LogisticsOffer) { *d = supapi.LogisticsOffer{} })

	const offers = apiRoot + "/sup/logistics_offers"
	l := newListProof(t, s.world, "trade", "sup.own", "sup.mate", "sup.read", "sup.audit")
	l.prove(t, provedList{route: offers, rows: "logistics_offers", id: by("offer_id"), at: "updated_at", command: "sup/logistics_offer.list",
		get: under(offers, "offer_id"), filters: map[string]func(row) bool{"supplier_id=provider.2": is("supplier_id", "provider.2"),
			"status=draft": is("status", "draft"), "status=withdrawn": is("offer_id", "log.own.2"), "q=nlrtm": is("offer_id", "log.mate.1"),
			"q=sea.fcl": is("service_code", "sea.fcl"), "q=LOG.OWN": is("owner_actor_id", "sup.own")}})
	if r := oneOf(l.reader, offers, "logistics_offers", is("offer_id", "log.own.1")); r["status"] != "draft" || r["active_revision"] != 1.0 ||
		r["last_revision"] != 2.0 || r["root_version"] != 3.0 || r["service_role_id"] != "role.1" || r["mode"] != "sea" || r["origin"] != "CNSHA" {
		t.Errorf("a revised offer is listed %v", r)
	}
	r := oneOf(l.reader, offers, "logistics_offers", is("offer_id", "log.mate.1"))
	if c := r["currencies"].([]any); r["charges"] != 2.0 || r["active_revision"] != 0.0 || len(c) != 2 || c[0] != "EUR" || c[1] != "USD" {
		t.Errorf("an offer in two currencies is listed %v", r)
	}
	if r := oneOf(l.reader, offers, "logistics_offers", is("offer_id", "log.lead.1")); r["charges"] != 0.0 || r["currencies"] != nil || r["valid_from"] != nil {
		t.Errorf("an empty draft is listed %v", r)
	}
}

func TestMeasurementAndAttestationLists(t *testing.T) {
	c := newCostingWorld(t)
	own, mate, lead := creator(c.world, "cst.own", "trade"), creator(c.world, "cst.mate", "trade"), creator(c.world, "cst.lead", "")
	c.source(c.author, "src.2", "second source")
	record := func(ctx context.Context, id string, d cstapi.MeasurementData) {
		t.Helper()
		_, err := c.c.CST.RecordMeasurement(ctx, cstapi.RecordMeasurement{IdempotencyKey: c.key(), MeasurementID: id, Data: d})
		c.must(err)
	}
	record(own, "measure.own.1", measured())
	two := measured()
	two.Packages = []cstapi.Package{{PackageID: "P1", Count: 3, LengthM: "0.5", WidthM: "0.4", HeightM: "0.3", NetKG: "9", GrossKG: "10.5", LineIDs: []string{"L1", "L2"}},
		{PackageID: "P2", Count: 1, LengthM: "1", WidthM: "1", HeightM: "1", NetKG: "9", GrossKG: "10", LineIDs: []string{"L3"}}}
	two.DeclaredVolumeM3 = "1.18"
	record(mate, "measure.mate.1", two)
	estimate := measured()
	estimate.Kind, estimate.EstimateReason = cstapi.MeasurementEstimated, "no sample yet"
	record(lead, "measure.lead.1", estimate)
	record(lead, "measure.lead.2", measured())
	_, err := c.c.CST.SupersedeMeasurement(own, cstapi.SupersedeMeasurement{IdempotencyKey: c.key(), MeasurementID: "measure.own.1", ExpectedVersion: 1, ActiveRevision: 1,
		Data: measured(), Reason: "measured again"})
	c.must(err)
	_, err = c.c.CST.WithdrawMeasurement(lead, cstapi.WithdrawMeasurement{IdempotencyKey: c.key(), MeasurementID: "measure.lead.2", ExpectedVersion: 1, TargetRevision: 1,
		Reason: "the wrong goods", Evidence: proof})
	c.must(err)
	attest := func(ctx context.Context, id, source, verdict string) {
		t.Helper()
		_, err := c.c.CST.AttestSource(ctx, cstapi.AttestSource{IdempotencyKey: c.key(), AttestationID: id, SourceID: source, Verdict: verdict,
			Reason: "checked with the sender", Evidence: proof})
		c.must(err)
	}
	attest(own, "att.1", "src.1", cstapi.VerdictAttested)
	attest(mate, "att.2", "src.2", cstapi.VerdictDenied)
	attest(lead, "att.3", "src.1", cstapi.VerdictDenied)

	const measurements, attestations = apiRoot + "/cst/measurements", apiRoot + "/cst/source_attestations"
	l := newListProof(t, c.world, "trade", "cst.own", "cst.mate", "cst.read", "cst.audit", "evd.read")
	l.prove(t, provedList{route: measurements, rows: "measurements", id: by("measurement_id"), at: "updated_at", command: "cst/measurement.list",
		get: under(measurements, "measurement_id"), filters: map[string]func(row) bool{"status=withdrawn": is("measurement_id", "measure.lead.2"),
			"kind=estimated": is("measurement_id", "measure.lead.1"), "line_id=L2": is("measurement_id", "measure.mate.1"),
			"q=MEASURE.LEAD": is("owner_actor_id", "cst.lead")}})
	if r := oneOf(l.reader, measurements, "measurements", is("measurement_id", "measure.mate.1")); r["packages"] != 4.0 || r["volume_m3"] != "1.18" ||
		r["gross_kg"] != "41.5" || len(r["line_ids"].([]any)) != 3 {
		t.Errorf("a measurement of two package sizes is listed %v", r)
	}
	if r := oneOf(l.reader, measurements, "measurements", is("measurement_id", "measure.own.1")); r["last_revision"] != 2.0 || r["active_revision"] != 2.0 ||
		r["recorded_by"].(row)["id"] != "cst.own" {
		t.Errorf("a measurement recorded again is listed %v", r)
	}
	l.prove(t, provedList{route: attestations, rows: "attestations", id: by("attestation_id"), at: "attested_at", command: "cst/source_attestation.list",
		get:     under(attestations, "attestation_id"),
		filters: map[string]func(row) bool{"source_id=src.2": is("attestation_id", "att.2"), "verdict=denied": is("verdict", "denied")}})
}

func TestDeclarationProfileAndItemCodeMappingLists(t *testing.T) {
	w, doc1, doc2, _, _ := declarationWorld(t)
	editor, reviewer := w.polActors()
	w.sku(editor, "ST02.blue.M", true, "evidence")
	save := func(ctx context.Context, cmd catapi.SaveDeclarationProfile) {
		t.Helper()
		_, err := w.c.CAT.SaveDeclarationProfile(ctx, cmd)
		w.must(err)
	}
	verify := func(id string, expected, revision int64) {
		t.Helper()
		_, err := w.c.CAT.VerifyDeclarationProfile(doc2, verifyProfile(w.key(), id, expected, revision, "ruling.1"))
		w.must(err)
	}
	// One in force with a draft of its next revision, one in force, one not verified yet.
	save(doc1, declarationProfile(w.key(), "decl.1", 0, "ST01.red.S", 1, codeTable))
	verify("decl.1", 1, 1)
	next := declarationProfile(w.key(), "decl.1", 2, "ST01.red.S", 1, codeTable)
	next.Commodity.Code, next.DeclarationName = "6105100090", "棉制针织男衬衫"
	save(doc1, next)
	save(doc1, declarationProfile(w.key(), "decl.2", 0, "ST02.blue.M", 1, codeTable))
	verify("decl.2", 1, 1)
	save(doc1, declarationProfile(w.key(), "decl.3", 0, "ST02.blue.M", 1, "CN-2027"))
	// Mappings of a supplier's and a customer's codes: one in force with a draft to another SKU.
	code := func(party, role, external string) catapi.ItemCode {
		return catapi.ItemCode{PartyID: party, PartyRole: role, ExternalCode: external}
	}
	saveMapping := func(id string, expected int64, c catapi.ItemCode, sku string) {
		t.Helper()
		_, err := w.saveMapping(editor, id, expected, c, sku, 1)
		w.must(err)
	}
	saveMapping("map.1", 0, code("supplier", catapi.RoleSupplier, "SUP-01"), "ST01.red.S")
	_, err := w.publishMapping(reviewer, "map.1", 1, 1)
	w.must(err)
	saveMapping("map.1", 2, code("supplier", catapi.RoleSupplier, "SUP-01"), "ST02.blue.M")
	saveMapping("map.2", 0, code("supplier", catapi.RoleSupplier, "SUP-02"), "ST02.blue.M")
	_, err = w.publishMapping(reviewer, "map.2", 1, 1)
	w.must(err)
	saveMapping("map.3", 0, code("customer", catapi.RoleCustomer, "CUST 100%"), "ST01.red.S")

	const profiles, mappings = apiRoot + "/cat/declaration_profiles", apiRoot + "/cat/item_code_mappings"
	l := newListProof(t, w, "trade", "cat.own", "cat.mate", "cat.read", "cat.audit")
	l.prove(t, provedList{route: profiles, rows: "profiles", id: by("profile_id"), at: "updated_at", command: "cat/declaration_profile.list",
		get: under(profiles, "profile_id"), filters: map[string]func(row) bool{
			"sku_id=ST02.blue.M": func(r row) bool { return r["key"].(row)["sku_id"] == "ST02.blue.M" }, "status=draft": is("status", "draft"),
			"q=61051": is("profile_id", "decl.1"), "q=%E8%A1%AC%E8%A1%AB": is("profile_id", "decl.1"), "q=DECL.3": is("profile_id", "decl.3")}})
	if r := oneOf(l.reader, profiles, "profiles", is("profile_id", "decl.1")); r["draft_revision"] != 2.0 || r["verified_revision"] != 1.0 ||
		r["commodity_code"] != "6105100090" || r["origin_country"] != "CN" || r["export_control_status"] != "not_controlled" ||
		r["saved_by"].(row)["id"] != "doc.1" || r["root_version"] != 3.0 {
		t.Errorf("a profile in force with a draft is listed %v", r)
	}
	l.prove(t, provedList{route: mappings, rows: "mappings", id: by("mapping_id"), at: "updated_at", command: "cat/item_code_mapping.list",
		get: under(mappings, "mapping_id"), filters: map[string]func(row) bool{
			"party_id=customer": is("mapping_id", "map.3"), "status=active": is("mapping_id", "map.2"), "q=sup-0": func(r row) bool { return r["mapping_id"] != "map.3" },
			"q=100%25": is("mapping_id", "map.3"), "sku_id=ST01.red.S": func(r row) bool { return r["mapping_id"] != "map.2" }}})
	if r := oneOf(l.reader, mappings, "mappings", is("mapping_id", "map.1")); r["draft_revision"] != 2.0 || r["active_revision"] != 1.0 ||
		r["sku"].(row)["sku_id"] != "ST02.blue.M" || r["active_sku"].(row)["sku_id"] != "ST01.red.S" || r["code"].(row)["external_code"] != "SUP-01" {
		t.Errorf("a mapping in force with a draft is listed %v", r)
	}
	if r := oneOf(l.reader, mappings, "mappings", is("mapping_id", "map.3")); r["active_revision"] != 0.0 || r["active_sku"] != nil {
		t.Errorf("a mapping never published is listed %v", r)
	}
}

func TestReferenceLists(t *testing.T) {
	s := newScreeningWorld(t)
	programmes := &programmeWorld{world: s.world}
	s.compliance = s.provision(bootstrap.Grant{Scope: s.scope("company.A"), Actor: actorRef("human", "compliance"), DataScope: "company",
		Permissions: complianceProgrammePermissions})
	s.mustImport("cn.entity", refapi.JurisdictionCN, "v1", "2026-10-01", listEntry("E1", "Alpha"))
	s.mustImport("un.consolidated", refapi.JurisdictionUN, "2026.44", "2026-10-02", listEntry("E1", "Alpha"), listEntry("E2", "Beta"))
	s.mustImport("cn.entity", refapi.JurisdictionCN, "v2", "2026-11-01", listEntry("E1", "Alpha"), listEntry("E2", "Beta"), listEntry("E3", "Gamma"))
	for _, cmd := range []refapi.ImportCountryProgrammes{syntheticCountryProgrammes(cnProgrammeList, "v1", "2026-11-01"),
		syntheticCountryProgrammes(unProgrammeList, "v1", "2026-11-02"), syntheticCountryProgrammes(cnProgrammeList, "v2", "2026-11-03")} {
		_, err := programmes.importProgrammes(s.compliance, cmd)
		s.must(err)
	}
	const screening, country = apiRoot + "/ref/screening_lists", apiRoot + "/ref/country_programme_lists"
	l := newListProof(t, s.world, "trade", "ref.own", "ref.mate", "ref.read", "ref.audit")
	l.prove(t, provedList{route: screening, rows: "lists", id: by("list_code"), at: "imported_at", command: "ref/screening_list.list",
		get: under(screening, "list_code"), filters: map[string]func(row) bool{"q=UN.CON": is("list_code", "un.consolidated"),
			"q=list%20cn": is("list_code", "cn.entity")}})
	if r := oneOf(l.reader, screening, "lists", is("list_code", "cn.entity")); r["version"] != "v2" || r["import_seq"] != 2.0 || r["entry_count"] != 3.0 ||
		r["published_on"] != "2026-11-01" || r["current"] != true || r["imported_by"].(row)["id"] != "compliance" {
		t.Errorf("a list imported twice is listed %v", r)
	}
	l.prove(t, provedList{route: country, rows: "lists", id: by("list_code"), at: "imported_at", command: "ref/country_programme_list.list",
		get: under(country, "list_code"), filters: map[string]func(row) bool{"q=un.": is("list_code", unProgrammeList)}})
	if r := oneOf(l.reader, country, "lists", is("list_code", cnProgrammeList)); r["version"] != "v2" || r["import_seq"] != 2.0 || r["programme_count"] != 2.0 ||
		r["country_count"] != 2.0 || len(r["measures"].([]any)) != 2 || r["measures"].([]any)[0] != "embargo" {
		t.Errorf("a programme list imported twice is listed %v", r)
	}
}

func TestStockBalanceAndReservationLists(t *testing.T) {
	s := newStkFixture(t)
	permissions := append(slices.Clone(stkReaders), stkapi.CommandPlace, stkapi.CommandRelease)
	human := func(id, team string, scope authorization.DataScope) context.Context {
		return s.provision(bootstrap.Grant{Scope: s.scope("company.A"), Actor: actorRef("human", id), Permissions: permissions, DataScope: scope, Team: team})
	}
	lead, eve, solo := human("stk.lead", "store", "company"), human("stk.eve", "east", "company"), human("stk.solo", "west", "own")
	place := func(ctx context.Context, id string, key stkapi.BalanceKey, qty, order, line string) {
		t.Helper()
		_, err := s.c.STK.PlaceReservation(ctx, stkapi.PlaceReservation{IdempotencyKey: s.key(), ReservationID: id, SkuID: key.SkuID, LocationID: key.LocationID,
			BatchID: key.BatchID, CustodyKind: key.CustodyKind, Quantity: qty, UnitID: "PCS", UnitRevision: 1, OrderID: order, OrderLineID: line})
		s.must(err)
	}
	// One released, one a shipment took from, one it used up, one for no order that holds all there is.
	place(lead, "hold.1", stkK1, "2", "order.1", "L1")
	place(lead, "hold.2", stkK1, "3", "order.2", "L1")
	place(eve, "hold.3", stkK2, "1", "order.2", "L2")
	place(solo, "hold.4", stkK4, "4", "", "")
	_, err := s.c.STK.ReleaseReservation(lead, stkapi.ReleaseReservation{IdempotencyKey: s.key(), ReservationID: "hold.1", ExpectedVersion: 1})
	s.must(err)
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	s.must(err)
	for _, sent := range []struct{ shipment, sku, hold, qty string }{{"shipment.2", "sku.1", "hold.2", "0.5"}, {"shipment.3", "sku.2", "hold.3", "1"}} {
		if v := callIssue(t, db, s.scope("company.A"), shipment(sent.shipment, "S1", sent.sku, sent.hold, sent.qty)); !v.OK() {
			t.Fatalf("%s: %+v", sent.shipment, v)
		}
	}

	const balances, reservations = apiRoot + "/stk/balances", apiRoot + "/stk/reservations"
	l := newListProof(t, s.world, "east", "stk.solo", "stk.ann", stkapi.PermissionRead, stkapi.PermissionAudit)
	key := func(r row) string {
		return r["sku_id"].(string) + "/" + r["location_id"].(string) + "/" + r["batch_id"].(string) + "/" + r["custody_kind"].(string)
	}
	l.prove(t, provedList{route: balances, rows: "balances", id: key, at: "updated_at", command: "stk/stock.balance.list",
		get: func(r row) string { return balances + "/" + key(r) }, filters: map[string]func(row) bool{"sku_id=sku.1": is("sku_id", "sku.1"),
			"location_id=loc.factory": is("location_id", "loc.factory"), "batch_id=batch.1&q=SKU.SOLO": is("sku_id", "sku.solo"),
			"custody_kind=external_factory_material": is("location_id", "loc.factory"), "available=true": func(r row) bool { return r["sku_id"] != "sku.solo" }}})
	l.prove(t, provedList{route: reservations, rows: "reservations", id: by("reservation_id"), at: "updated_at", command: "stk/reservation.list",
		get: under(reservations, "reservation_id"), filters: map[string]func(row) bool{"status=released": is("reservation_id", "hold.1"),
			"status=consumed": is("reservation_id", "hold.3"), "sku_id=sku.1": is("sku_id", "sku.1"), "order_id=order.2": is("order_id", "order.2"),
			"q=HOLD.4": is("reservation_id", "hold.4")}})
	// A row is what the read by ID answers, and every writer moves its row to the front: the shipment's guard function too.
	for path, member := range map[string]string{balances: "balances", reservations: "reservations"} {
		_, body := l.reader.do(http.MethodGet, path, nil)
		for i, r := range body[member].([]any) {
			r := maps.Clone(r.(row))
			target := path + "/" + key(r)
			if member == "reservations" {
				target = path + "/" + r["reservation_id"].(string)
			}
			if first := map[string]string{"balances": "sku.2", "reservations": "hold.3"}[member]; i == 0 && r["sku_id"] != first && r["reservation_id"] != first {
				t.Errorf("GET %s lists %v first, not what the last shipment took from", path, r)
			}
			delete(r, "owner_actor_id")
			delete(r, "updated_at")
			r["ok"] = true
			if _, got := l.reader.do(http.MethodGet, target, nil); !reflect.DeepEqual(got, r) {
				t.Errorf("GET %s answers %v, the list %v", target, got, r)
			}
		}
	}
	moduleRead(t, l, apiRoot+"/stk/module", "stk/stk.setting.get", "stk.keeper")
}

func TestCollaborationPlanList(t *testing.T) {
	w := newMfgFixture(t)
	sku, unit := w.line.Sku, w.line.UnitRef
	operation := func(id string, sequence int64) mfgapi.OperationInput {
		return mfgapi.OperationInput{OperationID: id, Name: "sew", Sequence: sequence, SkuID: sku.SkuID, SpecRevision: sku.SpecRevision, Quantity: "5",
			UnitID: unit.ID, UnitRevision: unit.Revision}
	}
	_, err := w.c.MFG.PublishPlan(w.lead, mfgapi.PublishPlan{IdempotencyKey: w.key(), PlanID: "plan.draft", Target: mfgapi.StatusDraft, FactoryPartyID: "factory.1",
		Note: "not agreed yet", Operations: []mfgapi.OperationInput{operation("op.1", 1), operation("op.2", 2)}})
	w.must(err)

	const plans = apiRoot + "/mfg/collaboration_plans"
	l := newListProof(t, w.world, "make", "mfg.solo", "mfg.mate", mfgapi.PermissionRead, mfgapi.PermissionAudit)
	l.prove(t, provedList{route: plans, rows: "plans", id: by("plan_id"), at: "opened_at", command: "mfg/collaboration_plan.list", get: under(plans, "plan_id"),
		filters: map[string]func(row) bool{"status=draft": is("plan_id", "plan.draft"), "factory_id=factory.1": is("factory_party_id", "factory.1"),
			"order_id=order.other": is("plan_id", "plan.a"), "order_id=order.nt": is("plan_id", "plan.nt"), "q=AGREED": is("plan_id", "plan.draft"),
			"q=plan.s": is("plan_id", "plan.solo")}})
	if r := oneOf(l.reader, plans, "plans", is("plan_id", "plan.draft")); r["operations"] != 2.0 || r["materials"] != 0.0 || r["order_ids"] != nil ||
		r["opened_by"].(row)["id"] != "mfg.lead" {
		t.Errorf("a draft plan is listed %v", r)
	}
	// The team sees its plan, and of the orders it serves only those of the subcontracts the team sees.
	if r := oneOf(l.reader, plans, "plans", is("plan_id", "plan.a")); len(r["order_ids"].([]any)) != 2 {
		t.Errorf("a plan that serves two orders is listed %v", r)
	}
	if r := oneOf(l.others["team"], plans, "plans", is("plan_id", "plan.a")); !reflect.DeepEqual(r["order_ids"], []any{w.order.ObjectID}) {
		t.Errorf("a plan of the team's is listed %v", r)
	}
	if _, body := l.others["team"].do(http.MethodGet, plans+"?order_id=order.other", nil); body["plans"] != nil {
		t.Errorf("the team finds a plan by an order of a subcontract it does not see: %v", body)
	}
	moduleRead(t, l, apiRoot+"/mfg/module", "mfg/mfg.setting.get", "mfg.lead")
}

// moduleRead proves the read of a company's module switch: by turned it on in the reader's company, another company never
// set it.
func moduleRead(t *testing.T, l *listProof, path, command, by string) {
	t.Helper()
	before := l.recorded(command, "read")
	status, body := l.reader.do(http.MethodGet, path, nil)
	if status != http.StatusOK || body["enabled"] != true || body["row_version"] != 1.0 || body["updated_at"] == nil ||
		!reflect.DeepEqual(body["updated_by"], row{"kind": "human", "id": by}) {
		t.Errorf("GET %s: %d %v", path, status, body)
	}
	if n := l.recorded(command, "read") - before; n != 1 {
		t.Errorf("GET %s left %d entries in the audit trail", path, n)
	}
	if status, body = l.others["another company"].do(http.MethodGet, path, nil); status != http.StatusOK || body["enabled"] != false || body["row_version"] != 0.0 ||
		body["updated_at"] != nil || body["updated_by"] != nil {
		t.Errorf("GET %s of a company that never set it: %d %v", path, status, body)
	}
	for _, parameter := range []string{"limit", "nonsense"} {
		if status, body = l.reader.do(http.MethodGet, path+"?"+parameter+"=1", nil); status != http.StatusUnprocessableEntity || refusedMember(body) != "/"+parameter {
			t.Errorf("GET %s?%s=1: %d %v", path, parameter, status, body)
		}
	}
	none := l.caller(l.w.scope("company.A"), "proof.nobody", "company", "", []string{"evd.read"})
	if status, body = none.do(http.MethodGet, path, nil); status != http.StatusForbidden || body["code"] != kernel.CodePermissionDenied {
		t.Errorf("GET %s without the permission: %d %v", path, status, body)
	}
}
