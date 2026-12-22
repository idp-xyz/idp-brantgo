package mail

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/http"
	netmail "net/mail"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/textproto"
)

// Limits bound what Parse reads of one message. The size of the whole message is the caller's to
// check before it hands the bytes over.
type Limits struct {
	HeaderBytes int64 // the header of the message, and of each part
	Parts       int   // parts, those that hold other parts included
	Depth       int   // multipart inside multipart
}

// DefaultLimits are far above what mail programs write.
var DefaultLimits = Limits{HeaderBytes: 256 << 10, Parts: 200, Depth: 10}

// Bounds of what a message states about itself. What is beyond them is cut, and said.
const (
	maxSubject    = 998
	maxAddresses  = 200
	maxAddress    = 320
	maxReferences = 100
	maxName       = 255
)

// Address is a mail address with the name it was written with. The address is as stated, its
// domain in lower case.
type Address struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

// The reasons content of a message is not given.
const (
	ReasonSize      = "size"      // beyond a limit
	ReasonParts     = "parts"     // more parts, or deeper, than the limits allow
	ReasonCharset   = "charset"   // text in an unknown character set, or in one it does not state
	ReasonEncoding  = "encoding"  // an unknown or broken transfer encoding
	ReasonEncrypted = "encrypted" // cannot be read without a key or a password
	ReasonMalformed = "malformed" // not what RFC 5322 and MIME define
)

// Refusal is content of a message Parse does not give, and why.
type Refusal struct {
	Path   string // the part's place in the message as IMAP numbers it, "" for the message itself
	Name   string
	Type   string
	Size   int64
	Reason string
	Detail string
}

// Part is an attachment, or inline content other than the text: its bytes as they were attached.
type Part struct {
	Path         string
	Name         string // as stated, without a path; "" when the message states none
	DeclaredType string
	// Type is what the bytes are (Sniff), whatever the message declares.
	Type      string
	Encrypted bool
	Inline    bool
	Content   []byte
}

// Authentication is what the topmost Authentication-Results header states: the server that is said
// to have checked the message, and its results for SPF, DKIM and DMARC ("" when not stated). It is
// a statement in the message that nobody here checked: a sender can write such a header too.
type Authentication struct {
	StatedBy string `json:"stated_by"`
	SPF      string `json:"spf,omitempty"`
	DKIM     string `json:"dkim,omitempty"`
	DMARC    string `json:"dmarc,omitempty"`
}

// Message is a parsed message. Everything in it is what the message says of itself: the sender, the
// date and the Message-ID are claims.
type Message struct {
	MessageID  string // without angle brackets, "" when none is stated
	InReplyTo  []string
	References []string
	Date       time.Time // zero when missing or unreadable
	From       []Address
	To         []Address
	Cc         []Address
	Subject    string
	// Text is the message's text with lines ended by LF. FromHTML says it was written as HTML only;
	// TextNote says what could not be decoded and is shown as U+FFFD.
	Text     string
	FromHTML bool
	TextNote string
	Parts    []Part
	Refused  []Refusal
	// Authentication is nil when the message carries no Authentication-Results header.
	Authentication *Authentication
	// Report is the delivery report the message carries, nil for any other message (report.go).
	Report *Report
	// ContentSHA256 is the hash of what the message says: its Message-ID, date, people, subject and
	// body as they were written, without the headers its way through the servers left. Two deliveries
	// of one message have the same one.
	ContentSHA256 string
}

// Parse reads raw. It never fails: what cannot be read is in Refused, with the reason.
func Parse(raw []byte, limits Limits) Message { return parse(raw, limits, false) }

// ParseHeader reads raw, the header of a message whose body is not here, as Parse does.
func ParseHeader(raw []byte, limits Limits) Message { return parse(raw, limits, true) }

