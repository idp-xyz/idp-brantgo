//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/foundation/mail/mailtest"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/transport/mailworker"
)

// Mail people send, on PostgreSQL 16 (WBS S7-07; tactical model EVD-AGG-OutgoingMail,
// SM-EVD-OUTGOING-MAIL, EVD-INV-003, AI-DispatchAuthorization; Context Map R65 TRD→EVD, R16 EVD→TRD),
// through the assembled worker and an SMTP and an IMAP server in the test's process.

// mailedWorld is the TRD world whose quotations can be mailed: contact.1 has the buyer's address in the
// revision the trading profile pins, quote.1 is activated, and EVD's consumer filed its formal document
// as the business file offer.
type mailedWorld struct {
	*trdWorld
	*post
	relay  *orderEvents
	formal trdapi.FormalizationReceipt
	offer  string
}

func newMailedWorld(t *testing.T) *mailedWorld {
	q := newTrdWorld(t)
	q.must(q.reviseContact(q.author, "contact.1", 2, q.key()))
	_, err := q.c.PTY.SaveContact(q.author, ptyapi.SaveContact{IdempotencyKey: q.key(), ContactID: "contact.1", ExpectedVersion: 3, Name: "contact.1", PartyID: "customer.1",
		Emails: []string{buyerAddress}})
	q.must(err)
	_, err = q.c.PTY.ConfirmContact(q.author, ptyapi.ConfirmContact{IdempotencyKey: q.key(), ContactID: "contact.1", ExpectedVersion: 4, EvidenceIDs: []string{"evidence"}})
	q.must(err)
	saved, err := q.saveProfile(q.author, "customer.1", 2, 2, terms(q.payment), terms(q.trade), ptyapi.PinnedContact{ContactID: "contact.1", RowVersion: 5})
	q.must(err)
	_, err = q.publishProfile(q.reviewer, "customer.1", saved.RowVersion, 2)
	q.must(err)
	subs := q.c.EVD.Subscriptions()
	_, err = q.platform.ProvisionInbox(context.Background(), q.scope("company.A"), subs)
	q.must(err)
	w := &mailedWorld{trdWorld: q, post: q.mailAccount("trade"), relay: newOrderEvents(t, subs...)}
	w.formal, w.offer = w.quoted("quote.1")
	return w
}

// quoted activates the fixture's quotation as id, for the contact with the address, and has EVD file its
// formal document.
func (w *mailedWorld) quoted(id string) (trdapi.FormalizationReceipt, string) {
	w.t.Helper()
	d := w.data()
	d.ContactRef.RowVersion, d.TradingProfileRef.Revision = 5, 2
	_, err := w.saveQuote(w.author, id, 0, d)
	w.must(err)
	f, err := w.freezeQuote(w.author, id, 1, 1)
	w.must(err)
	_, err = w.submit(w.author, id, f.RowVersion, 1, "review."+id)
	w.must(err)
	dec, err := w.c.TRD.DecideReview(w.reviewer, w.approval(id, f.RowVersion+1, "review."+id, f.BusinessHash, "approval."+id))
	w.must(err)
	a, err := w.c.TRD.Activate(w.author, w.activateCmd(id, dec.RowVersion, 1, "approval."+id))
	w.must(err)
	w.relayed()
	return a, w.formalFile(w.author, quoteDoc(id, 1)).FileID
}

// relayed has EVD's consumer handle what TRD published since the last time.
func (w *mailedWorld) relayed() {
	w.t.Helper()
	w.relay.copyFrom(w.scope("company.A"), trdapi.Source)
	w.relay.drain(w.relay.relay(5))
}

// mailCmd prepares mail id to the buyer about quote.1 with its formal document.
func (w *mailedWorld) mailCmd(id string) evdapi.PrepareMail {
	return evdapi.PrepareMail{IdempotencyKey: w.key(), MailID: id, To: []string{buyerAddress}, Subject: "报价单 " + w.formal.Number, Body: "您好，\n附件为报价单。",
		Attachments: []evdapi.MailAttachment{{FileID: w.offer}}, Object: evdapi.MailObjectRef{Type: evdapi.MailQuote, ID: "quote.1", Revision: 1}}
}

func (w *mailedWorld) prepareMail(id string) evdapi.Receipt {
	w.t.Helper()
	r, err := w.c.EVD.PrepareMail(w.author, w.mailCmd(id))
	w.must(err)
	return r
}

