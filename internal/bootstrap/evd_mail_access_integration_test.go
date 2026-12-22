//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/mail/mailtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Who reads and sends the company's mail, what the database lets change of it, and that the mail
// servers' secrets are in no log, error or table, on PostgreSQL 16 (WBS S7-07; EVD-INV-002, EVD-INV-003;
// AI-DispatchAuthorization).

// mailTables are the tables of mail.
var mailTables = []string{"mail_account", "outgoing_mail", "outgoing_mail_attachment", "outgoing_mail_attempt", "mail_message", "mail_filing", "mail_message_raw",
	"mail_location", "mail_part", "mail_report"}

// personMailCommands runs each command a person has for mail as ctx, on the mail and the message named.
func (w *mailedWorld) personMailCommands(ctx context.Context, mailID, messageID string) map[string]error {
	out := map[string]error{}
	_, out["mail.prepare"] = w.c.EVD.PrepareMail(ctx, w.mailCmd("mail.by.another"))
	_, out["mail.send"] = w.c.EVD.SendMail(ctx, evdapi.SendMail{IdempotencyKey: w.key(), MailID: mailID, ExpectedVersion: 1})
	_, out["mail.cancel"] = w.c.EVD.CancelMail(ctx, evdapi.CancelMail{IdempotencyKey: w.key(), MailID: mailID, ExpectedVersion: 1, Reason: "x"})
	_, out["mail.reconcile"] = w.c.EVD.ReconcileMail(ctx, evdapi.ReconcileMail{IdempotencyKey: w.key(), MailID: mailID, ExpectedVersion: 1, Outcome: evdapi.MailDelivered, Evidence: "x"})
	_, out["mail.file"] = w.c.EVD.FileMail(ctx, evdapi.FileMail{IdempotencyKey: w.key(), MessageID: messageID, ExpectedVersion: 1, CustomerID: "customer.1"})
	_, out["mail.dismiss"] = w.c.EVD.DismissMail(ctx, evdapi.DismissMail{IdempotencyKey: w.key(), MessageID: messageID, ExpectedVersion: 1, Reason: "x"})
	return out
}

