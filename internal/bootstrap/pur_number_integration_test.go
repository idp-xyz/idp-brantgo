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
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The purchase order change's and the supplier delivery note's formal numbers (S7-12 batch 2; POL
// document types purchase_order_change and supplier_delivery): a change takes its number as it is
// applied, a delivery as a claim of it is first verified. On the PUR world of S3 (order.1 through
// PUR's port to an in-memory TRD) with the fixture's rules in force (purchaseNumbers).

// approvedChange issues commitment id of a fresh 100 PCS draft and has change changeID of it, 110
// PCS, prepared by the author and approved by the reviewer: the change is approved at version 2.
func approvedChange(w *purWorld, c *purChange, draftID, id, changeID string) {
	w.t.Helper()
	d, err := w.prepare(w.author, draftID, "100", "offer.1")
	w.must(err)
	c.x.issued(id, d)
	c.approved(changeID, id, 1, changeLine("110", "offer.1", ""))
}

// A change is numbered as it is applied, from the company's rule in force for purchase order changes
// (POA-<year>-NNNNN), for its ID as business reference: not as a draft or approved, and not by an
// application refused (a version it is not at; an applier who does not see it). The change's read,
// the commitment's list of changes, the revision it made and the event that announces it show it;
// the purchase order's own number is the commitment's and stays what it is. A cancellation is not
// numbered. The catalogue says purchase.commitment.change.apply takes it.
func TestAnAppliedChangeTakesItsNumber(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	approvedChange(w, c, "purchase.a46", "commitment.1", "change.1")
	if v := c.view(w.author, "change.1"); v.Number != "" || v.Status != purapi.ChangeApproved {
		t.Fatalf("an approved change: %+v", v)
	}
	_, err := c.apply(w.author, "change.1", 1)
	w.want(err, kernel.CodeVersionConflict)
	stranger := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "stranger"), Permissions: allPermissions,
		DataScope: authorizationScope("own")})
	_, err = c.apply(stranger, "change.1", 2)
	w.want(err, kernel.CodeNotFound)
	if n := w.issuedOf(polapi.DocumentTypePurchaseOrderChange); n != 0 {
		t.Fatalf("refused applications took %d numbers", n)
	}
	_, err = c.apply(w.author, "change.1", 2)
	w.must(err)
	number := "POA-" + shanghaiYear() + "-00001"
	v := c.view(w.author, "change.1")
	cv := c.x.p.view(w.author, "commitment.1")
	list, err := w.pur.GetCommitmentChanges(w.author, "commitment.1")
	w.must(err)
	events := c.payloads(purapi.EventPurchaseCommitmentChanged)
	if v.Number != number || len(list) != 1 || list[0].Number != number || len(cv.Revisions) != 1 || cv.Revisions[0].ChangeNumber != number ||
		!strings.HasPrefix(cv.PONumber, "PO-") || len(events) != 1 || events[0]["change_number"] != number || events[0]["po_number"] != cv.PONumber {
		t.Fatalf("the applied change %q, the list %+v, the revision %+v, the events %v", v.Number, list, cv.Revisions, events)
	}
	if got := w.numbersFor(w.author, polapi.DocumentTypePurchaseOrderChange, "change.1"); !slices.Equal(got, []string{number}) {
		t.Fatalf("POL's record: %v", got)
	}
	if by := w.numberedBy(w.author, polapi.DocumentTypePurchaseOrderChange); !slices.Equal(by, []string{purapi.CommandApplyCommitmentChange}) {
		t.Fatalf("the catalogue: %v", by)
	}
	_, err = c.cancel(w.author, "commitment.1", cv.RowVersion)
	w.must(err)
	cv = c.x.p.view(w.author, "commitment.1")
	if w.issuedOf(polapi.DocumentTypePurchaseOrderChange) != 1 || len(cv.Revisions) != 2 || cv.Revisions[1].Kind != purapi.RevisionCancel ||
		cv.Revisions[1].ChangeNumber != "" || cv.Revisions[0].ChangeNumber != number {
		t.Fatalf("the cancellation: %+v", cv.Revisions)
	}
}

