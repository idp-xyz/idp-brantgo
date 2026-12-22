package application

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/file"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/mailmessage"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/source"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// providerIMAP is the provider of the email_text sources the mail worker registers.
const providerIMAP = "imap"

// maxNumbers bounds the words of a message POL is asked about: a message names few documents.
const maxNumbers = 200

// OpenMailAccount makes the account known, or records what it is used for now (api.MailWorker).
func (s Service) OpenMailAccount(ctx context.Context, cmd api.OpenMailAccount) (api.Receipt, error) {
	if err := cmd.Validate(); err != nil {
		return api.Receipt{}, s.rejectEarly(ctx, api.CommandOpenMailAccount, cmd.AccountRef, err)
	}
	return s.workerCommand(ctx, api.CommandOpenMailAccount, action.NewID("open", s.Clock.Now()), cmd.AccountRef, "", cmd, &openMailAccount{s: s, cmd: cmd})
}

type openMailAccount struct {
	s     Service
	cmd   api.OpenMailAccount
	known *postgres.MailAccount
}

func (h *openMailAccount) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.known, err = postgres.LockMailAccount(ctx, exec, scopeOf(ctx), h.cmd.AccountRef)
	return err
}

func (h *openMailAccount) Apply(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) (action.Outcome, error) {
	a := postgres.MailAccount{Ref: h.cmd.AccountRef, Address: h.cmd.Address, Receives: h.cmd.Receives, Sends: h.cmd.Sends, RowVersion: 1}
	if k := h.known; k != nil {
		if !strings.EqualFold(k.Address, a.Address) {
			return action.Outcome{}, kernel.RejectAs(api.CodeBusinessKeyConflict, kernel.CategoryConflict, "/args/address",
				"The account is another mailbox's; give this one a label of its own")
		}
		if a.RowVersion = k.RowVersion; k.Receives != a.Receives || k.Sends != a.Sends {
			a.RowVersion++
		}
	}
	if h.known == nil || a.RowVersion != h.known.RowVersion {
		if err := postgres.SaveMailAccount(ctx, exec, scopeOf(ctx), a, h.s.Clock.Now()); err != nil {
			return action.Outcome{}, err
		}
	}
	return action.Outcome{ObjectID: a.Ref, RowVersion: a.RowVersion, Status: "open"}, nil
}

// MailPosition returns the greatest UID archived of a mailbox (api.MailWorker).
func (s Service) MailPosition(ctx context.Context, accountRef, mailbox string, uidValidity uint32) (uid uint32, err error) {
	err = s.Ledger.Lookup(ctx, api.CommandReceiveMail, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		uid, err = postgres.LastMailUID(ctx, exec, scopeOf(ctx), accountRef, mailbox, uidValidity)
		return err
	})
	return uid, err
}

// ReceiveMail archives and files a message once (api.MailWorker).
//
// The message is known by what it says (mail.Message.ContentSHA256) within its account: the same one
// under another UID — a server that numbered the mailbox anew, a copy in a second place — is recorded
// as another place of it and nothing else. Two workers with the same message meet in the lock of the
// account. Everything a message brings is stored in one transaction, so a worker that stops leaves
// either the whole archive or nothing, and the next fetch begins with the same message.
func (s Service) ReceiveMail(ctx context.Context, m api.ReceivedMail) (api.Receipt, error) {
	if err := m.Validate(); err != nil {
		return api.Receipt{}, s.rejectEarly(ctx, api.CommandReceiveMail, "", err)
	}
	place := postgres.MailLocation{AccountRef: m.AccountRef, Mailbox: m.Mailbox, UIDValidity: m.UIDValidity, UID: m.UID}
	key := mailKey("receive", m.AccountRef, m.Mailbox, strconv.FormatUint(uint64(m.UIDValidity), 10), strconv.FormatUint(uint64(m.UID), 10))
	return s.workerCommand(ctx, api.CommandReceiveMail, key, "", "", place, &receiveMail{s: s, in: m, place: place})
}

type receiveMail struct {
	s     Service
	in    api.ReceivedMail
	place postgres.MailLocation
	// read by Prepare
	msg     mail.Message
	parts   []arrivedPart
	senders []ptyapi.CustomerMatch
	named   map[string]mailmessage.Object
	// locked
	account *postgres.MailAccount
}

// arrivedPart is a part of a message as it will be archived; content is that of a business file.
type arrivedPart struct {
	postgres.MailPart
	content []byte
}

