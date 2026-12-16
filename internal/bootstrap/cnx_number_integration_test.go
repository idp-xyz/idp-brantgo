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
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Our formal number of an export declaration (S7-12 batch 3; POL document type export_declaration;
// Context Map R50): declaration_case.confirm has POL issue it in its preparation, before CNX's
// transaction, and the case moves from draft to confirmed with it. Customs' own declaration number
// (declaration_number, from a receipt) is another member and stays what it is.

// lotDraft prepares lot "lot.<id>" of a confirmed shipment "shipment.<id>" of 30 of the order's line
// L1 on commitment "commitment.<id>", and its declaration as a draft; it returns the draft.
func (w *declWorld) lotDraft(id string) cnxapi.DeclarationReceipt {
	w.t.Helper()
	w.shipment("shipment."+id, "30", "commitment."+id)
	w.granted("shipment." + id)
	_, err := w.confirm(w.merch, "shipment."+id, 1)
	w.must(err)
	_, err = w.registerLot(w.merch, "lot."+id, "shipment."+id, lotLine("E1", "S1", "30"))
	w.must(err)
	p, err := w.cnx.PrepareDeclaration(w.d.doc, cnxapi.PrepareDeclaration{IdempotencyKey: w.key(), ExportLotID: "lot." + id,
		CodeTableVersion: codeTable, Items: items("E1")})
	w.must(err)
	return p
}

func (w *declWorld) confirmCase(ctx context.Context, p cnxapi.DeclarationReceipt) (cnxapi.DeclarationReceipt, error) {
	return w.cnx.ConfirmDeclaration(ctx, cnxapi.ConfirmDeclaration{IdempotencyKey: w.key(), DeclarationID: p.DeclarationID,
		ExpectedVersion: p.RowVersion, Version: p.Version})
}

func (w *declWorld) declaration(id string) cnxapi.DeclarationView {
	w.t.Helper()
	v, err := w.cnx.GetDeclaration(w.d.doc, id)
	w.must(err)
	return v
}

// A declaration case is confirmed with our number, from the company's rule in force for export
// declarations (the fixture's DEC-<year>-NNNNN), for its ID as business reference, and keeps it through
// its submission and its receipts; customs' declaration number arrives beside it with the receipt
// and leaves it as it is. The read by ID, the list and the receipt's event show it; the catalogue
// says declaration_case.confirm takes it. A draft has none; a confirmation refused — at another row
// version, of another version, of a case confirmed already — takes no number, and the same command
// again is answered from its result.
func TestADeclarationIsConfirmedWithItsNumber(t *testing.T) {
	w := newDeclWorld(t)
	p := w.lotDraft("1")
	if v := w.declaration(p.DeclarationID); v.Number != "" || v.Status != cnxapi.DeclarationDraft {
		t.Fatalf("the draft: %q %s", v.Number, v.Status)
	}
	stale := p
	stale.RowVersion++
	_, err := w.confirmCase(w.d.doc, stale)
	w.want(err, kernel.CodeVersionConflict)
	other := p
	other.Version++
	_, err = w.confirmCase(w.d.doc, other)
	w.want(err, "REFERENCE_STALE")
	if n := w.issuedOf(polapi.DocumentTypeExportDeclaration); n != 0 {
		t.Fatalf("refused confirmations took %d numbers", n)
	}
	cmd := cnxapi.ConfirmDeclaration{IdempotencyKey: w.key(), DeclarationID: p.DeclarationID, ExpectedVersion: p.RowVersion, Version: p.Version}
	c, err := w.cnx.ConfirmDeclaration(w.d.doc, cmd)
	w.must(err)
	again, err := w.cnx.ConfirmDeclaration(w.d.doc, cmd)
	w.must(err)
	_, err = w.confirmCase(w.cx.doc2, p)
	w.want(err, kernel.CodeVersionConflict)
	_, err = w.confirmCase(w.cx.doc2, c)
	w.want(err, kernel.CodeInvalidState)
	if c.Replayed || !again.Replayed || w.declaration(p.DeclarationID).Number != numberOf("DEC-", 1) ||
		w.issuedOf(polapi.DocumentTypeExportDeclaration) != 1 {
		t.Fatalf("the confirmation: %+v %+v, %q, %d numbers", c, again, w.declaration(p.DeclarationID).Number,
			w.issuedOf(polapi.DocumentTypeExportDeclaration))
	}
	s, err := w.cnx.RecordSubmission(w.d.doc, cnxapi.RecordSubmission{IdempotencyKey: w.key(), DeclarationID: c.DeclarationID,
		ExpectedVersion: c.RowVersion, OperationReference: "op.lot.1", Submitter: cnxapi.Submitter{Kind: cnxapi.SubmitterOwnClerk, Name: "合成报关员（测试）"},
		SubmittedAt: kernel.FormatTimestamp(time.Now().Add(-time.Minute)), EvidenceIDs: []string{w.d.evidence}})
	w.must(err)
	_, err = w.cnx.RecordReceipt(w.d.doc, w.d.receipt(s, cnxapi.DeclarationAccepted, 1))
	w.must(err)
	v := w.declaration(p.DeclarationID)
	if v.Number != numberOf("DEC-", 1) || v.DeclarationNumber != "SYN-DECL-lot.1" || v.Status != cnxapi.DeclarationAccepted {
		t.Fatalf("after the receipt: ours %q, customs' %q, %s", v.Number, v.DeclarationNumber, v.Status)
	}
	page, err := w.cnx.ListDeclarations(w.d.doc, cnxapi.DeclarationListQuery{})
	w.must(err)
	list := page.DeclarationCases
	if i := slices.IndexFunc(list, func(d cnxapi.DeclarationSummary) bool { return d.DeclarationID == p.DeclarationID }); i < 0 ||
		list[i].Number != numberOf("DEC-", 1) || list[i].DeclarationNumber != "SYN-DECL-lot.1" {
		t.Fatalf("the list: %+v", list)
	}
	e := w.eventOf(cnxapi.Source, cnxapi.EventDeclarationReceiptRecorded, "declaration_id", p.DeclarationID)
	if e == nil || e["number"] != numberOf("DEC-", 1) || e["declaration_number"] != "SYN-DECL-lot.1" {
		t.Fatalf("the event: %v", e)
	}
	if got := w.numbersFor(w.d.doc, polapi.DocumentTypeExportDeclaration, p.DeclarationID); !slices.Equal(got, []string{numberOf("DEC-", 1)}) {
		t.Fatalf("POL's record: %v", got)
	}
	if by := w.numberedBy(w.d.doc, polapi.DocumentTypeExportDeclaration); !slices.Equal(by, []string{cnxapi.CommandConfirmDeclaration}) {
		t.Fatalf("the catalogue: %v", by)
	}
}

// The same confirmation after a transaction that did not commit is confirmed with the number POL
// issued the first time (the real preparation: the derived key, no rule named); two confirmations of
// one draft at once, under two keys, confirm it once — the second is refused, the case being
// confirmed — with one number.
func TestADeclarationsNumberAcrossARollbackAndARace(t *testing.T) {
	w := newDeclWorld(t)
	p := w.lotDraft("1")
	cmd := cnxapi.ConfirmDeclaration{IdempotencyKey: w.key(), DeclarationID: p.DeclarationID, ExpectedVersion: p.RowVersion, Version: p.Version}
	drop := failInsertIn(w.world, "brant_cnx.action_result")
	_, err := w.cnx.ConfirmDeclaration(w.d.doc, cmd)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the confirmation whose transaction fails: %v", err)
	}
	if v := w.declaration(p.DeclarationID); v.Status != cnxapi.DeclarationDraft || v.Number != "" ||
		w.issuedOf(polapi.DocumentTypeExportDeclaration) != 1 {
		t.Fatalf("after the rollback: %s %q, %d numbers", v.Status, v.Number, w.issuedOf(polapi.DocumentTypeExportDeclaration))
	}
	drop()
	r, err := w.cnx.ConfirmDeclaration(w.d.doc, cmd)
	w.must(err)
	if r.Replayed || w.declaration(p.DeclarationID).Number != numberOf("DEC-", 1) || w.issuedOf(polapi.DocumentTypeExportDeclaration) != 1 {
		t.Fatalf("the retry: %q (replayed %v)", w.declaration(p.DeclarationID).Number, r.Replayed)
	}
	q := w.lotDraft("2")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, ctx := range []context.Context{w.d.doc, w.cx.doc2} {
		wg.Add(1)
		go func() { defer wg.Done(); _, errs[i] = w.confirmCase(ctx, q) }()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("two confirmations of one draft at once: %v, %v", errs[0], errs[1])
	}
	for _, err := range errs {
		if err != nil && code(err) != kernel.CodeVersionConflict && code(err) != kernel.CodeInvalidState {
			t.Fatalf("the second confirmation: %v", err)
		}
	}
	if w.declaration(q.DeclarationID).Number != numberOf("DEC-", 2) || w.issuedOf(polapi.DocumentTypeExportDeclaration) != 2 {
		t.Fatalf("the draft confirmed at once twice: %q, %d numbers", w.declaration(q.DeclarationID).Number,
			w.issuedOf(polapi.DocumentTypeExportDeclaration))
	}
}

