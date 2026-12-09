//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The supplier RFQ's formal number (S7-12 batch 2; POL document type supplier_rfq): taken by the
// save of a request that has none, kept by every later save, its issue and its closing.

// numbersFor returns the numbers POL issued in company.A of documentType for businessRef, as its
// list of issued numbers states them (issuedFor).
func (w *world) numbersFor(ctx context.Context, documentType, businessRef string) []string {
	w.t.Helper()
	out := []string{}
	for _, n := range w.issuedFor(ctx, documentType, businessRef) {
		out = append(out, n.Number)
	}
	return out
}

// scanRow runs a query as the application role in company's scope and scans its row into dest.
func (w *world) scanRow(company, sql string, dest ...any) error {
	db, done := w.helperDB()
	defer done()
	return bento.ScopeTransactor{DB: db, Scope: w.scope(company)}.WithinTransaction(context.Background(), func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		return exec.QueryRow(ctx, sql).Scan(dest...)
	})
}

// issuedOf is how many numbers of documentType POL issued in company.A.
func (w *world) issuedOf(documentType string) (n int) {
	w.t.Helper()
	w.must(w.scanRow("company.A", `SELECT count(*) FROM brant_pol.issued_number WHERE document_type = '`+documentType+`'`, &n))
	return n
}

// numberedBy is what the catalogue of document types says takes a number of documentType today.
func (w *world) numberedBy(ctx context.Context, documentType string) []string {
	w.t.Helper()
	s, err := w.c.POL.DocumentTypeScheme(ctx)
	w.must(err)
	for _, d := range s.DocumentTypes {
		if d.Code == documentType {
			return d.NumberedBy
		}
	}
	w.t.Fatalf("no document type %s", documentType)
	return nil
}

// retireRule retires the number sequence id at its root version: the company has no rule in force
// for its document type from then on.
func (w *world) retireRule(reviewer context.Context, id string, version int64) {
	w.t.Helper()
	_, err := w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: polapi.KindNumberSequence, ConfigID: id, ExpectedVersion: version,
		Reason: "停用"})
	w.must(err)
}

func (s *supWorld) request() supapi.SupplierRfq {
	return supapi.SupplierRfq{Supplier: s.offer().Supplier, Rfq: s.offer().Rfq, RfqLineIDs: []string{"L1"}, Evidence: evidenceOf("line 1")}
}

func (s *supWorld) saveRequest(ctx context.Context, key, id string, expected int64) (supapi.Receipt, error) {
	return s.c.SUP.SaveSupplierRfq(ctx, supapi.SaveSupplierRfq{IdempotencyKey: key, SupplierRfqID: id, ExpectedVersion: expected, Data: s.request()})
}

func (s *supWorld) requestNumber(ctx context.Context, id string) string {
	s.t.Helper()
	v, err := s.c.SUP.GetSupplierRfq(ctx, id)
	s.must(err)
	return v.Number
}

