// Package mailtest runs an IMAP and an SMTP server inside a test's process, on loopback addresses,
// for the tests of the mail channel. Test files only.
package mailtest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// The account of the test servers. The password holds characters a careless log would show as they
// are; tests search logs and tables for both.
const (
	User     = "mailbox-login-7f3a"
	Password = "s3cret/Pass+word-91c2"
)

// IMAP is a test mail account with its mailboxes in memory.
type IMAP struct {
	// URL is the server's address: imap://127.0.0.1:port, or imaps:// for a server with TLS.
	URL string
	// Roots are the certificates a client must trust, nil without TLS.
	Roots *x509.CertPool

	user *imapmemserver.User
}

// NewIMAP starts a server that speaks without TLS.
func NewIMAP(t testing.TB) *IMAP { return newIMAP(t, "") }

// NewIMAPS starts a server that speaks TLS from the first byte.
func NewIMAPS(t testing.TB) *IMAP { return newIMAP(t, "implicit") }

// NewIMAPStartTLS starts a server that offers TLS by STARTTLS and takes no login without it.
func NewIMAPStartTLS(t testing.TB) *IMAP { return newIMAP(t, "starttls") }

func newIMAP(t testing.TB, secure string) *IMAP {
	s := &IMAP{URL: "imap://"}
	ln := listen(t)
	var startTLS *tls.Config
	if secure != "" {
		conf, roots := certificate(t)
		s.Roots = roots
		if secure == "implicit" {
			ln, s.URL = tls.NewListener(ln, conf), "imaps://"
		} else {
			startTLS = conf
		}
	}
	s.URL += ln.Addr().String()
	s.serve(t, ln, startTLS)
	return s
}

func (s *IMAP) serve(t testing.TB, ln net.Listener, startTLS *tls.Config) {
	mem := imapmemserver.New()
	s.user = imapmemserver.NewUser(User, Password)
	mem.AddUser(s.user)
	s.Create(t, "INBOX")
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		TLSConfig:    startTLS,
		InsecureAuth: startTLS == nil,
		Logger:       log.New(io.Discard, "", 0),
	})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
}

// Create makes a mailbox.
func (s *IMAP) Create(t testing.TB, mailbox string) {
	t.Helper()
	if err := s.user.Create(mailbox, nil); err != nil {
		t.Fatal(err)
	}
}

// Renumber empties mailbox and gives it another UIDVALIDITY, as a server does that lost its index.
func (s *IMAP) Renumber(t testing.TB, mailbox string) {
	t.Helper()
	if err := s.user.Delete(mailbox); err != nil {
		t.Fatal(err)
	}
	s.Create(t, mailbox)
}

// Deliver puts raw into mailbox as received at at and returns its UID.
func (s *IMAP) Deliver(t testing.TB, mailbox string, raw []byte, at time.Time) uint32 {
	t.Helper()
	d, err := s.user.Append(mailbox, literal{bytes.NewReader(raw)}, &imap.AppendOptions{Time: at})
	if err != nil {
		t.Fatal(err)
	}
	return uint32(d.UID)
}

// Untouched fails the test when a message of mailbox was marked as read or is gone: want is how
// many messages were delivered.
func (s *IMAP) Untouched(t testing.TB, mailbox string, want uint32) {
	t.Helper()
	d, err := s.user.Status(mailbox, &imap.StatusOptions{NumMessages: true, NumUnseen: true})
	if err != nil {
		t.Fatal(err)
	}
	if *d.NumMessages != want || *d.NumUnseen != want {
		t.Errorf("mailbox %s holds %d messages, %d unread; want %d untouched", mailbox, *d.NumMessages, *d.NumUnseen, want)
	}
}

type literal struct{ *bytes.Reader }

func (l literal) Size() int64 { return int64(l.Len()) }

// Break is where an SMTP test server closes the connection.
type Break string

// The points an SMTP test server can break at.
const (
	BreakGreeting  Break = "greeting"  // at once
	BreakRecipient Break = "recipient" // instead of answering RCPT: nothing was sent
	BreakAnswer    Break = "answer"    // it has the whole message and does not answer
)

// Received is a message an SMTP test server took.
type Received struct {
	From string
	To   []string
	Raw  []byte
}

// SMTP is a test submission server. Set its fields before a message is sent.
type SMTP struct {
	// URL is the server's address: smtp://127.0.0.1:port, or smtps:// for a server with TLS.
	URL   string
	Roots *x509.CertPool

	mu       sync.Mutex
	breaks   []Break
	refuse   map[string]*smtp.SMTPError
	atEnd    *smtp.SMTPError
	hold     chan struct{}
	received []Received
	sessions int
}

