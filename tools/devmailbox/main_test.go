package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/foundation/mail"
)

// The account as brant-worker -mail meets it, over TLS with the certificate it writes: a file of the
// directory arrives in INBOX, one put there later too; what is sent stands in Sent; and the names
// refused, returned and lost do what the package comment says.
func TestTheAccountAsTheMailWorkerMeetsIt(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	conf, pemBytes, err := selfSigned()
	if err != nil {
		t.Fatal(err)
	}
	il, err := loopback("127.0.0.1:0", conf)
	if err != nil {
		t.Fatal(err)
	}
	sl, err := loopback("127.0.0.1:0", conf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = il.Close(), sl.Close() })
	dir := t.TempDir()
	eml(t, dir, "one")
	a, err := newAccount("sales@trading.example", "dev", "secret")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = a.serve(ctx, il, sl, dir) }()

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pemBytes) {
		t.Fatal("the certificate is not PEM")
	}
	client := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	login, err := mail.NewCredentials("dev", "secret")
	if err != nil {
		t.Fatal(err)
	}
	imaps, err := mail.ParseIMAP("imaps://" + il.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	smtps, err := mail.ParseSMTP("smtps://" + sl.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	reader := mail.Reader{Endpoint: imaps, Credentials: login, TLS: client}
	box := func(mailbox string, want int) (raws []string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			raws = nil
			err := reader.Fetch(ctx, mail.Query{Mailbox: mailbox, After: func(uint32) (uint32, error) { return 0, nil }, Since: time.Now().AddDate(0, 0, -2),
				Limit: 20, MaxBytes: 1 << 20}, func(f mail.Fetched) error {
				if f.UIDValidity <= a.start || a.start == 0 {
					t.Errorf("mailbox %s states UIDVALIDITY %d: the same after a restart", mailbox, f.UIDValidity)
				}
				raws = append(raws, string(f.Raw))
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(raws) >= want || time.Now().After(end) {
				break
			}
		}
		if len(raws) != want {
			t.Fatalf("%s holds %d messages, want %d", mailbox, len(raws), want)
		}
		return raws
	}
	if got := box(inbox, 1); !strings.Contains(got[0], "Subject: one\r\n") {
		t.Errorf("the file as delivered: %q", got[0])
	}
	eml(t, dir, "two")
	box(inbox, 2)

	sender := mail.Sender{Endpoint: smtps, Credentials: login, TLS: client}
	for to, want := range map[string]mail.Outcome{
		"buyer@corbel.example":    mail.Accepted,
		"refused@corbel.example":  mail.Refused,
		"returned@corbel.example": mail.Accepted,
		"lost@corbel.example":     mail.Unknown,
	} {
		raw := "From: sales@trading.example\r\nMessage-ID: <" + to + ">\r\nSubject: offer\r\n\r\nDear buyer\r\n"
		if r := sender.Send(ctx, "sales@trading.example", []string{to}, []byte(raw)); r.Outcome != want {
			t.Errorf("%s: %+v, want %s", to, r, want)
		}
	}
	if got := strings.Join(box(sent, 3), ""); strings.Contains(got, "refused@") {
		t.Error("a refused message stands in Sent")
	}
	m := mail.Parse([]byte(box(inbox, 3)[2]), mail.DefaultLimits)
	if m.Report == nil || m.Report.MessageID != "returned@corbel.example" || len(m.Report.Recipients) != 1 ||
		m.Report.Recipients[0].Action != mail.ActionFailed || m.Report.Recipients[0].Status != "5.1.1" {
		t.Errorf("the report of the returned message: %+v", m.Report)
	}
}

func eml(t *testing.T, dir, subject string) {
	t.Helper()
	text := "From: Dana <dana@corbel.example>\nMessage-ID: <" + subject + "@corbel.example>\nSubject: " + subject + "\n\nHello\n"
	if err := os.WriteFile(filepath.Join(dir, subject+".eml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
