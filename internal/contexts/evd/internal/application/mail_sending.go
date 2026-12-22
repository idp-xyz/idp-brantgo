package application

import (
	"context"
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/outgoingmail"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What the worker does with a released mail (api.MailWorker). A release is one operation with its own
// ID, and each of its two steps is a command keyed by that ID:
//
//	mail.begin_sending   released → sending, committed before anything leaves. Of two workers with the
//	                     same release one commits it; the other gets the stored result and sends nothing.
//	                     A worker whose answer from the database was lost sends nothing either.
//	mail.settle_sending  the result. A worker that stops in between leaves the mail in sending, where it
//	                     is found by its age and settled unknown: nobody knows whether it left.
//
// Nothing puts a mail back into released but a person's mail.send.

// BeginSending begins the sending of the account's first released mail (api.MailWorker).
func (s Service) BeginSending(ctx context.Context, accountRef string) (*api.MailToSend, error) {
	open, err := s.openMails(ctx, api.CommandBeginSending, accountRef, outgoingmail.Released)
	if err != nil {
		return nil, err
	}
	for _, o := range open {
		h := &beginSending{s: s, open: o}
		op := o.Last.OperationID
		r, err := s.workerCommand(ctx, api.CommandBeginSending, mailKey("begin", op), o.MailID, "", op, h)
		if _, refused := kernel.AsRejection(err); refused && h.moved {
			continue // cancelled since it was read, or another worker's
		}
		if err != nil {
			return nil, err
		}
		if !r.Replayed && r.Status == outgoingmail.Sending {
			return h.send, nil
		}
	}
	return nil, nil
}

func (s Service) openMails(ctx context.Context, command, accountRef, status string) (open []postgres.OpenMail, err error) {
	err = s.Ledger.Lookup(ctx, command, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		open, err = postgres.OpenMails(ctx, exec, scopeOf(ctx), accountRef, status)
		return err
	})
	return open, err
}

type beginSending struct {
	s    Service
	open postgres.OpenMail
	// read by Prepare
	files   []postgres.File
	refused error
	// set by Apply
	m     *postgres.OutgoingMail
	moved bool // the mail is not in this release any more
	send  *api.MailToSend
}

// Prepare checks once more, as the worker, that the attached documents are in force: a quotation may
// have been withdrawn since the person released the mail.
func (h *beginSending) Prepare(ctx context.Context) error {
	c, err := h.s.contentOf(ctx, api.CommandBeginSending, h.open.MailID)
	if err != nil {
		return err
	}
	if c == nil {
		return errors.New("evd: the mail worker's actor does not see mail " + h.open.MailID + ": it needs the data scope of the company")
	}
	h.files, h.refused, err = h.s.attachable(ctx, api.CommandBeginSending, c.Object, attached(*c), true)
	return err
}

func (h *beginSending) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.moved, h.send = false, nil
	h.m, err = postgres.OutgoingMailByID(ctx, exec, scopeOf(ctx), h.open.MailID, true)
	return err
}

func (h *beginSending) Apply(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) (action.Outcome, error) {
	m, sc, now := h.m, scopeOf(ctx), h.s.Clock.Now()
	if m.Status != outgoingmail.Released || m.Attempt != h.open.Last.Attempt {
		h.moved = true
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/mail_id", "The mail is not in this release any more")
	}
	if err := withAttachments(ctx, exec, m); err != nil {
		return action.Outcome{}, err
	}
	a := h.open.Last
	switch rej, refused := kernel.AsRejection(h.refused); {
	case refused:
		a.Detail = rej.Code
		if len(rej.Fields) > 0 && rej.Fields[0].Reason != "" {
			a.Detail += ": " + rej.Fields[0].Reason
		}
	case m.Content.Hash() != a.ContentSHA256:
		a.Detail = "The stored content is not the one that was released"
	}
	if a.Detail != "" {
		a.Stage, a.Outcome, a.SettledAt, m.Status = "check", outgoingmail.NotSent, now, outgoingmail.NotSent
	} else {
		a.StartedAt, m.Status = now, outgoingmail.Sending
		h.send = &api.MailToSend{MailID: m.ID, OperationID: a.OperationID, From: m.Content.From, Recipients: slices.Concat(m.Content.To, m.Content.Cc),
			Raw: compose(*m, h.files, now), Deadline: now.Add(api.SendingTimeout)}
	}
	if err := postgres.UpdateMailAttempt(ctx, exec, sc, m.ID, a); err != nil {
		return action.Outcome{}, err
	}
	m.RowVersion, m.UpdatedAt = m.RowVersion+1, now
	return action.Outcome{ObjectID: m.ID, RowVersion: m.RowVersion, Status: m.Status}, postgres.UpdateOutgoingMail(ctx, exec, sc, *m)
}

// compose writes m as the message that leaves, dated when its sending began.
func compose(m postgres.OutgoingMail, files []postgres.File, at time.Time) []byte {
	addresses := func(l []string) []mail.Address {
		out := make([]mail.Address, len(l))
		for i, a := range l {
			out[i] = mail.Address{Address: a}
		}
		return out
	}
	c := m.Content
	o := mail.Outgoing{MessageID: m.HeaderID, Date: at, From: mail.Address{Address: c.From}, To: addresses(c.To), Cc: addresses(c.Cc), Subject: c.Subject, Text: c.Body}
	for _, f := range files {
		o.Attachments = append(o.Attachments, mail.Attachment{Name: f.Name, Type: f.MimeType, Content: f.Content})
	}
	return mail.Compose(o)
}

