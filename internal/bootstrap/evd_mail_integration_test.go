//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/ingest/ingesttest"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Mail that comes in, on PostgreSQL 16 (WBS S7-07; tactical model EVD-AGG-MailMessage,
// SM-EVD-MAIL-MESSAGE, EVD-INV-002; Context Map R94 PTY→EVD, R95 POL→EVD, MD-05), through the assembled
// worker and an IMAP server in the test's process (evd_mail_fixture_integration_test.go).

// EVD-INV-002, R94: a message from the contact of one customer is archived as evidence and filed to
// the customer, whose owner it belongs to from then on: its text is an email_text source that names
// the channel, the Message-ID and the author it claims, its XLSX and PDF files are business files
// byte for byte, the picture is refused by its type and said so, and the message itself is kept as
// the server gave it. What a header says of SPF and DKIM is given as that header's words. The server's
// copy stays unread. A message from before the first day is left alone, a second pass finds nothing
// new, and no event holds an address, a subject or a text.
func TestMailBecomesEvidence(t *testing.T) {
	w := newWorld(t)
	clerk := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "clerk.1"), Permissions: allPermissions,
		DataScope: "team", Team: "sales"})
	w.source(clerk, "src.1", "合成核实资料")
	w.party(clerk, "customer.1", true, "src.1")
	w.mailContact(clerk, "contact.1", "customer.1", "src.1", "Buyer@ACME.example", "office@acme.example")
	p := w.mailAccount("front")
	p.imap.Deliver(t, "INBOX", letter(heading("old@acme.example", buyerAddress, "上个月的邮件"), "旧邮件"), time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC))
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 40)...)
	raw := letter(heading("inquiry-1@acme.example", mime.BEncoding.Encode("utf-8", "王小姐")+" <"+buyerAddress+">", "询价 120 件",
		"Authentication-Results: mx.brant.example; spf=pass smtp.mailfrom=acme.example; dkim=fail header.d=acme.example"),
		"您好，\r\n请报价：120 件 sku.1。\r\n", enclosure{"询价单.xlsx", evdapi.MimeXLSX, inquiryWorkbook()},
		enclosure{"rfq.pdf", evdapi.MimePDF, inquiryPDF()}, enclosure{"logo.png", "image/png", png})
	files, sources := w.count("company.A", "brant_evd.business_file"), w.count("company.A", "brant_evd.source_origin")
	p.arrive(raw)

	if l := w.messages(clerk, evdapi.MailMessageQuery{}); len(l) != 1 || l[0].Subject != "询价 120 件" || l[0].Archived != 3 || l[0].Refused != 1 || l[0].Report {
		t.Fatalf("messages %+v", l)
	}
	v := w.message(clerk, "询价")
	if v.Status != evdapi.MailFiled || v.CustomerID != "customer.1" || v.Object != nil || v.OwnerActorID != "clerk.1" || v.RowVersion != 1 || v.Suggestion != nil ||
		v.Sender != (evdapi.MailAddress{Name: "王小姐", Address: buyerAddress}) || v.HeaderID != "inquiry-1@acme.example" ||
		!v.StatedAt.Equal(received) || !v.ReceivedAt.Equal(received) || v.AccountRef != "office" || v.SizeBytes != int64(len(raw)) ||
		!slices.Equal(v.To, []evdapi.MailAddress{{Name: "Sales", Address: officeAddress}}) || v.Text != "您好，\n请报价：120 件 sku.1。\n" || v.FromHTML {
		t.Fatalf("message %+v", v)
	}
	if a := v.Authentication; a == nil || *a != (evdapi.MailAuthentication{StatedBy: "mx.brant.example", SPF: "pass", DKIM: "fail"}) {
		t.Fatalf("authentication %+v", a)
	}
	if len(v.Filings) != 1 || v.Filings[0].Basis != "sender" || v.Filings[0].ContactID != "contact.1" || v.Filings[0].FiledBy != mailActor ||
		v.Filings[0].AuthorityEpoch < 1 {
		t.Fatalf("filings %+v", v.Filings)
	}
	if len(v.Parts) != 4 || v.Parts[0].Kind != "body" || v.Parts[0].SourceID == "" || v.Parts[3].Outcome != "refused" || v.Parts[3].Reason != "type" ||
		v.Parts[3].Name != "logo.png" || v.Parts[3].FileID != "" || !strings.Contains(v.Parts[3].Detail, "image/png") {
		t.Fatalf("parts %+v", v.Parts)
	}
	src, err := w.c.EVD.GetSource(clerk, v.Parts[0].SourceID)
	w.must(err)
	if src.SourceKind != evdapi.KindEmailText || src.Provider != "imap" || src.AccountRef != "office" || src.ExternalMessageID != "inquiry-1@acme.example" ||
		src.AuthorClaim != "王小姐 <"+buyerAddress+">" || src.ContentText != v.Text || len(src.Imports) != 1 || src.Imports[0].Actor != mailActor {
		t.Fatalf("source %+v", src)
	}
	for i, want := range []enclosure{{"询价单.xlsx", evdapi.MimeXLSX, inquiryWorkbook()}, {"rfq.pdf", evdapi.MimePDF, inquiryPDF()}} {
		x := v.Parts[i+1]
		f, err := w.c.EVD.GetFile(clerk, x.FileID)
		w.must(err)
		if x.Outcome != "archived" || f.FileName != want.name || f.MimeType != want.mime || !bytes.Equal(f.Content, want.content) || x.SizeBytes != int64(len(want.content)) {
			t.Fatalf("file %d: part %+v, file %s %s %s", i, x, f.FileID, f.FileName, f.MimeType)
		}
	}
	kept, err := w.c.EVD.GetRawMail(clerk, v.MessageID)
	w.must(err)
	if !bytes.Equal(kept.Content, raw) || kept.SHA256 != sha256Hex(string(raw)) || v.RawSHA256 != kept.SHA256 {
		t.Fatalf("raw message %d bytes %s, want %d", len(kept.Content), kept.SHA256, len(raw))
	}

	w.must(p.worker().Receive(context.Background()))
	p.imap.Untouched(t, "INBOX", 2)
	if w.count("company.A", "brant_evd.mail_message") != 1 || w.count("company.A", "brant_evd.business_file") != files+2 ||
		w.count("company.A", "brant_evd.source_origin") != sources+1 {
		t.Fatal("a second pass archived something again, or the old message")
	}
	if got := w.evdAudit(evdapi.CommandReceiveMail, "succeeded"); !slices.Equal(got, []string{v.MessageID + " " + mailActor.ID}) {
		t.Fatalf("EVD audits %v", got)
	}
	if got := w.mailEvents(evdapi.EventMailReceived); len(got) != 1 || got[0].Payload["message_id"] != v.MessageID || got[0].Payload["customer_id"] != "customer.1" ||
		got[0].Payload["status"] != "filed" {
		t.Fatalf("events %+v", got)
	}
	for _, e := range w.events("company.A", evdapi.Source) {
		b, _ := json.Marshal(e.Payload)
		if s := string(b); strings.Contains(s, "acme") || strings.Contains(s, "询价") || strings.Contains(s, "brant.example") || strings.Contains(s, "王") {
			t.Fatalf("event %s holds what the message says: %s", e.Type, s)
		}
	}
	if s := p.log.String(); strings.Contains(s, "acme") || strings.Contains(s, "询价") || !strings.Contains(s, v.MessageID) {
		t.Fatalf("log %s", s)
	}
}

