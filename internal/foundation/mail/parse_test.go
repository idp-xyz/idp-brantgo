package mail

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// crlf returns s with the line ends of a message on the wire.
func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

const head = `From: "Buyer, Ana" <Ana.Buyer@Example.COM>
To: sales@brant.example
Message-ID: <m1@example.com>
Date: Mon, 02 Mar 2026 09:30:00 +0100
`

func gbk(t *testing.T, s string) string {
	t.Helper()
	b, err := simplifiedchinese.GBK.NewEncoder().String(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseText(t *testing.T) {
	latin, _ := charmap.Windows1252.NewEncoder().String("Prix: 12 € l’unité")
	b64 := base64.StdEncoding.EncodeToString
	for name, c := range map[string]struct {
		raw     string
		subject string
		text    string
		html    bool
		note    string
		refused string // reason
	}{
		"plain":                 {raw: "Subject: RFQ\n\nPlease quote\n100 pcs.\n", subject: "RFQ", text: "Please quote\n100 pcs.\n"},
		"GB2312 in Base64":      {raw: "Subject: =?gb2312?B?" + b64([]byte(gbk(t, "询价单"))) + "?=\nContent-Type: text/plain; charset=gb2312\nContent-Transfer-Encoding: base64\n\n" + b64([]byte(gbk(t, "请报价 M4 螺丝"))) + "\n", subject: "询价单", text: "请报价 M4 螺丝"},
		"Windows-1252":          {raw: "Subject: =?iso-8859-1?Q?Demande_d=E9but?=\nContent-Type: text/plain; charset=\"windows-1252\"\n\n" + latin, subject: "Demande début", text: "Prix: 12 € l’unité"},
		"quoted-printable":      {raw: "Subject: a\nContent-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: quoted-printable\n\nlong=\n line =E2=82=AC", subject: "a", text: "long line €"},
		"unknown character set": {raw: "Subject: =?x-martian?Q?abc?=\nContent-Type: text/plain; charset=x-martian\n\nabc", subject: "=?x-martian?Q?abc?=", refused: ReasonCharset},
		"eight bits, no set":    {raw: "Subject: a\n\n" + gbk(t, "询价"), subject: "a", refused: ReasonCharset},
		"broken UTF-8":          {raw: "Subject: a\nContent-Type: text/plain; charset=utf-8\n\nok \xff\xfe end", subject: "a", text: "ok \uFFFD end", note: "Shown as U+FFFD: 1 place(s) that are not readable as utf-8"},
		"unknown encoding":      {raw: "Subject: a\nContent-Transfer-Encoding: x-uuencode\n\nabc", subject: "a", refused: ReasonEncoding},
		"NUL":                   {raw: "Subject: a\n\nx\x00y", subject: "a", text: "x\uFFFDy", note: "Shown as U+FFFD: 1 place(s) that are not readable as us-ascii"},
		"HTML only": {raw: "Subject: a\nContent-Type: text/html; charset=utf-8\n\n<html><head><style>p{}</style><title>t</title><body><p>Dear all,</p><p>price <b>12</b>&nbsp;&euro;" +
			"</p><table><tr><td>M4</td><td>100</td></tr><tr><td>M5</td><td>200</td></tr></table><ul><li>one<li>two</ul>a<br>b<script>x()</script>", subject: "a",
			text: "Dear all,\nprice 12\u00a0€\nM4\t100\t\nM5\t200\t\n- one\n- two\na\nb", html: true},
		"no message": {raw: "", subject: ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := Parse([]byte(strings.ReplaceAll(head+c.raw, "\n", "\r\n")), DefaultLimits)
			if m.Subject != c.subject || m.Text != c.text || m.FromHTML != c.html {
				t.Errorf("subject %q, text %q (HTML %v)", m.Subject, m.Text, m.FromHTML)
			}
			if !strings.HasPrefix(m.TextNote, c.note) || c.note == "" && m.TextNote != "" {
				t.Errorf("note %q", m.TextNote)
			}
			switch {
			case c.refused == "" && len(m.Refused) != 0:
				t.Errorf("refused %+v", m.Refused)
			case c.refused != "" && (len(m.Refused) != 1 || m.Refused[0].Reason != c.refused || m.Refused[0].Path != "1"):
				t.Errorf("refused %+v, want one for %s", m.Refused, c.refused)
			}
			if m.MessageID != "m1@example.com" || len(m.From) != 1 || m.From[0] != (Address{Name: "Buyer, Ana", Address: "Ana.Buyer@example.com"}) ||
				!m.Date.Equal(time.Date(2026, 3, 2, 8, 30, 0, 0, time.UTC)) {
				t.Errorf("identity %q %+v %v", m.MessageID, m.From, m.Date)
			}
		})
	}
}

func TestParseHeader(t *testing.T) {
	m := Parse(crlf(`Received: from a by b
Authentication-Results: mx.brant.example (checked; here); spf=pass (sender IP is 192.0.2.1)
 smtp.mailfrom=example.com; dkim=fail (body; changed) header.d=example.com;
 dkim=pass header.d=other.example; dmarc=none
Authentication-Results: forged.example; spf=fail
From: broken list ana@example.com, <bo@EXAMPLE.com
To: Undisclosed recipients:;
Cc: c@example.com, "D" <d@example.com>
Message-ID: <a.b@[192.0.2.1]>
In-Reply-To: <x@y>
References: <r1@y> <r2@y>
 <r3@y>
Date: yesterday
this line is no field
Subject: folded
	line

text
`), DefaultLimits)
	if a := m.Authentication; a == nil || *a != (Authentication{StatedBy: "mx.brant.example", SPF: "pass", DKIM: "fail,pass", DMARC: "none"}) {
		t.Errorf("authentication %+v", a)
	}
	if !slices.Equal(m.From, []Address{{Address: "ana@example.com"}, {Address: "bo@example.com"}}) || len(m.To) != 0 ||
		!slices.Equal(m.Cc, []Address{{Address: "c@example.com"}, {Name: "D", Address: "d@example.com"}}) {
		t.Errorf("people %+v %+v %+v", m.From, m.To, m.Cc)
	}
	if m.MessageID != "a.b@[192.0.2.1]" || !slices.Equal(m.InReplyTo, []string{"x@y"}) || !slices.Equal(m.References, []string{"r1@y", "r2@y", "r3@y"}) {
		t.Errorf("references %q %q %q", m.MessageID, m.InReplyTo, m.References)
	}
	if !m.Date.IsZero() || m.Subject != "folded line" || m.Text != "text\n" {
		t.Errorf("date %v, subject %q, text %q", m.Date, m.Subject, m.Text)
	}
	if len(m.Refused) != 1 || m.Refused[0].Reason != ReasonMalformed || !strings.HasPrefix(m.Refused[0].Detail, "1 lines of the header") {
		t.Errorf("refused %+v", m.Refused)
	}
}

// part is a part of a multipart message in Base64.
func part(contentType, disposition string, content []byte) string {
	return "Content-Type: " + contentType + "\nContent-Disposition: " + disposition + "\nContent-Transfer-Encoding: base64\n\n" +
		base64.StdEncoding.EncodeToString(content) + "\n"
}

func TestParseParts(t *testing.T) {
	pdf, xlsx := []byte("%PDF-1.7\nx"), []byte("PK\x03\x04\x14\x00\x00\x00 [Content_Types].xml xl/workbook.xml")
	encryptedZIP := []byte("PK\x03\x04\x14\x00\x01\x00 secret.txt")
	office := append([]byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"), "E\x00n\x00c\x00r\x00y\x00p\x00t\x00e\x00d\x00P\x00a\x00c\x00k\x00a\x00g\x00e\x00"...)
	raw := head + `Subject: parts
Content-Type: multipart/mixed; boundary="b 1"

preamble
--b 1
Content-Type: multipart/alternative; boundary=b2

--b2
Content-Type: text/html; charset=utf-8

<p>the HTML text</p>
--b2
Content-Type: text/plain; charset=utf-8

the plain text
--b2
Content-Type: text/calendar; charset=utf-8

BEGIN:VCALENDAR
--b2--
--b 1
` + part("application/octet-stream", `attachment; filename*=UTF-8''%E8%AF%A2%E4%BB%B7.pdf`, pdf) + `--b 1
` + part(`application/vnd.ms-excel; name="=?gb2312?B?`+base64.StdEncoding.EncodeToString([]byte(gbk(t, "清单.xlsx")))+`?="`, "attachment", xlsx) + `--b 1
` + part("application/pdf", `attachment; filename*=gb2312''%D1%AF%BC%DB.pdf`, pdf) + `--b 1
` + part("application/zip", `attachment; filename=C:\docs\secret.zip`, encryptedZIP) + `--b 1
` + part("application/vnd.ms-excel", `attachment; filename=price list.xlsx`, office) + `--b 1
` + part("image/png", "inline", []byte("\x89PNG\r\n\x1a\nxx")) + `--b 1
Content-Type: application/pdf; name=cut.pdf
Content-Transfer-Encoding: base64

JVBERi0*
--b 1
Content-Type: message/rfc822

Subject: forwarded

inner
--b 1
Content-Type: text/plain; charset=utf-8

below the attachments
--b 1--
epilogue
`
	m := Parse(crlf(raw), DefaultLimits)
	if m.Text != "the plain text\nbelow the attachments" || m.FromHTML {
		t.Errorf("text %q", m.Text)
	}
	type want struct {
		path, name, declared, typ string
		encrypted, inline         bool
	}
	var got []want
	for _, p := range m.Parts {
		got = append(got, want{p.Path, p.Name, p.DeclaredType, p.Type, p.Encrypted, p.Inline})
	}
	if w := []want{
		{"1.3", "", "text/calendar", TypeText, false, false},
		{"2", "询价.pdf", "application/octet-stream", TypePDF, false, false},
		{"3", "清单.xlsx", "application/vnd.ms-excel", TypeXLSX, false, false},
		{"4", "询价.pdf", "application/pdf", TypePDF, false, false},
		{"5", "secret.zip", "application/zip", TypeZIP, true, false},
		{"6", "price list.xlsx", "application/vnd.ms-excel", TypeOLE, true, false},
		{"7", "", "image/png", "image/png", false, true},
		{"9", "", "message/rfc822", "message/rfc822", false, false},
	}; !slices.Equal(got, w) {
		t.Errorf("parts\n%+v\nwant\n%+v", got, w)
	}
	if !bytes.Equal(m.Parts[1].Content, pdf) {
		t.Errorf("content %q", m.Parts[1].Content)
	}
	if len(m.Refused) != 1 || m.Refused[0].Path != "8" || m.Refused[0].Reason != ReasonEncoding || m.Refused[0].Name != "cut.pdf" {
		t.Errorf("refused %+v", m.Refused)
	}
}

func TestParseLimits(t *testing.T) {
	small := Limits{HeaderBytes: 400, Parts: 3, Depth: 2}
	many := head + "Content-Type: multipart/mixed; boundary=b\n\n" + strings.Repeat("--b\n\nx\n", 5) + "--b--\n"
	nested := "Content-Type: text/plain\n\ndeep"
	for i := range 3 {
		nested = fmt.Sprintf("Content-Type: multipart/mixed; boundary=n%d\n\n--n%d\n%s\n--n%d--\n", i, i, nested, i)
	}
	for name, c := range map[string]struct{ raw, reason, path string }{
		"long header":             {head + "X: " + strings.Repeat("x", 400) + "\n\ntext", ReasonSize, ""},
		"too many parts":          {many, ReasonParts, "4"},
		"too deep":                {head + nested, ReasonParts, "1.1"},
		"no boundary":             {head + "Content-Type: multipart/mixed\n\nx", ReasonMalformed, ""},
		"no closing boundary":     {head + "Content-Type: multipart/mixed; boundary=b\n\n--b\n\nx\n", ReasonMalformed, ""},
		"encrypted, OpenPGP":      {head + "Content-Type: multipart/encrypted; boundary=b\n\n--b\n\nx\n--b--", ReasonEncrypted, "1"},
		"encrypted, S/MIME":       {head + "Content-Type: application/pkcs7-mime; smime-type=enveloped-data; name=smime.p7m\n\nx", ReasonEncrypted, "1"},
		"a header that is no one": {"hello\nworld\n", ReasonMalformed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := Parse(crlf(c.raw), small)
			if len(m.Refused) != 1 || m.Refused[0].Reason != c.reason || m.Refused[0].Path != c.path {
				t.Errorf("refused %+v, want one for %s at %q", m.Refused, c.reason, c.path)
			}
		})
	}
	// A part that only holds parts counts too: no message has more refused than it may have parts.
	m := Parse(crlf(head+"Content-Type: multipart/mixed; boundary=b\n\n"+strings.Repeat("--b\nContent-Type: multipart/mixed\n\nx\n", 50)+"--b--\n"), small)
	if len(m.Refused) != 4 || m.Refused[2].Reason != ReasonMalformed || m.Refused[3].Reason != ReasonParts || m.Refused[3].Path != "4" {
		t.Errorf("refused of many containers %+v", m.Refused)
	}
	m = Parse(crlf(head+"Subject: "+strings.Repeat("s", 1200)+"\nCc: "+strings.Repeat("a@example.com, ", 300)+"b@example.com\n\nx"), DefaultLimits)
	if len(m.Subject) != maxSubject || len(m.Cc) != maxAddresses || len(m.Refused) != 2 {
		t.Errorf("subject %d, cc %d, refused %+v", len(m.Subject), len(m.Cc), m.Refused)
	}
}

// What a message says is stored as text: a byte a text column does not take would keep the message out
// for ever.
func TestEveryStatementIsText(t *testing.T) {
	bad := "a\x00b\xff\xfe\x01c"
	raw := "Authentication-Results: " + bad + "; spf=pass\nFrom: " + bad + " <x" + bad + "@Y" + bad + ">\nTo: " + bad + "\nMessage-ID: <" + bad + "@x>\n" +
		"In-Reply-To: <\xff@x> <\x00@x>\nReferences: <\xff@x>\nSubject: " + bad + "\nX-Failed-Recipients: r" + bad + "@x\n"
	for name, message := range map[string]string{
		"plain": raw + "Content-Type: text/plain; charset=utf-8" + "\n\n" + bad + "\n550 5.1.1 " + bad + "\nMessage-ID: <\xff@x>\n",
		"report": strings.Replace(raw, "From: ", "From: mailer-daemon@x, ", 1) + "Content-Type: multipart/report; boundary=b\n\n--b\nContent-Type: message/delivery-status\n\n" +
			"Reporting-MTA: dns; x\n\nFinal-Recipient: rfc822; " + bad + "\nAction: failed\nStatus: 5.1.1\nDiagnostic-Code: smtp; " + bad +
			"\n\n--b\nContent-Type: text/rfc822-headers\n\nMessage-ID: <\xff@x>\n--b--\n",
		"parts": raw + "Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: image/" + bad + "; name=\"" + bad + ".png\"\n\n" + bad +
			"\n--b\nContent-Type: text/plain; charset=" + bad + "\n\n" + bad + "\n--b\nContent-Type: text/plain; charset=x-none\n\nx\n--b\n" +
			"Content-Transfer-Encoding: " + bad + "\n\nx\n--b--\n",
	} {
		m := Parse([]byte(message), DefaultLimits)
		if name == "report" && (m.Report == nil || len(m.Report.Recipients) != 1 || m.Report.MessageID == "") {
			t.Errorf("report %+v", m.Report)
		}
		b, err := json.Marshal(m) // writes U+0000 as \u0000 and what is not UTF-8 as \ufffd
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `\u0000`) || strings.Contains(string(b), `\ufffd`) {
			t.Errorf("%s: %s", name, b)
		}
	}
}

