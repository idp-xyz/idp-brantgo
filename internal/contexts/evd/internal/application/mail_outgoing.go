package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/outgoingmail"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/interop"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// PrepareMail stores a mail as its recipients will get it (api.MailCommands).
func (s Service) PrepareMail(ctx context.Context, cmd api.PrepareMail) (api.Receipt, error) {
	return s.personCommand(ctx, api.CommandPrepareMail, cmd.MailID, "", cmd, &prepareMail{s: s, cmd: cmd})
}

type prepareMail struct {
	s   Service
	cmd api.PrepareMail
	// read by Prepare
	files   []postgres.File
	refused error
}

func (h *prepareMail) object() outgoingmail.Object {
	return outgoingmail.Object{Type: h.cmd.Object.Type, ID: h.cmd.Object.ID, Revision: h.cmd.Object.Revision}
}

func (h *prepareMail) Prepare(ctx context.Context) error {
	h.files, h.refused = nil, nil
	err := h.s.checkObject(ctx, h.object())
	if rej, ok := kernel.AsRejection(err); ok {
		h.refused = rej
		return nil
	}
	if err != nil {
		return err
	}
	ids := make([]string, len(h.cmd.Attachments))
	for i, a := range h.cmd.Attachments {
		ids[i] = a.FileID
	}
	h.files, h.refused, err = h.s.attachable(ctx, api.CommandPrepareMail, h.object(), ids, false)
	return err
}

// Lock locks nothing: the mail is new, and a second one with its ID meets the primary key.
func (h *prepareMail) Lock(context.Context, bentopg.Executor) error { return nil }

func (h *prepareMail) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc := scopeOf(ctx)
	known, err := postgres.OutgoingMailByID(ctx, exec, sc, h.cmd.MailID, false)
	if err != nil {
		return action.Outcome{}, err
	}
	if known != nil {
		return action.Outcome{}, kernel.RejectAs(api.CodeBusinessKeyConflict, kernel.CategoryConflict, "/args/mail_id", "The mail ID is taken")
	}
	account, err := sendingAccount(ctx, exec, h.cmd.AccountRef)
	if err != nil {
		return action.Outcome{}, err
	}
	if h.refused != nil {
		return action.Outcome{}, h.refused
	}
	c := outgoingmail.Content{AccountRef: account.Ref, From: account.Address, To: h.cmd.To, Cc: h.cmd.Cc, Subject: h.cmd.Subject, Body: h.cmd.Body,
		Object: h.object()}
	for _, f := range h.files {
		c.Attachments = append(c.Attachments, outgoingmail.Attachment{FileID: f.ID, SHA256: f.SHA256})
	}
	now := h.s.Clock.Now()
	m := postgres.OutgoingMail{ID: h.cmd.MailID, Content: c, ContentSHA256: c.Hash(), Status: outgoingmail.Prepared, RowVersion: 1,
		HeaderID:   outgoingmail.HeaderID(string(sc.Tenant), string(sc.Company), h.cmd.MailID, account.Address),
		PreparedBy: d.Actor.ID, PreparedEpoch: d.Epoch, PreparedAt: now, OwnerActor: d.Actor.ID, OwnerTeam: d.Team}
	if err = postgres.InsertOutgoingMail(ctx, exec, sc, m); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: m.ID, RowVersion: 1, Status: m.Status}, nil
}

// sendingAccount returns the account of the company that sends mail: ref, or the only one there is.
func sendingAccount(ctx context.Context, exec bentopg.Executor, ref string) (*postgres.MailAccount, error) {
	accounts, err := postgres.MailAccounts(ctx, exec, scopeOf(ctx), ref)
	if err != nil {
		return nil, err
	}
	var sending []postgres.MailAccount
	var labels []string
	for _, a := range accounts {
		if a.Sends {
			sending, labels = append(sending, a), append(labels, a.Ref)
		}
	}
	switch {
	case len(sending) == 1:
		return &sending[0], nil
	case len(sending) > 1:
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/args/account_ref", "Several accounts send mail, name one: "+strings.Join(labels, ", "))
	case ref != "":
		return nil, kernel.RejectAs(api.CodeExternalChannelNotConfigured, kernel.CategoryInvalid, "/args/account_ref", "No account of this label sends mail")
	}
	return nil, kernel.RejectAs(api.CodeExternalChannelNotConfigured, kernel.CategoryInvalid, "/args", "No account of the company sends mail; the mail worker opens one")
}

// step is a step of a mail a person takes.
type step struct {
	s        Service
	id       string
	expected int64
	m        *postgres.OutgoingMail // locked
}

