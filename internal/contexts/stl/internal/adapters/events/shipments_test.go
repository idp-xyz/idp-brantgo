package events

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"go.idp.xyz/idp-bento-go/eventing"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func confirmed(fields map[string]any) messaging.Event {
	p := map[string]any{"aggregate_type": "Shipment", "aggregate_id": "shipment.1", "aggregate_version": 3, "shipment_id": "shipment.1",
		"order_id": "order.1"}
	for k, v := range fields {
		p[k] = v
	}
	b, err := json.Marshal(p)
	if err != nil {
		panic(err)
	}
	return messaging.Event{Consumer: InsuranceDeclarations, Envelope: eventing.Envelope{ID: "evt-1", Source: fulapi.Source,
		Type: fulapi.EventShipmentConfirmed, Payload: b}}
}

// WBS S8-01, R30: stl.insurance_declaration takes FUL's ShipmentConfirmed alone and holds insurance_declaration.open and
// stl.read. Prepare asks the application for the shipment before the transaction, and the handler hands it what Prepare
// read; a payload that does not name the shipment it confirms is refused for good in either step, and every failure of the
// application is retried.
func TestInsuranceDeclarationConsumer(t *testing.T) {
	c := &credit{}
	sub := Subscriptions(nil, c)[2]
	grants, err := messaging.InboxGrants(Subscriptions(nil, c))
	if err != nil || sub.Consumer != "stl.insurance_declaration" || sub.Source != "idp-brant.ful" ||
		!slices.Equal(sub.EventTypes, []eventing.EventType{"idp-brant.ful.shipment_confirmed.v1"}) ||
		grants[2].Actor != (kernel.ActorRef{Kind: kernel.ActorSystem, ID: "inbox.stl.insurance_declaration"}) ||
		!slices.Equal(grants[2].Permissions, []string{"insurance_declaration.open", "stl.read"}) {
		t.Fatalf("%+v %+v %v", sub, grants, err)
	}
	e := confirmed(nil)
	if err = sub.Handler(context.Background(), e); err == nil || errors.Is(err, messaging.ErrEventRejected) {
		t.Fatalf("without the prepared basis: %v; want a retry", err)
	}
	if e.Prepared, err = sub.Prepare(context.Background(), e.Envelope); err != nil || !slices.Equal(c.shipments, []string{"shipment.1"}) {
		t.Fatalf("prepare %v, %v", c.shipments, err)
	}
	if err = sub.Handler(context.Background(), e); err != nil || !slices.Equal(c.declared, []string{"evt-1 shipment.1 UTC"}) {
		t.Fatalf("handler %v, %v", c.declared, err)
	}

	another := confirmed(nil)
	another.Envelope.Type = fulapi.EventShipmentDocumentIssued
	noJSON := confirmed(nil)
	noJSON.Envelope.Payload = json.RawMessage(`[1]`)
	for name, bad := range map[string]messaging.Event{"another aggregate": confirmed(map[string]any{"aggregate_type": "CommercialRelease"}),
		"another shipment": confirmed(map[string]any{"shipment_id": "shipment.2"}), "no shipment": confirmed(map[string]any{"shipment_id": nil}),
		"another event": another, "not an object": noJSON} {
		if _, err = sub.Prepare(context.Background(), bad.Envelope); !errors.Is(err, messaging.ErrEventRejected) {
			t.Errorf("prepare of %s: %v", name, err)
		}
		if err = sub.Handler(context.Background(), bad); !errors.Is(err, messaging.ErrEventRejected) {
			t.Errorf("handler of %s: %v", name, err)
		}
	}
	if len(c.shipments) != 1 || len(c.declared) != 1 {
		t.Fatalf("the application saw a malformed event: %v %v", c.shipments, c.declared)
	}
	failure := errors.New("POL unavailable")
	failing := Subscriptions(nil, &credit{prepareErr: failure, err: failure})[2]
	if _, err = failing.Prepare(context.Background(), e.Envelope); !errors.Is(err, failure) || errors.Is(err, messaging.ErrEventRejected) {
		t.Errorf("a failed read: %v; want a retry", err)
	}
	if err = failing.Handler(context.Background(), e); !errors.Is(err, failure) || errors.Is(err, messaging.ErrEventRejected) {
		t.Errorf("a failed command: %v; want a retry", err)
	}
}
