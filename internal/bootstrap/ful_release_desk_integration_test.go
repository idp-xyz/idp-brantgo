//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The release desk (S8, 2026-12-22): one list says which shipments wait to leave and one which documents wait to be handed
// over, without joining the releases. shipment.list states how far a shipment is packed and how its two releases stand,
// shipment_document_set.list how the documents release stands, commercial_release.list the shipment's status; awaiting_release
// keeps the prepared shipments whose release is not granted, awaiting_handover the sets with an issued bill of lading that no
// document_release.record handed over, of shipments that are not cancelled. Neither filter widens what the caller sees.
func TestTheReleaseDeskListsWhatWaits(t *testing.T) {
	w := newGoodsFlow(t).withQuality().withShipments()
	m := w.c.FUL
	w.provision(goodsGrant(w.world, "gf.lead", "company", "", goodsReaders))
	shipments := func(ctx context.Context, waiting bool) (out []string) {
		t.Helper()
		p, err := m.ListShipments(ctx, fulapi.ShipmentListQuery{AwaitingRelease: waiting})
		w.must(err)
		for _, s := range p.Shipments {
			out = append(out, fmt.Sprintf("%s %s %s/%s", s.ShipmentID, s.Packing, s.ShipmentRelease, s.DocumentsRelease))
		}
		return out
	}
	sets := func(ctx context.Context, waiting bool) (out []string) {
		t.Helper()
		p, err := m.ListDocumentSets(ctx, fulapi.DocumentSetListQuery{AwaitingHandover: waiting})
		w.must(err)
		for _, s := range p.DocumentSets {
			out = append(out, s.ShipmentID+" "+s.DocumentsRelease)
		}
		return out
	}
	want := func(what string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}

	_, err := m.PlanPacking(w.merch, fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "sh.b", ExpectedVersion: 1,
		Packages: []fulapi.Package{{Cartons: 1, CartonFrom: 1, Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "5"}}}}})
	w.must(err)
	want("every shipment", shipments(w.merch, false), "sh.c none /", "sh.b planned /", "sh.x none /", "sh.a actual consumed/")
	want("what waits to leave", shipments(w.merch, true), "sh.c none /", "sh.b planned /")
	want("the buyer's team", shipments(w.buyMate, true), "sh.b planned /")

	// Granted, a shipment waits for its confirmation and no longer for its release; refused, it still waits.
	w.grantedOn(m, "sh.c", fulapi.ScopeShipment)
	_, err = w.c.QLT.RevokeRelease(w.qc, qltapi.RevokeRelease{IdempotencyKey: w.key(), ReleaseID: "rel.a", Reason: "合成：复检发现色差，撤回放行"})
	w.must(err)
	r, err := w.evaluateRelease(m, "sh.b", fulapi.ScopeShipment)
	if err != nil || r.Status != fulapi.ReleaseBlocked {
		t.Fatalf("sh.b %+v %v", r, err)
	}
	want("one granted, one blocked", shipments(w.merch, true), "sh.b planned blocked/")
	for _, e := range answers(w.world, "gf.lead", "/ful/shipments", "?awaiting_release=true", "shipments") {
		if e["shipment_id"] != "sh.b" || e["packing"] != fulapi.PackingPlanned || e["shipment_release"] != fulapi.ReleaseBlocked || e["documents_release"] != nil {
			t.Errorf("over HTTP %v", e)
		}
	}

	// The documents: an issued bill of lading waits until it is handed over, whatever its release says.
	want("no set yet", sets(w.merch, true))
	w.issuedBillOfLading(m, "sh.a")
	w.issuedBillOfLading(m, "sh.b")
	want("two bills of lading", sets(w.merch, true), "sh.b ", "sh.a ")
	want("the buyer's team", sets(w.buyMate, true), "sh.b ")
	w.grantedOn(m, "sh.a", fulapi.ScopeDocuments)
	want("one may be handed over", sets(w.merch, true), "sh.b ", "sh.a granted")
	for _, e := range answers(w.world, "gf.lead", "/ful/document_sets", "?awaiting_handover=true&shipment_id=sh.a", "document_sets") {
		if e["shipment_id"] != "sh.a" || e["documents_release"] != fulapi.ReleaseGranted {
			t.Errorf("over HTTP %v", e)
		}
	}
	_, err = m.RecordDocumentRelease(w.doc, fulapi.RecordDocumentRelease{IdempotencyKey: w.key(), ShipmentID: "sh.a", ExpectedVersion: 1,
		ReleaseKind: fulapi.ReleaseOriginalBL, EvidenceIDs: []string{"evidence"}})
	w.must(err)
	want("handed over", sets(w.merch, true), "sh.b ")
	_, err = m.CancelShipment(w.buyer, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.b", ExpectedVersion: 2, Reason: "合成：改期"})
	w.must(err)
	want("cancelled", sets(w.merch, true))
	want("nothing waits to leave", shipments(w.merch, true))
	want("every set", sets(w.merch, false), "sh.b ", "sh.a consumed")

	page, err := m.ListReleases(w.merch, fulapi.ReleaseListQuery{})
	w.must(err)
	stands := []string{}
	for _, e := range page.Releases {
		stands = append(stands, e.ShipmentID+" "+e.Scope+" "+e.Status+" of a "+e.ShipmentStatus)
	}
	want("the releases and their shipments", stands, "sh.a documents consumed of a confirmed", "sh.b shipment blocked of a cancelled",
		"sh.c shipment granted of a prepared", "sh.a shipment consumed of a confirmed")

	p := documentProbe(t, w.platform, w.tenant, "gf.lead")
	for route, param := range map[string]string{"/ful/shipments": "awaiting_release", "/ful/document_sets": "awaiting_handover"} {
		if status, out := p.client.do("GET", "/api/brant/v1"+route+"?"+param+"=yes", nil); status != 422 || out["code"] != kernel.CodeSchemaInvalid {
			t.Errorf("%s=yes: %d %v", param, status, out)
		}
	}
}
