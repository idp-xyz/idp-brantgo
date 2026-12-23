//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// operator runs the commands of brant-admin tenant on one tenant, each on a connection of its own as the owner role.
type operator struct {
	t      *testing.T
	tenant string
	said   []string
	hear   func(line string)
}

func operatorOf(t *testing.T, tenant string) *operator { return &operator{t: t, tenant: tenant} }

func (o *operator) run(ctx context.Context, work func(x *bootstrap.TenantExit) error) error {
	o.t.Helper()
	x, err := bootstrap.OpenTenantExit(ctx, pgtest.MigratorDSN(o.t), func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		o.said = append(o.said, line)
		if o.hear != nil {
			o.hear(line)
		}
	})
	if err != nil {
		o.t.Fatal(err)
	}
	defer x.Disconnect(context.Background())
	return work(x)
}

func (o *operator) close(wait time.Duration) (rec *bootstrap.TenantExitRecord, err error) {
	o.t.Helper()
	err = o.run(context.Background(), func(x *bootstrap.TenantExit) error {
		rec, err = x.Close(context.Background(), bootstrap.TenantCloseRequest{Tenant: o.tenant, Operator: "ops.one", Reason: "contract ended",
			WaitingDays: bootstrap.MinTenantWaitingDays, Wait: wait})
		return err
	})
	return rec, err
}

func (o *operator) export(company string) (dir string, m *bootstrap.TenantManifest, sum string) {
	o.t.Helper()
	dir = filepath.Join(o.t.TempDir(), "export")
	if err := o.run(context.Background(), func(x *bootstrap.TenantExit) (err error) {
		m, sum, err = x.Export(context.Background(), bootstrap.TenantExportRequest{Tenant: o.tenant, Company: company, Dir: dir})
		return err
	}); err != nil {
		o.t.Fatal(err)
	}
	return dir, m, sum
}

// content is the SHA-256 of every table that has rows of the tenant, and of the index of its documents.
func (o *operator) content() map[string]string {
	o.t.Helper()
	_, m, _ := o.export("")
	sums := map[string]string{m.Documents.File: m.Documents.SHA256}
	for _, table := range m.Tables {
		if table.Rows > 0 {
			sums[table.Table] = table.SHA256
		}
	}
	return sums
}

func (o *operator) compare(dir string) (recorded bool, err error) {
	o.t.Helper()
	err = o.run(context.Background(), func(x *bootstrap.TenantExit) error {
		_, _, recorded, err = x.Compare(context.Background(), dir, "ops.two")
		return err
	})
	return recorded, err
}

func (o *operator) reopen() (rec *bootstrap.TenantExitRecord, err error) {
	o.t.Helper()
	err = o.run(context.Background(), func(x *bootstrap.TenantExit) error {
		rec, err = x.Reopen(context.Background(), o.tenant, "ops.one", "the contract goes on")
		return err
	})
	return rec, err
}

func (o *operator) status() (rec *bootstrap.TenantExitRecord) {
	o.t.Helper()
	if err := o.run(context.Background(), func(x *bootstrap.TenantExit) (err error) {
		rec, err = x.Status(context.Background(), o.tenant)
		return err
	}); err != nil {
		o.t.Fatal(err)
	}
	return rec
}

func (o *operator) erase(ctx context.Context, r bootstrap.TenantEraseRequest) (rec *bootstrap.TenantExitRecord, err error) {
	o.t.Helper()
	r.Tenant, r.Operator = o.tenant, "ops.three"
	err = o.run(ctx, func(x *bootstrap.TenantExit) error {
		rec, err = x.Erase(ctx, r)
		return err
	})
	return rec, err
}

// publish marks the tenant's events as the relay leaves them when it has published them: the tests' relays read outboxes of
// their own, because one on bento.outbox would take other tests' events.
func (o *operator) publish() {
	o.t.Helper()
	pool := pgtest.MigratorPool(o.t)
	defer pool.Close()
	for _, sql := range []string{`DELETE FROM bento.outbox_partition WHERE starts_with(partition_key, $1 || '/')`,
		`UPDATE bento.outbox SET status = 'PUBLISHED', attempt = greatest(attempt, 1), published_at = now(), lease_token = NULL, lease_expires_at = NULL
			WHERE status IN ('PENDING', 'LEASED') AND starts_with(scope, $1 || '/')`} {
		if _, err := pool.Exec(context.Background(), sql, o.tenant); err != nil {
			o.t.Fatal(err)
		}
	}
}

