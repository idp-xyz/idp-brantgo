// Package events holds ICO's Inbox consumer. ico.bindings follows the documents two companies bound to an internal order
// (Context Map R98 TRD→ICO, R99 PUR→ICO; ICO-INV-006): when an export order or a purchase commitment changed, it reads the
// document as its owner publishes it now, before its transaction, and judges the binding of each internal order the document
// belongs to again. The event says only that the document changed: what is judged is never older than what was judged
// before, so the order in which events arrive does not matter.
package events

import (
	"context"
	"encoding/json"
	"fmt"

	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/application"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Bindings is the consumer. Its handler runs as system:inbox.ico.bindings.
const Bindings eventing.InboxConsumer = "ico.bindings"

// FailureDocumentEventInvalid is the failure code of an event that does not name the document it is of: it is refused
// for good.
const FailureDocumentEventInvalid eventing.FailureCode = "ico.document_event_invalid"

// kinds are the documents, by the aggregate type their owners' events name.
var kinds = map[string]string{"SalesOrder": internalorder.DocumentOrder, "PurchaseCommitment": internalorder.DocumentCommitment}

// Judge is ICO's application as the consumer calls it; application.Service implements it.
type Judge interface {
	DocumentChanged(ctx context.Context, kind, id string) ([]application.Judgement, error)
	Judge(ctx context.Context, eventID string, j application.Judgement) error
}

// Subscriptions returns ICO's subscriptions on db, ICO's own transaction owner.
func Subscriptions(db *bentopg.DB, app Judge) []messaging.Subscription {
	on := func(source string, types ...eventing.EventType) messaging.Subscription {
		return messaging.Subscription{Consumer: Bindings, Source: source, EventTypes: types, DB: db,
			Permissions: []string{api.CommandJudgeBinding, api.PermissionRead}, // the ledger asks for ico.read before it replays
			Prepare: func(ctx context.Context, envelope eventing.Envelope) (any, error) {
				kind, id, err := document(envelope)
				if err != nil {
					return nil, messaging.RejectEvent(FailureDocumentEventInvalid, err)
				}
				return app.DocumentChanged(ctx, kind, id)
			},
			Handler: func(ctx context.Context, e messaging.Event) error {
				for _, j := range e.Prepared.([]application.Judgement) {
					if err := app.Judge(ctx, string(e.Envelope.ID), j); err != nil {
						return err
					}
				}
				return nil
			}}
	}
	return []messaging.Subscription{
		on(trdapi.Source, trdapi.EventOrderAmended, trdapi.EventOrderCancelled, trdapi.EventOrderClosedUnfulfilled, trdapi.EventOrderRemainderClosed,
			trdapi.EventOrderClosed),
		on(purapi.Source, purapi.EventPurchaseCommitmentIssued, purapi.EventPurchaseCommitmentChanged, purapi.EventPurchaseCommitmentCancelled,
			purapi.EventPurchaseCommitmentRevoked),
	}
}

// document returns the document envelope is of.
func document(envelope eventing.Envelope) (kind, id string, err error) {
	var p struct {
		AggregateType string `json:"aggregate_type"`
		AggregateID   string `json:"aggregate_id"`
	}
	if err = json.Unmarshal(envelope.Payload, &p); err != nil {
		return "", "", fmt.Errorf("ico: event payload: %w", err)
	}
	if kind = kinds[p.AggregateType]; kind == "" || !kernel.ValidIdentifier(p.AggregateID) {
		return "", "", fmt.Errorf("ico: event %s of type %s names no document", envelope.ID, envelope.Type)
	}
	return kind, p.AggregateID, nil
}
