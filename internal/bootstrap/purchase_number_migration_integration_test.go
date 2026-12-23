//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Migrations sup/000004, pur/000008 and mfg/000002 (S7-12 batch 2) as brant-migrate applies them, on
// the state a deployed database has before them; and the writes of the binary before them, run as
// the application role on the schema after them (S7-12 review round, item 6a).
//
// The "before" state: a schema of the context's migrations before the file, every constraint and
// guard in place, holding rows of two tenants that the context's commands wrote. The commands run in
// test worlds on the database's own schema; their rows are copied, column by column, into the schema
// of the earlier files — without the new column, which is what the binary before the file writes —
// in the order of the foreign keys, every CHECK and foreign key checked as the rows arrive. Only the
// guards are lifted while the copy writes (they admit no row in a later state than its first; the rows
// passed them when the commands wrote them), in the transaction that writes, so nothing else ever
// sees them lifted. Then the file is applied as brant-migrate applies a file: as the migrator, in one
// transaction, with no scope set.

// oldSchema is a schema with a context's tables as its migrations before file made them, and the
// SQL of file for it.
type oldSchema struct {
	t        *testing.T
	migrator *pgxpool.Pool
	real     string // brant_<dir>
	schema   string
	file     string
	only     []string // the tables copied, all of the context's when empty (S7-12 batch 3: CNX's have foreign key cycles elsewhere)
}