// EVD-INV-003, AI-DispatchAuthorization: people send the company's mail. An AI actor that was granted every
// permission, data scope company included, is refused each of a person's six commands, and so is the
// worker's own system actor; both only read. Each command needs its own permission: who prepares
// mail does not send it with that. A mail belongs to who prepared it, a message to the owner of its customer:
// their team sees them with data scope team, and for anybody else they do not exist, at whatever command
// or read. Company B sees and writes nothing of company A's, through EVD and in the database.
//
// EVD-INV-002, EVD-INV-003 in the database: neither the application nor the owner of the tables changes what was
// prepared, released or archived, sends a mail that was sent once more, or takes a filing back.
func TestPeopleSendMailAndEachSeesTheirOwn(t *testing.T) {
	w := newMailedWorld(t)
	wk := w.worker()
	w.prepareMail("mail.sent")
	w.releaseMail("mail.sent", 1)
	w.sendAll(wk)
	w.prepareMail("mail.1")
	w.arrive(letter(heading("a@acme.example", buyerAddress, "Order"), "We order.", enclosure{"po.txt", evdapi.MimeText, []byte("PO 1")}))
	message := w.message(w.author, "Order")
	scope := w.scope("company.A")

	worker := w.provision(bootstrap.Grant{Scope: scope, Actor: kernel.ActorRef{Kind: kernel.ActorSystem, ID: "system:other"}, Permissions: allPermissions, DataScope: "company"})
	agent := w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("ai", "agent.mail"), Permissions: allPermissions, DataScope: "company"})
	for who, c := range map[string]context.Context{"an AI actor": agent, "a system actor": worker} {
		for command, err := range w.personMailCommands(c, "mail.1", message.MessageID) {
			if code(err) != kernel.CodePermissionDenied {
				t.Errorf("%s: %s: %v", who, command, err)
			}
		}
	}
	if v, err := w.c.EVD.GetOutgoingMail(agent, "mail.1"); err != nil || v.Status != evdapi.MailPrepared || v.RowVersion != 1 {
		t.Fatalf("read by an AI actor %+v %v", v, err)
	}
	if got := w.evdAudit(evdapi.CommandSendMail, "rejected"); !slices.Contains(got, "mail.1 agent.mail") {
		t.Errorf("the AI actor's attempt is not audited: %v", got)
	}

	clerk := templatePermissions(t, "sales_clerk")
	person := func(id, dataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("human", id), Permissions: permissions, DataScope: authorizationScope(dataScope), Team: team})
	}
	for i, p := range []string{"mail.prepare", "mail.send", "mail.cancel", "mail.reconcile", "mail.file", "mail.dismiss"} {
		if !slices.Contains(clerk, p) {
			t.Errorf("a sales clerk does not hold %s", p)
		}
		denied := w.personMailCommands(person(fmt.Sprintf("clerk.%d", i), "team", "trade", without(clerk, p)), "mail.sent", message.MessageID)
		if code(denied[p]) != kernel.CodePermissionDenied {
			t.Errorf("without %s: %v", p, denied[p])
		}
	}
	mate := person("mate", "team", "trade", clerk)
	if v, err := w.c.EVD.GetOutgoingMail(mate, "mail.1"); err != nil || v.OwnerActorID != "editor" {
		t.Fatalf("a colleague reads %+v %v", v, err)
	}
	if v, err := w.c.EVD.GetFile(mate, message.Parts[1].FileID); err != nil || string(v.Content) != "PO 1" {
		t.Fatalf("a colleague reads what came with the message: %v", err)
	}
	company := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "boss.b"), Permissions: allPermissions, DataScope: "company"})
	for who, c := range map[string]context.Context{"another team": person("export.1", "team", "export", clerk), "own mail only": person("clerk.own", "own", "trade", clerk), "company B": company} {
		commands := w.personMailCommands(c, "mail.1", message.MessageID)
		for command, at := range map[string]string{"mail.send": "/args/mail_id", "mail.cancel": "/args/mail_id", "mail.reconcile": "/args/mail_id",
			"mail.file": "/args/message_id", "mail.dismiss": "/args/message_id"} {
			if err := commands[command]; code(err) != kernel.CodeNotFound || path(err) != at {
				t.Errorf("%s: %s: %v at %s", who, command, err, path(err))
			}
		}
		_, e1 := w.c.EVD.GetOutgoingMail(c, "mail.1")
		_, e2 := w.c.EVD.GetMailMessage(c, message.MessageID)
		_, e3 := w.c.EVD.GetRawMail(c, message.MessageID)
		_, e4 := w.c.EVD.GetFile(c, message.Parts[1].FileID)
		_, e5 := w.c.EVD.GetSource(c, message.Parts[0].SourceID)
		for i, err := range []error{e1, e2, e3, e4, e5} {
			if code(err) != kernel.CodeNotFound {
				t.Errorf("%s: read %d: %v", who, i, err)
			}
		}
		mails, err := w.c.EVD.ListOutgoingMails(c, evdapi.OutgoingMailQuery{})
		w.must(err)
		if n := len(w.messages(c, evdapi.MailMessageQuery{})); n != 0 || len(mails.Mails) != 0 {
			t.Errorf("%s: %d messages and %d mails listed", who, n, len(mails.Mails))
		}
	}
	for _, table := range mailTables {
		a, b := w.count("company.A", "brant_evd."+table), w.count("company.B", "brant_evd."+table)
		if b != 0 || (a == 0 && table != "mail_report") {
			t.Errorf("%s: %d rows in company A, %d in company B", table, a, b)
		}
	}

	other := strings.ReplaceAll(`INSERT INTO brant_evd.mail_account (tenant_id, company_id, account_ref, address, receives, sends, row_version, opened_at, updated_at)
		VALUES ('TENANT', 'company.A', 'theirs', 'x@brant.example', true, true, 1, now(), now())`, "TENANT", w.tenant)
	if err := w.exec("company.B", other); sqlCode(err) != "42501" {
		t.Errorf("company B opens an account of company A: %v", err)
	}
	next := ", row_version = row_version + 1"
	for sql, want := range map[string][2]string{ // as the application, as the owner of the tables
		"UPDATE brant_evd.outgoing_mail SET body_text = 'x'" + next + " WHERE mail_id = 'mail.1'":                                     {"42501", "23000"},
		"UPDATE brant_evd.outgoing_mail SET to_addresses = '{x@y.example}'" + next + " WHERE mail_id = 'mail.1'":                      {"42501", "23000"},
		"UPDATE brant_evd.outgoing_mail SET status = 'released', attempt = 2, sent_at = NULL" + next + " WHERE mail_id = 'mail.sent'": {"23000", "23000"},
		"UPDATE brant_evd.outgoing_mail SET status = 'sent', sent_at = now()" + next + " WHERE mail_id = 'mail.1'":                    {"23000", "23000"},
		"DELETE FROM brant_evd.outgoing_mail WHERE mail_id = 'mail.1'":                                                                {"42501", "23000"},
		"DELETE FROM brant_evd.outgoing_mail_attachment WHERE mail_id = 'mail.1'":                                                     {"42501", "23000"},
		"UPDATE brant_evd.outgoing_mail_attempt SET outcome = 'not_sent' WHERE mail_id = 'mail.sent'":                                 {"23000", "23000"},
		"UPDATE brant_evd.outgoing_mail_attempt SET started_at = NULL WHERE mail_id = 'mail.sent'":                                    {"23000", "23000"},
		"UPDATE brant_evd.outgoing_mail_attempt SET content_sha256 = repeat('0', 64) WHERE mail_id = 'mail.sent'":                     {"42501", "23000"},
		"UPDATE brant_evd.mail_message SET subject = 'x'" + next:                                                                      {"42501", "23000"},
		"UPDATE brant_evd.mail_message SET status = 'unfiled', customer_id = NULL, object_type = NULL, object_id = NULL" + next:       {"23000", "23000"},
		"UPDATE brant_evd.mail_message SET status = 'dismissed', customer_id = NULL, object_type = NULL, object_id = NULL":            {"23000", "23000"},
		"UPDATE brant_evd.mail_filing SET customer_id = 'customer.2'":                                                                 {"42501", "23000"},
		"DELETE FROM brant_evd.mail_part":     {"42501", "23000"},
		"DELETE FROM brant_evd.mail_location": {"42501", "23000"},
		"UPDATE brant_evd.mail_message_raw SET content = 'x', sha256 = encode(sha256('x'), 'hex')":                                      {"42501", "23000"},
		"UPDATE brant_evd.mail_account SET address = 'x@brant.example' WHERE account_ref = 'office' AND tenant_id = '" + w.tenant + "'": {"42501", ""},
	} {
		if err := w.exec("company.A", sql); sqlCode(err) != want[0] {
			t.Errorf("the application: %s: %v", sql, err)
		}
		if err := oeqvOwner(w.trdWorld, sql); want[1] != "" && sqlCode(err) != want[1] {
			t.Errorf("the owner of the tables: %s: %v", sql, err)
		}
	}
	w.sendAll(wk)
	if v := w.outgoing("mail.sent"); len(w.smtp.Received()) != 1 || v.Status != evdapi.MailSent {
		t.Fatalf("%d messages left, %+v", len(w.smtp.Received()), v)
	}
}

