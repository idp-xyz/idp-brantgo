package bootstrap

import (
	"fmt"
	"strings"
	"testing"
)

// The mail worker's configuration (WBS S7-07): what is missing is named, user names and passwords
// come from the environment only, and none of them, nor one typed into a server's address, stands in
// an error or in what prints the worker.
func TestMailWorkerConfiguration(t *testing.T) {
	c := unconnectedContexts(t)
	env := map[string]string{envIMAPUsername: "imap-user-7f3a", envIMAPPassword: "imap-pass-7f3a", envSMTPUsername: "smtp-user-7f3a", envSMTPPassword: "smtp-pass-7f3a"}
	getenv := func(name string) string { return env[name] }
	good := MailConfig{Scope: "tenant.1/company.A", AccountRef: "sales", Address: "sales@brant.example", IMAP: "imaps://mail.brant.example", Mailbox: "INBOX",
		Since: "2026-12-01", SentMailbox: "Sent", SMTP: "smtp://mail.brant.example:2525"}
	w, err := c.MailWorker(good, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if e := w.Reader.Endpoint; e.String() != "mail.brant.example:993" || !e.ImplicitTLS || w.Sender.Endpoint.String() != "mail.brant.example:2525" || w.Sender.Endpoint.ImplicitTLS {
		t.Errorf("endpoints %v and %v", w.Reader.Endpoint, w.Sender.Endpoint)
	}
	if printed := fmt.Sprintf("%v %+v %#v", *w.Reader, *w.Reader, *w.Sender); strings.Contains(printed, "7f3a") {
		t.Errorf("the worker prints its credentials: %s", printed)
	}
	for name, x := range map[string]struct {
		edit    func(*MailConfig)
		without string // the environment variable that is not set
		want    string
	}{
		"two companies":              {func(m *MailConfig) { m.Scope += ",tenant.1/company.B" }, "", "one tenant/company"},
		"no company":                 {func(m *MailConfig) { m.Scope = "" }, "", ""},
		"an address as the label":    {func(m *MailConfig) { m.AccountRef = m.Address }, "", "label"},
		"no address":                 {func(m *MailConfig) { m.Address = "sales" }, "", "mail address"},
		"no server":                  {func(m *MailConfig) { m.IMAP, m.SMTP = "", "" }, "", "(IMAP)"},
		"a sent mailbox, no IMAP":    {func(m *MailConfig) { m.IMAP = "" }, "", "IMAP server too"},
		"no first day":               {func(m *MailConfig) { m.Since = "" }, "", "first day"},
		"no mailbox":                 {func(m *MailConfig) { m.Mailbox = "" }, "", "mailbox"},
		"a password in the address":  {func(m *MailConfig) { m.IMAP = "imaps://sales:typed-7f3a@mail.brant.example" }, "", "environment variables only"},
		"a password and a bad port":  {func(m *MailConfig) { m.SMTP = "smtp://sales:typed-7f3a@mail.brant.example:x" }, "", "not a URL"},
		"a web address":              {func(m *MailConfig) { m.SMTP = "https://mail.brant.example" }, "", "smtps://"},
		"no IMAP user name":          {func(*MailConfig) {}, envIMAPUsername, envIMAPUsername},
		"no IMAP password":           {func(*MailConfig) {}, envIMAPPassword, envIMAPPassword},
		"no SMTP user name":          {func(*MailConfig) {}, envSMTPUsername, envSMTPUsername},
		"no SMTP password":           {func(*MailConfig) {}, envSMTPPassword, envSMTPPassword},
		"SMTP alone needs no IMAP's": {func(m *MailConfig) { m.IMAP, m.SentMailbox, m.Since, m.Mailbox = "", "", "", "" }, envIMAPPassword, "-"},
	} {
		cfg := good
		x.edit(&cfg)
		_, err := c.MailWorker(cfg, func(name string) string {
			if name == x.without {
				return ""
			}
			return env[name]
		})
		if x.want == "-" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), x.want) || strings.Contains(err.Error(), "7f3a") {
			t.Errorf("%s: %v, want %q and no secret", name, err, x.want)
		}
	}
}
