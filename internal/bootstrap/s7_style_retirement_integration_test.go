//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// A style can be retired (apparel plugin design 5.1, NB-08; CAT item.retire, CAT-INV-005) on
// PostgreSQL 16: it takes nothing new, its SKUs stand on generic documents again, and what was
// frozen on it is finished.

// retireCmd retires style id at its version.
func (w *world) retireCmd(id string, version int64) catapi.RetireItem {
	return catapi.RetireItem{IdempotencyKey: w.key(), ItemID: id, ExpectedVersion: version, Reason: "本季停产", EvidenceIDs: []string{"src.1"}}
}

// retired retires style id as the reviewer, at the version it has now.
func (w *scenWorld) retired(id string) catapi.Receipt {
	w.t.Helper()
	v, err := w.c.CAT.GetItem(w.reviewer, id)
	w.must(err)
	r, err := w.c.CAT.RetireItem(w.reviewer, w.retireCmd(id, v.RootVersion))
	w.must(err)
	return r
}

// refusal requires err to be code at at, with a reason that contains because.
func refusal(t *testing.T, what string, err error, want, at, because string) {
	t.Helper()
	if code(err) != want || path(err) != at || !strings.Contains(reason(err), because) {
		t.Fatalf("%s: %s at %s (%s), want %s at %s because %q", what, code(err), path(err), reason(err), want, at, because)
	}
}

