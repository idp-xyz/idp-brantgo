//go:build integration

package postgres

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// explained runs each query twice: as it is, and under EXPLAIN, whose plan it keeps.
type explained struct {
	pgx.Tx
	plan string
}

func (e *explained) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := e.Tx.Query(ctx, "EXPLAIN (ANALYZE, COSTS OFF) "+sql, args...)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	e.plan = strings.Join(lines, "\n")
	return e.Tx.Query(ctx, sql, args...)
}

// The quotes of one customer and of one RFQ, and the RFQs a page of a list asks about, are found by an index and not
// by reading every quote of the company: the statements the store runs, planned for the application role, under row
// level security, in a company of 4 000 quotes.
func TestQuotesOfACustomerAndOfAnRfqAreFoundByAnIndex(t *testing.T) {
	ctx := context.Background()
	scope := kernel.Scope{Tenant: kernel.TenantID(pgtest.UniqueID(t, "trd.index.")), Company: "company.A"}
	app := pgtest.AppPool(t)
	scoped := func() pgx.Tx {
		t.Helper()
		tx, err := app.Begin(ctx)
		if err == nil {
			_, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`,
				string(scope.Tenant), string(scope.Company))
		}
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	// Quote i is of customer i mod 400 and of RFQ i mod 2000; the higher i, the later its change.
	tx := scoped()
	for _, sql := range []string{
		`INSERT INTO brant_trd.quote_root (tenant_id, company_id, quote_id, root_version, last_revision, owner_actor_id, labels, internal_note,
			control_state, control_epoch, created_at, updated_at)
			SELECT $1, $2, 'quote.' || i, 1, 1, 'sales.1', '{}', '', 'unbound', 0, now(), now() - (4000 - i) * interval '1 minute'
			FROM generate_series(1, 4000) i`,
		`INSERT INTO brant_trd.quote_revision (tenant_id, company_id, quote_id, revision, status, data, content_hash, contributors, saved_by_kind,
			saved_by_id, saved_epoch, saved_at)
			SELECT $1, $2, 'quote.' || i, 1, 'working', json_build_object('customer_ref', json_build_object('party_id', 'party.' || i % 400),
				'rfq_ref', json_build_object('rfq_id', 'rfq.' || i % 2000))::text, repeat('a', 64), '{sales.1}', 'human', 'sales.1', 1, now()
			FROM generate_series(1, 4000) i`,
	} {
		if _, err := tx.Exec(ctx, sql, string(scope.Tenant), string(scope.Company)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pgtest.MigratorPool(t).Exec(ctx, "ANALYZE brant_trd.quote_root, brant_trd.quote_revision"); err != nil {
		t.Fatal(err)
	}

	e := &explained{Tx: scoped()}
	defer func() { _ = e.Rollback(ctx) }()
	sight := Sight{DataScope: "company", ActorID: "sales.1", Limit: 51}
	by := func(index, condition string) {
		t.Helper()
		if !strings.Contains(e.plan, index+" on quote_revision r") || !strings.Contains(e.plan, condition) ||
			strings.Contains(e.plan, "Seq Scan on quote_revision") {
			t.Fatalf("not by %s:\n%s", index, e.plan)
		}
	}
	quotes := func(f QuoteFilter) []string {
		t.Helper()
		f.Now = time.Now()
		rows, err := ListQuotes(ctx, e, scope, f, sight)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.ID+" "+r.CustomerID+" "+r.RfqID)
		}
		return ids
	}

	got := quotes(QuoteFilter{CustomerID: "party.7"})
	by("quote_revision_of_customer", "(customer_party_id = 'party.7'::text)")
	if len(got) != 10 || got[0] != "quote.3607 party.7 rfq.1607" || got[9] != "quote.7 party.7 rfq.7" {
		t.Fatalf("the customer's quotes: %v", got)
	}
	got = quotes(QuoteFilter{RfqID: "rfq.7"})
	by("quote_revision_of_rfq", "(rfq_id = 'rfq.7'::text)")
	if !slices.Equal(got, []string{"quote.2007 party.7 rfq.7", "quote.7 party.7 rfq.7"}) {
		t.Fatalf("the RFQ's quotes: %v", got)
	}
	coverage, err := RfqCoverage(ctx, e, scope, []string{"rfq.7", "rfq.8", "rfq.none"}, sight)
	by("quote_revision_of_rfq", "(rfq_id = ANY ('{rfq.7,rfq.8,rfq.none}'::text[]))")
	if want := []RfqCoverageRow{{"rfq.7", "quote.2007", 2}, {"rfq.8", "quote.2008", 2}}; err != nil || !slices.Equal(coverage, want) {
		t.Fatalf("coverage %v %v, want %v", coverage, err, want)
	}
}