// newOldSchema builds the schema of context dir from its migration files before file.
func newOldSchema(t *testing.T, dir, file string) *oldSchema {
	o := &oldSchema{t: t, migrator: pgtest.MigratorPool(t), real: "brant_" + dir}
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
			sql := strings.ReplaceAll(string(raw), o.real, name)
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

// tables returns the context's tables but its ledger in the order of their foreign keys: a table
// after every table it references.
func (o *oldSchema) tables() []string {
	o.t.Helper()
	ctx := context.Background()
	rows, err := o.migrator.Query(ctx, `SELECT c.relname FROM pg_class c WHERE c.relnamespace = $1::regnamespace AND c.relkind = 'r'
		AND c.relname NOT IN ('action_result', 'audit_event') ORDER BY c.relname`, o.schema)
	o.must(err)
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	o.must(err)
	if len(o.only) > 0 {
		all = slices.DeleteFunc(all, func(t string) bool { return !slices.Contains(o.only, t) })
	}
	rows, err = o.migrator.Query(ctx, `SELECT c.relname, p.relname FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid
		JOIN pg_class p ON p.oid = k.confrelid WHERE k.contype = 'f' AND c.relnamespace = $1::regnamespace AND p.relnamespace = $1::regnamespace
		AND c.oid <> p.oid`, o.schema)
	o.must(err)
	parents := map[string][]string{}
	var child, parent string
	_, err = pgx.ForEachRow(rows, []any{&child, &parent}, func() error {
		parents[child] = append(parents[child], parent)
		return nil
	})
	o.must(err)
	var out []string
	for len(out) < len(all) {
		before := len(out)
		for _, t := range all {
			if slices.Contains(out, t) {
				continue
			}
			ready := true
			for _, p := range parents[t] {
				ready = ready && (slices.Contains(out, p) || !slices.Contains(all, p))
			}
			if ready {
				out = append(out, t)
			}
		}
		if len(out) == before {
			o.t.Fatalf("the foreign keys of %s form a cycle: %v", o.schema, parents)
		}
	}
	return out
}

func (o *oldSchema) must(err error) {
	o.t.Helper()
	if err != nil {
		o.t.Fatal(err)
	}
}

// copyFrom copies the rows of the context's tables in tenant's company.A, as the commands wrote them
// in the database's own schema, into the old schema, every column the old schema has.
func (o *oldSchema) copyFrom(tenant string) {
	o.t.Helper()
	scope, err := kernel.NewScope(tenant, "company.A")
	o.must(err)
	o.copyOf(scope)
}

// copyOf is copyFrom for any company.
func (o *oldSchema) copyOf(scope kernel.Scope) {
	o.t.Helper()
	ctx := context.Background()
	tables := o.tables()
	err := pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`, string(scope.Tenant), string(scope.Company)); err != nil {
			return err
		}
		for _, table := range tables {
			if _, err := tx.Exec(ctx, "ALTER TABLE "+o.schema+"."+table+" DISABLE TRIGGER USER"); err != nil {
				return err
			}
		}
		for _, table := range tables {
			rows, err := tx.Query(ctx, `SELECT column_name FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2
				AND is_generated = 'NEVER' ORDER BY ordinal_position`, o.schema, table)
			if err != nil {
				return err
			}
			columns, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			list := strings.Join(columns, ", ")
			if _, err = tx.Exec(ctx, "INSERT INTO "+o.schema+"."+table+" ("+list+") OVERRIDING SYSTEM VALUE SELECT "+list+" FROM "+o.real+"."+table); err != nil {
				return fmt.Errorf("%s: %w", table, err)
			}
		}
		// Deferred foreign keys (CNX's declaration versions and receipts) are checked now, before the
		// guards are put back, which a table with pending trigger events does not allow.
		if _, err := tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
			return err
		}
		for _, table := range tables {
			if _, err := tx.Exec(ctx, "ALTER TABLE "+o.schema+"."+table+" ENABLE TRIGGER USER"); err != nil {
				return err
			}
		}
		return nil
	})
	o.must(err)
}

// migrate applies the file as brant-migrate applies a file: as the migrator, in one transaction,
// with no scope set.
func (o *oldSchema) migrate() error {
	ctx := context.Background()
	return pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, o.file)
		return err
	})
}

// count returns how many rows of table tenant's company.A has, and how many of them have a number
// (the column the file adds, when numbered).
func (o *oldSchema) count(tenant, table string, numbered bool) (rows, withNumber int) {
	o.t.Helper()
	ctx := context.Background()
	sql := "SELECT count(*), 0 FROM " + o.schema + "." + table
	if numbered {
		sql = "SELECT count(*), count(number) FROM " + o.schema + "." + table
	}
	o.must(pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, tenant); err != nil {
			return err
		}
		return tx.QueryRow(ctx, sql).Scan(&rows, &withNumber)
	}))
	return rows, withNumber
}

// applied copies the rows of tenants into the old schema, applies the file and requires that every
// table the file numbers keeps its rows, none of them with a number (none is issued for the past),
// and that each tenant had rows of each.
func (o *oldSchema) applied(tenants []string, numbered ...string) {
	o.t.Helper()
	for _, tenant := range tenants {
		o.copyFrom(tenant)
	}
	before := map[string]int{}
	for _, tenant := range tenants {
		for _, table := range numbered {
			n, _ := o.count(tenant, table, false)
			if n == 0 {
				o.t.Fatalf("%s has no %s to migrate", tenant, table)
			}
			before[tenant+"/"+table] = n
		}
	}
	if err := o.migrate(); err != nil {
		o.t.Fatal(err)
	}
	for _, tenant := range tenants {
		for _, table := range numbered {
			if n, withNumber := o.count(tenant, table, true); n != before[tenant+"/"+table] || withNumber != 0 {
				o.t.Fatalf("%s %s after the file: %d rows (%d before), %d with a number", tenant, table, n, before[tenant+"/"+table], withNumber)
			}
		}
	}
}

// sup/000004 on the supplier RFQs of two tenants — drafts, issued and closed requests saved, issued
// and closed by SUP's commands.
func TestTheSupplierRfqNumberMigrationAsItIsApplied(t *testing.T) {
	var tenants []string
	for range 2 {
		s := newSupWorld(t)
		for _, id := range []string{"request.draft", "request.issued", "request.closed"} {
			_, err := s.saveRequest(s.author, s.key(), id, 0)
			s.must(err)
		}
		for _, id := range []string{"request.issued", "request.closed"} {
			_, err := s.c.SUP.RecordSupplierRfqIssued(s.author, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: id,
				ExpectedVersion: 1, Reason: "已发出", Evidence: evidenceOf("发送记录")})
			s.must(err)
		}
		_, err := s.c.SUP.CloseSupplierRfq(s.author, supapi.CloseSupplierRfq{IdempotencyKey: s.key(), SupplierRfqID: "request.closed",
			ExpectedVersion: 2, Reason: "已收到报价", Evidence: evidenceOf("报价")})
		s.must(err)
		tenants = append(tenants, s.tenant)
	}
	newOldSchema(t, "sup", "000004_sup_supplier_rfq_number.sql").applied(tenants, "supplier_rfq")
}

// pur/000008 on the changes and deliveries of two tenants: changes applied, approved and rejected,
// deliveries verified, corrected and verified again, rejected and awaiting verification — with the
// drafts, allocations, commitments and revisions they stand on.
func TestThePurchaseNumberMigrationAsItIsApplied(t *testing.T) {
	var tenants []string
	for range 2 {
		w := newPurWorld(t)
		c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
		approvedChange(w, c, "purchase.a46", "commitment.1", "change.applied")
		_, err := c.apply(w.author, "change.applied", 2)
		w.must(err)
		c.approved("change.approved", "commitment.1", 2, changeLine("105", "offer.1", ""))
		r, err := c.prepare(w.author, "change.rejected", "commitment.1", 2, changeLine("108", "offer.1", ""))
		w.must(err)
		_, err = w.pur.DecideCommitmentChange(w.reviewer, purapi.DecideCommitmentChange{IdempotencyKey: w.key(), ChangeID: "change.rejected",
			ExpectedVersion: r.RowVersion, ChangeHash: r.ChangeHash, Decision: purapi.DecisionReject, Reason: "合成：不接受"})
		w.must(err)
		x := c.x
		for _, id := range []string{"delivery.verified", "delivery.rejected", "delivery.pending"} {
			_, err = x.record(w.author, id, "commitment.1", "20")
			w.must(err)
		}
		_, err = x.verify(w.reviewer, "delivery.verified", 1, "20")
		w.must(err)
		_, err = x.correct(w.author, "delivery.verified", "commitment.1", "15", 2)
		w.must(err)
		_, err = x.verify(w.reviewer, "delivery.verified", 3, "15")
		w.must(err)
		_, err = x.reject(w.reviewer, "delivery.rejected", 1)
		w.must(err)
		tenants = append(tenants, w.tenant)
	}
	newOldSchema(t, "pur", "000008_pur_change_delivery_numbers.sql").applied(tenants, "purchase_commitment_change", "supplier_delivery")
}

// mfg/000002 on the subcontract orders of two tenants, issued and progressed by MFG's commands.
func TestTheSubcontractNumberMigrationAsItIsApplied(t *testing.T) {
	var tenants []string
	for range 2 {
		m := newMfgWorld(t, true)
		for _, id := range []string{"sc.1", "sc.2"} {
			_, err := m.issue(m.issuer, m.key(), id, "10")
			m.must(err)
		}
		_, err := m.c.MFG.RecordProgress(m.issuer, mfgProgress("sc.2", "pg.1", 1, "in_progress", "4"))
		m.must(err)
		tenants = append(tenants, m.tenant)
	}
	newOldSchema(t, "mfg", "000002_mfg_subcontract_number.sql").applied(tenants, "subcontract_order")
}

// The writes of the binary before the files, as the application role in a company's scope, on the
// schema after them. Where the earlier binary's statement is short it is run as written at main
// 17ec313 (adapters/postgres); for the application of a change, which writes six tables, today's
// command runs with a trigger of the test's tenant that takes the number off the change's row as it
// is written — exactly what the earlier binary's statement, which names no number, leaves there.
// The guards refuse each; the same statements with a number, and the earlier binary's writes that
// number nothing, go through.
func TestTheEarlierBinarysWritesAreRefused(t *testing.T) {
	s := newSupWorld(t)
	_, err := s.saveRequest(s.author, s.key(), "request.1", 0)
	s.must(err)
	s.unnumberedCopy("request.1", "request.old")
	insert := `INSERT INTO brant_sup.supplier_rfq (tenant_id, company_id, supplier_rfq_id, status, row_version, data, content_hash,
		owner_actor_id, owner_team_id, saved_by_kind, saved_by_id, saved_epoch, saved_at, created_at, updated_at)
		VALUES ('` + s.tenant + `', 'company.A', 'request.new', 'draft', 1, '{}', repeat('b', 64), 'editor', 'trade', 'human', 'editor', 1, now(), now(), now())`
	save := func(id string) string {
		return `UPDATE brant_sup.supplier_rfq SET status = 'draft', row_version = row_version + 1, data = '{"x":1}', content_hash = repeat('c', 64),
			updated_at = now() WHERE supplier_rfq_id = '` + id + `'`
	}
	issue := `UPDATE brant_sup.supplier_rfq SET status = 'issued', row_version = 2, issued_version = 2, updated_at = now(), issued_by_kind = 'human',
		issued_by_id = 'editor', issue_epoch = 1, issued_at = now(), issue_reason = '已发出', issue_evidence = '[{"source_id":"s","locator":"l"}]'
		WHERE supplier_rfq_id = 'request.old'`
	for _, c := range []struct{ what, sql, want string }{
		{"the earlier binary's insert of a supplier RFQ", insert, "a supplier RFQ is saved with its number"},
		{"its save of a draft without a number", save("request.old"), "a draft is saved and issued only with its number"},
		{"its issue of a draft without a number", issue, "a draft is saved and issued only with its number"},
		{"a number changed", `UPDATE brant_sup.supplier_rfq SET row_version = row_version + 1, number = 'RFQ-X-1' WHERE supplier_rfq_id = 'request.1'`,
			"takes its number once"},
	} {
		if err = s.appTx(c.sql); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", c.what, err)
		}
	}
	// Its save of a draft that has its number names no number and leaves it: that goes through.
	s.must(s.appTx(save("request.1")))
	if s.requestNumber(s.author, "request.1") != "RFQ-"+shanghaiYear()+"-00001" {
		t.Fatal("the earlier binary's save took the number off")
	}

	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	approvedChange(w, c, "purchase.a46", "commitment.1", "change.1")
	drop := stripNumber(w.world, "brant_pur.purchase_commitment_change")
	_, err = c.apply(w.author, "change.1", 2)
	if err == nil || !strings.Contains(err.Error(), "changes only along SM-PUR-COMMITMENT-CHANGE") {
		t.Fatalf("the application without the number: %v", err)
	}
	drop()
	_, err = c.apply(w.author, "change.1", 2)
	w.must(err)
	if err = w.appTx(`UPDATE brant_pur.purchase_commitment_change SET row_version = 4, number = 'POA-X-1' WHERE change_id = 'change.1'`); err == nil ||
		!strings.Contains(err.Error(), "changes only along") {
		t.Fatalf("an applied change renumbered: %v", err)
	}

	m := newMfgWorld(t, true)
	subcontract := `INSERT INTO brant_mfg.subcontract_order (tenant_id, company_id, subcontract_id, status, row_version,
		plan_id, operation_id, quantity, unit_id, unit_revision, currency_code, minor_units, processing_fee_minor, factory_party_id,
		sku_id, spec_revision, commitment_id, order_id, order_line_id, order_revision, order_hash, subject_hash, issue_hash, request_hash,
		owner_actor_id, owner_team_id, opened_by_kind, opened_by_id, open_epoch, opened_at%s)
		VALUES ('` + m.tenant + `', 'company.A', 'sc.old', 'issued', 1, 'plan.pub', 'op.1', 1::numeric, 'PCS', 1, 'USD', 2, '0', 'factory.1',
		'sku.1', 1, NULL, 'order.1', 'L1', 1, repeat('a', 64), repeat('b', 64), repeat('c', 64), repeat('c', 64), 'mfg.buyer', NULL, 'human',
		'mfg.buyer', 1, now()%s)`
	if err = m.appTx(fmt.Sprintf(subcontract, "", "")); err == nil || !strings.Contains(err.Error(), "a subcontract is issued with its number") {
		t.Fatalf("the earlier binary's insert of a subcontract: %v", err)
	}
	m.must(m.appTx(fmt.Sprintf(subcontract, ", number", ", 'SUB-X-1'")))
}

// stripNumber makes every update of table in w's tenant write no number until the returned function
// drops the trigger: the row as the binary before pur/000008 writes it. Its name puts it before the
// table's guards (the triggers of one event fire in the order of their names).
func stripNumber(w *world, table string) func() {
	w.t.Helper()
	migrator := migratorOf(w.t)
	trigger := "a_" + strings.ReplaceAll(pgtest.UniqueID(w.t, "strip_"), ".", "_")
	pgtest.Schema(w.t, migrator, pgtest.AppPool(w.t), "brant_t_strip_", fmt.Sprintf(`
CREATE FUNCTION {{schema}}.strip() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN NEW.number := NULL; RETURN NEW; END $$;
CREATE TRIGGER %s BEFORE UPDATE ON %s FOR EACH ROW WHEN (NEW.tenant_id = '%s') EXECUTE FUNCTION {{schema}}.strip();`, trigger, table, w.tenant))
	return func() {
		if _, err := migrator.Exec(context.Background(), "DROP TRIGGER "+trigger+" ON "+table); err != nil {
			w.t.Fatal(err)
		}
	}
}
