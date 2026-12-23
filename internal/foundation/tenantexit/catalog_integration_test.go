//go:build integration

package tenantexit

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// throwaway matches the schemas other tests make for themselves (pgtest.Schema) and drop at any moment.
var throwaway = regexp.MustCompile(`[0-9a-f]{12}\.`)

func open(t *testing.T) (*Exit, *[]string) {
	t.Helper()
	var said []string
	x, err := Open(context.Background(), pgtest.MigratorDSN(t), func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Disconnect(context.Background()) })
	return x, &said
}

// migrated returns the tables the migrations made: those of tenants and the names of the others.
func migrated(t *testing.T) (tenants []table, others []string) {
	t.Helper()
	x, _ := open(t)
	all, others, err := tables(context.Background(), x.conn)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(t table) bool { return throwaway.MatchString(t.Name) }),
		slices.DeleteFunc(others, throwaway.MatchString)
}

// A table that a migration adds is exported, compared and erased without anyone naming it, if it is made as every table is.
// This test fails for one that is not, until its migration or this package says what an exit does with it.
func TestEveryTableIsTheTenantsOrHasAReason(t *testing.T) {
	tenants, others := migrated(t)
	if len(tenants) < 300 {
		t.Fatalf("the catalogue has %d tables of tenants: is the database migrated?", len(tenants))
	}
	if named := slices.Sorted(maps.Keys(withoutTenant)); !slices.Equal(others, named) {
		t.Errorf("tables without tenant_id are\n  %s\nwithoutTenant gives a reason for\n  %s", strings.Join(others, "\n  "), strings.Join(named, "\n  "))
	}
	for _, table := range tenants {
		if words.Schemas[table.schema()] == "" {
			t.Errorf("%s: the design data have no word for its schema, and README.txt none for the receiver", table.Name)
		}
		if len(table.Key) == 0 {
			t.Errorf("%s has no primary key: the export gives its rows no order", table.Name)
		}
		if _, bento := byScope[table.Name]; !bento && !table.has("company_id") {
			t.Errorf("%s has tenant_id but no company_id, by which an exit finds its rows", table.Name)
		}
		for _, r := range table.References {
			if !strings.HasPrefix(r.Table, table.schema()+".") {
				t.Errorf("%s refers to %s: an erasure goes through one schema after the other", table.Name, r.Table)
			}
		}
	}
}

// A column is left out by its name. When this fails, a migration has added one: look at what it holds. If it is a secret,
// list it here; if not, its name must not say so.
func TestTheExportLeavesOutSecretsOnly(t *testing.T) {
	tenants, _ := migrated(t)
	var got []string
	for _, table := range tenants {
		for _, c := range table.Columns {
			if c.LeftOut != "" {
				got = append(got, table.Name+"."+c.Name)
			}
		}
	}
	if want := []string{"bento.outbox.lease_token"}; !slices.Equal(got, want) {
		t.Errorf("the export leaves out %v, looked at were %v", got, want)
	}
}

func TestRowsAreDeletedBeforeWhatTheyReferTo(t *testing.T) {
	tenants, _ := migrated(t)
	place := map[string]int{}
	groups := deletionOrder(tenants)
	for i, group := range groups {
		for _, table := range group {
			if _, twice := place[table.Name]; twice {
				t.Errorf("%s is deleted twice", table.Name)
			}
			place[table.Name] = i
		}
	}
	if len(place) != len(tenants) {
		t.Errorf("%d of %d tables are deleted", len(place), len(tenants))
	}
	for _, table := range tenants {
		for _, r := range table.References {
			if place[table.Name] > place[r.Table] {
				t.Errorf("%s refers to %s and is deleted after it", table.Name, r.Table)
			}
		}
	}
}