func TestContentHash(t *testing.T) {
	body := head + "Subject: a\n\ntext\n"
	first, again := Parse(crlf("Received: by one\n"+body), DefaultLimits), Parse(crlf("Received: by two\nX-Spam: no\n"+body), DefaultLimits)
	if first.ContentSHA256 == "" || first.ContentSHA256 != again.ContentSHA256 {
		t.Error("two deliveries of one message have different hashes")
	}
	if other := Parse(crlf(strings.Replace("Received: by one\n"+body, "text", "test", 1)), DefaultLimits); other.ContentSHA256 == first.ContentSHA256 {
		t.Error("another body has the same hash")
	}
}

func TestReports(t *testing.T) {
	standard := `From: MAILER-DAEMON@mx.example.com
To: sales@brant.example
Message-ID: <dsn1@mx.example.com>
Subject: Undelivered Mail Returned to Sender
Content-Type: multipart/report; report-type=delivery-status; boundary=b

--b
Content-Type: text/plain

I'm sorry to have to inform you.
--b
Content-Type: message/delivery-status

Reporting-MTA: dns; mx.example.com
Arrival-Date: Mon, 02 Mar 2026 09:30:00 +0100

Final-Recipient: rfc822; ana@example.com
Original-Recipient: rfc822;Ana@example.com
Action: failed
Status: 5.1.1
Diagnostic-Code: smtp; 550 5.1.1 <ana@example.com>: Recipient address
    rejected: User unknown

Final-Recipient: rfc822; bo@example.com
Action: delayed
Status: 4.4.1

--b
Content-Type: text/rfc822-headers

From: sales@brant.example
Message-ID: <brant-1@brant.example>

--b--
`
	const sender = "From: Mail Delivery System <Mailer-Daemon@mx.example.com>\nIn-Reply-To: <brant-1@brant.example>\nSubject: failure\n"
	for name, c := range map[string]struct {
		raw  string
		want *Report
	}{
		"multipart/report": {standard, &Report{MessageID: "brant-1@brant.example", Recipients: []Delivery{
			{"Ana@example.com", ActionFailed, "5.1.1", "550 5.1.1 <ana@example.com>: Recipient address rejected: User unknown"},
			{"bo@example.com", ActionDelayed, "4.4.1", ""}}}},
		"plain with the failed recipient": {sender + "X-Failed-Recipients: ana@example.com\n\nA message could not be delivered.\n550 no such user\n",
			&Report{MessageID: "brant-1@brant.example", Recipients: []Delivery{{"ana@example.com", ActionFailed, "5.0.0", "550 no such user"}}}},
		"plain that gives the message back": {"From: postmaster@mx.example.com\n\nHi. <ana@example.com>:\nRemote host said: 552 5.2.2 mailbox full\n--- Below is a copy\n> Message-ID: <brant-2@brant.example>\n",
			&Report{MessageID: "brant-2@brant.example", Recipients: []Delivery{{"", ActionFailed, "5.2.2", "Remote host said: 552 5.2.2 mailbox full"}}}},
		"a server's note without a code": {sender + "\nYour message was received.\n", nil},
		"out of office":                  {"From: ana@example.com\nIn-Reply-To: <brant-1@brant.example>\nAuto-Submitted: auto-replied\n\nI am away until 5.10.2026, call 555 123.\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := Parse(crlf(c.raw), DefaultLimits).Report
			if (got == nil) != (c.want == nil) || got != nil && (got.MessageID != c.want.MessageID || !slices.Equal(got.Recipients, c.want.Recipients)) {
				t.Errorf("report %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestComposeIsWhatParseReads(t *testing.T) {
	pdf := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0, 1, 2, 250}, 400)...)
	o := Outgoing{MessageID: "brant-1@brant.example", Date: time.Date(2026, 3, 2, 8, 30, 0, 0, time.UTC), From: Address{Address: "sales@brant.example"},
		To: []Address{{Address: "ana@example.com"}, {Address: "bo@example.com"}}, Cc: []Address{{Address: "Ana@example.com"}, {Address: "c@example.com"}},
		Subject: "报价单 QT-2026-0001 " + strings.Repeat("很长的主题", 12), Text: "您好，\n\n附件为报价单。\n.\n.dot\nFrom me\n",
		Attachments: []Attachment{{Name: "报价单 1.pdf", Type: TypePDF, Content: pdf}, {Name: "note.txt", Type: TypeText, Content: []byte("a\nb")}}}
	raw := Compose(o)
	if !bytes.Equal(raw, Compose(o)) {
		t.Error("the same message is written differently")
	}
	for i, line := range bytes.Split(raw, []byte("\r\n")) {
		if len(line) > 200 || bytes.ContainsAny(line, "\r\n") || bytes.ContainsFunc(line, func(r rune) bool { return r > 126 }) {
			t.Fatalf("line %d is not a line of a message: %q", i, line)
		}
	}
	m := Parse(raw, DefaultLimits)
	if m.MessageID != o.MessageID || m.Subject != o.Subject || m.Text != o.Text+"\n" || !m.Date.Equal(o.Date) || !slices.Equal(m.To, o.To) || !slices.Equal(m.Cc, o.Cc) ||
		len(m.Refused) != 0 || len(m.Parts) != 2 {
		t.Fatalf("read back %+v", m)
	}
	if p := m.Parts[0]; p.Name != "报价单 1.pdf" || p.Type != TypePDF || !bytes.Equal(p.Content, pdf) {
		t.Errorf("attachment %q %s, %d bytes", p.Name, p.Type, len(p.Content))
	}
	o.Attachments = nil
	if m = Parse(Compose(o), DefaultLimits); m.Text != o.Text+"\n" || len(m.Parts) != 0 {
		t.Errorf("without attachments: %+v", m)
	}
}

// A line of a message has at most 998 characters (RFC 5322 2.1.1): the name of a file goes over several
// when it needs more, and is read back whole.
func TestALongFileNameGoesOverSeveralLines(t *testing.T) {
	for _, name := range []string{"a.pdf", strings.Repeat("n", maxName-4) + ".pdf", strings.Repeat("箱单", 30) + ".pdf", strings.Repeat("a箱", 100) + ".pdf",
		strings.Repeat("箱", maxName-4) + ".pdf"} {
		raw := Compose(Outgoing{MessageID: "brant-1@brant.example", From: Address{Address: "sales@brant.example"}, To: []Address{{Address: "ana@example.com"}},
			Subject: "S", Text: "T", Attachments: []Attachment{{Name: name, Type: TypePDF, Content: []byte("%PDF-1.7\n")}}})
		for i, line := range bytes.Split(raw, []byte("\r\n")) {
			if len(line) > 998 || bytes.ContainsAny(line, "\r\n") {
				t.Errorf("%d characters of a name: line %d has %d", utf8.RuneCountInString(name), i, len(line))
			}
		}
		if m := Parse(raw, DefaultLimits); len(m.Refused) != 0 || len(m.Parts) != 1 || m.Parts[0].Name != name {
			t.Errorf("read back %+v, want the name %s", m, name)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(crlf(head + "Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: text/html\n\n<p>x\n--b\nContent-Disposition: attachment; filename*=gb2312''%D1\n\nx\n--b--"))
	f.Add(crlf("From: MAILER-DAEMON@x.y\nContent-Type: multipart/report; boundary=b\n\n--b\nContent-Type: message/delivery-status\n\nAction: failed\n\n--b--"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		m := Parse(raw, DefaultLimits)
		for _, r := range m.Refused {
			if r.Detail == "The message cannot be parsed" {
				t.Fatalf("the parser stopped at %q", raw)
			}
		}
	})
}