// wantSaid requires an error that says text.
func wantSaid(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Fatalf("want a refusal that says %q, got %v", text, err)
	}
}

// asOwner runs work as the owner role in one company of a tenant and commits.
func asOwner(t *testing.T, tenant, company string, work func(tx pgx.Tx) error) {
	t.Helper()
	pool := pgtest.MigratorPool(t)
	defer pool.Close()
	if err := pgx.BeginFunc(context.Background(), pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(context.Background(), `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`, tenant, company); err != nil {
			return err
		}
		return work(tx)
	}); err != nil {
		t.Fatal(err)
	}
}

// rowsLeft counts the rows of the tenant's companies in every table that has a tenant_id and in Bento's: it asks the
// catalogue itself and shares nothing with the erasure. events are the tenant's events, by which the inbox is searched.
func rowsLeft(t *testing.T, tenant string, companies, events []string) map[string]int64 {
	t.Helper()
	left := map[string]int64{}
	for _, company := range companies {
		asOwner(t, tenant, company, func(tx pgx.Tx) error {
			rows, err := tx.Query(context.Background(), `WITH counted AS (
				SELECT c.oid::regclass::text AS name, (xpath('/row/n/text()', query_to_xml(format('SELECT count(*) AS n FROM %s WHERE tenant_id = %L',
					c.oid::regclass, $1::text), false, true, '')))[1]::text::bigint AS n
				FROM pg_class c JOIN pg_namespace s ON s.oid = c.relnamespace
				WHERE c.relkind = 'r' AND s.nspname !~ '[0-9a-f]{12}$'
					AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'tenant_id')
				UNION ALL SELECT 'bento.outbox', count(*) FROM bento.outbox WHERE starts_with(scope, $1 || '/' || $2)
				UNION ALL SELECT 'bento.outbox_partition', count(*) FROM bento.outbox_partition WHERE starts_with(partition_key, $1 || '/' || $2)
				UNION ALL SELECT 'bento.inbox', count(*) FROM bento.inbox WHERE event_id = ANY ($3) AND $2 = 'company.A')
				SELECT name, n FROM counted WHERE n > 0`, tenant, company, events)
			if err != nil {
				return err
			}
			var name string
			var n int64
			_, err = pgx.ForEachRow(rows, []any{&name, &n}, func() error { left[name] += n; return nil })
			return err
		})
	}
	return left
}

// eventsOf returns the IDs of the tenant's events.
func eventsOf(t *testing.T, tenant string) (events []string) {
	t.Helper()
	asOwner(t, tenant, "", func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT array_agg(event_id) FROM bento.outbox WHERE starts_with(scope, $1 || '/')`, tenant).Scan(&events)
	})
	return events
}

// guardsOff counts what an erasure could leave open for everybody: triggers that are off and row security that is not forced.
func guardsOff(t *testing.T) (n int) {
	t.Helper()
	asOwner(t, "none", "", func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal AND tgenabled <> 'O')
			+ (SELECT count(*) FROM pg_class c JOIN pg_namespace s ON s.oid = c.relnamespace WHERE c.relkind = 'r' AND s.nspname !~ '[0-9a-f]{12}$'
				AND c.relrowsecurity AND NOT c.relforcerowsecurity)`).Scan(&n)
	})
	return n
}

// worker writes in a tenant of its own until stop and measures how long each command took.
type worker struct {
	b       *brc001
	stop    chan struct{}
	done    sync.WaitGroup
	calls   int
	longest time.Duration
	failed  []string
}