// The same application after a transaction that did not commit: the preparation had POL issue the
// number under the key derived from the command's; PUR's transaction then fails (a storage failure,
// injected), and the change stays approved without a number. Sent again with the same key, the change
// is applied with the number POL issued the first time, and nothing more is issued.
func TestTheSameApplicationAfterARollbackKeepsItsNumber(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	approvedChange(w, c, "purchase.a46", "commitment.1", "change.1")
	apply := c.applyCmd("change.1", 2)
	drop := w.failInsert("brant_pur.purchase_commitment_revision")
	_, err := w.pur.ApplyCommitmentChange(w.author, apply)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the application whose transaction fails: %v", err)
	}
	if v := c.view(w.author, "change.1"); v.Number != "" || v.Status != purapi.ChangeApproved || w.issuedOf(polapi.DocumentTypePurchaseOrderChange) != 1 {
		t.Fatalf("after the rollback: %+v, %d numbers", v, w.issuedOf(polapi.DocumentTypePurchaseOrderChange))
	}
	drop()
	r, err := w.pur.ApplyCommitmentChange(w.author, apply)
	w.must(err)
	if v := c.view(w.author, "change.1"); r.Replayed || v.Number != "POA-"+shanghaiYear()+"-00001" || v.Status != purapi.ChangeApplied ||
		w.issuedOf(polapi.DocumentTypePurchaseOrderChange) != 1 {
		t.Fatalf("the retry: %+v (replayed %v), %d numbers", v, r.Replayed, w.issuedOf(polapi.DocumentTypePurchaseOrderChange))
	}
}