// stopping is EVD for a worker that stops at the at-th message it hands over: before EVD has it, or
// after EVD archived it and before the worker knows.
type stopping struct {
	evdapi.MailWorker
	at    int
	after bool
}

var errStopped = errors.New("the worker stopped")

func (s *stopping) ReceiveMail(ctx context.Context, m evdapi.ReceivedMail) (evdapi.Receipt, error) {
	if s.at--; s.at == 0 && !s.after {
		return evdapi.Receipt{}, errStopped
	}
	r, err := s.MailWorker.ReceiveMail(ctx, m)
	if s.at == 0 && err == nil {
		err = errStopped
	}
	return r, err
}

// meeting has two workers hand over each message at the same moment, and counts what each archived.
type meeting struct {
	evdapi.MailWorker
	at    chan struct{}
	count *int
}

func (m meeting) ReceiveMail(ctx context.Context, x evdapi.ReceivedMail) (evdapi.Receipt, error) {
	select {
	case m.at <- struct{}{}:
	case <-m.at:
	}
	r, err := m.MailWorker.ReceiveMail(ctx, x)
	if err == nil && !r.Replayed {
		*m.count++
	}
	return r, err
}

// EVD-INV-002: a message is archived once. A worker that stops between fetching a message and its
// archive leaves nothing of it, and the next pass begins with it; one that stops after the archive,
// before it knows, does not archive it again. Two workers with connections and databases of their own
// that hand over the same messages at the same moments archive each once. A server that numbers the
// mailbox anew (another UIDVALIDITY) and a copy of a message in another mailbox are found as what
// they are: new places of known messages. The places are kept.
func TestAMessageIsArchivedOnce(t *testing.T) {
	w := newWorld(t)
	reader := w.mailReader()
	p := w.mailAccount("")
	ctx := context.Background()
	var all [][]byte
	for i := range 12 {
		all = append(all, letter(heading(fmt.Sprintf("m-%d@acme.example", i), buyerAddress, fmt.Sprintf("Message %02d.", i)), fmt.Sprintf("Text %d", i),
			enclosure{"note.txt", evdapi.MimeText, []byte(fmt.Sprintf("Note %d", i))}))
	}
	p.deliver(all...)
	holds := func(what string, messages, places int) {
		t.Helper()
		for table, want := range map[string]int{"mail_message": messages, "mail_message_raw": messages, "mail_filing": messages, "business_file": messages,
			"source_origin": messages, "mail_part": 2 * messages, "mail_location": places} {
			if got := w.count("company.A", "brant_evd."+table); got != want {
				t.Fatalf("%s: %d rows in %s, want %d", what, got, table, want)
			}
		}
		if got := len(w.mailEvents(evdapi.EventMailReceived)); got != messages {
			t.Fatalf("%s: %d events, want %d", what, got, messages)
		}
	}

	first := p.worker()
	real := first.Mail
	first.Mail = &stopping{MailWorker: real, at: 4}
	if err := first.Receive(ctx); !errors.Is(err, errStopped) {
		t.Fatalf("the pass of a worker that stops: %v", err)
	}
	holds("stopped before the archive", 3, 3)
	first.Mail = &stopping{MailWorker: real, at: 2, after: true}
	if err := first.Receive(ctx); !errors.Is(err, errStopped) {
		t.Fatalf("the pass of a worker that stops: %v", err)
	}
	holds("stopped after the archive", 5, 5)

	other, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: pgtest.AppDSN(t)})
	w.must(err)
	t.Cleanup(other.Close)
	c, err := other.Contexts()
	w.must(err)
	second := p.opened(c, p.config())
	var archived [2]int
	var errs [2]error
	at := make(chan struct{})
	var both sync.WaitGroup
	for i, wk := range []*struct {
		mail *evdapi.MailWorker
		pass func(context.Context) error
	}{{&first.Mail, first.Receive}, {&second.Mail, second.Receive}} {
		*wk.mail = meeting{MailWorker: *wk.mail, at: at, count: &archived[i]}
		both.Go(func() { errs[i] = wk.pass(ctx) })
	}
	both.Wait()
	if errs[0] != nil || errs[1] != nil || archived[0]+archived[1] != 7 {
		t.Fatalf("two workers archived %v: %v", archived, errs)
	}
	holds("two workers", 12, 12)

	p.imap.Renumber(t, "INBOX")
	next := letter(heading("m-12@acme.example", buyerAddress, "Message 12."), "Text 12", enclosure{"note.txt", evdapi.MimeText, []byte("Note 12")})
	p.arrive(append(slices.Clone(all), next)...)
	holds("another UIDVALIDITY", 13, 12+13)
	p.imap.Create(t, "Orders")
	p.imap.Deliver(t, "Orders", all[3], received)
	cfg := p.config()
	cfg.Mailbox = "Orders"
	w.must(p.opened(w.c, cfg).Receive(ctx))
	holds("a copy in another mailbox", 13, 12+13+1)
	if l := w.messages(reader, evdapi.MailMessageQuery{}); len(l) != 13 {
		t.Fatalf("%d messages in the list", len(l))
	}
}

