package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
	"go.idp.xyz/idp-brant/internal/foundation/mail/mailtest"
)

func credentials(t *testing.T, password string) Credentials {
	t.Helper()
	c, err := NewCredentials(mailtest.User, password)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// noSecret fails the test when text holds the test account's user name or password.
func noSecret(t *testing.T, text string) {
	t.Helper()
	for _, secret := range []string{mailtest.User, mailtest.Password} {
		if strings.Contains(text, secret) {
			t.Errorf("a credential shows in %q", text)
		}
	}
}

func reader(t *testing.T, s *mailtest.IMAP) Reader {
	t.Helper()
	e, err := ParseIMAP(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	r := Reader{Endpoint: e, Credentials: credentials(t, mailtest.Password), Timeout: 20 * time.Second}
	if s.Roots != nil {
		r.TLS, r.secureLoopback = &tls.Config{RootCAs: s.Roots}, true
	}
	return r
}

func message(id string) []byte {
	return crlf("From: ana@example.com\nTo: sales@brant.example\nSubject: " + id + "\nMessage-ID: <" + id + "@example.com>\n\ntext of " + id + "\n")
}

func TestFetch(t *testing.T) {
	ctx := context.Background()
	s := mailtest.NewIMAP(t)
	r := reader(t, s)
	at := time.Date(2026, 3, 2, 8, 0, 0, 0, time.UTC)
	held := map[uint32]uint32{} // by UIDVALIDITY
	q := Query{Mailbox: "INBOX", After: func(v uint32) (uint32, error) { return held[v], nil }, Since: at, Limit: 2, MaxBytes: 1 << 10}
	fetch := func() (got []Fetched) {
		t.Helper()
		if err := r.Fetch(ctx, q, func(f Fetched) error { got = append(got, f); return nil }); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := fetch(); len(got) != 0 {
		t.Fatalf("an empty mailbox gave %d messages", len(got))
	}
	s.Deliver(t, "INBOX", message("old"), at.AddDate(0, 0, -3)) // before the first day
	s.Deliver(t, "INBOX", message("a"), at)
	big := append(message("big"), strings.Repeat("0123456789", 200)...)
	s.Deliver(t, "INBOX", big, at.Add(time.Hour))
	s.Deliver(t, "INBOX", message("c"), at.Add(2*time.Hour))

	got := fetch()
	if len(got) != 2 || got[0].UID != 2 || string(got[0].Raw) != string(message("a")) || got[0].HeaderOnly || !got[0].ReceivedAt.Equal(at) || got[0].Size != int64(len(message("a"))) {
		t.Fatalf("first call: %+v", got)
	}
	if m := Parse(got[1].Raw, DefaultLimits); !got[1].HeaderOnly || got[1].Size != int64(len(big)) || m.MessageID != "big@example.com" || m.Text != "" {
		t.Errorf("a message beyond the limit: %+v", got[1])
	}
	first := got[1].UIDValidity
	held[first] = got[1].UID
	if got = fetch(); len(got) != 1 || got[0].UID != 4 {
		t.Fatalf("after UID 3: %+v", got)
	}
	held[first] = 4
	if got = fetch(); len(got) != 0 {
		t.Fatalf("after the last UID: %+v", got) // "5:*" names the last message too
	}
	s.Untouched(t, "INBOX", 4)

	// The server numbers the mailbox anew: the position read so far means nothing any more.
	s.Renumber(t, "INBOX")
	s.Deliver(t, "INBOX", message("a"), at)
	if got = fetch(); len(got) != 1 || got[0].UID != 1 || got[0].UIDValidity == first {
		t.Fatalf("after a change of UIDVALIDITY: %+v", got)
	}
	stop := errors.New("stop")
	s.Deliver(t, "INBOX", message("b"), at)
	calls := 0
	if err := r.Fetch(ctx, q, func(Fetched) error { calls++; return stop }); !errors.Is(err, stop) || calls != 1 {
		t.Errorf("a failing caller: %v after %d messages", err, calls)
	}
}

func TestFindInSentMailbox(t *testing.T) {
	s := mailtest.NewIMAP(t)
	r := reader(t, s)
	s.Create(t, "Sent")
	at := time.Date(2026, 3, 2, 8, 0, 0, 0, time.UTC)
	s.Deliver(t, "Sent", message("brant-10"), at)
	s.Deliver(t, "Sent", message("brant-1"), at.Add(time.Hour))
	f, err := r.Find(context.Background(), "Sent", "brant-1@example.com")
	if err != nil || f == nil || f.UID != 2 || !f.ReceivedAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("found %+v, %v", f, err)
	}
	// A part of another message's ID is not the message.
	if f, err = r.Find(context.Background(), "Sent", "brant@example.com"); err != nil || f != nil {
		t.Errorf("found %+v, %v", f, err)
	}
	if f, err = r.Find(context.Background(), "Sent", "0@example.com"); err != nil || f != nil {
		t.Errorf("found %+v by a part of its ID, %v", f, err)
	}
	if _, err = r.Find(context.Background(), "No such", "x@example.com"); err == nil || !strings.Contains(err.Error(), "open mailbox") {
		t.Errorf("a missing mailbox: %v", err)
	}
}

func TestIMAPProtection(t *testing.T) {
	ctx, each := context.Background(), func(Fetched) error { return nil }
	q := Query{Mailbox: "INBOX", After: func(uint32) (uint32, error) { return 0, nil }, Limit: 1, MaxBytes: 1 << 10}
	for name, s := range map[string]*mailtest.IMAP{"TLS": mailtest.NewIMAPS(t), "STARTTLS": mailtest.NewIMAPStartTLS(t)} {
		r := reader(t, s)
		if err := r.Fetch(ctx, q, each); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		r.TLS = nil // the certificate is not one the system trusts
		if err := r.Fetch(ctx, q, each); err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Errorf("%s with an untrusted certificate: %v", name, err)
		}
	}
	// A server that is not on loopback and offers no TLS gets nothing said, least of all a password.
	r := reader(t, mailtest.NewIMAP(t))
	r.secureLoopback = true
	if err := r.Fetch(ctx, q, each); err == nil || !strings.Contains(err.Error(), "connect") {
		t.Errorf("without TLS: %v", err)
	}
	r = reader(t, mailtest.NewIMAP(t))
	r.Credentials = credentials(t, "wrong"+mailtest.Password)
	err := r.Fetch(ctx, q, each)
	if err == nil || !strings.Contains(err.Error(), "log in: refused") {
		t.Errorf("a wrong password: %v", err)
	}
	noSecret(t, fmt.Sprint(err))
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if err = r.Fetch(ended, q, each); err == nil {
		t.Error("a session began after its context ended")
	}
}

func sender(t *testing.T, s *mailtest.SMTP) Sender {
	t.Helper()
	e, err := ParseSMTP(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	x := Sender{Endpoint: e, Credentials: credentials(t, mailtest.Password), Timeout: 20 * time.Second}
	if s.Roots != nil {
		x.TLS, x.secureLoopback = &tls.Config{RootCAs: s.Roots}, true
	}
	return x
}

func TestSend(t *testing.T) {
	const from, ana, bo = "sales@brant.example", "ana@example.com", "bo@example.com"
	raw := message("out")
	for name, c := range map[string]struct {
		prepare func(*mailtest.SMTP, *Sender)
		want    SendResult // Text is what it must contain
		took    int        // messages the server has
	}{
		"accepted": {func(*mailtest.SMTP, *Sender) {}, SendResult{Outcome: Accepted, Stage: StageEnd, Code: 250}, 1},
		"a recipient refused for good": {func(s *mailtest.SMTP, _ *Sender) { s.RefuseRecipient(bo, 550, "5.1.1 no such user") },
			SendResult{Outcome: Refused, Stage: StageRecipient, Code: 550, Status: "5.1.1", Text: "no such user", Recipient: bo}, 0},
		"a recipient refused for now": {func(s *mailtest.SMTP, _ *Sender) { s.RefuseRecipient(ana, 451, "4.7.1 greylisted") },
			SendResult{Outcome: NotSent, Stage: StageRecipient, Code: 451, Status: "4.7.1", Text: "greylisted", Recipient: ana}, 0},
		"the message refused": {func(s *mailtest.SMTP, _ *Sender) { s.RefuseMessage(554, "5.7.1 rejected as spam") },
			SendResult{Outcome: Refused, Stage: StageEnd, Code: 554, Status: "5.7.1", Text: "rejected as spam"}, 0},
		"the message not taken now": {func(s *mailtest.SMTP, _ *Sender) { s.RefuseMessage(452, "4.3.1 no space") },
			SendResult{Outcome: NotSent, Stage: StageEnd, Code: 452, Status: "4.3.1", Text: "no space"}, 0},
		"broken at once":            {func(s *mailtest.SMTP, _ *Sender) { s.BreakNext(mailtest.BreakGreeting) }, SendResult{Outcome: NotSent, Stage: StageConnect}, 0},
		"broken before the message": {func(s *mailtest.SMTP, _ *Sender) { s.BreakNext(mailtest.BreakRecipient) }, SendResult{Outcome: NotSent, Stage: StageRecipient, Recipient: ana}, 0},
		"broken after the message":  {func(s *mailtest.SMTP, _ *Sender) { s.BreakNext(mailtest.BreakAnswer) }, SendResult{Outcome: Unknown, Stage: StageEnd}, 1},
		"no answer in time": {func(s *mailtest.SMTP, x *Sender) { t.Cleanup(s.Hold()); x.Timeout = 300 * time.Millisecond },
			SendResult{Outcome: Unknown, Stage: StageEnd, Text: "timeout"}, 1},
		"a wrong password": {func(_ *mailtest.SMTP, x *Sender) { x.Credentials = credentials(t, mailtest.Password+"x") },
			SendResult{Outcome: NotSent, Stage: StageAuth, Code: 535, Status: "5.7.8", Text: "Authentication failed"}, 0},
		"no server": {func(_ *mailtest.SMTP, x *Sender) { x.Endpoint.Port = "1" }, SendResult{Outcome: NotSent, Stage: StageConnect}, 0},
		"no TLS from a server that is not on loopback": {func(_ *mailtest.SMTP, x *Sender) { x.secureLoopback = true },
			SendResult{Outcome: NotSent, Stage: StageTLS, Text: "STARTTLS"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := mailtest.NewSMTP(t)
			x := sender(t, s)
			c.prepare(s, &x)
			got := x.Send(context.Background(), from, []string{ana, bo}, raw)
			text := got.Text
			got.Text = c.want.Text
			if got != c.want || !strings.Contains(text, c.want.Text) {
				t.Errorf("%+v (%s), want %+v", got, text, c.want)
			}
			noSecret(t, text)
			took := s.Received()
			if len(took) != c.took {
				t.Fatalf("the server has %d messages, want %d", len(took), c.took)
			}
			if c.took == 1 && (took[0].From != from || !slices.Equal(took[0].To, []string{ana, bo}) || string(took[0].Raw) != string(raw)) {
				t.Errorf("the server has %+v", took[0])
			}
		})
	}
	for name, s := range map[string]*mailtest.SMTP{"TLS": mailtest.NewSMTPS(t), "STARTTLS": mailtest.NewSMTPStartTLS(t)} {
		x := sender(t, s)
		if got := x.Send(context.Background(), from, []string{ana}, raw); got.Outcome != Accepted {
			t.Errorf("%s: %+v", name, got)
		}
		x.TLS = nil
		if got := x.Send(context.Background(), from, []string{ana}, raw); got.Outcome != NotSent || !strings.Contains(got.Text, "certificate") {
			t.Errorf("%s with an untrusted certificate: %+v", name, got)
		}
	}
}

// A status code is kept only in the form RFC 3463 defines: what a server writes beyond it is no code.
func TestStatusCode(t *testing.T) {
	for want, c := range map[string]smtp.EnhancedCode{"5.7.26": {5, 7, 26}, "": {}, "4.0.999": {4, 0, 999}} {
		if got := status(&smtp.SMTPError{EnhancedCode: c}); got != want {
			t.Errorf("%v: %q, want %q", c, got, want)
		}
	}
	for _, c := range []smtp.EnhancedCode{smtp.NoEnhancedCode, {5, -1, 0}, {5, 7, 1000}, {1, 1, 1}} {
		if got := status(&smtp.SMTPError{EnhancedCode: c}); got != "" {
			t.Errorf("%v: %q", c, got)
		}
	}
}

func TestEndpointsAndCredentials(t *testing.T) {
	for s, want := range map[string]Endpoint{"imaps://mail.example.com": {"mail.example.com", "993", true}, "imap://mail.example.com": {"mail.example.com", "143", false},
		"imaps://[::1]:9993/": {"::1", "9993", true}} {
		if e, err := ParseIMAP(s); err != nil || e != want {
			t.Errorf("%s: %+v, %v", s, e, err)
		}
	}
	if e, err := ParseSMTP("smtp://mail.example.com"); err != nil || e != (Endpoint{"mail.example.com", "587", false}) {
		t.Errorf("smtp: %+v, %v", e, err)
	}
	for _, s := range []string{"", "mail.example.com:993", "smtp://mail.example.com", "imaps://ana:hunter2@mail.example.com", "imaps://ana:hunter2@bad host", "imaps://", "imaps://h/INBOX", "imaps://h?x=1"} {
		_, err := ParseIMAP(s)
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: %v", s, err)
		}
	}
	for a, want := range map[string]bool{"127.0.0.1:1": true, "[::1]:1": true, "192.0.2.1:1": false} {
		if addr, _ := net.ResolveTCPAddr("tcp", a); loopback(addr) != want {
			t.Errorf("loopback(%s) = %v", a, !want)
		}
	}
	if _, err := NewCredentials("ana", ""); err == nil {
		t.Error("credentials without a password")
	}
	c := credentials(t, mailtest.Password)
	noSecret(t, fmt.Sprintf("%v %+v %#v %s", c, c, c, c))
	noSecret(t, fmt.Sprintf("%v %+v", Reader{Credentials: c}, Sender{Credentials: c}))
	noSecret(t, c.scrub("a "+mailtest.User+" b "+mailtest.Password))
}