// Prepare reads the message, judges its parts, and asks PTY whose contact the sender is and POL which
// of our documents the message names.
func (h *receiveMail) Prepare(ctx context.Context) error {
	read := mail.Parse
	if h.in.HeaderOnly {
		read = mail.ParseHeader
	}
	h.msg = read(h.in.Raw, mail.DefaultLimits)
	h.parts = h.s.arrived(h.msg, h.in)
	addresses := make([]string, len(h.msg.From))
	for i, a := range h.msg.From {
		addresses[i] = a.Address
	}
	var err error
	if h.senders, err = h.s.Mail().Customers.FindCustomers(ctx, ptyapi.FindCustomers{Emails: addresses}); err != nil {
		return err
	}
	h.named, err = h.s.numbered(ctx, numbersOf(h.msg.Subject, h.msg.Text))
	return err
}

func numbersOf(subject, text string) []string {
	return mailmessage.Numbers(subject+"\n"+text, maxNumbers)
}

// namedIn returns the documents of named whose numbers stand in text, in their order there.
func namedIn(text string, named map[string]mailmessage.Object) []mailmessage.Object {
	var out []mailmessage.Object
	for _, n := range mailmessage.Numbers(text, maxNumbers) {
		if o, ok := named[n]; ok {
			out = append(out, o)
		}
	}
	return out
}

// arrived judges what of a message is archived as a source or a file, and says why the rest is not.
func (s Service) arrived(m mail.Message, in api.ReceivedMail) []arrivedPart {
	var parts []arrivedPart
	refuse := func(p postgres.MailPart, reason, detail string) {
		p.Reason, p.Detail = reason, detail
		parts = append(parts, arrivedPart{MailPart: p})
	}
	if in.HeaderOnly {
		refuse(postgres.MailPart{Kind: "message", Type: "message/rfc822", Size: in.Size}, mailmessage.ReasonSize,
			fmt.Sprintf("The message has %d bytes; at most %d are archived. Only its header was read", in.Size, api.MaxStoredMailBytes))
	}
	switch n := utf8.RuneCountInString(m.Text); {
	case m.Text == "":
	case n > api.MaxContentCharacters:
		refuse(postgres.MailPart{Kind: "body", Type: mail.TypeText, Size: int64(len(m.Text))}, mailmessage.ReasonSize,
			fmt.Sprintf("The text has %d characters; at most %d are archived as a source", n, api.MaxContentCharacters))
	default:
		parts = append(parts, arrivedPart{MailPart: postgres.MailPart{Kind: "body", Type: mail.TypeText, Size: int64(len(m.Text))}})
	}
	for i, p := range m.Parts {
		a := mailmessage.Attachment{Name: p.Name, DeclaredType: p.DeclaredType, Type: p.Type, Encrypted: p.Encrypted || s.encrypted(p), Content: p.Content}
		row := postgres.MailPart{Kind: "attachment", Path: p.Path, Name: p.Name, DeclaredType: p.DeclaredType, Type: p.Type, Size: int64(len(p.Content))}
		name, mimeType, refused := a.AsFile(i+1, api.MaxFileBytes)
		if refused == nil {
			if _, _, err := file.Check(name, mimeType, p.Content, api.MaxFileBytes); err != nil {
				refused = &mailmessage.Refusal{Reason: mailmessage.ReasonType, Detail: err.Error()}
			}
		}
		if refused != nil {
			refuse(row, refused.Reason, refused.Detail)
			continue
		}
		row.Name, row.Type = name, mimeType
		parts = append(parts, arrivedPart{MailPart: row, content: p.Content})
	}
	for _, r := range m.Refused {
		kind := "attachment"
		switch {
		case r.Path == "":
			kind = "message"
		case r.Reason == mail.ReasonCharset:
			kind = "body"
		}
		refuse(postgres.MailPart{Kind: kind, Path: r.Path, Name: r.Name, DeclaredType: r.Type, Type: r.Type, Size: r.Size}, r.Reason, r.Detail)
	}
	return parts
}

// encrypted reports whether a PDF cannot be read without its password: the reader of business files
// says so.
func (s Service) encrypted(p mail.Part) bool {
	if p.Type != mail.TypePDF || s.Extractor == nil {
		return false
	}
	_, err := s.Extractor.Extract(api.MimePDF, p.Content)
	rej, ok := kernel.AsRejection(err)
	return ok && len(rej.Fields) > 0 && strings.HasPrefix(rej.Fields[0].Reason, "limit=encrypted")
}

func (h *receiveMail) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.account, err = postgres.LockMailAccount(ctx, exec, scopeOf(ctx), h.in.AccountRef)
	return err
}

