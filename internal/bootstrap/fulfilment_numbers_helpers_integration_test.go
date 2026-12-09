//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What the tests of S7-12 batch 3 (the inspection report, the shipment, the export declaration, the
// goods receipt, goods issue and stock adjustment, the claim) share.

// ruleRefusals is a command that takes a number of documentType, run on one document that it would
// create or move to its numbered state: run sends it as ctx (a new idempotency key each time),
// written reports whether the document was written or numbered. fixture is the fixture's rule of
// the type (fulfilmentNumbers), at root version 2; path is the member POL's refusals are moved to.
// bare holds the command and not number.issue.
type ruleRefusals struct {
	docType, fixture, path string
	actor, bare            context.Context
	run                    func(ctx context.Context) error
	written                func() bool
}

// refusedByTheRule sends r's command in every state in which POL refuses the number — an actor
// without number.issue; the fixture's rule retired, so none in force; two rules in force (rows
// published before the one-rule invariant); one rule, exhausted — and requires POL's refusal at r's
// path with a reason that says what to do, the document not written and no number of the type
// taken but the one the filler took to reach the rule's end. The command then goes through when the
// company has a rule with numbers left again.
func refusedByTheRule(t *testing.T, w *world, r ruleRefusals) {
	t.Helper()
	before := w.issuedOf(r.docType)
	refused := func(when string, ctx context.Context, wantCode, reasonPart string) {
		t.Helper()
		err := r.run(ctx)
		if code(err) != wantCode || path(err) != r.path || !strings.Contains(reason(err), reasonPart) {
			t.Fatalf("%s: %v at %s (%s)", when, err, path(err), reason(err))
		}
		if r.written() {
			t.Fatalf("%s: the document was written", when)
		}
	}
	refused("an actor without number.issue", r.bare, kernel.CodePermissionDenied, polapi.NumberPermissionReason)
	reviewer := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "rule.keeper"), Permissions: allPermissions,
		DataScope: "company", Team: "trade"})
	w.retireRule(reviewer, r.fixture, 2)
	refused("no rule", r.actor, polapi.CodeConfigNotActive, r.docType)
	rule := func(id, prefix string) {
		w.publishedBeforeTheRule(id, fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`,
			r.docType, prefix))
	}
	rule(r.docType+".a", "XA-")
	rule(r.docType+".b", "XB-")
	refused("two rules in force", r.actor, polapi.CodeBusinessKeyConflict, "retire all but one in 设置 › 单据编号")
	w.retireRule(reviewer, r.docType+".b", 2)
	_, err := w.c.POL.IssueNumber(r.actor, polapi.IssueNumber{IdempotencyKey: w.key(), DocumentType: r.docType, BusinessRef: "filler"})
	w.must(err)
	w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 99999 WHERE document_type = '`+r.docType+`'`))
	refused("the rule exhausted", r.actor, polapi.CodeSequenceExhausted, "has issued the last number of period")
	if n := w.issuedOf(r.docType); n != before+1 {
		t.Fatalf("the refused commands took numbers: %d of %s (%d before, the filler's is one)", n, r.docType, before)
	}
	// A wider rule in its place counts on from the type's counter.
	w.retireRule(reviewer, r.docType+".a", 2)
	w.publishedBeforeTheRule(r.docType+".c", fmt.Sprintf(`{"document_type":"%s","prefix":"XC-","width":6,"reset":"annual","time_zone":"Asia/Shanghai"}`,
		r.docType))
	if err = r.run(r.actor); err != nil || !r.written() {
		t.Fatalf("with a rule again: %v", err)
	}
}

// eventOf returns the payload of the last event of type typ of source in company.A that names
// document id in member key, nil when there is none.
func (w *world) eventOf(source, typ, key, id string) map[string]any {
	w.t.Helper()
	var out map[string]any
	for _, e := range w.events("company.A", source) {
		if e.Type == typ && e.Payload[key] == id {
			out = e.Payload
		}
	}
	return out
}

// numberOf is the n-th number of the fixture's rule with prefix (QC-, SH-, …) this year.
func numberOf(prefix string, n int) string {
	return fmt.Sprintf("%s%s-%05d", prefix, shanghaiYear(), n)
}

// unnumbered takes the number off document id of table (keyed by column key), in one transaction of
// the migrator that lifts the table's guards for that statement only: the row as a database from
// before the release holds it. POL's record of the number it issued stays; the tests that use this
// ask POL for no number of the document afterwards.
func unnumbered(w *world, table, key, id string) {
	w.t.Helper()
	ctx := context.Background()
	tx, err := pgtest.MigratorPool(w.t).Begin(ctx)
	w.must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range []string{"SELECT set_config('app.tenant_id', '" + w.tenant + "', true), set_config('app.company_id', 'company.A', true)",
		"ALTER TABLE " + table + " DISABLE TRIGGER USER", "UPDATE " + table + " SET number = NULL WHERE " + key + " = '" + id + "'",
		"ALTER TABLE " + table + " ENABLE TRIGGER USER"} {
		_, err = tx.Exec(ctx, sql)
		w.must(err)
	}
	w.must(tx.Commit(ctx))
}

// waiters counts the sessions that wait for the row the test holds (holding), directly or behind one
// another, and no session that waits for another session's row in the same database (S7-12 batch 3
// review round: the loop tests order their commits by it).
func TestWaitersCountsOnlyTheTestsOwnSessions(t *testing.T) {
	w := newWorld(t)
	w.fulfilmentNumbers()
	ctx := context.Background()
	migrator := pgtest.MigratorPool(t)
	lock := func(id string) pgx.Tx {
		tx, err := migrator.Begin(ctx)
		w.must(err)
		_, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
		w.must(err)
		var n int
		w.must(tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM brant_pol.config_root WHERE config_id = $1 FOR UPDATE) r`, id).Scan(&n))
		return tx
	}
	release := holdRow(t, w, "brant_pol.config_root", "config_id = 'inspection.seq'")
	foreign := lock("shipment.seq") // another session's row, not the test's
	waiting := make(chan pgx.Tx, 3)
	started := 0
	t.Cleanup(func() { // whatever happened, no session is left waiting
		_ = foreign.Rollback(ctx)
		release()
		for ; started > 0; started-- {
			select {
			case tx := <-waiting:
				_ = tx.Rollback(ctx)
			case <-time.After(20 * time.Second):
				return
			}
		}
	})
	started++
	go func() { waiting <- lock("shipment.seq") }() // waits for the foreign row
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if n := waiters(t); n != 0 {
			t.Fatalf("a session waiting for another session's row is counted: %d", n)
		}
	}
	started += 2
	go func() { waiting <- lock("inspection.seq") }() // waits for the test's row
	go func() { waiting <- lock("inspection.seq") }() // and behind that one
	for deadline := time.Now().Add(20 * time.Second); waiters(t) < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the test's own waiters: %d, want 2", waiters(t))
		}
	}
	if n := waiters(t); n != 2 {
		t.Fatalf("the test's own waiters: %d, want 2", n)
	}
}