// What of a message is not archived is recorded with the reason, and the message stays whole in the
// raw copy: a file beyond EVD's limit, an encrypted PDF and workbook, an empty file, an archive, a text
// file in another charset. What a sender declares does not decide: a PDF without a name or a type is
// archived as the PDF it is. A GBK text and an HTML text are read; a text in a charset nobody knows is
// refused and said so. Bytes that are no text, a message without a sender, a Message-ID or a date, and
// one larger than EVD keeps stop nothing: the message after them is archived. Of the one that is too
// large only the header is.
func TestWhatIsRefusedOfAMessageIsRecorded(t *testing.T) {
	w := newWorld(t)
	reader := w.mailReader()
	p := w.mailAccount("")
	ole := append([]byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), []byte("E\x00n\x00c\x00r\x00y\x00p\x00t\x00e\x00d\x00P\x00a\x00c\x00k\x00a\x00g\x00e\x00")...)
	sealed := ingesttest.PDF{Pages: []ingesttest.PDFPage{{Texts: []ingesttest.PDFText{{Font: "F1", Size: 12, X: 72, Y: 700, Text: "secret"}}}}, BadPassword: true}.Bytes()
	files := []enclosure{
		{"big.txt", evdapi.MimeText, bytes.Repeat([]byte("0123456789abcde\n"), 10<<20/16+1)},
		{"locked.pdf", evdapi.MimePDF, sealed},
		{"locked.xlsx", evdapi.MimeXLSX, ole},
		{"empty.txt", evdapi.MimeText, nil},
		{"all.zip", "application/zip", []byte("PK\x03\x04\x14\x00\x00\x00\x00\x00 a.txt")},
		{"gbk.txt", evdapi.MimeText, []byte("\xd1\xaf\xbc\xdb")},
		{"", "application/octet-stream", inquiryPDF()},
	}
	plain := func(id, subject, charset, body string) []byte {
		return []byte(strings.Join(heading(id, buyerAddress, subject), "\r\n") + "\r\nContent-Type: text/plain; charset=" + charset + "\r\n\r\n" + body)
	}
	huge := letter(heading("huge@acme.example", buyerAddress, "Huge"), "Too large", enclosure{"scan.pdf", evdapi.MimePDF, make([]byte, 20<<20)})
	if len(huge) <= evdapi.MaxStoredMailBytes {
		t.Fatalf("the huge message has %d bytes", len(huge))
	}
	p.arrive(
		letter(heading("files@acme.example", buyerAddress, "Files"), "See the files", files...),
		plain("gbk@acme.example", "Chinese", "gb2312", "\xd1\xaf\xbc\xdb 120 \xbc\xfe"),
		plain("unknown@acme.example", "Unknown", "x-nobody-9", "abc"),
		[]byte(strings.Join(heading("html@acme.example", buyerAddress, "Markup"), "\r\n")+"\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Quote <b>120</b> pcs</p><script>x()</script>"),
		[]byte("Subject: \x00bad \xff\xfe bytes\r\n\r\nA \xff\xfe C"),
		[]byte("Subject: Zero\r\n\r\nA\x00B"),
		huge,
		letter(heading("after@acme.example", buyerAddress, "After"), "Still read"),
	)
	if n := w.count("company.A", "brant_evd.mail_message"); n != 8 {
		t.Fatalf("%d messages archived of 8", n)
	}

	v := w.message(reader, "Files")
	raw, err := w.c.EVD.GetRawMail(reader, v.MessageID)
	w.must(err)
	var got []string
	for _, x := range v.Parts {
		if x.Reason != "" && x.Detail == "" {
			t.Errorf("part %s is refused without a detail", x.Name)
		}
		got = append(got, strings.TrimSuffix(x.Kind+" "+x.Name+" "+x.Outcome+" "+x.Reason, " "))
	}
	if want := []string{"body  archived", "attachment big.txt refused size", "attachment locked.pdf refused encrypted", "attachment locked.xlsx refused encrypted",
		"attachment empty.txt refused empty", "attachment all.zip refused type", "attachment gbk.txt refused charset", "attachment attachment-7.pdf archived"}; !slices.Equal(got, want) {
		t.Fatalf("parts\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !bytes.Contains(raw.Content, []byte(base64.StdEncoding.EncodeToString(ole)[:40])) {
		t.Fatal("a refused file is not in the raw message")
	}
	if v = w.message(reader, "Chinese"); v.Text != "询价 120 件" || v.FromHTML {
		t.Fatalf("GBK text %q", v.Text)
	}
	if v = w.message(reader, "Unknown"); v.Text != "" || len(v.Parts) != 1 || v.Parts[0].Reason != "charset" || v.Parts[0].Kind != "body" || v.Parts[0].SourceID != "" ||
		!strings.Contains(v.Parts[0].Detail, "x-nobody-9") {
		t.Fatalf("unknown charset %+v", v.Parts)
	}
	if v = w.message(reader, "Markup"); !v.FromHTML || !strings.Contains(v.Text, "Quote 120 pcs") || strings.Contains(v.Text, "x()") {
		t.Fatalf("HTML text %q", v.Text)
	}
	if v = w.message(reader, "bad"); v.Status != evdapi.MailUnfiled || v.HeaderID != "" || !v.StatedAt.IsZero() || v.Sender.Address != "" || v.Text != "" ||
		len(v.Parts) != 1 || v.Parts[0].Reason != "charset" {
		t.Fatalf("bytes that are no text %+v", v)
	}
	if v = w.message(reader, "Zero"); strings.Contains(v.Text, "\x00") || !strings.HasPrefix(v.Text, "A") || !strings.HasSuffix(v.Text, "B") || v.Parts[0].SourceID == "" {
		t.Fatalf("a text with a zero byte %q", v.Text)
	}
	if v = w.message(reader, "Huge"); v.RawSHA256 != "" || v.SizeBytes != int64(len(huge)) || v.HeaderID != "huge@acme.example" || v.Text != "" || len(v.Parts) != 1 ||
		v.Parts[0].Kind != "message" || v.Parts[0].Reason != "size" {
		t.Fatalf("a message that is too large %+v", v)
	}
	_, err = w.c.EVD.GetRawMail(reader, v.MessageID)
	w.want(err, kernel.CodeNotFound)
	if v = w.message(reader, "After"); v.Text != "Still read" {
		t.Fatalf("the message after %+v", v)
	}
	w.must(p.worker().Receive(context.Background()))
	if n := w.count("company.A", "brant_evd.mail_message"); n != 8 {
		t.Fatalf("a second pass: %d messages", n)
	}
}

