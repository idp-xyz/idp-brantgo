// Command devmailbox is a mail account on loopback, for looking at the workbench's mail pages with
// brant-worker -mail and without a mail provider: an IMAP server with the mailboxes INBOX and Sent and
// an SMTP server, both with TLS from the first byte. It is for development only: everything is in
// memory, one user is known, and it listens on loopback addresses alone.
//
//	devmailbox -address sales@trading.example -inbox <directory> -certificate <file>
//
// It writes its certificate to -certificate; a brant-worker whose SSL_CERT_FILE names that file trusts
// it. User and password are DEV_MAILBOX_USER and DEV_MAILBOX_PASSWORD (dev, dev when not set).
//
// Every *.eml file of the directory is delivered to INBOX once, one put there later included. What is
// sent is copied to Sent, as many providers do. The name of a recipient decides what becomes of it:
//
//	refused@…   the server refuses the recipient, so nothing is sent
//	returned@…  the message is taken, and a delivery report comes back to INBOX
//	lost@…      the connection breaks before the answer, so the sender does not learn the result
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/textproto"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

const (
	inbox = "INBOX"
	sent  = "Sent"
	// maxMessage bounds a message in either direction.
	maxMessage = 64 << 20
)

func main() {
	address := flag.String("address", "", "mail address of the account; required")
	imapListen := flag.String("imap", "127.0.0.1:19993", "IMAP listen address, loopback")
	smtpListen := flag.String("smtp", "127.0.0.1:19465", "SMTP listen address, loopback")
	dir := flag.String("inbox", "", "directory whose *.eml files are delivered to INBOX")
	certificate := flag.String("certificate", "", "file the server's certificate is written to; required")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *address, *imapListen, *smtpListen, *dir, *certificate); err != nil {
		log.Fatalln("devmailbox:", err)
	}
}

func run(ctx context.Context, address, imapListen, smtpListen, dir, certificate string) error {
	if !strings.Contains(address, "@") || certificate == "" {
		return errors.New("-address and -certificate are required")
	}
	conf, pemBytes, err := selfSigned()
	if err != nil {
		return err
	}
	il, err := loopback(imapListen, conf)
	if err != nil {
		return err
	}
	defer func() { _ = il.Close() }()
	sl, err := loopback(smtpListen, conf)
	if err != nil {
		return err
	}
	defer func() { _ = sl.Close() }()
	if err := os.WriteFile(certificate, pemBytes, 0o644); err != nil { //nolint:gosec // a certificate is public
		return err
	}
	a, err := newAccount(address, or(os.Getenv("DEV_MAILBOX_USER"), "dev"), or(os.Getenv("DEV_MAILBOX_PASSWORD"), "dev"))
	if err != nil {
		return err
	}
	log.Printf("devmailbox: %s; imaps://%s, smtps://%s, certificate %s", address, il.Addr(), sl.Addr(), certificate)
	return a.serve(ctx, il, sl, dir)
}