// Without the company's rule, or by a confirmer without number.issue, a declaration is not confirmed:
// POL's refusal at /args/declaration_id, the case still a draft, nothing taken.
func TestADeclarationWithoutARuleIsRefused(t *testing.T) {
	w := newDeclWorld(t)
	p := w.lotDraft("1")
	refusedByTheRule(t, w.world, ruleRefusals{docType: polapi.DocumentTypeExportDeclaration, fixture: "export_declaration.seq",
		path: "/args/declaration_id", actor: w.d.doc,
		bare: withoutNumberIssue(w.world, "doc.bare", cnxapi.CommandConfirmDeclaration, cnxapi.PermissionRead, "cat.read"),
		run: func(ctx context.Context) error {
			_, err := w.confirmCase(ctx, p)
			return err
		},
		written: func() bool {
			v := w.declaration(p.DeclarationID)
			return v.Status != cnxapi.DeclarationDraft || v.Number != ""
		}})
}

// A case confirmed before export declarations were numbered has none and keeps none: it is
// submitted and its receipts are recorded as before, and their events name no number of ours.
func TestADeclarationFromBeforeDeclarationsWereNumbered(t *testing.T) {
	w := newDeclWorld(t)
	c, err := w.confirmCase(w.d.doc, w.lotDraft("1"))
	w.must(err)
	unnumbered(w.world, "brant_cnx.declaration_case", "declaration_id", c.DeclarationID)
	s, err := w.cnx.RecordSubmission(w.d.doc, cnxapi.RecordSubmission{IdempotencyKey: w.key(), DeclarationID: c.DeclarationID,
		ExpectedVersion: c.RowVersion, OperationReference: "op.lot.1", Submitter: cnxapi.Submitter{Kind: cnxapi.SubmitterOwnClerk, Name: "合成报关员（测试）"},
		SubmittedAt: kernel.FormatTimestamp(time.Now().Add(-time.Minute)), EvidenceIDs: []string{w.d.evidence}})
	w.must(err)
	_, err = w.cnx.RecordReceipt(w.d.doc, w.d.receipt(s, cnxapi.DeclarationAccepted, 1))
	w.must(err)
	if v := w.declaration(c.DeclarationID); v.Number != "" || v.Status != cnxapi.DeclarationAccepted || v.DeclarationNumber != "SYN-DECL-lot.1" {
		t.Fatalf("the case from before: %q %s %q", v.Number, v.Status, v.DeclarationNumber)
	}
	if e := w.eventOf(cnxapi.Source, cnxapi.EventDeclarationReceiptRecorded, "declaration_id", c.DeclarationID); e == nil || e["number"] != nil {
		t.Fatalf("the event: %v", e)
	}
}