// A supplier RFQ is numbered by its first save, from the company's rule in force for supplier RFQs
// (the fixture's RFQ-<year>-NNNNN), for its ID as business reference, and keeps the number through
// every later save, its issue and its closing: POL issues one. The read by ID and the list show it,
// the list finds it by it, the event that announces the issue carries it, and the catalogue says
// supplier_rfq.save_draft takes it, and supplier_rfq.record_issued (which numbers a draft from
// before as it is issued: TestSupplierRfqsFromBeforeSupplierRfqsWereNumbered). A save refused — by
// its references, by its expected version — takes none.
func TestASupplierRfqIsNumberedAtItsFirstSave(t *testing.T) {
	s := newSupWorld(t)
	year := shanghaiYear()
	first := "RFQ-" + year + "-00001"
	// Refused saves take no number: a supplier the caller does not see, and a request at a version
	// it is not at.
	bad := s.request()
	bad.Supplier = &supapi.PartyRef{PartyID: "nobody", RowVersion: 1}
	_, err := s.c.SUP.SaveSupplierRfq(s.author, supapi.SaveSupplierRfq{IdempotencyKey: s.key(), SupplierRfqID: "request.bad", Data: bad})
	if code(err) != kernel.CodeReferenceInvalid || s.issuedOf(polapi.DocumentTypeSupplierRfq) != 0 {
		t.Fatalf("a refused first save: %v, %d numbers", err, s.issuedOf(polapi.DocumentTypeSupplierRfq))
	}
	if _, err = s.saveRequest(s.author, s.key(), "request.1", 3); code(err) != kernel.CodeNotFound || s.issuedOf(polapi.DocumentTypeSupplierRfq) != 0 {
		t.Fatalf("a save of a request that does not exist: %v", err)
	}

	saved, err := s.saveRequest(s.author, s.key(), "request.1", 0)
	s.must(err)
	if n := s.requestNumber(s.author, "request.1"); n != first || saved.RowVersion != 1 {
		t.Fatalf("the first save: %q at %d", n, saved.RowVersion)
	}
	_, err = s.saveRequest(s.author, s.key(), "request.1", 1)
	s.must(err)
	_, err = s.c.SUP.RecordSupplierRfqIssued(s.author, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: "request.1",
		ExpectedVersion: 2, Reason: "已发出", Evidence: evidenceOf("发送记录")})
	s.must(err)
	_, err = s.c.SUP.CloseSupplierRfq(s.author, supapi.CloseSupplierRfq{IdempotencyKey: s.key(), SupplierRfqID: "request.1",
		ExpectedVersion: 3, Reason: "已收到报价", Evidence: evidenceOf("报价")})
	s.must(err)
	if n := s.requestNumber(s.author, "request.1"); n != first || s.issuedOf(polapi.DocumentTypeSupplierRfq) != 1 ||
		!slices.Equal(s.numbersFor(s.author, polapi.DocumentTypeSupplierRfq, "request.1"), []string{first}) {
		t.Fatalf("after two saves, the issue and the closing: %q, %d numbers", n, s.issuedOf(polapi.DocumentTypeSupplierRfq))
	}
	_, err = s.saveRequest(s.author, s.key(), "request.2", 0)
	s.must(err)
	second := "RFQ-" + year + "-00002"
	page, err := s.c.SUP.ListSupplierRfqs(s.author, supapi.SupplierRfqQuery{})
	s.must(err)
	numbers := map[string]string{}
	for _, r := range page.SupplierRfqs {
		numbers[r.SupplierRfqID] = r.Number
	}
	if numbers["request.1"] != first || numbers["request.2"] != second {
		t.Fatalf("the list: %v", numbers)
	}
	found, err := s.c.SUP.ListSupplierRfqs(s.author, supapi.SupplierRfqQuery{Number: second})
	s.must(err)
	if len(found.SupplierRfqs) != 1 || found.SupplierRfqs[0].SupplierRfqID != "request.2" {
		t.Fatalf("the list by number: %+v", found.SupplierRfqs)
	}
	if _, err = s.c.SUP.ListSupplierRfqs(s.author, supapi.SupplierRfqQuery{Number: "rfq 1"}); code(err) != kernel.CodeSchemaInvalid || path(err) != "/number" {
		t.Fatalf("a number that is no number: %v", err)
	}
	var issued map[string]any
	for _, e := range s.events("company.A", supapi.Source) {
		if e.Type == supapi.EventSupplierRfqIssued {
			issued = e.Payload
		}
	}
	if issued == nil || issued["number"] != first {
		t.Fatalf("supplier_rfq_issued.v1: %v", issued)
	}
	if by := s.numberedBy(s.author, polapi.DocumentTypeSupplierRfq); !slices.Equal(by, []string{supapi.CommandSaveSupplierRfq, supapi.CommandIssueSupplierRfq}) {
		t.Fatalf("the catalogue: %v", by)
	}
}

// Who asks is judged before POL is asked: a save of a request the caller does not see is NOT_FOUND
// and takes no number in their name, whatever the expected version says.
func TestNoSupplierRfqNumberIsTakenForARequestTheActorDoesNotSee(t *testing.T) {
	s := newSupWorld(t)
	_, err := s.saveRequest(s.author, s.key(), "request.1", 0)
	s.must(err)
	own := s.provision(bootstrap.Grant{Scope: s.scope("company.A"), Actor: actorRef("human", "stranger"), Permissions: allPermissions,
		DataScope: authorizationScope("own")})
	for _, expected := range []int64{0, 1} {
		if _, err = s.saveRequest(own, s.key(), "request.1", expected); code(err) != kernel.CodeNotFound {
			t.Fatalf("a save of another's request at %d: %v", expected, err)
		}
	}
	if s.issuedOf(polapi.DocumentTypeSupplierRfq) != 1 {
		t.Fatalf("%d supplier RFQ numbers", s.issuedOf(polapi.DocumentTypeSupplierRfq))
	}
}

