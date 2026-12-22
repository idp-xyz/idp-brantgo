package application

import (
	"context"
	"strings"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/file"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/mailmessage"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/outgoingmail"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func mailObject(o *mailmessage.Object) *api.MailObject {
	if o == nil {
		return nil
	}
	x := api.MailObject(*o)
	return &x
}

func mailAddresses(l []mail.Address) []api.MailAddress {
	out := make([]api.MailAddress, len(l))
	for i, a := range l {
		out[i] = api.MailAddress{Name: a.Name, Address: a.Address}
	}
	return out
}

func messageSummary(m postgres.MailMessage) api.MailMessageSummary {
	from := m.Sender()
	return api.MailMessageSummary{MessageID: m.ID, AccountRef: m.AccountRef, Status: m.Filing.Status, CustomerID: m.Filing.CustomerID, Object: mailObject(m.Filing.Object),
		Sender: api.MailAddress{Name: from.Name, Address: from.Address}, Subject: m.Subject, StatedAt: m.StatedAt, ReceivedAt: m.ReceivedAt, Archived: m.Archived,
		Refused: m.Refused, Report: m.Reported, AnswersMailID: m.AnswersMailID, RowVersion: m.Filing.Version, OwnerActorID: m.OwnerActor}
}

// ListMailMessages returns a page of the messages the caller sees (api.MailQueries).
func (s Service) ListMailMessages(ctx context.Context, q api.MailMessageQuery) (api.MailMessagePage, error) {
	if err := q.Validate(); err != nil {
		return api.MailMessagePage{}, s.rejectEarly(ctx, CommandListMessages, "", err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.MailMessageFilter{Status: q.Status, CustomerID: q.CustomerID, ObjectType: q.ObjectType, ObjectID: q.ObjectID, Sender: strings.ToLower(q.Sender), Search: q.Search}
	f.From, f.Until = q.Period()
	out := api.MailMessagePage{Messages: []api.MailMessageSummary{}}
	err := s.Ledger.Read(ctx, CommandListMessages, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListMailMessages(ctx, exec, scopeOf(ctx), f, listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].ReceivedAt, ID: rows[size-1].ID}.String()
		}
		for _, m := range rows {
			out.Messages = append(out.Messages, messageSummary(m))
		}
		return err
	})
	return out, err
}

