//go:build integration

package bootstrap_test

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What a mail may carry, on PostgreSQL 16 (WBS S7-07; EVD-INV-003; Context Map R65 TRD→EVD, R96 FUL→EVD):
// files its sender sees, and of the formal documents only those of what the mail is about, in force.

// SM-EVD-OUTGOING-MAIL "prepared", "released": a clerk of the quotation's team attaches its formal document
// and a drawing. Refused at the attachment: the document of another quotation, a file of another team as one
// that does not exist, and files that together are larger than a mail; at the object, a quotation or a
// revision that is not there. With two accounts that send, the mail names one, and each worker sends its own
// account's mail only.
//
// Then the approval of the quotation is revoked. Nothing carries its document any more, at any step: not a
// new mail, not one that was prepared before, and the worker does not send the one that was released before:
// not_sent at the check, before anything was said to the server. The refusals name TRD's reason
// (DOCUMENT_NOT_IN_FORCE), the list of the quotation's documents tells it too, and a mail without the
// document still goes.
func TestAMailCarriesOnlyDocumentsInForce(t *testing.T) {
	w := newMailedWorld(t)
	_, another := w.quoted("quote.2")
	wk := w.worker()
	scope := w.scope("company.A")
	clerk := w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("human", "clerk.1"), Permissions: templatePermissions(t, "sales_clerk"), DataScope: "team", Team: "trade"})
	stranger := w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("human", "stranger"), Permissions: templatePermissions(t, "sales_clerk"), DataScope: "team", Team: "export"})
	for _, f := range []struct {
		ctx         context.Context
		id, content string
	}{{clerk, "drawing", "图纸 A-1"}, {stranger, "theirs", "另一团队的文件"}, {clerk, "big.1", strings.Repeat("a", 8<<20)}, {clerk, "big.2", strings.Repeat("b", 8<<20)}} {
		_, err := w.file(f.ctx, f.id, f.id+".txt", evdapi.MimeText, f.content, "")
		w.must(err)
	}
	carrying := func(ids ...string) func(*evdapi.PrepareMail) {
		return func(c *evdapi.PrepareMail) {
			c.Attachments = nil
			for _, id := range ids {
				c.Attachments = append(c.Attachments, evdapi.MailAttachment{FileID: id})
			}
		}
	}
	for name, x := range map[string]struct {
		change       func(*evdapi.PrepareMail)
		code         string
		path, reason string
	}{
		"another quotation's document": {carrying(w.offer, another), kernel.CodeReferenceInvalid, "/args/attachments/1/file_id", "quote quote.2 at revision 1"},
		"another team's file":          {carrying("theirs"), kernel.CodeNotFound, "/args/attachments/0/file_id", "No file the caller sees"},
		"no file":                      {carrying(w.offer, "nothing"), kernel.CodeNotFound, "/args/attachments/1/file_id", "No file the caller sees"},
		"larger than a mail":           {carrying("big.1", "big.2"), kernel.CodeInvalidKnownValue, "/args/attachments/1/file_id", "larger"},
		"no quotation":                 {func(c *evdapi.PrepareMail) { c.Object.ID = "quote.9" }, kernel.CodeReferenceInvalid, "/args/object/id", "No quotation"},
		"no revision":                  {func(c *evdapi.PrepareMail) { c.Object.Revision = 2 }, kernel.CodeReferenceInvalid, "/args/object/revision", "no such revision"},
		"no account":                   {func(c *evdapi.PrepareMail) { c.AccountRef = "export" }, evdapi.CodeExternalChannelNotConfigured, "/args/account_ref", "No account of this label"},
	} {
		cmd := w.mailCmd("mail.refused")
		x.change(&cmd)
		if _, err := w.c.EVD.PrepareMail(clerk, cmd); code(err) != x.code || path(err) != x.path || !strings.Contains(reason(err), x.reason) {
			t.Errorf("%s: %v at %s (%s)", name, err, path(err), reason(err))
		}
	}
	if n := w.count("company.A", "brant_evd.outgoing_mail"); n != 0 {
		t.Fatalf("%d mails of refused commands", n)
	}

	prepare := func(id string, change func(*evdapi.PrepareMail)) error {
		cmd := w.mailCmd(id)
		if change != nil {
			change(&cmd)
		}
		_, err := w.c.EVD.PrepareMail(clerk, cmd)
		return err
	}
	send := func(id string) error {
		_, err := w.c.EVD.SendMail(clerk, evdapi.SendMail{IdempotencyKey: w.key(), MailID: id, ExpectedVersion: 1})
		return err
	}
	w.must(prepare("mail.drawing", carrying(w.offer, "drawing")))
	if err := prepare("mail.drawing", nil); code(err) != evdapi.CodeBusinessKeyConflict || path(err) != "/args/mail_id" {
		t.Fatalf("a taken mail ID: %v", err)
	}
	w.must(send("mail.drawing"))
	w.sendAll(wk)
	if got := w.smtp.Received(); len(got) != 1 {
		t.Fatalf("%d messages", len(got))
	} else if parts := mail.Parse(got[0].Raw, mail.DefaultLimits).Parts; len(parts) != 2 || parts[1].Name != "drawing.txt" || string(parts[1].Content) != "图纸 A-1" {
		t.Fatalf("attached %+v", parts)
	}

	// A second account of the company that sends.
	cfg := w.config()
	cfg.AccountRef, cfg.Address, cfg.IMAP, cfg.Since = "export", "export@brant.example", "", ""
	exporter := w.opened(w.c, cfg)
	if err := prepare("mail.which", nil); code(err) != kernel.CodeSchemaInvalid || path(err) != "/args/account_ref" || !strings.Contains(reason(err), "export, office") {
		t.Fatalf("two accounts and none named: %v (%s)", err, reason(err))
	}
	office := func(c *evdapi.PrepareMail) { c.AccountRef = "office" }
	w.must(prepare("mail.export", func(c *evdapi.PrepareMail) { c.AccountRef = "export" }))
	w.must(send("mail.export"))
	w.sendAll(wk)
	if v := w.outgoing("mail.export"); v.Status != evdapi.MailReleased || v.From != "export@brant.example" {
		t.Fatalf("another account's mail %+v", v)
	}
	w.sendAll(exporter)
	if got := w.smtp.Received(); len(got) != 2 || got[1].From != "export@brant.example" || w.outgoing("mail.export").Status != evdapi.MailSent {
		t.Fatalf("%d messages", len(got))
	}

	w.must(prepare("mail.kept", office))
	w.must(prepare("mail.released", office))
	w.must(send("mail.released"))
	_, err := w.c.TRD.RevokeApproval(w.reviewer, trdapi.RevokeApproval{IdempotencyKey: w.key(), QuoteID: "quote.1", ApprovalID: "approval.quote.1",
		ExpectedEffectivityVersion: 1, Reason: "成本有误", Evidence: w.proof})
	w.must(err)
	p, err := w.c.TRD.DispatchPreflight(w.author, trdapi.DispatchQuery{QuoteID: "quote.1", BusinessRevision: 1})
	w.must(err)
	if p.Ready || len(p.Reasons) == 0 {
		t.Fatalf("preflight %+v", p)
	}
	for step, err := range map[string]error{"prepare": prepare("mail.late", office), "send": send("mail.kept")} {
		if code(err) != evdapi.CodeDocumentNotInForce || path(err) != "/args/attachments/0/file_id" || !strings.Contains(reason(err), p.Reasons[0].Code) {
			t.Errorf("%s: %v at %s (%s)", step, err, path(err), reason(err))
		}
	}
	sessions := w.smtp.Sessions()
	w.sendAll(wk)
	v := w.outgoing("mail.released")
	if a := v.Attempts[0]; v.Status != evdapi.MailNotSent || a.Outcome != evdapi.MailNotSent || a.Stage != "check" || !a.StartedAt.IsZero() ||
		!strings.HasPrefix(a.Detail, evdapi.CodeDocumentNotInForce+": ") || !strings.Contains(a.Detail, p.Reasons[0].Code) || w.smtp.Sessions() != sessions {
		t.Fatalf("a mail released before the revocation %+v", v)
	}
	docs, err := w.c.EVD.ListMailDocuments(clerk, evdapi.MailObjectRef{Type: evdapi.MailQuote, ID: "quote.1", Revision: 1})
	w.must(err)
	if len(docs.Documents) != 1 || docs.Documents[0].InForce || !strings.Contains(docs.Documents[0].Reason, p.Reasons[0].Code) {
		t.Fatalf("documents %+v", docs)
	}
	w.must(prepare("mail.words", func(c *evdapi.PrepareMail) {
		c.AccountRef, c.Attachments, c.Body = "office", nil, "报价作废，新报价随后寄出。"
	}))
	w.must(send("mail.words"))
	w.sendAll(wk)
	if got := w.smtp.Received(); len(got) != 3 || w.outgoing("mail.words").Status != evdapi.MailSent {
		t.Fatalf("%d messages", len(got))
	}
}

