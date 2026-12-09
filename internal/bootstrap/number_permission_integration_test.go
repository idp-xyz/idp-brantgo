//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// An actor granted a numbering command directly, not through a role template that holds
// number.issue (S7-12 review round): POL refuses the number in their name, and the command answers
// PERMISSION_DENIED at the member that names its document with a reason that names the permission —
// not a bare PERMISSION_DENIED at / — and nothing is taken or written. For the seven commands that
// take a number by document type (batch 1 and batch 2) and order.document.generate.

// withoutNumberIssue provisions a human of company.A with every permission of the suite but
// number.issue, data scope company and team trade, as the editor and the reviewer are.
func withoutNumberIssue(w *world, id string, extra ...string) context.Context {
	permissions := slices.DeleteFunc(slices.Clone(allPermissions), func(p string) bool { return p == "number.issue" })
	return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), Permissions: append(permissions, extra...),
		DataScope: "company", Team: "trade"})
}

// deniedTheNumber requires err to be the refusal of an actor without number.issue at member at.
func deniedTheNumber(t *testing.T, what string, err error, at string) {
	t.Helper()
	if code(err) != kernel.CodePermissionDenied || path(err) != at || reason(err) != polapi.NumberPermissionReason {
		t.Fatalf("%s without number.issue: %v at %s (%s)", what, err, path(err), reason(err))
	}
}

func TestTheInquiryNeedsNumberIssue(t *testing.T) {
	w := newWorld(t)
	ctx := w.actor("human.1", allPermissions...)
	_, err := w.save(ctx, w.readyArgs(ctx))
	w.must(err)
	w.salesNumbers()
	clerk := withoutNumberIssue(w, "clerk")
	_, err = w.c.INQ.ConfirmRfqScope(clerk, inqapi.ConfirmRfqScope{IdempotencyKey: w.key(), RfqID: "rfq.1", ExpectedVersion: 1,
		EvidenceIDs: []string{"src.1"}})
	deniedTheNumber(t, "rfq.confirm_scope", err, "/args/id")
	if n, status := w.rfqNumber(ctx, "rfq.1"); n != "" || status != "draft" || w.issuedOf(polapi.DocumentTypeRfq) != 0 {
		t.Fatalf("after the refusal: %q (%s), %d numbers", n, status, w.issuedOf(polapi.DocumentTypeRfq))
	}
}