// A draft revised and confirmed at the same moment: the confirmation, sent for the version the
// revision will produce, prepares while the case still is at the version before — so its judgement
// refuses and no number is taken — and its transaction, which waited for the case behind the
// revision, finds the version it names. It is then prepared again, takes its number and confirms; it
// is never an internal error. The order of the two commits is made certain: a session holds the case
// row both commands lock; the revision queues on it first, then the confirmation.
func TestADeclarationRevisedAndConfirmedAtOnce(t *testing.T) {
	w := newDeclWorld(t)
	p := w.lotDraft("1")
	release := holdRow(t, w.world, "brant_cnx.declaration_case", "declaration_id = '"+p.DeclarationID+"'")
	until := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				release()
				t.Fatalf("%d sessions waiting, want %d", waiters(t), n)
			}
		}
	}
	revised, confirmed := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := w.cnx.PrepareDeclaration(w.d.doc, cnxapi.PrepareDeclaration{IdempotencyKey: w.key(), DeclarationID: p.DeclarationID,
			ExportLotID: "lot.1", ExpectedVersion: p.RowVersion, CodeTableVersion: codeTable, Items: items("E1")})
		revised <- err
	}()
	until(1)
	go func() {
		_, err := w.cnx.ConfirmDeclaration(w.cx.doc2, cnxapi.ConfirmDeclaration{IdempotencyKey: w.key(), DeclarationID: p.DeclarationID,
			ExpectedVersion: p.RowVersion + 1, Version: p.Version + 1})
		confirmed <- err
	}()
	until(2)
	if n := w.issuedOf(polapi.DocumentTypeExportDeclaration); n != 0 {
		release()
		t.Fatalf("the confirmation prepared on the draft before the revision took %d numbers", n)
	}
	release()
	w.must(<-revised)
	w.must(<-confirmed)
	if v := w.declaration(p.DeclarationID); v.Status != cnxapi.DeclarationConfirmed || v.CurrentVersion != p.Version+1 ||
		v.Number != numberOf("DEC-", 1) || w.issuedOf(polapi.DocumentTypeExportDeclaration) != 1 {
		t.Fatalf("the case: %s version %d, %q", v.Status, v.CurrentVersion, v.Number)
	}
}

