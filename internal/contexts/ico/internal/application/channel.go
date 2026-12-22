package application

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The channel (ICO-INV-001, ICO-INV-002). Each function here works in one company, its caller's: Waiting and Settle in
// the company that sealed a message, Deliver in the one it is for. The carrier (adapters/channel) calls them in turn as
// system:ico.channel of each; only it knows both.

// Parcel is a message on its way, as the company that sealed it holds it.
type Parcel struct {
	MessageID string
	From      string
	To        string
	Sequence  int64
	Kind      string
	ObjectID  string
	Content   string
	SHA256    string
	Attempt   int64 `json:"-"` // which offer of the message this is
}

// Waiting returns the first message for company to that is not delivered, nil when nothing goes: all are, or this
// company closed its registration, which then only its own registration's messages pass.
func (s Service) Waiting(ctx context.Context, to string) (p *Parcel, err error) {
	err = s.Ledger.Lookup(ctx, api.CommandSettleMessage, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		w, err := s.begin(ctx, exec)
		if err != nil {
			return err
		}
		root, err := postgres.LoadCounterpart(ctx, exec, w.scope, to)
		if err != nil || root == nil {
			return err
		}
		m, err := postgres.NextOutgoing(ctx, exec, w.scope, to)
		if err != nil || m == nil || (root.State != registration.Open && !slices.Contains(registration.Kinds, m.Kind)) {
			return err
		}
		p = &Parcel{MessageID: m.ID, From: w.self(), To: m.Counterpart, Sequence: m.Sequence, Kind: m.Kind, ObjectID: m.ObjectID, Content: m.Content,
			SHA256: m.SHA256, Attempt: m.Attempts + 1}
		return nil
	})
	return p, err
}

// notOpen is why a company does not take p: the same whether it is not there, never registered the sender, closed its
// registration, or did not let the channel in. The sender learns no more of it.
func notOpen(p Parcel) error {
	return api.Reject(api.CodeCounterpartNotOpen, "/", p.To+" has not registered "+p.From+" as an open counterpart, or its channel is not set up")
}

// Deliver gives p to this company, the one it is for, and refuses what it does not take. It asks first and writes
// nothing where the sender is no open counterpart, not even that it was asked. A message this company has already, with
// the same content, is delivered.
func (s Service) Deliver(ctx context.Context, p Parcel) error {
	var had *postgres.Message
	var root *postgres.Counterpart
	err := s.Ledger.Lookup(ctx, api.CommandReceiveMessage, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		w, err := s.begin(ctx, exec)
		if err != nil {
			return err
		}
		if had, err = postgres.LoadIncoming(ctx, exec, w.scope, p.MessageID); err != nil {
			return err
		}
		root, err = postgres.LoadCounterpart(ctx, exec, w.scope, p.From)
		return err
	})
	if rej, refused := kernel.AsRejection(err); refused && rej.Code == kernel.CodePermissionDenied {
		return notOpen(p)
	}
	switch {
	case err != nil:
		return err
	case had != nil && had.SHA256 == p.SHA256 && had.Counterpart == p.From:
		return nil
	case root == nil || root.State != registration.Open:
		return notOpen(p)
	case had != nil:
		if err = s.Ledger.AuditRejected(ctx, api.CommandReceiveMessage, p.MessageID, api.CodeMessageNotIntact); err != nil {
			return err
		}
		return api.Reject(api.CodeMessageNotIntact, "/", "Message "+p.MessageID+" was received with another content")
	}
	return s.receive(ctx, p)
}

// receipt is a received message as the ledger records it.
type receipt struct{ id string }

func (r receipt) outcome() action.Outcome {
	return action.Outcome{ObjectID: r.id, RowVersion: 1, Status: postgres.Received}
}

// receive runs channel.receive: this company keeps p and applies it to its copy.
func (s Service) receive(ctx context.Context, p Parcel) error {
	hash, err := action.RequestHash(p)
	if err != nil {
		return err
	}
	h := &act{Service: s, of: "message_id",
		lock: func(ctx context.Context, w *work) error { return w.lockOrder(ctx, p.ObjectID, p.From) },
		do: func(ctx context.Context, w *work) (object, error) {
			root := w.roots[p.From]
			if root == nil || root.State != registration.Open {
				return nil, notOpen(p)
			}
			m, err := w.intact(p)
			if err != nil {
				return nil, err
			}
			if had, err := postgres.LoadIncoming(ctx, w.exec, w.scope, m.ID); err != nil {
				return nil, err
			} else if had != nil { // another worker brought it since Deliver looked: the ledger answers what that one stored
				return nil, kernel.Reject(kernel.CodeVersionConflict, "/", "")
			}
			if m.Sequence != root.Received+1 {
				return nil, api.Reject(api.CodeMessageOutOfOrder, "/", "Message "+strconv.FormatInt(m.Sequence, 10)+" of "+p.From+" does not follow message "+
					strconv.FormatInt(root.Received, 10)+", the last one received")
			}
			root.Received++
			w.said[root.Company] = true
			row := messageOf(root, m, p.Content, p.SHA256)
			w.in = append(w.in, row)
			w.raise(api.EventMessageReceived, row)
			err = w.apply(ctx, m, p.From, nil)
			if errors.Is(err, seal.ErrForm) {
				err = api.Reject(api.CodeMessageNotIntact, "/", "The content is not an act of kind "+m.Kind)
			}
			return receipt{m.ID}, err
		},
	}
	_, err = s.Ledger.Execute(ctx, action.Command{Name: api.CommandReceiveMessage, IdempotencyKey: p.MessageID, RequestHash: hash, ObjectID: p.MessageID}, h)
	return err
}

