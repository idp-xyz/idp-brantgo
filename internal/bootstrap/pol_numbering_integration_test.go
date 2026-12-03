//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Unit S7-10 (owner decision 2026-12-02): every document number is formed by the numbering of the
// platform library, and nothing a user already has changes. These tests run POL's commands on
// PostgreSQL 16. POL's clock is set where a test needs a certain year, month or instant; the
// command ledger and every other context keep the system clock.

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

// at sets POL's clock.
func (w *world) at(t time.Time) { w.c.POL.Clock = fixedClock{t.UTC()} }

// longAgo is the validity start of the sequences of tests that issue in a chosen year.
var longAgo = time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)

// numberSequence publishes a number_sequence valid since longAgo. POL's clock is at longAgo while it
// does, so the sequence is in force at whatever instant the test issues at afterwards, and is left
// there: the caller sets the instant of its issues.
func (w *world) numberSequence(editor, reviewer context.Context, id string, n polapi.NumberSequence) polapi.ConfigRef {
	w.t.Helper()
	w.at(longAgo)
	return w.configure(editor, reviewer, polapi.KindNumberSequence, id, 0, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &n}, true)
}

func templateSequence(documentType, template, reset, zone string) polapi.NumberSequence {
	return polapi.NumberSequence{DocumentType: documentType, Template: template, Reset: reset, TimeZone: zone}
}

// issue issues the number of a business reference under a key of its own.
func (w *world) issue(ctx context.Context, seq polapi.ConfigRef, ref string) (string, error) {
	r, err := w.c.POL.IssueNumber(ctx, polapi.IssueNumber{IdempotencyKey: w.key(), Sequence: seq, BusinessRef: ref})
	return r.ObjectID, err
}

func (w *world) mustIssue(ctx context.Context, seq polapi.ConfigRef, ref, want string) {
	w.t.Helper()
	if got, err := w.issue(ctx, seq, ref); err != nil || got != want {
		w.t.Fatalf("%s of %s: %s, %v; want %s", ref, seq.ConfigID, got, err, want)
	}
}

// counters returns "document_type period last_value" of company.A's counters, sorted.
func (w *world) counters() []string {
	w.t.Helper()
	var out []string
	w.must(w.query("company.A", `SELECT document_type || ' ' || period || ' ' || last_value FROM brant_pol.number_counter ORDER BY 1`,
		func(rows pgx.Rows) error {
			var s string
			err := rows.Scan(&s)
			out = append(out, s)
			return err
		}))
	return out
}

