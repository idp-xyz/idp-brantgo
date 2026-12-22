//go:build integration

package bootstrap_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/mail/mailtest"
)

// S7-07 over HTTP, on PostgreSQL 16: a sales clerk of the quotation's team, with the permissions of the role
// template alone, takes every step of mail — finds the document that is in force, prepares, releases,
// reconciles, cancels, files and dismisses — and reads what became of it. Every answer of the reads of mail
// and of the two dispatch reads of a quotation satisfies its schema in the OpenAPI document, and every
// member the schema names was in one of them. A filter that is not there or holds something else is refused by
// name; what the clerk does not see is answered as what does not exist; and an AI actor's token is refused at
// the transport, before the body is read.
func TestMailOverHTTP(t *testing.T) {
	w := newMailedWorld(t)
	w.mailContact(w.author, "contact.other", "customer.1", "evidence", "shared@acme.example")
	w.party(w.author, "customer.2", true, "evidence")
	w.mailContact(w.author, "contact.2", "customer.2", "evidence", "shared@acme.example")
	w.imap.Create(t, "Sent")
	cfg := w.config()
	cfg.SentMailbox = "Sent"
	wk := w.opened(w.c, cfg)
	scope := w.scope("company.A")
	w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("human", "clerk"), Permissions: templatePermissions(t, "sales_clerk"), DataScope: "team", Team: "trade"})
	w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("human", "clerk.other"), Permissions: templatePermissions(t, "sales_clerk"), DataScope: "own", Team: "trade"})

	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	caller := func(id, kind string) *client {
		return &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", id, kind)}
	}
	clerk := caller("clerk", "human")
	p := newSchemaProbe(t, clerk)
	const evd, quotes = "/api/brant/v1/evd", "/api/brant/v1/trd/quotes"
	do := func(command string, args map[string]any) map[string]any {
		t.Helper()
		return clerk.command("evd", evdapi.Contract, command, args)
	}
	about := map[string]any{"type": "quote", "id": "quote.1", "revision": 1}

	// Prepared with the document the read offers, released, sent, and returned to us.
	offered := p.get(evd+"/mail_documents/{object_type}/{object_id}", evd+"/mail_documents/quote/quote.1?object_revision=1")["documents"].([]any)[0].(map[string]any)
	if offered["in_force"] != true || offered["file_id"] != w.offer {
		t.Fatalf("offered %v", offered)
	}
	prepare := func(id string) {
		t.Helper()
		r := do("mail.prepare", map[string]any{"mail_id": id, "account_ref": "office", "to": []string{buyerAddress}, "cc": []string{"boss@acme.example"}, "subject": "报价单 " + w.formal.Number,
			"body": "您好，\n附件为报价单。", "attachments": []any{map[string]any{"file_id": offered["file_id"]}}, "object": about})
		if r["status"] != "prepared" || r["object_id"] != id || r["row_version"] != 1.0 {
			t.Fatalf("prepared %v", r)
		}
	}
	send := func(id string, expected int) {
		t.Helper()
		if r := do("mail.send", map[string]any{"mail_id": id, "expected_version": expected}); r["status"] != "released" {
			t.Fatalf("released %v", r)
		}
		w.sendAll(wk)
	}
	prepare("mail.sent")
	send("mail.sent", 1)
	prepare("mail.refused")
	w.smtp.RefuseRecipient("boss@acme.example", 550, "5.1.1 No such user")
	send("mail.refused", 1)
	w.smtp.RefuseRecipient("boss@acme.example", 0, "")
	if r := do("mail.cancel", map[string]any{"mail_id": "mail.refused", "expected_version": 4, "reason": "地址有误"}); r["status"] != "cancelled" {
		t.Fatalf("cancelled %v", r)
	}
	prepare("mail.unknown")
	w.smtp.BreakNext(mailtest.BreakAnswer)
	send("mail.unknown", 1)
	w.imap.Deliver(t, "Sent", w.smtp.Received()[1].Raw, time.Now())
	w.sendAll(w.opened(w.c, cfg))
	status, refused := clerk.try("evd", evdapi.Contract, "mail.reconcile", map[string]any{"mail_id": "mail.unknown", "expected_version": 5, "outcome": "not_delivered", "evidence": "客户说没有"})
	if status != http.StatusUnprocessableEntity || refused["code"] != "INVALID_STATE" {
		t.Fatalf("not delivered against the copy: %d %v", status, refused)
	}
	if r := do("mail.reconcile", map[string]any{"mail_id": "mail.unknown", "expected_version": 5, "outcome": "delivered", "evidence": "发件箱有副本"}); r["status"] != "sent" {
		t.Fatalf("reconciled %v", r)
	}
	prepare("mail.waiting")
	lost := map[string]any{"contract": evdapi.Contract, "command": "mail.send", "idempotency_key": "http.lost", "args": map[string]any{"mail_id": "mail.waiting", "expected_version": 1}}
	for _, want := range []string{"not_committed", "committed"} { // before the command and after it, asked by who lost the answer
		status, found := clerk.do("POST", evd+"/commands/mail.send/reconcile", lost)
		if receipt, _ := found["receipt"].(map[string]any); status != http.StatusOK || found["state"] != want || want == "committed" && receipt["status"] != "released" {
			t.Fatalf("what became of a release: %d %v, want %s", status, found, want)
		}
		if want == "not_committed" {
			if status, r := clerk.do("POST", evd+"/commands/mail.send", lost); status != http.StatusOK || r["status"] != "released" {
				t.Fatalf("released %d %v", status, r)
			}
		}
	}
	if r := do("mail.cancel", map[string]any{"mail_id": "mail.waiting", "expected_version": 2, "reason": "暂缓"}); r["status"] != "cancelled" {
		t.Fatalf("cancelled before the worker took it: %v", r)
	}
	prepare("mail.last")

	// What comes in: the return, an order with a file and one that is refused, and a stranger's page of HTML.
	sent := w.outgoing("mail.sent")
	w.deliver(deliveryReport("dsn-1@mx.acme.example", sent.HeaderID, "boss@acme.example"),
		letter(heading("order@acme.example", "Bo Buyer <"+buyerAddress+">", "Order on "+w.formal.Number, "Cc: Boss <boss@acme.example>", "In-Reply-To: <"+sent.HeaderID+">",
			"References: <first@acme.example> <"+sent.HeaderID+">", "Authentication-Results: mx.brant.example; spf=pass smtp.mailfrom=acme.example; dkim=pass header.d=acme.example; dmarc=pass"),
			"We order. \x00", enclosure{"po.txt", evdapi.MimeText, []byte("PO 1")}, enclosure{"drawings.zip", "application/zip", []byte("PK\x03\x04 not a workbook")}),
		[]byte(strings.Join(heading("page@acme.example", "shared@acme.example", "Your offer "+w.formal.Number, "MIME-Version: 1.0", "Content-Type: text/html; charset=utf-8"), "\r\n")+
			"\r\n\r\n<p>Is it still valid?</p>"),
		letter(heading("ad@else.example", "ad@else.example", "Cheap parcels"), "Buy now."))
	w.must(wk.Receive(t.Context()))
	ids := map[string]string{}
	for _, m := range p.get(evd+"/mail_messages", evd+"/mail_messages")["messages"].([]any) {
		m := m.(map[string]any)
		ids[strings.Fields(m["subject"].(string))[0]] = m["message_id"].(string)
	}
	if len(ids) != 4 {
		t.Fatalf("messages %v", ids)
	}
	if v := p.get(evd+"/mail_messages/{id}", evd+"/mail_messages/"+ids["Your"]); v["status"] != "unfiled" || v["from_html"] != true || len(v["suggestion"].(map[string]any)["customers"].([]any)) != 2 {
		t.Fatalf("unfiled %v", v)
	}
	if r := do("mail.file", map[string]any{"message_id": ids["Your"], "expected_version": 1, "customer_id": "customer.1", "object_number": w.formal.Number, "reason": "电话确认是一号客户"}); r["status"] != "filed" || r["row_version"] != 2.0 {
		t.Fatalf("filed %v", r)
	}
	if r := do("mail.file", map[string]any{"message_id": ids["Order"], "expected_version": 1, "customer_id": "customer.1", "object": about}); r["status"] != "filed" {
		t.Fatalf("filed %v", r)
	}
	if r := do("mail.dismiss", map[string]any{"message_id": ids["Cheap"], "expected_version": 1, "reason": "广告"}); r["status"] != "dismissed" {
		t.Fatalf("dismissed %v", r)
	}

	listsAnswer(t, p, map[string][]string{
		evd + "/mail_messages": {"", "?status=filed&customer_id=customer.1&object_type=quote&object_id=quote.1&sender=" + buyerAddress +
			"&from=2026-12-01T00:00:00.000000Z&until=2026-12-31T00:00:00.000000Z&q=order", "?status=dismissed", "?q=nothing", "?limit=1"},
		evd + "/outgoing_mails": {"", "?status=sent&object_type=quote&object_id=quote.1&recipient=" + strings.ToUpper(buyerAddress) + "&q=" + w.formal.Number, "?status=cancelled",
			"?q=nothing", "?limit=1"},
	})
	if l := p.get(evd+"/mail_messages", evd+"/mail_messages?sender="+buyerAddress)["messages"].([]any); len(l) != 1 || l[0].(map[string]any)["message_id"] != ids["Order"] {
		t.Errorf("from the buyer: %v", l)
	}
	if l := p.get(evd+"/outgoing_mails", evd+"/outgoing_mails?status=sent&recipient=boss@acme.example")["mails"].([]any); len(l) != 2 {
		t.Errorf("sent to the boss: %v", l)
	}
	_, err = w.c.TRD.RevokeApproval(w.reviewer, trdapi.RevokeApproval{IdempotencyKey: w.key(), QuoteID: "quote.1", ApprovalID: "approval.quote.1", ExpectedEffectivityVersion: 1,
		Reason: "成本有误", Evidence: w.proof})
	w.must(err)
	revision := quotes + "/{id}/revisions/{revision}"
	readsAnswer(t, p, map[string][]string{
		evd + "/mail_messages/{id}": {evd + "/mail_messages/" + ids["Order"], evd + "/mail_messages/" + ids["Your"], evd + "/mail_messages/" + ids["Cheap"],
			evd + "/mail_messages/" + ids["Undelivered"]},
		evd + "/mail_messages/{id}/raw":  {evd + "/mail_messages/" + ids["Order"] + "/raw"},
		evd + "/outgoing_mails/{id}":     {evd + "/outgoing_mails/mail.sent", evd + "/outgoing_mails/mail.refused", evd + "/outgoing_mails/mail.unknown", evd + "/outgoing_mails/mail.last"},
		evd + "/mail_accounts":           {evd + "/mail_accounts"},
		revision + "/dispatch_target":    {quotes + "/quote.1/revisions/1/dispatch_target"},
		revision + "/dispatch_preflight": {quotes + "/quote.1/revisions/1/dispatch_preflight"},
	})
	documents := evd + "/mail_documents/{object_type}/{object_id}"
	p.get(documents, evd+"/mail_documents/quote/quote.1?object_revision=1")
	if unmet := p.unmet(documents); !slices.Equal(unmet, []string{"documents[].language"}) { // a shipment document's
		t.Errorf("GET %s: its schema names %v, which no answer held", documents, unmet)
	}
	if d := p.get(revision+"/dispatch_target", quotes+"/quote.1/revisions/1/dispatch_target"); d["external_delivery"] != "sent" || len(d["mails"].([]any)) != 2 {
		t.Errorf("the quotation's page: %v", d)
	}
	raw, err := base64.StdEncoding.DecodeString(p.get(evd+"/mail_messages/{id}/raw", evd+"/mail_messages/"+ids["Cheap"]+"/raw")["content"].(string))
	if err != nil || !strings.HasSuffix(string(raw), "\r\n\r\nBuy now.") {
		t.Errorf("the message as it came: %q %v", raw, err)
	}

	for query, field := range map[string]string{"mail_messages?state=filed": "/state", "mail_messages?status=open": "/status", "mail_messages?object_id=quote.1": "/object_type",
		"mail_messages?sender=nobody": "/sender", "mail_messages?from=yesterday": "/from", "mail_messages?limit=1000": "/limit", "outgoing_mails?sender=x@y.example": "/sender",
		"outgoing_mails?status=filed": "/status", "outgoing_mails?object_type=rfq&object_id=1": "/object_type", "mail_documents/quote/quote.1": "/object_revision",
		"mail_documents/quote/quote.1?object_revision=x": "/object_revision", "mail_documents/rfq/1?object_revision=1": "/object_type"} {
		status, out := clerk.do("GET", evd+"/"+query, nil)
		fields, _ := out["field_errors"].([]any)
		if status != http.StatusUnprocessableEntity || out["code"] != "SCHEMA_INVALID" || len(fields) != 1 || fields[0].(map[string]any)["path"] != field {
			t.Errorf("GET %s: %d %v", query, status, out)
		}
	}
	unseenAsMissing(t, caller("clerk.other", "human"), [][2]string{
		{evd + "/mail_messages/" + ids["Order"], evd + "/mail_messages/none"},
		{evd + "/mail_messages/" + ids["Order"] + "/raw", evd + "/mail_messages/none/raw"},
		{evd + "/outgoing_mails/mail.sent", evd + "/outgoing_mails/none"},
		{evd + "/mail_documents/quote/quote.1?object_revision=1", evd + "/mail_documents/quote/none?object_revision=1"},
		{evd + "/mail_messages?object_type=quote&object_id=quote.1", evd + "/mail_messages?object_type=quote&object_id=none"},
	})

	w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("ai", "agent.mail"), Permissions: allPermissions, DataScope: "company"})
	agent := caller("agent.mail", "ai")
	for _, command := range []string{"mail.prepare", "mail.send", "mail.reconcile", "mail.cancel", "mail.file", "mail.dismiss"} {
		if status, out := agent.do("POST", evd+"/commands/"+command, "no command at all"); status != http.StatusForbidden || out["code"] != "PERMISSION_DENIED" {
			t.Errorf("%s with an AI actor's token: %d %v", command, status, out)
		}
	}
	if left := w.smtp.Received(); len(left) != 2 || slices.ContainsFunc(left, func(m mailtest.Received) bool { return m.From != officeAddress }) {
		t.Errorf("%d messages left", len(left))
	}
}