// releaseMail releases mail id at version expected.
func (w *mailedWorld) releaseMail(id string, expected int64) {
	w.t.Helper()
	r, err := w.c.EVD.SendMail(w.author, evdapi.SendMail{IdempotencyKey: w.key(), MailID: id, ExpectedVersion: expected})
	w.must(err)
	if r.Status != evdapi.MailReleased || r.RowVersion != expected+1 {
		w.t.Fatalf("released %+v", r)
	}
}

// sendAll has wk send what is released.
func (w *mailedWorld) sendAll(wk *mailworker.Worker) {
	w.t.Helper()
	w.must(wk.Send(context.Background()))
}

func (w *mailedWorld) outgoing(id string) evdapi.OutgoingMailView {
	w.t.Helper()
	v, err := w.c.EVD.GetOutgoingMail(w.author, id)
	w.must(err)
	return v
}

// attempts are the attempts of a mail as "outcome stage code".
func attempts(v evdapi.OutgoingMailView) []string {
	var out []string
	for _, a := range v.Attempts {
		out = append(out, fmt.Sprintf("%s %s %d", a.Outcome, a.Stage, a.ReplyCode))
	}
	return out
}

func (w *mailedWorld) target() trdapi.DispatchTarget {
	w.t.Helper()
	d, err := w.c.TRD.DispatchTarget(w.author, trdapi.DispatchQuery{QuoteID: "quote.1", BusinessRevision: 1})
	w.must(err)
	return d
}

// deliveryReport is a mail server's report that the message headerID did not reach recipient.
func deliveryReport(id, headerID, recipient string) []byte {
	return []byte(strings.ReplaceAll(`From: Mail Delivery System <MAILER-DAEMON@mx.acme.example>
To: `+officeAddress+`
Message-ID: <`+id+`>
Subject: Undelivered Mail Returned to Sender `+id+`
Date: Thu, 10 Dec 2026 08:06:00 +0000
Content-Type: multipart/report; report-type=delivery-status; boundary=dsn

--dsn
Content-Type: text/plain; charset=us-ascii

Your message could not be delivered.
--dsn
Content-Type: message/delivery-status

Reporting-MTA: dns; mx.acme.example

Final-Recipient: rfc822; `+recipient+`
Action: failed
Status: 5.1.1
Diagnostic-Code: smtp; 550 5.1.1 User unknown

--dsn
Content-Type: text/rfc822-headers

Message-ID: <`+headerID+`>
--dsn--
`, "\n", "\r\n"))
}