// query runs a read as the application role in company's scope.
func (w *world) query(company, sql string, each func(pgx.Rows) error) error {
	pool := pgtest.AppPool(w.t)
	defer pool.Close()
	tx, err := pool.Begin(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	sc := w.scope(company)
	if _, err = tx.Exec(context.Background(), `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`,
		string(sc.Tenant), string(sc.Company)); err != nil {
		return err
	}
	rows, err := tx.Query(context.Background(), sql)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// polMigrations returns the SQL of POL's migration files for schema: those before the period
// migration (000001 to 000009) as one script, and 000010. The files are the applied ones, read from
// migrations/pol, with the schema's name in place of brant_pol.
func polMigrations(t *testing.T, schema string) (before, period string) {
	t.Helper()
	files, err := filepath.Glob("../../migrations/pol/*.sql")
	if err != nil || len(files) < 10 {
		t.Fatalf("POL's migrations: %v, %v", files, err)
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sql := strings.ReplaceAll(string(raw), "brant_pol", schema)
		switch name := filepath.Base(f); {
		case name < "000010":
			before += strings.Replace(sql, "CREATE SCHEMA "+schema+";", "", 1) + "\n"
		case name == "000010_pol_number_period.sql":
			period = sql
		}
	}
	if period == "" {
		t.Fatal("migrations/pol/000010_pol_number_period.sql is missing")
	}
	return before, period
}

// oldPOL is a schema with POL's tables as migrations 000001 to 000009 made them, for the tests of
// migration 000010, and the SQL of 000010 for it.
type oldPOL struct {
	t        *testing.T
	migrator *pgxpool.Pool
	schema   string
	period   string
}

func newOldPOL(t *testing.T) *oldPOL {
	o := &oldPOL{t: t, migrator: pgtest.MigratorPool(t)}
	o.schema = pgtest.SchemaFunc(t, o.migrator, pgtest.AppPool(t), "brant_t_pol_", func(name string) string {
		var before string
		before, o.period = polMigrations(t, name)
		return before
	})
	return o
}

// in runs fn in a transaction of the migrator with the scope of tenant and company set, which the
// row level security of every table needs for reading and writing rows.
func (o *oldPOL) in(tenant, company string, fn func(tx pgx.Tx) error) error {
	ctx := context.Background()
	tx, err := o.migrator.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`, tenant, company); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (o *oldPOL) exec(tenant, company, sql string, args ...any) error {
	return o.in(tenant, company, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), sql, args...)
		return err
	})
}

func (o *oldPOL) rows(tenant, company, sql string) []string {
	o.t.Helper()
	var out []string
	err := o.in(tenant, company, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(), sql)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		o.t.Fatal(err)
	}
	return out
}

// load stores the old code's rows (testdata/pol_numbers_before_s710.sql) for tenant and company.
func (o *oldPOL) load(tenant, company string) {
	o.t.Helper()
	fixture, err := os.ReadFile("testdata/pol_numbers_before_s710.sql")
	if err != nil {
		o.t.Fatal(err)
	}
	sql := strings.NewReplacer("{{schema}}", o.schema, "{{tenant}}", tenant, "'company.A'", "'"+company+"'").Replace(string(fixture))
	if err = o.exec(tenant, company, sql); err != nil {
		o.t.Fatal(err)
	}
}

// migrate applies migration 000010 the way brant-migrate applies a file: as the migrator, in one
// transaction, with no scope set. The migrator owns the tables and does not bypass row level
// security, so nothing in the file may depend on seeing a row.
func (o *oldPOL) migrate() error {
	ctx := context.Background()
	tx, err := o.migrator.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, o.period); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Continuity. Companies numbered their documents before this unit: the rows of
// testdata/pol_numbers_before_s710.sql were written by the code of main 3361089 into the tables of
// migrations 000001 to 000009 (a counter of a year, year an integer). They are loaded, for two
// companies of one tenant and a company of another, into a schema built from those migration
// files; migration 000010 is applied to it as brant-migrate applies it; and the migrated rows are
// handed to today's POL. Then: every number already issued is found again by its business
// reference; every counter continues (the next quote after QT-2026-000009 is QT-2026-000010), in
// each company; the published revisions are what they were, data and hash, and today's code
// computes that hash for that content; and the next year starts at 1 in the sequence's time zone.
// Nothing of the state before is written by today's code.
func TestNumbersContinueAcrossThePeriodMigration(t *testing.T) {
	w := newWorld(t)
	old := newOldPOL(t)
	schema := old.schema
	otherTenant := pgtest.UniqueID(t, "tenant.")
	scopes := [][2]string{{w.tenant, "company.A"}, {w.tenant, "company.B"}, {otherTenant, "company.A"}}

	// Before: the old tables and the old code's rows.
	const issuedRows = `SELECT concat_ws(' ', document_number, document_type, %s, sequence_value, business_ref, sequence_config_id,
		sequence_revision, issued_by_kind, issued_by_id, authority_epoch, issued_at AT TIME ZONE 'UTC') FROM %s.issued_number ORDER BY 1`
	const counterRows = `SELECT concat_ws(' ', document_type, %[1]s, pg_typeof(%[1]s), last_value, updated_at AT TIME ZONE 'UTC') FROM %[2]s.number_counter ORDER BY 1`
	issuedBefore, countersBefore := map[[2]string][]string{}, map[[2]string][]string{}
	for _, sc := range scopes {
		old.load(sc[0], sc[1])
		issuedBefore[sc] = old.rows(sc[0], sc[1], fmt.Sprintf(issuedRows, "year", schema))
		countersBefore[sc] = old.rows(sc[0], sc[1], fmt.Sprintf(counterRows, "year", schema))
		if len(issuedBefore[sc]) != 13 || !slices.Equal(countersBefore[sc], []string{"invoice 2026 integer 3 2026-12-02 09:16:49.293735",
			"purchase_order 2026 integer 1 2026-12-02 09:16:49.326016", "quote 2026 integer 9 2026-12-02 09:16:49.246606"}) {
			t.Fatalf("the state before in %v: %d numbers, counters %q", sc, len(issuedBefore[sc]), countersBefore[sc])
		}
	}

	w.must(old.migrate())
	for _, sc := range scopes {
		if after := old.rows(sc[0], sc[1], fmt.Sprintf(issuedRows, "period", schema)); !slices.Equal(after, issuedBefore[sc]) {
			t.Fatalf("issued numbers of %v changed:\n%q\n%q", sc, issuedBefore[sc], after)
		}
		after := old.rows(sc[0], sc[1], fmt.Sprintf(counterRows, "period", schema))
		for i, c := range countersBefore[sc] {
			if after[i] != strings.Replace(c, " integer ", " text ", 1) {
				t.Fatalf("counter %q of %v became %q", c, sc, after[i])
			}
		}
	}
	// What protected the rows still does: issued numbers are immutable, a counter only counts up, a
	// counter value is issued once, and an issued number belongs to a counter.
	for name, sql := range map[string]string{
		"an issued number is updated":  `UPDATE %s.issued_number SET business_ref = 'other' WHERE document_number = 'QT-2026-000001'`,
		"an issued number is deleted":  `DELETE FROM %s.issued_number WHERE document_number = 'QT-2026-000001'`,
		"a counter counts down":        `UPDATE %s.number_counter SET last_value = 1 WHERE document_type = 'quote'`,
		"a counter is deleted":         `DELETE FROM %s.number_counter WHERE document_type = 'quote'`,
		"a counter changes its period": `UPDATE %s.number_counter SET period = '2027', last_value = 10 WHERE document_type = 'quote'`,
		"a counter value is issued twice": `INSERT INTO %[1]s.issued_number SELECT tenant_id, company_id, 'QT-2026-DUP', document_type, period, sequence_value,
			'quote.dup', sequence_kind, sequence_config_id, sequence_revision, issued_by_kind, issued_by_id, authority_epoch, issued_at
			FROM %[1]s.issued_number WHERE document_number = 'QT-2026-000001'`,
		"a number without a counter": `INSERT INTO %[1]s.issued_number SELECT tenant_id, company_id, 'QT-202612-00001', document_type, '202612', sequence_value,
			'quote.nocounter', sequence_kind, sequence_config_id, sequence_revision, issued_by_kind, issued_by_id, authority_epoch, issued_at
			FROM %[1]s.issued_number WHERE document_number = 'QT-2026-000001'`,
		"a period that is no key": `INSERT INTO %s.number_counter (tenant_id, company_id, document_type, period, last_value, updated_at)
			VALUES ('` + w.tenant + `', 'company.A', 'quote', '2026-12', 1, now())`,
		"a document type that is no code": `INSERT INTO %s.number_counter (tenant_id, company_id, document_type, period, last_value, updated_at)
			VALUES ('` + w.tenant + `', 'company.A', 'Quote 1', '2026', 1, now())`,
	} {
		if err := old.exec(w.tenant, "company.A", fmt.Sprintf(sql, schema)); err == nil {
			t.Errorf("after the migration %s", name)
		}
	}
	// A row another scope does not see is still none of its rows.
	if n := old.rows(otherTenant, "company.B", fmt.Sprintf(`SELECT count(*)::text FROM %s.issued_number`, schema)); n[0] != "0" {
		t.Fatalf("a company without numbers reads %s", n[0])
	}

	// The migrated rows become the companies' rows in brant_pol.
	for _, sc := range scopes {
		for _, table := range []string{"config_root", "config_revision", "number_counter", "issued_number"} {
			w.must(old.exec(sc[0], sc[1], fmt.Sprintf(`INSERT INTO brant_pol.%[1]s SELECT * FROM %[2]s.%[1]s`, table, schema)))
		}
	}
	editor, reviewer := w.polActors()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	w.must(err)
	w.at(time.Date(2026, 12, 15, 10, 0, 0, 0, shanghai))
	ref := func(id string) polapi.ConfigRef {
		return polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: id, Revision: 1}
	}
	quote, invoice, po := ref("quote.seq"), ref("invoice.seq"), ref("po.seq")

	// Every number issued before is found again by its business reference, by anyone who may issue.
	for i := 1; i <= 9; i++ {
		w.mustIssue(reviewer, quote, "quote."+strconv.Itoa(i), fmt.Sprintf("QT-2026-%06d", i))
	}
	for i := 1; i <= 3; i++ {
		w.mustIssue(editor, invoice, "shipment."+strconv.Itoa(i), fmt.Sprintf("CI-2026-%04d", i))
	}
	w.mustIssue(editor, po, "commitment.1", "PO-2-2026-000000000001")
	if n := w.count("company.A", "brant_pol.issued_number"); n != 13 {
		t.Fatalf("asking again issued numbers: %d", n)
	}
	// A reference of the old numbers still conflicts with another sequence of its document type.
	other := w.legacySequence("quote.seq.2", templateSequence(polapi.DocumentTypeQuote, "Q2-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "UTC"))
	w.at(time.Date(2026, 12, 15, 10, 0, 0, 0, shanghai))
	_, err = w.issue(editor, other, "quote.3")
	w.want(err, polapi.CodeBusinessKeyConflict)

	// Every counter continues where the old code left it.
	w.mustIssue(editor, quote, "quote.10", "QT-2026-000010")
	w.mustIssue(editor, quote, "quote.11", "QT-2026-000011")
	w.mustIssue(editor, invoice, "shipment.4", "CI-2026-0004")
	w.mustIssue(editor, po, "commitment.2", "PO-2-2026-000000000002")
	if got := w.counters(); !slices.Equal(got, []string{"invoice 2026 4", "purchase_order 2026 2", "quote 2026 11"}) {
		t.Fatalf("counters %q", got)
	}

	// The published revisions are what the old code stored: hash, data and status.
	for id, want := range map[string]struct {
		hash string
		data polapi.NumberSequence
	}{
		"quote.seq": {"79a61404814e42672decb89de542d15b6789e6a2daf6f64e248a1ba70e81192a", polapi.NumberSequence{
			DocumentType: polapi.DocumentTypeQuote, Prefix: "QT-", Width: 6, Reset: polapi.ResetAnnual, TimeZone: "Asia/Shanghai"}},
		"invoice.seq": {"b375e61f34de6deb4108ca748dbc589c0f9d20a29402d4beabc8cfbd82d3823d", polapi.NumberSequence{
			DocumentType: polapi.DocumentTypeInvoice, Prefix: "CI-", Width: 4, Reset: polapi.ResetAnnual, TimeZone: "UTC"}},
		"po.seq": {"8a883902fe276fefb89aa8d35c380c37bbde1e74541af92d30467c9c2d930073", polapi.NumberSequence{
			DocumentType: polapi.DocumentTypePurchaseOrder, Prefix: "PO-2-", Width: 12, Reset: polapi.ResetAnnual, TimeZone: "America/Los_Angeles"}},
	} {
		v, err := w.c.POL.GetConfig(editor, polapi.KindNumberSequence, id)
		w.must(err)
		if len(v.Revisions) != 1 || v.ActiveRevision != 1 || v.Revisions[0].ContentHash != want.hash || v.Revisions[0].Data.NumberSequence == nil ||
			*v.Revisions[0].Data.NumberSequence != want.data {
			t.Errorf("%s: %+v", id, v.Revisions)
		}
	}
	// The stored data is the old code's, untouched.
	raw := w.revisionData("quote.seq")
	if raw != `{"reset": "annual", "width": 6, "prefix": "QT-", "time_zone": "Asia/Shanghai", "document_type": "quote"}` {
		t.Fatalf("quote.seq stores %s", raw)
	}

	// Today's code computes, for the content the old code stored, the hash the old code stored: the
	// same content saved as a draft of another sequence has it.
	_, err = w.saveConfig(editor, polapi.KindNumberSequence, "quote.seq.again", 0, time.Date(2026, 12, 2, 8, 16, 49, 0, time.UTC), time.Time{},
		polapi.ConfigData{NumberSequence: &polapi.NumberSequence{DocumentType: polapi.DocumentTypeQuote, Prefix: "QT-", Width: 6,
			Reset: polapi.ResetAnnual, TimeZone: "Asia/Shanghai"}})
	w.must(err)
	again, err := w.c.POL.GetConfig(editor, polapi.KindNumberSequence, "quote.seq.again")
	w.must(err)
	if again.Revisions[0].ContentHash != "79a61404814e42672decb89de542d15b6789e6a2daf6f64e248a1ba70e81192a" {
		t.Fatalf("today's code hashes the old content to %s", again.Revisions[0].ContentHash)
	}

	// The other company of the tenant and the company of the other tenant continue the same way,
	// each from its own counters.
	for _, sc := range scopes[1:] {
		scope := kernel.Scope{Tenant: kernel.TenantID(sc[0]), Company: kernel.CompanyID(sc[1])}
		clerk := w.provision(bootstrap.Grant{Scope: scope, Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "editor"},
			Permissions: allPermissions, DataScope: "company", Team: "trade"})
		w.mustIssue(clerk, quote, "quote.9", "QT-2026-000009")
		w.mustIssue(clerk, quote, "quote.10", "QT-2026-000010")
		w.mustIssue(clerk, invoice, "shipment.4", "CI-2026-0004")
	}

	// The year turns in the sequence's time zone: 2027 has begun in Shanghai, not in UTC or Los Angeles.
	w.at(time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC))
	w.mustIssue(editor, quote, "quote.12", "QT-2027-000001")
	w.mustIssue(editor, invoice, "shipment.5", "CI-2026-0005")
	w.mustIssue(editor, po, "commitment.3", "PO-2-2026-000000000003")
	w.mustIssue(editor, quote, "quote.9", "QT-2026-000009") // a reference of last year keeps last year's number
	if got := w.counters(); !slices.Equal(got, []string{"invoice 2026 5", "purchase_order 2026 3", "quote 2026 11", "quote 2027 1"}) {
		t.Fatalf("counters %q", got)
	}
	// The event of a number says the year, as it always did, and the period.
	var last map[string]any
	for _, e := range w.events("company.A", polapi.Source) {
		if e.Type == polapi.EventNumberIssued && e.Payload["document_number"] == "QT-2027-000001" {
			last = e.Payload
		}
	}
	if last == nil || last["year"] != float64(2027) || last["period"] != "2027" || last["sequence_value"] != float64(1) ||
		last["business_ref"] != "quote.12" || last["sequence_config_id"] != "quote.seq" || last["document_type"] != "quote" {
		t.Fatalf("event %v", last)
	}
}

// revisionData returns the stored data of revision 1 of a number sequence of company.A.
func (w *world) revisionData(id string) string {
	w.t.Helper()
	var raw string
	w.must(w.query("company.A", `SELECT data::text FROM brant_pol.config_revision WHERE kind = 'number_sequence' AND config_id = '`+id+`' AND revision = 1`,
		func(rows pgx.Rows) error { return rows.Scan(&raw) }))
	return raw
}

// Every shape of sequence that existed, a prefix and a width from 4 to 12, issues byte for byte the
// number the old code issued, from a stored counter, and is exhausted where the old code was. The
// vectors are the old code's output (adapters/docnumber/testdata/legacy_numbers.tsv, 2430 of which
// the adapter's unit test checks every one); here ten sequences, one per prefix, with every width,
// the years 2000, 2026 and 9999 and all seven document types, take their nine vectors each through
// number.issue. The counter of each is put where the vector says with SQL, not by issuing.
func TestPrefixSequencesIssueTheNumbersTheOldCodeIssued(t *testing.T) {
	w := newWorld(t)
	editor, _ := w.polActors()
	raw, err := os.ReadFile("../contexts/pol/internal/adapters/docnumber/testdata/legacy_numbers.tsv")
	w.must(err)
	type vector struct {
		last int64
		want string
	}
	vectors := map[string][]vector{} // prefix, width, year
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 5 {
			last, _ := strconv.ParseInt(f[3], 10, 64)
			key := f[0] + " " + f[1] + " " + f[2]
			vectors[key] = append(vectors[key], vector{last, f[4]})
		}
	}
	prefixes := []string{"QT-", "Q2-", "CI-", "PO-", "SC-", "RFQ-", "A", "7", "ABCDEFGHIJKLMNO-", "X-Y-"}
	types := []string{polapi.DocumentTypeRfq, polapi.DocumentTypeQuote, polapi.DocumentTypeOrder, polapi.DocumentTypePurchaseOrder,
		polapi.DocumentTypeInvoice, polapi.DocumentTypeProformaInvoice, polapi.DocumentTypePackingList}
	years := []int{2000, 2026, 9999}
	issued := 0
	for i, prefix := range prefixes {
		width, documentType, year := 4+i%9, types[i%7], years[i%3] // ten distinct counters
		vs := vectors[prefix+" "+strconv.Itoa(width)+" "+strconv.Itoa(year)]
		if len(vs) != 9 {
			t.Fatalf("%s %d %d: %d vectors", prefix, width, year, len(vs))
		}
		sort.Slice(vs, func(a, b int) bool { return vs[a].last < vs[b].last })
		id := "seq." + strconv.Itoa(i)
		// Several of these sequences are of one document type, as the old code allowed: stored as a
		// company from before the one-rule invariant has them (legacySequence).
		seq := w.legacySequence(id, polapi.NumberSequence{DocumentType: documentType, Prefix: prefix, Width: width,
			Reset: polapi.ResetAnnual, TimeZone: "UTC"})
		w.at(time.Date(year, 7, 1, 12, 0, 0, 0, time.UTC))
		at := int64(0)
		for j, v := range vs {
			switch {
			case v.last == at:
			case at == 0:
				w.must(w.exec("company.A", fmt.Sprintf(`INSERT INTO brant_pol.number_counter (tenant_id, company_id, document_type, period, last_value,
					updated_at) VALUES ('%s', 'company.A', '%s', '%d', %d, now())`, w.tenant, documentType, year, v.last)))
			default:
				w.must(w.exec("company.A", fmt.Sprintf(`UPDATE brant_pol.number_counter SET last_value = %d WHERE document_type = '%s' AND period = '%d'`,
					v.last, documentType, year)))
			}
			at = v.last
			number, err := w.issue(editor, seq, id+"."+strconv.Itoa(j))
			if err != nil {
				if got := code(err) + " " + path(err); got != v.want {
					t.Errorf("%s width %d in %d after %d: %s, want %s", prefix, width, year, v.last, got, v.want)
				}
				continue
			}
			if at, issued = at+1, issued+1; number != v.want {
				t.Errorf("%s width %d in %d after %d: %s, want %s", prefix, width, year, v.last, number, v.want)
			}
		}
		if got := w.counters(); !slices.Contains(got, fmt.Sprintf("%s %d %d", documentType, year, at)) {
			t.Errorf("%s width %d: the counter is not at %d: %q", prefix, width, at, got)
		}
	}
	if n := w.count("company.A", "brant_pol.issued_number"); n != issued || issued != 78 || len(w.counters()) != 10 {
		t.Fatalf("%d numbers stored, %d issued, counters %q", n, issued, w.counters())
	}
}

// A period turns at its boundary instant in the sequence's time zone, for every reset: the last
// microsecond of a period (kernel.Instant counts microseconds) issues from its counter, the next
// instant starts the next counter at 1, and a reference numbered in the old period keeps its number.
func TestPeriodsTurnInTheSequenceTimeZone(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	utc := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }
	for i, c := range []struct {
		n                    polapi.NumberSequence
		turn                 time.Time // the first instant of a period in the sequence's zone
		before, first        string
		periodBefore, period string
	}{
		{templateSequence(polapi.DocumentTypeInvoice, "STMT-{yyyy}{mm}-{seq:5}", polapi.ResetMonthly, "Asia/Shanghai"), utc(2026, 11, 30, 16),
			"STMT-202611-%05d", "STMT-202612-00001", "202611", "202612"},
		{templateSequence(polapi.DocumentTypeQuote, "Q{yy}{q}-{seq:4}", polapi.ResetQuarterly, "America/Los_Angeles"), utc(2026, 10, 1, 7),
			"Q263-%04d", "Q264-0001", "2026Q3", "2026Q4"},
		{templateSequence(polapi.DocumentTypePackingList, "PL{yyyy}{mm}{dd}-{seq:4}", polapi.ResetDaily, "Europe/Berlin"), utc(2026, 6, 30, 22),
			"PL20260630-%04d", "PL20260701-0001", "20260630", "20260701"},
		{templateSequence(polapi.DocumentTypeOrder, "SC{yyyy}-{seq36:4}", polapi.ResetAnnual, "Asia/Shanghai"), utc(2026, 12, 31, 16),
			"SC2026-%04d", "SC2027-0001", "2026", "2027"},
		{polapi.NumberSequence{DocumentType: polapi.DocumentTypeProformaInvoice, Prefix: "PI-", Width: 5, Reset: polapi.ResetAnnual,
			TimeZone: "Asia/Shanghai"}, utc(2026, 12, 31, 16), "PI-2026-%05d", "PI-2027-00001", "2026", "2027"},
	} {
		id := "seq." + strconv.Itoa(i)
		seq := w.numberSequence(editor, reviewer, id, c.n)
		w.at(c.turn.Add(-time.Microsecond))
		w.mustIssue(editor, seq, id+".a", fmt.Sprintf(c.before, 1))
		w.mustIssue(editor, seq, id+".b", fmt.Sprintf(c.before, 2))
		w.at(c.turn)
		w.mustIssue(editor, seq, id+".c", c.first)
		w.mustIssue(editor, seq, id+".a", fmt.Sprintf(c.before, 1))
		got := w.counters()
		if !slices.Contains(got, c.n.DocumentType+" "+c.periodBefore+" 2") || !slices.Contains(got, c.n.DocumentType+" "+c.period+" 1") {
			t.Errorf("%s: counters %q", c.n.Template, got)
		}
	}
	// A sequence that never resets has one counter, whatever the year.
	never := w.numberSequence(editor, reviewer, "po.seq", templateSequence(polapi.DocumentTypePurchaseOrder, "PO-{seq:8}", polapi.ResetNever, "Asia/Shanghai"))
	w.at(utc(2026, 12, 31, 15))
	w.mustIssue(editor, never, "po.1", "PO-00000001")
	w.at(utc(2031, 1, 1, 0))
	w.mustIssue(editor, never, "po.2", "PO-00000002")
	if got := w.counters(); !slices.Contains(got, "purchase_order  2") || len(got) != 11 {
		t.Fatalf("counters %q", got)
	}
}

// Parallel issues never duplicate (POL-INV-005), in a monthly sequence as in a yearly one, when all
// race for the first number of the period, and two sequences of one document type with different
// resets count separately at the same time.
func TestParallelIssuesOfAMonthlySequenceNeverDuplicate(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	monthly := w.numberSequence(editor, reviewer, "statement.seq", templateSequence(polapi.DocumentTypeInvoice, "STMT-{yyyy}{mm}-{seq:5}",
		polapi.ResetMonthly, "Asia/Shanghai"))
	yearly := w.legacySequence("invoice.seq", polapi.NumberSequence{DocumentType: polapi.DocumentTypeInvoice, Prefix: "CI-",
		Width: 5, Reset: polapi.ResetAnnual, TimeZone: "Asia/Shanghai"})
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	const n = 12
	numbers, errs := make([]string, 2*n), make([]error, 2*n)
	var wg sync.WaitGroup
	for i := range 2 * n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seq, ref := monthly, "statement."+strconv.Itoa(i)
			if i >= n {
				seq, ref = yearly, "invoice."+strconv.Itoa(i)
			}
			r, err := w.c.POL.IssueNumber(editor, polapi.IssueNumber{IdempotencyKey: "parallel." + strconv.Itoa(i), Sequence: seq, BusinessRef: ref})
			numbers[i], errs[i] = r.ObjectID, err
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("issue %d: %v", i, err)
		}
	}
	var want []string
	for i := 1; i <= n; i++ {
		want = append(want, fmt.Sprintf("CI-2026-%05d", i))
	}
	for i := 1; i <= n; i++ {
		want = append(want, fmt.Sprintf("STMT-202612-%05d", i))
	}
	slices.Sort(numbers)
	if !slices.Equal(numbers, want) {
		t.Fatalf("numbers %v, want %v", numbers, want)
	}
	if got := w.counters(); !slices.Equal(got, []string{"invoice 2026 12", "invoice 202612 12"}) {
		t.Fatalf("counters %q", got)
	}
}

// One number per business reference in a template sequence too (POL-INV-005): a retry with the same
// key replays, another key gets the number back without taking one, another sequence of the
// document type conflicts, and none of it moves the counter.
func TestTemplateSequenceKeepsOneNumberPerBusinessReference(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	seq := w.numberSequence(editor, reviewer, "order.seq", templateSequence(polapi.DocumentTypeOrder, "SC-{yy}{mm}-{seq36:4}", polapi.ResetMonthly, "UTC"))
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	cmd := polapi.IssueNumber{IdempotencyKey: "order.1.number", Sequence: seq, BusinessRef: "order.1"}
	first, err := w.c.POL.IssueNumber(editor, cmd)
	w.must(err)
	replay, err := w.c.POL.IssueNumber(editor, cmd)
	w.must(err)
	again, err := w.c.POL.IssueNumber(reviewer, polapi.IssueNumber{IdempotencyKey: w.key(), Sequence: seq, BusinessRef: "order.1"})
	w.must(err)
	if first.ObjectID != "SC-2612-0001" || first.Replayed || !replay.Replayed || replay.ObjectID != first.ObjectID || again.Replayed ||
		again.ObjectID != first.ObjectID || first.Status != polapi.StatusIssued {
		t.Fatalf("%+v, %+v, %+v", first, replay, again)
	}
	other := w.legacySequence("order.seq.2", templateSequence(polapi.DocumentTypeOrder, "S2-{yy}{mm}-{seq36:4}", polapi.ResetMonthly, "UTC"))
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	_, err = w.issue(editor, other, "order.1")
	w.want(err, polapi.CodeBusinessKeyConflict)
	// The same key for another reference is a payload conflict, never a second number.
	_, err = w.c.POL.IssueNumber(editor, polapi.IssueNumber{IdempotencyKey: "order.1.number", Sequence: seq, BusinessRef: "order.2"})
	w.want(err, kernel.CodeIdempotencyPayloadConflict)
	// Next month the reference still has its number, and the new month's counter does not exist yet.
	w.at(time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC))
	w.mustIssue(editor, seq, "order.1", "SC-2612-0001")
	if got := w.counters(); !slices.Equal(got, []string{"order 202612 1"}) || w.count("company.A", "brant_pol.issued_number") != 1 {
		t.Fatalf("counters %q", got)
	}
	// Both sequences of the document type share the month's counter: the other one takes value 2.
	w.at(time.Date(2026, 12, 2, 5, 0, 0, 0, time.UTC))
	w.mustIssue(editor, other, "order.2", "S2-2612-0002")
	// A sequence that was retired issues nothing new and still answers for what it numbered.
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: polapi.KindNumberSequence, ConfigID: "order.seq", ExpectedVersion: 2, Reason: "停用"})
	w.must(err)
	_, err = w.issue(editor, seq, "order.3")
	w.want(err, polapi.CodeConfigNotActive)
	w.mustIssue(editor, seq, "order.1", "SC-2612-0001")
}

// A sequence is exhausted when its counter would need more digits than its token has, in base 36
// and in a period of its own (POL-INV-005): the last number is issued, the next request is
// SEQUENCE_EXHAUSTED and takes nothing, and the next period counts from 1. The library alone would
// render a fifth digit.
func TestTemplateSequenceIsExhaustedAtItsWidth(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	seq := w.numberSequence(editor, reviewer, "order.seq", templateSequence(polapi.DocumentTypeOrder, "SC-{yyyy}{mm}-{seq36:4}", polapi.ResetMonthly, "UTC"))
	decimal := w.legacySequence("order.seq.10", templateSequence(polapi.DocumentTypeOrder, "S-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "UTC"))
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	w.mustIssue(editor, decimal, "order.a", "S-202612-0001")
	// 9998 is the counter before the last decimal number of four digits.
	w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 9998`))
	w.mustIssue(editor, decimal, "order.b", "S-202612-9999")
	_, err := w.issue(editor, decimal, "order.c")
	w.want(err, polapi.CodeSequenceExhausted)
	if path(err) != "/args/sequence" {
		t.Fatal(path(err))
	}
	// The base-36 sequence of the same document type shares the counter and holds 36^4 - 1 values.
	w.mustIssue(editor, seq, "order.c", "SC-202612-07PS") // 10000 in base 36
	w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 1679614`))
	w.mustIssue(editor, seq, "order.d", "SC-202612-ZZZZ")
	for _, s := range []polapi.ConfigRef{seq, decimal} {
		_, err = w.issue(editor, s, "order.e")
		w.want(err, polapi.CodeSequenceExhausted)
	}
	if got := w.counters(); !slices.Equal(got, []string{"order 202612 1679615"}) || w.count("company.A", "brant_pol.issued_number") != 4 {
		t.Fatalf("an exhausted sequence took something: %q", got)
	}
	// A reference that has its number still gets it from the exhausted sequence.
	w.mustIssue(editor, decimal, "order.b", "S-202612-9999")
	w.at(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	w.mustIssue(editor, decimal, "order.e", "S-202701-0001")
	w.mustIssue(editor, seq, "order.f", "SC-202701-0002")
}

// A check digit is formed by the library and stored with the number. 00042 in December 2026 by
// hand: the digits are 20261200042; Luhn doubles every second digit from the right,
// 4+4+0+0+0+2+2+6+4+0+4 = 26, check digit 4; GS1 mod 10 weighs 3 and 1 from the right,
// 6+4+0+0+0+2+3+6+6+0+6 = 33, check digit 7; mod 11 with weights 2 to 7 from the right,
// 4+12+0+0+0+14+2+18+8+0+12 = 70, 11 - 70 mod 11 = 7. For 00001 the sums are 20, 26 and 56: check
// digits 0, 4 and 10, which mod 11 writes X.
func TestCheckDigitIsPartOfTheNumber(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	for i, c := range []struct{ documentType, prefix, algorithm, first, fortySecond string }{
		{polapi.DocumentTypeInvoice, "INL", polapi.CheckLuhn, "INL-202612-00001-0", "INL-202612-00042-4"},
		{polapi.DocumentTypeProformaInvoice, "ING", polapi.CheckMod10, "ING-202612-00001-4", "ING-202612-00042-7"},
		{polapi.DocumentTypePackingList, "INE", polapi.CheckMod11, "INE-202612-00001-X", "INE-202612-00042-7"},
	} {
		n := templateSequence(c.documentType, c.prefix+"-{yyyy}{mm}-{seq:5}-{check}", polapi.ResetMonthly, "UTC")
		n.CheckAlgorithm = c.algorithm
		id := "seq." + strconv.Itoa(i)
		seq := w.numberSequence(editor, reviewer, id, n)
		w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
		w.mustIssue(editor, seq, id+".1", c.first)
		w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 41 WHERE document_type = '`+c.documentType+`'`))
		w.mustIssue(editor, seq, id+".42", c.fortySecond)
	}
	if n := w.count("company.A", "brant_pol.issued_number"); n != 6 {
		t.Fatal(n)
	}
}

