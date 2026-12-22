package events

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/application"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
)

// judge is the application as the consumer calls it: it finds judgements of a changed document and keeps those it is given.
type judge struct {
	changed []string
	found   []application.Judgement
	judged  []application.Judgement
	events  []string
	err     error
}

func (j *judge) DocumentChanged(_ context.Context, kind, id string) ([]application.Judgement, error) {
	j.changed = append(j.changed, kind+" "+id)
	return j.found, j.err
}

func (j *judge) Judge(_ context.Context, eventID string, one application.Judgement) error {
	j.judged, j.events = append(j.judged, one), append(j.events, eventID)
	return j.err
}

func documentEvent(aggregate, id string) eventing.Envelope {
	body, _ := json.Marshal(map[string]any{"aggregate_type": aggregate, "aggregate_id": id})
	return eventing.Envelope{ID: "evt-1", Source: "idp-brant.trd", Type: "idp-brant.trd.order_amended.v1", Payload: body}
}

// One consumer follows both owners of the documents, with every event of theirs that changes what a bound document says.
func TestSubscriptionsFollowBothOwnersOfTheDocuments(t *testing.T) {
	got := map[string][]eventing.EventType{}
	for _, s := range Subscriptions(nil, &judge{}) {
		if s.Consumer != "ico.bindings" || !slices.Equal(s.Permissions, []string{"binding.judge", "ico.read"}) || s.Prepare == nil || s.Handler == nil {
			t.Errorf("%+v", s)
		}
		got[s.Source] = s.EventTypes
	}
	for source, want := range map[string][]eventing.EventType{
		"idp-brant.trd": {"idp-brant.trd.order_amended.v1", "idp-brant.trd.order_cancelled.v1", "idp-brant.trd.order_closed_unfulfilled.v1",
			"idp-brant.trd.order_remainder_closed.v1", "idp-brant.trd.order_closed.v1"},
		"idp-brant.pur": {"idp-brant.pur.purchase_commitment_issued.v1", "idp-brant.pur.purchase_commitment_changed.v1", "idp-brant.pur.purchase_commitment_cancelled.v1",
			"idp-brant.pur.purchase_commitment_revoked.v1"},
	} {
		if !slices.Equal(got[source], want) {
			t.Errorf("%s: %v", source, got[source])
		}
	}
	if len(got) != 2 {
		t.Errorf("sources %v", got)
	}
}

// The document is read before the transaction and each internal order it is bound to is judged in it, keyed by the event. An
// event that names no document is refused for good; a failure of the application is delivered again.
func TestAChangedDocumentIsJudged(t *testing.T) {
	j := &judge{found: make([]application.Judgement, 2)}
	s := Subscriptions(nil, j)[0]
	for aggregate, want := range map[string]string{"SalesOrder": internalorder.DocumentOrder + " order.1", "PurchaseCommitment": internalorder.DocumentCommitment + " order.1"} {
		j.changed = nil
		prepared, err := s.Prepare(context.Background(), documentEvent(aggregate, "order.1"))
		if err != nil || !slices.Equal(j.changed, []string{want}) || len(prepared.([]application.Judgement)) != 2 {
			t.Fatalf("%s: %v, %v, %v", aggregate, prepared, err, j.changed)
		}
	}
	e := messaging.Event{Consumer: Bindings, Envelope: documentEvent("SalesOrder", "order.1"), Prepared: j.found}
	if err := s.Handler(context.Background(), e); err != nil || len(j.judged) != 2 || !slices.Equal(j.events, []string{"evt-1", "evt-1"}) {
		t.Fatalf("%v, %d judged for %v", err, len(j.judged), j.events)
	}
	j.err = errors.New("connection refused")
	if err := s.Handler(context.Background(), e); !errors.Is(err, j.err) || errors.Is(err, messaging.ErrEventRejected) || len(j.judged) != 3 {
		t.Fatalf("%v after %d", err, len(j.judged))
	}
	j.changed = nil
	for name, envelope := range map[string]eventing.Envelope{"another aggregate": documentEvent("Quote", "quote.1"), "no document": documentEvent("SalesOrder", ""),
		"no object": {Payload: []byte("[]")}} {
		if _, err := s.Prepare(context.Background(), envelope); !errors.Is(err, messaging.ErrEventRejected) || len(j.changed) != 0 {
			t.Errorf("%s: %v, asked %v", name, err, j.changed)
		}
	}
}