// A Message-ID is what a message says: another message that uses a known one is archived as what it
// is, with its own text in the raw copy, and its text does not take the place of the first one's
// source (SOURCE_IDENTITY_CONFLICT is recorded on the part). The message found again under its own
// Message-ID and text in another account of the company is archived for that account too.
func TestAnotherTextUnderAKnownMessageIDIsKeptApart(t *testing.T) {
	w := newWorld(t)
	reader := w.mailReader()
	p := w.mailAccount("")
	one, two := letter(heading("same@acme.example", buyerAddress, "One."), "Price 8.00"), letter(heading("same@acme.example", "other@evil.example", "Two."), "Price 9.00")
	p.arrive(one, two)
	a, b := w.message(reader, "One."), w.message(reader, "Two.")
	if a.Text != "Price 8.00" || a.Parts[0].Outcome != "archived" || b.Text != "" || b.Parts[0].Outcome != "refused" || b.Parts[0].Reason != "conflict" ||
		a.HeaderID != b.HeaderID || a.MessageID == b.MessageID {
		t.Fatalf("first %+v\nsecond %+v", a.Parts, b.Parts)
	}
	src, err := w.c.EVD.GetSource(reader, a.Parts[0].SourceID)
	w.must(err)
	if src.ContentText != "Price 8.00" || src.AuthorClaim != buyerAddress || len(src.Imports) != 1 {
		t.Fatalf("source %+v", src)
	}
	if raw, err := w.c.EVD.GetRawMail(reader, b.MessageID); err != nil || !bytes.Equal(raw.Content, two) {
		t.Fatalf("the second message is not kept: %v", err)
	}

	p.imap.Create(t, "Second")
	p.imap.Deliver(t, "Second", one, received)
	cfg := p.config()
	cfg.AccountRef, cfg.Address, cfg.Mailbox, cfg.SMTP = "export", "export@brant.example", "Second", ""
	w.must(p.opened(w.c, cfg).Receive(context.Background()))
	if l := w.messages(reader, evdapi.MailMessageQuery{Search: "One."}); len(l) != 2 || l[0].AccountRef == l[1].AccountRef || l[0].Archived != 1 || l[1].Archived != 1 {
		t.Fatalf("the message in two accounts %+v", l)
	}
	accounts, err := w.c.EVD.ListMailAccounts(reader)
	w.must(err)
	if len(accounts.Accounts) != 2 || accounts.Accounts[0].AccountRef != "export" || accounts.Accounts[0].Sends || !accounts.Accounts[0].Receives ||
		!accounts.Accounts[1].Sends || accounts.Accounts[1].Address != officeAddress {
		t.Fatalf("accounts %+v", accounts)
	}
	// A label belongs to one mailbox for good.
	cfg.AccountRef = "office"
	wk, err := w.c.MailWorker(cfg, secrets)
	w.must(err)
	if err = wk.Open(context.Background()); code(err) != evdapi.CodeBusinessKeyConflict || path(err) != "/args/address" {
		t.Fatalf("another mailbox under a known label: %v", err)
	}
}