// A format that can form the numbers of another format is not published (the review round of
// S7-10; the check for colliding prefixes of the owner's plan, for templates and across document
// types): BUSINESS_KEY_CONFLICT at the member that states the format, with the other sequence in
// the reason. Two formats collide when their numbers are equally long and some character fits both
// at every position; every revision the company ever published counts, in force or not, an
// earlier revision of the same sequence included. Sequences of one document type with the same
// template number alike and may coexist; another width or another literal is another format.
func TestFormatsThatCanFormTheSameNumberAreNotPublished(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	w.at(longAgo)
	const kind = polapi.KindNumberSequence
	// save saves a draft and returns the root version and the revision to publish.
	save := func(id string, expected int64, n polapi.NumberSequence) (int64, int64) {
		t.Helper()
		r, err := w.saveConfig(editor, kind, id, expected, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &n})
		w.must(err)
		v, err := w.c.POL.GetConfig(editor, kind, id)
		w.must(err)
		return r.RowVersion, v.WorkingRevision
	}
	published := func(id string, expected int64, n polapi.NumberSequence) polapi.ConfigRef {
		t.Helper()
		version, revision := save(id, expected, n)
		_, err := w.publish(reviewer, kind, id, version, revision)
		w.must(err)
		return polapi.ConfigRef{Kind: kind, ConfigID: id, Revision: revision}
	}
	// refused saves a draft, expects its publication refused for the other sequence, and returns
	// the root version the draft is left at.
	refused := func(id string, expected int64, n polapi.NumberSequence, member, other string) int64 {
		t.Helper()
		version, revision := save(id, expected, n)
		_, err := w.publish(reviewer, kind, id, version, revision)
		if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/data/"+member || !strings.Contains(reason(err), "numbers of "+other+";") {
			t.Fatalf("%s: %s at %s (%s); want BUSINESS_KEY_CONFLICT at /args/data/%s naming %s", id, code(err), path(err), reason(err), member, other)
		}
		v, err := w.c.POL.GetConfig(editor, kind, id)
		w.must(err)
		if v.WorkingRevision != revision || v.RootVersion != version {
			t.Fatalf("%s: the refused draft is not left as it was: %+v", id, v)
		}
		return version
	}
	prefix := func(documentType, prefix string, width int, zone string) polapi.NumberSequence {
		return polapi.NumberSequence{DocumentType: documentType, Prefix: prefix, Width: width, Reset: polapi.ResetAnnual, TimeZone: zone}
	}
	never := func(documentType, template string) polapi.NumberSequence {
		return templateSequence(documentType, template, polapi.ResetNever, "UTC")
	}
	monthly := func(documentType, template string) polapi.NumberSequence {
		return templateSequence(documentType, template, polapi.ResetMonthly, "UTC")
	}
	day := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)

	// 1. A sequence that would gain room by going from base 10 to base 36 at the same width: PO-0800
	// is the 800th number of the one and the 10368th of the other. Its own earlier revision is
	// another format like any other; a fifth digit is not.
	po := published("po.seq", 0, never(polapi.DocumentTypePurchaseOrder, "PO-{seq:4}"))
	w.at(day)
	w.mustIssue(editor, po, "po.1", "PO-0001")
	w.at(longAgo)
	version := refused("po.seq", 2, never(polapi.DocumentTypePurchaseOrder, "PO-{seq36:4}"), "template", "po.seq revision 1")
	w.at(day)
	w.mustIssue(editor, po, "po.2", "PO-0002") // revision 1 is still the one in force
	w.at(longAgo)
	po2 := published("po.seq", version, never(polapi.DocumentTypePurchaseOrder, "PO-{seq36:5}"))
	w.at(day)
	w.mustIssue(editor, po2, "po.3", "PO-00003") // the same counter, a format of its own
	w.at(longAgo)
	// Revision 1 is superseded and its numbers exist: nothing may form them, in any sequence.
	refused("po.other", 0, never(polapi.DocumentTypePurchaseOrderChange, "PO-{seq36:4}"), "template", "po.seq revision 1")
	_, err := w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: kind, ConfigID: "po.seq", ExpectedVersion: version + 2, Reason: "停用"})
	w.must(err)
	// Retired, and still counted: another document type may not take the retired format.
	refused("order.seq", 0, never(polapi.DocumentTypeOrder, "PO-{seq36:5}"), "template", "po.seq revision 2")
	// The same document type with the same template numbers alike, from the same counter.
	side := published("po.side", 0, never(polapi.DocumentTypePurchaseOrder, "PO-{seq36:5}"))
	w.at(day)
	w.mustIssue(editor, side, "po.4", "PO-00004")
	w.at(longAgo)

	// 2. Two sequences in one month, base 10 and base 36. (The pairs of this table are of two
	// document types: a type has one rule, and a second sequence of a type is refused for that
	// before its format is looked at — TestNumberIssueForADocumentType.)
	published("sc.a", 0, monthly(polapi.DocumentTypeOrder, "SC-{yyyy}{mm}-{seq:4}"))
	version = refused("sc.b", 0, monthly(polapi.DocumentTypeOrderAmendment, "SC-{yyyy}{mm}-{seq36:4}"), "template", "sc.a revision 1")
	published("sc.b", version, monthly(polapi.DocumentTypeOrderAmendment, "SD-{yyyy}{mm}-{seq36:4}"))

	// 3. A prefix sequence and a template that spells one of its years. The published sequence is
	// not disturbed by the later draft: it issues as before. And the other way round, where the
	// member to change is the prefix.
	quote := published("quote.seq", 0, prefix(polapi.DocumentTypeQuote, "QT-", 6, "UTC"))
	refused("quote.fixed", 0, never(polapi.DocumentTypeClaim, "QT-2026-{seq:6}"), "template", "quote.seq revision 1")
	w.at(day)
	w.mustIssue(editor, quote, "quote.1", "QT-2026-000001")
	w.at(longAgo)
	published("invoice.fixed", 0, never(polapi.DocumentTypeCreditNote, "IV-2026-{seq:6}"))
	refused("invoice.seq", 0, prefix(polapi.DocumentTypeCharge, "IV-", 6, "UTC"), "prefix", "invoice.fixed revision 1")

	// 4. Two document types with one prefix and width, which nothing refused before: the collision
	// of prefixes.
	published("ci.seq", 0, prefix(polapi.DocumentTypeInvoice, "CI-", 5, "UTC"))
	version = refused("pi.seq", 0, prefix(polapi.DocumentTypeProformaInvoice, "CI-", 5, "UTC"), "prefix", "ci.seq revision 1")
	published("pi.seq", version, prefix(polapi.DocumentTypeProformaInvoice, "PI-", 5, "UTC")) // another literal
	published("pl.seq", 0, prefix(polapi.DocumentTypePackingList, "CI-", 6, "UTC"))           // another width

	// 5. What numbers alike is published: a new revision of a sequence in another time zone, and a
	// prefix sequence next to the template that says the same.
	published("ci.seq", 2, prefix(polapi.DocumentTypeInvoice, "CI-", 5, "Asia/Shanghai"))
	// The template is a second rule of the type while the prefix sequence stands, and is refused
	// for that; once that one is retired it is published: its format is the retired one's, of the
	// same type, on the same counter.
	_, err = w.publish(reviewer, kind, "ci.template", func() int64 {
		v, _ := save("ci.template", 0, templateSequence(polapi.DocumentTypeInvoice, "CI-{yyyy}-{seq:5}", polapi.ResetAnnual, "UTC"))
		return v
	}(), 1)
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/data/document_type" || !strings.Contains(reason(err), "is numbered by ci.seq revision 2") {
		t.Fatalf("a second rule of the type with the same format: %v (%s)", err, reason(err))
	}
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: kind, ConfigID: "ci.seq", ExpectedVersion: 4, Reason: "改用模板"})
	w.must(err)
	_, err = w.publish(reviewer, kind, "ci.template", 1, 1)
	w.must(err)

	// 6. Two colliding drafts published at the same moment: one is published, the other refused.
	va, ra := save("race.a", 0, never(polapi.DocumentTypeRfq, "RC-{seq:6}"))
	vb, rb := save("race.b", 0, never(polapi.DocumentTypeRfq, "RC-{seq36:6}"))
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, c := range []struct {
		id                string
		version, revision int64
	}{{"race.a", va, ra}, {"race.b", vb, rb}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = w.publish(reviewer, kind, c.id, c.version, c.revision)
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || code(errs[0])+code(errs[1]) != "OK"+polapi.CodeBusinessKeyConflict &&
		code(errs[0])+code(errs[1]) != polapi.CodeBusinessKeyConflict+"OK" {
		t.Fatalf("two colliding publications at once: %v and %v", errs[0], errs[1])
	}
}