func parse(raw []byte, limits Limits, headerOnly bool) (m Message) {
	p := parser{limits: limits, m: &m}
	defer func() {
		// The bytes come from anyone. A message that breaks a library is one that cannot be read.
		if recover() != nil {
			p.refuse(Refusal{Reason: ReasonMalformed, Detail: "The message cannot be parsed"})
		}
	}()
	m.ContentSHA256 = hash(raw)
	h, body, ok := p.entity(raw, "")
	if !ok {
		return m
	}
	stated := []byte{}
	for _, k := range []string{"Message-Id", "Date", "From", "To", "Cc", "Subject", "In-Reply-To"} {
		stated = fmt.Appendf(stated, "%s: %s\n", k, h.Get(k))
	}
	m.ContentSHA256 = hash(append(stated, body...))
	p.identify(h)
	if !headerOnly {
		p.part(h, body, "", 0)
		p.finish(h)
	}
	return m
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type parser struct {
	limits Limits
	m      *Message
	texts  []text
	parts  int
	// status is the machine-readable part of a delivery report, original the Message-ID of the message
	// it is about.
	status   []byte
	original string
}

// text is a piece of the message's text.
type text struct {
	value string
	html  bool
	note  string
}

func (p *parser) refuse(r Refusal) {
	r.Name, r.Type, r.Detail = cut(oneLine(r.Name), maxName), cut(oneLine(r.Type), maxName), cut(oneLine(r.Detail), 500)
	p.m.Refused = append(p.m.Refused, r)
}

var headerField = regexp.MustCompile(`^[\x21-\x39\x3b-\x7e]+[ \t]*:`)

// entity splits raw, a message or a part, into its header and its body. Lines of the header that
// are no header fields are left out and said.
func (p *parser) entity(raw []byte, where string) (textproto.Header, []byte, bool) {
	var kept bytes.Buffer
	dropped := 0
	for len(raw) > 0 {
		line := raw
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			line = raw[:i+1]
		}
		raw = raw[len(line):]
		if line = bytes.TrimRight(line, "\r\n"); len(line) == 0 {
			break
		}
		if headerField.Match(line) || kept.Len() > 0 && (line[0] == ' ' || line[0] == '\t') {
			kept.Write(line)
			kept.WriteString("\r\n")
		} else {
			dropped++
		}
		if int64(kept.Len()) > p.limits.HeaderBytes {
			p.refuse(Refusal{Path: where, Reason: ReasonSize, Detail: fmt.Sprintf("The header is longer than %d bytes", p.limits.HeaderBytes)})
			return textproto.Header{}, nil, false
		}
	}
	if dropped > 0 {
		p.refuse(Refusal{Path: where, Reason: ReasonMalformed, Detail: fmt.Sprintf("%d lines of the header are no header fields", dropped)})
	}
	kept.WriteString("\r\n")
	h, err := textproto.ReadHeader(bufio.NewReader(&kept))
	if err != nil {
		p.refuse(Refusal{Path: where, Reason: ReasonMalformed, Detail: "The header cannot be read"})
		return h, nil, false
	}
	return h, raw, true
}

var messageIDs = regexp.MustCompile(`<([^<>\s\x00-\x1f\x7f]{1,998})>`)

// identify reads what the header says of the message.
func (p *parser) identify(h textproto.Header) {
	m := p.m
	if id := messageIDs.FindStringSubmatch(h.Get("Message-Id")); id != nil {
		m.MessageID = strings.ToValidUTF8(id[1], "\uFFFD")
	}
	m.InReplyTo, m.References = references(h.Get("In-Reply-To")), references(h.Get("References"))
	if d, err := netmail.ParseDate(h.Get("Date")); err == nil && d.Year() >= 1970 && d.Year() <= 9998 {
		m.Date = d
	}
	m.From, m.To, m.Cc = p.addresses(h, "From"), p.addresses(h, "To"), p.addresses(h, "Cc")
	m.Subject = oneLine(decodeWords(h.Get("Subject")))
	if utf8.RuneCountInString(m.Subject) > maxSubject {
		m.Subject = cut(m.Subject, maxSubject)
		p.refuse(Refusal{Reason: ReasonSize, Detail: fmt.Sprintf("The subject is longer than %d characters and is cut", maxSubject)})
	}
	m.Authentication = authentication(h.Get("Authentication-Results"))
}

// references returns the Message-IDs v names, the last ones when there are too many.
func references(v string) []string {
	var out []string
	for _, id := range messageIDs.FindAllStringSubmatch(v, -1) {
		out = append(out, strings.ToValidUTF8(id[1], "\uFFFD"))
	}
	return out[max(0, len(out)-maxReferences):]
}

var looseAddress = regexp.MustCompile(`[^\s<>,;:"()\[\]]+@[^\s<>,;:"()\[\]]+`)

func (p *parser) addresses(h textproto.Header, key string) []Address {
	v := h.Get(key)
	if v == "" {
		return nil
	}
	parser := netmail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader}}
	list, err := parser.ParseList(v)
	if err != nil {
		// The list is not written as RFC 5322 wants it: the addresses in it are still what it says.
		list = nil
		for _, a := range looseAddress.FindAllString(v, maxAddresses+1) {
			list = append(list, &netmail.Address{Address: a})
		}
	}
	if len(list) > maxAddresses {
		p.refuse(Refusal{Reason: ReasonSize, Detail: fmt.Sprintf("%s names more than %d addresses; the others are not listed", key, maxAddresses)})
		list = list[:maxAddresses]
	}
	var out []Address
	for _, a := range list {
		local, domain, _ := cutLast(oneLine(a.Address), "@")
		out = append(out, Address{Name: cut(oneLine(a.Name), maxName), Address: cut(local+"@"+strings.ToLower(domain), maxAddress)})
	}
	return out
}

