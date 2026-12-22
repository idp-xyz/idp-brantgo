// Package mail is the standard mail channel (WBS S7-07): a reader of one IMAP mailbox (imap.go), a
// sender over SMTP (smtp.go), the parser of a received message with its limits (parse.go,
// report.go) and the writer of a message to send (compose.go). It knows messages, not what they are
// about: what a message is filed to, who may send one and what became of a sending belong to the
// context that calls it.
//
// The libraries behind it (emersion/go-imap, go-smtp, go-message) stay behind the package's own
// types. The connection is TLS, or STARTTLS before anything else is said, unless the server answers
// from a loopback address. User name and password are Credentials: they are given by the caller
// from environment variables, print as nothing, and are taken out of every text a server sent back.
//
// It is tested against servers in the test's own process (package mailtest). No real provider was
// used: NOT VERIFIED for real mail providers.
package mail

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"time"
)

// Credentials are the user name and password of a mail account.
type Credentials struct{ user, password string }

// NewCredentials returns the credentials of user and password; both are required.
func NewCredentials(user, password string) (Credentials, error) {
	if user == "" || password == "" {
		return Credentials{}, errors.New("mail: user name and password are both required")
	}
	return Credentials{user: user, password: password}, nil
}

const redacted = "[redacted]"

// String, GoString and LogValue keep the credentials out of anything that prints them.
func (Credentials) String() string       { return redacted }
func (Credentials) GoString() string     { return redacted }
func (Credentials) LogValue() slog.Value { return slog.StringValue(redacted) }

// scrub returns s without the user name and the password, as they are and in Base64 (as SMTP AUTH
// sends them), on one line and at most 500 characters long.
func (c Credentials) scrub(s string) string {
	for _, secret := range []string{c.password, c.user} {
		if secret == "" {
			continue
		}
		s = strings.ReplaceAll(s, secret, redacted)
		s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte(secret)), redacted)
	}
	s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte("\x00"+c.user+"\x00"+c.password)), redacted)
	return cut(oneLine(s), 500)
}

// Endpoint is a mail server and how the connection to it is protected.
type Endpoint struct {
	Host string
	Port string
	// ImplicitTLS is TLS from the first byte (imaps, smtps); otherwise STARTTLS.
	ImplicitTLS bool
}

// ParseIMAP reads the address of an IMAP server: imaps://host[:993] or imap://host[:143].
func ParseIMAP(s string) (Endpoint, error) { return parseEndpoint(s, "imap", "143", "imaps", "993") }

// ParseSMTP reads the address of a submission server: smtps://host[:465] or smtp://host[:587].
func ParseSMTP(s string) (Endpoint, error) { return parseEndpoint(s, "smtp", "587", "smtps", "465") }

func parseEndpoint(s, plain, plainPort, secure, securePort string) (Endpoint, error) {
	u, err := url.Parse(s)
	if err != nil {
		// The parser's error repeats s, which may hold a password someone typed into it.
		return Endpoint{}, fmt.Errorf("mail: the server address is not a URL such as %s://host:%s", secure, securePort)
	}
	e := Endpoint{Host: u.Hostname(), Port: u.Port()}
	switch {
	case u.User != nil:
		return Endpoint{}, errors.New("mail: the server address holds a user name; user name and password come from environment variables only")
	case u.Scheme == secure:
		e.ImplicitTLS = true
	case u.Scheme != plain:
		return Endpoint{}, fmt.Errorf("mail: the server address must begin with %s:// or %s://", secure, plain)
	}
	if e.Host == "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return Endpoint{}, fmt.Errorf("mail: the server address must be %s://host:port or %s://host:port", secure, plain)
	}
	if e.Port == "" {
		e.Port = plainPort
		if e.ImplicitTLS {
			e.Port = securePort
		}
	}
	return e, nil
}

func (e Endpoint) String() string { return net.JoinHostPort(e.Host, e.Port) }

// connection is an open connection to an endpoint, bound to one operation: it ends at the
// operation's deadline whatever deadlines a library sets for its own steps, and when ctx ends.
type connection struct {
	net.Conn
	until time.Time
	stop  func() bool
	// startTLS says STARTTLS must come before anything else is said: the connection is not TLS and
	// the peer is not a loopback address.
	startTLS bool
	tls      *tls.Config
}

// dial opens the connection to e for one operation of at most timeout. trust is the caller's TLS
// configuration, nil for the system's roots. secureLoopback asks for TLS from a loopback peer too.
func (e Endpoint) dial(ctx context.Context, timeout time.Duration, trust *tls.Config, secureLoopback bool) (*connection, error) {
	c := &connection{until: time.Now().Add(timeout), tls: &tls.Config{}}
	if trust != nil {
		c.tls = trust.Clone()
	}
	c.tls.ServerName, c.tls.MinVersion = e.Host, tls.VersionTLS12
	d := net.Dialer{Deadline: c.until, Timeout: min(timeout, 30*time.Second)}
	conn, err := d.DialContext(ctx, "tcp", e.String())
	if err != nil {
		return nil, err
	}
	if e.ImplicitTLS {
		conn = tls.Client(conn, c.tls)
	} else {
		c.startTLS = secureLoopback || !loopback(conn.RemoteAddr())
	}
	c.Conn = conn
	c.stop = context.AfterFunc(ctx, func() { _ = conn.Close() })
	return c, c.SetDeadline(c.until)
}

// loopback reports whether addr is an address of this machine's loopback interface: the address
// that answered, not the name that was asked for.
func loopback(addr net.Addr) bool {
	a, ok := addr.(*net.TCPAddr)
	return ok && a.IP.IsLoopback()
}

func (c *connection) bound(t time.Time) time.Time {
	if t.IsZero() || t.After(c.until) {
		return c.until
	}
	return t
}

func (c *connection) SetDeadline(t time.Time) error      { return c.Conn.SetDeadline(c.bound(t)) }
func (c *connection) SetReadDeadline(t time.Time) error  { return c.Conn.SetReadDeadline(c.bound(t)) }
func (c *connection) SetWriteDeadline(t time.Time) error { return c.Conn.SetWriteDeadline(c.bound(t)) }

func (c *connection) Close() error {
	c.stop()
	return c.Conn.Close()
}

// oneLine returns s with every control character, line breaks included, replaced by a space.
func oneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD")))
}

// cut returns the first n characters of s.
func cut(s string, n int) string {
	i := 0
	for at := range s {
		if i == n {
			return s[:at]
		}
		i++
	}
	return s
}