// Who retires a style and what the command refuses; its receipt, event, replay, detail and list; and
// the database keeps a retired style as it is.
func TestRetiringAStyleIsAPersonsFinalDecision(t *testing.T) {
	w := newWorld(t)
	editor := w.companyHuman("company.A", "editor")
	w.source(editor, "src.1", "text")
	w.sku(editor, "sku.red.s", true, "src.1")
	draft := styleTech("RED", "S", "sku.red.s")
	draft.IdempotencyKey, draft.ItemID = w.key(), "item.1"
	saved, err := w.c.CAT.SaveItem(editor, draft)
	w.must(err)
	confirmed, err := w.c.CAT.ConfirmItem(editor, catapi.ConfirmItem{IdempotencyKey: w.key(), ItemID: "item.1", ExpectedVersion: saved.RowVersion, Revision: 1,
		EvidenceIDs: []string{"src.1"}})
	w.must(err)

	as := func(kind, id string, permissions ...string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef(kind, id), Permissions: permissions, DataScope: "company"})
	}
	_, err = w.c.CAT.RetireItem(as("ai", "ai.1", allPermissions...), w.retireCmd("item.1", confirmed.RowVersion))
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.c.CAT.RetireItem(as("human", "drafter", "cat.read", "item.save_draft"), w.retireCmd("item.1", confirmed.RowVersion))
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.c.CAT.RetireItem(w.companyHuman("company.B", "other"), w.retireCmd("item.1", confirmed.RowVersion))
	w.want(err, kernel.CodeNotFound)
	_, err = w.c.CAT.RetireItem(editor, w.retireCmd("item.1", saved.RowVersion))
	w.want(err, kernel.CodeVersionConflict)
	cmd := w.retireCmd("item.1", confirmed.RowVersion)
	cmd.Reason = ""
	_, err = w.c.CAT.RetireItem(editor, cmd)
	refusal(t, "no reason", err, kernel.CodeSchemaInvalid, "/args/reason", "")
	cmd = w.retireCmd("item.1", confirmed.RowVersion)
	cmd.EvidenceIDs = []string{"src.1", "src.none"}
	_, err = w.c.CAT.RetireItem(editor, cmd)
	refusal(t, "unknown evidence", err, kernel.CodeReferenceInvalid, "/args/evidence_ids/1", "")

	// Whoever may confirm styles may retire them.
	merchant := as("human", "merchant", "cat.read", "evd.read", "item.confirm")
	cmd = w.retireCmd("item.1", confirmed.RowVersion)
	done, err := w.c.CAT.RetireItem(merchant, cmd)
	w.must(err)
	if done.Status != catapi.StatusRetired || done.RowVersion != confirmed.RowVersion+1 || done.ObjectID != "item.1" {
		t.Fatalf("receipt %+v", done)
	}
	replay, err := w.c.CAT.RetireItem(merchant, cmd)
	w.must(err)
	if !replay.Replayed || replay.RowVersion != done.RowVersion {
		t.Fatalf("replay %+v", replay)
	}
	if rec, err := w.c.CAT.Reconcile(merchant, cmd); err != nil || rec.State != "committed" || rec.Receipt == nil || rec.Receipt.RowVersion != done.RowVersion {
		t.Fatalf("reconcile %+v %v", rec, err)
	}
	_, err = w.c.CAT.RetireItem(merchant, w.retireCmd("item.1", done.RowVersion))
	refusal(t, "a second retirement", err, kernel.CodeInvalidState, "/args/id", "The style is retired")
	draft.IdempotencyKey, draft.ExpectedVersion = w.key(), done.RowVersion
	_, err = w.c.CAT.SaveItem(editor, draft)
	refusal(t, "a new revision", err, kernel.CodeInvalidState, "/args/id", "The style is retired")

	// The style code stays taken: another style does not appear under the name the old documents print.
	draft.IdempotencyKey, draft.ItemID, draft.ExpectedVersion = w.key(), "item.2", 0
	_, err = w.c.CAT.SaveItem(editor, draft)
	w.want(err, catapi.CodeBusinessKeyConflict)

	v, err := w.c.CAT.GetItem(editor, "item.1")
	w.must(err)
	if v.Retirement == nil || v.Retirement.RetiredBy != actorRef("human", "merchant") || v.Retirement.Reason != "本季停产" ||
		!slices.Equal(v.Retirement.EvidenceIDs, []string{"src.1"}) || v.Retirement.RetiredAt.IsZero() ||
		v.CurrentRevision != 1 || v.Revisions[0].Status != catapi.StatusConfirmed {
		t.Fatalf("style %+v, retirement %+v", v, v.Retirement)
	}
	for status, want := range map[string]int{"": 1, catapi.StatusRetired: 1, catapi.StatusConfirmed: 0} {
		p, err := w.c.CAT.ListItems(editor, catapi.ItemQuery{Status: status})
		w.must(err)
		if len(p.Items) != want || (want == 1 && p.Items[0].Status != catapi.StatusRetired) {
			t.Fatalf("the styles of status %q: %+v", status, p.Items)
		}
	}
	if names, err := w.c.CAT.ListNames(editor, catapi.NameQuery{IDs: []string{"item.1"}}); err != nil || len(names.Items) != 1 || names.Items[0].Status != catapi.StatusRetired {
		t.Fatalf("the style's name %+v, %v", names, err)
	}
	n := 0
	for _, e := range w.events("company.A", catapi.Source) {
		if e.Type == catapi.EventItemRetired {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d item_retired events", n)
	}
	for _, sql := range []string{"UPDATE brant_cat.item SET root_version = root_version + 1 WHERE item_id = 'item.1'",
		"UPDATE brant_cat.item SET root_version = root_version + 1, retired_at = NULL, retired_by_kind = NULL, retired_by_id = NULL, retire_epoch = NULL, " +
			"retire_reason = NULL, retire_evidence_ids = NULL WHERE item_id = 'item.1'"} {
		if err := w.exec("company.A", sql); err == nil || !strings.Contains(err.Error(), "a retired style never changes") {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

// What is a draft when its style is retired, and what would start on it: the style's own draft
// revision, a cost BOM, an inquiry and an estimate stop there, each with the reason; a sample
// approval that was opened is completed, and no other is opened; the SKU stands on a generic
// inquiry again.
func TestARetiredStyleTakesNothingNew(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	scenario, _ := q.apparelChain("r1", []apparelCell{{sku: "sku.r1", color: "red", size: "M", qty: "120"}})
	q.trimmed("r1", scenario) // bom.r1, verified and frozen into a snapshot
	bom := cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.r1",
		Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingUniform,
			ConsumptionPerUnit: "0.06", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect,
			Supply: &cstapi.SupplyRef{Kind: cstapi.SupplySupplierOffer, ID: "offer.trim", Revision: 1}}}}

	// The drafts of that moment.
	style := styleTech("red", "L", "sku.r1")
	style.IdempotencyKey, style.ItemID, style.StyleCode, style.DocumentProfile, style.ExpectedVersion = q.key(), "item.r1", "ST.r1", "apparel", 2
	_, err := q.c.CAT.SaveItem(q.author, style)
	q.must(err)
	open, err := q.c.CST.SaveCostBOM(q.author, cstapi.SaveCostBOM{IdempotencyKey: q.key(), BomID: "bom.open", Data: bom})
	q.must(err)
	sample := catapi.SaveSample{IdempotencyKey: q.key(), SampleApprovalID: "sample.open", SkuID: "sku.r1", SpecRevision: 1,
		SampleStage: catapi.StagePPSample, TechPackSHA256: strings.Repeat("cd", 32), EvidenceIDs: []string{"evidence"}}
	submitted, err := q.c.CAT.SaveSample(q.author, sample)
	q.must(err)
	inquiry, err := q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.open", "apparel", 0, "sku.r1"))
	q.must(err)
	evaluated, err := q.evaluatedWith(scenario, "bom.r1")
	q.must(err)

	r := q.retired("item.r1")

	// The style's own draft revision stays readable, and is neither saved nor confirmed.
	style.IdempotencyKey, style.ExpectedVersion = q.key(), r.RowVersion
	_, err = q.c.CAT.SaveItem(q.author, style)
	refusal(t, "saving the style's draft", err, kernel.CodeInvalidState, "/args/id", "The style is retired")
	_, err = q.c.CAT.ConfirmItem(q.reviewer, catapi.ConfirmItem{IdempotencyKey: q.key(), ItemID: "item.r1", ExpectedVersion: r.RowVersion,
		Revision: 2, EvidenceIDs: []string{"src.1"}})
	refusal(t, "confirming the style's draft", err, kernel.CodeInvalidState, "/args/id", "The style is retired")
	if v, err := q.c.CAT.GetItem(q.author, "item.r1"); err != nil || len(v.Revisions) != 2 || v.CurrentRevision != 1 {
		t.Fatalf("the retired style %+v %v", v, err)
	}

	// The cost BOM: the draft is neither verified nor saved for the style again, no new one is opened,
	// and the draft may go to another style in use.
	verify := cstapi.VerifyCostBOM{IdempotencyKey: q.key(), BomID: "bom.open", ExpectedVersion: open.RowVersion, Revision: 1}
	_, err = q.c.CST.VerifyCostBOM(q.reviewer, verify)
	refusal(t, "verifying a BOM of the style", err, kernel.CodeReferenceInvalid, "/args/id", "takes no new cost BOM")
	for id, version := range map[string]int64{"bom.open": open.RowVersion, "bom.new": 0, "bom.r1": 2} {
		_, err = q.c.CST.SaveCostBOM(q.author, cstapi.SaveCostBOM{IdempotencyKey: q.key(), BomID: id, ExpectedVersion: version, Data: bom})
		refusal(t, "saving "+id+" for the style", err, kernel.CodeReferenceInvalid, "/args/data/item_id", "takes no new cost BOM")
	}
	q.sku(q.author, "sku.r2", true, "src.1")
	q.style("item.r2", "ST.r2", "150", catapi.ItemVariant{ColorCode: "red", SizeCode: "M", SkuID: "sku.r2", SpecRevision: 1})
	moved := bom
	moved.ItemID = "item.r2"
	_, err = q.c.CST.SaveCostBOM(q.author, cstapi.SaveCostBOM{IdempotencyKey: q.key(), BomID: "bom.open", ExpectedVersion: open.RowVersion, Data: moved})
	q.must(err)

	// The sample approval that was open is given; another stage of the SKU opens none.
	_, err = q.c.CAT.ApproveSample(q.reviewer, catapi.ApproveSample{IdempotencyKey: q.key(), SampleApprovalID: "sample.open",
		ExpectedVersion: submitted.RowVersion, Revision: 1, EvidenceIDs: []string{"evidence"}})
	q.must(err)
	sample.IdempotencyKey, sample.SampleApprovalID, sample.SampleStage = q.key(), "sample.new", catapi.StageFit
	_, err = q.c.CAT.SaveSample(q.author, sample)
	refusal(t, "a new sample approval", err, kernel.CodeReferenceInvalid, "/args/sku_id", "takes no new sample approval")

	// The estimate reads the styles in use: nothing is evaluated on the style, and what was evaluated
	// is not frozen.
	_, err = q.evaluatedWith(scenario, "bom.r1")
	refusal(t, "an evaluation", err, kernel.CodeReferenceInvalid, "/args/data/cost_bom_ref", "style is retired")
	_, err = q.freeze(q.reviewer, evaluated, 1)
	q.want(err, kernel.CodeReferenceInvalid)

	// The inquiry: an apparel line does not name the SKU any more, a generic one does.
	_, err = q.confirm(q.author, "rfq.open", inquiry.RowVersion, "src.1")
	refusal(t, "confirming the apparel inquiry", err, plugin.CodeDocumentProfileMismatch, "/args/lines/0/sku_id", "The style of this SKU is retired")
	_, err = q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.a", "apparel", 0, "sku.r2", "sku.r1"))
	refusal(t, "a new apparel inquiry", err, plugin.CodeDocumentProfileMismatch, "/args/lines/1/sku_id", "The style of this SKU is retired")
	generic, err := q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.g", "", 0, "sku.r1"))
	q.must(err)
	ready, err := q.confirm(q.author, "rfq.g", generic.RowVersion, "src.1")
	q.must(err)
	if ready.Status != inqapi.StatusReady {
		t.Fatalf("the generic inquiry %+v", ready)
	}
	// Another apparel style in use takes the SKU: the generic document is no place for it again.
	q.style("item.r3", "ST.r3", "150", catapi.ItemVariant{ColorCode: "red", SizeCode: "M", SkuID: "sku.r1", SpecRevision: 1})
	_, err = q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.g2", "", 0, "sku.r1"))
	mixes(t, "a generic inquiry with the SKU of a style in use", err, "/args/lines/0/sku_id")
	_, err = q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.a2", "apparel", 0, "sku.r1"))
	q.must(err)
}