// formalFiling provisions EVD's consumer in company.A and returns what has it handle the events a source
// published since the last time.
func (w *world) formalFiling() (deliver func(source string), again func(source string)) {
	w.t.Helper()
	scope, subs := w.scope("company.A"), w.c.EVD.Subscriptions()
	_, err := w.platform.ProvisionInbox(context.Background(), scope, subs)
	w.must(err)
	ev := newOrderEvents(w.t, subs...)
	second, err := messaging.NewDispatcher(subs...)
	w.must(err)
	return func(source string) {
			w.t.Helper()
			ev.copyFrom(scope, source)
			ev.drain(ev.relay(5))
		}, func(source string) {
			w.t.Helper()
			for _, e := range newOrderEvents(w.t, subs...).copyFrom(scope, source) {
				w.must(second.Publish(context.Background(), e))
			}
		}
}

// R65, TRD-INV-020: a sales contract goes out by mail while it is of the order's current revision. The
// customer reduces the order after the mail with revision 1's contract was released: the worker does not
// send it. Revision 1's contract goes with no mail about revision 1, being out of force, nor with one about
// revision 2, being another revision's; revision 2's does. A customer who names the contract's number
// writes about the order.
func TestAnOrdersContractIsMailedAtItsCurrentRevision(t *testing.T) {
	d := newDocWorld(t, false)
	p := d.mailAccount("trade")
	filing, _ := d.formalFiling()
	wk := p.worker()
	id := d.activeOrder("quote.1").ObjectID
	contract := func(revision int64) (trdapi.OrderDocumentReceipt, string) {
		t.Helper()
		r, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(id, revision, d.getOrder(id).OrderHash, trdapi.DocumentSalesContract, d.plain, d.scSeq))
		d.must(err)
		filing(trdapi.Source)
		return r, d.formalFile(d.author, orderDoc(evdapi.FormalSalesContract, id, revision)).FileID
	}
	mailed := func(mailID string, revision int64, fileID string) error {
		_, err := d.c.EVD.PrepareMail(d.author, evdapi.PrepareMail{IdempotencyKey: d.key(), MailID: mailID, To: []string{buyerAddress}, Subject: "合同", Body: "请签署。",
			Attachments: []evdapi.MailAttachment{{FileID: fileID}}, Object: evdapi.MailObjectRef{Type: evdapi.MailOrder, ID: id, Revision: revision}})
		return err
	}
	release := func(mailID string) {
		t.Helper()
		_, err := d.c.EVD.SendMail(d.author, evdapi.SendMail{IdempotencyKey: d.key(), MailID: mailID, ExpectedVersion: 1})
		d.must(err)
	}
	status := func(mailID string) string {
		t.Helper()
		v, err := d.c.EVD.GetOutgoingMail(d.author, mailID)
		d.must(err)
		return v.Status + " " + strings.Join(attempts(v), "; ")
	}
	sc1, first := contract(1)
	d.must(mailed("mail.1", 1, first))
	release("mail.1")
	d.must(wk.Send(context.Background()))
	d.must(mailed("mail.2", 1, first))
	release("mail.2")
	am := d.approvedAmendment(id, "amendment.1", 1, d.getOrder(id).OrderHash, "100")
	_, err := d.c.TRD.ApplyAmendment(d.reviewer, d.applyCmd(id, "amendment.1", am.RowVersion))
	d.must(err)
	d.must(wk.Send(context.Background()))
	if one, two := status("mail.1"), status("mail.2"); one != "sent sent end 250" || two != "not_sent not_sent check 0" || len(p.smtp.Received()) != 1 {
		t.Fatalf("before the amendment %q, after it %q", one, two)
	}
	_, second := contract(2)
	if err = mailed("mail.3", 1, first); code(err) != evdapi.CodeDocumentNotInForce {
		t.Fatalf("revision 1's contract about revision 1: %v", err)
	}
	if err = mailed("mail.3", 2, first); code(err) != kernel.CodeReferenceInvalid || !strings.Contains(reason(err), "order "+id+" at revision 1") {
		t.Fatalf("revision 1's contract about revision 2: %v (%s)", err, reason(err))
	}
	if err = mailed("mail.3", 3, second); code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/object/revision" {
		t.Fatalf("a revision the order does not have: %v", err)
	}
	d.must(mailed("mail.3", 2, second))
	release("mail.3")
	d.must(wk.Send(context.Background()))
	if s := status("mail.3"); s != "sent sent end 250" || len(p.smtp.Received()) != 2 {
		t.Fatalf("revision 2's contract %q", s)
	}
	for revision, inForce := range map[int64]bool{1: false, 2: true} {
		docs, err := d.c.EVD.ListMailDocuments(d.author, evdapi.MailObjectRef{Type: evdapi.MailOrder, ID: id, Revision: revision})
		d.must(err)
		if len(docs.Documents) != 1 || docs.Documents[0].InForce != inForce || docs.Documents[0].Kind != evdapi.FormalSalesContract || docs.Documents[0].Number != sc1.Number {
			t.Errorf("documents of revision %d: %+v", revision, docs)
		}
	}
	p.arrive(letter(heading("signed@acme.example", buyerAddress, "Signed "+sc1.Number), "Attached soon."))
	m := d.message(d.author, "Signed "+sc1.Number)
	if m.Suggestion == nil || !slices.Equal(m.Suggestion.Objects, []evdapi.MailObject{{Type: evdapi.MailOrder, ID: id, Number: sc1.Number}}) {
		t.Fatalf("a message that names the contract %+v", m.Suggestion)
	}
}

