//go:build integration

package bootstrap_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The numbers of the sales chain, the review round of S7-12 batch 1.

// issuedOfType is how many numbers of documentType POL issued in company.A.
func (q *trdWorld) issuedOfType(documentType string) (n int) {
	q.t.Helper()
	q.must(q.execScan("company.A", `SELECT count(*) FROM brant_pol.issued_number WHERE document_type = '`+documentType+`'`, &n))
	return n
}

// The same command after a transaction that did not commit. The preparation of each of the three
// commands has POL issue the number, by the company's rule and under the key derived from the
// command's; then the context's own transaction fails (a storage failure, injected) and nothing of
// it is kept. Sent again with the same key the command commits with the number POL issued the first
// time: POL replays its action, nothing more is issued, and the next document takes the next number.
func TestTheSameCommandAfterARollbackKeepsItsNumber(t *testing.T) {
	q := newOrderWorld(t)
	failure := func(err error, what string) {
		t.Helper()
		if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	year := shanghaiYear()

	// An inquiry. (The fixture's inquiry has INQ-…-00001.)
	stored, err := q.c.INQ.GetRfq(q.author, "rfq.1")
	q.must(err)
	for _, id := range []string{"rfq.fails", "rfq.next"} {
		draft := inqapi.SaveRfq{IdempotencyKey: q.key(), RfqID: id, CustomerID: stored.CustomerID, ContactID: stored.ContactID, SourceIDs: stored.SourceIDs,
			UnresolvedFields: []string{}}
		for _, l := range stored.Lines {
			draft.Lines = append(draft.Lines, l.RfqLine)
		}
		_, err = q.c.INQ.SaveRfq(q.author, draft)
		q.must(err)
	}
	confirm := inqapi.ConfirmRfqScope{IdempotencyKey: "k.confirm.fails", RfqID: "rfq.fails", ExpectedVersion: 1, EvidenceIDs: stored.SourceIDs}
	drop := q.failInsert("brant_inq.action_result")
	_, err = q.c.INQ.ConfirmRfqScope(q.author, confirm)
	failure(err, "the confirmation whose transaction fails")
	if n, status := q.rfqNumber(q.author, "rfq.fails"); n != "" || status != inqapi.StatusDraft || q.issuedOfType(polapi.DocumentTypeRfq) != 2 {
		t.Fatalf("after the rollback: the inquiry %q (%s), %d inquiry numbers (one issued before the transaction)", n, status, q.issuedOfType(polapi.DocumentTypeRfq))
	}
	drop()
	ready, err := q.c.INQ.ConfirmRfqScope(q.author, confirm)
	q.must(err)
	_, err = q.confirm(q.author, "rfq.next", 1, stored.SourceIDs...)
	q.must(err)
	first, _ := q.rfqNumber(q.author, "rfq.fails")
	second, _ := q.rfqNumber(q.author, "rfq.next")
	if ready.Replayed || first != "INQ-"+year+"-00002" || second != "INQ-"+year+"-00003" || q.issuedOfType(polapi.DocumentTypeRfq) != 3 {
		t.Fatalf("the retry: %q (replayed %v), the next inquiry %q, %d inquiry numbers", first, ready.Replayed, second, q.issuedOfType(polapi.DocumentTypeRfq))
	}

	// An order.
	_, o := q.prepared("fails")
	decided := q.reviewed(o, "review.fails")
	activate := q.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.fails")
	drop = q.failInsert("brant_trd.sales_order_commit_evidence")
	_, err = q.c.TRD.ActivateOrder(q.author, activate)
	failure(err, "the activation whose transaction fails")
	if v := q.getOrder(o.ObjectID); v.OrderNumber != "" || v.Status != trdapi.OrderDraft || q.orderNumbers() != 1 {
		t.Fatalf("after the rollback: the order %q (%s), %d order numbers", v.OrderNumber, v.Status, q.orderNumbers())
	}
	drop()
	act, err := q.c.TRD.ActivateOrder(q.author, activate)
	q.must(err)
	next := q.activeOrder("next")
	if a, b := q.getOrder(o.ObjectID), q.getOrder(next.ObjectID); act.Replayed || a.OrderNumber != orderNumber(1) || b.OrderNumber != orderNumber(2) || q.orderNumbers() != 2 {
		t.Fatalf("the retry: %q (replayed %v), the next order %q, %d order numbers", a.OrderNumber, act.Replayed, b.OrderNumber, q.orderNumbers())
	}

	// An amendment.
	v := q.getOrder(o.ObjectID)
	prepared, err := q.c.TRD.PrepareAmendment(q.author, q.amendCmd(o.ObjectID, "amendment.fails", 0, v.OrderRevision, v.OrderHash, "110"))
	q.must(err)
	approved := q.decidedAmendment(o.ObjectID, "amendment.fails", prepared.RowVersion)
	q.readyToApply(o.ObjectID, "amendment.fails")
	apply := q.applyCmd(o.ObjectID, "amendment.fails", approved.RowVersion)
	drop = q.failInsert("brant_trd.sales_order_revision")
	_, err = q.c.TRD.ApplyAmendment(q.author, apply)
	failure(err, "the application whose transaction fails")
	if v = q.getOrder(o.ObjectID); v.Amendments[0].Number != "" || v.Amendments[0].Status != trdapi.AmendmentApproved || v.OrderRevision != 1 ||
		q.issuedOfType(polapi.DocumentTypeOrderAmendment) != 1 {
		t.Fatalf("after the rollback: the amendment %+v, %d amendment numbers", v.Amendments[0], q.issuedOfType(polapi.DocumentTypeOrderAmendment))
	}
	drop()
	applied, err := q.c.TRD.ApplyAmendment(q.author, apply)
	q.must(err)
	if v = q.getOrder(o.ObjectID); applied.Replayed || v.Amendments[0].Number != "SCA-"+year+"-00001" || v.OrderRevision != 2 ||
		q.issuedOfType(polapi.DocumentTypeOrderAmendment) != 1 {
		t.Fatalf("the retry: the amendment %q (replayed %v), %d amendment numbers", v.Amendments[0].Number, applied.Replayed,
			q.issuedOfType(polapi.DocumentTypeOrderAmendment))
	}
}

// An order activated and its sales contract generated at the same moment: both commands ask POL
// for the number of the same business reference and both lock the order. Whichever commits first,
// the order has one number, its contract carries it, and POL issued one.
func TestActivationAndContractGenerationAtOnceGiveOneNumber(t *testing.T) {
	d := newDocWorld(t, true)
	for round := 1; round <= 6; round++ {
		id := "quote.x" + string(rune('0'+round))
		o := d.legalDraftOrder(id)
		rvw := d.reviewed(o, "review."+id)
		activate := d.activateOrderCmd(o.ObjectID, rvw.RowVersion, "review."+id)
		generate := d.generateCmd(o.ObjectID, 1, o.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq)
		var wg sync.WaitGroup
		var activateErr, generateErr error
		var sc trdapi.OrderDocumentReceipt
		wg.Add(2)
		go func() { defer wg.Done(); _, activateErr = d.c.TRD.ActivateOrder(d.author, activate) }()
		go func() { defer wg.Done(); sc, generateErr = d.c.TRD.GenerateOrderDocument(d.author, generate) }()
		wg.Wait()
		d.must(activateErr)
		d.must(generateErr)
		v := d.getOrder(o.ObjectID)
		issued := d.issuedFor(d.author, polapi.DocumentTypeOrder, o.ObjectID)
		if v.Status != trdapi.OrderActive || v.OrderNumber != orderNumber(round) || sc.Number != v.OrderNumber || len(issued) != 1 || issued[0].Number != v.OrderNumber ||
			len(v.Documents) != 1 || v.Documents[0].Number != v.OrderNumber || d.orderNumbers() != round {
			t.Fatalf("round %d: the order %q (%s), its S/C %q, POL %+v, %d order numbers", round, v.OrderNumber, v.Status, sc.Number, issued, d.orderNumbers())
		}
	}
}

// migrators are the migrator pools of the tests, one per test (migratorOf).
var migrators sync.Map // *testing.T -> *pgxpool.Pool

// migratorOf returns test t's migrator pool: opened at its first use, closed when the test ends, and
// shared by every helper that reads or writes as the migrator during the test (waiters, holdRow,
// migratorTx, unnumbered, copyWithoutNumber, the strip triggers, asMigrator, unnumberedCopy). A pool
// per call kept a connection per call open until the test ended: waiters, polled every few
// milliseconds, took the server past the 100 connections of CI's PostgreSQL (PR #32, shard 6). A
// session that waits for a lock holds one of the pool's connections; a test that makes several such
// sessions opens them on a pool of its own.
func migratorOf(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if p, ok := migrators.Load(t); ok {
		return p.(*pgxpool.Pool)
	}
	p := pgtest.MigratorPool(t)
	migrators.Store(t, p)
	t.Cleanup(func() { migrators.Delete(t) })
	return p
}

// holders are the backend pids of the sessions the tests hold a row with, by test (holding).
var holders sync.Map // *testing.T -> int

// holding records tx as the session test t holds a row with now, for waiters. A test holds one row
// at a time; a later call replaces the earlier session.
func holding(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	var pid int
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, loaded := holders.Swap(t, pid); !loaded {
		t.Cleanup(func() { holders.Delete(t) })
	}
}

// waiters is how many sessions wait for a lock the session test t holds a row with (holding) holds:
// directly, or behind another session that waits for it. It counts the test's own commands and
// nothing else — not a session of another test or package that waits for something else in the
// same database meanwhile (make integration SHARDS=N runs the other packages in shard 1's database
// while shard 1 runs; S7-12 batch 3 review round).
func waiters(t *testing.T) (n int) {
	t.Helper()
	pid, ok := holders.Load(t)
	if !ok {
		t.Fatal("waiters: the test holds no row (holding)")
	}
	if err := migratorOf(t).QueryRow(context.Background(), `WITH RECURSIVE blocked(pid) AS (
			SELECT a.pid FROM pg_stat_activity a WHERE a.datname = current_database() AND $1 = ANY (pg_blocking_pids(a.pid))
			UNION
			SELECT a.pid FROM pg_stat_activity a JOIN blocked b ON b.pid = ANY (pg_blocking_pids(a.pid))
			WHERE a.datname = current_database())
		SELECT count(*) FROM blocked`, pid.(int)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An amendment approved and applied at the same moment (the reviewer's defect 1): the application,
// sent for the version the approval will produce, prepares while the amendment is still pending —
// so no number is taken for it — and its transaction, which waited for the order behind the
// approval, finds it approved. The application is then prepared again and applies, as it did before
// amendments were numbered. It is never an internal error.
//
// The order of the two commits is made certain: a session holds the lock both commands need on the
// quote root, the approval is sent and waits for it, the application is sent and — after its
// preparation, which read the amendment pending — waits too; then the lock is released. Whichever
// of the two takes it first, the application ends applied (it waited, or it was prepared again) or
// refused by a registered rejection because it got the lock before the approval; over the rounds
// it is applied at least once, and each such round went through the second preparation.
func TestAnAmendmentApprovedAndAppliedAtOnce(t *testing.T) {
	q := newOrderWorld(t)
	o := q.activeOrder("race")
	ctx := context.Background()
	migrator := pgtest.MigratorPool(t)
	applied := 0
	for round := 1; round <= 6; round++ {
		id := "amendment.r" + string(rune('0'+round))
		v := q.getOrder(o.ObjectID)
		prepared, err := q.c.TRD.PrepareAmendment(q.author, q.amendCmd(o.ObjectID, id, 0, v.OrderRevision, v.OrderHash, []string{"110", "100"}[round%2]))
		q.must(err)
		submitted, err := q.c.TRD.SubmitAmendment(q.author, trdapi.SubmitAmendment{IdempotencyKey: q.key(), OrderID: o.ObjectID, AmendmentID: id,
			ExpectedVersion: prepared.RowVersion})
		q.must(err)
		q.readyToApply(o.ObjectID, id)
		decide := trdapi.DecideAmendment{IdempotencyKey: q.key(), OrderID: o.ObjectID, AmendmentID: id, ExpectedVersion: submitted.RowVersion,
			AmendmentHash: submitted.AmendmentHash, Decision: trdapi.DecisionApprove, Reason: "客户书面确认"}
		apply := q.applyCmd(o.ObjectID, id, submitted.RowVersion+1)

		held, err := migrator.Begin(ctx)
		q.must(err)
		_, err = held.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, q.tenant)
		q.must(err)
		var locked int
		q.must(held.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM brant_trd.quote_root WHERE quote_id = $1 FOR UPDATE) r`, v.QuoteID).Scan(&locked))
		if locked != 1 {
			t.Fatalf("the quote root of %s is not locked", v.QuoteID)
		}
		holding(t, ctx, held)
		wait := func(n int, what string) {
			t.Helper()
			for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; {
				if time.Now().After(deadline) {
					_ = held.Rollback(ctx)
					t.Fatalf("round %d: %s does not wait for the order", round, what)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		var wg sync.WaitGroup
		var decideErr, applyErr error
		wg.Add(1)
		go func() { defer wg.Done(); _, decideErr = q.c.TRD.DecideAmendment(q.reviewer, decide) }()
		wait(1, "the approval")
		wg.Add(1)
		go func() { defer wg.Done(); _, applyErr = q.c.TRD.ApplyAmendment(q.author, apply) }()
		wait(2, "the application")
		q.must(held.Commit(ctx))
		wg.Wait()
		q.must(decideErr)
		var a trdapi.OrderAmendmentView
		for _, x := range q.getOrder(o.ObjectID).Amendments {
			if x.AmendmentID == id {
				a = x
			}
		}
		_, refused := kernel.AsRejection(applyErr)
		switch {
		case applyErr == nil:
			applied++
			if a.Status != trdapi.AmendmentApplied || !strings.HasPrefix(a.Number, "SCA-") {
				t.Fatalf("round %d: applied, and the amendment is %+v", round, a)
			}
		case !refused:
			t.Fatalf("round %d: the application answered an error that is no rejection: %v", round, applyErr)
		default:
			// It took the order before the approval did: refused as a pending amendment always was, and
			// no number taken. It is applied now, for the next round's revision.
			if a.Status != trdapi.AmendmentApproved || a.Number != "" {
				t.Fatalf("round %d: refused (%v), and the amendment is %+v", round, applyErr, a)
			}
			_, err = q.c.TRD.ApplyAmendment(q.author, q.applyCmd(o.ObjectID, id, submitted.RowVersion+1))
			q.must(err)
		}
	}
	if applied == 0 {
		t.Fatal("in no round did the application follow the approval it was sent with")
	}
	if n := q.issuedOfType(polapi.DocumentTypeOrderAmendment); n != 6 {
		t.Fatalf("6 amendments applied, %d numbers", n)
	}
}

// An actor who does not see the order is told it does not exist before anything is asked of POL in
// their name: no number is issued, so the list of issued numbers tells them nothing of an approved
// amendment they may not see. The same holds for an amendment the order does not have.
func TestNoNumberIsTakenForAnAmendmentTheActorDoesNotSee(t *testing.T) {
	q := newOrderWorld(t)
	o := q.activeOrder("hidden")
	prepared, err := q.c.TRD.PrepareAmendment(q.author, q.amendCmd(o.ObjectID, "amendment.1", 0, o.OrderRevision, o.OrderHash, "110"))
	q.must(err)
	approved := q.decidedAmendment(o.ObjectID, "amendment.1", prepared.RowVersion)
	q.readyToApply(o.ObjectID, "amendment.1")
	// Every permission, and the data scope of its own records only: the order is another's.
	stranger := q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: actorRef("human", "human.stranger"), Permissions: allPermissions,
		DataScope: "own"})
	_, err = q.c.TRD.ApplyAmendment(stranger, q.applyCmd(o.ObjectID, "amendment.1", approved.RowVersion))
	if code(err) != kernel.CodeNotFound || path(err) != "/args/order_id" || q.issuedOfType(polapi.DocumentTypeOrderAmendment) != 0 {
		t.Fatalf("an application by an actor who does not see the order: %v, %d amendment numbers", err, q.issuedOfType(polapi.DocumentTypeOrderAmendment))
	}
	if page, err := q.c.POL.ListIssuedNumbers(stranger, polapi.IssuedNumberQuery{DocumentType: polapi.DocumentTypeOrderAmendment}); err != nil || len(page.Numbers) != 0 {
		t.Fatalf("what the stranger reads of issued amendment numbers: %+v, %v", page, err)
	}
	if _, err = q.c.TRD.ApplyAmendment(q.author, q.applyCmd(o.ObjectID, "amendment.none", 1)); err == nil || q.issuedOfType(polapi.DocumentTypeOrderAmendment) != 0 {
		t.Fatalf("an amendment the order does not have: %v, %d amendment numbers", err, q.issuedOfType(polapi.DocumentTypeOrderAmendment))
	}
	// The one who sees it applies it.
	_, err = q.c.TRD.ApplyAmendment(q.author, q.applyCmd(o.ObjectID, "amendment.1", approved.RowVersion))
	q.must(err)
	if q.issuedOfType(polapi.DocumentTypeOrderAmendment) != 1 {
		t.Fatal("the application took no number")
	}
}

// order.check says what order.activate would answer for the order's number too (the reviewer's
// defect 3): an order that passes everything TRD judges is activatable only if POL would number
// it. The check asks the functions number.issue decides with, and the activation then answers
// what the check said — the code, at the order, with the reason: no rule in force, two rules from
// before the one-rule invariant, the rule exhausted. An order that has its number is activatable
// whatever happened to the rule. Nothing is issued by a check.
func TestTheOrderCheckSaysWhatTheNumberWouldAnswer(t *testing.T) {
	q := newOrderWorld(t)
	_, o := q.prepared("c1")
	decided := q.reviewed(o, "review.c1")
	check := func() trdapi.OrderCheck {
		t.Helper()
		c, err := q.c.TRD.CheckOrder(q.author, o.ObjectID, "review.c1")
		q.must(err)
		return c
	}
	activate := func() error {
		_, err := q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.c1"))
		return err
	}
	same := func(when, wantCode string) {
		t.Helper()
		c, err := check(), activate()
		if c.Activatable || c.Code != wantCode || c.Path != "/args/order_id" || c.Reason == "" || code(err) != c.Code || path(err) != c.Path || reason(err) != c.Reason {
			t.Fatalf("%s: the check says %s at %s (%s), activatable %v; the activation %v (%s)", when, c.Code, c.Path, c.Reason, c.Activatable, err, reason(err))
		}
		if v := q.getOrder(o.ObjectID); v.Status != trdapi.OrderDraft || v.OrderNumber != "" {
			t.Fatalf("%s: the order is %s with number %q", when, v.Status, v.OrderNumber)
		}
	}
	retire := func(id string, version int64) {
		t.Helper()
		_, err := q.c.POL.Retire(q.reviewer, polapi.Retire{IdempotencyKey: q.key(), Kind: polapi.KindNumberSequence, ConfigID: id, ExpectedVersion: version, Reason: "停用"})
		q.must(err)
	}
	if c := check(); !c.Activatable || c.Code != "" || c.Reason != "" {
		t.Fatalf("with the rule in force: %+v", c)
	}
	// No rule in force.
	retire(orderSeq.ConfigID, 2)
	same("no rule in force", polapi.CodeConfigNotActive)
	// Two rules from before the invariant.
	q.publishedBeforeTheRule("order.l1", `{"document_type":"order","prefix":"L1-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	q.publishedBeforeTheRule("order.l2", `{"document_type":"order","prefix":"L2-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	same("two rules in force", polapi.CodeBusinessKeyConflict)
	retire("order.l1", 2)
	retire("order.l2", 2)
	// A rule that has issued its last number: four digits, and the year's counter at 9999.
	q.configure(q.author, q.reviewer, polapi.KindNumberSequence, "order.short", 0, q.win.from, time.Time{},
		polapi.ConfigData{NumberSequence: ptr(templateSequence(polapi.DocumentTypeOrder, "SS-{yyyy}-{seq:4}", polapi.ResetAnnual, "Asia/Shanghai"))}, true)
	_, err := q.c.POL.IssueNumber(q.author, polapi.IssueNumber{IdempotencyKey: q.key(), DocumentType: polapi.DocumentTypeOrder, BusinessRef: "order.filler"})
	q.must(err)
	q.must(q.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 9999 WHERE document_type = 'order'`))
	same("the rule exhausted", polapi.CodeSequenceExhausted)
	if c := check(); c.Reason != "The numbering rule in force for 销售订单（销售合同） (document type order) has issued the last number of period "+
		shanghaiYear()+"; widen it or change its reset in 设置 › 单据编号: order.short revision 1" {
		t.Fatalf("the reason of an exhausted rule: %s", c.Reason)
	}
	if n := q.orderNumbers(); n != 1 {
		t.Fatalf("the checks and the refused activations took numbers: %d", n)
	}
	// The rule widened by a new revision of it: activatable, and activated.
	wide := templateSequence(polapi.DocumentTypeOrder, "SS-{yyyy}-{seq:5}", polapi.ResetAnnual, "Asia/Shanghai")
	saved, err := q.saveConfig(q.author, polapi.KindNumberSequence, "order.short", 2, q.win.from, time.Time{}, polapi.ConfigData{NumberSequence: &wide})
	q.must(err)
	_, err = q.publish(q.reviewer, polapi.KindNumberSequence, "order.short", saved.RowVersion, 2)
	q.must(err)
	if c := check(); !c.Activatable || c.Code != "" {
		t.Fatalf("after the rule was widened: %+v", c)
	}
	q.must(activate())
	if v := q.getOrder(o.ObjectID); v.OrderNumber != "SS-"+shanghaiYear()+"-10000" {
		t.Fatalf("the order activated: %q", v.OrderNumber)
	}
	// An order that has its number is activatable when its rule is gone: it keeps the number.
	_, held := q.prepared("c2")
	decided = q.reviewed(held, "review.c2")
	_, err = q.c.POL.IssueNumber(q.author, polapi.IssueNumber{IdempotencyKey: q.key(), DocumentType: polapi.DocumentTypeOrder, BusinessRef: held.ObjectID})
	q.must(err)
	retire("order.short", 4)
	if blank, err := q.c.POL.CheckNumberIssue(q.author, polapi.DocumentTypeOrder, "order.none"); err != nil || blank.Refusal == nil ||
		blank.Refusal.Code != polapi.CodeConfigNotActive || blank.Refusal.Path != "/args/document_type" {
		t.Fatalf("POL's check for a reference without a number, no rule in force: %+v, %v", blank, err)
	}
	c, err := q.c.TRD.CheckOrder(q.author, held.ObjectID, "review.c2")
	if err != nil || !c.Activatable {
		t.Fatalf("an order that has its number, no rule in force: %+v, %v", c, err)
	}
	_, err = q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd(held.ObjectID, decided.RowVersion, "review.c2"))
	q.must(err)
	if v := q.getOrder(held.ObjectID); v.OrderNumber != "SS-"+shanghaiYear()+"-10001" {
		t.Fatalf("the order that had its number: %q", v.OrderNumber)
	}
}

// A sales contract whose generation was in flight across the release that numbers orders: before
// it, the generation asked POL with the sequence alone, under a key derived from its own; POL
// issued, and TRD's transaction did not commit. Sent again with the same key after the release —
// when the request to POL also states the document type — it is not answered
// IDEMPOTENCY_PAYLOAD_CONFLICT for POL's stored action of the earlier shape: it asks POL under a
// key of its own and is given the number the order has.
func TestAContractGenerationInFlightAcrossTheReleaseIsSentAgain(t *testing.T) {
	d := newDocWorld(t, true)
	o := d.legalDraftOrder("quote.f1")
	generate := d.generateCmd(o.ObjectID, 1, o.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq)
	// What the earlier binary asked of POL for this command: number.issue of the sequence for the
	// order ID, under "trd." and 56 hexadecimal digits of the SHA-256 of the command's name and key.
	sum := sha256.Sum256([]byte(trdapi.CommandGenerateOrderDocument + "\n" + generate.IdempotencyKey))
	before, err := d.c.POL.IssueNumber(d.author, polapi.IssueNumber{IdempotencyKey: "trd." + hex.EncodeToString(sum[:])[:56], Sequence: d.scSeq,
		BusinessRef: o.ObjectID})
	d.must(err)
	sc, err := d.c.TRD.GenerateOrderDocument(d.author, generate)
	d.must(err)
	if v := d.getOrder(o.ObjectID); sc.Number != before.ObjectID || v.OrderNumber != before.ObjectID || d.orderNumbers() != 1 {
		t.Fatalf("the generation sent again: %q, the order %q, POL had issued %q (%d order numbers)", sc.Number, v.OrderNumber, before.ObjectID, d.orderNumbers())
	}
}