func (h *step) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.m, err = postgres.OutgoingMailByID(ctx, exec, scopeOf(ctx), h.id, true)
	return err
}

// check refuses a mail the person does not see, one that changed since they looked at it, and one
// whose state does not allow the step.
func (h *step) check(d authorization.Decision, allowed func(status string) error) error {
	if h.m == nil || !d.Sees(h.m.OwnerActor, h.m.OwnerTeam) {
		return kernel.Reject(kernel.CodeNotFound, "/args/mail_id", "")
	}
	if h.m.RowVersion != h.expected {
		return kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", fmt.Sprintf("The mail is at version %d", h.m.RowVersion))
	}
	var no outgoingmail.NotAllowed
	switch err := allowed(h.m.Status); {
	case err == nil:
		return nil
	case !errors.As(err, &no):
		return err
	case no.ResultUnknown:
		return kernel.RejectAs(api.CodeExternalResultUnknown, kernel.CategoryConflict, "/args/mail_id", no.Reason)
	default:
		return kernel.Reject(kernel.CodeInvalidState, "/args/mail_id", no.Reason)
	}
}

// store stores the mail as the step left it.
func (h *step) store(ctx context.Context, exec bentopg.Executor, events ...action.Event) (action.Outcome, error) {
	h.m.RowVersion, h.m.UpdatedAt = h.m.RowVersion+1, h.s.Clock.Now()
	if err := postgres.UpdateOutgoingMail(ctx, exec, scopeOf(ctx), *h.m); err != nil {
		return action.Outcome{}, err
	}
	for i := range events {
		events[i].AggregateVersion = h.m.RowVersion
	}
	return action.Outcome{ObjectID: h.m.ID, RowVersion: h.m.RowVersion, Status: h.m.Status, Events: events}, nil
}

// outgoingEvent is an event of a mail of ours: what it is about and the hash of its content, no
// address and no text.
func outgoingEvent(eventType string, m postgres.OutgoingMail, fields map[string]any) action.Event {
	o := m.Content.Object
	fields["mail_id"], fields["object_type"], fields["object_id"], fields["object_revision"] = m.ID, o.Type, o.ID, o.Revision
	fields["content_sha256"], fields["attempt"] = m.ContentSHA256, m.Attempt
	return action.Event{Type: eventType, AggregateType: "OutgoingMail", AggregateID: m.ID, AggregateVersion: m.RowVersion, Fields: fields}
}

// SendMail releases a mail for one sending by the worker (api.MailCommands). What leaves is exactly
// the content whose hash the release records, and nothing leaves twice by itself.
func (s Service) SendMail(ctx context.Context, cmd api.SendMail) (api.Receipt, error) {
	return s.personCommand(ctx, api.CommandSendMail, cmd.MailID, "", cmd, &sendMail{step: step{s: s, id: cmd.MailID, expected: cmd.ExpectedVersion}})
}

type sendMail struct {
	step
	refused error // read by Prepare
}

// Prepare checks the attachments as the person who sends: they see them now, and a formal document
// is in force now.
func (h *sendMail) Prepare(ctx context.Context) error {
	h.refused = nil
	c, err := h.s.contentOf(ctx, api.CommandSendMail, h.id)
	if err != nil || c == nil {
		return err // a mail that is not there is refused in Apply
	}
	_, h.refused, err = h.s.attachable(ctx, api.CommandSendMail, c.Object, attached(*c), false)
	return err
}

// contentOf returns the content of the mail id with its attachments, or nil when the actor of ctx does
// not see it.
func (s Service) contentOf(ctx context.Context, command, id string) (*outgoingmail.Content, error) {
	var c *outgoingmail.Content
	err := s.Ledger.Lookup(ctx, command, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		m, err := postgres.OutgoingMailByID(ctx, exec, scopeOf(ctx), id, false)
		if err != nil || m == nil || !d.Sees(m.OwnerActor, m.OwnerTeam) {
			return err
		}
		c = &m.Content
		return withAttachments(ctx, exec, m)
	})
	return c, err
}

// withAttachments reads what m carries into its content.
func withAttachments(ctx context.Context, exec bentopg.Executor, m *postgres.OutgoingMail) error {
	files, err := postgres.OutgoingAttachments(ctx, exec, scopeOf(ctx), m.ID)
	for _, f := range files {
		m.Content.Attachments = append(m.Content.Attachments, outgoingmail.Attachment{FileID: f.ID, SHA256: f.SHA256})
	}
	return err
}

func attached(c outgoingmail.Content) []string {
	ids := make([]string, len(c.Attachments))
	for i, a := range c.Attachments {
		ids[i] = a.FileID
	}
	return ids
}