// work starts a worker whose commands write in the schemas of evidence, parties and goods, each with its audit trail, its
// result and its event.
func work(b *brc001) *worker {
	w := &worker{b: b, stop: make(chan struct{})}
	w.done.Go(func() {
		for i := 0; ; i++ {
			for _, c := range []struct {
				bc, contract, command string
				args                  map[string]any
			}{
				{"evd", evdapi.Contract, "source.register", map[string]any{"id": fmt.Sprintf("note.%d", i), "source_kind": evdapi.KindManualText,
					"content_text": fmt.Sprintf("note %d", i)}},
				{"pty", ptyapi.Contract, "party.save_draft", map[string]any{"id": fmt.Sprintf("party.%d", i), "expected_version": 0, "name": "party",
					"roles": []string{"customer"}}},
				{"cat", catapi.Contract, "sku.save_draft", map[string]any{"id": fmt.Sprintf("sku.%d", i), "expected_version": 0, "name": "sku",
					"base_uom": "PCS"}},
			} {
				select {
				case <-w.stop:
					return
				default:
				}
				began := time.Now()
				status, out := b.post(brcSales, c.bc, c.contract, c.command, c.args)
				if took := time.Since(began); took > w.longest {
					w.longest = took
				}
				w.calls++
				if status != http.StatusOK {
					w.failed = append(w.failed, fmt.Sprintf("%s: %d %v", c.command, status, out))
				}
			}
		}
	})
	return w
}

func (w *worker) finish() {
	close(w.stop)
	w.done.Wait()
}