// R96, FUL-INV-004, IG-08: the commercial invoice and the packing list FUL issues, here with an insurance
// policy as for every CIF sale, become business files of EVD, one for each language of the version, with the
// bytes FUL sealed and under the owner of the document set; a redelivered event files nothing more. The
// documentation clerk, with the permissions of the role template alone, mails them to the buyer. A new version
// of the invoice supersedes the first when it is issued: from then on the set offers the new one, and the first
// goes with no mail. Whoever sees a shipment sees its documents (owner 2026-12-22): its merchandiser, who does
// not own the set, finds the same files and mails them; another merchandiser finds neither. A quotation's
// document the merchandiser does not see is a file they do not see: nothing says what it holds.
func TestIssuedShipmentDocumentsAreFiledAndMailed(t *testing.T) {
	w := newFulInsWorld(t)
	person := func(id, role, dataScope, team string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), Permissions: templatePermissions(t, role),
			DataScope: authorizationScope(dataScope), Team: team})
	}
	w.docs = person("docs.1", "documentation", "company", "documents")
	p := w.mailAccount("trade")
	filing, again := w.formalFiling()
	wk := p.worker()
	w.shipment("shipment.1", "commitment.1", "50")
	ci, err := w.ful.PrepareShipmentDocument(w.docs, w.ciCmd("docs.1", "shipment.1", 0))
	w.must(err)
	pl, err := w.ful.PrepareShipmentDocument(w.docs, w.plCmd("docs.1", "shipment.1", 1))
	w.must(err)
	_, err = w.ful.RecordInsurance(w.docs, w.policyCmd("docs.1", "shipment.1", 2, "8602.00", "15.00")) // the issue names it too
	w.must(err)
	issue := func(expected int64) {
		t.Helper()
		_, err := w.ful.IssueShipmentDocuments(w.docs, fulapi.IssueShipmentDocuments{IdempotencyKey: w.key(), DocumentSetID: "docs.1", ExpectedVersion: expected})
		w.must(err)
		filing(fulapi.Source)
	}
	object := evdapi.MailObjectRef{Type: evdapi.MailShipmentDocumentSet, ID: "docs.1"}
	documents := func() []evdapi.MailDocument {
		t.Helper()
		l, err := w.c.EVD.ListMailDocuments(w.docs, object)
		w.must(err)
		return l.Documents
	}
	if l := documents(); len(l) != 0 {
		t.Fatalf("drafts are filed %+v", l)
	}
	issue(3)
	filed := documents()
	var got []string
	mailCmd := evdapi.PrepareMail{IdempotencyKey: w.key(), MailID: "mail.1", To: []string{buyerAddress}, Subject: "Shipping documents " + ci.Number, Body: "Please find attached.", Object: object}
	for _, x := range filed {
		got = append(got, x.Kind+" "+x.Language)
		f, err := w.c.EVD.GetFile(w.docs, x.FileID)
		w.must(err)
		number := map[string]string{fulapi.DocumentCommercialInvoice: ci.Number, fulapi.DocumentPackingList: pl.Number}[x.Kind]
		if string(f.Content) != w.rendition("docs.1", x.Kind, 1, x.Language) || x.Number != number || x.Version != 1 || !x.InForce || x.Reason != "" {
			t.Fatalf("filed %+v", x)
		}
		mailCmd.Attachments = append(mailCmd.Attachments, evdapi.MailAttachment{FileID: x.FileID})
	}
	slices.Sort(got)
	if want := []string{"commercial_invoice en", "commercial_invoice zh-CN", "packing_list en", "packing_list zh-CN"}; !slices.Equal(got, want) {
		t.Fatalf("filed %v", got)
	}
	again(fulapi.Source)
	if files, owned := w.count("company.A", "brant_evd.shipment_file"), w.count("company.A",
		"brant_evd.shipment_file JOIN brant_evd.business_file USING (tenant_id, company_id, file_id) WHERE owner_actor_id = 'docs.1' AND owner_team_id = 'documents'"); files != 4 || owned != 4 {
		t.Fatalf("after a redelivery %d files, %d of the document set's owner", files, owned)
	}

	_, err = w.c.EVD.PrepareMail(w.docs, mailCmd)
	w.must(err)
	_, err = w.c.EVD.SendMail(w.docs, evdapi.SendMail{IdempotencyKey: w.key(), MailID: "mail.1", ExpectedVersion: 1})
	w.must(err)
	w.must(wk.Send(context.Background()))
	left := p.smtp.Received()
	if len(left) != 1 {
		t.Fatalf("%d messages", len(left))
	}
	parts := mail.Parse(left[0].Raw, mail.DefaultLimits).Parts
	if len(parts) != 4 {
		t.Fatalf("%d attachments", len(parts))
	}
	for i, x := range filed {
		if parts[i].Name != x.FileName || string(parts[i].Content) != w.rendition("docs.1", x.Kind, 1, x.Language) {
			t.Errorf("attachment %d: %s of %d bytes", i, parts[i].Name, len(parts[i].Content))
		}
	}

	_, err = w.ful.PrepareShipmentDocument(w.docs, w.ciCmd("docs.1", "shipment.1", 4))
	w.must(err)
	if l := documents(); len(l) != 4 || slices.ContainsFunc(l, func(x evdapi.MailDocument) bool { return !x.InForce }) {
		t.Fatalf("a draft of version 2 puts version 1 out of force %+v", l)
	}
	issue(5)
	states := map[string]bool{}
	for _, x := range documents() {
		states[x.Kind+" "+x.Language+" "+strconvI(x.Version)] = x.InForce
	}
	if want := map[string]bool{"commercial_invoice en 2": true, "commercial_invoice zh-CN 2": true, "packing_list en 1": true, "packing_list zh-CN 1": true}; !maps.Equal(states, want) {
		t.Fatalf("in force %v", states)
	}
	mailCmd.IdempotencyKey, mailCmd.MailID = w.key(), "mail.2"
	if _, err = w.c.EVD.PrepareMail(w.docs, mailCmd); code(err) != evdapi.CodeDocumentNotInForce || !strings.Contains(reason(err), "superseded") {
		t.Fatalf("a superseded invoice: %v (%s)", err, reason(err))
	}
	p.arrive(letter(heading("docs@acme.example", buyerAddress, "Received "+pl.Number), "Thank you."))
	m := w.message(w.author, "Received "+pl.Number)
	if m.Suggestion == nil || !slices.Equal(m.Suggestion.Objects, []evdapi.MailObject{{Type: evdapi.MailShipmentDocumentSet, ID: "docs.1", Number: pl.Number}}) {
		t.Fatalf("a message that names the packing list %+v", m.Suggestion)
	}

	filing(trdapi.Source)
	quotation := w.formalFile(w.author, quoteDoc("quote.1", 1)).FileID
	mine, other := person("merch.1", "merchandiser", "own", ""), person("merch.2", "merchandiser", "own", "")
	seen, err := w.c.EVD.ListMailDocuments(mine, object)
	w.must(err)
	if !reflect.DeepEqual(seen.Documents, documents()) {
		t.Fatalf("the shipment's merchandiser finds %+v", seen.Documents)
	}
	if _, err = w.c.EVD.ListMailDocuments(other, object); code(err) != kernel.CodeNotFound {
		t.Fatalf("another merchandiser finds the documents: %v", err)
	}
	about := func(who context.Context, id string, files ...evdapi.MailAttachment) error {
		mailCmd.IdempotencyKey, mailCmd.MailID, mailCmd.Attachments = w.key(), id, files
		_, err := w.c.EVD.PrepareMail(who, mailCmd)
		return err
	}
	if err = about(mine, "mail.3", evdapi.MailAttachment{FileID: quotation}); code(err) != kernel.CodeNotFound || reason(err) != "No file the caller sees" {
		t.Fatalf("a quotation the merchandiser does not see: %v (%s)", err, reason(err))
	}
	invoice := evdapi.MailAttachment{FileID: seen.Documents[0].FileID}
	if err = about(other, "mail.4", invoice); code(err) != kernel.CodeReferenceInvalid {
		t.Fatalf("another merchandiser mails the documents: %v", err)
	}
	w.must(about(mine, "mail.5", invoice))
	_, err = w.c.EVD.SendMail(mine, evdapi.SendMail{IdempotencyKey: w.key(), MailID: "mail.5", ExpectedVersion: 1})
	w.must(err)
	w.must(wk.Send(context.Background()))
	if n := len(p.smtp.Received()); n != 2 {
		t.Fatalf("%d messages left", n)
	}
}
