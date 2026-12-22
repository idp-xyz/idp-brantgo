package application

import (
	"context"
	"fmt"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/mailmessage"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/outgoingmail"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// FileMail files a message as a person says (api.MailCommands): from then on it belongs to the owner
// of the customer it is filed to, or, without a customer, to the person who filed it.
func (s Service) FileMail(ctx context.Context, cmd api.FileMail) (api.Receipt, error) {
	return s.personCommand(ctx, api.CommandFileMail, cmd.MessageID, cmd.Reason, cmd,
		&fileMail{refile: refile{s: s, id: cmd.MessageID, expected: cmd.ExpectedVersion}, cmd: cmd})
}

// DismissMail records that a message is about no customer and no object (api.MailCommands). It keeps
// its owner.
func (s Service) DismissMail(ctx context.Context, cmd api.DismissMail) (api.Receipt, error) {
	return s.personCommand(ctx, api.CommandDismissMail, cmd.MessageID, cmd.Reason, cmd,
		&dismissMail{refile: refile{s: s, id: cmd.MessageID, expected: cmd.ExpectedVersion}, reason: cmd.Reason})
}

// refile gives a message another filing.
type refile struct {
	s        Service
	id       string
	expected int64
	m        *postgres.MailMessage // locked
}

func (h *refile) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.m, err = postgres.MailMessageByID(ctx, exec, scopeOf(ctx), h.id, true)
	return err
}

// check refuses a message the person does not see and one that was filed since they looked at it.
func (h *refile) check(d authorization.Decision) error {
	if h.m == nil || !d.Sees(h.m.OwnerActor, h.m.OwnerTeam) {
		return kernel.Reject(kernel.CodeNotFound, "/args/message_id", "")
	}
	if v := h.m.Filing.Version; v != h.expected {
		return kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", fmt.Sprintf("The message is at version %d", v))
	}
	return nil
}

func (h *refile) store(ctx context.Context, exec bentopg.Executor, d authorization.Decision, f mailmessage.Filing) (action.Outcome, error) {
	m := h.m
	m.Filing = postgres.MailFiling{Filing: f, Version: m.Filing.Version + 1, By: d.Actor, Epoch: d.Epoch, At: h.s.Clock.Now()}
	if err := postgres.UpdateMailFiling(ctx, exec, scopeOf(ctx), *m); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: m.ID, RowVersion: m.Filing.Version, Status: f.Status,
		Events: []action.Event{messageEvent(api.EventMailFiled, *m, map[string]any{"message_id": m.ID})}}, nil
}

type dismissMail struct {
	refile
	reason string
}

func (h *dismissMail) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.check(d); err != nil {
		return action.Outcome{}, err
	}
	if h.m.Filing.Status == mailmessage.Dismissed {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/message_id", "The message is dismissed already")
	}
	return h.store(ctx, exec, d, mailmessage.Filing{Status: mailmessage.Dismissed, Basis: mailmessage.BasisPerson, Reason: h.reason})
}

type fileMail struct {
	refile
	cmd api.FileMail
	// read by Prepare
	customer *ptyapi.CustomerMatch
	object   *mailmessage.Object
	refused  error
}

// Prepare looks the customer and the object up as the person: they file to what they see.
func (h *fileMail) Prepare(ctx context.Context) error {
	h.customer, h.object, h.refused = nil, nil, nil
	if id := h.cmd.CustomerID; id != "" {
		found, err := h.s.Mail().Customers.FindCustomers(ctx, ptyapi.FindCustomers{PartyIDs: []string{id}})
		if err != nil {
			return err
		}
		if len(found) == 0 {
			h.refused = kernel.Reject(kernel.CodeReferenceInvalid, "/args/customer_id", "No confirmed customer the caller sees")
			return nil
		}
		h.customer = &found[0]
	}
	err := h.find(ctx)
	if rej, ok := kernel.AsRejection(err); ok {
		h.refused = rej
		return nil
	}
	return err
}

func (h *fileMail) find(ctx context.Context) error {
	var x mailmessage.Object
	switch o, number := h.cmd.Object, h.cmd.ObjectNumber; {
	case o != nil:
		x = mailmessage.Object{Type: o.Type, ID: o.ID, Revision: o.Revision}
	case number != "":
		found, err := h.s.numbered(ctx, []string{number})
		if err != nil {
			return err
		}
		var ok bool
		if x, ok = found[number]; !ok {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/object_number", "No document of the company has this number")
		}
	default:
		return nil
	}
	if err := h.s.checkObject(ctx, outgoingmail.Object{Type: x.Type, ID: x.ID, Revision: x.Revision}); err != nil {
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeReferenceInvalid && x.Number != "" {
			return kernel.Reject(rej.Code, "/args/object_number", "The number is of a document the caller does not see")
		}
		return err
	}
	h.object = &x
	return nil
}

func (h *fileMail) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.check(d); err != nil {
		return action.Outcome{}, err
	}
	if h.refused != nil {
		return action.Outcome{}, h.refused
	}
	f := mailmessage.Filing{Status: mailmessage.Filed, Basis: mailmessage.BasisPerson, Object: h.object, Reason: h.cmd.Reason}
	h.m.OwnerActor, h.m.OwnerTeam = d.Actor.ID, d.Team
	if h.customer != nil {
		f.CustomerID = h.customer.PartyID
		h.m.OwnerActor, h.m.OwnerTeam = h.customer.OwnerActorID, h.customer.OwnerTeamID
	}
	return h.store(ctx, exec, d, f)
}