// S7-07 acceptance "凭证仅环境变量不入库": the user names and passwords of the mail servers come from the
// environment and are nowhere else. A worker with a wrong password is refused by servers that repeat what it
// said in their answer; then a worker with the right one reads and sends. Neither the errors, the
// complete debug log, nor any table of any context that company A reads holds a user name or a password, plain, in hexadecimal
// or in Base64, or the pair as SASL PLAIN sends it. The search finds what is there: the account's address.
func TestTheMailServersSecretsAreNowhere(t *testing.T) {
	const wrong = "wr0ng-S3cret/of+the-office"
	w := newMailedWorld(t)
	ctx := context.Background()
	w.imap.Create(t, "Sent")
	cfg := w.config()
	cfg.SentMailbox = "Sent"
	mistaken, err := w.c.MailWorker(cfg, func(name string) string {
		if strings.HasSuffix(name, "_PASSWORD") {
			return wrong
		}
		return secrets(name)
	})
	w.must(err)
	w.must(mistaken.Open(ctx))
	w.deliver(letter(heading("a@acme.example", buyerAddress, "Order"), "We order."))
	w.prepareMail("mail.1")
	w.releaseMail("mail.1", 1)
	refused := mistaken.Receive(ctx)
	if refused == nil {
		t.Fatal("a wrong password reads mail")
	}
	sending := mistaken.Send(ctx)
	v := w.outgoing("mail.1")
	if a := v.Attempts[0]; v.Status != evdapi.MailNotSent && v.Status != evdapi.MailRefused || a.Stage != "auth" || a.Detail == "" {
		t.Fatalf("a wrong password sends mail: %+v %v", v, sending)
	}
	w.releaseMail("mail.1", v.RowVersion)
	wk := w.opened(w.c, cfg)
	w.must(wk.Receive(ctx))
	w.sendAll(wk)
	if v = w.outgoing("mail.1"); v.Status != evdapi.MailSent || len(w.messages(w.author, evdapi.MailMessageQuery{})) != 1 {
		t.Fatalf("with the right password %+v", v)
	}

	var needles []string
	for _, s := range []string{mailtest.User, mailtest.Password, wrong, "\x00" + mailtest.User + "\x00" + mailtest.Password, "\x00" + mailtest.User + "\x00" + wrong} {
		if !strings.Contains(s, "\x00") {
			needles = append(needles, s)
		}
		needles = append(needles, hex.EncodeToString([]byte(s)), base64.StdEncoding.EncodeToString([]byte(s)))
	}
	said := fmt.Sprintf("%v\n%v\n%s", refused, sending, w.log.String())
	for _, n := range needles {
		if strings.Contains(said, n) {
			t.Errorf("the worker says %q", n)
		}
	}
	if !strings.Contains(said, "mail.1") {
		t.Error("the log is not the worker's")
	}
	if got := w.holding(needles...); len(got) != 0 {
		t.Errorf("tables that hold a secret: %v", got)
	}
	if got := w.holding(officeAddress); !slices.Contains(got, "brant_evd.outgoing_mail") || !slices.Contains(got, "brant_evd.mail_account") {
		t.Errorf("the search does not find what is there: %v", got)
	}
}