// EVD-INV-003, AI-DispatchAuthorization, R16, R65: a quotation goes to the customer by mail when a
// person released exactly this content, once. Before a worker opened an account that sends there is no
// channel, for TRD's dispatch target and for mail.prepare. A prepared mail stays where it is whatever the
// worker does; released, it is handed to the mail server once: the sender, the recipients of to and cc,
// the Message-ID fixed when it was prepared, and the formal document byte for byte. The released content's
// hash, who released it and the server's answer are kept, MailSent is published without an address, and
// TRD's dispatch target tells the quotation's page when it was mailed. A replayed release, a second worker
// and further passes send nothing, and a mail that was sent is neither sent again nor cancelled nor
// reconciled.
//
// Then the customer answers and one recipient's server returns the mail: the answer is filed to the
// customer and to what it answers; the report, a multipart/report or a server's plain note, is filed to
// the quotation too and stands on the mail with the recipient, the status code and the server's words,
// and MailReturned is published. A report about a message that is not ours is an unfiled message.
func TestAQuotationIsMailedOnceAndItsReturnIsRecorded(t *testing.T) {
	w := newMailedWorld(t)
	if d := w.target(); d.ChannelStatus != trdapi.ChannelNotConfigured || d.TargetReady || !slices.Equal(reasonsOf(d.Reasons), []string{"channel:EXTERNAL_CHANNEL_NOT_CONFIGURED"}) ||
		!slices.Equal(d.Emails, []string{buyerAddress}) {
		t.Fatalf("target without a channel %+v", d)
	}
	if _, err := w.c.EVD.PrepareMail(w.author, w.mailCmd("mail.0")); code(err) != evdapi.CodeExternalChannelNotConfigured || path(err) != "/args" {
		t.Fatalf("a mail without a channel: %v", err)
	}
	wk := w.worker()
	if d := w.target(); d.ChannelStatus != trdapi.ChannelConfigured || !d.TargetReady || len(d.Reasons) != 0 || len(d.Mails) != 0 ||
		d.ExternalDelivery != trdapi.ExternalDeliveryNotStarted {
		t.Fatalf("target %+v", d)
	}
	docs, err := w.c.EVD.ListMailDocuments(w.author, evdapi.MailObjectRef{Type: evdapi.MailQuote, ID: "quote.1", Revision: 1})
	w.must(err)
	if len(docs.Documents) != 1 || docs.Documents[0].FileID != w.offer || !docs.Documents[0].InForce || docs.Documents[0].Number != w.formal.Number ||
		docs.Documents[0].Kind != "quote" || docs.Documents[0].SizeBytes != int64(w.formal.SizeBytes) {
		t.Fatalf("documents %+v", docs)
	}

	cmd := w.mailCmd("mail.1")
	cmd.Cc = []string{"boss@acme.example"}
	r, err := w.c.EVD.PrepareMail(w.author, cmd)
	w.must(err)
	if again, err := w.c.EVD.PrepareMail(w.author, cmd); err != nil || !again.Replayed || again.ActionID != r.ActionID || r.Status != evdapi.MailPrepared || r.RowVersion != 1 {
		t.Fatalf("prepared %+v, again %+v %v", r, again, err)
	}
	w.sendAll(wk)
	if w.smtp.Sessions() != 0 {
		t.Fatal("the worker spoke to the server about a mail nobody released")
	}
	release := evdapi.SendMail{IdempotencyKey: w.key(), MailID: "mail.1", ExpectedVersion: 1}
	r, err = w.c.EVD.SendMail(w.author, release)
	w.must(err)
	repeated := release
	repeated.ExpectedVersion = 2 // no part of what the key stands for
	for _, x := range []evdapi.SendMail{release, repeated} {
		if again, err := w.c.EVD.SendMail(w.author, x); err != nil || !again.Replayed || again.ActionID != r.ActionID {
			t.Fatalf("the release replayed %+v %v", again, err)
		}
	}
	repeated.MailID = "mail.2"
	if _, err := w.c.EVD.SendMail(w.author, repeated); code(err) != kernel.CodeIdempotencyPayloadConflict {
		t.Fatalf("the key of another release: %v", err)
	}
	if d := w.target(); d.ExternalDelivery != trdapi.ExternalDeliveryUnderway || len(d.Mails) != 1 || d.Mails[0].Status != evdapi.MailReleased {
		t.Fatalf("target of a released mail %+v", d)
	}
	w.sendAll(wk)
	w.sendAll(wk)
	w.sendAll(w.worker())
	if again, err := w.c.EVD.SendMail(w.author, release); err != nil || !again.Replayed || again.Status != evdapi.MailReleased {
		t.Fatalf("the release replayed after the sending %+v %v", again, err)
	}
	w.sendAll(wk)

	v := w.outgoing("mail.1")
	got := w.smtp.Received()
	if len(got) != 1 || got[0].From != officeAddress || !slices.Equal(got[0].To, []string{buyerAddress, "boss@acme.example"}) {
		t.Fatalf("the server received %d messages %+v", len(got), got)
	}
	m := mail.Parse(got[0].Raw, mail.DefaultLimits)
	doc, err := w.c.TRD.GetFormalDocument(w.author, "quote.1", 1)
	w.must(err)
	if m.MessageID != v.HeaderID || m.Subject != cmd.Subject || strings.TrimSpace(m.Text) != cmd.Body || len(m.Parts) != 1 || m.Parts[0].Name != w.formal.FileName ||
		!bytes.Equal(m.Parts[0].Content, doc.Content) || m.From[0].Address != officeAddress || len(m.Cc) != 1 || !strings.HasSuffix(v.HeaderID, "@brant.example") {
		t.Fatalf("the message that left %+v", m)
	}
	if v.Status != evdapi.MailSent || v.RowVersion != 4 || v.SentAt.IsZero() || !v.ReturnedAt.IsZero() || !slices.Equal(attempts(v), []string{"sent end 250"}) ||
		v.OwnerActorID != "editor" || len(v.Attachments) != 1 || v.Attachments[0].SHA256 != w.formal.DocumentSHA256 {
		t.Fatalf("mail %+v", v)
	}
	if a := v.Attempts[0]; a.ContentSHA256 != v.ContentSHA256 || a.ReleasedBy != actorRef("human", "editor") || a.StartedAt.IsZero() || a.SettledAt.Before(a.StartedAt) ||
		!strings.HasPrefix(a.OperationID, "op-") || a.AuthorityEpoch < 1 {
		t.Fatalf("attempt %+v", a)
	}
	sent := w.mailEvents(evdapi.EventMailSent)
	if len(sent) != 1 || sent[0].Payload["mail_id"] != "mail.1" || sent[0].Payload["object_id"] != "quote.1" || sent[0].Payload["content_sha256"] != v.ContentSHA256 ||
		sent[0].Payload["reconciled"] != false || strings.Contains(fmt.Sprint(sent[0].Payload), "@") {
		t.Fatalf("events %+v", sent)
	}
	if d := w.target(); d.ExternalDelivery != trdapi.ExternalDeliverySent || len(d.Mails) != 1 || !d.Mails[0].SentAt.Equal(v.SentAt) || d.Mails[0].MailID != "mail.1" {
		t.Fatalf("target of a sent mail %+v", d)
	}
	if p, err := w.c.TRD.DispatchPreflight(w.author, trdapi.DispatchQuery{QuoteID: "quote.1", BusinessRevision: 1}); err != nil || p.ExternalDelivery != trdapi.ExternalDeliverySent {
		t.Fatalf("preflight %+v %v", p, err)
	}
	_, e1 := w.c.EVD.SendMail(w.author, evdapi.SendMail{IdempotencyKey: w.key(), MailID: "mail.1", ExpectedVersion: 4})
	_, e2 := w.c.EVD.CancelMail(w.author, evdapi.CancelMail{IdempotencyKey: w.key(), MailID: "mail.1", ExpectedVersion: 4, Reason: "发错"})
	_, e3 := w.c.EVD.ReconcileMail(w.author, evdapi.ReconcileMail{IdempotencyKey: w.key(), MailID: "mail.1", ExpectedVersion: 4, Outcome: evdapi.MailNotDelivered, Evidence: "客户未收到"})
	for i, err := range []error{e1, e2, e3} {
		if code(err) != kernel.CodeInvalidState || path(err) != "/args/mail_id" {
			t.Errorf("step %d on a sent mail: %v", i, err)
		}
	}

	w.arrive(letter(heading("answer@acme.example", buyerAddress, "Re: offer", "In-Reply-To: <"+v.HeaderID+">", "References: <"+v.HeaderID+">"), "We take it."),
		deliveryReport("dsn-1@mx.acme.example", v.HeaderID, "boss@acme.example"),
		[]byte("From: postmaster@mx.acme.example\r\nTo: "+officeAddress+"\r\nMessage-ID: <dsn-2@mx.acme.example>\r\nIn-Reply-To: <"+v.HeaderID+">\r\nX-Failed-Recipients: boss@acme.example\r\nSubject: failure notice\r\n\r\n552 5.2.2 Mailbox full\r\n"),
		deliveryReport("dsn-3@mx.acme.example", "someone-elses@brant.example", "x@acme.example"))
	answer := w.message(w.author, "Re: offer")
	if answer.AnswersMailID != "mail.1" || answer.Report || !slices.Equal(filings(answer), []string{"1 filed sender customer.1 quote:quote.1:1:"}) {
		t.Fatalf("the answer %+v", answer)
	}
	for subject, want := range map[string]evdapi.MailReport{
		"dsn-1":          {Recipient: "boss@acme.example", Action: "failed", StatusCode: "5.1.1", Detail: "550 5.1.1 User unknown"},
		"failure notice": {Recipient: "boss@acme.example", Action: "failed", StatusCode: "5.2.2", Detail: "552 5.2.2 Mailbox full"},
	} {
		x := w.message(w.author, subject)
		want.MessageID, want.MailID, want.ReportedAt = x.MessageID, "mail.1", x.ReceivedAt
		if !x.Report || x.AnswersMailID != "mail.1" || x.OwnerActorID != "editor" || !slices.Equal(filings(x), []string{"1 filed report  quote:quote.1:1:"}) ||
			!slices.Equal(x.Reports, []evdapi.MailReport{want}) || x.Text == "" {
			t.Errorf("report %s: %+v", subject, x)
		}
	}
	if x := w.message(w.author, "dsn-3"); x.Report || x.AnswersMailID != "" || x.Status != evdapi.MailUnfiled || len(x.Reports) != 0 {
		t.Errorf("a report about another's message %+v", x)
	}
	v = w.outgoing("mail.1")
	if v.Status != evdapi.MailSent || !v.ReturnedAt.Equal(received.Add(time.Minute)) || len(v.Reports) != 2 || v.Reports[0].StatusCode != "5.1.1" || v.Reports[1].StatusCode != "5.2.2" ||
		v.RowVersion != 6 {
		t.Fatalf("the returned mail %+v", v)
	}
	if back := w.mailEvents(evdapi.EventMailReturned); len(back) != 2 || back[0].Payload["mail_id"] != "mail.1" || strings.Contains(fmt.Sprint(back[0].Payload), "@") {
		t.Fatalf("events %+v", back)
	}
	if d := w.target(); d.ExternalDelivery != trdapi.ExternalDeliveryReturned || !d.Mails[0].ReturnedAt.Equal(v.ReturnedAt) {
		t.Fatalf("target of a returned mail %+v", d)
	}
}