// SettleSending records what became of a sending (api.MailWorker).
func (s Service) SettleSending(ctx context.Context, r api.SendingResult) (api.Receipt, error) {
	r.Detail = string([]rune(r.Detail)[:min(500, utf8.RuneCountInString(r.Detail))])
	if r.ReplyCode < 200 || r.ReplyCode > 599 {
		r.ReplyCode = 0 // no reply code of SMTP
	}
	// The key and the hash name the operation and its outcome only: a repeated result is the same one
	// whatever words come with it.
	return s.workerCommand(ctx, api.CommandSettleSending, mailKey("settle", r.OperationID, r.Outcome), r.MailID, "", []string{r.OperationID, r.Outcome},
		&settleSending{s: s, r: r})
}

type settleSending struct {
	s Service
	r api.SendingResult
	m *postgres.OutgoingMail
}

func (h *settleSending) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.m, err = postgres.OutgoingMailByID(ctx, exec, scopeOf(ctx), h.r.MailID, true)
	return err
}

func (h *settleSending) Apply(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) (action.Outcome, error) {
	m, sc, now := h.m, scopeOf(ctx), h.s.Clock.Now()
	if m == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/mail_id", "")
	}
	a, err := lastAttempt(ctx, exec, *m)
	if err != nil {
		return action.Outcome{}, err
	}
	if a.OperationID != h.r.OperationID || !outgoingmail.Settles(m.Status, h.r.Outcome) {
		return action.Outcome{ObjectID: m.ID, RowVersion: m.RowVersion, Status: m.Status}, nil // settled before
	}
	a.Outcome, a.SettledAt, a.Stage, a.ReplyCode, a.StatusCode, a.Detail, a.Recipient = h.r.Outcome, now, h.r.Stage, h.r.ReplyCode, h.r.StatusCode, h.r.Detail, h.r.Recipient
	if err = postgres.UpdateMailAttempt(ctx, exec, sc, m.ID, a); err != nil {
		return action.Outcome{}, err
	}
	m.Status, m.RowVersion, m.UpdatedAt = h.r.Outcome, m.RowVersion+1, now
	out := action.Outcome{ObjectID: m.ID, RowVersion: m.RowVersion, Status: m.Status}
	if m.Status == outgoingmail.Sent {
		m.SentAt = now
		out.Events = []action.Event{outgoingEvent(api.EventMailSent, *m, map[string]any{"reconciled": false})}
	}
	return out, postgres.UpdateOutgoingMail(ctx, exec, sc, *m)
}

// SettleStaleSendings settles as unknown what a worker that stopped left in sending (api.MailWorker).
func (s Service) SettleStaleSendings(ctx context.Context, accountRef string) (int, error) {
	open, err := s.openMails(ctx, api.CommandSettleSending, accountRef, outgoingmail.Sending)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range open {
		if s.Clock.Now().Sub(o.Last.StartedAt) < api.StaleSending {
			continue
		}
		if _, err = s.SettleSending(ctx, api.SendingResult{MailID: o.MailID, OperationID: o.Last.OperationID, Outcome: api.MailUnknown, Stage: mail.StageEnd,
			Detail: "The worker stopped while it was sending the mail"}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// UnknownMails returns the mails whose copy is still looked for (api.MailWorker).
func (s Service) UnknownMails(ctx context.Context, accountRef string) ([]api.UnknownMail, error) {
	open, err := s.openMails(ctx, api.CommandRecordMailCopy, accountRef, outgoingmail.Unknown)
	var out []api.UnknownMail
	for _, o := range open {
		if o.Last.Copy.UID == 0 && s.Clock.Now().Sub(o.Last.SettledAt) < api.CopySearch {
			out = append(out, api.UnknownMail{MailID: o.MailID, OperationID: o.Last.OperationID, HeaderID: o.HeaderID})
		}
	}
	return out, err
}

// RecordMailCopy records the copy of a mail of unknown result (api.MailWorker): evidence for the
// person who reconciles it, no result.
func (s Service) RecordMailCopy(ctx context.Context, c api.FoundMailCopy) (api.Receipt, error) {
	return s.workerCommand(ctx, api.CommandRecordMailCopy, mailKey("copy", c.OperationID), c.MailID, "", c.OperationID, &recordCopy{s: s, c: c})
}

type recordCopy struct {
	s Service
	c api.FoundMailCopy
	m *postgres.OutgoingMail
}

func (h *recordCopy) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.m, err = postgres.OutgoingMailByID(ctx, exec, scopeOf(ctx), h.c.MailID, true)
	return err
}

func (h *recordCopy) Apply(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) (action.Outcome, error) {
	m, sc, now := h.m, scopeOf(ctx), h.s.Clock.Now()
	if m == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/mail_id", "")
	}
	a, err := lastAttempt(ctx, exec, *m)
	if err != nil {
		return action.Outcome{}, err
	}
	if m.Status != outgoingmail.Unknown || a.OperationID != h.c.OperationID || a.Copy.UID != 0 {
		return action.Outcome{ObjectID: m.ID, RowVersion: m.RowVersion, Status: m.Status}, nil // reconciled since it was looked for
	}
	a.Copy = api.MailCopy{Mailbox: h.c.Mailbox, UID: int64(h.c.UID), FoundAt: now}
	if err = postgres.UpdateMailAttempt(ctx, exec, sc, m.ID, a); err != nil {
		return action.Outcome{}, err
	}
	m.RowVersion, m.UpdatedAt = m.RowVersion+1, now
	return action.Outcome{ObjectID: m.ID, RowVersion: m.RowVersion, Status: m.Status}, postgres.UpdateOutgoingMail(ctx, exec, sc, *m)
}
