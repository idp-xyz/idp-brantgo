package events

import (
	"context"
	"encoding/json"
	"fmt"

	"go.idp.xyz/idp-bento-go/eventing"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/application"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// InsuranceDeclarations is the consumer of FUL's ShipmentConfirmed (Context Map R30 FUL→STL; WBS S8-01): a shipment that
// left goods on insured credit gets its declaration to the insurer, once; every other is settled without effect. Its
// handler runs as system:inbox.stl.insurance_declaration, which brant-admin inbox grants InsuranceDeclarationPermissions.
const InsuranceDeclarations eventing.InboxConsumer = "stl.insurance_declaration"

// FailureShipmentEventInvalid is the failure code of a ShipmentConfirmed whose payload does not name its shipment: the
// event is refused for good.
const FailureShipmentEventInvalid eventing.FailureCode = "stl.shipment_event_invalid"

// shipment is the aggregate type of FUL's shipment events.
const shipment = "Shipment"

// InsuranceDeclarationPermissions are what insurance_declaration.open needs, and stl.read for the command ledger's
// stored-result read.
func InsuranceDeclarationPermissions() []string {
	return []string{api.CommandOpenDeclaration, api.PermissionRead}
}

// Declarations is what stl.insurance_declaration asks of STL's application; application.Service implements it.
type Declarations interface {
	PrepareDeclaration(ctx context.Context, shipmentID string) (application.DeclarationBasis, error)
	DeclareOnConfirmation(ctx context.Context, eventID, shipmentID string, b application.DeclarationBasis) error
}

// InsuranceDeclarationPrepare reads, before the consumer's transaction, whether the shipment left on insured credit and the
// company's time zone (application.PrepareDeclaration). A failed read is retried.
func InsuranceDeclarationPrepare(app Declarations) func(ctx context.Context, envelope eventing.Envelope) (any, error) {
	return func(ctx context.Context, envelope eventing.Envelope) (any, error) {
		id, err := shipmentOf(envelope)
		if err != nil {
			return nil, messaging.RejectEvent(FailureShipmentEventInvalid, err)
		}
		return app.PrepareDeclaration(ctx, id)
	}
}

// InsuranceDeclarationHandler opens the shipment's declaration (application.DeclareOnConfirmation) with what
// InsuranceDeclarationPrepare read. Every failure is delivered again.
func InsuranceDeclarationHandler(app Declarations) messaging.EventFunc {
	return func(ctx context.Context, e messaging.Event) error {
		id, err := shipmentOf(e.Envelope)
		if err != nil {
			return messaging.RejectEvent(FailureShipmentEventInvalid, err)
		}
		basis, ok := e.Prepared.(application.DeclarationBasis)
		if !ok {
			return fmt.Errorf("stl: %s delivered without its prepared declaration basis", InsuranceDeclarations)
		}
		return app.DeclareOnConfirmation(ctx, string(e.Envelope.ID), id, basis)
	}
}

// shipmentOf returns the shipment envelope confirms, or says what its payload lacks.
func shipmentOf(envelope eventing.Envelope) (string, error) {
	var p struct {
		AggregateType string `json:"aggregate_type"`
		AggregateID   string `json:"aggregate_id"`
		ShipmentID    string `json:"shipment_id"`
	}
	if err := json.Unmarshal(envelope.Payload, &p); err != nil {
		return "", fmt.Errorf("stl: shipment event payload: %w", err)
	}
	if envelope.Type != fulapi.EventShipmentConfirmed || p.AggregateType != shipment || !kernel.ValidIdentifier(p.ShipmentID) || p.ShipmentID != p.AggregateID {
		return "", fmt.Errorf("stl: event %s of type %s does not name the shipment it confirms", envelope.ID, envelope.Type)
	}
	return p.ShipmentID, nil
}