// holding are the tables of the contexts and of the Outbox in which company.A sees a row that holds one of values
// in the text of its columns; binary columns read as hexadecimal.
func (w *world) holding(values ...string) []string {
	w.t.Helper()
	db, done := w.helperDB()
	defer done()
	var out []string
	w.must(bento.ScopeTransactor{DB: db, Scope: w.scope("company.A")}.WithinTransaction(context.Background(), func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		rows, err := exec.Query(ctx, `SELECT schemaname || '.' || tablename FROM pg_tables WHERE (schemaname LIKE 'brant\_%' AND schemaname NOT LIKE 'brant\_t\_%' OR schemaname = 'bento')
			AND CASE WHEN has_schema_privilege(schemaname, 'USAGE') THEN has_table_privilege(schemaname || '.' || tablename, 'SELECT') ELSE false END ORDER BY 1`)
		if err != nil {
			return err
		}
		tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(tables) < 50 {
			w.t.Fatalf("only %d tables to search", len(tables))
		}
		for _, table := range tables {
			var found bool
			if err = exec.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` r WHERE EXISTS (SELECT 1 FROM unnest($1::text[]) v WHERE position(v IN r::text) > 0))`, values).
				Scan(&found); err != nil {
				return fmt.Errorf("%s: %w", table, err)
			}
			if found {
				out = append(out, table)
			}
		}
		return nil
	}))
	return out
}