// A quote that was frozen and approved on a style is activated after the style was retired, also when
// another style holds the SKU by then, under another size: the quote keeps the revision it bound.
// Its order is prepared, approved and activated. A quote that was a draft is not frozen.
func TestAQuoteFrozenOnAStyleIsFinishedAfterItsRetirement(t *testing.T) {
	w := newGoalWorld(t)
	w.enableApparel()
	d := w.apparelData()
	saved, err := w.saveQuote(w.author, "quote.r1", 0, d)
	w.must(err)
	frozen, err := w.freezeQuote(w.author, "quote.r1", saved.RowVersion, 1)
	w.must(err)
	_, err = w.submit(w.author, "quote.r1", frozen.RowVersion, 1, "review.r1")
	w.must(err)
	approved, err := w.c.TRD.DecideReview(w.reviewer, w.approval("quote.r1", frozen.RowVersion+1, "review.r1", frozen.BusinessHash, "approval.r1"))
	w.must(err)
	draft, err := w.saveQuote(w.author, "quote.r2", 0, d)
	w.must(err)
	before := snapshotOf(t, w.getQuote("quote.r1"), 1, "freeze").CostBasis

	w.retired("item.st01")
	refused := func(when string) {
		t.Helper()
		_, err := w.freezeQuote(w.author, "quote.r2", draft.RowVersion, 1)
		refusal(t, "freezing a draft "+when, err, kernel.CodeReferenceInvalid, "/args/data/lines/0/sku_ref", "style ST01, which is retired")
	}
	refused("on the retired style")
	w.style("item.st02", "ST02", "150", catapi.ItemVariant{ColorCode: "red", SizeCode: "3XL", SkuID: apparelSKU, SpecRevision: 1})
	refused("whose SKU another style took over")

	active, err := w.c.TRD.Activate(w.author, w.activateCmd("quote.r1", approved.RowVersion, 1, "approval.r1"))
	w.must(err)
	s := snapshotOf(t, w.getQuote("quote.r1"), 1, "activate")
	if s.Verdict != "pass" || before == nil || s.CostBasis == nil || s.CostBasis.StyleItemID != "item.st01" || s.CostBasis.StyleRevision != 1 ||
		s.CostBasis.StyleContentHash != before.StyleContentHash {
		t.Fatalf("the activation's snapshot %+v, basis %+v, frozen %+v", s, s.CostBasis, before)
	}
	if checks, a := w.industryOf(trdapi.GoalQuoteReady, "quote.r1"); a.Outcome != trdapi.AnswerSatisfied || !slices.Contains(checks, "industry_basis=satisfied") {
		t.Fatalf("quote_ready after the retirement: %v, %s", checks, a.Outcome)
	}

	_, err = w.c.TRD.RecordResponse(w.author, w.full("response.r1", "quote.r1", 1, active.BusinessHash))
	w.must(err)
	accepted, err := w.c.TRD.VerifyResponse(w.reviewer, w.verification("response.r1", "acceptance.r1", 1, active.BusinessHash))
	w.must(err)
	order, err := w.c.TRD.PrepareOrder(w.author, w.prepareCmd("order.r1", accepted))
	w.must(err)
	decided := w.reviewed(order, "review.order.r1")
	running, err := w.c.TRD.ActivateOrder(w.author, w.activateOrderCmd("order.r1", decided.RowVersion, "review.order.r1"))
	w.must(err)
	if running.OrderStatus != trdapi.OrderActive {
		t.Fatalf("the order %+v", running)
	}
}