// GetMailMessage returns a message with its text, parts, reports and filings (api.MailQueries). What
// an unfiled one could be filed to is looked up afterwards, as the reader.
func (s Service) GetMailMessage(ctx context.Context, id string) (api.MailMessageView, error) {
	var v api.MailMessageView
	var m *postgres.MailMessage
	err := s.Ledger.Read(ctx, CommandGetMessage, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (err error) {
		sc := scopeOf(ctx)
		if m, err = postgres.MailMessageByID(ctx, exec, sc, id, false); err != nil {
			return err
		}
		if m == nil || !d.Sees(m.OwnerActor, m.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.MailMessageView{MailMessageSummary: messageSummary(*m), HeaderID: m.HeaderID, InReplyTo: m.InReplyTo, References: m.References, From: mailAddresses(m.From),
			To: mailAddresses(m.To), Cc: mailAddresses(m.Cc), FromHTML: m.FromHTML, TextNote: m.TextNote, SizeBytes: m.Size, ContentSHA256: m.ContentSHA256, ArchivedAt: m.ArchivedAt}
		if a := m.Authentication; a != nil {
			v.Authentication = &api.MailAuthentication{StatedBy: a.StatedBy, SPF: a.SPF, DKIM: a.DKIM, DMARC: a.DMARC}
		}
		if v.Text, err = postgres.MailText(ctx, exec, sc, id); err != nil {
			return err
		}
		if v.RawSHA256, _, err = postgres.RawMail(ctx, exec, sc, id, false); err != nil {
			return err
		}
		parts, err := postgres.MailParts(ctx, exec, sc, id)
		if err != nil {
			return err
		}
		v.Parts = []api.MailPart{}
		for _, p := range parts {
			outcome := "archived"
			if p.Reason != "" {
				outcome = "refused"
			}
			v.Parts = append(v.Parts, api.MailPart{Kind: p.Kind, Path: p.Path, Name: p.Name, DeclaredType: p.DeclaredType, Type: p.Type, SizeBytes: p.Size, Outcome: outcome,
				Reason: p.Reason, Detail: p.Detail, SourceID: p.SourceID, FileID: p.FileID})
		}
		if v.Reports, err = postgres.MailReports(ctx, exec, sc, id, ""); err != nil {
			return err
		}
		filings, err := postgres.MailFilings(ctx, exec, sc, id)
		for _, f := range filings {
			v.Filings = append(v.Filings, api.MailFiling{Version: f.Version, Status: f.Status, Basis: f.Basis, CustomerID: f.CustomerID, ContactID: f.ContactID,
				Object: mailObject(f.Object), Reason: f.Reason, FiledBy: f.By, FiledAt: f.At, AuthorityEpoch: f.Epoch})
		}
		return err
	})
	if err == nil && v.Status == api.MailUnfiled && s.Mail != nil {
		v.Suggestion, err = s.suggest(ctx, *m, v.Text)
	}
	return v, err
}

// suggest looks up, as the reader, whose contacts the authors of m are and which documents it answers
// or names.
func (s Service) suggest(ctx context.Context, m postgres.MailMessage, text string) (*api.MailSuggestion, error) {
	out := &api.MailSuggestion{Customers: []api.MailContact{}, Objects: []api.MailObject{}}
	addresses := make([]string, len(m.From))
	for i, a := range m.From {
		addresses[i] = a.Address
	}
	found, err := s.Mail().Customers.FindCustomers(ctx, ptyapi.FindCustomers{Emails: addresses})
	if err != nil {
		return nil, err
	}
	for _, c := range found {
		out.Customers = append(out.Customers, api.MailContact{CustomerID: c.PartyID, ContactID: c.ContactID})
	}
	if m.AnswersMailID != "" {
		answered, err := s.objectOf(ctx, m.AnswersMailID)
		if err != nil {
			return nil, err
		}
		out.Objects = append(out.Objects, answered)
	}
	named, err := s.numbered(ctx, numbersOf(m.Subject, text))
	if err != nil {
		return nil, err
	}
	for _, o := range namedIn(m.Subject+"\n"+text, named) {
		out.Objects = append(out.Objects, api.MailObject(o))
	}
	return out, nil
}

// objectOf returns what a mail of ours is about.
func (s Service) objectOf(ctx context.Context, mailID string) (o api.MailObject, err error) {
	err = s.Ledger.Lookup(ctx, CommandGetMessage, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		m, err := postgres.OutgoingMailByID(ctx, exec, scopeOf(ctx), mailID, false)
		if err == nil && m != nil {
			o = api.MailObject{Type: m.Content.Object.Type, ID: m.Content.Object.ID, Revision: m.Content.Object.Revision}
		}
		return err
	})
	return o, err
}

// GetRawMail returns a message as the server gave it (api.MailQueries).
func (s Service) GetRawMail(ctx context.Context, id string) (api.RawMail, error) {
	v := api.RawMail{MessageID: id}
	err := s.Ledger.Read(ctx, CommandGetRawMail, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		m, err := postgres.MailMessageByID(ctx, exec, scopeOf(ctx), id, false)
		if err == nil && m != nil && d.Sees(m.OwnerActor, m.OwnerTeam) {
			v.SHA256, v.Content, err = postgres.RawMail(ctx, exec, scopeOf(ctx), id, true)
		}
		if err == nil && v.SHA256 == "" {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		return err
	})
	return v, err
}

func outgoingSummary(m postgres.OutgoingMail) api.OutgoingMailSummary {
	c := m.Content
	return api.OutgoingMailSummary{MailID: m.ID, AccountRef: c.AccountRef, Status: m.Status, Object: api.MailObjectRef(c.Object), To: c.To, Cc: c.Cc, Subject: c.Subject,
		SentAt: m.SentAt, ReturnedAt: m.ReturnedAt, RowVersion: m.RowVersion, OwnerActorID: m.OwnerActor, PreparedAt: m.PreparedAt, UpdatedAt: m.UpdatedAt}
}