func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

var (
	comment     = regexp.MustCompile(`\([^()]*\)`)
	methodState = regexp.MustCompile(`(?i)^\s*(spf|dkim|dmarc)\s*=\s*([a-z]+)`)
)

func authentication(v string) *Authentication {
	if v == "" {
		return nil
	}
	for range 5 { // comments may be nested
		v = comment.ReplaceAllString(v, " ")
	}
	parts := strings.Split(oneLine(v), ";")
	a := &Authentication{}
	if f := strings.Fields(parts[0]); len(f) > 0 {
		a.StatedBy = cut(f[0], maxName)
	}
	for _, s := range parts[1:] {
		r := methodState.FindStringSubmatch(s)
		if r == nil {
			continue
		}
		at := map[string]*string{"spf": &a.SPF, "dkim": &a.DKIM, "dmarc": &a.DMARC}[strings.ToLower(r[1])]
		if result := strings.ToLower(r[2]); *at == "" {
			*at = result
		} else if !strings.Contains(*at, result) {
			*at = cut(*at+","+result, maxName) // several signatures
		}
	}
	return a
}

// part reads one entity: a container's parts, a text of the message, or an attachment.
func (p *parser) part(h textproto.Header, body []byte, where string, depth int) {
	mediaType, params := parameters(h.Get("Content-Type"))
	if mediaType == "" || mediaType == "text" {
		mediaType = "text/plain"
	}
	disposition, stated := parameters(h.Get("Content-Disposition"))
	name := fileName(stated["filename"], params["name"])
	switch {
	case mediaType == "multipart/encrypted", strings.HasSuffix(mediaType, "pkcs7-mime") && params["smime-type"] != "signed-data":
		p.refuse(Refusal{Path: leaf(where), Name: name, Type: mediaType, Size: int64(len(body)), Reason: ReasonEncrypted,
			Detail: "The content is encrypted for a key that is not here"})
		return
	case strings.HasPrefix(mediaType, "multipart/"):
		p.multipart(mediaType, params, body, where, depth)
		return
	}
	content, problem := decodeTransfer(h.Get("Content-Transfer-Encoding"), body)
	if problem != "" {
		p.refuse(Refusal{Path: leaf(where), Name: name, Type: mediaType, Size: int64(len(body)), Reason: ReasonEncoding, Detail: problem})
		return
	}
	switch {
	case mediaType == "message/delivery-status" || mediaType == "message/global-delivery-status":
		p.status = content
	case (mediaType == "text/plain" || mediaType == "text/html") && disposition != "attachment" && name == "":
		p.text(mediaType == "text/html", params["charset"], content, where)
	default:
		sniffed, encrypted := Sniff(content)
		if strings.HasPrefix(mediaType, "message/") {
			sniffed = mediaType
		}
		p.m.Parts = append(p.m.Parts, Part{Path: leaf(where), Name: name, DeclaredType: cut(oneLine(mediaType), maxName), Type: sniffed,
			Encrypted: encrypted, Inline: disposition == "inline" || disposition == "" && h.Has("Content-Id"), Content: content})
	}
}

// leaf is the place of a part that holds content: a message of one part is its part 1.
func leaf(where string) string {
	if where == "" {
		return "1"
	}
	return where
}