// One person confirms the style's next revision while another retires it, at the same version: one of
// them succeeds and the other is a version conflict, whoever comes first, and the style is what the
// winner made of it.
func TestRetirementAndConfirmationOfAStyleHaveOneWinner(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.companyHuman("company.A", "editor"), w.companyHuman("company.A", "reviewer")
	w.source(editor, "src.1", "text")
	w.sku(editor, "sku.1", true, "src.1")
	for i := range 6 {
		id := "item." + string(rune('a'+i))
		draft := styleTech("RED", "S", "sku.1")
		draft.IdempotencyKey, draft.ItemID, draft.StyleCode = w.key(), id, "ST"+id
		saved, err := w.c.CAT.SaveItem(editor, draft)
		w.must(err)
		confirm := catapi.ConfirmItem{IdempotencyKey: w.key(), ItemID: id, ExpectedVersion: saved.RowVersion, Revision: 1, EvidenceIDs: []string{"src.1"}}
		retire := w.retireCmd(id, saved.RowVersion)
		var confirmed, retired error
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() { <-start; _, confirmed = w.c.CAT.ConfirmItem(editor, confirm) })
		wg.Go(func() { <-start; _, retired = w.c.CAT.RetireItem(reviewer, retire) })
		close(start)
		wg.Wait()
		v, err := w.c.CAT.GetItem(editor, id)
		w.must(err)
		switch {
		case confirmed == nil && code(retired) == kernel.CodeVersionConflict && v.CurrentRevision == 1 && v.Retirement == nil:
		case retired == nil && code(confirmed) == kernel.CodeVersionConflict && v.CurrentRevision == 0 && v.Retirement != nil:
		default:
			t.Fatalf("%s: confirm %v, retire %v, style %+v", id, confirmed, retired, v)
		}
	}
}