// The same save after a transaction that did not commit: the preparation had POL issue the number,
// by the company's rule and under the key derived from the command's; SUP's transaction then fails
// (a storage failure, injected) and nothing of it is kept. Sent again with the same key, the save
// stores the request with the number POL issued the first time; nothing more is issued, and the
// next request takes the next number. Two first saves of one new request at once store one
// request with one number.
func TestASupplierRfqsNumberAcrossARollbackAndARace(t *testing.T) {
	s := newSupWorld(t)
	year := shanghaiYear()
	drop := failInsertIn(s.world, "brant_sup.action_result")
	_, err := s.saveRequest(s.author, "k.save.fails", "request.1", 0)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the save whose transaction fails: %v", err)
	}
	if _, err = s.c.SUP.GetSupplierRfq(s.author, "request.1"); code(err) != kernel.CodeNotFound || s.issuedOf(polapi.DocumentTypeSupplierRfq) != 1 {
		t.Fatalf("after the rollback: %v, %d numbers (one issued before the transaction)", err, s.issuedOf(polapi.DocumentTypeSupplierRfq))
	}
	drop()
	saved, err := s.saveRequest(s.author, "k.save.fails", "request.1", 0)
	s.must(err)
	_, err = s.saveRequest(s.author, s.key(), "request.2", 0)
	s.must(err)
	if saved.Replayed || s.requestNumber(s.author, "request.1") != "RFQ-"+year+"-00001" || s.requestNumber(s.author, "request.2") != "RFQ-"+year+"-00002" ||
		s.issuedOf(polapi.DocumentTypeSupplierRfq) != 2 {
		t.Fatalf("the retry: %q (replayed %v), the next %q, %d numbers", s.requestNumber(s.author, "request.1"), saved.Replayed,
			s.requestNumber(s.author, "request.2"), s.issuedOf(polapi.DocumentTypeSupplierRfq))
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); _, errs[i] = s.saveRequest(s.author, s.key(), "request.race", 0) }()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || code(errs[0])+code(errs[1]) != "OK"+kernel.CodeVersionConflict &&
		code(errs[0])+code(errs[1]) != kernel.CodeVersionConflict+"OK" {
		t.Fatalf("two first saves at once: %v, %v", errs[0], errs[1])
	}
	if n := s.requestNumber(s.author, "request.race"); n != "RFQ-"+year+"-00003" || s.issuedOf(polapi.DocumentTypeSupplierRfq) != 3 {
		t.Fatalf("the request saved at once twice: %q, %d numbers", n, s.issuedOf(polapi.DocumentTypeSupplierRfq))
	}
}

// failInsertIn makes every insert into table in w's tenant fail until the returned function drops
// the trigger: an injected storage failure inside a context's transaction.
func failInsertIn(w *world, table string) func() {
	return (&scenWorld{supWorld: &supWorld{world: w}}).failInsert(table)
}

// A draft saved before supplier RFQs were numbered takes its number at its next save; a request
// issued before keeps none — it is issued and closed as it was, and POL issues nothing for it.
func TestSupplierRfqsFromBeforeSupplierRfqsWereNumbered(t *testing.T) {
	s := newSupWorld(t)
	for _, id := range []string{"request.draft", "request.issued"} {
		_, err := s.saveRequest(s.author, s.key(), id, 0)
		s.must(err)
	}
	_, err := s.c.SUP.RecordSupplierRfqIssued(s.author, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: "request.issued",
		ExpectedVersion: 1, Reason: "已发出", Evidence: evidenceOf("发送记录")})
	s.must(err)
	// The two as a database from before has them: copies without a number, which POL never numbered.
	s.unnumberedCopy("request.draft", "request.old.draft")
	s.unnumberedCopy("request.issued", "request.old.issued")
	if s.requestNumber(s.author, "request.old.draft") != "" || s.requestNumber(s.author, "request.old.issued") != "" {
		t.Fatal("the copies have numbers")
	}
	_, err = s.c.SUP.RecordSupplierRfqIssued(s.author, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: "request.old.issued",
		ExpectedVersion: 2, Reason: "已发出", Evidence: evidenceOf("发送记录")})
	if code(err) != kernel.CodeInvalidState {
		t.Fatalf("issuing an issued request: %v", err)
	}
	_, err = s.c.SUP.CloseSupplierRfq(s.author, supapi.CloseSupplierRfq{IdempotencyKey: s.key(), SupplierRfqID: "request.old.issued",
		ExpectedVersion: 2, Reason: "已收到报价", Evidence: evidenceOf("报价")})
	s.must(err)
	if _, err = s.saveRequest(s.author, s.key(), "request.old.issued", 3); code(err) != kernel.CodeInvalidState {
		t.Fatalf("saving a closed request: %v", err)
	}
	_, err = s.saveRequest(s.author, s.key(), "request.old.draft", 1)
	s.must(err)
	if old, closed := s.requestNumber(s.author, "request.old.draft"), s.requestNumber(s.author, "request.old.issued"); old != "RFQ-"+shanghaiYear()+"-00003" ||
		closed != "" || len(s.numbersFor(s.author, polapi.DocumentTypeSupplierRfq, "request.old.issued")) != 0 {
		t.Fatalf("the draft from before %q, the request issued before %q", old, closed)
	}
	// A draft from before that is issued without being saved again takes its number as it is issued
	// (the lead's decision of 2026-12-09): every request issued after the release has one.
	s.unnumberedCopy("request.draft", "request.old.unsent")
	_, err = s.c.SUP.RecordSupplierRfqIssued(s.author, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: "request.old.unsent",
		ExpectedVersion: 1, Reason: "已发出", Evidence: evidenceOf("发送记录")})
	s.must(err)
	v, err := s.c.SUP.GetSupplierRfq(s.author, "request.old.unsent")
	s.must(err)
	var issued map[string]any
	for _, e := range s.events("company.A", supapi.Source) {
		if e.Type == supapi.EventSupplierRfqIssued && e.Payload["supplier_rfq_id"] == "request.old.unsent" {
			issued = e.Payload
		}
	}
	if v.Status != supapi.StatusIssued || v.Number != "RFQ-"+shanghaiYear()+"-00004" || issued == nil || issued["number"] != v.Number ||
		!slices.Equal(s.numbersFor(s.author, polapi.DocumentTypeSupplierRfq, "request.old.unsent"), []string{v.Number}) {
		t.Fatalf("an unsent draft from before issued: %+v, event %v", v, issued)
	}
}

