package mail

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"time"
)

// Attachment is a file of a message to send.
type Attachment struct {
	Name    string
	Type    string
	Content []byte
}

// Outgoing is a message to send. The caller fixes MessageID (without angle brackets) and Date
// beforehand: the same Outgoing always gives the same bytes, so what was sent can be named by its
// hash and looked for by its Message-ID.
type Outgoing struct {
	MessageID   string
	Date        time.Time
	From        Address
	To          []Address
	Cc          []Address
	Subject     string
	Text        string
	Attachments []Attachment
}

// Compose writes o as a message: UTF-8 text, and the attachments with their names.
func Compose(o Outgoing) []byte {
	var b bytes.Buffer
	field := func(name, value string) { fmt.Fprintf(&b, "%s: %s\r\n", name, value) }
	field("From", o.From.header())
	field("To", addressList(o.To))
	if len(o.Cc) > 0 {
		field("Cc", addressList(o.Cc))
	}
	// Encoded words come apart by a space; one per line keeps the line short.
	field("Subject", strings.ReplaceAll(mime.QEncoding.Encode("utf-8", oneLine(o.Subject)), "?= =?", "?=\r\n =?"))
	field("Date", o.Date.UTC().Format(time.RFC1123Z))
	field("Message-ID", "<"+o.MessageID+">")
	field("MIME-Version", "1.0")
	text := textproto.MIMEHeader{"Content-Type": {`text/plain; charset="utf-8"`}, "Content-Transfer-Encoding": {"quoted-printable"}}
	if len(o.Attachments) == 0 {
		field("Content-Type", text.Get("Content-Type"))
		field("Content-Transfer-Encoding", text.Get("Content-Transfer-Encoding"))
		b.WriteString("\r\n")
		writeText(&b, o.Text)
		return b.Bytes()
	}
	w := multipart.NewWriter(&b)
	sum := sha256.Sum256([]byte("boundary\x00" + o.MessageID))
	must(w.SetBoundary("=_" + hex.EncodeToString(sum[:16])))
	field("Content-Type", `multipart/mixed; boundary="`+w.Boundary()+`"`)
	b.WriteString("\r\n")
	part, err := w.CreatePart(text)
	must(err)
	writeText(part, o.Text)
	for _, a := range o.Attachments {
		part, err = w.CreatePart(textproto.MIMEHeader{"Content-Type": {a.Type}, "Content-Transfer-Encoding": {"base64"},
			"Content-Disposition": {disposition(a.Name)}})
		must(err)
		enc := base64.StdEncoding.EncodeToString(a.Content)
		for len(enc) > 0 {
			n := min(76, len(enc))
			fmt.Fprintf(part, "%s\r\n", enc[:n])
			enc = enc[n:]
		}
	}
	must(w.Close())
	return b.Bytes()
}

// maxPiece is the longest piece of a file name on one line of a header.
const maxPiece = 600

// disposition is the Content-Disposition of a file attached as name. The percent-encoding of a name
// outside ASCII makes nine characters of one of its own, and a line of a message has at most 998 (RFC
// 5322 2.1.1), beyond which some servers refuse it: a long name goes in pieces, one per line (RFC 2231 3).
func disposition(name string) string {
	const whole = "attachment; filename*="
	s := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	value, encoded := strings.CutPrefix(s, whole)
	if !encoded || len(value) <= maxPiece {
		return s
	}
	var b strings.Builder
	b.WriteString("attachment")
	for i := 0; value != ""; i++ {
		n := min(maxPiece, len(value))
		// An octet's three characters stay together.
		if at := strings.LastIndexByte(value[:n], '%'); n < len(value) && at > n-3 {
			n = at
		}
		fmt.Fprintf(&b, ";\r\n filename*%d*=%s", i, value[:n])
		value = value[n:]
	}
	return b.String()
}

// must stops at an error of writing into memory, which only a broken caller of the standard library
// makes.
func must(err error) {
	if err != nil {
		panic("mail: " + err.Error())
	}
}

func writeText(w interface{ Write([]byte) (int, error) }, s string) {
	q := quotedprintable.NewWriter(w)
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	_, err := q.Write([]byte(strings.ReplaceAll(s, "\n", "\r\n") + "\r\n"))
	must(err)
	must(q.Close())
}

func (a Address) header() string {
	return (&netmail.Address{Name: oneLine(a.Name), Address: a.Address}).String()
}

// addressList writes the addresses one per line, so no line grows beyond what servers take.
func addressList(l []Address) string {
	s := make([]string, len(l))
	for i, a := range l {
		s[i] = a.header()
	}
	return strings.Join(s, ",\r\n ")
}