func (p *parser) multipart(mediaType string, params map[string]string, body []byte, where string, depth int) {
	if depth >= p.limits.Depth {
		p.refuse(Refusal{Path: where, Type: mediaType, Reason: ReasonParts, Detail: fmt.Sprintf("The part lies deeper than %d levels", p.limits.Depth)})
		return
	}
	if params["boundary"] == "" {
		p.refuse(Refusal{Path: where, Type: mediaType, Reason: ReasonMalformed, Detail: "The content has parts and states no boundary"})
		return
	}
	parts, closed := split(body, params["boundary"])
	if !closed {
		p.refuse(Refusal{Path: where, Type: mediaType, Reason: ReasonMalformed, Detail: "The closing boundary is missing; the last part may be incomplete"})
	}
	var alternatives []text
	for i, raw := range parts {
		at := fmt.Sprint(i + 1)
		if where != "" {
			at = where + "." + at
		}
		if p.parts++; p.parts > p.limits.Parts {
			if p.parts == p.limits.Parts+1 {
				p.refuse(Refusal{Path: at, Reason: ReasonParts, Detail: fmt.Sprintf("The message has more than %d parts; this one and the following are not read", p.limits.Parts)})
			}
			break
		}
		h, content, ok := p.entity(raw, at)
		if !ok {
			continue
		}
		if t, _ := parameters(h.Get("Content-Type")); mediaType == "multipart/report" && (t == "message/rfc822" || t == "text/rfc822-headers") {
			p.returned(content)
			continue
		}
		if mediaType != "multipart/alternative" {
			p.part(h, content, at, depth+1)
			continue
		}
		// The alternatives say the same thing: the text is that of one of them, plain text before HTML.
		// What else they hold stays an attachment.
		before := p.texts
		p.texts = nil
		p.part(h, content, at, depth+1)
		if len(p.texts) > 0 && (alternatives == nil || alternatives[0].html && !p.texts[0].html) {
			alternatives = p.texts
		}
		p.texts = before
	}
	p.texts = append(p.texts, alternatives...)
}

// split returns the parts of a multipart body, and whether its closing line was there.
func split(body []byte, boundary string) (parts [][]byte, closed bool) {
	delimiter := []byte("--" + strings.TrimRight(boundary, " \t"))
	start := -1
	for at := 0; at < len(body); {
		next := len(body)
		if i := bytes.IndexByte(body[at:], '\n'); i >= 0 {
			next = at + i + 1
		}
		if line := body[at:next]; bytes.HasPrefix(line, delimiter) {
			rest := bytes.TrimRight(line[len(delimiter):], " \t\r\n")
			last := string(rest) == "--"
			if len(rest) == 0 || last {
				if start >= 0 {
					// The line break before the delimiter belongs to the delimiter.
					parts = append(parts, bytes.TrimSuffix(bytes.TrimSuffix(body[start:at], []byte("\n")), []byte("\r")))
				}
				if last {
					return parts, true
				}
				start = next
			}
		}
		at = next
	}
	if start >= 0 {
		parts = append(parts, body[start:])
	}
	return parts, false
}

// text adds a text of the message.
func (p *parser) text(html bool, label string, content []byte, where string) {
	value, note, problem := decodeText(label, content)
	if problem != "" {
		p.refuse(Refusal{Path: leaf(where), Type: map[bool]string{false: "text/plain", true: "text/html"}[html], Size: int64(len(content)),
			Reason: ReasonCharset, Detail: problem})
		return
	}
	if html {
		value = htmlText(value)
	}
	value = strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n")
	if strings.TrimSpace(value) != "" {
		p.texts = append(p.texts, text{value: value, html: html, note: note})
	}
}

// decodeText returns content as UTF-8. note says what was replaced; problem says why the text
// cannot be read. No character set is guessed.
func decodeText(label string, content []byte) (value, note, problem string) {
	label = strings.ToLower(strings.TrimSpace(label))
	switch label {
	case "", "us-ascii", "ascii":
		if !utf8.Valid(content) {
			return "", "", "The text states no character set that covers it"
		}
	case "utf-8", "utf8":
	default:
		r, err := charset.Reader(label, bytes.NewReader(content))
		if err == nil {
			content, err = io.ReadAll(r)
		}
		if err != nil {
			return "", "", fmt.Sprintf("The character set %q is not known", cut(oneLine(label), 60))
		}
	}
	value = strings.ReplaceAll(strings.TrimPrefix(strings.ToValidUTF8(string(content), "\uFFFD"), "\uFEFF"), "\x00", "\uFFFD")
	if n := strings.Count(value, "\uFFFD"); n > 0 {
		note = fmt.Sprintf("Shown as U+FFFD: %d place(s) that are not readable as %s", n, cmp.Or(cut(oneLine(label), 60), "us-ascii"))
	}
	return value, note, ""
}

// finish puts the text together and reads the delivery report, once every part was read.
func (p *parser) finish(h textproto.Header) {
	var values, notes []string
	for _, t := range p.texts {
		values = append(values, t.value)
		p.m.FromHTML = p.m.FromHTML || t.html
		if t.note != "" {
			notes = append(notes, t.note)
		}
	}
	p.m.Text, p.m.TextNote = strings.Join(values, "\n"), strings.Join(notes, "; ")
	p.m.Report = p.deliveryReport(h)
}

