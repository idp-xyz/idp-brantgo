//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What received mail is filed to, by the worker and by a person, who sees it, and how an RFQ is
// drafted from it, on PostgreSQL 16 (WBS S7-07; SM-EVD-MAIL-MESSAGE, EVD-INV-002; Context Map R94, R95,
// R65, MD-05).

// filings are the filings of a message as "version status basis customer object".
func filings(v evdapi.MailMessageView) []string {
	var out []string
	for _, f := range v.Filings {
		object := "-"
		if f.Object != nil {
			object = fmt.Sprintf("%s:%s:%d:%s", f.Object.Type, f.Object.ID, f.Object.Revision, f.Object.Number)
		}
		out = append(out, fmt.Sprintf("%d %s %s %s %s", f.Version, f.Status, f.Basis, f.CustomerID, object))
	}
	return out
}

// SM-EVD-MAIL-MESSAGE, R94, R95: the worker files a message to the customer whose contact has the
// sender's address, and to the one document of ours it names: the subject's before the body's, by the
// number POL issued, in whatever case. Two documents in one place are not guessed between, nor are two
// customers whose contacts share an address: the message stays unfiled, its reader is told whom and
// what it could be about, and a person files it. A number that is not ours is no document.
func TestMailIsFiledByItsSenderAndTheNumbersItNames(t *testing.T) {
	q := newTrdWorld(t)
	one, two := q.activated("quote.1").Number, q.activated("quote.2").Number
	q.mailContact(q.author, "contact.mail", "customer.1", "evidence", buyerAddress, "shared@acme.example")
	q.party(q.author, "customer.2", true, "evidence")
	q.mailContact(q.author, "contact.2", "customer.2", "evidence", "shared@acme.example")
	q.party(q.author, "customer.draft", false)
	p := q.mailAccount("trade")
	p.arrive(
		letter(heading("a@acme.example", buyerAddress, "A. Re: Quotation "+one), "We accept it, not "+two+"."),
		letter(heading("b@acme.example", strings.ToUpper(buyerAddress), "B. Two offers"), "About "+strings.ToLower(two)+", thanks. PO-77/2026"),
		letter(heading("c@acme.example", buyerAddress, "C. "+one+" or "+two), "Which one? "+one),
		letter(heading("d@acme.example", "shared@acme.example", "D. Shared"), "About "+one),
		letter(heading("e@else.example", "stranger@else.example", "E. Stranger"), "Hello"),
		letter(heading("f@acme.example", buyerAddress, "F. Nothing of ours, ABC-123"), "QT-1999-00001"),
	)
	quote := func(n string, number string) string { return "quote:" + n + ":1:" + number }
	for subject, want := range map[string]string{
		"A. ": "1 filed sender customer.1 " + quote("quote.1", one),
		"B. ": "1 filed sender customer.1 " + quote("quote.2", two),
		"C. ": "1 filed sender customer.1 -",
		"D. ": "1 unfiled   -",
		"E. ": "1 unfiled   -",
		"F. ": "1 filed sender customer.1 -",
	} {
		if got := filings(q.message(q.author, subject)); !slices.Equal(got, []string{want}) {
			t.Errorf("message %s filed %v, want %s", subject, got, want)
		}
	}
	d := q.message(q.author, "D. ")
	if s := d.Suggestion; s == nil || !slices.Equal(s.Customers, []evdapi.MailContact{{CustomerID: "customer.1", ContactID: "contact.mail"}, {CustomerID: "customer.2", ContactID: "contact.2"}}) ||
		!slices.Equal(s.Objects, []evdapi.MailObject{{Type: "quote", ID: "quote.1", Revision: 1, Number: one}}) {
		t.Fatalf("suggestion %+v", s)
	}
	if s := q.message(q.author, "E. ").Suggestion; s == nil || len(s.Customers) != 0 || len(s.Objects) != 0 {
		t.Fatalf("suggestion for a stranger %+v", s)
	}

	// The lists of a worklist, a customer and a document.
	subjects := func(f evdapi.MailMessageQuery) string {
		var out []string
		for _, m := range q.messages(q.author, f) {
			out = append(out, m.Subject[:1])
		}
		return strings.Join(out, "")
	}
	for want, f := range map[string]evdapi.MailMessageQuery{
		"ED":     {Status: evdapi.MailUnfiled},
		"FCBA":   {CustomerID: "customer.1"},
		"B":      {ObjectType: "quote", ObjectID: "quote.2"},
		"D":      {Sender: "Shared@ACME.example"},
		"FEDCBA": {},
		"DC":     {From: "2026-12-10T08:07:00Z", Until: "2026-12-10T08:09:00Z"},
		"E":      {Search: "stranger"},
	} {
		if got := subjects(f); got != want {
			t.Errorf("list %+v gives %s, want %s", f, got, want)
		}
	}
	page, err := q.c.EVD.ListMailMessages(q.author, evdapi.MailMessageQuery{Limit: 4})
	q.must(err)
	rest, err := q.c.EVD.ListMailMessages(q.author, evdapi.MailMessageQuery{Limit: 4, After: page.Next})
	q.must(err)
	if len(page.Messages) != 4 || page.Next == "" || len(rest.Messages) != 2 || rest.Next != "" || rest.Messages[0].Subject[:1] != "B" {
		t.Fatalf("pages of %d and %d, next %q", len(page.Messages), len(rest.Messages), rest.Next)
	}

	// A person files it: what they name is looked up as them, and the whole filing is stated each time.
	file := func(c evdapi.FileMail) (evdapi.Receipt, error) {
		c.IdempotencyKey, c.MessageID = q.key(), d.MessageID
		return q.c.EVD.FileMail(q.author, c)
	}
	for _, c := range []struct {
		cmd        evdapi.FileMail
		code, path string
	}{
		{evdapi.FileMail{ExpectedVersion: 1}, kernel.CodeSchemaInvalid, "/args"},
		{evdapi.FileMail{ExpectedVersion: 2, CustomerID: "customer.1"}, kernel.CodeVersionConflict, "/args/expected_version"},
		{evdapi.FileMail{ExpectedVersion: 1, CustomerID: "customer.draft"}, kernel.CodeReferenceInvalid, "/args/customer_id"},
		{evdapi.FileMail{ExpectedVersion: 1, Object: &evdapi.MailObjectRef{Type: "quote", ID: "quote.9", Revision: 1}}, kernel.CodeReferenceInvalid, "/args/object/id"},
		{evdapi.FileMail{ExpectedVersion: 1, Object: &evdapi.MailObjectRef{Type: "quote", ID: "quote.1", Revision: 9}}, kernel.CodeReferenceInvalid, "/args/object/revision"},
		{evdapi.FileMail{ExpectedVersion: 1, Object: &evdapi.MailObjectRef{Type: "order", ID: "order.9"}}, kernel.CodeReferenceInvalid, "/args/object/id"},
		{evdapi.FileMail{ExpectedVersion: 1, ObjectNumber: "QT-1999-00001"}, kernel.CodeReferenceInvalid, "/args/object_number"},
		{evdapi.FileMail{ExpectedVersion: 1, ObjectNumber: one, Object: &evdapi.MailObjectRef{Type: "quote", ID: "quote.1", Revision: 1}}, kernel.CodeSchemaInvalid, "/args/object_number"},
	} {
		if _, err := file(c.cmd); code(err) != c.code || path(err) != c.path {
			t.Errorf("%+v: %s %s, want %s %s", c.cmd, code(err), path(err), c.code, c.path)
		}
	}
	first := evdapi.FileMail{IdempotencyKey: "file.d", MessageID: d.MessageID, ExpectedVersion: 1, CustomerID: "customer.2", ObjectNumber: two, Reason: "电话确认"}
	r, err := q.c.EVD.FileMail(q.author, first)
	q.must(err)
	if again, err := q.c.EVD.FileMail(q.author, first); err != nil || !again.Replayed || again.ActionID != r.ActionID || again.RowVersion != 2 {
		t.Fatalf("replay %+v %v", again, err)
	}
	first.Reason = "其它理由"
	_, err = q.c.EVD.FileMail(q.author, first)
	q.want(err, kernel.CodeIdempotencyPayloadConflict)
	_, err = file(evdapi.FileMail{ExpectedVersion: 2, Object: &evdapi.MailObjectRef{Type: "quote", ID: "quote.1", Revision: 1}})
	q.must(err)
	dismiss := evdapi.DismissMail{IdempotencyKey: q.key(), MessageID: d.MessageID, ExpectedVersion: 3, Reason: "广告邮件"}
	r, err = q.c.EVD.DismissMail(q.author, dismiss)
	q.must(err)
	if r.Status != evdapi.MailDismissed || r.RowVersion != 4 {
		t.Fatalf("dismissed %+v", r)
	}
	dismiss.IdempotencyKey, dismiss.ExpectedVersion = q.key(), 4
	_, err = q.c.EVD.DismissMail(q.author, dismiss)
	q.want(err, kernel.CodeInvalidState)
	_, err = file(evdapi.FileMail{ExpectedVersion: 4, CustomerID: "customer.1"})
	q.must(err)
	d = q.message(q.author, "D. ")
	if got, want := filings(d), []string{"1 unfiled   -", "2 filed person customer.2 " + quote("quote.2", two), "3 filed person  " + quote("quote.1", ""), "4 dismissed person  -",
		"5 filed person customer.1 -"}; !slices.Equal(got, want) || d.Suggestion != nil || d.RowVersion != 5 {
		t.Fatalf("filings %q, want %q", got, want)
	}
	if f := d.Filings[3]; f.Reason != "广告邮件" || f.FiledBy != actorRef("human", "editor") || f.AuthorityEpoch < 1 || f.FiledAt.IsZero() {
		t.Fatalf("filing %+v", f)
	}
	if got := q.mailEvents(evdapi.EventMailFiled); len(got) != 4 || got[2].Payload["status"] != "dismissed" || got[0].Payload["customer_id"] != "customer.2" {
		t.Fatalf("events %+v", got)
	}

	// EVD-INV-002 in the database: what was archived never changes, and no filing is taken back.
	for _, sql := range []string{"UPDATE brant_evd.mail_message SET subject = 'x'", "DELETE FROM brant_evd.mail_message", "UPDATE brant_evd.mail_filing SET reason = 'x'",
		"DELETE FROM brant_evd.mail_message_raw", "UPDATE brant_evd.mail_part SET outcome = 'archived'"} {
		if got := sqlCode(q.exec("company.A", sql)); got != "42501" {
			t.Errorf("the application role: %s: %s", sql, got)
		}
		if got := sqlCode(oeqvOwner(q, sql)); got != "23000" {
			t.Errorf("the owner role: %s: %s", sql, got)
		}
	}
	if got := sqlCode(q.exec("company.A", "UPDATE brant_evd.mail_message SET status = 'unfiled', customer_id = NULL, object_type = NULL, object_id = NULL, row_version = row_version + 1")); got != "23000" {
		t.Errorf("a filing is taken back: %s", got)
	}
}