// ListOutgoingMails returns a page of the mails the caller sees (api.MailQueries).
func (s Service) ListOutgoingMails(ctx context.Context, q api.OutgoingMailQuery) (api.OutgoingMailPage, error) {
	if err := q.Validate(); err != nil {
		return api.OutgoingMailPage{}, s.rejectEarly(ctx, CommandListOutgoing, "", err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	out := api.OutgoingMailPage{Mails: []api.OutgoingMailSummary{}}
	err := s.Ledger.Read(ctx, CommandListOutgoing, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListOutgoingMails(ctx, exec, scopeOf(ctx), postgres.OutgoingMailFilter{Status: q.Status, ObjectType: q.ObjectType, ObjectID: q.ObjectID,
			Recipient: strings.ToLower(q.Recipient), Search: q.Search},
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
		}
		for _, m := range rows {
			out.Mails = append(out.Mails, outgoingSummary(m))
		}
		return err
	})
	return out, err
}

// GetOutgoingMail returns a mail with its attempts and what was reported of it (api.MailQueries).
func (s Service) GetOutgoingMail(ctx context.Context, id string) (api.OutgoingMailView, error) {
	var v api.OutgoingMailView
	err := s.Ledger.Read(ctx, CommandGetOutgoing, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scopeOf(ctx)
		m, err := postgres.OutgoingMailByID(ctx, exec, sc, id, false)
		if err != nil {
			return err
		}
		if m == nil || !d.Sees(m.OwnerActor, m.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.OutgoingMailView{OutgoingMailSummary: outgoingSummary(*m), From: m.Content.From, Body: m.Content.Body, ContentSHA256: m.ContentSHA256, HeaderID: m.HeaderID,
			PreparedBy: person(m.PreparedBy), AuthorityEpoch: m.PreparedEpoch, Attachments: []api.OutgoingAttachment{}, Attempts: []api.MailAttempt{}}
		if c := m.Cancelled; c.By != "" {
			v.Cancellation = &api.MailCancellation{By: person(c.By), At: c.At, Reason: c.Reason, AuthorityEpoch: c.Epoch}
		}
		files, err := postgres.OutgoingAttachments(ctx, exec, sc, id)
		if err != nil {
			return err
		}
		for _, f := range files {
			v.Attachments = append(v.Attachments, api.OutgoingAttachment{FileID: f.ID, FileName: f.Name, MimeType: f.MimeType, SHA256: f.SHA256, SizeBytes: int64(f.Size)})
		}
		attempts, err := postgres.MailAttempts(ctx, exec, sc, id)
		if err != nil {
			return err
		}
		for _, a := range attempts {
			v.Attempts = append(v.Attempts, attemptView(a))
		}
		v.Reports, err = postgres.MailReports(ctx, exec, sc, "", id)
		return err
	})
	return v, err
}

func person(id string) kernel.ActorRef { return kernel.ActorRef{Kind: kernel.ActorHuman, ID: id} }

func attemptView(a postgres.MailAttempt) api.MailAttempt {
	v := api.MailAttempt{Attempt: a.Attempt, OperationID: a.OperationID, ContentSHA256: a.ContentSHA256, ReleasedBy: person(a.ReleasedBy), ReleasedAt: a.ReleasedAt,
		AuthorityEpoch: a.ReleasedEpoch, StartedAt: a.StartedAt, Outcome: a.Outcome, SettledAt: a.SettledAt, Stage: a.Stage, ReplyCode: a.ReplyCode, StatusCode: a.StatusCode,
		Detail: a.Detail, Recipient: a.Recipient}
	if a.Copy.UID != 0 {
		v.Copy = &a.Copy
	}
	if a.ReconciledAs != "" {
		v.Reconciliation = &api.MailReconciliation{Outcome: a.ReconciledAs, Evidence: a.Evidence, By: person(a.ReconciledBy), At: a.ReconciledAt, AuthorityEpoch: a.ReconEpoch}
	}
	return v
}

// ListMailAccounts returns the company's mail accounts (api.MailQueries).
func (s Service) ListMailAccounts(ctx context.Context) (api.MailAccounts, error) {
	out := api.MailAccounts{Accounts: []api.MailAccount{}}
	err := s.Ledger.Read(ctx, CommandListAccounts, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		rows, err := postgres.MailAccounts(ctx, exec, scopeOf(ctx), "")
		for _, a := range rows {
			out.Accounts = append(out.Accounts, api.MailAccount{AccountRef: a.Ref, Address: a.Address, Receives: a.Receives, Sends: a.Sends, OpenedAt: a.OpenedAt})
		}
		return err
	})
	return out, err
}

