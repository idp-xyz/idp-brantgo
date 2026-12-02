//go:build integration

package bootstrap_test

import (
	"context"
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

// Continuity. A company numbered its documents before this unit: the rows of
// testdata/pol_numbers_before_s710.sql were written by the code of main 3361089 into the tables of
// migrations 000001 to 000009 (a counter of a year, year an integer). They are loaded into a schema
// built from those migration files, migration 000010 is applied to it, and the migrated rows are
// handed to today's POL. Then: every number already issued is found again by its business
// reference; every counter continues (the next quote after QT-2026-000009 is QT-2026-000010); the
// published revisions are what they were, hash and data; and the next year starts at 1 in the
// sequence's time zone. Nothing of the state before is written by today's code.
func TestNumbersContinueAcrossThePeriodMigration(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	migrator, app := pgtest.MigratorPool(t), pgtest.AppPool(t)
	var period string
	schema := pgtest.SchemaFunc(t, migrator, app, "brant_t_pol_", func(name string) string {
		var before string
		before, period = polMigrations(t, name)
		return before
	})
	inScope := func(sql string, args ...any) {
		t.Helper()
		tx, err := migrator.Begin(ctx)
		w.must(err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
		w.must(err)
		_, err = tx.Exec(ctx, sql, args...)
		w.must(err)
		w.must(tx.Commit(ctx))
	}
	rowsOf := func(sql string) []string {
		t.Helper()
		var out []string
		tx, err := migrator.Begin(ctx)
		w.must(err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
		w.must(err)
		rows, err := tx.Query(ctx, sql)
		w.must(err)
		defer rows.Close()
		for rows.Next() {
			var s string
			w.must(rows.Scan(&s))
			out = append(out, s)
		}
		w.must(rows.Err())
		return out
	}

	// Before: the old tables and the old code's rows.
	fixture, err := os.ReadFile("testdata/pol_numbers_before_s710.sql")
	w.must(err)
	inScope(strings.NewReplacer("{{schema}}", schema, "{{tenant}}", w.tenant).Replace(string(fixture)))
	const issuedRows = `SELECT concat_ws(' ', document_number, document_type, %s, sequence_value, business_ref, sequence_config_id,
		sequence_revision, issued_by_kind, issued_by_id, authority_epoch, issued_at AT TIME ZONE 'UTC') FROM %s.issued_number ORDER BY 1`
	const counterRows = `SELECT concat_ws(' ', document_type, %[1]s, pg_typeof(%[1]s), last_value, updated_at AT TIME ZONE 'UTC') FROM %[2]s.number_counter ORDER BY 1`
	issuedBefore := rowsOf(fmt.Sprintf(issuedRows, "year", schema))
	countersBefore := rowsOf(fmt.Sprintf(counterRows, "year", schema))
	if len(issuedBefore) != 13 || !slices.Equal(countersBefore, []string{"invoice 2026 integer 3 2026-12-02 09:16:49.293735",
		"purchase_order 2026 integer 1 2026-12-02 09:16:49.326016", "quote 2026 integer 9 2026-12-02 09:16:49.246606"}) {
		t.Fatalf("the state before: %d numbers, counters %q", len(issuedBefore), countersBefore)
	}

	// The migration, as brant-migrate applies it: one transaction.
	inScope(period)
	issuedAfter := rowsOf(fmt.Sprintf(issuedRows, "period", schema))
	if !slices.Equal(issuedAfter, issuedBefore) {
		t.Fatalf("issued numbers changed:\n%q\n%q", issuedBefore, issuedAfter)
	}
	countersAfter := rowsOf(fmt.Sprintf(counterRows, "period", schema))
	for i, c := range countersBefore {
		if countersAfter[i] != strings.Replace(c, " integer ", " text ", 1) {
			t.Fatalf("counter %q became %q", c, countersAfter[i])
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
		tx, err := migrator.Begin(ctx)
		w.must(err)
		_, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
		w.must(err)
		if _, err = tx.Exec(ctx, fmt.Sprintf(sql, schema)); err == nil {
			t.Errorf("after the migration %s", name)
		}
		_ = tx.Rollback(ctx)
	}

	// The migrated rows become the company's rows in brant_pol.
	for _, table := range []string{"config_root", "config_revision", "number_counter", "issued_number"} {
		inScope(fmt.Sprintf(`INSERT INTO brant_pol.%[1]s SELECT * FROM %[2]s.%[1]s WHERE tenant_id = $1`, table, schema), w.tenant)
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
	other := w.numberSequence(editor, reviewer, "quote.seq.2", templateSequence(polapi.DocumentTypeQuote, "Q2-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "UTC"))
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
	editor, reviewer := w.polActors()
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
		seq := w.numberSequence(editor, reviewer, id, polapi.NumberSequence{DocumentType: documentType, Prefix: prefix, Width: width,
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
	yearly := w.numberSequence(editor, reviewer, "invoice.seq", polapi.NumberSequence{DocumentType: polapi.DocumentTypeInvoice, Prefix: "CI-",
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
	other := w.numberSequence(editor, reviewer, "order.seq.2", templateSequence(polapi.DocumentTypeOrder, "S2-{yy}{mm}-{seq36:4}", polapi.ResetMonthly, "UTC"))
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
	decimal := w.numberSequence(editor, reviewer, "order.seq.10", templateSequence(polapi.DocumentTypeOrder, "S-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "UTC"))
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

// A document number is unique in the company, whatever its document type (the key of
// brant_pol.issued_number, as before this unit): when two sequences of two document types state
// templates that form the same text, the second request for that text is refused by the database
// and takes nothing. The library does not know of the other sequence; POL's key does.
func TestADocumentNumberIsUniqueInTheCompany(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	invoice := w.numberSequence(editor, reviewer, "invoice.seq", templateSequence(polapi.DocumentTypeInvoice, "INV-{yyyy}{mm}-{seq:5}", polapi.ResetMonthly, "UTC"))
	proforma := w.numberSequence(editor, reviewer, "proforma.seq", templateSequence(polapi.DocumentTypeProformaInvoice, "INV-{yyyy}{mm}-{seq:5}",
		polapi.ResetMonthly, "UTC"))
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	w.mustIssue(editor, invoice, "shipment.1", "INV-202612-00001")
	_, err := w.issue(editor, proforma, "order.1")
	w.want(err, kernel.CodeVersionConflict)
	if got := w.counters(); !slices.Equal(got, []string{"invoice 202612 1"}) || w.count("company.A", "brant_pol.issued_number") != 1 {
		t.Fatalf("the refused number took something: %q", got)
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
	n := templateSequence(polapi.DocumentTypeQuote, "QM-{yyyy}{mm}-{seq:5}-{check}", polapi.ResetMonthly, "Asia/Shanghai")
	n.CheckAlgorithm = polapi.CheckLuhn
	q.seq = q.configure(q.author, q.reviewer, polapi.KindNumberSequence, "quote.monthly", 0, q.win.from, time.Time{},
		polapi.ConfigData{NumberSequence: &n}, true)
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	q.must(err)
	month := time.Now().In(shanghai).Format("200601")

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
