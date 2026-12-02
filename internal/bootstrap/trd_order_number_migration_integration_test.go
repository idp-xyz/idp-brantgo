//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// Migration trd/000017 as brant-migrate applies it, on orders that exist (S7-12, review round).
// TestOrdersFromBeforeOrdersWereNumbered runs the commands on an order without a number; this is
// the file itself, on rows of several tenants.

// oldTRD is a schema with TRD's tables as migrations 000001 to 000016 made them, and the SQL of
// 000017 for it.
type oldTRD struct {
	t        *testing.T
	migrator *pgxpool.Pool
	schema   string
	numbers  string
}

// trdMigrations returns the SQL of TRD's migration files for schema: those before the order
// numbers (000001 to 000016) as one script, and 000017. The files are the applied ones, read from
// migrations/trd, with the schema's name in place of brant_trd.
func trdMigrations(t *testing.T, schema string) (before, numbers string) {
	t.Helper()
	files, err := filepath.Glob("../../migrations/trd/*.sql")
	if err != nil || len(files) < 17 {
		t.Fatalf("TRD's migrations: %v, %v", files, err)
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sql := strings.ReplaceAll(string(raw), "brant_trd", schema)
		switch name := filepath.Base(f); {
		case name < "000017":
			before += strings.Replace(sql, "CREATE SCHEMA "+schema+";", "", 1) + "\n"
		case name == "000017_trd_order_numbers.sql":
			numbers = sql
		}
	}
	if numbers == "" {
		t.Fatal("migrations/trd/000017_trd_order_numbers.sql is missing")
	}
	return before, numbers
}

func newOldTRD(t *testing.T) *oldTRD {
	o := &oldTRD{t: t, migrator: pgtest.MigratorPool(t)}
	o.schema = pgtest.SchemaFunc(t, o.migrator, pgtest.AppPool(t), "brant_t_trd_", func(name string) string {
		var before string
		before, o.numbers = trdMigrations(t, name)
		// The files name every object with its schema, and trd/000011 finds three constraints by
		// their definitions as PostgreSQL prints them when the schema is not on the search path, as
		// in a deployed database: the path SchemaFunc sets is taken off again.
		return "SET LOCAL search_path TO public;\n" + before
	})
	return o
}

// exec runs statements in one transaction of the migrator, with no scope set.
func (o *oldTRD) exec(statements ...string) error {
	ctx := context.Background()
	return pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
		for _, s := range statements {
			if _, err := tx.Exec(ctx, s); err != nil {
				return fmt.Errorf("%w\n%s", err, s)
			}
		}
		return nil
	})
}