// intact opens p for this company: its content is what was sealed, by the company it comes from, in this tenant and for
// this company, and is what the parcel says.
func (w *work) intact(p Parcel) (seal.Message, error) {
	bad := func(reason string) (seal.Message, error) {
		return seal.Message{}, api.Reject(api.CodeMessageNotIntact, "/", reason)
	}
	if seal.Hash([]byte(p.Content)) != p.SHA256 {
		return bad("The content is not what was sealed: its SHA-256 is another")
	}
	m, err := seal.Open(p.Content)
	switch {
	case err != nil:
		return bad("The content is not a sealed message")
	case m.Tenant != string(w.scope.Tenant):
		return bad("The message is of another tenant")
	case m.To != w.self():
		return bad("The message is for another company")
	case m.From != p.From:
		return bad("The message was sealed by another company")
	case m.ID != p.MessageID || m.Sequence != p.Sequence || m.Kind != p.Kind || m.ObjectID != p.ObjectID || !slices.Contains(api.MessageKinds, m.Kind):
		return bad("The content is not what the message says it is")
	}
	return m, nil
}

// delivery is an outgoing message as the ledger records it.
type delivery struct{ *postgres.Message }

func (d delivery) outcome() action.Outcome {
	return action.Outcome{ObjectID: d.ID, RowVersion: d.RowVersion, Status: d.State}
}

// Settle runs channel.settle in the company that sealed p: the other company has it, or refused it for refusal, nil when
// it did not. A message that is delivered stays so.
func (s Service) Settle(ctx context.Context, p Parcel, refusal *kernel.Rejection) error {
	var code, reason string
	if refusal != nil {
		code = refusal.Code
		for _, f := range refusal.Fields {
			reason = cmp.Or(reason, f.Reason)
		}
		reason = cmp.Or(reason, code)
	}
	hash, err := action.RequestHash([]string{p.MessageID, code, reason})
	if err != nil {
		return err
	}
	var m *postgres.Message
	h := &act{Service: s, of: "message_id",
		lock: func(ctx context.Context, w *work) (err error) {
			m, err = postgres.LockOutgoing(ctx, w.exec, w.scope, p.MessageID)
			return err
		},
		do: func(ctx context.Context, w *work) (object, error) {
			switch {
			case m == nil:
				return nil, notFound("message_id")
			case m.State == postgres.Delivered:
				return delivery{m}, nil
			}
			m.State, m.RefusalCode, m.RefusalReason, m.UpdatedAt = postgres.Delivered, code, reason, w.now
			if refusal != nil {
				m.State = postgres.Refused
			}
			return delivery{m}, postgres.SettleOutgoing(ctx, w.exec, w.scope, m)
		},
	}
	_, err = s.Ledger.Execute(ctx, action.Command{Name: api.CommandSettleMessage, IdempotencyKey: p.MessageID + "." + strconv.FormatInt(p.Attempt, 10),
		RequestHash: hash, ObjectID: p.MessageID, Reason: reason}, h)
	return err
}

// ResendMessage runs channel_message.resend: the channel is told again that the message waits.
func (s Service) ResendMessage(ctx context.Context, cmd api.ResendMessage) (api.Receipt, error) {
	var m *postgres.Message
	return s.run(ctx, cmd, cmd.MessageID, "", cmd.Validate(), &act{of: "message_id",
		lock: func(ctx context.Context, w *work) (err error) {
			m, err = postgres.LockOutgoing(ctx, w.exec, w.scope, cmd.MessageID)
			return err
		},
		do: func(_ context.Context, w *work) (object, error) {
			switch {
			case m == nil:
				return nil, notFound("message_id")
			case m.RowVersion != cmd.ExpectedVersion:
				return nil, staleVersion()
			case m.State == postgres.Delivered:
				return nil, refuse("/args/message_id", "The message is delivered")
			}
			w.raise(api.EventMessageSealed, *m)
			return delivery{m}, nil
		},
	})
}

// registered takes what the other company says of its registration of this one. A registration lets go what this
// company sealed for it meanwhile.
func (w *work) registered(ctx context.Context, m seal.Message) error {
	said, err := seal.Body[registration.Said](m)
	if err != nil {
		return err
	}
	if m.ObjectID != w.self() {
		return api.Reject(api.CodeMessageNotIntact, "/", "The registration is of another company")
	}
	root := w.roots[m.From]
	root.TheirState, root.TheirSide = registration.Closed, said.Side
	if m.Kind == registration.KindClosed {
		return nil
	}
	root.TheirState = registration.Open
	waiting, err := postgres.NextOutgoing(ctx, w.exec, w.scope, m.From)
	if err == nil && waiting != nil {
		w.raise(api.EventMessageSealed, *waiting)
	}
	return err
}