// Over HTTP: none of the seven commands of batch 3 takes a sequence_ref — it is refused as any
// unknown member (SCHEMA_INVALID at /args/sequence_ref); the shipment's and the declaration's reads
// show the numbers; a claim without the rule is refused 422 at /args/claim_id with POL's reason.
func TestTheFulfilmentNumbersOverHTTP(t *testing.T) {
	w := newDeclWorld(t)
	c, err := w.confirmCase(w.d.doc, w.lotDraft("1"))
	w.must(err)
	base, is := e2eListen(t, w.platform, false)
	merch := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "merch.1", "human")}
	doc := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "doc.1", "human"), n: 100}
	qc := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "qc.1", "human"), n: 200}
	w.assign("buyer.1", "purchaser")
	w.assign("admin.1", "administrator")
	buyer := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "buyer.1", "human"), n: 300}
	admin := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "admin.1", "human"), n: 400}
	const api = "/api/brant/v1"
	for _, x := range []struct {
		cl                    *client
		bc, contract, command string
		args                  map[string]any
	}{
		{qc, "qlt", qltapi.Contract, qltapi.CommandRecordInspection, map[string]any{"inspection_id": "insp.http"}},
		{merch, "ful", fulapi.Contract, fulapi.CommandPrepareShipment, map[string]any{"shipment_id": "shipment.http"}},
		{doc, "cnx", cnxapi.Contract, cnxapi.CommandConfirmDeclaration, map[string]any{"declaration_id": "dcl.http"}},
		{buyer, "stk", stkapi.Contract, stkapi.CommandReceive, map[string]any{"movement_id": "mv.http"}},
		{buyer, "stk", stkapi.Contract, stkapi.CommandIssue, map[string]any{"movement_id": "mv.http"}},
		{admin, "stk", stkapi.Contract, stkapi.CommandAdjust, map[string]any{"movement_id": "mv.http"}},
		{merch, "clm", clmapi.Contract, clmapi.CommandOpenClaim, map[string]any{"claim_id": "claim.http"}},
	} {
		x.args["sequence_ref"] = map[string]any{"kind": "number_sequence", "id": "any.seq", "revision": 1}
		if status, out := x.cl.try(x.bc, x.contract, x.command, x.args); status != 422 || out["code"] != kernel.CodeSchemaInvalid ||
			brcDig(out, "field_errors", 0, "path") != "/args/sequence_ref" {
			t.Fatalf("%s with a sequence_ref: %d %v", x.command, status, out)
		}
	}
	if _, out := merch.do("GET", api+"/ful/shipments/shipment.1", nil); out["number"] != numberOf("SH-", 1) {
		t.Fatalf("the shipment over HTTP: %v", out)
	}
	if _, out := merch.do("GET", api+"/ful/orders/"+w.order.ObjectID+"/fulfilment", nil); brcDig(out, "shipments", 0, "number") != numberOf("SH-", 1) {
		t.Fatalf("the order's fulfilment over HTTP: %v", out["shipments"])
	}
	if _, out := doc.do("GET", api+"/cnx/declaration_cases/"+c.DeclarationID, nil); out["number"] != numberOf("DEC-", 1) ||
		out["declaration_number"] != nil {
		t.Fatalf("the declaration over HTTP: %v", out)
	}
	if _, out := doc.do("GET", api+"/cnx/declaration_cases", nil); brcDig(out, "declaration_cases", 0, "number") != numberOf("DEC-", 1) {
		t.Fatalf("the declarations over HTTP: %v", out)
	}
	reviewer := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "rule.keeper"), Permissions: allPermissions,
		DataScope: "company", Team: "trade"})
	w.retireRule(reviewer, "claim.seq", 2)
	status, out := merch.try("clm", clmapi.Contract, clmapi.CommandOpenClaim, map[string]any{"claim_id": "claim.none", "order_id": w.order.ObjectID,
		"shipment_id": "shipment.1", "shipment_line_id": "S1", "reason": "客户投诉"})
	if status != 422 || out["code"] != polapi.CodeConfigNotActive || brcDig(out, "field_errors", 0, "path") != "/args/claim_id" ||
		!strings.Contains(brcDig(out, "field_errors", 0, "reason").(string), "publish one in 设置 › 单据编号") {
		t.Fatalf("a claim without the rule over HTTP: %d %v", status, out)
	}
}
