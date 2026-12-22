//go:build integration

package bootstrap_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/foundation/mail/mailtest"
)

// S7-07 as an operator runs it: brant-admin mail provisions the worker's system actor; brant-worker -mail
// does not start without the user name and password in the environment, and names the variables; with
// them it archives a message that arrives and sends a mail a person released, and ends well on SIGTERM. Its log
// names messages and mails by their IDs: no address, no subject, no user name, no password.
func TestTheMailWorkerServesAnAccountAsAProcess(t *testing.T) {
	w := newMailedWorld(t)
	dir := t.TempDir()
	for _, name := range []string{"brant-admin", "brant-worker"} {
		if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, name), "go.idp.xyz/idp-brant/cmd/"+name).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
	}
	out, err := exec.Command(filepath.Join(dir, "brant-admin"), "mail", "-tenant", w.tenant, "-company", "company.A", "-team", "trade").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "DONE mail "+w.tenant+"/company.A, authority epoch ") {
		t.Fatalf("brant-admin mail: %v\n%s", err, out)
	}

	worker := func() *exec.Cmd {
		return exec.Command(filepath.Join(dir, "brant-worker"), "-mail", "-mail-scope", w.tenant+"/company.A", "-mail-account", "office", "-mail-address", officeAddress,
			"-mail-imap", w.imap.URL, "-mail-since", "2026-12-01", "-mail-smtp", w.smtp.URL, "-mail-poll", "200ms")
	}
	if out, err = worker().CombinedOutput(); err == nil || !strings.Contains(string(out), "IDP_BRANT_MAIL_IMAP_USERNAME and IDP_BRANT_MAIL_IMAP_PASSWORD") {
		t.Fatalf("a worker without a user name: %v\n%s", err, out)
	}
	if n := w.count("company.A", "brant_evd.mail_account"); n != 0 {
		t.Fatal("it opened the account")
	}

	var logs bytes.Buffer
	serving := worker()
	serving.Env = append(os.Environ(), "IDP_BRANT_MAIL_IMAP_USERNAME="+mailtest.User, "IDP_BRANT_MAIL_IMAP_PASSWORD="+mailtest.Password,
		"IDP_BRANT_MAIL_SMTP_USERNAME="+mailtest.User, "IDP_BRANT_MAIL_SMTP_PASSWORD="+mailtest.Password)
	serving.Stdout, serving.Stderr = &logs, &logs
	w.must(serving.Start())
	ended := make(chan error, 1)
	go func() { ended <- serving.Wait() }()
	defer func() { _ = serving.Process.Kill() }()
	until := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(50 * time.Millisecond) {
			select {
			case err := <-ended:
				t.Fatalf("the worker ended before %s: %v\n%s", what, err, logs.String())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %s after 30 s", what)
			}
		}
	}
	until("account", func() bool { return w.count("company.A", "brant_evd.mail_account") == 1 })
	w.deliver(letter(heading("a@acme.example", buyerAddress, "Order"), "We order."))
	w.prepareMail("mail.1")
	w.releaseMail("mail.1", 1)
	until("message", func() bool { return len(w.messages(w.author, evdapi.MailMessageQuery{})) == 1 })
	until("sent mail", func() bool { return w.outgoing("mail.1").Status == evdapi.MailSent })
	w.must(serving.Process.Signal(syscall.SIGTERM))
	select {
	case err = <-ended:
	case <-time.After(30 * time.Second):
		t.Fatal("SIGTERM does not end the worker")
	}
	said := logs.String()
	if err != nil || !strings.Contains(said, "msg=stopped") || !strings.Contains(said, "mail_id=mail.1") || !strings.Contains(said, "message_id="+w.message(w.author, "Order").MessageID) {
		t.Fatalf("%v\n%s", err, said)
	}
	for _, private := range []string{buyerAddress, "Order", w.formal.Number, mailtest.User, mailtest.Password} {
		if strings.Contains(said, private) {
			t.Errorf("the log says %q", private)
		}
	}
	if len(w.smtp.Received()) != 1 {
		t.Fatalf("%d messages left", len(w.smtp.Received()))
	}
}