// ListMailDocuments returns the formal documents of an object as a mail about it can carry them
// (api.MailQueries). Whether each is in force is asked as the reader, as mail.prepare asks it.
func (s Service) ListMailDocuments(ctx context.Context, object api.MailObjectRef) (api.MailDocuments, error) {
	if err := object.Validate(); err != nil {
		return api.MailDocuments{}, s.rejectEarly(ctx, CommandListDocuments, "", err)
	}
	if s.Mail == nil {
		return api.MailDocuments{}, s.rejectEarly(ctx, CommandListDocuments, object.ID, errNoMail)
	}
	o := outgoingmail.Object(object)
	if err := s.checkObject(ctx, o); err != nil {
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeReferenceInvalid {
			err = kernel.Reject(kernel.CodeNotFound, "/object_id", "")
		}
		return api.MailDocuments{}, s.rejectEarly(ctx, CommandListDocuments, object.ID, err)
	}
	out := api.MailDocuments{Object: object, Documents: []api.MailDocument{}}
	var documents []document
	err := s.Ledger.Read(ctx, CommandListDocuments, object.ID, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		add := func(fileID string, x *document) error { // the caller sees the object, and its documents with it
			f, err := postgres.LoadFile(ctx, exec, scopeOf(ctx), fileID, false)
			if err != nil {
				return err
			}
			documents = append(documents, *x)
			out.Documents = append(out.Documents, api.MailDocument{FileID: f.ID, Kind: x.kind, Number: x.number, Version: x.version, Language: x.language, FileName: f.Name,
				MimeType: f.MimeType, SizeBytes: int64(f.Size)})
			return nil
		}
		if o.Type == api.MailShipmentDocumentSet {
			rows, err := postgres.ShipmentFilesOfSet(ctx, exec, scopeOf(ctx), o.ID)
			for i := 0; err == nil && i < len(rows); i++ {
				err = add(rows[i].FileID, shipmentDocument(&rows[i]))
			}
			return err
		}
		keys := []file.DocumentKey{{Kind: file.FormalSalesContract, OrderID: o.ID, OrderRevision: o.Revision}, {Kind: file.FormalProformaInvoice, OrderID: o.ID, OrderRevision: o.Revision}}
		if o.Type == api.MailQuote {
			keys = []file.DocumentKey{{Kind: file.FormalQuote, QuoteID: o.ID, BusinessRevision: o.Revision}}
		}
		for _, k := range keys {
			x, err := postgres.FormalFileByDocument(ctx, exec, scopeOf(ctx), k)
			if err == nil && x != nil {
				err = add(x.FileID, formalDocument(x))
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return api.MailDocuments{}, err
	}
	for i, x := range documents {
		reason, err := s.outOfForce(ctx, x)
		if err != nil {
			return api.MailDocuments{}, err
		}
		out.Documents[i].InForce, out.Documents[i].Reason = reason == "", reason
	}
	return out, nil
}

// QuoteMail says whether the company sends mail and which mails carried a formal quotation
// (api.MailChannel; Context Map R16).
func (s Service) QuoteMail(ctx context.Context, quoteID string, businessRevision int64) (api.QuoteMail, error) {
	var out api.QuoteMail
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		accounts, err := postgres.MailAccounts(ctx, exec, scopeOf(ctx), "")
		if err != nil {
			return err
		}
		for _, a := range accounts {
			out.Configured = out.Configured || a.Sends
		}
		mails, err := postgres.MailsOfQuote(ctx, exec, scopeOf(ctx), quoteID, businessRevision)
		for _, m := range mails {
			out.Mails = append(out.Mails, api.DocumentMail{MailID: m.ID, Status: m.Status, SentAt: m.SentAt, ReturnedAt: m.ReturnedAt})
		}
		return err
	})
	return out, err
}