// A save and an issue of one draft from before, sent at once (the review round's race): the draft is
// held while both wait for it, so both preparations read it without a number. The issue's preparation
// has POL issue the number, the save's is answered the same one for the same supplier RFQ ID. Whichever
// takes the draft first, the number POL issued for the ID ends on the request — issued with it, or
// saved with it and then refused the stale issue —, and POL holds that one number for it.
func TestASaveAndAnIssueOfAnOldDraftAtOnceEndWithItsNumber(t *testing.T) {
	s := newSupWorld(t)
	_, err := s.saveRequest(s.author, s.key(), "request.draft", 0)
	s.must(err)
	ctx := context.Background()
	migrator := pgtest.MigratorPool(t)
	for round, first := range []string{"issue", "save"} {
		id := "request.old." + first
		s.unnumberedCopy("request.draft", id)
		held, err := migrator.Begin(ctx)
		s.must(err)
		_, err = held.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, s.tenant)
		s.must(err)
		var locked int
		s.must(held.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM brant_sup.supplier_rfq WHERE supplier_rfq_id = $1 FOR UPDATE) r`, id).Scan(&locked))
		if locked != 1 {
			t.Fatalf("%s is not locked", id)
		}
		holding(t, ctx, held)
		wait := func(n int, what string) {
			t.Helper()
			for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; {
				if time.Now().After(deadline) {
					_ = held.Rollback(ctx)
					t.Fatalf("round %d: %s does not wait for the draft", round, what)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		issue := func() error {
			_, err := s.c.SUP.RecordSupplierRfqIssued(s.author, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: id,
				ExpectedVersion: 1, Reason: "已发出", Evidence: evidenceOf("发送记录")})
			return err
		}
		save := func() error { _, err := s.saveRequest(s.author, s.key(), id, 1); return err }
		commands := []func() error{issue, save}
		if first == "save" {
			commands = []func() error{save, issue}
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, c := range commands {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = c() }()
			wait(i+1, "command "+first)
		}
		s.must(held.Commit(ctx))
		wg.Wait()
		v, err := s.c.SUP.GetSupplierRfq(s.author, id)
		s.must(err)
		numbers := s.numbersFor(s.author, polapi.DocumentTypeSupplierRfq, id)
		if errs[0] != nil || code(errs[1]) == "OK" || len(numbers) != 1 || v.Number != numbers[0] {
			t.Fatalf("round %s first: %v, %v; the request %+v; POL holds %v", first, errs[0], errs[1], v, numbers)
		}
		if _, refused := kernel.AsRejection(errs[1]); !refused {
			t.Fatalf("round %s first: the second command answered an error that is no rejection: %v", first, errs[1])
		}
		if want := map[string]string{"issue": supapi.StatusIssued, "save": supapi.StatusDraft}[first]; v.Status != want {
			t.Fatalf("round %s first: the request is %s", first, v.Status)
		}
	}
}

// Without the company's rule a supplier RFQ is neither saved nor, when it has no number, issued: no
// rule in force, two rules from before the one-rule invariant, the rule exhausted. Each refusal is
// POL's at /args/id with POL's reason; nothing is saved, issued or numbered.
func TestASupplierRfqWithoutARuleIsRefused(t *testing.T) {
	s := newSupWorld(t)
	_, err := s.saveRequest(s.author, s.key(), "request.draft", 0)
	s.must(err)
	s.unnumberedCopy("request.draft", "request.old")
	refused := func(when, wantCode, reasonPart string) {
		t.Helper()
		before := s.issuedOf(polapi.DocumentTypeSupplierRfq)
		_, err := s.saveRequest(s.author, s.key(), "request.new", 0)
		if code(err) != wantCode || path(err) != "/args/id" || !strings.Contains(reason(err), reasonPart) {
			t.Fatalf("%s: the save %v at %s (%s)", when, err, path(err), reason(err))
		}
		_, err = s.c.SUP.RecordSupplierRfqIssued(s.author, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: "request.old",
			ExpectedVersion: 1, Reason: "已发出", Evidence: evidenceOf("发送记录")})
		if code(err) != wantCode || path(err) != "/args/id" || !strings.Contains(reason(err), reasonPart) {
			t.Fatalf("%s: the issue %v at %s (%s)", when, err, path(err), reason(err))
		}
		if _, err = s.c.SUP.GetSupplierRfq(s.author, "request.new"); code(err) != kernel.CodeNotFound {
			t.Fatalf("%s: the refused save stored the request: %v", when, err)
		}
		if v, err := s.c.SUP.GetSupplierRfq(s.author, "request.old"); err != nil || v.Status != supapi.StatusDraft || v.Number != "" || v.RowVersion != 1 {
			t.Fatalf("%s: the refused issue left %+v, %v", when, v, err)
		}
		if after := s.issuedOf(polapi.DocumentTypeSupplierRfq); after != before {
			t.Fatalf("%s: %d numbers before, %d after", when, before, after)
		}
	}
	s.retireRule(s.reviewer, "supplier_rfq.seq", 2)
	refused("no rule in force", polapi.CodeConfigNotActive, "publish one in 设置 › 单据编号")
	s.publishedBeforeTheRule("rfq.l1", `{"document_type":"supplier_rfq","prefix":"SRA-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	s.publishedBeforeTheRule("rfq.l2", `{"document_type":"supplier_rfq","prefix":"SRB-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	refused("two rules in force", polapi.CodeBusinessKeyConflict, "retire all but one in 设置 › 单据编号")
	s.retireRule(s.reviewer, "rfq.l2", 2)
	_, err = s.c.POL.IssueNumber(s.author, polapi.IssueNumber{IdempotencyKey: s.key(), DocumentType: polapi.DocumentTypeSupplierRfq, BusinessRef: "filler"})
	s.must(err)
	s.must(s.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 99999 WHERE document_type = 'supplier_rfq'`))
	refused("the rule exhausted", polapi.CodeSequenceExhausted, "has issued the last number of period")
}

// unnumberedCopy stores a copy of supplier RFQ from under the ID to, without a number, the way a
// request saved before sup/000004 is stored: with the triggers lifted for the writing, as the
// migrator.
func (s *supWorld) unnumberedCopy(from, to string) {
	s.t.Helper()
	migrator := pgtest.MigratorPool(s.t)
	ctx := context.Background()
	tx, err := migrator.Begin(ctx)
	s.must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range []string{
		"SELECT set_config('app.tenant_id', '" + s.tenant + "', true), set_config('app.company_id', 'company.A', true)",
		"ALTER TABLE brant_sup.supplier_rfq DISABLE TRIGGER USER",
		`CREATE TEMP TABLE copy ON COMMIT DROP AS SELECT * FROM brant_sup.supplier_rfq WHERE tenant_id = '` + s.tenant + `' AND supplier_rfq_id = '` + from + `'`,
		"UPDATE copy SET supplier_rfq_id = '" + to + "', number = NULL",
		"INSERT INTO brant_sup.supplier_rfq SELECT * FROM copy",
		"ALTER TABLE brant_sup.supplier_rfq ENABLE TRIGGER USER",
	} {
		_, err = tx.Exec(ctx, sql)
		s.must(err)
	}
	s.must(tx.Commit(ctx))
}
