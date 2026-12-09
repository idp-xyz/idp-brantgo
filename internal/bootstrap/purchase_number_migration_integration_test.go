//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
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

// Migrations sup/000004, pur/000008 and mfg/000002 (S7-12 batch 2) as brant-migrate applies them —
// as the migrator, in one transaction, with no scope set — on schemas of each context's earlier
// migrations holding rows of several tenants: the rows keep no number (none is issued for the past),
// the tables are as a deployed database has them afterwards, and the guards hold the numbers.

// oldSchema is a schema with a context's tables as its migrations before file made them, and the
// SQL of file for it.
type oldSchema struct {
	t        *testing.T
	migrator *pgxpool.Pool
	schema   string
	file     string
}

// newOldSchema builds the schema of context dir (brant_<dir>) from its migration files before file.
func newOldSchema(t *testing.T, dir, file string) *oldSchema {
	o := &oldSchema{t: t, migrator: pgtest.MigratorPool(t)}
	real := "brant_" + dir
	o.schema = pgtest.SchemaFunc(t, o.migrator, pgtest.AppPool(t), "brant_t_"+dir+"_", func(name string) string {
		files, err := filepath.Glob("../../migrations/" + dir + "/*.sql")
		if err != nil || len(files) == 0 {
			t.Fatalf("migrations of %s: %v, %v", dir, files, err)
		}
		sort.Strings(files)
		var before string
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			sql := strings.ReplaceAll(string(raw), real, name)
			switch base := filepath.Base(f); {
			case base < file:
				before += strings.Replace(sql, "CREATE SCHEMA "+name+";", "", 1) + "\n"
			case base == file:
				o.file = sql
			}
		}
		if o.file == "" {
			t.Fatalf("migrations/%s/%s is missing", dir, file)
		}
		// As in a deployed database, the schema is not on the search path.
		return "SET LOCAL search_path TO public;\n" + before
	})
	return o
}

// exec runs statements in one transaction of the migrator, with no scope set.
func (o *oldSchema) exec(statements ...string) error {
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

// scoped runs sql in one transaction of the migrator in tenant's company.A scope.
func (o *oldSchema) scoped(tenant, sql string, dest ...any) error {
	ctx := context.Background()
	return pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, tenant); err != nil {
			return err
		}
		if len(dest) == 0 {
			_, err := tx.Exec(ctx, sql)
			return err
		}
		return tx.QueryRow(ctx, sql).Scan(dest...)
	})
}