// TestATenantLeavesAndAnotherStays takes a tenant of two companies with a deal, an agreement and an internal order from the
// closing to the erasure. A second tenant with a finished chain of its own must not change by a byte, a third one works on.
func TestATenantLeavesAndAnotherStays(t *testing.T) {
	ctx := context.Background()
	stays := newBRC001S5(t)
	stays.run()
	x := newIcoTrade(t)
	external := &s5scDeal{id: "hk", consignee: "cons.de", freight: "12.00", lines: []s5scLine{{"L1", "ST01.red.S", "24", "8.05", "6.843"},
		{"L2", "ST01.red.M", "36", "8.00", "4.85"}, {"L3", "ST01.blue.S", "3", "9.00", "5.125"}}}
	x.hk.sells(external)
	x.carry()
	x.ordered(x.signed(map[string]any{"number": "ICA-RM", "price": map[string]any{"rule": icoapi.RuleResaleMinus, "ratio": "0.15", "digits": 3},
		"sku_ids": []string{"ST01.red.S"}, "discloses_cost": true}), external.order(), "L1", "24")
	companies := []string{"company.A", "company.B"}
	leaves, other := operatorOf(t, x.hk.tenant), operatorOf(t, stays.w.tenant)
	erase := func(r bootstrap.TenantEraseRequest) error {
		t.Helper()
		_, err := leaves.erase(ctx, r)
		return err
	}
	untouched := other.content()

	// An open tenant can be exported, one company as well; nothing of that allows an erasure.
	dir, m, sum := leaves.export("company.A")
	for _, table := range m.Tables {
		raw, err := os.ReadFile(filepath.Join(dir, table.File))
		if err != nil || bytes.Contains(raw, []byte(leaves.tenant+",company.B,")) {
			t.Fatalf("%s of the export of company.A holds rows of company.B: %v", table.File, err)
		}
	}
	if recorded, err := leaves.compare(dir); err != nil || recorded {
		t.Fatalf("comparing the export of one open company: recorded %t, %v", recorded, err)
	}
	wantSaid(t, erase(bootstrap.TenantEraseRequest{ManifestSHA256: sum, Confirm: leaves.tenant}), "is open: only a closed tenant is erased")

	// Closing: people are out at once, the tenant stays in closing until its events are published.
	call := func() (int, map[string]any) {
		return x.hk.s.post(brcSales, "evd", evdapi.Contract, "source.register", map[string]any{"id": "late", "source_kind": evdapi.KindManualText,
			"content_text": "after the closing"})
	}
	if status, out := call(); status != http.StatusOK {
		t.Fatalf("before the closing: %d %v", status, out)
	}
	_, err := leaves.close(0)
	wantSaid(t, err, "still in the outbox")
	if rec := leaves.status(); rec.State != "closing" || rec.ClosedAt != nil {
		t.Fatalf("a closing whose events are not published is %s", rec.State)
	}
	if status, out := call(); status != http.StatusForbidden && status != http.StatusUnauthorized {
		t.Fatalf("a person of a closing tenant: %d %v", status, out)
	}
	wantSaid(t, erase(bootstrap.TenantEraseRequest{ManifestSHA256: sum, Confirm: leaves.tenant}), "is closing: only a closed tenant is erased")
	leaves.publish()
	rec, err := leaves.close(0)
	if err != nil || rec.State != "closed" || len(rec.Epochs) != 2 || rec.ErasableFrom.Sub(*rec.ClosedAt) != 30*24*time.Hour {
		t.Fatalf("closed: %+v, %v", rec, err)
	}
	_, err = leaves.close(0)
	wantSaid(t, err, "was closed at")
	if _, err = x.hk.s.w.platform.Provision(ctx, bootstrap.Grant{Scope: x.hk.s.w.scope("company.C"), Actor: actorRef("human", "late")}); !errors.Is(err, authorization.ErrTenantExit) {
		t.Fatalf("a new company in a closed tenant: %v", err)
	}
	if _, err = x.hk.s.w.platform.AssignRolesFor(ctx, leaves.tenant, "company.A", "late", "human", []string{"sales"}, "company", ""); !errors.Is(err, authorization.ErrTenantExit) {
		t.Fatalf("a grant in a closed tenant: %v", err)
	}

	// The export of the closed tenant, checked by itself: whatever is changed in it is found.
	dir, m, sum = leaves.export("")
	if _, got, err := bootstrap.VerifyTenantExport(dir); err != nil || got != sum {
		t.Fatalf("verify the export: %s, %v", got, err)
	}
	document := ""
	if err = filepath.WalkDir(filepath.Join(dir, "files", "company.A"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			document = path
		}
		return err
	}); err != nil || document == "" {
		t.Fatalf("no document in the export: %v", err)
	}
	orders := filepath.Join(dir, "tables", "brant_trd.sales_order.csv")
	for name, c := range map[string]struct {
		file   string
		change func(raw []byte) []byte // nil removes the file
	}{
		"a changed cell":             {orders, func(raw []byte) []byte { return bytes.Replace(raw, []byte("order.hk"), []byte("order.hx"), 1) }},
		"a table that is missing":    {orders, nil},
		"a changed document":         {document, func(raw []byte) []byte { return append(raw, ' ') }},
		"a document that is missing": {document, nil},
		"a file that is not listed":  {filepath.Join(dir, "files", "more.txt"), func([]byte) []byte { return []byte("more") }},
		"a changed index":            {filepath.Join(dir, "files", "index.csv"), func(raw []byte) []byte { return bytes.Replace(raw, []byte("company.A"), []byte("company.B"), 1) }},
		"a changed manifest": {filepath.Join(dir, "manifest.json"), func(raw []byte) []byte {
			return bytes.Replace(raw, []byte(`"whole_tenant": true`), []byte(`"whole_tenant": false`), 1)
		}},
		"a changed list of checksums": {filepath.Join(dir, "SHA256SUMS"), func(raw []byte) []byte { return raw[:len(raw)-70] }},
	} {
		raw, err := os.ReadFile(c.file)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if c.change == nil {
			err = os.Remove(c.file)
		} else {
			err = os.WriteFile(c.file, c.change(bytes.Clone(raw)), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = bootstrap.VerifyTenantExport(dir); err == nil {
			t.Errorf("%s: the export passed its check", name)
		} else {
			t.Logf("%s: %v", name, err)
		}
		if raw == nil {
			err = os.Remove(c.file)
		} else {
			err = os.WriteFile(c.file, raw, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	early := bootstrap.TenantEraseRequest{ManifestSHA256: sum, EarlyReason: "test", Confirm: leaves.tenant}
	wantSaid(t, erase(early), "no export of "+leaves.tenant+" was compared")

	// A row taken out, with every sum made anew, passes the check without a database and fails the one with it.
	kept, err := os.ReadFile(orders)
	if err != nil {
		t.Fatal(err)
	}
	restore := forge(t, dir, "tables/brant_trd.sales_order.csv", kept[:bytes.IndexByte(kept, '\n')+1])
	if _, forged, err := bootstrap.VerifyTenantExport(dir); err != nil || forged == sum {
		t.Fatalf("a forged export with new sums: %s, %v", forged, err)
	}
	if recorded, err := leaves.compare(dir); err == nil || recorded {
		t.Fatalf("a forged export was recorded: %t, %v", recorded, err)
	} else {
		t.Logf("a forged export: %v", err)
	}
	restore()
	if recorded, err := leaves.compare(dir); err != nil || !recorded {
		t.Fatalf("compare the export: recorded %t, %v", recorded, err)
	}

	// Every wrong word, and nothing is erased.
	wantSaid(t, erase(bootstrap.TenantEraseRequest{ManifestSHA256: strings.Repeat("0", 64), EarlyReason: "test", Confirm: leaves.tenant}), "is not the export")
	wantSaid(t, erase(bootstrap.TenantEraseRequest{ManifestSHA256: sum, Confirm: leaves.tenant}), "an earlier erasure needs -early-reason")
	wantSaid(t, erase(bootstrap.TenantEraseRequest{ManifestSHA256: sum, EarlyReason: "test", Confirm: other.tenant}), "nothing was erased")
	if _, err = bootstrap.OpenTenantExit(ctx, pgtest.AppDSN(t), t.Logf); err == nil || !strings.Contains(err.Error(), "is not the owner") {
		t.Fatalf("the application role: %v", err)
	}
	late := func(sql string) {
		asOwner(t, leaves.tenant, "company.B", func(tx pgx.Tx) error { _, err := tx.Exec(ctx, sql); return err })
	}
	late(`INSERT INTO brant_evd.action_result SELECT (jsonb_populate_record(r, '{"idempotency_key": "late", "action_id": "late"}')).*
		FROM brant_evd.action_result r LIMIT 1`)
	wantSaid(t, erase(early), "brant_evd.action_result has")
	late(`DELETE FROM brant_evd.action_result WHERE action_id = 'late'`)
	if err = erase(bootstrap.TenantEraseRequest{ManifestSHA256: sum, EarlyReason: "test"}); err != nil {
		t.Fatalf("an erasure without -confirm: %v", err)
	}
	events := eventsOf(t, leaves.tenant)
	before := rowsLeft(t, leaves.tenant, companies, events)
	if rec = leaves.status(); rec.State != "closed" || rec.ErasingAt != nil || before["brant_trd.sales_order"] != 1 {
		t.Fatalf("an erasure without -confirm left the tenant %s with %v", rec.State, before)
	}

	// The erasure breaks off after its first schema and is repeated while another tenant works.
	broken, cancel := context.WithCancel(ctx)
	leaves.hear = func(line string) {
		if strings.Contains(line, ": erased ") {
			cancel()
		}
	}
	if _, err = leaves.erase(broken, early); !errors.Is(err, context.Canceled) {
		t.Fatalf("a broken erasure: %v", err)
	}
	leaves.hear = nil
	if rec = leaves.status(); rec.State != "erasing" || len(rec.ErasedRows) == 0 {
		t.Fatalf("after a broken erasure: %+v", rec)
	}
	if n := guardsOff(t); n > 0 {
		t.Fatalf("a broken erasure left %d guards off", n)
	}
	_, err = leaves.reopen()
	wantSaid(t, err, "it is erasing")
	_, err = leaves.close(0)
	wantSaid(t, err, "is being erased")
	busy := work(newBRC001On(newWorld(t), false))
	time.Sleep(time.Second)
	leaves.said = nil
	rec, err = leaves.erase(ctx, bootstrap.TenantEraseRequest{ManifestSHA256: sum, Confirm: leaves.tenant})
	busy.finish()
	if err != nil || rec.State != "erased" || rec.ErasedAt == nil || *rec.EraseReason != "test" {
		t.Fatalf("the repeated erasure: %+v, %v", rec, err)
	}
	for _, line := range leaves.said {
		if strings.Contains(line, "locked") {
			t.Log(line)
		}
	}
	t.Logf("another tenant ran %d commands during the erasure, the longest took %s", busy.calls, busy.longest)
	if len(busy.failed) > 0 || busy.calls < 50 {
		t.Errorf("another tenant during the erasure: %d calls, failed %v", busy.calls, busy.failed)
	}
	if left := rowsLeft(t, leaves.tenant, companies, events); len(left) > 0 {
		t.Errorf("rows of the erased tenant: %v", left)
	}
	if n := guardsOff(t); n > 0 {
		t.Errorf("the erasure left %d guards off", n)
	}
	for _, table := range m.Tables {
		if table.Rows != rec.ErasedRows[table.Table] || table.Rows != before[table.Table] {
			t.Errorf("%s: %d rows in the export, %d in the table, %d erased", table.Table, table.Rows, before[table.Table], rec.ErasedRows[table.Table])
		}
	}
	if now := other.content(); !maps.Equal(untouched, now) {
		t.Errorf("the other tenant has changed:\n%v\n%v", untouched, now)
	}

	// Whoever still holds a token of the erased tenant is refused and leaves no trace.
	if status, out := call(); status != http.StatusForbidden && status != http.StatusUnauthorized {
		t.Errorf("a person of an erased tenant: %d %v", status, out)
	}
	if left := rowsLeft(t, leaves.tenant, companies, nil); len(left) > 0 {
		t.Errorf("a refused call wrote %v in an erased tenant", left)
	}

	// The name used again starts empty, and the record of the erasure is no licence to erase it.
	x.hk.s.w.actor("first", "source.register")
	if left := rowsLeft(t, leaves.tenant, companies, nil); !reflect.DeepEqual(left, map[string]int64{"brant_auth.authority_scope": 1, "brant_auth.actor_grant": 1}) {
		t.Errorf("the name used again starts with %v", left)
	}
	wantSaid(t, erase(bootstrap.TenantEraseRequest{Repeat: rec, Confirm: leaves.tenant}), "this is not the tenant that was erased")

	// A restored backup brings an erased tenant back, open as it was then. The record that was kept outside the database
	// erases it again, unless something happened in it after the closing the record names.
	restored := *rec
	restored.Tenant = other.tenant
	earlier := restored.ClosedAt.Add(-time.Hour)
	restored.ClosedAt = &earlier
	_, err = other.erase(ctx, bootstrap.TenantEraseRequest{Repeat: &restored, Confirm: other.tenant})
	wantSaid(t, err, "this is not the tenant that was erased")
	restored.ClosedAt = rec.ClosedAt
	events = eventsOf(t, other.tenant)
	again, err := other.erase(ctx, bootstrap.TenantEraseRequest{Repeat: &restored, Confirm: other.tenant})
	if err != nil || again.State != "erased" || !strings.Contains(*again.EraseReason, "repeats, after a restore, the erasure that ops.three finished") {
		t.Fatalf("repeating an erasure after a restore: %+v, %v", again, err)
	}
	if left := rowsLeft(t, other.tenant, []string{"company.A"}, events); len(left) > 0 {
		t.Errorf("rows of the tenant that was erased again: %v", left)
	}
}

// forge replaces a table of an export and makes every sum anew; the function it returns puts the export back.
func forge(t *testing.T, dir, table string, content []byte) (restore func()) {
	t.Helper()
	old := map[string][]byte{}
	replace := func(name string, change func(raw []byte) []byte) (before, after string) {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		old[name] = raw
		changed := change(raw)
		if err = os.WriteFile(filepath.Join(dir, name), changed, 0o600); err != nil {
			t.Fatal(err)
		}
		a, b := sha256.Sum256(raw), sha256.Sum256(changed)
		return hex.EncodeToString(a[:]), hex.EncodeToString(b[:])
	}
	was, is := replace(table, func([]byte) []byte { return content })
	var m struct {
		Tables []struct {
			File        string
			Bytes, Rows int64
		}
	}
	manifestWas, manifestIs := replace("manifest.json", func(raw []byte) []byte {
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		for _, f := range m.Tables {
			if f.File == table {
				raw = bytes.Replace(raw, fmt.Appendf(nil, "\"bytes\": %d,\n      \"sha256\": %q,\n      \"rows\": %d", f.Bytes, was, f.Rows),
					fmt.Appendf(nil, "\"bytes\": %d,\n      \"sha256\": %q,\n      \"rows\": 0", len(content), is), 1)
			}
		}
		return raw
	})
	replace("SHA256SUMS", func(raw []byte) []byte {
		return bytes.Replace(bytes.Replace(raw, []byte(was), []byte(is), 1), []byte(manifestWas), []byte(manifestIs), 1)
	})
	return func() {
		for name, raw := range old {
			if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestAReopenedTenantHasItsGrantsBack closes a tenant step by step and reopens it: what the closing ended comes back, and
// an account that was closed before stays closed.
func TestAReopenedTenantHasItsGrantsBack(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	clerk := w.actor("clerk", "source.register")
	w.actor("gone", "source.register")
	_, err := w.platform.RevokeFor(ctx, w.tenant, w.home, "gone")
	w.must(err)
	w.provision(bootstrap.Grant{Scope: w.scope(w.home), Actor: actorRef("ai", "agent"), Permissions: []string{"evd.read"}})
	_, err = w.platform.ProvisionInbox(ctx, w.scope(w.home), w.c.Subscriptions())
	w.must(err)
	read := func(sql string, into any) {
		asOwner(t, w.tenant, w.home, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql).Scan(into) })
	}
	active := func() (grants map[string]bool) {
		read(`SELECT jsonb_object_agg(actor_kind || ':' || actor_id, active) FROM brant_auth.actor_grant`, &grants)
		return grants
	}
	before := active()
	w.source(clerk, "one", "text")
	late := evdapi.RegisterSource{IdempotencyKey: w.key(), SourceID: "late", SourceKind: evdapi.KindManualText, ContentText: "text"}

	// While an event waits for the relay, its consumers may still work; people and AI may not.
	o := operatorOf(t, w.tenant)
	_, err = o.close(0)
	wantSaid(t, err, "1 events of "+w.tenant+" are still in the outbox")
	for actor, on := range active() {
		if want := before[actor] && strings.HasPrefix(actor, "system:"); on != want {
			t.Errorf("%s in a closing tenant: active %t", actor, on)
		}
	}
	_, err = w.c.EVD.RegisterSource(clerk, late)
	w.want(err, "PERMISSION_DENIED")

	// Closed: nobody may, and a refused call no longer leaves an entry in the audit trail, which the export has already.
	o.publish()
	if rec, err := o.close(0); err != nil || rec.State != "closed" {
		t.Fatalf("closed: %+v, %v", rec, err)
	}
	for actor, on := range active() {
		if on {
			t.Errorf("%s is active in a closed tenant", actor)
		}
	}
	for change, err := range map[string]error{
		"a name": w.platform.NameFor(ctx, w.tenant, w.home, "clerk", "Clerk"),
		"consumers": func() error {
			_, err := w.platform.ProvisionInbox(ctx, w.scope(w.home), w.c.Subscriptions())
			return err
		}(),
		"the end of an account": func() error { _, err := w.platform.RevokeFor(ctx, w.tenant, w.home, "clerk"); return err }(),
	} {
		if !errors.Is(err, authorization.ErrTenantExit) {
			t.Errorf("%s in a closed tenant: %v", change, err)
		}
	}
	var entries, now int
	read(`SELECT count(*) FROM brant_evd.audit_event`, &entries)
	_, err = w.c.EVD.RegisterSource(clerk, late)
	w.want(err, "PERMISSION_DENIED")
	if read(`SELECT count(*) FROM brant_evd.audit_event`, &now); now != entries {
		t.Errorf("a refused call wrote %d audit entries in a closed tenant", now-entries)
	}
	elsewhere := newWorld(t)
	elsewhere.actor("clerk", "source.register")
	scopes := []kernel.Scope{w.scope(w.home), elsewhere.scope("company.A"), elsewhere.scope("company.B")}
	if remaining, err := w.platform.Remaining(ctx, scopes); err != nil || !reflect.DeepEqual(remaining, scopes[1:]) {
		t.Errorf("remaining %v, %v", remaining, err)
	}

	if rec, err := o.reopen(); err != nil || rec.State != "reopened" || *rec.ReopenedBy != "ops.one" {
		t.Fatalf("reopened: %+v, %v", rec, err)
	}
	if after := active(); !reflect.DeepEqual(after, before) {
		t.Errorf("grants after the reopening %v, before the closing %v", after, before)
	}
	_, err = w.c.EVD.RegisterSource(clerk, late)
	w.must(err)
	w.assign("new", "sales_clerk")
	_, err = o.reopen()
	wantSaid(t, err, "it is open")

	// Closed once more, under a record of its own.
	o.publish()
	if rec, err := o.close(0); err != nil || rec.State != "closed" || rec.ReopenedAt != nil {
		t.Fatalf("closed again: %+v, %v", rec, err)
	}
	var records int
	if read(`SELECT count(*) FROM brant_auth.tenant_exit`, &records); records != 2 {
		t.Errorf("%d records of two closings", records)
	}
}
