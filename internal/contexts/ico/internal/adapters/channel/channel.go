// Package channel carries sealed messages from one company of a tenant to another (ICO-INV-002, WBS S8-02).
//
// It is the only code of a bounded context that names the company it works in, and the only code of Brant that works in
// two: first in the company that sealed a message, then in the one it is for, each time as that company's own system
// actor system:ico.channel, in a transaction of its own under that company's row level security. No transaction and no
// session sees both. A company whose administrator did not let the channel in (brant-admin channel) takes and gives
// nothing.
package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/application"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Channel is ICO's application as the carrier calls it, each function in the company of the Principal of ctx.
// application.Service implements it.
type Channel interface {
	Waiting(ctx context.Context, to string) (*application.Parcel, error)
	Deliver(ctx context.Context, p application.Parcel) error
	Settle(ctx context.Context, p application.Parcel, refusal *kernel.Rejection) error
}

// Carrier returns the dispatcher's carrier of ICO's sealed messages. The event says only that something waits for a
// company; what is carried is what the channel holds, in its order, until nothing waits or the other company refuses a
// message. A crash between the two companies leaves the message sealed and received: it is offered again, the other
// company knows it by its ID and hash, and it is marked delivered.
func Carrier(c Channel) messaging.Carrier {
	return messaging.Carrier{Name: api.ChannelActorID, Source: api.Source, Type: api.EventMessageSealed,
		Carry: func(ctx context.Context, envelope eventing.Envelope) error { return carry(ctx, c, envelope) }}
}

func carry(ctx context.Context, c Channel, envelope eventing.Envelope) error {
	var event struct {
		Counterpart string `json:"counterpart_company_id"`
	}
	from, err := kernel.ParseScope(envelope.Scope)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(envelope.Payload, &event); err != nil {
		return err
	}
	to, err := kernel.NewScope(string(from.Tenant), event.Counterpart) // never another tenant
	if err != nil {
		return err
	}
	if kernel.ValidIdentifier(envelope.CorrelationID) {
		ctx = action.WithCorrelation(ctx, envelope.CorrelationID)
	}
	sender, err := in(ctx, from)
	if err != nil {
		return err
	}
	addressee, err := in(ctx, to)
	if err != nil {
		return err
	}
	for {
		p, err := c.Waiting(sender, event.Counterpart)
		if err != nil || p == nil {
			return err
		}
		refusal, err := deliver(addressee, c, *p)
		if err != nil {
			return err
		}
		if err = c.Settle(sender, *p, refusal); err != nil || refusal != nil {
			return err
		}
	}
}

// deliver gives p to its addressee and returns its refusal. That another change of the two companies' came first is no
// refusal: the message is offered again.
func deliver(ctx context.Context, c Channel, p application.Parcel) (*kernel.Rejection, error) {
	err := c.Deliver(ctx, p)
	var refusal *kernel.Rejection
	if errors.As(err, &refusal) && refusal.Code != kernel.CodeVersionConflict {
		return refusal, nil
	}
	if err != nil {
		err = fmt.Errorf("ico: deliver message %s: %w", p.MessageID, err)
	}
	return nil, err
}

// in returns ctx as company scope's own channel actor.
func in(ctx context.Context, scope kernel.Scope) (context.Context, error) {
	return identity.WithPrincipal(ctx, identity.Principal{Actor: kernel.ActorRef{Kind: kernel.ActorSystem, ID: api.ChannelActorID}, Scope: scope})
}