// fill stores rows of the three tables the migration touches the way a database filled before it
// has them. The rows are written without the rest of an order's world (its quote, acceptance,
// reviews), so the constraints that tie them to it — foreign keys, and the checks and guards of
// what the commands write — are lifted for the writing and the guards and the forced row level
// security put back before the migration runs: the file meets the tables as it meets them in a
// deployed database. Every column the rows do not name gets a value of its type.
func (o *oldTRD) fill(rows map[string][]map[string]any) {
	o.t.Helper()
	ctx := context.Background()
	tables := []string{"sales_order", "sales_order_amendment", "sales_order_document"}
	var lift, restore []string
	for _, table := range tables {
		qualified := o.schema + "." + table
		constraints, err := o.migrator.Query(ctx, `SELECT conname FROM pg_constraint WHERE conrelid = $1::regclass AND contype IN ('f', 'c')`, qualified)
		if err != nil {
			o.t.Fatal(err)
		}
		names, err := pgx.CollectRows(constraints, pgx.RowTo[string])
		if err != nil {
			o.t.Fatal(err)
		}
		for _, n := range names {
			lift = append(lift, "ALTER TABLE "+qualified+" DROP CONSTRAINT "+pgx.Identifier{n}.Sanitize())
		}
		lift = append(lift, "ALTER TABLE "+qualified+" DISABLE TRIGGER USER", "ALTER TABLE "+qualified+" NO FORCE ROW LEVEL SECURITY")
		restore = append(restore, "ALTER TABLE "+qualified+" ENABLE TRIGGER USER", "ALTER TABLE "+qualified+" FORCE ROW LEVEL SECURITY")
	}
	if err := o.exec(lift...); err != nil {
		o.t.Fatal(err)
	}
	for _, table := range tables {
		columns, err := o.migrator.Query(ctx, `SELECT column_name, data_type FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = $2 AND is_nullable = 'NO' AND column_default IS NULL ORDER BY ordinal_position`, o.schema, table)
		if err != nil {
			o.t.Fatal(err)
		}
		type column struct{ name, kind string }
		required, err := pgx.CollectRows(columns, func(row pgx.CollectableRow) (column, error) {
			var c column
			return c, row.Scan(&c.name, &c.kind)
		})
		if err != nil {
			o.t.Fatal(err)
		}
		for _, row := range rows[table] {
			var names, values []string
			var args []any
			add := func(name, value string, arg any) {
				names = append(names, pgx.Identifier{name}.Sanitize())
				if arg != nil {
					args = append(args, arg)
					value = fmt.Sprintf("$%d", len(args))
				}
				values = append(values, value)
			}
			for _, c := range required {
				if v, ok := row[c.name]; ok {
					add(c.name, "", v)
					continue
				}
				switch {
				case strings.Contains(c.kind, "timestamp"):
					add(c.name, "now()", nil)
				case c.kind == "bigint" || c.kind == "integer" || c.kind == "numeric":
					add(c.name, "1", nil)
				case c.kind == "boolean":
					add(c.name, "false", nil)
				case c.kind == "bytea":
					add(c.name, "''::bytea", nil)
				default:
					add(c.name, "'x'", nil)
				}
			}
			for name, v := range row {
				if !strings.Contains(strings.Join(names, ","), pgx.Identifier{name}.Sanitize()) {
					add(name, "", v)
				}
			}
			if _, err := o.migrator.Exec(ctx, "INSERT INTO "+o.schema+"."+table+" ("+strings.Join(names, ", ")+") VALUES ("+strings.Join(values, ", ")+")",
				args...); err != nil {
				o.t.Fatalf("%s %v: %v", table, row, err)
			}
		}
	}
	if err := o.exec(restore...); err != nil {
		o.t.Fatal(err)
	}
}

// migrate applies migration 000017 the way brant-migrate applies a file: as the migrator, in one
// transaction, with no scope set. The migrator owns the tables and does not bypass row level
// security, which is forced on them: what the file reads and writes of the rows, it reads and
// writes by its own statements.
func (o *oldTRD) migrate() error { return o.exec(o.numbers) }

// numbers returns "tenant/company/order" → order_number ("" for none) of every order, read with
// row level security lifted for the read.
func (o *oldTRD) orderNumbers() map[string]string {
	o.t.Helper()
	ctx := context.Background()
	out := map[string]string{}
	err := pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "ALTER TABLE "+o.schema+".sales_order NO FORCE ROW LEVEL SECURITY"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT tenant_id || '/' || company_id || '/' || order_id, coalesce(order_number, '') FROM "+o.schema+".sales_order")
		if err != nil {
			return err
		}
		var key, number string
		if _, err = pgx.ForEachRow(rows, []any{&key, &number}, func() error {
			out[key] = number
			return nil
		}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "ALTER TABLE "+o.schema+".sales_order FORCE ROW LEVEL SECURITY")
		return err
	})
	if err != nil {
		o.t.Fatal(err)
	}
	return out
}

func oldOrder(tenant, company, id, status string) map[string]any {
	return map[string]any{"tenant_id": tenant, "company_id": company, "order_id": id, "status": status, "number": "QT-2026-00001"}
}

func oldDocument(tenant, company, order string, revision int, kind, number string) map[string]any {
	return map[string]any{"tenant_id": tenant, "company_id": company, "order_id": order, "order_revision": revision, "document_kind": kind, "number": number}
}

