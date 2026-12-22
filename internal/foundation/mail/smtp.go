package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// Outcome is what became of one sending.
type Outcome string

const (
	// Accepted: the server took the message for every recipient.
	Accepted Outcome = "accepted"
	// Refused: the server refused the message or a recipient for good (5xx). Nothing was sent.
	Refused Outcome = "refused"
	// NotSent: nothing left, or the server says it did not take the message now (4xx).
	NotSent Outcome = "not_sent"
	// Unknown: the whole message went out and no answer came back. The server may have taken it.
	Unknown Outcome = "unknown"
)

// The stages of a sending, in order.
const (
	StageConnect   = "connect"
	StageTLS       = "tls"
	StageAuth      = "auth"
	StageSender    = "sender"
	StageRecipient = "recipient"
	StageData      = "data"
	StageEnd       = "end"
)

// SendResult is the outcome of one sending, the stage that decided it and what the server said:
// its reply code (0 without a reply), its enhanced status code, its text without the credentials,
// and the recipient it refused.
type SendResult struct {
	Outcome   Outcome
	Stage     string
	Code      int
	Status    string
	Text      string
	Recipient string
}

// DefaultSendTimeout bounds one sending from the connection to the last answer.
const DefaultSendTimeout = 5 * time.Minute

// Sender sends messages through one submission server.
type Sender struct {
	Endpoint    Endpoint
	Credentials Credentials
	// Timeout bounds one sending; DefaultSendTimeout when zero.
	Timeout time.Duration
	// TLS is the client's TLS configuration, nil for the system's roots.
	TLS *tls.Config

	secureLoopback bool // tests: STARTTLS from a loopback server too
}

// Send sends raw, a complete message, from from to every recipient, once: it never repeats
// anything. One refused recipient refuses the whole sending before the message is sent, so a
// message goes to all its recipients or to none.
//
// The line between not_sent and unknown is the final dot. A server delivers nothing of a message
// whose end it did not see (RFC 5321 4.1.1.4), so a connection that breaks before the end was
// written has sent nothing; one that breaks after it, before the server's answer, is unknown.
func (s Sender) Send(ctx context.Context, from string, to []string, raw []byte) SendResult {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = DefaultSendTimeout
	}
	conn, err := s.Endpoint.dial(ctx, timeout, s.TLS, s.secureLoopback)
	if err != nil {
		return s.failed(StageConnect, err)
	}
	defer func() { _ = conn.Close() }()
	var c *smtp.Client
	if conn.startTLS {
		if c, err = smtp.NewClientStartTLS(conn, conn.tls); err != nil {
			return s.failed(StageTLS, err)
		}
	} else {
		c = smtp.NewClient(conn)
	}
	_, domain, _ := strings.Cut(from, "@")
	if err = c.Hello(domain); err != nil {
		return s.failed(StageConnect, err)
	}
	if err = s.authenticate(c); err != nil {
		return s.failed(StageAuth, err)
	}
	if err = c.Mail(from, &smtp.MailOptions{Size: int64(len(raw))}); err != nil {
		return s.answered(StageSender, "", err)
	}
	for _, r := range to {
		if err = c.Rcpt(r, nil); err != nil {
			return s.answered(StageRecipient, r, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return s.answered(StageData, "", err)
	}
	if _, err = bytes.NewReader(raw).WriteTo(w); err != nil {
		return s.failed(StageData, err)
	}
	reply, err := w.CloseWithResponse() // writes the final dot
	if err != nil {
		var answer *smtp.SMTPError
		if errors.As(err, &answer) && (answer.Code/100 == 4 || answer.Code/100 == 5) {
			return s.answered(StageEnd, "", err)
		}
		return SendResult{Outcome: Unknown, Stage: StageEnd, Text: s.Credentials.scrub(err.Error())}
	}
	// The message is accepted whatever the server says now, or does not say.
	conn.until = time.Now().Add(5 * time.Second)
	_ = c.Quit()
	return SendResult{Outcome: Accepted, Stage: StageEnd, Code: 250, Text: s.Credentials.scrub(reply.StatusText)}
}

var errNoAuthentication = errors.New("the server offers neither AUTH PLAIN nor AUTH LOGIN")

func (s Sender) authenticate(c *smtp.Client) error {
	switch {
	case c.SupportsAuth(sasl.Plain):
		return c.Auth(sasl.NewPlainClient("", s.Credentials.user, s.Credentials.password))
	case c.SupportsAuth(sasl.Login):
		return c.Auth(sasl.NewLoginClient(s.Credentials.user, s.Credentials.password))
	}
	return errNoAuthentication
}

// failed is the result of a step whose failure says nothing about the message: nothing was sent.
func (s Sender) failed(stage string, err error) SendResult {
	r := SendResult{Outcome: NotSent, Stage: stage, Text: s.Credentials.scrub(err.Error())}
	var answer *smtp.SMTPError
	if errors.As(err, &answer) {
		r.Code, r.Status = answer.Code, status(answer)
	}
	if stage == StageAuth && !errors.Is(err, errNoAuthentication) {
		// A server may repeat what it was sent; the code says enough.
		r.Text = "Authentication failed"
	}
	return r
}

// answered is the result of the server's answer to the message itself: its refusal for good, or
// for now. Without an answer the connection broke, and nothing was sent.
func (s Sender) answered(stage, recipient string, err error) SendResult {
	r := s.failed(stage, err)
	r.Recipient = recipient
	if r.Code/100 == 5 {
		r.Outcome = Refused
	}
	return r
}

// status is the enhanced status code of e, "" when it states none of the form RFC 3463 defines.
func status(e *smtp.SMTPError) string {
	c := e.EnhancedCode
	if c[0] < 2 || slices.Min(c[:]) < 0 || slices.Max(c[:]) > 999 {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", c[0], c[1], c[2])
}
