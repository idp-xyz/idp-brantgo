package events

import (
	"context"
	"encoding/json"
	"fmt"

	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/application"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// fulRead is FUL's read permission, which its document read (shipment_document.get) asks of the
// consumer's actor in Prepare.
const fulRead = "ful.read"

// ShipmentFilePermissions are what evd.formal_files needs for FUL's documents, as
// FormalFilePermissions for TRD's.
func ShipmentFilePermissions() []string {
	return []string{api.CommandRegisterFormalFile, application.PermissionRead, fulRead}
}

// ShipmentSubscription is evd.formal_files on FUL's ShipmentDocumentIssued, on db, EVD's own
// transaction owner.
func ShipmentSubscription(db *bentopg.DB, app Files) messaging.Subscription {
	return messaging.Subscription{
		Consumer:    FormalFiles,
		Source:      fulapi.Source,
		EventTypes:  []eventing.EventType{fulapi.EventShipmentDocumentIssued},
		DB:          db,
		Permissions: ShipmentFilePermissions(),
		Prepare: func(ctx context.Context, envelope eventing.Envelope) (any, error) {
			e, err := ShipmentIssueOf(envelope)
			if err != nil {
				return nil, messaging.RejectEvent(FailureEventInvalid, err)
			}
			files, err := app.PrepareShipmentFiles(ctx, e)
			return files, refusal(err)
		},
		Handler: func(ctx context.Context, e messaging.Event) error {
			files, ok := e.Prepared.([]application.PreparedShipmentFile)
			if !ok {
				return fmt.Errorf("evd: %s delivered without its prepared documents", FormalFiles)
			}
			issue, err := ShipmentIssueOf(e.Envelope)
			if err != nil {
				return messaging.RejectEvent(FailureEventInvalid, err)
			}
			return refusal(app.RegisterShipmentFiles(ctx, e.Exec, issue, files))
		},
	}
}

// ShipmentIssueOf reads envelope as FUL's ShipmentDocumentIssued and keeps the documents FUL
// renders. The others are records of external documents, whose scans are business files already: a
// bill of lading, a certificate of origin, the insurance policy of a CIF or CIP set, and any kind FUL
// adds later. An issue of those only names none.
func ShipmentIssueOf(envelope eventing.Envelope) (application.ShipmentIssue, error) {
	var p struct {
		AggregateType string `json:"aggregate_type"`
		AggregateID   string `json:"aggregate_id"`
		SetID         string `json:"document_set_id"`
		Documents     []struct {
			Kind    string `json:"document_kind"`
			Version int64  `json:"version"`
			Number  string `json:"number"`
		} `json:"documents"`
	}
	if err := json.Unmarshal(envelope.Payload, &p); err != nil {
		return application.ShipmentIssue{}, fmt.Errorf("evd: shipment document event payload: %w", err)
	}
	fail := func(what string) (application.ShipmentIssue, error) {
		return application.ShipmentIssue{}, fmt.Errorf("evd: shipment document event %s: %s", envelope.ID, what)
	}
	switch {
	case envelope.ID == "" || len(envelope.ID) > maxEventID:
		return fail("the event ID is empty or longer than 128 bytes")
	case envelope.Type != fulapi.EventShipmentDocumentIssued || p.AggregateType != "ShipmentDocumentSet":
		return fail("not an issue of a shipment document set")
	case !kernel.ValidIdentifier(p.SetID) || p.SetID != p.AggregateID:
		return fail("document_set_id is not the aggregate's identifier")
	case len(p.Documents) == 0:
		return fail("it names no document")
	}
	out := application.ShipmentIssue{EventID: string(envelope.ID), SetID: p.SetID}
	for _, d := range p.Documents {
		switch {
		case d.Kind == "":
			return fail("a document has no kind")
		case !fulapi.Rendered(d.Kind):
		case d.Version < 1 || d.Number == "":
			return fail("the " + d.Kind + " has no version or number")
		default:
			out.Documents = append(out.Documents, application.IssuedDocument{Kind: d.Kind, Version: d.Version, Number: d.Number})
		}
	}
	return out, nil
}