// serve answers both protocols and delivers the files of dir until ctx ends.
func (a *account) serve(ctx context.Context, il, sl net.Listener, dir string) error {
	errs := make(chan error, 2)
	go func() { errs <- a.imapServer().Serve(il) }()
	go func() { errs <- a.smtpServer().Serve(sl) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	delivered := map[string]bool{}
	for {
		if dir != "" {
			if err := a.deliverFiles(dir, delivered); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-errs:
			return err
		case <-tick.C:
		}
	}
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// loopback listens on address, which must be one of this machine's loopback addresses, with TLS.
func loopback(address string, conf *tls.Config) (net.Listener, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("%s is not a loopback address", address)
	}
	ln, err := net.Listen("tcp", address) //nolint:noctx // a listener for the life of the process
	if err != nil {
		return nil, err
	}
	return tls.NewListener(ln, conf), nil
}

// selfSigned is a certificate for loopback, new for every run, and its PEM form.
func selfSigned() (*tls.Config, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: "devmailbox"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, DNSNames: []string{"localhost"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	conf := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	return conf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// account is the one mail account: its mailboxes, and who may open them.
type account struct {
	address, name, password string

	mem  *imapmemserver.Server
	user *imapmemserver.User

	mu sync.Mutex
	// start is what this start of the program adds to the UIDVALIDITY of every mailbox: the seconds since
	// 2026. The mailboxes are in memory and number their letters from 1 again; a client that remembers how
	// far it read would take the new letters for ones it has.
	start uint32

	reports int
}

// generation is a session whose mailboxes state the UIDVALIDITY of this start of the program.
type generation struct {
	imapserver.SessionIMAP4rev2
	start uint32
}

func (g generation) Select(mailbox string, options *imap.SelectOptions) (*imap.SelectData, error) {
	d, err := g.SessionIMAP4rev2.Select(mailbox, options)
	if err == nil {
		d.UIDValidity += g.start
	}
	return d, err
}

func (g generation) Append(mailbox string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	d, err := g.SessionIMAP4rev2.Append(mailbox, r, options)
	if err == nil {
		d.UIDValidity += g.start
	}
	return d, err
}

func (g generation) Status(mailbox string, options *imap.StatusOptions) (*imap.StatusData, error) {
	d, err := g.SessionIMAP4rev2.Status(mailbox, options)
	if err == nil && options.UIDValidity {
		d.UIDValidity += g.start
	}
	return d, err
}

func newAccount(address, name, password string) (*account, error) {
	a := &account{address: address, name: name, password: password, mem: imapmemserver.New(), user: imapmemserver.NewUser(name, password),
		start: uint32(time.Since(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) / time.Second)} //nolint:gosec // fits until 2162
	a.mem.AddUser(a.user)
	for _, box := range []string{inbox, sent} {
		if err := a.user.Create(box, nil); err != nil {
			return nil, err
		}
	}
	return a, nil
}

type literal struct{ *bytes.Reader }

func (l literal) Size() int64 { return int64(l.Len()) }

func (a *account) put(box string, raw []byte, at time.Time) error {
	_, err := a.user.Append(box, literal{bytes.NewReader(raw)}, &imap.AppendOptions{Time: at})
	return err
}

// deliverFiles puts every *.eml file of dir that is not in delivered into INBOX, received when the
// file was written. A line break of the file may be \n alone.
func (a *account) deliverFiles(dir string, delivered map[string]bool) error {
	names, err := filepath.Glob(filepath.Join(dir, "*.eml"))
	if err != nil {
		return err
	}
	for _, name := range names {
		if delivered[name] {
			continue
		}
		info, err := os.Stat(name)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(name) //nolint:gosec // the developer's own directory
		if err != nil {
			return err
		}
		raw = bytes.ReplaceAll(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
		if err := a.put(inbox, raw, info.ModTime()); err != nil {
			return err
		}
		delivered[name] = true
		log.Println("devmailbox: delivered", filepath.Base(name))
	}
	return nil
}

func (a *account) imapServer() *imapserver.Server {
	return imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return generation{a.mem.NewSession().(imapserver.SessionIMAP4rev2), a.start}, nil, nil
		},
		InsecureAuth: true, // the listener speaks TLS
		Logger:       log.New(io.Discard, "", 0),
	})
}

func (a *account) smtpServer() *smtp.Server {
	srv := smtp.NewServer(smtp.BackendFunc(func(c *smtp.Conn) (smtp.Session, error) { return &session{account: a, conn: c.Conn()}, nil }))
	srv.Domain, srv.AllowInsecureAuth, srv.MaxMessageBytes = "localhost", true, maxMessage // the listener speaks TLS
	srv.ErrorLog = log.New(io.Discard, "", 0)
	return srv
}

type session struct {
	account *account
	conn    net.Conn
	auth    bool
	to      []string
}

func (s *session) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *session) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, password string) error {
		if user != s.account.name || password != s.account.password {
			return smtp.ErrAuthFailed
		}
		s.auth = true
		return nil
	}), nil
}

func (s *session) Reset()        { s.to = nil }
func (s *session) Logout() error { return nil }

func (s *session) Mail(string, *smtp.MailOptions) error {
	if !s.auth {
		return smtp.ErrAuthRequired
	}
	s.to = nil
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if strings.HasPrefix(to, "refused@") {
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "no such mailbox"}
	}
	s.to = append(s.to, to)
	return nil
}

func (s *session) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if err := s.account.put(sent, raw, time.Now()); err != nil {
		return err
	}
	log.Println("devmailbox: sent to", strings.Join(s.to, ", "))
	for _, to := range s.to {
		switch {
		case strings.HasPrefix(to, "lost@"):
			_ = s.conn.Close()
			return nil
		case strings.HasPrefix(to, "returned@"):
			if err := s.account.put(inbox, s.account.report(messageID(raw), to), time.Now()); err != nil {
				return err
			}
		}
	}
	return nil
}

// messageID is the Message-ID of raw with its brackets, "" when it states none.
func messageID(raw []byte) string {
	h, _ := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	return h.Get("Message-Id")
}

// report is a mail server's report (RFC 3464) that the message id did not reach recipient.
func (a *account) report(id, recipient string) []byte {
	a.mu.Lock()
	a.reports++
	n := a.reports
	a.mu.Unlock()
	now := time.Now()
	return []byte(strings.ReplaceAll(fmt.Sprintf(`From: Mail Delivery System <MAILER-DAEMON@localhost>
To: %s
Message-ID: <report.%d.%d@localhost>
Subject: Undelivered Mail Returned to Sender
Date: %s
MIME-Version: 1.0
Content-Type: multipart/report; report-type=delivery-status; boundary=report

--report
Content-Type: text/plain; charset=us-ascii

Your message could not be delivered to %s: there is no such mailbox.
--report
Content-Type: message/delivery-status

Reporting-MTA: dns; localhost

Final-Recipient: rfc822; %s
Action: failed
Status: 5.1.1
Diagnostic-Code: smtp; 550 5.1.1 no such mailbox

--report
Content-Type: text/rfc822-headers

Message-ID: %s
--report--
`, a.address, now.UnixNano(), n, now.Format(time.RFC1123Z), recipient, recipient, id), "\n", "\r\n"))
}
