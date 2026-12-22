//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// apart proves of what a whole trade left in ICO that each company holds its own copy and nothing shows it another
// (ICO-INV-001): every table forces row level security on tenant and company, no function of the schema runs as its owner,
// and the application role bypasses neither. As that role a company reads its own rows only, writes none into the other
// company's, and without a scope there is nothing. What is recorded is not changed or deleted, not by the owner either.
func (x *icoWorld) apart() {
	x.t.Helper()
	ctx := context.Background()
	list := func(sql string) []string {
		x.t.Helper()
		var out []string
		x.hk.must(x.hk.query("company.A", sql, func(rows pgx.Rows) error {
			var s string
			err := rows.Scan(&s)
			out = append(out, s)
			return err
		}))
		return out
	}
	const tables = "FROM pg_class WHERE relnamespace = 'brant_ico'::regnamespace AND relkind IN ('r', 'p')"
	if got := list("SELECT relname::text " + tables + " ORDER BY 1"); !slices.Equal(got, slices.Sorted(slices.Values(icoTables))) {
		x.t.Fatalf("tables of ICO: %v", got)
	}
	for what, sql := range map[string]string{
		"tables without forced row level security": "SELECT relname::text " + tables + " AND NOT (relrowsecurity AND relforcerowsecurity)",
		"tables without exactly one policy, on tenant and company": "SELECT relname::text " + tables + ` AND (SELECT array_agg(cmd || permissive || roles::text || qual || with_check)
			FROM pg_policies WHERE schemaname = 'brant_ico' AND tablename = relname) IS DISTINCT FROM ARRAY[(SELECT 'ALLPERMISSIVE{public}' || q || q
			FROM (VALUES ('((tenant_id = current_setting(''app.tenant_id''::text, true)) AND (company_id = current_setting(''app.company_id''::text, true)))')) AS v (q))]`,
		"functions that run as the schema's owner": "SELECT proname::text FROM pg_proc WHERE pronamespace = 'brant_ico'::regnamespace AND prosecdef",
		"roles that see every row":                 "SELECT rolname::text FROM pg_roles WHERE rolname = current_user AND (rolsuper OR rolbypassrls)",
	} {
		if got := list(sql); len(got) != 0 {
			x.t.Errorf("%s: %v", what, got)
		}
	}
	owner := func(c *icoCompany, sql string) error {
		tx, err := migratorOf(x.t).Begin(ctx)
		x.hk.must(err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)", c.tenant, c.home)
		x.hk.must(err)
		_, err = tx.Exec(ctx, sql)
		return err
	}
	app := pgtest.AppPool(x.t)
	for _, table := range icoTables {
		name := "brant_ico." + table
		var n int
		if err := app.QueryRow(ctx, "SELECT count(*) FROM "+name).Scan(&n); err != nil || n != 0 {
			x.t.Errorf("without a scope %s has %d rows, %v", table, n, err)
		}
		for _, c := range x.companies() {
			own := c.count(c.home, name)
			if foreign := c.count(c.home, name+fmt.Sprintf(" WHERE (tenant_id, company_id) <> ('%s', '%s')", c.tenant, c.home)); foreign != 0 {
				x.t.Errorf("%s reads %d rows of others in %s", c.home, foreign, table)
			}
			if own == 0 && (c != x.cn || table != "external_order") { // the buyer's alone
				x.t.Errorf("%s has nothing in %s: nothing is proven of it", c.home, table)
				continue
			}
			if own == 0 {
				continue
			}
			err := c.exec(c.home, fmt.Sprintf(`INSERT INTO %[1]s OVERRIDING SYSTEM VALUE SELECT (jsonb_populate_record(r, '{"company_id": "%[2]s"}')).* FROM %[1]s r LIMIT 1`, name, c.other))
			if err == nil || !strings.Contains(err.Error(), "row-level security") {
				x.t.Errorf("%s writes a row of %s into %s: %v", c.home, table, c.other, err)
			}
			if err = c.exec(c.home, "DELETE FROM "+name); err == nil || !strings.Contains(err.Error(), "permission denied") {
				x.t.Errorf("%s deletes from %s: %v", c.home, table, err)
			}
			if table == "action_result" || table == "audit_event" { // the ledger's, as in every context: the application role alone writes them
				continue
			}
			if err = owner(c, "DELETE FROM "+name); err == nil || !strings.Contains(err.Error(), "is not deleted") {
				x.t.Errorf("the owner deletes from %s: %v", table, err)
			}
		}
	}
	for _, sql := range []string{"UPDATE brant_ico.outgoing_message SET content = content || ' '", "UPDATE brant_ico.incoming_message SET content_sha256 = content_sha256",
		"UPDATE brant_ico.binding SET internal_order_id = internal_order_id", "UPDATE brant_ico.counterpart_version SET reason = reason"} {
		if err := x.hk.exec("company.A", sql); err == nil || !strings.Contains(err.Error(), "permission denied") {
			x.t.Errorf("as the application role %s: %v", sql, err)
		}
	}
	if err := owner(x.hk, "UPDATE brant_ico.outgoing_message SET row_version = row_version + 1, content = content || ' '"); err == nil ||
		!strings.Contains(err.Error(), "keeps what it records") {
		x.t.Errorf("the owner changes what was said: %v", err)
	}
}
