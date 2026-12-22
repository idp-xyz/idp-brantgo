//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"mime"
	"sync"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/mail/mailtest"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/transport/mailworker"
)

// What the mail tests share (WBS S7-07): a company's mail account whose IMAP and SMTP servers run in
// the test's own process on loopback addresses (mailtest), the assembled mail worker
// (Contexts.MailWorker, as brant-worker -mail runs it) under the system actor brant-admin mail
// provisions, and messages as a customer's mail program writes them. No real mail provider was used:
// NOT VERIFIED for real ones.

const (
	officeAddress = "sales@brant.example"
	buyerAddress  = "buyer@acme.example"
)

// mailActor is the system actor the worker acts as.
var mailActor = kernel.ActorRef{Kind: kernel.ActorSystem, ID: mailworker.Actor}

// received is when the test server received the messages; the worker archives from 2026-12-01 on.
var received = time.Date(2026, 12, 10, 8, 5, 0, 0, time.UTC)

// post is the mail account "office" of company.A: its servers and what its workers logged.
type post struct {
	w    *world
	imap *mailtest.IMAP
	smtp *mailtest.SMTP
	log  *logText
}

// logText keeps what is written to it, by whatever goroutine.
type logText struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// mailAccount provisions the mail worker of company.A, whose unfiled messages belong to team, and starts the
// servers of its account.
func (w *world) mailAccount(team string) *post {
	w.t.Helper()
	_, err := w.platform.ProvisionMailWorker(context.Background(), w.tenant, "company.A", team)
	w.must(err)
	return &post{w: w, imap: mailtest.NewIMAP(w.t), smtp: mailtest.NewSMTP(w.t), log: &logText{}}
}

// config is the configuration of the account's worker: it reads INBOX and sends.
func (p *post) config() bootstrap.MailConfig {
	return bootstrap.MailConfig{Scope: p.w.tenant + "/company.A", AccountRef: "office", Address: officeAddress, IMAP: p.imap.URL, Mailbox: "INBOX",
		Since: "2026-12-01", SMTP: p.smtp.URL, Logger: slog.New(slog.NewTextHandler(p.log, &slog.HandlerOptions{Level: slog.LevelDebug}))}
}

// secrets is the environment of a worker: the account of the test servers, for both.
func secrets(name string) string {
	return map[string]string{"IDP_BRANT_MAIL_IMAP_USERNAME": mailtest.User, "IDP_BRANT_MAIL_IMAP_PASSWORD": mailtest.Password,
		"IDP_BRANT_MAIL_SMTP_USERNAME": mailtest.User, "IDP_BRANT_MAIL_SMTP_PASSWORD": mailtest.Password}[name]
}

// opened assembles a worker of cfg over c and has it open its account.
func (p *post) opened(c *bootstrap.Contexts, cfg bootstrap.MailConfig) *mailworker.Worker {
	p.w.t.Helper()
	wk, err := c.MailWorker(cfg, secrets)
	p.w.must(err)
	p.w.must(wk.Open(context.Background()))
	return wk
}

// worker is a worker of the account.
func (p *post) worker() *mailworker.Worker {
	p.w.t.Helper()
	return p.opened(p.w.c, p.config())
}

// deliver puts messages into INBOX, received a minute apart from received on.
func (p *post) deliver(raws ...[]byte) {
	p.w.t.Helper()
	for i, raw := range raws {
		p.imap.Deliver(p.w.t, "INBOX", raw, received.Add(time.Duration(i)*time.Minute))
	}
}

// arrive delivers messages and has a worker archive them.
func (p *post) arrive(raws ...[]byte) {
	p.w.t.Helper()
	p.deliver(raws...)
	p.w.must(p.worker().Receive(context.Background()))
}

// enclosure is a file a message carries.
type enclosure struct {
	name    string
	mime    string
	content []byte
}

// heading are the header lines of a message to the company.
func heading(id, from, subject string, more ...string) []string {
	return append([]string{"Message-ID: <" + id + ">", "Date: Thu, 10 Dec 2026 16:05:00 +0800", "From: " + from, "To: Sales <" + officeAddress + ">",
		"Subject: " + mime.BEncoding.Encode("utf-8", subject)}, more...)
}

// letter writes a message of header, text and files.
func letter(header []string, text string, files ...enclosure) []byte {
	var b bytes.Buffer
	for _, h := range header {
		b.WriteString(h + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	if len(files) == 0 {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n" + text)
		return b.Bytes()
	}
	b.WriteString("Content-Type: multipart/mixed; boundary=part\r\n\r\n--part\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + text)
	for _, f := range files {
		fmt.Fprintf(&b, "\r\n--part\r\nContent-Type: %s\r\nContent-Disposition: attachment; filename=%q\r\nContent-Transfer-Encoding: base64\r\n\r\n", f.mime, f.name)
		for enc := base64.StdEncoding.EncodeToString(f.content); len(enc) > 0; {
			n := min(76, len(enc))
			b.WriteString(enc[:n] + "\r\n")
			enc = enc[n:]
		}
	}
	b.WriteString("\r\n--part--\r\n")
	return b.Bytes()
}

// mailContact confirms contact id of a customer with mail addresses.
func (w *world) mailContact(ctx context.Context, id, party, evidence string, addresses ...string) {
	w.t.Helper()
	_, err := w.c.PTY.SaveContact(ctx, ptyapi.SaveContact{IdempotencyKey: w.key(), ContactID: id, Name: id, PartyID: party, Emails: addresses})
	w.must(err)
	_, err = w.c.PTY.ConfirmContact(ctx, ptyapi.ConfirmContact{IdempotencyKey: w.key(), ContactID: id, ExpectedVersion: 1, EvidenceIDs: []string{evidence}})
	w.must(err)
}

// provisioned is the request context of an actor of company.A that has its grant already.
func (w *world) provisioned(actor kernel.ActorRef) context.Context {
	w.t.Helper()
	ctx, err := identity.WithPrincipal(context.Background(), identity.Principal{Actor: actor, Scope: w.scope("company.A")})
	w.must(err)
	return ctx
}

// mailReader is a person who reads the mail of the whole company, filed or not.
func (w *world) mailReader() context.Context {
	return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "reader"), Permissions: []string{"evd.read"}, DataScope: "company"})
}

// messages are the messages ctx's actor sees, last received first.
func (w *world) messages(ctx context.Context, q evdapi.MailMessageQuery) []evdapi.MailMessageSummary {
	w.t.Helper()
	page, err := w.c.EVD.ListMailMessages(ctx, q)
	w.must(err)
	return page.Messages
}

// message is the one message of subject ctx's actor sees.
func (w *world) message(ctx context.Context, subject string) evdapi.MailMessageView {
	w.t.Helper()
	found := w.messages(ctx, evdapi.MailMessageQuery{Search: subject})
	if len(found) != 1 {
		w.t.Fatalf("%d messages of subject %q", len(found), subject)
	}
	v, err := w.c.EVD.GetMailMessage(ctx, found[0].MessageID)
	w.must(err)
	return v
}

// mailEvents are the events of type of company.A.
func (w *world) mailEvents(eventType string) []event {
	w.t.Helper()
	var out []event
	for _, e := range w.events("company.A", evdapi.Source) {
		if e.Type == eventType {
			out = append(out, e)
		}
	}
	return out
}