func (h *receiveMail) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, now := scopeOf(ctx), h.s.Clock.Now()
	if h.account == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/account_ref", "")
	}
	known, err := postgres.MailMessageByContent(ctx, exec, sc, h.in.AccountRef, h.msg.ContentSHA256)
	if err != nil {
		return action.Outcome{}, err
	}
	if known != nil {
		return action.Outcome{ObjectID: known.ID, RowVersion: known.Filing.Version, Status: known.Filing.Status},
			postgres.InsertMailLocation(ctx, exec, sc, h.place, known.ID, now)
	}
	ids := slices.Concat(h.msg.References, h.msg.InReplyTo)
	report := h.msg.Report
	if report != nil {
		ids = []string{report.MessageID}
	}
	answers, err := postgres.OutgoingMailByHeader(ctx, exec, sc, ids, report != nil)
	if err != nil {
		return action.Outcome{}, err
	}
	m := h.message(answers, d, now)
	if err = postgres.InsertMailMessage(ctx, exec, sc, m); err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.InsertMailLocation(ctx, exec, sc, h.place, m.ID, now); err != nil {
		return action.Outcome{}, err
	}
	if !h.in.HeaderOnly && len(h.in.Raw) > 0 {
		if err = postgres.InsertRawMail(ctx, exec, sc, m.ID, file.Hash(h.in.Raw), h.in.Raw); err != nil {
			return action.Outcome{}, err
		}
	}
	events, err := h.archive(ctx, exec, d, m, now)
	if err != nil {
		return action.Outcome{}, err
	}
	if report != nil && answers != nil {
		returned, err := h.report(ctx, exec, m, answers, now)
		if err != nil {
			return action.Outcome{}, err
		}
		events = append(events, returned...)
	}
	fields := map[string]any{"message_id": m.ID, "account_ref": m.AccountRef, "content_sha256": m.ContentSHA256, "answers_mail_id": m.AnswersMailID,
		"delivery_report": report != nil && answers != nil}
	return action.Outcome{ObjectID: m.ID, RowVersion: 1, Status: m.Filing.Status, Events: append(events, messageEvent(api.EventMailReceived, m, fields))}, nil
}

// messageEvent is an event of a received message with what it is filed as, without what it says.
func messageEvent(eventType string, m postgres.MailMessage, fields map[string]any) action.Event {
	f := m.Filing
	fields["status"], fields["customer_id"] = f.Status, f.CustomerID
	if f.Object != nil {
		fields["object_type"], fields["object_id"], fields["object_revision"] = f.Object.Type, f.Object.ID, f.Object.Revision
	}
	return action.Event{Type: eventType, AggregateType: "MailMessage", AggregateID: m.ID, AggregateVersion: f.Version, Fields: fields}
}

// message is the message as it is stored, with the filing and the owner it gets: the owner of the
// customer it is filed to, the owner of the mail it reports on, or the worker's actor and team.
func (h *receiveMail) message(answers *postgres.OutgoingMail, d authorization.Decision, now time.Time) postgres.MailMessage {
	m := postgres.MailMessage{ID: action.NewID("mail", now), AccountRef: h.in.AccountRef, ContentSHA256: h.msg.ContentSHA256, HeaderID: h.msg.MessageID,
		Size: h.in.Size, ReceivedAt: kernel.Instant(h.in.ReceivedAt), InReplyTo: h.msg.InReplyTo, References: h.msg.References, From: h.msg.From, To: h.msg.To,
		Cc: h.msg.Cc, Subject: h.msg.Subject, FromHTML: h.msg.FromHTML, TextNote: h.msg.TextNote, Authentication: h.msg.Authentication, ArchivedAt: now,
		OwnerActor: d.Actor.ID, OwnerTeam: d.Team}
	if !h.msg.Date.IsZero() {
		m.StatedAt = kernel.Instant(h.msg.Date)
	}
	arrival := mailmessage.Arrival{InSubject: namedIn(h.msg.Subject, h.named), InBody: namedIn(h.msg.Text, h.named)}
	for _, c := range h.senders {
		arrival.Senders = append(arrival.Senders, mailmessage.Contact{CustomerID: c.PartyID, ContactID: c.ContactID})
	}
	if answers != nil {
		o := answers.Content.Object
		m.AnswersMailID, arrival.Answers, arrival.Report = answers.ID, &mailmessage.Object{Type: o.Type, ID: o.ID, Revision: o.Revision}, h.msg.Report != nil
	}
	m.Filing = postgres.MailFiling{Filing: mailmessage.First(arrival), Version: 1, By: d.Actor, Epoch: d.Epoch, At: now}
	switch m.Filing.Basis {
	case mailmessage.BasisReport:
		m.OwnerActor, m.OwnerTeam = answers.OwnerActor, answers.OwnerTeam
	case mailmessage.BasisSender:
		m.OwnerActor, m.OwnerTeam = h.senders[0].OwnerActorID, h.senders[0].OwnerTeamID // every one is of this customer
	}
	return m
}