// EVD-INV-002: a message nobody has filed belongs to the worker's team; filed to a customer it belongs
// to the customer's owner, and its text and files with it: who saw them before and does not now gets
// NOT_FOUND for all of them. Filed to a document only, it belongs to the person who filed it; a
// dismissed one keeps its owner. Another company sees nothing. An AI actor may read what its grant
// lets it and files nothing, whatever its grant says, and no person can do what the worker does.
func TestMailAndWhatItBroughtBelongToItsCustomersOwner(t *testing.T) {
	w := newWorld(t)
	person := func(id, dataScope, team string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), Permissions: allPermissions, DataScope: authorizationScope(dataScope), Team: team})
	}
	front, export, mate, colleague, all := person("front.1", "team", "front"), person("export.1", "own", "export"), person("export.2", "team", "export"),
		person("export.3", "own", "export"), person("head.1", "company", "")
	w.source(export, "src.1", "合成核实资料")
	w.party(export, "customer.e", true, "src.1")
	p := w.mailAccount("front")
	p.arrive(letter(heading("s@else.example", "new.buyer@else.example", "First contact"), "120 pcs", enclosure{"list.txt", evdapi.MimeText, []byte("sku.1 120")}),
		letter(heading("spam@else.example", "news@else.example", "Newsletter"), "Buy now"))

	v := w.message(front, "First contact")
	sees := func(what string, ctx context.Context, want bool) {
		t.Helper()
		expected := "OK"
		if !want {
			expected = kernel.CodeNotFound
		}
		_, e1 := w.c.EVD.GetMailMessage(ctx, v.MessageID)
		_, e2 := w.c.EVD.GetRawMail(ctx, v.MessageID)
		_, e3 := w.c.EVD.GetSource(ctx, v.Parts[0].SourceID)
		_, e4 := w.c.EVD.GetFile(ctx, v.Parts[1].FileID)
		refs, e5 := w.c.EVD.ResolveSources(ctx, []string{v.Parts[0].SourceID})
		if code(e1) != expected || code(e2) != expected || code(e3) != expected || code(e4) != expected || e5 != nil || (len(refs) == 1) != want ||
			(len(w.messages(ctx, evdapi.MailMessageQuery{Search: "First contact"})) == 1) != want {
			t.Fatalf("%s: message %s, raw %s, source %s, file %s, %d sources resolved; want %s", what, code(e1), code(e2), code(e3), code(e4), len(refs), expected)
		}
	}
	sees("unfiled, the worker's team", front, true)
	sees("unfiled, the export team", mate, false)
	sees("unfiled, the head of the company", all, true)

	// A person files to a customer they see.
	file := evdapi.FileMail{IdempotencyKey: w.key(), MessageID: v.MessageID, ExpectedVersion: 1, CustomerID: "customer.e"}
	_, err := w.c.EVD.FileMail(front, file)
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/customer_id" {
		t.Fatalf("a customer the person does not see: %v", err)
	}
	file.IdempotencyKey = w.key()
	if _, err = w.c.EVD.FileMail(mate, file); code(err) != kernel.CodeNotFound || path(err) != "/args/message_id" {
		t.Fatalf("a message the person does not see: %v", err)
	}
	file.IdempotencyKey = w.key()
	_, err = w.c.EVD.FileMail(all, file)
	w.must(err)
	sees("filed, the customer's owner", export, true)
	sees("filed, the owner's team", mate, true)
	sees("filed, a colleague with own data scope", colleague, false)
	sees("filed, the worker's team", front, false)
	if got := w.message(export, "First contact"); got.OwnerActorID != "export.1" {
		t.Fatalf("owner %s", got.OwnerActorID)
	}
	spam := w.message(front, "Newsletter")
	_, err = w.c.EVD.DismissMail(front, evdapi.DismissMail{IdempotencyKey: w.key(), MessageID: spam.MessageID, ExpectedVersion: 1, Reason: "广告"})
	w.must(err)
	if got := w.message(front, "Newsletter"); got.Status != evdapi.MailDismissed || got.OwnerActorID != mailActor.ID || got.Filings[1].Basis != "person" {
		t.Fatalf("dismissed %+v", got)
	}

	// Another company.
	abroad := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "head.1"), Permissions: allPermissions, DataScope: "company"})
	sees("another company", abroad, false)
	if a, err := w.c.EVD.ListMailAccounts(abroad); err != nil || len(a.Accounts) != 0 {
		t.Fatalf("accounts of another company %+v %v", a, err)
	}
	for _, table := range []string{"mail_account", "mail_message", "mail_filing", "mail_message_raw", "mail_location", "mail_part"} {
		if a, b := w.count("company.A", "brant_evd."+table), w.count("company.B", "brant_evd."+table); a == 0 || b != 0 {
			t.Errorf("%s: %d rows in company.A, %d seen from company.B", table, a, b)
		}
	}

	// Who may do what.
	agent := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.1"), Permissions: append(slices.Clone(allPermissions), evdapi.MailWorkerPermissions...),
		DataScope: "company"})
	sees("an AI actor that may read", agent, true)
	_, err = w.c.EVD.FileMail(agent, evdapi.FileMail{IdempotencyKey: w.key(), MessageID: v.MessageID, ExpectedVersion: 2, CustomerID: "customer.e"})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.c.EVD.DismissMail(agent, evdapi.DismissMail{IdempotencyKey: w.key(), MessageID: v.MessageID, ExpectedVersion: 2, Reason: "x"})
	w.want(err, kernel.CodePermissionDenied)
	greedy := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "greedy"), Permissions: append(slices.Clone(allPermissions), evdapi.MailWorkerPermissions...),
		DataScope: "company"})
	reader := w.mailReader()
	for who, ctx := range map[string]context.Context{"an AI actor": agent, "a person": greedy} {
		_, e1 := w.c.EVD.ReceiveMail(ctx, evdapi.ReceivedMail{AccountRef: "office", Mailbox: "INBOX", UIDValidity: 1, UID: 99, ReceivedAt: received, Raw: []byte("Subject: forged\r\n\r\nx"), Size: 20})
		_, e2 := w.c.EVD.OpenMailAccount(ctx, evdapi.OpenMailAccount{AccountRef: "mine", Address: "me@brant.example", Sends: true})
		_, e3 := w.c.EVD.BeginSending(ctx, "office")
		_, e4 := w.c.EVD.SettleSending(ctx, evdapi.SendingResult{MailID: "mail.1", OperationID: "op", Outcome: evdapi.MailSent})
		_, e5 := w.c.EVD.MailPosition(ctx, "office", "INBOX", 1)
		for i, err := range []error{e1, e2, e3, e4, e5} {
			if code(err) != kernel.CodePermissionDenied {
				t.Errorf("%s, worker command %d: %v", who, i, err)
			}
		}
	}
	_, err = w.c.EVD.FileMail(reader, evdapi.FileMail{IdempotencyKey: w.key(), MessageID: v.MessageID, ExpectedVersion: 2, CustomerID: "customer.e"})
	w.want(err, kernel.CodePermissionDenied)
	blind := w.actor("blind", "source.register")
	_, err = w.c.EVD.ListMailMessages(blind, evdapi.MailMessageQuery{})
	w.want(err, kernel.CodePermissionDenied)
}