// NewSMTP starts a submission server that speaks without TLS.
func NewSMTP(t testing.TB) *SMTP { return newSMTP(t, "") }

// NewSMTPS starts a server that speaks TLS from the first byte.
func NewSMTPS(t testing.TB) *SMTP { return newSMTP(t, "implicit") }

// NewSMTPStartTLS starts a server that offers TLS by STARTTLS.
func NewSMTPStartTLS(t testing.TB) *SMTP { return newSMTP(t, "starttls") }

func newSMTP(t testing.TB, secure string) *SMTP {
	s := &SMTP{refuse: map[string]*smtp.SMTPError{}, URL: "smtp://"}
	srv := smtp.NewServer(smtp.BackendFunc(s.session))
	srv.Domain, srv.AllowInsecureAuth, srv.ErrorLog = "localhost", secure == "", log.New(io.Discard, "", 0)
	srv.MaxMessageBytes = 64 << 20
	ln := listen(t)
	if secure != "" {
		conf, roots := certificate(t)
		s.Roots = roots
		if secure == "implicit" {
			ln, s.URL, srv.AllowInsecureAuth = tls.NewListener(ln, conf), "smtps://", true
		} else {
			srv.TLSConfig = conf
		}
	}
	s.URL += ln.Addr().String()
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return s
}

// BreakNext makes the next sessions break, one point each.
func (s *SMTP) BreakNext(at ...Break) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.breaks = append(s.breaks, at...)
}

// RefuseRecipient makes the server refuse a recipient with code and text ("5.1.1 no such user"), or
// take it again with code 0.
func (s *SMTP) RefuseRecipient(address string, code int, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse[address] = refusal(code, text)
}

// RefuseMessage makes the server refuse every message after it has it, or take them again with code 0.
func (s *SMTP) RefuseMessage(code int, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.atEnd = refusal(code, text)
}

func refusal(code int, text string) *smtp.SMTPError {
	if code == 0 {
		return nil
	}
	return &smtp.SMTPError{Code: code, EnhancedCode: smtp.NoEnhancedCode, Message: text}
}

// Hold makes the server keep its answer to the next messages until release is called.
func (s *SMTP) Hold() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := make(chan struct{})
	s.hold = c
	return sync.OnceFunc(func() { close(c) })
}

// Received returns the messages the server took, those of broken connections included.
func (s *SMTP) Received() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Received(nil), s.received...)
}

// Sessions returns how many connections the server had.
func (s *SMTP) Sessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions
}

func (s *SMTP) session(c *smtp.Conn) (smtp.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions++
	x := &smtpSession{server: s, conn: c.Conn()}
	if len(s.breaks) > 0 {
		x.breakAt, s.breaks = s.breaks[0], s.breaks[1:]
	}
	if x.breakAt == BreakGreeting {
		_ = c.Conn().Close()
		return nil, errors.New("broken")
	}
	return x, nil
}

type smtpSession struct {
	server  *SMTP
	conn    net.Conn
	breakAt Break
	auth    bool
	msg     Received
}

func (x *smtpSession) AuthMechanisms() []string { return []string{sasl.Plain} }

func (x *smtpSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, password string) error {
		if user != User || password != Password {
			// A server that repeats what it was given.
			return &smtp.SMTPError{Code: 535, EnhancedCode: smtp.EnhancedCode{5, 7, 8}, Message: "no such login: " + user + " " + password}
		}
		x.auth = true
		return nil
	}), nil
}

func (x *smtpSession) Reset()        { x.msg = Received{} }
func (x *smtpSession) Logout() error { return nil }

func (x *smtpSession) Mail(from string, _ *smtp.MailOptions) error {
	if !x.auth {
		return smtp.ErrAuthRequired
	}
	x.msg = Received{From: from}
	return nil
}

func (x *smtpSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	if x.breakAt == BreakRecipient {
		_ = x.conn.Close()
		return nil
	}
	x.server.mu.Lock()
	defer x.server.mu.Unlock()
	if e := x.server.refuse[to]; e != nil {
		return e
	}
	x.msg.To = append(x.msg.To, to)
	return nil
}

func (x *smtpSession) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	x.server.mu.Lock()
	hold, refused := x.server.hold, x.server.atEnd
	if refused == nil {
		x.msg.Raw = raw
		x.server.received = append(x.server.received, x.msg)
	}
	x.server.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if x.breakAt == BreakAnswer {
		_ = x.conn.Close()
		return nil
	}
	if refused != nil {
		return refused
	}
	return nil
}

func listen(t testing.TB) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// certificate returns a server configuration with a new certificate for 127.0.0.1 and the roots
// that trust it.
func certificate(t testing.TB) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mailtest"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		IsCA: true, BasicConstraintsValid: true, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}, roots
}