// EVD-INV-003: what is known of a sending is what the server let know, and nothing is sent again by
// itself. A connection that breaks before the message left is not_sent, and so is a server that says
// "not now"; a refusal is refused with the server's code, status and words, and says which recipient;
// then nobody got the mail, and a person may release it once more: another operation with the same
// Message-ID. A connection that breaks after the whole message left and before the answer is unknown: no
// pass of any worker sends it again, and it is neither released nor cancelled before a person has found
// out what became of it (EXTERNAL_RESULT_UNKNOWN).
//
// Reconciled: a copy found in the account's mailbox of sent mail is recorded as evidence, and with it, or
// with a delivery report about the mail, "not delivered" is refused; "delivered" makes it sent at the time
// the sending began and publishes MailSent. Without either a person's "not delivered" allows a new release.
func TestABrokenConnectionIsNotSentOrUnknown(t *testing.T) {
	w := newMailedWorld(t)
	wk := w.worker()

	w.prepareMail("mail.break")
	for i, at := range []mailtest.Break{mailtest.BreakGreeting, mailtest.BreakRecipient} {
		w.smtp.BreakNext(at)
		w.releaseMail("mail.break", int64(1+3*i))
		w.sendAll(wk)
		w.sendAll(wk)
		if v := w.outgoing("mail.break"); v.Status != evdapi.MailNotSent || !v.SentAt.IsZero() || len(v.Attempts) != i+1 {
			t.Fatalf("broken at %s: %+v", at, v)
		}
	}
	w.smtp.RefuseRecipient(buyerAddress, 450, "4.2.1 Try again later")
	w.releaseMail("mail.break", 7)
	w.sendAll(wk)
	w.smtp.RefuseRecipient(buyerAddress, 0, "")
	if len(w.smtp.Received()) != 0 {
		t.Fatal("a mail that is not sent arrived")
	}
	w.releaseMail("mail.break", 10)
	w.sendAll(wk)
	v := w.outgoing("mail.break")
	if got, want := attempts(v), []string{"not_sent connect 0", "not_sent recipient 0", "not_sent recipient 450", "sent end 250"}; !slices.Equal(got, want) || v.Status != evdapi.MailSent {
		t.Fatalf("attempts %q, want %q", got, want)
	}
	operations := map[string]bool{}
	for _, a := range v.Attempts {
		operations[a.OperationID] = true
	}
	if got := w.smtp.Received(); len(operations) != 4 || len(got) != 1 || mail.Parse(got[0].Raw, mail.DefaultLimits).MessageID != v.HeaderID {
		t.Fatalf("%d operations, %d messages", len(operations), len(got))
	}

	// Refused for good: one of two recipients, then the message itself.
	cmd := w.mailCmd("mail.refused")
	cmd.Cc = []string{"gone@acme.example"}
	_, err := w.c.EVD.PrepareMail(w.author, cmd)
	w.must(err)
	w.smtp.RefuseRecipient("gone@acme.example", 550, "5.1.1 No such user")
	w.releaseMail("mail.refused", 1)
	w.sendAll(wk)
	v = w.outgoing("mail.refused")
	if a := v.Attempts[0]; v.Status != evdapi.MailRefused || a.Outcome != evdapi.MailRefused || a.Stage != "recipient" || a.ReplyCode != 550 || a.StatusCode != "5.1.1" ||
		a.Recipient != "gone@acme.example" || !strings.Contains(a.Detail, "No such user") {
		t.Fatalf("a refused recipient %+v", v)
	}
	w.smtp.RefuseRecipient("gone@acme.example", 0, "")
	w.smtp.RefuseMessage(554, "5.7.1 Content refused")
	w.releaseMail("mail.refused", 4)
	w.sendAll(wk)
	w.smtp.RefuseMessage(0, "")
	if v = w.outgoing("mail.refused"); v.Attempts[1].Stage != "end" || v.Attempts[1].ReplyCode != 554 || v.Attempts[1].Recipient != "" || v.Status != evdapi.MailRefused {
		t.Fatalf("a refused message %+v", v)
	}
	_, err = w.c.EVD.ReconcileMail(w.author, evdapi.ReconcileMail{IdempotencyKey: w.key(), MailID: "mail.refused", ExpectedVersion: 7, Outcome: evdapi.MailDelivered, Evidence: "x"})
	w.want(err, kernel.CodeInvalidState)
	r, err := w.c.EVD.CancelMail(w.author, evdapi.CancelMail{IdempotencyKey: w.key(), MailID: "mail.refused", ExpectedVersion: 7, Reason: "地址有误"})
	w.must(err)
	if v = w.outgoing("mail.refused"); r.Status != evdapi.MailCancelled || v.Cancellation == nil || v.Cancellation.Reason != "地址有误" || v.Cancellation.By.ID != "editor" {
		t.Fatalf("cancelled %+v", v)
	}
	if len(w.smtp.Received()) != 1 {
		t.Fatal("a refused mail arrived")
	}

	// Unknown: the server has the message, its answer is lost.
	lost := func(id string) evdapi.OutgoingMailView {
		t.Helper()
		before := len(w.smtp.Received())
		w.prepareMail(id)
		w.smtp.BreakNext(mailtest.BreakAnswer)
		w.releaseMail(id, 1)
		w.sendAll(wk)
		w.sendAll(wk)
		w.sendAll(w.worker())
		v := w.outgoing(id)
		if v.Status != evdapi.MailUnknown || !slices.Equal(attempts(v), []string{"unknown end 0"}) || v.RowVersion != 4 || len(w.smtp.Received()) != before+1 {
			t.Fatalf("a lost answer: %+v, %d messages arrived", v, len(w.smtp.Received())-before)
		}
		return v
	}
	reconcile := func(id string, expected int64, outcome string) (evdapi.Receipt, error) {
		return w.c.EVD.ReconcileMail(w.author, evdapi.ReconcileMail{IdempotencyKey: w.key(), MailID: id, ExpectedVersion: expected, Outcome: outcome, Evidence: "电话向客户核实"})
	}
	v = lost("mail.lost")
	if d := w.target(); len(d.Mails) != 2 || d.Mails[0].Status != evdapi.MailUnknown || d.ExternalDelivery != trdapi.ExternalDeliverySent {
		t.Fatalf("target %+v", d) // mail.break was sent
	}
	_, e1 := w.c.EVD.SendMail(w.author, evdapi.SendMail{IdempotencyKey: w.key(), MailID: "mail.lost", ExpectedVersion: 4})
	_, e2 := w.c.EVD.CancelMail(w.author, evdapi.CancelMail{IdempotencyKey: w.key(), MailID: "mail.lost", ExpectedVersion: 4, Reason: "x"})
	for i, err := range []error{e1, e2} {
		if code(err) != evdapi.CodeExternalResultUnknown || path(err) != "/args/mail_id" {
			t.Errorf("step %d on a mail of unknown result: %v", i, err)
		}
	}
	w.imap.Create(t, "Sent")
	cfg := w.config()
	cfg.SentMailbox = "Sent"
	looking := w.opened(w.c, cfg)
	w.sendAll(looking)
	if v = w.outgoing("mail.lost"); v.Attempts[0].Copy != nil {
		t.Fatalf("a copy that is not there %+v", v.Attempts[0].Copy)
	}
	uid := w.imap.Deliver(t, "Sent", w.smtp.Received()[1].Raw, time.Now())
	w.sendAll(looking) // the next look is due in ten minutes
	if v = w.outgoing("mail.lost"); v.Attempts[0].Copy != nil {
		t.Fatal("the mailbox of sent mail was read again at once")
	}
	w.sendAll(w.opened(w.c, cfg))
	v = w.outgoing("mail.lost")
	if c := v.Attempts[0].Copy; v.Status != evdapi.MailUnknown || c == nil || c.Mailbox != "Sent" || c.UID != int64(uid) || c.FoundAt.IsZero() || v.RowVersion != 5 {
		t.Fatalf("the copy %+v of %+v", v.Attempts[0].Copy, v)
	}
	if _, err = reconcile("mail.lost", 5, evdapi.MailNotDelivered); code(err) != kernel.CodeInvalidState || path(err) != "/args/outcome" {
		t.Fatalf("not delivered against the copy: %v", err)
	}
	_, err = reconcile("mail.lost", 4, evdapi.MailDelivered)
	w.want(err, kernel.CodeVersionConflict)
	r, err = reconcile("mail.lost", 5, evdapi.MailDelivered)
	w.must(err)
	v = w.outgoing("mail.lost")
	if c := v.Attempts[0].Reconciliation; r.Status != evdapi.MailSent || v.Status != evdapi.MailSent || !v.SentAt.Equal(v.Attempts[0].StartedAt) || c == nil ||
		c.Outcome != evdapi.MailDelivered || c.Evidence != "电话向客户核实" || c.By.ID != "editor" || v.Attempts[0].Outcome != evdapi.MailUnknown {
		t.Fatalf("reconciled %+v", v)
	}
	if sent := w.mailEvents(evdapi.EventMailSent); len(sent) != 2 || sent[1].Payload["reconciled"] != true || sent[1].Payload["mail_id"] != "mail.lost" {
		t.Fatalf("events %+v", sent)
	}

	// A person who found out that it did not go releases it again; a delivery report says that it went.
	lost("mail.gone")
	r, err = reconcile("mail.gone", 4, evdapi.MailNotDelivered)
	w.must(err)
	if r.Status != evdapi.MailNotSent {
		t.Fatalf("reconciled %+v", r)
	}
	w.releaseMail("mail.gone", 5)
	w.sendAll(wk)
	if v = w.outgoing("mail.gone"); !slices.Equal(attempts(v), []string{"unknown end 0", "sent end 250"}) || v.Status != evdapi.MailSent {
		t.Fatalf("released again %+v", v)
	}
	v = lost("mail.back")
	w.arrive(deliveryReport("dsn-9@mx.acme.example", v.HeaderID, buyerAddress))
	if _, err = reconcile("mail.back", 5, evdapi.MailNotDelivered); code(err) != kernel.CodeInvalidState || path(err) != "/args/outcome" {
		t.Fatalf("not delivered against a report: %v", err)
	}
	_, err = reconcile("mail.back", 5, evdapi.MailDelivered)
	w.must(err)
	if v = w.outgoing("mail.back"); v.Status != evdapi.MailSent || v.ReturnedAt.IsZero() {
		t.Fatalf("sent and returned %+v", v)
	}
}

