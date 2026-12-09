//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The subcontract order's formal number (S7-12 batch 2; POL document type subcontract_order; Context
// Map R90): subcontract_order.issue has POL issue it before MFG's transaction, and the subcontract is
// inserted with it.

// mfgWorld is a company with manufacturing enabled, the published plan plan.pub (operation op.1,
// 100 PCS of sku.1) and the issuer: a human with MFG's commands and number.issue, as the purchaser's
// job has them (and operation.record_progress, the merchandiser's). withRules gives it
// purchaseNumbers.
type mfgWorld struct {
	*world
	issuer context.Context
}

func newMfgWorld(t *testing.T, withRules bool) *mfgWorld {
	w := newWorld(t)
	if withRules {
		w.purchaseNumbers()
	}
	m := &mfgWorld{world: w}
	m.issuer = w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "mfg.buyer"),
		Permissions: []string{mfgapi.CommandConfigure, mfgapi.CommandPublish, mfgapi.CommandIssue, mfgapi.CommandProgress, mfgapi.PermissionRead,
			mfgapi.PermissionAudit, "number.issue", "pol.read"}, DataScope: "company"})
	_, err := w.c.MFG.ConfigureModule(m.issuer, mfgapi.ConfigureModule{IdempotencyKey: w.key(), Enabled: true})
	w.must(err)
	ops := []mfgapi.OperationInput{{OperationID: "op.1", Name: "sew", Sequence: 1, SkuID: "sku.1", SpecRevision: 1, Quantity: "100", UnitID: "PCS", UnitRevision: 1}}
	mats := []mfgapi.MaterialInput{{MaterialID: "mat.1", Kind: mfgapi.MaterialOurSupply, SkuID: "sku.cloth", Quantity: "100", UnitID: "PCS", UnitRevision: 1}}
	_, err = w.c.MFG.PublishPlan(m.issuer, mfgapi.PublishPlan{IdempotencyKey: w.key(), PlanID: "plan.pub", ExpectedVersion: 0,
		Target: mfgapi.StatusPublished, FactoryPartyID: "factory.1", Operations: ops, Materials: mats})
	w.must(err)
	return m
}

func (m *mfgWorld) issue(ctx context.Context, key, id, qty string) (mfgapi.Receipt, error) {
	return m.c.MFG.IssueSubcontract(ctx, mfgIssueKey(key, id, "plan.pub", "op.1", qty, ""))
}

func (m *mfgWorld) number(id string) string {
	m.t.Helper()
	v, err := m.c.MFG.GetSubcontract(m.issuer, id)
	m.must(err)
	return v.Number
}

// A subcontract is issued with its number, from the company's rule in force for subcontract orders
// (SUB-<year>-NNNNN), for its ID as business reference. The read and the event that announces it
// show it; the catalogue says subcontract_order.issue takes it. An issue refused — a quantity above
// the operation, a plan the issuer does not see, another request under the same ID — takes no
// number, and an issue answered from the subcontract it created (the same command again, or the same
// request under another key) takes no second one.
func TestASubcontractIsIssuedWithItsNumber(t *testing.T) {
	m := newMfgWorld(t, true)
	number := "SUB-" + shanghaiYear() + "-00001"
	_, err := m.issue(m.issuer, m.key(), "sc.over", "101")
	m.want(err, kernel.CodeInvalidKnownValue)
	stranger := m.provision(bootstrap.Grant{Scope: m.scope("company.A"), Actor: actorRef("human", "stranger"),
		Permissions: []string{mfgapi.CommandIssue, mfgapi.PermissionRead, "number.issue"}, DataScope: authorizationScope("own")})
	_, err = m.issue(stranger, m.key(), "sc.stranger", "1")
	m.want(err, kernel.CodeReferenceInvalid)
	if n := m.issuedOf(polapi.DocumentTypeSubcontractOrder); n != 0 {
		t.Fatalf("refused issues took %d numbers", n)
	}
	key := m.key()
	issued, err := m.issue(m.issuer, key, "sc.1", "10")
	m.must(err)
	again, err := m.issue(m.issuer, key, "sc.1", "10")
	m.must(err)
	answered, err := m.issue(m.issuer, m.key(), "sc.1", "10")
	m.must(err)
	_, err = m.issue(m.issuer, m.key(), "sc.1", "9")
	m.want(err, mfgapi.CodeBusinessKeyConflict)
	var event map[string]any
	for _, e := range m.events("company.A", mfgapi.Source) {
		if e.Type == mfgapi.EventSubcontractIssued {
			event = e.Payload
		}
	}
	if m.number("sc.1") != number || !again.Replayed || !answered.Replayed || issued.Replayed || event == nil || event["number"] != number ||
		m.issuedOf(polapi.DocumentTypeSubcontractOrder) != 1 {
		t.Fatalf("the issued subcontract %q, the event %v, %d numbers", m.number("sc.1"), event, m.issuedOf(polapi.DocumentTypeSubcontractOrder))
	}
	if got := m.numbersFor(m.issuer, polapi.DocumentTypeSubcontractOrder, "sc.1"); !slices.Equal(got, []string{number}) {
		t.Fatalf("POL's record: %v", got)
	}
	if by := m.numberedBy(m.issuer, polapi.DocumentTypeSubcontractOrder); !slices.Equal(by, []string{mfgapi.CommandIssue}) {
		t.Fatalf("the catalogue: %v", by)
	}
}