// TestNobodyElseIsUnguardedDuringAnErasure stops an erasure where its transaction has switched the guards off, and tries to
// delete another tenant's row as the owner role: it has to wait, and after the erasure the guard is there again.
func TestNobodyElseIsUnguardedDuringAnErasure(t *testing.T) {
	ctx := context.Background()
	other := pgtest.UniqueID(t, "tenant.")
	y, _ := open(t)
	inOther := func(sql string) error {
		return y.asTenant(ctx, other, func(tx pgx.Tx) error {
			if err := enter(ctx, tx, scopeOf(other, "company.A")); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, sql)
			return err
		})
	}
	if err := inOther(fmt.Sprintf(`INSERT INTO brant_evd.source_content (tenant_id, company_id, content_id, sha256, content_text, created_at)
		VALUES ('%s', 'company.A', 'content.1', repeat('0', 64), 'text', now())`, other)); err != nil {
		t.Fatal(err)
	}
	const remove = `SET LOCAL lock_timeout = 100; DELETE FROM brant_evd.source_content`
	x, _ := open(t)
	all, _ := migrated(t)
	guarded := slices.DeleteFunc(all, func(t table) bool { return t.Name != "brant_evd.source_content" })
	if err := x.locking(ctx, "leaving", "the table", func(tx pgx.Tx) error {
		if err := lock(ctx, tx, guarded); err != nil {
			return err
		}
		if err := guards(ctx, tx, guarded, "DISABLE"); err != nil {
			return err
		}
		if err := inOther(remove); sqlState(err) != "55P03" {
			t.Errorf("deleting another tenant's row while the guards are off: %v", err)
		}
		return guards(ctx, tx, guarded, "ENABLE")
	}); err != nil {
		t.Fatal(err)
	}
	if err := inOther(remove); err == nil || sqlState(err) == "55P03" {
		t.Errorf("deleting another tenant's row after the erasure: %v", err)
	}
}

// TestAnErasureBuildsAndDropsIndexesOfItsOwn erases a tenant whose foreign keys count as many reads, after a run that left
// an index behind.
func TestAnErasureBuildsAndDropsIndexesOfItsOwn(t *testing.T) {
	ctx := context.Background()
	reads := manyReads
	manyReads = 0
	t.Cleanup(func() { manyReads = reads })
	x, said := open(t)
	tenant := pgtest.UniqueID(t, "tenant.")
	left := helpersOf(tenant) + "1"
	if _, err := x.conn.Exec(ctx, `CREATE INDEX `+left+` ON brant_evd.source_origin (content_id)`); err != nil {
		t.Fatal(err)
	}
	if err := x.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		if err := enter(ctx, tx, scopeOf(tenant, "company.A")); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, fmt.Sprintf(`INSERT INTO brant_auth.authority_scope (tenant_id, company_id) VALUES ('%[1]s', 'company.A');
			INSERT INTO brant_evd.source_content (tenant_id, company_id, content_id, sha256, content_text, created_at)
				SELECT '%[1]s', 'company.A', 'content.' || i, encode(sha256(i::text::bytea), 'hex'), '合成文本 ' || i, now() FROM generate_series(1, 20) i;
			INSERT INTO brant_evd.source_origin (tenant_id, company_id, origin_id, content_id, source_kind, owner_actor_id, registered_at)
				SELECT '%[1]s', 'company.A', 'origin.' || i, 'content.' || i, 'manual_text', 'sales', now() FROM generate_series(1, 20) i`, tenant))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Close(ctx, CloseRequest{Tenant: tenant, Operator: "ops.one", Reason: "test", WaitingDays: MinWaitingDays}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "export")
	_, sum, err := x.Export(ctx, ExportRequest{Tenant: tenant, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, recorded, err := x.Compare(ctx, dir, "ops.two"); err != nil || !recorded {
		t.Fatalf("compare: recorded %t, %v", recorded, err)
	}
	rec, err := x.Erase(ctx, EraseRequest{Tenant: tenant, Operator: "ops.three", ManifestSHA256: sum, EarlyReason: "test", Confirm: tenant})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int64{"brant_auth.authority_scope": 1, "brant_evd.source_content": 20, "brant_evd.source_origin": 20}; !maps.Equal(rec.ErasedRows, want) {
		t.Errorf("erased %v, want %v", rec.ErasedRows, want)
	}
	if !slices.Contains(*said, "building an index on brant_evd.source_origin (tenant_id, company_id, content_id) for the time of the erasure") {
		t.Errorf("no index was built: %s", strings.Join(*said, "\n"))
	}
	var indexes int
	if err = x.conn.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE starts_with(relname, $1)`, helpersOf(tenant)).Scan(&indexes); err != nil || indexes != 0 {
		t.Errorf("%d indexes of the erasure are left, %v", indexes, err)
	}
}