// publishedBeforeTheRule stores a published number_sequence revision of company.A with SQL, valid
// and published since longAgo: what a company has from before a rule of today's code, which no
// command of today's code would let it publish.
func (w *world) publishedBeforeTheRule(id, data string) polapi.ConfigRef {
	w.t.Helper()
	w.must(w.exec("company.A", fmt.Sprintf(`
INSERT INTO brant_pol.config_root (tenant_id, company_id, kind, config_id, root_version, last_revision, created_at, updated_at)
VALUES ('%[1]s', 'company.A', 'number_sequence', '%[2]s', 2, 1, '1999-01-01 00:00:00+00', '1999-01-01 00:00:00+00');
INSERT INTO brant_pol.config_revision (tenant_id, company_id, kind, config_id, revision, status, data, content_hash, valid_from, saved_by_kind,
	saved_by_id, saved_epoch, saved_at, published_by_kind, published_by_id, publish_epoch, published_at, evidence_ids)
VALUES ('%[1]s', 'company.A', 'number_sequence', '%[2]s', 1, 'active', '%[3]s', encode(sha256('%[3]s'::bytea), 'hex'), '1999-01-01 00:00:00+00',
	'human', 'editor', 1, '1999-01-01 00:00:00+00', 'human', 'reviewer', 1, '1999-01-01 00:00:00+00', '{evidence}')`, w.tenant, id, data)))
	return polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: id, Revision: 1}
}

