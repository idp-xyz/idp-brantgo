package mail

import (
	"bufio"
	"bytes"
	"regexp"
	"strings"

	"github.com/emersion/go-message/textproto"
)

// Report is a delivery report: a server's message about what became of a message sent earlier. The
// message it is about is named by its Message-ID, "" when the report does not say.
type Report struct {
	MessageID  string
	Recipients []Delivery
}

// The actions of a delivery report (RFC 3464).
const (
	ActionFailed    = "failed"    // not delivered, and not tried again
	ActionDelayed   = "delayed"   // not delivered yet
	ActionDelivered = "delivered" // delivered
	ActionRelayed   = "relayed"   // handed to a server that sends no reports
	ActionExpanded  = "expanded"  // delivered to a list of recipients
)

// Delivery is what a report says of one recipient: the action, the status code ("5.1.1") and the
// server's text. Recipient and Status are "" when the report does not state them.
type Delivery struct {
	Recipient string
	Action    string
	Status    string
	Text      string
}

const maxDeliveries = 200

var (
	// automatic senders write the common reports that are plain messages.
	automatic    = regexp.MustCompile(`(?i)^(mailer-daemon|postmaster|mail-daemon|mdaemon)@`)
	statusCode   = regexp.MustCompile(`\b([245]\.\d{1,3}\.\d{1,3})\b`)
	replyCode    = regexp.MustCompile(`\b(5\d\d|4\d\d)[ -]`)
	quotedHeader = regexp.MustCompile(`(?im)^[> \t]*Message-ID:\s*<([^<>\s\x00-\x1f\x7f]{1,998})>`)
)

// returned reads the header of the message a report gives back.
func (p *parser) returned(content []byte) {
	if h, _, ok := (&parser{limits: p.limits, m: &Message{}}).entity(content, ""); ok {
		if id := messageIDs.FindStringSubmatch(h.Get("Message-Id")); id != nil {
			p.original = strings.ToValidUTF8(id[1], "\uFFFD")
		}
	}
}

// deliveryReport reads the report the message carries: the machine-readable part of a
// multipart/report, or a plain message of a mail server that names the message it is about. An
// automatic answer of a person's mailbox is no delivery report.
func (p *parser) deliveryReport(h textproto.Header) *Report {
	r := &Report{MessageID: p.original}
	if p.status != nil {
		r.Recipients = deliveries(p.status)
	} else {
		if len(p.m.From) == 0 || !automatic.MatchString(p.m.From[0].Address) {
			return nil
		}
		r.Recipients = plainDeliveries(h.Get("X-Failed-Recipients"), p.m.Text)
		if id := quotedHeader.FindStringSubmatch(p.m.Text); r.MessageID == "" && id != nil {
			r.MessageID = id[1]
		}
	}
	if len(r.Recipients) == 0 {
		return nil
	}
	for _, ids := range [][]string{p.m.InReplyTo, p.m.References} {
		if r.MessageID == "" && len(ids) > 0 {
			r.MessageID = ids[len(ids)-1]
		}
	}
	return r
}

// deliveries reads the recipient groups of a message/delivery-status part; the first group is
// about the message.
func deliveries(status []byte) []Delivery {
	var out []Delivery
	status = bytes.ReplaceAll(status, []byte("\r\n"), []byte("\n"))
	for _, group := range bytes.Split(bytes.Trim(status, "\n"), []byte("\n\n")) {
		h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(append(bytes.TrimLeft(group, "\n"), "\n\n"...))))
		if err != nil {
			continue
		}
		action := strings.ToLower(strings.TrimSpace(h.Get("Action")))
		switch action {
		case ActionFailed, ActionDelayed, ActionDelivered, ActionRelayed, ActionExpanded:
		default:
			continue
		}
		d := Delivery{Action: action, Recipient: reported(h.Get("Final-Recipient")), Text: cut(oneLine(reported(h.Get("Diagnostic-Code"))), 500)}
		if original := reported(h.Get("Original-Recipient")); original != "" {
			d.Recipient = original // the address the message was sent to
		}
		if c := statusCode.FindStringSubmatch(h.Get("Status")); c != nil {
			d.Status = c[1]
		}
		if out = append(out, d); len(out) == maxDeliveries {
			break
		}
	}
	return out
}

// reported returns the value of a typed field such as "rfc822; user@example.com".
func reported(v string) string {
	if _, value, ok := strings.Cut(v, ";"); ok {
		v = value
	}
	return cut(oneLine(v), maxAddress)
}

// plainDeliveries reads a report written as text: the recipients the server names in its header,
// and the code its text states. Without either the message reports nothing that can be recorded.
func plainDeliveries(failed, message string) []Delivery {
	d := Delivery{Action: ActionFailed}
	at := -1
	if m := statusCode.FindStringSubmatchIndex(message); m != nil {
		d.Status, at = message[m[2]:m[3]], m[2]
	} else if m := replyCode.FindStringSubmatchIndex(message); m != nil {
		d.Status, at = message[m[2]:m[2]+1]+".0.0", m[2]
	}
	switch {
	case at < 0 && failed == "":
		return nil
	case strings.HasPrefix(d.Status, "4"):
		d.Action = ActionDelayed
	case strings.HasPrefix(d.Status, "2"):
		d.Action = ActionDelivered
	}
	if at >= 0 { // the line that states the code
		start := strings.LastIndexByte(message[:at], '\n') + 1
		line, _, _ := strings.Cut(message[start:], "\n")
		d.Text = cut(oneLine(line), 500)
	}
	var out []Delivery
	for _, a := range looseAddress.FindAllString(failed, maxDeliveries) {
		d.Recipient = cut(oneLine(a), maxAddress)
		out = append(out, d)
	}
	if out == nil {
		out = []Delivery{d}
	}
	return out
}