// restless is EVD for two workers that ask for work at the same moment.
type restless struct {
	evdapi.MailWorker
	at chan struct{}
}

func (r restless) BeginSending(ctx context.Context, account string) (*evdapi.MailToSend, error) {
	select {
	case r.at <- struct{}{}:
	case <-r.at:
	case <-time.After(200 * time.Millisecond): // the other one has finished its pass
	}
	return r.MailWorker.BeginSending(ctx, account)
}

// aged sets the times of the last attempt of mail id back by age, as the owner role past the guard: time
// that went by.
func (w *mailedWorld) aged(id string, age time.Duration) {
	w.t.Helper()
	const guard = "ALTER TABLE brant_evd.outgoing_mail_attempt %s TRIGGER outgoing_mail_attempt_guard"
	w.must(oeqvOwner(w.trdWorld, fmt.Sprintf(guard, "DISABLE"), fmt.Sprintf(`UPDATE brant_evd.outgoing_mail_attempt SET released_at = released_at - interval '%[1]d seconds',
		started_at = started_at - interval '%[1]d seconds' WHERE tenant_id = '%[2]s' AND mail_id = '%[3]s'`, int(age.Seconds()), w.tenant, id), fmt.Sprintf(guard, "ENABLE")))
}

// EVD-INV-003: of a released mail one worker sends one message. Two workers with databases of their own
// that ask for work at the same moments share six mails and send each once. A worker that stopped after
// it took a mail leaves it in sending: nobody sends it again, a person waits, and after fifteen minutes
// its result is unknown. A worker that was only slow may still say what the server answered, until a
// person has reconciled the mail: then the person's word stands. A worker that is asked to stop while the
// server has not answered yet waits for the answer and records it.
func TestAReleasedMailIsSentByOneWorkerOnce(t *testing.T) {
	w := newMailedWorld(t)
	ctx := context.Background()
	first := w.worker()
	other, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: pgtest.AppDSN(t)})
	w.must(err)
	t.Cleanup(other.Close)
	c, err := other.Contexts()
	w.must(err)
	second := w.opened(c, w.config())
	want := map[string]bool{}
	for i := range 6 {
		id := fmt.Sprintf("mail.%d", i)
		w.prepareMail(id)
		w.releaseMail(id, 1)
		want[w.outgoing(id).HeaderID] = true
	}
	at := make(chan struct{})
	real := first.Mail
	first.Mail, second.Mail = restless{first.Mail, at}, restless{second.Mail, at}
	var both sync.WaitGroup
	var errs [2]error
	both.Go(func() { errs[0] = first.Send(ctx) })
	both.Go(func() { errs[1] = second.Send(ctx) })
	both.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	for _, m := range w.smtp.Received() {
		id := mail.Parse(m.Raw, mail.DefaultLimits).MessageID
		if !want[id] {
			t.Fatalf("message %s arrived twice, or is nobody's", id)
		}
		delete(want, id)
	}
	if len(want) != 0 || len(w.mailEvents(evdapi.EventMailSent)) != 6 {
		t.Fatalf("%d mails did not arrive", len(want))
	}
	first.Mail = real

	// A worker that stopped.
	worker := w.provisioned(mailActor)
	w.prepareMail("mail.stopped")
	w.releaseMail("mail.stopped", 1)
	taken, err := w.c.EVD.BeginSending(worker, "office")
	w.must(err)
	if taken == nil || taken.MailID != "mail.stopped" || len(taken.Raw) == 0 || time.Until(taken.Deadline) > evdapi.SendingTimeout {
		t.Fatalf("taken %+v", taken)
	}
	if again, err := w.c.EVD.BeginSending(worker, "office"); err != nil || again != nil {
		t.Fatalf("a mail is handed out twice: %+v %v", again, err)
	}
	w.sendAll(first)
	_, err = w.c.EVD.CancelMail(w.author, evdapi.CancelMail{IdempotencyKey: w.key(), MailID: "mail.stopped", ExpectedVersion: 3, Reason: "x"})
	w.want(err, kernel.CodeInvalidState)
	if v := w.outgoing("mail.stopped"); v.Status != evdapi.MailSending || v.Attempts[0].Outcome != "" || len(w.smtp.Received()) != 6 {
		t.Fatalf("a mail another worker took %+v", v)
	}
	w.aged("mail.stopped", evdapi.StaleSending+time.Minute)
	w.sendAll(first)
	v := w.outgoing("mail.stopped")
	if a := v.Attempts[0]; v.Status != evdapi.MailUnknown || a.Outcome != evdapi.MailUnknown || a.Stage != "end" || !strings.Contains(a.Detail, "stopped") || len(w.smtp.Received()) != 6 {
		t.Fatalf("a mail a stopped worker left %+v", v)
	}
	if s := w.log.String(); !strings.Contains(s, "mails left by a worker that stopped") {
		t.Fatalf("log %s", s)
	}

	// The worker was only slow; then, for another mail, a person was faster.
	settle := func(m *evdapi.MailToSend) evdapi.Receipt {
		t.Helper()
		r, err := w.c.EVD.SettleSending(worker, evdapi.SendingResult{MailID: m.MailID, OperationID: m.OperationID, Outcome: evdapi.MailSent, Stage: "end", ReplyCode: 250, Detail: "2.0.0 Ok"})
		w.must(err)
		return r
	}
	if r := settle(taken); r.Status != evdapi.MailSent || r.RowVersion != 5 {
		t.Fatalf("a late answer %+v", r)
	}
	if r := settle(taken); !r.Replayed || r.RowVersion != 5 {
		t.Fatalf("the late answer again %+v", r)
	}
	if v = w.outgoing("mail.stopped"); !slices.Equal(attempts(v), []string{"sent end 250"}) || len(w.mailEvents(evdapi.EventMailSent)) != 7 {
		t.Fatalf("after the late answer %+v", v)
	}
	w.prepareMail("mail.slow")
	w.releaseMail("mail.slow", 1)
	taken, err = w.c.EVD.BeginSending(worker, "office")
	w.must(err)
	w.aged("mail.slow", evdapi.StaleSending+time.Minute)
	w.sendAll(first)
	_, err = w.c.EVD.ReconcileMail(w.author, evdapi.ReconcileMail{IdempotencyKey: w.key(), MailID: "mail.slow", ExpectedVersion: 4, Outcome: evdapi.MailNotDelivered, Evidence: "客户确认没有收到"})
	w.must(err)
	if r := settle(taken); r.Status != evdapi.MailNotSent || r.RowVersion != 5 {
		t.Fatalf("an answer after the reconciliation %+v", r)
	}

	// Asked to stop while the server holds its answer.
	w.prepareMail("mail.held")
	w.prepareMail("mail.next")
	w.releaseMail("mail.held", 1)
	w.releaseMail("mail.next", 1)
	release := w.smtp.Hold()
	stopping, stop := context.WithCancel(ctx)
	finished := make(chan error, 1)
	go func() { finished <- first.Send(stopping) }()
	for len(w.smtp.Received()) != 7 {
		select {
		case err := <-finished:
			t.Fatalf("the worker left before the server had the mail: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	stop()
	select {
	case err := <-finished:
		t.Fatalf("the worker left before the server answered: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-finished; err == nil {
		t.Fatal("a stopped worker says it finished its pass")
	}
	if held, next := w.outgoing("mail.held"), w.outgoing("mail.next"); held.Status != evdapi.MailSent || next.Status != evdapi.MailReleased || len(w.smtp.Received()) != 7 {
		t.Fatalf("after the stop: %s and %s, %d messages", held.Status, next.Status, len(w.smtp.Received()))
	}
}