func (h *sendMail) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.check(d, outgoingmail.Release); err != nil {
		return action.Outcome{}, err
	}
	m := h.m
	if _, err := sendingAccount(ctx, exec, m.Content.AccountRef); err != nil {
		return action.Outcome{}, err
	}
	if h.refused != nil {
		return action.Outcome{}, h.refused
	}
	sc, now := scopeOf(ctx), h.s.Clock.Now()
	m.Status, m.Attempt = outgoingmail.Released, m.Attempt+1
	if err := postgres.InsertMailAttempt(ctx, exec, sc, m.ID, postgres.MailAttempt{Attempt: m.Attempt, OperationID: string(interop.OperationIDFor(sc, "mail", m.ID, m.Attempt)),
		ContentSHA256: m.ContentSHA256, ReleasedBy: d.Actor.ID, ReleasedEpoch: d.Epoch, ReleasedAt: now}); err != nil {
		return action.Outcome{}, err
	}
	return h.store(ctx, exec)
}

// CancelMail cancels a mail that did not go out (api.MailCommands).
func (s Service) CancelMail(ctx context.Context, cmd api.CancelMail) (api.Receipt, error) {
	return s.personCommand(ctx, api.CommandCancelMail, cmd.MailID, cmd.Reason, cmd,
		&cancelMail{step: step{s: s, id: cmd.MailID, expected: cmd.ExpectedVersion}, reason: cmd.Reason})
}

type cancelMail struct {
	step
	reason string
}

func (h *cancelMail) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.check(d, outgoingmail.Cancel); err != nil {
		return action.Outcome{}, err
	}
	h.m.Status = outgoingmail.Cancelled
	h.m.Cancelled = postgres.MailCancellation{By: d.Actor.ID, Epoch: d.Epoch, At: h.s.Clock.Now(), Reason: h.reason}
	return h.store(ctx, exec)
}

// ReconcileMail settles a mail whose result is not known with what a person found out
// (api.MailCommands).
func (s Service) ReconcileMail(ctx context.Context, cmd api.ReconcileMail) (api.Receipt, error) {
	return s.personCommand(ctx, api.CommandReconcileMail, cmd.MailID, "", cmd,
		&reconcileMail{step: step{s: s, id: cmd.MailID, expected: cmd.ExpectedVersion}, cmd: cmd})
}

type reconcileMail struct {
	step
	cmd api.ReconcileMail
}

func (h *reconcileMail) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.check(d, outgoingmail.Reconcile); err != nil {
		return action.Outcome{}, err
	}
	m, sc := h.m, scopeOf(ctx)
	a, err := lastAttempt(ctx, exec, *m)
	if err != nil {
		return action.Outcome{}, err
	}
	if h.cmd.Outcome == api.MailNotDelivered {
		// What the server left behind says otherwise: it took the mail.
		reports, err := postgres.MailReports(ctx, exec, sc, "", m.ID)
		if err != nil {
			return action.Outcome{}, err
		}
		reason := ""
		switch {
		case a.Copy.UID != 0:
			reason = "A copy of the mail lies in " + a.Copy.Mailbox + ": the server took it"
		case len(reports) > 0:
			reason = "A delivery report about the mail came in: the server took it"
		}
		if reason != "" {
			return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/outcome", reason)
		}
	}
	a.ReconciledAs, a.Evidence, a.ReconciledBy, a.ReconEpoch, a.ReconciledAt = h.cmd.Outcome, h.cmd.Evidence, d.Actor.ID, d.Epoch, h.s.Clock.Now()
	if err = postgres.UpdateMailAttempt(ctx, exec, sc, m.ID, a); err != nil {
		return action.Outcome{}, err
	}
	if m.Status = outgoingmail.NotSent; h.cmd.Outcome == api.MailNotDelivered {
		return h.store(ctx, exec)
	}
	m.Status, m.SentAt = outgoingmail.Sent, a.StartedAt
	return h.store(ctx, exec, outgoingEvent(api.EventMailSent, *m, map[string]any{"reconciled": true}))
}

// lastAttempt returns the attempt a mail is at.
func lastAttempt(ctx context.Context, exec bentopg.Executor, m postgres.OutgoingMail) (postgres.MailAttempt, error) {
	all, err := postgres.MailAttempts(ctx, exec, scopeOf(ctx), m.ID)
	if err != nil {
		return postgres.MailAttempt{}, err
	}
	if len(all) == 0 || all[len(all)-1].Attempt != m.Attempt {
		return postgres.MailAttempt{}, fmt.Errorf("evd: mail %s is at attempt %d, which is not stored", m.ID, m.Attempt)
	}
	return all[len(all)-1], nil
}