// The file gives every order that has a sales contract the number of that contract, in every
// tenant and company, and no other order a number: an order with contracts of several revisions
// (one number, as POL keeps one per order), an order with a proforma invoice only (a PI has numbers
// of its own), an ended order with a contract (it keeps its number), orders without documents. The
// quote's number in the column number is untouched. Afterwards the tables are as the file leaves
// them in a deployed database: row level security forced, the guards on, the numbers unique per
// company, and an order's number set once.
func TestTheOrderNumberMigrationAsItIsApplied(t *testing.T) {
	o := newOldTRD(t)
	o.fill(map[string][]map[string]any{
		"sales_order": {
			oldOrder("tenant.a", "company.A", "order.1", "active"),    // S/C of revision 1
			oldOrder("tenant.a", "company.A", "order.2", "active"),    // S/C of revisions 1, 2 and 3, a PI
			oldOrder("tenant.a", "company.A", "order.3", "active"),    // a PI only
			oldOrder("tenant.a", "company.A", "order.4", "active"),    // no document
			oldOrder("tenant.a", "company.A", "order.5", "draft"),     // a draft with its S/C
			oldOrder("tenant.a", "company.A", "order.6", "cancelled"), // ended, with its S/C
			oldOrder("tenant.a", "company.B", "order.1", "active"),    // another company, the same order ID
			oldOrder("tenant.b", "company.A", "order.1", "active"),    // another tenant, the same order ID
			oldOrder("tenant.b", "company.A", "order.9", "draft"),     // no document
		},
		"sales_order_document": {
			oldDocument("tenant.a", "company.A", "order.1", 1, "sales_contract", "SC-2026-00001"),
			oldDocument("tenant.a", "company.A", "order.2", 1, "sales_contract", "SC-2026-00002"),
			oldDocument("tenant.a", "company.A", "order.2", 2, "sales_contract", "SC-2026-00002"),
			oldDocument("tenant.a", "company.A", "order.2", 3, "sales_contract", "SC-2026-00002"),
			oldDocument("tenant.a", "company.A", "order.2", 1, "proforma_invoice", "PI-2026-00001"),
			oldDocument("tenant.a", "company.A", "order.3", 1, "proforma_invoice", "PI-2026-00002"),
			oldDocument("tenant.a", "company.A", "order.5", 1, "sales_contract", "SC-2026-00003"),
			oldDocument("tenant.a", "company.A", "order.6", 1, "sales_contract", "SC-2026-00004"),
			oldDocument("tenant.a", "company.B", "order.1", 1, "sales_contract", "SC-2026-00001"), // a company's numbers are its own
			oldDocument("tenant.b", "company.A", "order.1", 2, "sales_contract", "SCB-2026-00007"),
		},
		"sales_order_amendment": {
			{"tenant_id": "tenant.a", "company_id": "company.A", "order_id": "order.2", "amendment_id": "amendment.1", "status": "applied"},
			{"tenant_id": "tenant.b", "company_id": "company.A", "order_id": "order.1", "amendment_id": "amendment.1", "status": "draft"},
		},
	})
	if err := o.migrate(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"tenant.a/company.A/order.1": "SC-2026-00001", "tenant.a/company.A/order.2": "SC-2026-00002", "tenant.a/company.A/order.3": "",
		"tenant.a/company.A/order.4": "", "tenant.a/company.A/order.5": "SC-2026-00003", "tenant.a/company.A/order.6": "SC-2026-00004",
		"tenant.a/company.B/order.1": "SC-2026-00001", "tenant.b/company.A/order.1": "SCB-2026-00007", "tenant.b/company.A/order.9": "",
	}
	got := o.orderNumbers()
	for key, number := range want {
		if got[key] != number {
			t.Errorf("%s: order_number %q, want %q", key, got[key], number)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the orders after the migration: %v", got)
	}
	ctx := context.Background()
	// Row level security is forced again on the tables the file lifted it from, and the guards are on.
	var unforced, disabled int
	if err := o.migrator.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relnamespace = $1::regnamespace
		AND relname IN ('sales_order', 'sales_order_document', 'sales_order_amendment') AND NOT (relrowsecurity AND relforcerowsecurity)`, o.schema).Scan(&unforced); err != nil {
		t.Fatal(err)
	}
	if err := o.migrator.QueryRow(ctx, `SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal AND tgenabled <> 'O'
		AND tgrelid IN ($1::regclass, $2::regclass, $3::regclass)`, o.schema+".sales_order", o.schema+".sales_order_document",
		o.schema+".sales_order_amendment").Scan(&disabled); err != nil {
		t.Fatal(err)
	}
	if unforced != 0 || disabled != 0 {
		t.Fatalf("after the migration %d of the tables have no forced row level security and %d triggers are off", unforced, disabled)
	}
	// The amendments have no number, and no column of theirs was filled.
	scoped := func(tenant, company, sql string, dest ...any) error {
		return pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`, tenant, company); err != nil {
				return err
			}
			if len(dest) == 0 {
				_, err := tx.Exec(ctx, sql)
				return err
			}
			return tx.QueryRow(ctx, sql).Scan(dest...)
		})
	}
	var numbered, quotes int
	if err := scoped("tenant.a", "company.A", "SELECT count(*) FROM "+o.schema+".sales_order_amendment WHERE number IS NOT NULL", &numbered); err != nil {
		t.Fatal(err)
	}
	if err := scoped("tenant.a", "company.A", "SELECT count(*) FROM "+o.schema+".sales_order WHERE number = 'QT-2026-00001'", &quotes); err != nil {
		t.Fatal(err)
	}
	if numbered != 0 || quotes != 6 {
		t.Fatalf("%d amendments numbered, %d orders of tenant.a company.A with their quote's number", numbered, quotes)
	}
	// The order's number is set once, and unique in its company.
	set := func(order, number string) error {
		return scoped("tenant.a", "company.A", "UPDATE "+o.schema+".sales_order SET order_number = '"+number+"' WHERE order_id = '"+order+"'")
	}
	if err := set("order.1", "SC-2026-00099"); err == nil || !strings.Contains(err.Error(), "takes its number once") {
		t.Fatalf("an order renumbered: %v", err)
	}
	if err := set("order.4", "SC-2026-00002"); err == nil || !strings.Contains(err.Error(), "sales_order_order_number") {
		t.Fatalf("a second order with one number: %v", err)
	}
	if err := set("order.4", "SC-2026-00005"); err != nil {
		t.Fatalf("an active order without a number takes one: %v", err)
	}
}

// Orders whose sales contract documents disagree on the number stop the file: none is given
// either, and nothing of the file is applied.
func TestTheOrderNumberMigrationStopsAtDisagreeingContracts(t *testing.T) {
	o := newOldTRD(t)
	o.fill(map[string][]map[string]any{
		"sales_order": {oldOrder("tenant.a", "company.A", "order.1", "active"), oldOrder("tenant.b", "company.A", "order.2", "active")},
		"sales_order_document": {
			oldDocument("tenant.a", "company.A", "order.1", 1, "sales_contract", "SC-2026-00001"),
			oldDocument("tenant.b", "company.A", "order.2", 1, "sales_contract", "SC-2026-00001"),
			oldDocument("tenant.b", "company.A", "order.2", 2, "sales_contract", "SC-2026-00002"),
		},
	})
	err := o.migrate()
	if err == nil || !strings.Contains(err.Error(), "order order.2 of company company.A has sales contract documents with different numbers") {
		t.Fatalf("contracts that disagree: %v", err)
	}
	var column int
	if err = o.migrator.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = 'sales_order' AND column_name = 'order_number'`, o.schema).Scan(&column); err != nil || column != 0 {
		t.Fatalf("the refused file left the column behind: %d, %v", column, err)
	}
}