// legacySequence stores n as a published sequence of company.A the way publishedBeforeTheRule does.
// Since the owner's decision of 2026-12-02 a document type has one numbering rule in a company, and
// config.publish admits no second sequence of a type; a company from before that invariant may hold
// several, and number.issue still issues from the one a request names. The tests that need two
// sequences of one type side by side — to show that a business reference is not numbered twice, or
// that sequences of one type with different resets count apart — have the second one this way.
func (w *world) legacySequence(id string, n polapi.NumberSequence) polapi.ConfigRef {
	w.t.Helper()
	data := map[string]any{"document_type": n.DocumentType, "reset": n.Reset, "time_zone": n.TimeZone}
	if n.Template != "" {
		data["template"] = n.Template
	} else {
		data["prefix"], data["width"] = n.Prefix, n.Width
	}
	if n.CheckAlgorithm != "" {
		data["check_algorithm"] = n.CheckAlgorithm
	}
	raw, err := json.Marshal(data)
	w.must(err)
	return w.publishedBeforeTheRule(id, string(raw))
}

// Formats that collide and were published before the rule above (main allowed two document types
// with one prefix and width) do not stop each other: a document number is still unique in the
// company (the key of brant_pol.issued_number), and when the next value's number exists, the value
// is passed over and the next free number is issued. Before, the insert hit the key, the counter
// did not move, and the sequence answered VERSION_CONFLICT to every request for the rest of its
// period. The values passed over are a gap, counted in the event; the search is bounded
// (BUSINESS_KEY_CONFLICT at the sequence, naming the holder, takes nothing) and ends at the
// capacity (SEQUENCE_EXHAUSTED); and a new revision is published only with a distinct format.
func TestFormatsThatCollidedBeforeTheRuleKeepIssuing(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	legacy := func(documentType, prefix string, width int) string {
		return fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":%d,"reset":"annual","time_zone":"UTC"}`, documentType, prefix, width)
	}
	invoice := w.publishedBeforeTheRule("invoice.seq", legacy(polapi.DocumentTypeInvoice, "INV-", 5))
	proforma := w.publishedBeforeTheRule("proforma.seq", legacy(polapi.DocumentTypeProformaInvoice, "INV-", 5))
	packing := w.publishedBeforeTheRule("packing.seq", legacy(polapi.DocumentTypePackingList, "INV-", 5))
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	for i := 1; i <= 3; i++ {
		w.mustIssue(editor, invoice, "shipment."+strconv.Itoa(i), fmt.Sprintf("INV-2026-%05d", i))
	}
	// The proforma sequence's values 1 to 3 would be the invoices' numbers: its first is the fourth.
	w.mustIssue(editor, proforma, "order.1", "INV-2026-00004")
	// And so on, each passing over what the other took; neither stops, no number is issued twice.
	w.mustIssue(editor, invoice, "shipment.4", "INV-2026-00005")
	w.mustIssue(editor, proforma, "order.2", "INV-2026-00006")
	w.mustIssue(editor, proforma, "order.3", "INV-2026-00007")
	w.mustIssue(editor, invoice, "shipment.5", "INV-2026-00008")
	w.mustIssue(editor, proforma, "order.1", "INV-2026-00004") // a reference keeps its number
	if got := w.counters(); !slices.Equal(got, []string{"invoice 2026 8", "proforma_invoice 2026 7"}) || w.count("company.A", "brant_pol.issued_number") != 8 {
		t.Fatalf("counters %q", got)
	}
	var skips []string
	for _, e := range w.events("company.A", polapi.Source) {
		if e.Type == polapi.EventNumberIssued && e.Payload["skipped_values"] != nil {
			skips = append(skips, fmt.Sprint(e.Payload["document_number"], " ", e.Payload["sequence_value"], " ", e.Payload["skipped_values"], " ",
				e.Payload["skipped_for_sequence"]))
		}
	}
	if !slices.Equal(skips, []string{"INV-2026-00004 4 3 invoice.seq revision 1", "INV-2026-00005 5 1 proforma.seq revision 1",
		"INV-2026-00006 6 1 invoice.seq revision 1", "INV-2026-00008 8 2 proforma.seq revision 1"}) {
		t.Fatalf("the events of the numbers issued after a gap: %q", skips)
	}

	// The search is bounded. With a bound of 2 the packing list sequence, eight numbers behind,
	// is refused with the sequence that holds them, and takes nothing; with the usual bound it issues.
	w.c.POL.NumberSkips = 2
	_, err := w.issue(editor, packing, "set.1")
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/sequence" ||
		reason(err) != "The next 3 numbers of this format are numbers of invoice.seq revision 1; publish a revision with a distinct format" {
		t.Fatalf("beyond the bound: %s at %s (%s)", code(err), path(err), reason(err))
	}
	if got := w.counters(); len(got) != 2 {
		t.Fatalf("the refusal took something: %q", got)
	}
	w.c.POL.NumberSkips = 0
	w.mustIssue(editor, packing, "set.1", "INV-2026-00009")
	w.mustIssue(editor, packing, "set.2", "INV-2026-00010")

	// The search ends at the capacity: when the last numbers of the format are the other's, the
	// sequence is exhausted, and says whose they are.
	w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 99998 WHERE document_type = 'invoice'`))
	w.mustIssue(editor, invoice, "shipment.last", "INV-2026-99999")
	w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 99998 WHERE document_type = 'proforma_invoice'`))
	_, err = w.issue(editor, proforma, "order.last")
	if code(err) != polapi.CodeSequenceExhausted || path(err) != "/args/sequence" || !strings.Contains(reason(err), "numbers of invoice.seq revision 1") {
		t.Fatalf("at the capacity: %s at %s (%s)", code(err), path(err), reason(err))
	}

	// What ends it is a revision with a distinct format: the same format again is refused for the
	// sequence it collides with, another prefix is published and numbers from the same counter.
	save := func(prefix string, expected int64) (int64, int64) {
		w.at(longAgo)
		r, err := w.saveConfig(editor, polapi.KindNumberSequence, "packing.seq", expected, longAgo, time.Time{}, polapi.ConfigData{
			NumberSequence: &polapi.NumberSequence{DocumentType: polapi.DocumentTypePackingList, Prefix: prefix, Width: 5, Reset: polapi.ResetAnnual,
				TimeZone: "Asia/Shanghai"}})
		w.must(err)
		v, err := w.c.POL.GetConfig(editor, polapi.KindNumberSequence, "packing.seq")
		w.must(err)
		return r.RowVersion, v.WorkingRevision
	}
	version, revision := save("INV-", 2)
	_, err = w.publish(reviewer, polapi.KindNumberSequence, "packing.seq", version, revision)
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/data/prefix" || !strings.Contains(reason(err), "numbers of invoice.seq revision 1;") {
		t.Fatalf("the colliding format again: %s at %s (%s)", code(err), path(err), reason(err))
	}
	version, revision = save("PL-", version)
	_, err = w.publish(reviewer, polapi.KindNumberSequence, "packing.seq", version, revision)
	w.must(err)
	w.at(time.Date(2026, 12, 2, 5, 0, 0, 0, time.UTC))
	w.mustIssue(editor, polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "packing.seq", Revision: revision}, "set.3", "PL-2026-00011")
}