func TestTheOrderActivationNeedsNumberIssue(t *testing.T) {
	q := newOrderWorld(t)
	_, o := q.prepared("p1")
	decided := q.reviewed(o, "review.p1")
	clerk := withoutNumberIssue(q.world, "clerk")
	_, err := q.c.TRD.ActivateOrder(clerk, q.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.p1"))
	deniedTheNumber(t, "order.activate", err, "/args/order_id")
	if v := q.getOrder(o.ObjectID); v.Status != trdapi.OrderDraft || v.OrderNumber != "" || q.issuedOf(polapi.DocumentTypeOrder) != 0 {
		t.Fatalf("after the refusal: %+v", v)
	}
}

func TestTheAmendmentApplicationNeedsNumberIssue(t *testing.T) {
	q := newOrderWorld(t)
	o := q.activeOrder("p1")
	p, err := q.c.TRD.PrepareAmendment(q.author, q.amendCmd(o.ObjectID, "amendment.1", 0, o.OrderRevision, o.OrderHash, "110"))
	q.must(err)
	decided := q.decidedAmendment(o.ObjectID, "amendment.1", p.RowVersion)
	q.readyToApply(o.ObjectID, "amendment.1")
	clerk := withoutNumberIssue(q.world, "clerk")
	_, err = q.c.TRD.ApplyAmendment(clerk, q.applyCmd(o.ObjectID, "amendment.1", decided.RowVersion))
	deniedTheNumber(t, "order.amendment.apply", err, "/args/amendment_id")
	if v := q.getOrder(o.ObjectID); v.OrderRevision != 1 || v.Amendments[0].Number != "" || q.issuedOf(polapi.DocumentTypeOrderAmendment) != 0 {
		t.Fatalf("after the refusal: %+v", v)
	}
}

func TestTheContractGenerationNeedsNumberIssue(t *testing.T) {
	d := newDocWorld(t, true)
	o := d.legalDraftOrder("p1")
	v := d.getOrder(o.ObjectID)
	clerk := withoutNumberIssue(d.world, "clerk")
	_, err := d.c.TRD.GenerateOrderDocument(clerk, d.generateCmd(o.ObjectID, 1, v.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq))
	deniedTheNumber(t, "order.document.generate", err, "/args/order_id")
	if v = d.getOrder(o.ObjectID); len(v.Documents) != 0 || v.OrderNumber != "" || d.issuedOf(polapi.DocumentTypeOrder) != 0 {
		t.Fatalf("after the refusal: %+v", v)
	}
}

func TestTheSupplierRfqNeedsNumberIssue(t *testing.T) {
	s := newSupWorld(t)
	buyer := withoutNumberIssue(s.world, "buyer")
	_, err := s.saveRequest(buyer, s.key(), "request.1", 0)
	deniedTheNumber(t, "supplier_rfq.save_draft", err, "/args/id")
	if _, err = s.c.SUP.GetSupplierRfq(s.author, "request.1"); code(err) != kernel.CodeNotFound {
		t.Fatalf("the refused save stored the request: %v", err)
	}
	// The issue of a draft from before, which has no number, takes one: the same refusal.
	_, err = s.saveRequest(s.author, s.key(), "request.2", 0)
	s.must(err)
	s.unnumberedCopy("request.2", "request.old")
	_, err = s.c.SUP.RecordSupplierRfqIssued(buyer, supapi.RecordSupplierRfqIssued{IdempotencyKey: s.key(), SupplierRfqID: "request.old",
		ExpectedVersion: 1, Reason: "已发出", Evidence: evidenceOf("发送记录")})
	deniedTheNumber(t, "supplier_rfq.record_issued", err, "/args/id")
	if v, err := s.c.SUP.GetSupplierRfq(s.author, "request.old"); err != nil || v.Status != supapi.StatusDraft || v.Number != "" ||
		s.issuedOf(polapi.DocumentTypeSupplierRfq) != 1 {
		t.Fatalf("after the refused issue: %+v, %v", v, err)
	}
}

func TestTheChangeAndTheDeliveryNeedNumberIssue(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	approvedChange(w, c, "purchase.a46", "commitment.1", "change.1")
	_, err := c.x.record(w.author, "delivery.1", "commitment.1", "10")
	w.must(err)
	buyer := withoutNumberIssue(w.world, "buyer")
	_, err = c.apply(buyer, "change.1", 2)
	deniedTheNumber(t, "purchase.commitment.change.apply", err, "/args/change_id")
	_, err = c.x.verify(buyer, "delivery.1", 1, "10")
	deniedTheNumber(t, "supplier_delivery.verify", err, "/args/delivery_id")
	if a, b := c.view(w.author, "change.1"), c.x.view(w.author, "delivery.1"); a.Status != purapi.ChangeApproved || a.Number != "" ||
		b.VerifiedVersion != 0 || b.Number != "" || w.issuedOf(polapi.DocumentTypePurchaseOrderChange) != 0 || w.issuedOf(polapi.DocumentTypeSupplierDelivery) != 0 {
		t.Fatalf("after the refusals: %+v, %+v", a, b)
	}
}

func TestTheSubcontractNeedsNumberIssue(t *testing.T) {
	m := newMfgWorld(t, true)
	// The shape of the issuers of the S6 and S7 apparel tests before S7-12: MFG's commands, not number.issue.
	maker := m.provision(bootstrap.Grant{Scope: m.scope("company.A"), Actor: actorRef("human", "maker.1"),
		Permissions: []string{mfgapi.CommandConfigure, mfgapi.CommandPublish, mfgapi.CommandIssue, mfgapi.PermissionRead}, DataScope: "company"})
	_, err := m.issue(maker, m.key(), "sc.1", "10")
	deniedTheNumber(t, "subcontract_order.issue", err, "/args/subcontract_id")
	if _, err = m.c.MFG.GetSubcontract(m.issuer, "sc.1"); code(err) != kernel.CodeNotFound || m.issuedOf(polapi.DocumentTypeSubcontractOrder) != 0 {
		t.Fatalf("after the refusal: %v", err)
	}
}