// The same issue after a transaction that did not commit is issued with the number POL issued the
// first time; two issues of one new subcontract at once, under two keys, create it once — the second
// is answered from it — with one number.
func TestASubcontractsNumberAcrossARollbackAndARace(t *testing.T) {
	m := newMfgWorld(t, true)
	year := shanghaiYear()
	drop := failInsertIn(m.world, "brant_mfg.action_result")
	_, err := m.issue(m.issuer, "k.issue.fails", "sc.1", "10")
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the issue whose transaction fails: %v", err)
	}
	if _, err = m.c.MFG.GetSubcontract(m.issuer, "sc.1"); code(err) != kernel.CodeNotFound || m.issuedOf(polapi.DocumentTypeSubcontractOrder) != 1 {
		t.Fatalf("after the rollback: %v, %d numbers", err, m.issuedOf(polapi.DocumentTypeSubcontractOrder))
	}
	drop()
	r, err := m.issue(m.issuer, "k.issue.fails", "sc.1", "10")
	m.must(err)
	if r.Replayed || m.number("sc.1") != "SUB-"+year+"-00001" || m.issuedOf(polapi.DocumentTypeSubcontractOrder) != 1 {
		t.Fatalf("the retry: %q (replayed %v)", m.number("sc.1"), r.Replayed)
	}
	var wg sync.WaitGroup
	receipts := make([]mfgapi.Receipt, 2)
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); receipts[i], errs[i] = m.issue(m.issuer, m.key(), "sc.race", "10") }()
	}
	wg.Wait()
	m.must(errs[0])
	m.must(errs[1])
	if receipts[0].Replayed == receipts[1].Replayed || m.number("sc.race") != "SUB-"+year+"-00002" || m.issuedOf(polapi.DocumentTypeSubcontractOrder) != 2 {
		t.Fatalf("one subcontract issued at once twice: %+v, %q, %d numbers", receipts, m.number("sc.race"), m.issuedOf(polapi.DocumentTypeSubcontractOrder))
	}
}

// Without the company's rule a subcontract is not issued: no rule in force, two rules from before the
// one-rule invariant, the rule exhausted. Each refusal is POL's at /args/subcontract_id with POL's
// reason; nothing is issued and nothing is taken.
func TestASubcontractWithoutARuleIsRefused(t *testing.T) {
	m := newMfgWorld(t, false)
	refused := func(when, wantCode, reasonPart string) {
		t.Helper()
		_, err := m.issue(m.issuer, m.key(), "sc.1", "10")
		if code(err) != wantCode || path(err) != "/args/subcontract_id" || !strings.Contains(reason(err), reasonPart) {
			t.Fatalf("%s: %v at %s (%s)", when, err, path(err), reason(err))
		}
		if _, err = m.c.MFG.GetSubcontract(m.issuer, "sc.1"); code(err) != kernel.CodeNotFound {
			t.Fatalf("%s: the subcontract exists: %v", when, err)
		}
	}
	refused("no rule", polapi.CodeConfigNotActive, "subcontract_order")
	m.publishedBeforeTheRule("sub.a", `{"document_type":"subcontract_order","prefix":"SUA-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	m.publishedBeforeTheRule("sub.b", `{"document_type":"subcontract_order","prefix":"SUB-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	refused("two rules in force", polapi.CodeBusinessKeyConflict, "retire all but one in 设置 › 单据编号")
	_, reviewer := m.polActors()
	m.retireRule(reviewer, "sub.b", 2)
	_, err := m.c.POL.IssueNumber(m.issuer, polapi.IssueNumber{IdempotencyKey: m.key(), DocumentType: polapi.DocumentTypeSubcontractOrder, BusinessRef: "filler"})
	m.must(err)
	m.must(m.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 99999 WHERE document_type = 'subcontract_order'`))
	refused("the rule exhausted", polapi.CodeSequenceExhausted, "has issued the last number of period")
	if n := m.issuedOf(polapi.DocumentTypeSubcontractOrder); n != 1 {
		t.Fatalf("the refused issues took numbers: %d (the filler's is one)", n)
	}
}