// The chain of WBS S7-07: a customer's mail → EVD's four layers of a source and its files → an RFQ
// draft that cites them. The buyer's message with the inquiry as a text file is archived and filed to
// customer.1. The agent's task starts from the file exactly as from an uploaded one (Q01.upload.v0.1):
// it registers the extract and drafts the RFQ, each field placed in the file. A person does the same
// with the message's own text beside it: the RFQ cites the email_text source and the extract. Nothing
// but the archive names a mail: no second way into an RFQ exists.
func TestACustomersMailBecomesAnRfqDraft(t *testing.T) {
	w := newAgentWorld(t, false)
	w.mailContact(w.author, "contact.mail", "customer.1", "evidence", buyerAddress)
	p := w.mailAccount("trade")
	inquiry := g2Inquiry("S7-07", 0)
	p.arrive(letter(heading("inq@acme.example", buyerAddress, "Inquiry"), "Please quote sku.1, 120 PCS, see the file.", enclosure{"inquiry.txt", evdapi.MimeText, []byte(inquiry)}))
	v := w.message(w.clerk, "Inquiry")
	if v.CustomerID != "customer.1" || len(v.Parts) != 2 || v.Parts[1].Outcome != "archived" {
		t.Fatalf("message %+v", v)
	}
	body, file := v.Parts[0].SourceID, v.Parts[1].FileID

	m := model.NewScripted("scripted-q01-v1", calls(registerExtractCall("c1", "src.mail.agent", file)), calls(rfqDraftCall("c2", "rfq.mail.agent", "src.mail.agent")), done("已起草。"))
	r := w.runner(m)
	w.sourcedTask("task.mail", tskapi.Target{RfqID: "rfq.mail.agent", CustomerID: "customer.1"}, tskapi.SourceRef{Kind: tskapi.SourceFile, ID: file}, bundleRef(r),
		evdapi.CommandRegisterSource, inqapi.CommandSaveRfq)
	if res := w.turnOn(r, "task.mail"); !res.Verified || len(res.Refusals) != 0 || len(res.Receipts) != 2 || res.Receipts[1].Stage != execution.Verified || m.Remaining() != 0 {
		t.Fatalf("the agent's turn %+v, %d steps left", res, m.Remaining())
	}
	rfq, err := w.c.INQ.GetRfq(w.clerk, "rfq.mail.agent")
	w.must(err)
	if len(rfq.Lines) != 1 || rfq.Lines[0].ProposedBy.ID != agentID || rfq.Lines[0].Quantity != "120" || len(rfq.Lines[0].Locators) != 3 || !slices.Equal(rfq.SourceIDs, []string{"src.mail.agent"}) {
		t.Fatalf("the agent's draft %+v", rfq)
	}
	extract, err := w.c.EVD.GetSource(w.clerk, "src.mail.agent")
	w.must(err)
	if extract.Extract == nil || extract.Extract.FileID != file || extract.ContentText+"\n" != inquiry && extract.ContentText != inquiry {
		t.Fatalf("the extract of the mail's file %+v", extract)
	}

	_, err = w.extract(w.clerk, "src.mail.clerk", file)
	w.must(err)
	_, err = w.c.INQ.SaveRfq(w.clerk, inqapi.SaveRfq{IdempotencyKey: w.key(), RfqID: "rfq.mail.clerk", CustomerID: "customer.1", ContactID: "contact.mail",
		SourceIDs: []string{body, "src.mail.clerk"}, Lines: []inqapi.RfqLine{{LineID: "L1", SkuID: "sku.1", Quantity: "120", UOM: "PCS", SourceID: "src.mail.clerk", Locator: "line 3",
			Locators: []inqapi.FieldLocator{{Field: "quantity", Locator: "3:16", Quote: "120"}}}, {LineID: "L2", SkuID: "sku.1", Quantity: "120", UOM: "PCS", SourceID: body, Locator: "line 1"}}})
	w.must(err)
	rfq, err = w.c.INQ.GetRfq(w.clerk, "rfq.mail.clerk")
	w.must(err)
	if !slices.Equal(rfq.SourceIDs, []string{body, "src.mail.clerk"}) || rfq.Lines[1].SourceID != body || rfq.ContactID != "contact.mail" {
		t.Fatalf("the clerk's draft %+v", rfq)
	}
}
