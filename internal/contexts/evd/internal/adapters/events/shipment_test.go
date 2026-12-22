package events

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/application"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
)

// WBS S7-07: evd.formal_files also files the commercial invoices and packing lists FUL issues
// (Context Map R96 FUL→EVD).

// issued is FUL's ShipmentDocumentIssued as its ledger writes it, with fields changed (nil deletes one).
func issued(fields map[string]any) eventing.Envelope {
	p := map[string]any{"tenant_id": "tenant.1", "company_id": "company.A", "actor_kind": "human", "actor_id": "doc.1", "authority_epoch": 3,
		"action_id": "act-1", "aggregate_type": "ShipmentDocumentSet", "aggregate_id": "docs.1", "aggregate_version": 4, "document_set_id": "docs.1",
		"documents": []map[string]any{
			{"document_kind": "commercial_invoice", "version": 1, "number": "CI-2026-00001"},
			{"document_kind": "packing_list", "version": 2, "number": "PL-2026-00001"},
			{"document_kind": "bill_of_lading", "version": 1, "number": "COSU123"},
			{"document_kind": "insurance_policy", "version": 1, "number": "SYN-CARGO-0001"}}}
	for k, v := range fields {
		if v == nil {
			delete(p, k)
			continue
		}
		p[k] = v
	}
	body, _ := json.Marshal(p)
	return eventing.Envelope{ID: "evt-7", Source: fulapi.Source, Type: fulapi.EventShipmentDocumentIssued, Payload: body}
}

func TestShipmentIssueNamesTheRenderedDocuments(t *testing.T) {
	got, err := ShipmentIssueOf(issued(nil))
	want := application.ShipmentIssue{EventID: "evt-7", SetID: "docs.1", Documents: []application.IssuedDocument{
		{Kind: "commercial_invoice", Version: 1, Number: "CI-2026-00001"}, {Kind: "packing_list", Version: 2, Number: "PL-2026-00001"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, %v; want %+v", got, err, want)
	}
	external := []map[string]any{{"document_kind": "bill_of_lading", "version": 1, "number": "COSU123"}, {"document_kind": "a_later_kind"}}
	if got, err = ShipmentIssueOf(issued(map[string]any{"documents": external})); err != nil || len(got.Documents) != 0 {
		t.Fatalf("records of external documents only: %+v, %v", got, err)
	}
	for name, c := range map[string]struct {
		e    eventing.Envelope
		want string
	}{
		"no ID":             {withID(issued(nil), ""), "event ID"},
		"another aggregate": {issued(map[string]any{"aggregate_type": "Shipment"}), "not an issue"},
		"another set":       {issued(map[string]any{"document_set_id": "docs.2"}), "document_set_id"},
		"no document":       {issued(map[string]any{"documents": nil}), "no document"},
		"no kind":           {issued(map[string]any{"documents": []map[string]any{{"version": 1, "number": "1"}}}), "no kind"},
		"no version":        {issued(map[string]any{"documents": []map[string]any{{"document_kind": "packing_list", "number": "1"}}}), "no version or number"},
		"no number":         {issued(map[string]any{"documents": []map[string]any{{"document_kind": "packing_list", "version": 1}}}), "no version or number"},
		"no JSON":           {eventing.Envelope{ID: "evt-7", Type: fulapi.EventShipmentDocumentIssued, Payload: []byte("{")}, "payload"},
	} {
		if _, err := ShipmentIssueOf(c.e); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestShipmentSubscription(t *testing.T) {
	f := &files{}
	s := ShipmentSubscription(nil, f)
	if s.Consumer != "evd.formal_files" || s.Source != "idp-brant.ful" || !slices.Equal(s.EventTypes, []eventing.EventType{"idp-brant.ful.shipment_document_issued.v1"}) ||
		!slices.Equal(s.Permissions, []string{"formal_file.register", "evd.read", "ful.read"}) {
		t.Fatalf("%+v", s)
	}
	prepared, err := s.Prepare(t.Context(), issued(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Handler(t.Context(), messaging.Event{Envelope: issued(nil), Prepared: prepared}); err != nil || len(f.issues) != 1 || f.issues[0].SetID != "docs.1" {
		t.Fatalf("%+v, %v", f.issues, err)
	}
	if _, err = s.Prepare(t.Context(), issued(map[string]any{"documents": nil})); !errors.Is(err, messaging.ErrEventRejected) || !strings.Contains(err.Error(), string(FailureEventInvalid)) {
		t.Fatalf("a malformed event: %v", err)
	}
	f.prepareErr = errors.New("the database is away")
	if _, err = s.Prepare(t.Context(), issued(nil)); !errors.Is(err, f.prepareErr) || errors.Is(err, messaging.ErrEventRejected) {
		t.Fatalf("a failed read: %v", err)
	}
}