// A decision and an application sent at once (the review round of S7-12 batch 1, item 1): the
// commitment root is held while the approval and then the application wait for it, so the
// application's preparation reads the change still a draft and takes no number. Whichever of the two
// takes the root first, the application ends applied with a number (it found the change approved and
// was prepared again) or is refused by a registered rejection because it got the root before the
// approval — never an internal error; over the rounds it is applied at least once, and every applied
// change has a number.
func TestAChangeApprovedAndAppliedAtOnce(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	ctx := context.Background()
	migrator := pgtest.MigratorPool(t)
	applied := 0
	for round := 1; round <= 4; round++ {
		suffix := string(rune('0' + round))
		d, err := w.prepare(w.author, "purchase.r"+suffix, "100", "offer.1")
		w.must(err)
		c.x.issued("commitment.r"+suffix, d)
		r, err := c.prepare(w.author, "change.r"+suffix, "commitment.r"+suffix, 1, changeLine("110", "offer.1", ""))
		w.must(err)
		decide := c.approveCmd("change.r"+suffix, 1, r.ChangeHash)
		apply := c.applyCmd("change.r"+suffix, 2)

		held, err := migrator.Begin(ctx)
		w.must(err)
		_, err = held.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
		w.must(err)
		var locked int
		w.must(held.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM brant_pur.purchase_commitment WHERE commitment_id = $1 FOR UPDATE) r`,
			"commitment.r"+suffix).Scan(&locked))
		if locked != 1 {
			t.Fatal("the commitment root is not locked")
		}
		holding(t, ctx, held)
		wait := func(n int, what string) {
			t.Helper()
			for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; {
				if time.Now().After(deadline) {
					_ = held.Rollback(ctx)
					t.Fatalf("round %d: %s does not wait for the commitment", round, what)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		var wg sync.WaitGroup
		var decideErr, applyErr error
		wg.Add(1)
		go func() { defer wg.Done(); _, decideErr = w.pur.DecideCommitmentChange(w.reviewer, decide) }()
		wait(1, "the approval")
		wg.Add(1)
		go func() { defer wg.Done(); _, applyErr = w.pur.ApplyCommitmentChange(w.author, apply) }()
		wait(2, "the application")
		w.must(held.Commit(ctx))
		wg.Wait()
		w.must(decideErr)
		v := c.view(w.author, "change.r"+suffix)
		_, refused := kernel.AsRejection(applyErr)
		switch {
		case applyErr == nil:
			applied++
			if v.Status != purapi.ChangeApplied || !strings.HasPrefix(v.Number, "POA-") {
				t.Fatalf("round %d: applied, and the change is %+v", round, v)
			}
		case !refused:
			t.Fatalf("round %d: the application answered an error that is no rejection: %v", round, applyErr)
		default:
			if v.Status != purapi.ChangeApproved || v.Number != "" {
				t.Fatalf("round %d: refused (%v), and the change is %+v", round, applyErr, v)
			}
			_, err = w.pur.ApplyCommitmentChange(w.author, c.applyCmd("change.r"+suffix, 2))
			w.must(err)
		}
		// The order line's room for the next round: the commitment is cancelled, nothing was delivered.
		_, err = c.cancel(w.author, "commitment.r"+suffix, c.x.p.view(w.author, "commitment.r"+suffix).RowVersion)
		w.must(err)
	}
	if applied == 0 {
		t.Fatal("in no round did the application follow the approval it was sent with")
	}
	if n := w.issuedOf(polapi.DocumentTypePurchaseOrderChange); n != 4 {
		t.Fatalf("4 changes applied, %d numbers", n)
	}
}

// A delivery is numbered as a claim of it is first verified, from the company's rule in force for
// supplier delivery notes (SDN-<year>-NNNNN), for its ID as business reference: not as a claim, not
// by a rejection, not by a verification refused (the recorder verifying, a version it is not at).
// A correction verified later keeps the number and asks POL nothing. The read, the commitment's
// deliveries and the event show it; the supplier's own reference stays on each claim as the supplier
// wrote it. The catalogue says supplier_delivery.verify takes it.
func TestAVerifiedDeliveryTakesItsNumber(t *testing.T) {
	w := newPurWorld(t)
	x := newPurDeliver(w.scenWorld, func() *pur.Module { return w.pur })
	d, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	x.issued("commitment.1", d)
	_, err = x.record(w.author, "delivery.1", "commitment.1", "120")
	w.must(err)
	_, err = x.reject(w.reviewer, "delivery.1", 1)
	w.must(err)
	_, err = x.correct(w.author, "delivery.1", "commitment.1", "100", 2)
	w.must(err)
	_, err = x.verify(w.author, "delivery.1", 3, "100")
	w.want(err, purapi.CodeIndependentReviewRequired)
	_, err = x.verify(w.reviewer, "delivery.1", 2, "100")
	w.want(err, kernel.CodeVersionConflict)
	if v := x.view(w.author, "delivery.1"); v.Number != "" || w.issuedOf(polapi.DocumentTypeSupplierDelivery) != 0 {
		t.Fatalf("before a verification: %q, %d numbers", v.Number, w.issuedOf(polapi.DocumentTypeSupplierDelivery))
	}
	_, err = x.verify(w.reviewer, "delivery.1", 3, "100")
	w.must(err)
	number := "SDN-" + shanghaiYear() + "-00001"
	_, err = x.correct(w.author, "delivery.1", "commitment.1", "90", 4)
	w.must(err)
	_, err = x.verify(w.reviewer, "delivery.1", 5, "90")
	w.must(err)
	v := x.view(w.author, "delivery.1")
	all, err := w.pur.GetCommitmentDeliveries(w.author, "commitment.1")
	w.must(err)
	events := x.verifiedEvents()
	if v.Number != number || v.VerifiedVersion != 3 || len(all.Deliveries) != 1 || all.Deliveries[0].Number != number || len(events) != 2 ||
		events[0]["number"] != number || events[1]["number"] != number || w.issuedOf(polapi.DocumentTypeSupplierDelivery) != 1 {
		t.Fatalf("the verified delivery %+v, its events %v, %d numbers", v, events, w.issuedOf(polapi.DocumentTypeSupplierDelivery))
	}
	for _, version := range v.Versions {
		if version.SupplierReference != "DN-2026-17" {
			t.Fatalf("the supplier's reference of version %d: %q", version.Version, version.SupplierReference)
		}
	}
	if got := w.numbersFor(w.author, polapi.DocumentTypeSupplierDelivery, "delivery.1"); !slices.Equal(got, []string{number}) {
		t.Fatalf("POL's record: %v", got)
	}
	if by := w.numberedBy(w.author, polapi.DocumentTypeSupplierDelivery); !slices.Equal(by, []string{purapi.CommandVerifySupplierDelivery}) {
		t.Fatalf("the catalogue: %v", by)
	}
}

// The same verification after a transaction that did not commit keeps its number, and two
// verifications of one claim at once — by two verifiers — verify it once, with one number.
func TestADeliverysNumberAcrossARollbackAndARace(t *testing.T) {
	w := newPurWorld(t)
	x := newPurDeliver(w.scenWorld, func() *pur.Module { return w.pur })
	d, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	x.issued("commitment.1", d)
	for _, id := range []string{"delivery.1", "delivery.2"} {
		_, err = x.record(w.author, id, "commitment.1", "60")
		w.must(err)
	}
	verify := x.verifyCmd("delivery.1", 1, "60")
	drop := w.failInsert("brant_pur.action_result")
	_, err = w.pur.VerifySupplierDelivery(w.reviewer, verify)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the verification whose transaction fails: %v", err)
	}
	if v := x.view(w.author, "delivery.1"); v.Number != "" || v.VerifiedVersion != 0 || w.issuedOf(polapi.DocumentTypeSupplierDelivery) != 1 {
		t.Fatalf("after the rollback: %+v", v)
	}
	drop()
	r, err := w.pur.VerifySupplierDelivery(w.reviewer, verify)
	w.must(err)
	year := shanghaiYear()
	if v := x.view(w.author, "delivery.1"); r.Replayed || v.Number != "SDN-"+year+"-00001" || w.issuedOf(polapi.DocumentTypeSupplierDelivery) != 1 {
		t.Fatalf("the retry: %+v (replayed %v)", v, r.Replayed)
	}

	other := w.other("verifier.2", kernel.ActorHuman, allPermissions...)
	errs := raceTwo(func() error { _, err := x.verify(w.reviewer, "delivery.2", 1, "60"); return err },
		func() error { _, err := x.verify(other, "delivery.2", 1, "60"); return err })
	if !slices.Contains(errs, "OK") || (errs[0] != kernel.CodeVersionConflict && errs[1] != kernel.CodeVersionConflict) {
		t.Fatalf("two verifications at once: %v", errs)
	}
	if v := x.view(w.author, "delivery.2"); v.Number != "SDN-"+year+"-00002" || v.VerifiedVersion != 1 || w.issuedOf(polapi.DocumentTypeSupplierDelivery) != 2 {
		t.Fatalf("the delivery verified at once twice: %+v, %d numbers", v, w.issuedOf(polapi.DocumentTypeSupplierDelivery))
	}
}

// Without the company's rule the change is not applied and the delivery not verified: no rule in
// force, two rules from before the one-rule invariant, the rule exhausted. Each refusal is POL's, at
// the member that names the document, with POL's reason; nothing is applied or verified, and nothing
// is taken. With a rule again, both go through; a delivery that has its number is verified again
// whatever happened to the rule since.
func TestPurchasingWithoutARuleIsRefusedAndTakesNothing(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	x := c.x
	approvedChange(w, c, "purchase.a46", "commitment.1", "change.1")
	var err error
	for _, id := range []string{"delivery.n", "delivery.2"} {
		_, err = x.record(w.author, id, "commitment.1", "10")
		w.must(err)
	}
	// delivery.n has its number before the rule goes.
	_, err = x.verify(w.reviewer, "delivery.n", 1, "10")
	w.must(err)
	_, err = x.correct(w.author, "delivery.n", "commitment.1", "9", 2)
	w.must(err)
	refused := func(when, wantCode, reasonPart string) {
		t.Helper()
		_, err := c.apply(w.author, "change.1", 2)
		if code(err) != wantCode || path(err) != "/args/change_id" || !strings.Contains(reason(err), reasonPart) {
			t.Fatalf("%s: the application %v at %s (%s)", when, err, path(err), reason(err))
		}
		_, err = x.verify(w.reviewer, "delivery.2", 1, "10")
		if code(err) != wantCode || path(err) != "/args/delivery_id" || !strings.Contains(reason(err), reasonPart) {
			t.Fatalf("%s: the verification %v at %s (%s)", when, err, path(err), reason(err))
		}
		if v := c.view(w.author, "change.1"); v.Status != purapi.ChangeApproved || v.Number != "" {
			t.Fatalf("%s: the change %+v", when, v)
		}
		if v := x.view(w.author, "delivery.2"); v.VerifiedVersion != 0 || v.Number != "" {
			t.Fatalf("%s: the delivery %+v", when, v)
		}
	}
	w.retireRule(w.reviewer, "po_change.seq", 2)
	w.retireRule(w.reviewer, "delivery.seq", 2)
	refused("no rule in force", polapi.CodeConfigNotActive, "publish one in 设置 › 单据编号")
	if v, err := x.verify(w.reviewer, "delivery.n", 3, "9"); err != nil || x.view(w.author, "delivery.n").Number != "SDN-"+shanghaiYear()+"-00001" {
		t.Fatalf("a numbered delivery verified again without a rule: %+v, %v", v, err)
	}
	for _, s := range [][3]string{{"po_change.l1", "purchase_order_change", "PCA-"}, {"po_change.l2", "purchase_order_change", "PCB-"},
		{"delivery.l1", "supplier_delivery", "DLA-"}, {"delivery.l2", "supplier_delivery", "DLB-"}} {
		w.publishedBeforeTheRule(s[0], `{"document_type":"`+s[1]+`","prefix":"`+s[2]+`","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	}
	refused("two rules in force", polapi.CodeBusinessKeyConflict, "retire all but one in 设置 › 单据编号")
	for _, id := range []string{"po_change.l2", "delivery.l2"} {
		w.retireRule(w.reviewer, id, 2)
	}
	// The rules left have issued their last number: a filler takes the first, and the counters are set
	// at the capacity of five digits.
	for _, documentType := range []string{polapi.DocumentTypePurchaseOrderChange, polapi.DocumentTypeSupplierDelivery} {
		_, err = w.c.POL.IssueNumber(w.author, polapi.IssueNumber{IdempotencyKey: w.key(), DocumentType: documentType, BusinessRef: "filler"})
		w.must(err)
		w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 99999 WHERE document_type = '`+documentType+`'`))
	}
	refused("the rules exhausted", polapi.CodeSequenceExhausted, "has issued the last number of period")
	for _, id := range []string{"po_change.l1", "delivery.l1"} {
		w.retireRule(w.reviewer, id, 2)
	}
	w.publishedBeforeTheRule("po_change.new", `{"document_type":"purchase_order_change","prefix":"POB-","width":6,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	w.publishedBeforeTheRule("delivery.new", `{"document_type":"supplier_delivery","prefix":"SDB-","width":6,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	_, err = c.apply(w.author, "change.1", 2)
	w.must(err)
	_, err = x.verify(w.reviewer, "delivery.2", 1, "10")
	w.must(err)
	// A wider rule of each type continues the type's counter (POL: a counter is the type's and the period's).
	if a, b := c.view(w.author, "change.1").Number, x.view(w.author, "delivery.2").Number; a != "POB-"+shanghaiYear()+"-100000" ||
		b != "SDB-"+shanghaiYear()+"-100000" {
		t.Fatalf("with a rule again: the change %q, the delivery %q", a, b)
	}
	if w.issuedOf(polapi.DocumentTypePurchaseOrderChange) != 2 || w.issuedOf(polapi.DocumentTypeSupplierDelivery) != 3 {
		t.Fatalf("numbers: %d changes, %d deliveries (the fillers counted)", w.issuedOf(polapi.DocumentTypePurchaseOrderChange),
			w.issuedOf(polapi.DocumentTypeSupplierDelivery))
	}
}

// appTx runs statements in one transaction of the application role in company.A's scope.
func (w *world) appTx(statements ...string) error {
	db, done := w.helperDB()
	defer done()
	return bento.ScopeTransactor{DB: db, Scope: w.scope("company.A")}.WithinTransaction(context.Background(), func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		for _, s := range statements {
			if _, err = exec.Exec(ctx, s); err != nil {
				return err
			}
		}
		return nil
	})
}

// The verification the binary before pur/000008 writes — its statements of SaveDelivery at main
// 17ec313, run as the application role on a claim the binary of today recorded — is refused at
// commit: a claim is verified only of a delivery that has its number. The same statements with the
// root's number commit. (The old binary does not run on the schema after the file.)
func TestTheEarlierBinarysVerificationIsRefusedAtCommit(t *testing.T) {
	w := newPurWorld(t)
	x := newPurDeliver(w.scenWorld, func() *pur.Module { return w.pur })
	d, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	x.issued("commitment.1", d)
	for _, id := range []string{"delivery.1", "delivery.2"} {
		_, err = x.record(w.author, id, "commitment.1", "60")
		w.must(err)
	}
	verification := func(id, number string) []string {
		root := `UPDATE brant_pur.supplier_delivery SET row_version = 2, latest_version = 1, verified_version = 1, updated_at = now()`
		if number != "" {
			root += `, number = '` + number + `'`
		}
		where := ` WHERE tenant_id = '` + w.tenant + `' AND company_id = 'company.A' AND delivery_id = '` + id + `'`
		return []string{root + where + ` AND row_version = 1`,
			`UPDATE brant_pur.supplier_delivery_line SET verified_quantity = 60::numeric` + where + ` AND version = 1 AND order_line_id = 'L1'
				AND verified_quantity IS NULL`,
			`UPDATE brant_pur.supplier_delivery_version SET status = 'verified', decided_by_kind = 'human', decided_by_id = 'reviewer',
				decide_epoch = 1, decided_at = now(), decision = 'verify', decision_reason = NULL, decision_evidence = '[]'` + where +
				` AND version = 1 AND status = 'recorded'`}
	}
	if err = w.appTx(verification("delivery.1", "")...); err == nil || !strings.Contains(err.Error(), "is verified only with its number") {
		t.Fatalf("the earlier binary's verification: %v", err)
	}
	if v := x.view(w.author, "delivery.1"); v.VerifiedVersion != 0 || v.Number != "" {
		t.Fatalf("the refused verification left %+v", v)
	}
	w.must(w.appTx(verification("delivery.2", "SDN-TEST-00001")...))
	if v := x.view(w.author, "delivery.2"); v.VerifiedVersion != 1 || v.Number != "SDN-TEST-00001" {
		t.Fatalf("the verification with its number: %+v", v)
	}
}

// Over HTTP: the four commands name no rule — a request that sends a sequence_ref is refused as any
// unknown member is —, the reads carry the numbers under the members the contract states (the read
// of a supplier RFQ answers what its 200 schema says, number included), the list of supplier RFQs
// finds one by its number, and a company without the rule is answered 422 CONFIG_NOT_ACTIVE at the
// document's own member with POL's reason.
func TestThePurchasingNumbersOverHTTP(t *testing.T) {
	q := newOrderWorld(t)
	order := q.activeOrder("quote.1")
	w := q.scenWorld
	c := newPurChange(w, func() *pur.Module { return q.c.PUR })
	base, is := e2eListen(t, w.platform, false)
	ed := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "editor", "human")}
	rv := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "reviewer", "human")}
	p := newSchemaProbe(t, ed)
	const api = "/api/brant/v1"
	year := shanghaiYear()
	unknown := func(cl *client, bc, contract, command string, args map[string]any) {
		t.Helper()
		with := map[string]any{"sequence_ref": map[string]any{"kind": "number_sequence", "id": "any.seq", "revision": 1}}
		for k, v := range args {
			with[k] = v
		}
		if status, out := cl.try(bc, contract, command, with); status != 422 || out["code"] != kernel.CodeSchemaInvalid ||
			brcDig(out, "field_errors", 0, "path") != "/args/sequence_ref" {
			t.Fatalf("%s with a sequence_ref: %d %v", command, status, out)
		}
	}

	// A supplier RFQ.
	request := map[string]any{"supplier": map[string]any{"party_id": "supplier.1", "row_version": w.supplierVersion},
		"rfq": map[string]any{"rfq_id": "rfq.1", "row_version": w.rfqVersion}, "rfq_line_ids": []string{"L1"}}
	save := map[string]any{"id": "request.http", "expected_version": 0, "data": request}
	unknown(ed, "sup", supapi.Contract, supapi.CommandSaveSupplierRfq, save)
	ed.command("sup", supapi.Contract, supapi.CommandSaveSupplierRfq, save)
	if got := p.get(api+"/sup/supplier_rfqs/{id}", api+"/sup/supplier_rfqs/request.http"); got["number"] != "RFQ-"+year+"-00001" {
		t.Fatalf("the supplier RFQ over HTTP: %v", got)
	}
	if _, out := ed.do("GET", api+"/sup/supplier_rfqs?number=RFQ-"+year+"-00001", nil); len(brcList(out["supplier_rfqs"])) != 1 ||
		brcDig(out, "supplier_rfqs", 0, "supplier_rfq_id") != "request.http" || brcDig(out, "supplier_rfqs", 0, "number") != "RFQ-"+year+"-00001" {
		t.Fatalf("the list of supplier RFQs by number: %v", out)
	}

	// A change of a commitment of TRD's order.
	d, err := q.c.PUR.PrepareDraft(q.author, purapi.PrepareDraft{IdempotencyKey: q.key(), DraftID: "purchase.http", OrderID: order.ObjectID,
		Lines: []purapi.DraftLine{purLine("100", purSource("offer.1"))}, SelectionReason: purReason})
	w.must(err)
	c.x.issued("commitment.1", d)
	c.approved("change.1", "commitment.1", 1, changeLine("110", "offer.1", ""))
	apply := map[string]any{"change_id": "change.1", "expected_version": 2}
	unknown(ed, "pur", purapi.Contract, purapi.CommandApplyCommitmentChange, apply)
	ed.command("pur", purapi.Contract, purapi.CommandApplyCommitmentChange, apply)
	if _, out := ed.do("GET", api+"/pur/purchase_commitment_changes/change.1", nil); out["number"] != "POA-"+year+"-00001" {
		t.Fatalf("the change over HTTP: %v", out)
	}
	if _, out := ed.do("GET", api+"/pur/purchase_commitments/commitment.1", nil); brcDig(out, "revisions", 0, "change_number") != "POA-"+year+"-00001" {
		t.Fatalf("the commitment's revision over HTTP: %v", out["revisions"])
	}

	// A delivery.
	_, err = c.x.record(w.author, "delivery.1", "commitment.1", "60")
	w.must(err)
	verify := map[string]any{"delivery_id": "delivery.1", "expected_version": 1, "decision": "verify",
		"lines": []any{map[string]any{"order_line_id": "L1", "verified_quantity": "60"}}}
	unknown(rv, "pur", purapi.Contract, purapi.CommandVerifySupplierDelivery, verify)
	rv.command("pur", purapi.Contract, purapi.CommandVerifySupplierDelivery, verify)
	if _, out := ed.do("GET", api+"/pur/supplier_deliveries/delivery.1", nil); out["number"] != "SDN-"+year+"-00001" ||
		brcDig(out, "versions", 0, "supplier_reference") != "DN-2026-17" {
		t.Fatalf("the delivery over HTTP: %v", out)
	}

	// A subcontract order names no rule either.
	unknown(ed, "mfg", mfgapi.Contract, mfgapi.CommandIssue, map[string]any{"subcontract_id": "sc.1", "plan_id": "plan.1", "operation_id": "op.1",
		"quantity": "1", "unit_id": "PCS", "unit_revision": 1, "currency": "USD", "minor_units": 2, "processing_fee_minor": "0",
		"order_id": "order.1", "order_line_id": "L1"})

	// Without the rule.
	w.retireRule(w.reviewer, "supplier_rfq.seq", 2)
	status, out := ed.try("sup", supapi.Contract, supapi.CommandSaveSupplierRfq, map[string]any{"id": "request.none", "expected_version": 0, "data": request})
	if status != 422 || out["code"] != polapi.CodeConfigNotActive || brcDig(out, "field_errors", 0, "path") != "/args/id" ||
		!strings.Contains(brcDig(out, "field_errors", 0, "reason").(string), "publish one in 设置 › 单据编号") {
		t.Fatalf("a save without the rule over HTTP: %d %v", status, out)
	}
}

// holdRow locks the row of table that where names in company.A FOR UPDATE, in a transaction of the
// migrator, as a command of the row's context in flight holds it: a guard function that locks it FOR
// SHARE waits for it. release commits.
func holdRow(t *testing.T, w *world, table, where string) (release func()) {
	t.Helper()
	ctx := context.Background()
	held, err := pgtest.MigratorPool(t).Begin(ctx)
	w.must(err)
	_, err = held.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, w.tenant)
	w.must(err)
	var locked int
	w.must(held.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM `+table+` WHERE `+where+` FOR UPDATE) r`).Scan(&locked))
	if locked != 1 {
		t.Fatalf("%s %s is not locked", table, where)
	}
	holding(t, ctx, held)
	var once sync.Once
	release = func() { once.Do(func() { w.must(held.Commit(ctx)) }) }
	t.Cleanup(release)
	return release
}

// numberedWhileHeld runs apply while release's row is held and requires that the command's
// preparation took documentType's number before the command waits — in its transaction, at the
// guard of the row's context — for the row: the preparation locks nothing of another context (the
// review round of S7-12 batch 2). Then the row is released, and the command's answer is returned.
func numberedWhileHeld(t *testing.T, w *world, documentType string, release func(), apply func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- apply() }()
	for deadline := time.Now().Add(20 * time.Second); w.issuedOf(documentType) < 1 || waiters(t) < 1; {
		select {
		case err := <-done:
			release()
			t.Fatalf("the command finished while the row was held: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			numbers, waiting := w.issuedOf(documentType), waiters(t)
			release()
			t.Fatalf("while the row is held: %d numbers of %s, %d sessions waiting; the preparation waited for the other context",
				numbers, documentType, waiting)
		}
		time.Sleep(10 * time.Millisecond)
	}
	release()
	return <-done
}

// The application of a change asks for its number in a preparation that runs none of the upstream
// guards: with CAT's SKU held by another transaction, the number is issued and the application then
// waits in its own transaction, at SkuGuard v1, after its own roots — the lock order of AGENTS.md.
func TestTheChangesNumberIsTakenWithoutLockingUpstream(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	approvedChange(w, c, "purchase.a46", "commitment.1", "change.1")
	w.must(numberedWhileHeld(t, w.world, polapi.DocumentTypePurchaseOrderChange, holdRow(t, w.world, "brant_cat.sku", "sku_id = 'sku.1'"),
		func() error { _, err := c.apply(w.author, "change.1", 2); return err }))
	if v := c.view(w.author, "change.1"); v.Status != purapi.ChangeApplied || v.Number != "POA-"+shanghaiYear()+"-00001" {
		t.Fatalf("the change: %+v", v)
	}
}

// The same for the application of an amendment (S7-12 batch 1, given the same treatment): its
// preparation judges the order as read — who sees it, the amendment approved at the expected version,
// the order active and the amendment not stale — and runs no guard of CAT, POL, PTY or STL. The
// amendment adopts another sales tax application, which the application re-checks with POL's
// ConfigGuard v1; that revision's row is held.
func TestTheAmendmentsNumberIsTakenWithoutLockingUpstream(t *testing.T) {
	q := newOrderWorld(t)
	o := q.activeOrder("p1")
	sale2 := q.configure(q.author, q.reviewer, polapi.KindTaxApplication, "tax.sale2", 0, q.win.from, time.Time{}, polapi.ConfigData{
		TaxApplication: &polapi.TaxApplication{Name: "sale 2", Side: polapi.TaxSideSales, SubjectKind: polapi.SubjectSKU, SubjectID: "sku.1",
			TaxProfile: q.tax, Jurisdiction: "CN", BasisNote: "synthetic"}}, true)
	cmd := q.amendCmd(o.ObjectID, "amendment.1", 0, o.OrderRevision, o.OrderHash, "110")
	cmd.Lines[0].TaxApplicationRef = tref(sale2)
	p, err := q.c.TRD.PrepareAmendment(q.author, cmd)
	q.must(err)
	decided := q.decidedAmendment(o.ObjectID, "amendment.1", p.RowVersion)
	q.readyToApply(o.ObjectID, "amendment.1")
	held := holdRow(t, q.world, "brant_pol.config_revision", "kind = 'tax_application' AND config_id = 'tax.sale2' AND revision = 1")
	q.must(numberedWhileHeld(t, q.world, polapi.DocumentTypeOrderAmendment, held, func() error {
		_, err := q.c.TRD.ApplyAmendment(q.author, q.applyCmd(o.ObjectID, "amendment.1", decided.RowVersion))
		return err
	}))
	if v := q.getOrder(o.ObjectID); v.OrderRevision != 2 || v.Amendments[0].Number != "SCA-"+shanghaiYear()+"-00001" {
		t.Fatalf("the amended order: %+v", v.Amendments)
	}
}

// The same for the activation of an order (S7-12 batch 1, given the same treatment in the second
// review round of batch 2): its preparation judges TRD's own rows — who sees the order, a draft at
// the expected version, its source, the formalization approval and the order review — and asks for
// the number; the upstream guards run in the transaction only, after the quote root and the order.
// With CAT's SKU held by another transaction the number is issued, and the activation waits at
// SkuGuard v1. The order was never put to trade compliance, so CNX's TradeComplianceGuard v1, the
// next guard, refuses it once the SKU is released. That refusal comes after POL issued: the order
// stays a draft at its row version without a number of its own, and POL holds the number for the
// order ID. Cleared, the order's next activation — another command — takes that number: nothing
// is issued twice, and the next order takes the next number.
func TestAnActivationAnUpstreamGuardRefusesKeepsItsNumber(t *testing.T) {
	q := newOrderWorld(t)
	_, o := q.prepared("u1")
	decided := q.approvedReview(o, "review.u1") // not readied for CNX's and STL's guards
	err := numberedWhileHeld(t, q.world, polapi.DocumentTypeOrder, holdRow(t, q.world, "brant_cat.sku", "sku_id = 'sku.1'"), func() error {
		_, err := q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.u1"))
		return err
	})
	if code(err) != cnxapi.CodeTradeComplianceNotClear || path(err) != "/args/order_id" {
		t.Fatalf("the activation of an order not cleared: %v", err)
	}
	issued := q.issuedFor(q.author, polapi.DocumentTypeOrder, o.ObjectID)
	if v := q.getOrder(o.ObjectID); v.Status != trdapi.OrderDraft || v.OrderNumber != "" || v.RowVersion != decided.RowVersion ||
		len(v.Commits) != 0 || len(issued) != 1 || issued[0].Number != orderNumber(1) {
		t.Fatalf("after the refusal: the order %q (%s, version %d, %d commits), POL %+v", v.OrderNumber, v.Status, v.RowVersion,
			len(v.Commits), issued)
	}
	q.readyToActivate(o.ObjectID)
	_, err = q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.u1"))
	q.must(err)
	next := q.activeOrder("u2")
	if a, b := q.getOrder(o.ObjectID), q.getOrder(next.ObjectID); a.Status != trdapi.OrderActive || a.OrderNumber != orderNumber(1) ||
		b.OrderNumber != orderNumber(2) || q.orderNumbers() != 2 {
		t.Fatalf("activated: %q (%s) and the next order %q; %d order numbers", a.OrderNumber, a.Status, b.OrderNumber, q.orderNumbers())
	}
}