// decodeTransfer undoes the transfer encoding of a part, or says why it cannot.
func decodeTransfer(encoding string, body []byte) (content []byte, problem string) {
	switch e := strings.ToLower(strings.TrimSpace(encoding)); e {
	case "", "7bit", "8bit", "binary":
		return body, ""
	case "quoted-printable":
		b, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		if err != nil {
			return nil, "The content is not quoted-printable as stated"
		}
		return b, ""
	case "base64":
		b := bytes.Map(func(r rune) rune {
			if strings.ContainsRune(" \t\r\n", r) {
				return -1
			}
			return r
		}, body)
		b = bytes.TrimRight(b, "=")
		out := make([]byte, base64.RawStdEncoding.DecodedLen(len(b)))
		n, err := base64.RawStdEncoding.Decode(out, b)
		if err != nil {
			return nil, "The content is not Base64 as stated"
		}
		return out[:n], ""
	default:
		return nil, fmt.Sprintf("The transfer encoding %q is not known", cut(oneLine(e), 60))
	}
}

// decodeWords decodes the encoded words of a header value; what cannot be decoded stays as written.
func decodeWords(v string) string {
	d := mime.WordDecoder{CharsetReader: charset.Reader}
	if s, err := d.DecodeHeader(v); err == nil {
		return s
	}
	return v
}

var looseParameter = regexp.MustCompile(`;\s*([A-Za-z0-9_-]+)(\*?)\s*=\s*(?:"([^"]*)"|([^;]*))`)

// parameters reads the value and the parameters of a Content-Type or Content-Disposition header,
// also one that is not written as RFC 2045 and 2231 want it.
func parameters(v string) (string, map[string]string) {
	value, params, err := mime.ParseMediaType(v)
	if err != nil {
		value, _, _ = strings.Cut(v, ";")
		value, params = strings.ToLower(strings.TrimSpace(value)), map[string]string{}
	}
	for _, s := range looseParameter.FindAllStringSubmatch(v, -1) {
		name, extended, stated := strings.ToLower(s[1]), s[2] != "", s[3]+strings.TrimSpace(s[4])
		if _, known := params[name]; known {
			continue
		}
		if extended { // name*=charset'language'percent-encoded
			f := strings.SplitN(stated, "'", 3)
			if len(f) != 3 {
				continue
			}
			b, err := url.PathUnescape(f[2])
			if err != nil {
				continue
			}
			if stated, _, _ = decodeText(f[0], []byte(b)); stated == "" {
				continue
			}
		}
		params[name] = stated
	}
	for k, v := range params {
		params[k] = decodeWords(v)
	}
	return value, params
}

// fileName returns the first stated name without a path, "" when none is stated.
func fileName(stated ...string) string {
	for _, s := range stated {
		s = path.Base(strings.ReplaceAll(oneLine(s), `\`, "/"))
		if s == "." || s == "/" || s == ".." {
			continue
		}
		if n := utf8.RuneCountInString(s); n > maxName { // keep the extension
			ext := cut(path.Ext(s), 10)
			s = cut(s, maxName-utf8.RuneCountInString(ext)) + ext
		}
		return s
	}
	return ""
}

// The media types Sniff tells apart beyond those of net/http.
const (
	TypeText = "text/plain"
	TypePDF  = "application/pdf"
	TypeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	TypeZIP  = "application/zip"
	TypeOLE  = "application/x-ole-storage" // the container of .xls, .doc and .msg, and of encrypted Office files
)

// Sniff returns what content is by its bytes, and whether it says it is encrypted. A PDF says that
// only to a reader of PDF files.
func Sniff(content []byte) (mediaType string, encrypted bool) {
	switch {
	case bytes.HasPrefix(content, []byte("%PDF-")):
		return TypePDF, false
	case bytes.HasPrefix(content, []byte("PK\x03\x04")):
		// The names of an archive's entries are written in clear.
		if bytes.Contains(content, []byte("xl/workbook.xml")) && !bytes.Contains(content, []byte("xl/vbaProject.bin")) {
			return TypeXLSX, false
		}
		return TypeZIP, len(content) > 6 && content[6]&1 != 0
	case bytes.HasPrefix(content, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")):
		return TypeOLE, bytes.Contains(content, []byte("E\x00n\x00c\x00r\x00y\x00p\x00t\x00e\x00d\x00P\x00a\x00c\x00k\x00a\x00g\x00e\x00"))
	case utf8.Valid(content) && !bytes.ContainsFunc(content, func(r rune) bool { return r < ' ' && !strings.ContainsRune("\t\n\r\f", r) }):
		return TypeText, false
	}
	t, _, _ := strings.Cut(http.DetectContentType(content), ";")
	return t, false
}