// archive registers the text of m as a source and its attachments as files, and records its parts.
func (h *receiveMail) archive(ctx context.Context, exec bentopg.Executor, d authorization.Decision, m postgres.MailMessage, now time.Time) ([]action.Event, error) {
	sc := scopeOf(ctx)
	var events []action.Event
	var rows []postgres.MailPart
	for _, p := range h.parts {
		row := p.MailPart
		switch {
		case row.Reason != "":
		case row.Kind == "body":
			out, err := h.registerText(ctx, exec, d, m)
			if rej, ok := kernel.AsRejection(err); ok && rej.Code == api.CodeSourceIdentityConflict {
				row.Reason, row.Detail = mailmessage.ReasonConflict, "The text of another message with this Message-ID is archived"
				break
			}
			if err != nil {
				return nil, err
			}
			row.SourceID, row.Registered = out.ObjectID, len(out.Events) > 0
			events = append(events, out.Events...)
		default:
			f := postgres.File{ID: action.NewID("file", now), Name: row.Name, MimeType: row.Type, Content: p.content, SHA256: file.Hash(p.content),
				OwnerActor: d.Actor.ID, OwnerTeam: d.Team, RegisteredAt: now}
			if err := postgres.InsertFile(ctx, exec, sc, f); err != nil {
				return nil, err
			}
			row.FileID, row.Registered = f.ID, true
			events = append(events, fileRegistered(f))
		}
		rows = append(rows, row)
	}
	return events, postgres.InsertMailParts(ctx, exec, sc, m.ID, rows)
}

// registerText registers the text of m as the email_text source of its Message-ID, as a person
// registers one (register.store): the same message is one source, and another text under its
// Message-ID is refused.
func (h *receiveMail) registerText(ctx context.Context, exec bentopg.Executor, d authorization.Decision, m postgres.MailMessage) (action.Outcome, error) {
	ch := source.Channel{Provider: providerIMAP, AccountRef: m.AccountRef, ExternalMessageID: m.HeaderID, AuthorClaim: "not stated"}
	if n := utf8.RuneCountInString(m.HeaderID); n == 0 || n > 200 {
		ch.ExternalMessageID = "sha256:" + m.ContentSHA256
	}
	if from := m.Sender(); from.Address != "" {
		ch.AuthorClaim = from.Address
		if named := from.Name + " <" + from.Address + ">"; from.Name != "" && utf8.RuneCountInString(named) <= 200 {
			ch.AuthorClaim = named
		}
		ch.AuthorClaim = string([]rune(ch.AuthorClaim)[:min(200, utf8.RuneCountInString(ch.AuthorClaim))])
	}
	known, err := postgres.OriginByChannel(ctx, exec, scopeOf(ctx), ch)
	if err != nil {
		return action.Outcome{}, err
	}
	r := &register{clock: h.s.Clock, reg: source.Registration{OriginID: action.NewID("source", h.s.Clock.Now()), Kind: source.EmailText, Channel: ch, Text: h.msg.Text}}
	return r.store(ctx, exec, d, nil, known)
}

// report records what the message m reports on the mail sent, and the event of a mail that did not
// reach a recipient.
func (h *receiveMail) report(ctx context.Context, exec bentopg.Executor, m postgres.MailMessage, sent *postgres.OutgoingMail, now time.Time) ([]action.Event, error) {
	var rows []api.MailReport
	failed := false
	for _, r := range h.msg.Report.Recipients {
		if all := slices.Concat(sent.Content.To, sent.Content.Cc); r.Recipient == "" && len(all) == 1 {
			r.Recipient = all[0]
		}
		failed = failed || r.Action == mail.ActionFailed
		rows = append(rows, api.MailReport{MailID: sent.ID, Recipient: r.Recipient, Action: r.Action, StatusCode: r.Status, Detail: r.Text, ReportedAt: m.ReceivedAt})
	}
	if err := postgres.InsertMailReports(ctx, exec, scopeOf(ctx), m.ID, rows); err != nil {
		return nil, err
	}
	if failed && sent.ReturnedAt.IsZero() {
		sent.ReturnedAt = m.ReceivedAt
	}
	sent.RowVersion, sent.UpdatedAt = sent.RowVersion+1, now
	if err := postgres.UpdateOutgoingMail(ctx, exec, scopeOf(ctx), *sent); err != nil || !failed {
		return nil, err
	}
	return []action.Event{outgoingEvent(api.EventMailReturned, *sent, map[string]any{"message_id": m.ID})}, nil
}
