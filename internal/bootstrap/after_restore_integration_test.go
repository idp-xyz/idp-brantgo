//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// The list a person works through after a restore with loss (deploy/postgres/after-restore.sql) runs on the
// migrated schema and names what was under way: the rights last given, the counters with the command that
// moves them on, the mail that would leave again, the account it leaves from, the quotation and the last step
// of each person. It looks at the audit trail of every context. scripts/dr-drill.sh runs the file itself with psql.
func TestTheListAfterARestoreNamesWhatWasUnderWay(t *testing.T) {
	w := newMailedWorld(t)
	w.worker() // opens the account
	w.releaseMail("mail.1", w.prepareMail("mail.1").RowVersion)

	raw, err := os.ReadFile("../../deploy/postgres/after-restore.sql")
	if err != nil {
		t.Fatal(err)
	}
	script := regexp.MustCompile(`(?m)^(\\|--).*\n`).ReplaceAllString(string(raw), "") // what psql itself reads
	statements := strings.Split(strings.TrimSpace(strings.ReplaceAll(script, ":hours", "4")), ";\n")
	if len(statements) != 12 {
		t.Fatalf("%d statements, want the view and eleven questions", len(statements))
	}

	ctx := context.Background()
	tx, err := pgtest.AppPool(t).Begin(ctx)
	w.must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
	w.must(err)
	answers := make([]string, len(statements)) // by number of the question; 0 is the view
	for i, s := range statements {
		rows, err := tx.Query(ctx, strings.TrimSuffix(s, ";"))
		w.must(err)
		lines, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			values, err := row.Values()
			return fmt.Sprintln(values...), err
		})
		if err != nil {
			t.Fatalf("question %d: %v", i, err)
		}
		answers[i] = strings.Join(lines, "")
	}
	for i, want := range map[int]string{
		2:  w.tenant + " company.A system:mail.worker system true ",
		3:  "brant-admin counter -tenant " + w.tenant + " -company company.A -type quote -to 11 ",
		4:  w.outgoing("mail.1").HeaderID,
		5:  " company.A office ",
		6:  "trd " + w.tenant + " company.A quote.1 quote.activate ",
		11: "mail.send mail.1 ",
	} {
		if !strings.Contains(answers[i], want) {
			t.Errorf("question %d does not name %q:\n%s", i, want, answers[i])
		}
	}

	var audited []string
	w.must(tx.QueryRow(ctx, `SELECT array_agg(schemaname || '.audit_event' ORDER BY schemaname) FROM pg_tables
		WHERE tablename = 'audit_event' AND schemaname LIKE 'brant\_%'`).Scan(&audited))
	read := regexp.MustCompile(`brant_[a-z]+\.audit_event`).FindAllString(statements[0], -1)
	if !slices.Equal(read, audited) {
		t.Errorf("the list reads %q, the database has %q", read, audited)
	}
}