// fill stores rows of tables the way a database filled before the file has them, without the rest
// of their world: the constraints that tie them to it (foreign keys, checks) are lifted and the
// guards and the forced row level security put back before the file runs. Every column the rows do
// not name gets a value of its type.
func (o *oldSchema) fill(tables []string, rows map[string][]map[string]any) {
	o.t.Helper()
	ctx := context.Background()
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
			WHERE table_schema = $1 AND table_name = $2 AND is_nullable = 'NO' AND column_default IS NULL AND is_identity = 'NO'
			ORDER BY ordinal_position`, o.schema, table)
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
			seen := map[string]bool{}
			add := func(name, value string, arg any) {
				seen[name] = true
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
				case c.kind == "bigint" || c.kind == "integer" || c.kind == "numeric" || c.kind == "smallint":
					add(c.name, "1", nil)
				case c.kind == "boolean":
					add(c.name, "false", nil)
				case c.kind == "jsonb":
					add(c.name, "'{}'::jsonb", nil)
				case c.kind == "ARRAY":
					add(c.name, "'{x}'", nil)
				case c.kind == "date":
					add(c.name, "current_date", nil)
				default:
					add(c.name, "'x'", nil)
				}
			}
			for name, v := range row {
				if !seen[name] {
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

// migrate applies the file as brant-migrate applies a file.
func (o *oldSchema) migrate() error { return o.exec(o.file) }

var errRolledBack = errors.New("rolled back")

// numbered counts the rows of table that have a number, in every tenant, with row level security
// lifted for the read; and checks that the table has its row level security forced and its triggers
// on again.
func (o *oldSchema) numbered(table string) int {
	o.t.Helper()
	ctx := context.Background()
	var n, unforced, disabled int
	err := pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE oid = $1::regclass AND NOT (relrowsecurity AND relforcerowsecurity)`,
			o.schema+"."+table).Scan(&unforced); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal AND tgenabled <> 'O' AND tgrelid = $1::regclass`,
			o.schema+"."+table).Scan(&disabled); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "ALTER TABLE "+o.schema+"."+table+" NO FORCE ROW LEVEL SECURITY"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM "+o.schema+"."+table+" WHERE number IS NOT NULL").Scan(&n); err != nil {
			return err
		}
		return errRolledBack // the lifted security is rolled back
	})
	if !errors.Is(err, errRolledBack) {
		o.t.Fatal(err)
	}
	if unforced != 0 || disabled != 0 {
		o.t.Fatalf("%s after the migration: row level security not forced (%d), %d triggers off", table, unforced, disabled)
	}
	return n
}

// wantRefused runs sql in tenant's scope and requires it refused with a message containing want.
func (o *oldSchema) wantRefused(what, tenant, sql, want string) {
	o.t.Helper()
	if err := o.scoped(tenant, sql); err == nil || !strings.Contains(err.Error(), want) {
		o.t.Fatalf("%s: %v (want %q)", what, err, want)
	}
}

// sup/000004 on supplier RFQs of two tenants (drafts, issued, closed): none has a number afterwards.
// A request is stored only with a number — the insert the binary before the file runs (it names no
// number) is refused, and so is its save of a draft that has none —; a draft that has none takes one
// as it is saved; a number is not changed, and one company holds a number once.
func TestTheSupplierRfqNumberMigrationAsItIsApplied(t *testing.T) {
	o := newOldSchema(t, "sup", "000004_sup_supplier_rfq_number.sql")
	rfq := func(tenant, id, status string) map[string]any {
		r := map[string]any{"tenant_id": tenant, "company_id": "company.A", "supplier_rfq_id": id, "status": status, "row_version": 3,
			"content_hash": strings.Repeat("a", 64), "saved_by_kind": "human"}
		if status != "draft" {
			r["issued_version"], r["issued_by_kind"], r["issued_by_id"], r["issue_epoch"], r["issued_at"] = 2, "human", "buyer", 1, "2026-11-01T00:00:00Z"
			r["issue_reason"], r["issue_evidence"] = "sent", `[{"source_id":"s","locator":"l"}]`
		}
		return r
	}
	o.fill([]string{"supplier_rfq"}, map[string][]map[string]any{"supplier_rfq": {
		rfq("tenant.a", "request.1", "draft"), rfq("tenant.a", "request.2", "issued"), rfq("tenant.a", "request.3", "closed"),
		rfq("tenant.b", "request.1", "draft"), rfq("tenant.b", "request.9", "issued"),
	}})
	if err := o.migrate(); err != nil {
		t.Fatal(err)
	}
	if n := o.numbered("supplier_rfq"); n != 0 {
		t.Fatalf("%d supplier RFQs from before have a number", n)
	}
	s := o.schema + ".supplier_rfq"
	// The statements of the binary before the file (adapters/postgres/store.go at main 17ec313).
	o.wantRefused("the earlier binary's insert", "tenant.a", `INSERT INTO `+s+` (tenant_id, company_id, supplier_rfq_id, status, row_version, data,
		content_hash, owner_actor_id, owner_team_id, saved_by_kind, saved_by_id, saved_epoch, saved_at, created_at, updated_at)
		VALUES ('tenant.a', 'company.A', 'request.new', 'draft', 1, '{}', repeat('b', 64), 'buyer', NULL, 'human', 'buyer', 1, now(), now(), now())`,
		"a supplier RFQ is saved with its number")
	o.wantRefused("the earlier binary's save of a draft without a number", "tenant.a", `UPDATE `+s+` SET row_version = 4, data = '{"x":1}',
		updated_at = now() WHERE supplier_rfq_id = 'request.1'`, "a draft is saved with its number")
	if err := o.scoped("tenant.a", `UPDATE `+s+` SET row_version = 4, number = 'RFQ-2026-000001', updated_at = now() WHERE supplier_rfq_id = 'request.1'`); err != nil {
		t.Fatalf("a draft from before takes its number as it is saved: %v", err)
	}
	o.wantRefused("a number changed", "tenant.a", `UPDATE `+s+` SET row_version = 5, number = 'RFQ-2026-000002' WHERE supplier_rfq_id = 'request.1'`,
		"takes its number once")
	o.wantRefused("an issued request numbered", "tenant.a", `UPDATE `+s+` SET row_version = 4, number = 'RFQ-2026-000003' WHERE supplier_rfq_id = 'request.2'`,
		"is not edited")
	o.wantRefused("one number twice in a company", "tenant.a", `INSERT INTO `+s+` (tenant_id, company_id, supplier_rfq_id, status, row_version, data,
		content_hash, owner_actor_id, saved_by_kind, saved_by_id, saved_epoch, saved_at, created_at, updated_at, number)
		VALUES ('tenant.a', 'company.A', 'request.new', 'draft', 1, '{}', repeat('b', 64), 'buyer', 'human', 'buyer', 1, now(), now(), now(),
		'RFQ-2026-000001')`, "supplier_rfq_number")
	if err := o.scoped("tenant.b", `UPDATE `+s+` SET row_version = 4, number = 'RFQ-2026-000001', updated_at = now() WHERE supplier_rfq_id = 'request.1'`); err != nil {
		t.Fatalf("another tenant's company holds the same number: %v", err)
	}
}

// pur/000008 on changes and deliveries of two tenants: none has a number afterwards. A change is
// applied only with its number — the application the binary before the file runs (it names no
// number) is refused, the same with a number goes through —, a change not applied has none, and a
// delivery's number is set once, by the update that verifies a claim of it.
func TestThePurchaseNumberMigrationAsItIsApplied(t *testing.T) {
	o := newOldSchema(t, "pur", "000008_pur_change_delivery_numbers.sql")
	change := func(tenant, id, status string) map[string]any {
		r := map[string]any{"tenant_id": tenant, "company_id": "company.A", "change_id": id, "commitment_id": "commitment.1", "status": status,
			"base_revision": 1, "order_hash": strings.Repeat("c", 64), "currency": "USD", "request": `{}`, "request_hash": strings.Repeat("d", 64),
			"document": `{}`, "change_hash": strings.Repeat("e", 64), "evidence": `[{"source_id":"s","locator":"l"}]`, "prepared_by_kind": "human",
			"prepared_by_id": "buyer", "row_version": 2, "decided_by_kind": "human", "decided_by_id": "reviewer", "decide_epoch": 1,
			"decided_at": "2026-11-01T00:00:00Z", "decision": "approve", "acknowledgements": "[]"}
		if status == "applied" {
			r["row_version"], r["applied_by_kind"], r["applied_by_id"], r["apply_epoch"], r["applied_at"], r["applied_revision"] = 3, "human",
				"buyer", 1, "2026-11-02T00:00:00Z", 2
		}
		return r
	}
	o.fill([]string{"purchase_commitment", "purchase_commitment_revision", "purchase_commitment_change", "supplier_delivery"},
		map[string][]map[string]any{
			"purchase_commitment": {
				{"tenant_id": "tenant.a", "company_id": "company.A", "commitment_id": "commitment.1", "status": "issued", "revision": 2,
					"requested_by_id": "requester"},
				{"tenant_id": "tenant.b", "company_id": "company.A", "commitment_id": "commitment.1", "status": "issued", "revision": 2,
					"requested_by_id": "requester"},
			},
			"purchase_commitment_revision": {
				{"tenant_id": "tenant.a", "company_id": "company.A", "commitment_id": "commitment.1", "revision": 2, "kind": "change", "change_id": "change.2"},
				{"tenant_id": "tenant.b", "company_id": "company.A", "commitment_id": "commitment.1", "revision": 2, "kind": "change", "change_id": "change.1"},
			},
			"purchase_commitment_change": {
				change("tenant.a", "change.1", "applied"), change("tenant.a", "change.2", "approved"), change("tenant.b", "change.1", "applied"),
			},
			"supplier_delivery": {
				{"tenant_id": "tenant.a", "company_id": "company.A", "delivery_id": "delivery.1", "row_version": 2, "latest_version": 1, "verified_version": 1},
				{"tenant_id": "tenant.a", "company_id": "company.A", "delivery_id": "delivery.2", "row_version": 1, "latest_version": 1},
				{"tenant_id": "tenant.b", "company_id": "company.A", "delivery_id": "delivery.1", "row_version": 2, "latest_version": 1, "verified_version": 1},
			},
		})
	if err := o.migrate(); err != nil {
		t.Fatal(err)
	}
	if a, b := o.numbered("purchase_commitment_change"), o.numbered("supplier_delivery"); a != 0 || b != 0 {
		t.Fatalf("from before: %d changes and %d deliveries have a number", a, b)
	}
	x, d := o.schema+".purchase_commitment_change", o.schema+".supplier_delivery"
	// The application of change.2, which made revision 2: as the binary before the file writes it
	// (adapters/postgres/change.go SaveChange at main 17ec313), and with the number.
	apply := `UPDATE ` + x + ` SET status = 'applied', row_version = 3, applied_by_kind = 'human', applied_by_id = 'buyer', apply_epoch = 1,
		applied_at = now(), applied_revision = 2, updated_at = now()`
	o.wantRefused("the earlier binary's application", "tenant.a", apply+` WHERE change_id = 'change.2'`, "changes only along SM-PUR-COMMITMENT-CHANGE")
	if err := o.scoped("tenant.a", apply+`, number = 'POA-2026-000001' WHERE change_id = 'change.2'`); err != nil {
		t.Fatalf("the application with its number: %v", err)
	}
	o.wantRefused("an applied change renumbered", "tenant.a", `UPDATE `+x+` SET row_version = 4, number = 'POA-2026-000002' WHERE change_id = 'change.2'`,
		"changes only along")
	o.wantRefused("a change from before numbered", "tenant.a", `UPDATE `+x+` SET row_version = 4, number = 'POA-2026-000002' WHERE change_id = 'change.1'`,
		"changes only along")
	// A delivery's number goes with a verification and with nothing else.
	o.wantRefused("a delivery numbered without a verification", "tenant.a", `UPDATE `+d+` SET row_version = 3, number = 'SDN-2026-000001'
		WHERE delivery_id = 'delivery.1'`, "takes its number once")
	// The root's guard alone: the deferred check that a delivery is whole at commit (its versions, which
	// these rows do not have) is set aside for the statement.
	if err := o.exec("ALTER TABLE " + d + " DISABLE TRIGGER supplier_delivery_whole"); err != nil {
		t.Fatal(err)
	}
	if err := o.scoped("tenant.a", `UPDATE `+d+` SET row_version = 2, verified_version = 1, number = 'SDN-2026-000001'
		WHERE delivery_id = 'delivery.2'`); err != nil {
		t.Fatalf("a delivery numbered by its verification: %v", err)
	}
	o.wantRefused("a delivery renumbered", "tenant.a", `UPDATE `+d+` SET row_version = 3, latest_version = 2, number = 'SDN-2026-000002'
		WHERE delivery_id = 'delivery.2'`, "takes its number once")
	if err := o.exec("ALTER TABLE " + d + " ENABLE TRIGGER supplier_delivery_whole"); err != nil {
		t.Fatal(err)
	}
}

// mfg/000002 on subcontracts of two tenants: none has a number afterwards; a subcontract is inserted
// only with a number — the insert the binary before the file runs is refused —, and the number never
// changes.
func TestTheSubcontractNumberMigrationAsItIsApplied(t *testing.T) {
	o := newOldSchema(t, "mfg", "000002_mfg_subcontract_number.sql")
	sc := func(tenant, id string) map[string]any {
		return map[string]any{"tenant_id": tenant, "company_id": "company.A", "subcontract_id": id, "status": "issued", "currency_code": "USD",
			"processing_fee_minor": "0", "order_hash": strings.Repeat("a", 64), "subject_hash": strings.Repeat("b", 64),
			"issue_hash": strings.Repeat("c", 64), "request_hash": strings.Repeat("c", 64), "opened_by_kind": "human"}
	}
	o.fill([]string{"subcontract_order"}, map[string][]map[string]any{"subcontract_order": {sc("tenant.a", "sc.1"), sc("tenant.a", "sc.2"), sc("tenant.b", "sc.1")}})
	if err := o.migrate(); err != nil {
		t.Fatal(err)
	}
	if n := o.numbered("subcontract_order"); n != 0 {
		t.Fatalf("%d subcontracts from before have a number", n)
	}
	s := o.schema + ".subcontract_order"
	insert := `INSERT INTO ` + s + ` (tenant_id, company_id, subcontract_id, status, row_version, plan_id, operation_id, quantity, unit_id,
		unit_revision, currency_code, minor_units, processing_fee_minor, factory_party_id, sku_id, spec_revision, commitment_id, order_id,
		order_line_id, order_revision, order_hash, subject_hash, issue_hash, request_hash, owner_actor_id, owner_team_id, opened_by_kind,
		opened_by_id, open_epoch, opened_at%s) VALUES ('tenant.a', 'company.A', 'sc.new', 'issued', 1, 'plan.1', 'op.1', 1, 'PCS', 1, 'USD', 2, '0',
		'factory.1', 'sku.1', 1, NULL, 'order.1', 'L1', 1, repeat('a', 64), repeat('b', 64), repeat('c', 64), repeat('c', 64), 'buyer', NULL, 'human',
		'buyer', 1, now()%s)`
	o.wantRefused("the earlier binary's insert (adapters/postgres/store.go at main 17ec313)", "tenant.a", fmt.Sprintf(insert, "", ""),
		"a subcontract is issued with its number")
	if err := o.scoped("tenant.a", fmt.Sprintf(insert, ", number", ", 'SUB-2026-000001'")); err != nil {
		t.Fatalf("an issue with its number: %v", err)
	}
	o.wantRefused("a number changed", "tenant.a", `UPDATE `+s+` SET row_version = 2, number = 'SUB-2026-000002' WHERE subcontract_id = 'sc.new'`,
		"keeps the number it was issued with")
	o.wantRefused("one from before numbered", "tenant.a", `UPDATE `+s+` SET row_version = 2, number = 'SUB-2026-000002' WHERE subcontract_id = 'sc.1'`,
		"keeps the number it was issued with")
}