// Since migration 000010 the table of counters holds no list of document types: the register is
// package api's list, which the contract checks when a sequence is saved. number.issue checks it
// again for the revision it is given, so a revision of a type that is not registered (stored by
// another path than config.save_draft) numbers nothing and creates no counter.
func TestNumberIssueRefusesAnUnregisteredDocumentType(t *testing.T) {
	w := newWorld(t)
	editor, _ := w.polActors()
	memo := w.publishedBeforeTheRule("memo.seq", `{"document_type":"memo","prefix":"MM-","width":5,"reset":"annual","time_zone":"UTC"}`)
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	_, err := w.issue(editor, memo, "memo.1")
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/sequence" {
		t.Fatalf("%s at %s", code(err), path(err))
	}
	if len(w.counters()) != 0 || w.count("company.A", "brant_pol.issued_number") != 0 {
		t.Fatal("an unregistered document type took a number")
	}
}

// Migration 000010 waits for a number.issue in flight instead of deadlocking with it. An issue
// locks its counter row first and inserts the issued number second; the file locks the two tables
// in that order before it does anything else. Here an issue of the old code holds its counter row
// when the migration starts: the migration waits on the counters' table holding nothing of the
// issued numbers' table, the issue inserts its number and commits, the migration completes, and
// the number is there with its period. With the tables altered in the file's first order (issued
// numbers first) the two deadlocked.
func TestPeriodMigrationWaitsForAnIssueInFlight(t *testing.T) {
	old := newOldPOL(t)
	tenant := pgtest.UniqueID(t, "tenant.")
	old.load(tenant, "company.A")
	ctx := context.Background()
	issue, err := old.migrator.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = issue.Rollback(ctx) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := issue.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, tenant)
	var last int64
	if err = issue.QueryRow(ctx, `SELECT last_value FROM `+old.schema+`.number_counter WHERE document_type = 'quote' AND year = 2026 FOR UPDATE`).Scan(&last); err != nil || last != 9 {
		t.Fatal(last, err)
	}
	migrated := make(chan error, 1)
	go func() { migrated <- old.migrate() }()
	// The migration is waiting for the counters' table and holds no lock on the issued numbers'.
	locks := func(table string, granted bool) int {
		var n int
		if err := old.migrator.QueryRow(ctx, `SELECT count(*) FROM pg_catalog.pg_locks l JOIN pg_catalog.pg_class c ON c.oid = l.relation
			JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = $1 AND c.relname = $2 AND l.mode = 'AccessExclusiveLock' AND l.granted = $3`, old.schema, table, granted).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for deadline := time.Now().Add(20 * time.Second); locks("number_counter", false) == 0; {
		select {
		case err := <-migrated:
			t.Fatalf("the migration did not wait for the issue: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("the migration never asked for the counters' table")
		}
	}
	if locks("issued_number", true)+locks("issued_number", false) != 0 || locks("number_counter", true) != 0 {
		t.Fatal("the migration holds or awaits the issued numbers' table before it has the counters'")
	}
	exec(`UPDATE ` + old.schema + `.number_counter SET last_value = 10, updated_at = now() WHERE document_type = 'quote' AND year = 2026`)
	exec(`INSERT INTO `+old.schema+`.issued_number (tenant_id, company_id, document_number, document_type, year, sequence_value, business_ref,
		sequence_kind, sequence_config_id, sequence_revision, issued_by_kind, issued_by_id, authority_epoch, issued_at)
		VALUES ($1, 'company.A', 'QT-2026-000010', 'quote', 2026, 10, 'quote.10', 'number_sequence', 'quote.seq', 1, 'human', 'editor', 5, now())`, tenant)
	if err = issue.Commit(ctx); err != nil {
		t.Fatalf("the issue in flight: %v", err)
	}
	select {
	case err = <-migrated:
		if err != nil {
			t.Fatalf("the migration: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the migration did not finish after the issue committed")
	}
	if got := old.rows(tenant, "company.A", `SELECT concat_ws(' ', document_number, period, pg_typeof(period), sequence_value) FROM `+old.schema+
		`.issued_number WHERE business_ref = 'quote.10'`); !slices.Equal(got, []string{"QT-2026-000010 2026 text 10"}) {
		t.Fatalf("the number issued while the migration waited: %q", got)
	}
	if got := old.rows(tenant, "company.A", `SELECT period || ' ' || last_value FROM `+old.schema+`.number_counter WHERE document_type = 'quote'`); !slices.Equal(got, []string{"2026 10"}) {
		t.Fatalf("the counter: %q", got)
	}
}

// A template the numbering cannot accept is refused when the draft is saved, with a registered code
// at the path of the member, and stores nothing: by POL's rules for a document number
// (domain/config), by the library's reading of the template (adapters/docnumber), and by the
// contract (package api).
func TestRefusedNumberTemplates(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	save := func(n polapi.NumberSequence) error {
		_, err := w.saveConfig(editor, polapi.KindNumberSequence, "invoice.seq", 0, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &n})
		return err
	}
	seq := func(template, reset string) polapi.NumberSequence {
		return templateSequence(polapi.DocumentTypeInvoice, template, reset, "Asia/Shanghai")
	}
	checked := seq("INV-{yyyy}-{seq:6}{check}", polapi.ResetAnnual)
	checked.CheckAlgorithm = polapi.CheckLuhn
	unchecked, stray := checked, seq("INV-{yyyy}-{seq:6}", polapi.ResetAnnual)
	unchecked.CheckAlgorithm, stray.CheckAlgorithm = "", polapi.CheckLuhn
	both := seq("INV-{yyyy}-{seq:6}", polapi.ResetAnnual)
	both.Prefix, both.Width = "INV-", 6
	for _, c := range []struct {
		name string
		n    polapi.NumberSequence
		want string
	}{
		{"no sequence token", seq("INV-{yyyy}{mm}", polapi.ResetMonthly), "TEMPLATE_INVALID /args/data/template"},
		{"a sequence token without a width", seq("INV-{yyyy}-{seq}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"a time of day", seq("INV-{yyyy}{mm}{dd}{hh}{mi}-{seq:4}", polapi.ResetDaily), "TEMPLATE_INVALID /args/data/template"},
		{"a random part", seq("INV-{yyyy}-{seq:4}-{rand:4}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"a scrambled sequence", seq("INV-{yyyy}-{seqx:6}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"a fiscal year", seq("INV-{fyyy}-{seq:4}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"a context token", seq("{type}-{yyyy}-{seq:4}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"an unknown token", seq("INV-{year}-{seq:4}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"lower-case text", seq("inv-{yyyy}-{seq:4}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"a month without its year", seq("INV-{mm}-{seq:4}", polapi.ResetMonthly), "TEMPLATE_INVALID /args/data/template"},
		{"a check digit that is not last", seq("INV-{check}-{yyyy}-{seq:6}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"a check digit without an algorithm", unchecked, "INVALID_KNOWN_VALUE /args/data/check_algorithm"},
		{"an algorithm without a check digit", stray, "INVALID_KNOWN_VALUE /args/data/check_algorithm"},
		{"a number of 65 characters", seq(strings.Repeat("A", 47)+"-{yyyy}-{seq:12}", polapi.ResetAnnual), "TEMPLATE_INVALID /args/data/template"},
		{"a reset the template does not have", seq("INV-{yyyy}{mm}-{seq:5}", polapi.ResetAnnual), "INVALID_KNOWN_VALUE /args/data/reset"},
		{"a monthly reset of a yearly template", seq("INV-{yyyy}-{seq:5}", polapi.ResetMonthly), "INVALID_KNOWN_VALUE /args/data/reset"},
		{"an unknown time zone", templateSequence(polapi.DocumentTypeInvoice, "INV-{yyyy}-{seq:5}", polapi.ResetAnnual, "Mars/Olympus_Mons"),
			"INVALID_KNOWN_VALUE /args/data/time_zone"},
		{"a template and a prefix", both, "SCHEMA_INVALID /args/data/prefix"},
		{"a template of 65 characters", seq(strings.Repeat("A", 58)+"{seq:4}", polapi.ResetNever), "SCHEMA_INVALID /args/data/template"},
		{"an unknown reset", seq("INV-{yyyy}-{seq:5}", "weekly"), "SCHEMA_INVALID /args/data/reset"},
	} {
		err := save(c.n)
		if got := code(err) + " " + path(err); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if n := w.count("company.A", "brant_pol.config_root"); n != 0 {
		t.Fatalf("%d configurations after refusals only", n)
	}
	// What is admitted is saved, published by another person and read back as it was stated.
	ref := w.numberSequence(editor, reviewer, "invoice.seq", checked)
	v, err := w.c.POL.GetConfig(editor, polapi.KindNumberSequence, "invoice.seq")
	w.must(err)
	if v.ActiveRevision != ref.Revision || *v.Revisions[0].Data.NumberSequence != checked {
		t.Fatalf("%+v", v.Revisions[0].Data.NumberSequence)
	}
	if raw := w.revisionData("invoice.seq"); raw != `{"reset": "annual", "template": "INV-{yyyy}-{seq:6}{check}", "time_zone": "Asia/Shanghai", `+
		`"document_type": "invoice", "check_algorithm": "luhn"}` {
		t.Fatalf("stored %s", raw)
	}
}

var monthlyQuoteNumber = regexp.MustCompile(`^QM-([0-9]{6})-([0-9]{5})-([0-9])$`)

// luhnValid is the standard Luhn check of a string of digits that ends in its check digit.
func luhnValid(digits string) bool {
	sum := 0
	for i := range len(digits) {
		d := int(digits[len(digits)-1-i] - '0')
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// A retry after a downstream rollback, with a template sequence (TRD-INV-009 and 016, as
// TestNumberRenderAndFileFailuresLeaveNothing proves for a prefix sequence): TRD takes the quote's
// number from POL before its own transaction; when that transaction fails, the number stays issued
// to the quote revision, the retry formalizes with that same number, and the next quote takes the
// next one. The number is a monthly one with a Luhn check digit, which TRD stores and prints as it
// is.
func TestRetryAfterADownstreamRollbackKeepsTheTemplateNumber(t *testing.T) {
	q := newTrdWorld(t)
	// POL's clock stands still from here, so the three requests for a number fall into one month
	// even when Shanghai's month turns while the test runs.
	now := time.Now().UTC().Truncate(time.Microsecond)
	q.c.POL.Clock = fixedClock{now}
	n := templateSequence(polapi.DocumentTypeQuote, "QM-{yyyy}{mm}-{seq:5}-{check}", polapi.ResetMonthly, "Asia/Shanghai")
	n.CheckAlgorithm = polapi.CheckLuhn
	// The company changes its rule for quotes: the fixture's is retired, the monthly one published.
	_, err := q.c.POL.Retire(q.reviewer, polapi.Retire{IdempotencyKey: q.key(), Kind: q.seq.Kind, ConfigID: q.seq.ConfigID, ExpectedVersion: 2, Reason: "改用按月编号"})
	q.must(err)
	q.seq = q.configure(q.author, q.reviewer, polapi.KindNumberSequence, "quote.monthly", 0, q.win.from, time.Time{},
		polapi.ConfigData{NumberSequence: &n}, true)
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	q.must(err)
	month := now.In(shanghai).Format("200601")

	_, d := q.approved("quote.fails")
	cmd := q.activateCmd("quote.fails", d.RowVersion, 1, "approval.quote.fails")
	drop := q.failInsert("brant_trd.quote_document")
	_, err = q.c.TRD.Activate(q.author, cmd)
	if _, isRejection := kernel.AsRejection(err); err == nil || isRejection || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the document failing: %v", err)
	}
	if documents, _, numbers := q.formalRows(); documents != 0 || numbers != 1 {
		t.Fatalf("%d documents, %d numbers after the rollback (one issued before the transaction)", documents, numbers)
	}
	drop()
	a, err := q.c.TRD.Activate(q.author, cmd)
	q.must(err)
	m := monthlyQuoteNumber.FindStringSubmatch(a.Number)
	if a.Replayed || m == nil || m[1] != month || m[2] != "00001" || !luhnValid(m[1]+m[2]+m[3]) {
		t.Fatalf("the retry: %+v", a)
	}
	if _, _, numbers := q.formalRows(); numbers != 1 {
		t.Fatalf("the retry took another number (%d)", numbers)
	}
	next := q.activated("quote.next")
	m = monthlyQuoteNumber.FindStringSubmatch(next.Number)
	if m == nil || m[1] != month || m[2] != "00002" || !luhnValid(m[1]+m[2]+m[3]) {
		t.Fatalf("the next quote: %+v", next)
	}
	doc, err := q.c.TRD.GetFormalDocument(q.author, "quote.fails", 1)
	q.must(err)
	if doc.Formal.Number != a.Number || !strings.Contains(string(doc.Content), a.Number) {
		t.Fatalf("the document does not carry %s", a.Number)
	}
}
