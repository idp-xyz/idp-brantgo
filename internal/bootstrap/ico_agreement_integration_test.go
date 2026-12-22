//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ICO-INV-003: an agreement is in force once a person of each company, two different people and neither who proposed it,
// signed exactly the same terms. Each company holds its own copy, the other learns of an act when it is delivered, and
// both copies come to the same content by the same hash.
func TestAnAgreementIsInForceOnceBothCompaniesSignedTheSameTerms(t *testing.T) {
	x := newIcoWorld(t).grounded().registered()
	hk, cn := x.hk, x.cn
	// A person who may do both in cn proposes it, and works for hk too.
	person := func(c *icoCompany, id string) context.Context {
		return c.provision(bootstrap.Grant{Scope: c.scope(c.home), Actor: actorRef("human", id), DataScope: "company",
			Permissions: []string{icoapi.CommandProposeAgreement, icoapi.CommandSignAgreement, icoapi.PermissionRead, "evd.read", "pol.read"}})
	}
	proposer := person(cn, "finance")
	r := once(cn, proposer, icoapi.CommandProposeAgreement, cn.c.ICO.ProposeAgreement, cn.terms(nil), func(c *icoapi.ProposeAgreement) { c.Number = "ICA-OTHER" })
	id := r.ObjectID
	if r.Status != "proposed" || r.RowVersion != 1 {
		t.Fatalf("receipt %+v", r)
	}
	if _, err := hk.c.ICO.GetAgreement(hk.approver, id); code(err) != kernel.CodeNotFound {
		t.Fatalf("hk knows the agreement before it is delivered: %v", err)
	}
	x.carry()
	mine, theirs := cn.agreement(id), hk.agreement(id)
	v := theirs.Versions[0]
	if mine.Side != "sells" || theirs.Side != "buys" || theirs.SellerCompanyID != "company.B" || theirs.BuyerCompanyID != "company.A" ||
		theirs.ProposedByCompanyID != "company.B" || v.ContentSHA256 != mine.Versions[0].ContentSHA256 || v.Price.Items[0].Amount != "6.7599" ||
		v.Proposed.Actor.ID != "finance" || v.Evidence[0].SourceID != "evidence" || len(v.Evidence[0].ContentSHA256) != 64 || v.Agreed || theirs.InForceVersion != 0 {
		t.Fatalf("copies:\n%+v\n%+v", mine, theirs)
	}

	// What is signed is the hash; an expected version that is not the copy's is refused.
	cmd := hk.signCmd(id)
	wrong := cmd
	wrong.IdempotencyKey, wrong.ContentSHA256 = hk.key(), strings.Repeat("ab", 32)
	_, err := hk.c.ICO.SignAgreement(hk.approver, wrong)
	hk.refusal(err, kernel.CodeInvalidState, "/args/content_sha256", "on other terms")
	wrong = cmd
	wrong.IdempotencyKey, wrong.ExpectedVersion = hk.key(), 2
	_, err = hk.c.ICO.SignAgreement(hk.approver, wrong)
	hk.refusal(err, kernel.CodeVersionConflict, "/args/expected_version")

	// Two people: who proposed it does not sign it, and nobody signs for both companies.
	_, err = cn.c.ICO.SignAgreement(proposer, cn.signCmd(id))
	cn.refusal(err, icoapi.CodeIndependentReviewNeeded, "/", "Who proposed the version does not sign it")
	_, err = hk.c.ICO.SignAgreement(person(hk, "finance"), cmd)
	hk.refusal(err, icoapi.CodeIndependentReviewNeeded, "/", "Who proposed the version does not sign it")
	cn.sign(id)
	x.carry()
	_, err = hk.c.ICO.SignAgreement(person(hk, "margin.approver.B"), hk.signCmd(id))
	hk.refusal(err, icoapi.CodeIndependentReviewNeeded, "/", "two different people")

	if s := once(hk, hk.approver, icoapi.CommandSignAgreement, hk.c.ICO.SignAgreement, hk.signCmd(id), func(c *icoapi.SignAgreement) { c.Version = 2 }); s.Status != "signed" {
		t.Fatalf("hk signed: %+v", s)
	}
	if cn.agreement(id).InForceVersion != 0 {
		t.Fatal("cn knows of hk's signature before it is delivered")
	}
	x.carry()
	for _, c := range x.companies() {
		v := c.agreement(id)
		signers := []string{v.Versions[0].Signatures[0].Actor.ID, v.Versions[0].Signatures[1].Actor.ID}
		if v.State != "signed" || v.InForceVersion != 1 || !v.Versions[0].Agreed || !slices.Equal(signers, []string{"margin.approver.B", "margin.approver.A"}) {
			t.Fatalf("%s: %+v", c.home, v)
		}
	}
	_, err = hk.c.ICO.DeclineAgreement(hk.approver, icoapi.DeclineAgreement{IdempotencyKey: hk.key(), AgreementID: id, Version: 1, Reason: "不再同意",
		ExpectedVersion: hk.agreement(id).RowVersion})
	hk.refusal(err, kernel.CodeInvalidState, "/args/version", "Both companies signed the version")

	// A new version replaces it from its date, once both signed it; only the company that proposed the first proposes it.
	next := func(c *icoCompany, from time.Time) icoapi.ProposeAgreement {
		return c.terms(func(p *icoapi.ProposeAgreement) {
			p.AgreementID, p.ExpectedVersion, p.ValidFrom = id, c.agreement(id).RowVersion, kernel.FormatTimestamp(from)
			p.Price.Items[0].Amount = "6.8"
		})
	}
	_, err = hk.c.ICO.ProposeAgreement(hk.costing, next(hk, time.Now()))
	hk.refusal(err, kernel.CodeInvalidState, "/args/agreement_id", "Only the company that proposed the agreement")
	cn.must2(cn.c.ICO.ProposeAgreement(cn.costing, next(cn, time.Now().Add(-time.Minute))))
	_, err = cn.c.ICO.ProposeAgreement(cn.costing, next(cn, time.Now()))
	cn.refusal(err, kernel.CodeInvalidState, "/args/agreement_id", "still waits for a signature")
	x.carry()
	cn.sign(id)
	hk.sign(id)
	x.carry()
	if v := hk.agreement(id); v.InForceVersion != 2 {
		t.Fatalf("version 2 %+v", v)
	}
	cn.must2(cn.c.ICO.ProposeAgreement(cn.costing, next(cn, time.Now().Add(24*time.Hour))))
	x.carry()
	cn.sign(id)
	hk.sign(id)
	x.carry()
	if v := hk.agreement(id); v.InForceVersion != 2 || !v.Versions[2].Agreed {
		t.Fatalf("version 3 begins tomorrow: %+v", v)
	}
	// A version that is declined leaves the one in force.
	cn.must2(cn.c.ICO.ProposeAgreement(cn.costing, next(cn, time.Now())))
	x.carry()
	once(hk, hk.approver, icoapi.CommandDeclineAgreement, hk.c.ICO.DeclineAgreement, icoapi.DeclineAgreement{IdempotencyKey: hk.key(), AgreementID: id, Version: 4,
		Reason: "价格未经复核", ExpectedVersion: hk.agreement(id).RowVersion}, func(c *icoapi.DeclineAgreement) { c.Reason = "其他" })
	x.carry()
	if v := cn.agreement(id); v.State != "signed" || v.InForceVersion != 2 || v.Versions[3].Declined == nil || v.Versions[3].DeclineReason != "价格未经复核" ||
		v.Versions[3].Declined.CompanyID != "company.A" {
		t.Fatalf("version 4 declined: %+v", v)
	}
}

// ICO-INV-003: a company never signs two agreements for the same direction, goods and time, so two that overlap are never
// both in force — not when two of its people sign them at the same moment, and not when each company signs another one
// before it learns of the other's signature.
func TestTwoAgreementsForTheSameGoodsAreNeverBothInForce(t *testing.T) {
	x := newIcoWorld(t).grounded().registered()
	hk, cn := x.hk, x.cn
	all := func(p *icoapi.ProposeAgreement) {}
	forSku := func(number, sku string) func(*icoapi.ProposeAgreement) {
		return func(p *icoapi.ProposeAgreement) {
			p.Number, p.SkuIDs, p.Price.Items[0].SkuID = number, []string{sku}, sku
		}
	}
	first := x.agreed(forSku("ICA-1", "sku.1"))
	second := cn.propose(all).ObjectID
	apart := cn.propose(forSku("ICA-2", "sku.2")).ObjectID
	later := cn.propose(func(p *icoapi.ProposeAgreement) {
		p.Number, p.ValidFrom, p.ValidUntil = "ICA-3", kernel.FormatTimestamp(time.Now().Add(400*24*time.Hour)), kernel.FormatTimestamp(time.Now().Add(700*24*time.Hour))
	}).ObjectID
	x.carry()
	_, err := hk.c.ICO.SignAgreement(hk.approver, hk.signCmd(second))
	hk.refusal(err, icoapi.CodeAgreementOverlap, "/args/version", "ICA-1", first)
	_, err = cn.c.ICO.SignAgreement(cn.approver, cn.signCmd(second))
	cn.refusal(err, icoapi.CodeAgreementOverlap, "/args/version", "ICA-1", first)
	hk.sign(apart) // other goods
	hk.sign(later) // another time

	// Two people of hk sign two agreements for sku.3 at the same moment: one of them succeeds.
	race := []string{cn.propose(forSku("ICA-4", "sku.3")).ObjectID, cn.propose(forSku("ICA-5", "sku.3")).ObjectID}
	x.carry()
	people := []context.Context{hk.approver, hk.assign("margin.approver.A2", "margin_approver")}
	cmds := []icoapi.SignAgreement{hk.signCmd(race[0]), hk.signCmd(race[1])}
	errs := make(chan error, 2)
	for i := range 2 {
		go func() {
			_, err := hk.c.ICO.SignAgreement(people[i], cmds[i])
			errs <- err
		}()
	}
	got := []string{code(<-errs), code(<-errs)}
	slices.Sort(got)
	if !slices.Equal(got, []string{icoapi.CodeAgreementOverlap, "OK"}) {
		t.Fatalf("two signatures at once: %v", got)
	}

	// Each company signs another of two for sku.4 before it knows of the other's signature: neither can become agreed.
	crossed := []string{cn.propose(forSku("ICA-6", "sku.4")).ObjectID, cn.propose(forSku("ICA-7", "sku.4")).ObjectID}
	x.carry()
	hk.sign(crossed[0])
	cn.sign(crossed[1])
	x.carry()
	_, err = hk.c.ICO.SignAgreement(hk.approver, hk.signCmd(crossed[1]))
	hk.refusal(err, icoapi.CodeAgreementOverlap, "/args/version", "ICA-6")
	_, err = cn.c.ICO.SignAgreement(cn.approver, cn.signCmd(crossed[0]))
	cn.refusal(err, icoapi.CodeAgreementOverlap, "/args/version", "ICA-7")
	for _, id := range crossed {
		if v := hk.agreement(id); v.State != "proposed" || v.InForceVersion != 0 {
			t.Fatalf("%+v", v)
		}
	}
}

// ICO-INV-003: either company ends an agreement with the notice its terms state; the earlier end of two holds, and nothing
// more is agreed under it.
func TestEitherCompanyEndsAnAgreementWithNotice(t *testing.T) {
	x := newIcoWorld(t).grounded().registered()
	hk, cn := x.hk, x.cn
	id := x.agreed(func(p *icoapi.ProposeAgreement) { p.NoticeDays = 30 })
	endCmd := func(c *icoCompany, at time.Time) icoapi.EndAgreement {
		return icoapi.EndAgreement{IdempotencyKey: c.key(), AgreementID: id, EndsAt: kernel.FormatTimestamp(at), Reason: "集团调整交易结构",
			ExpectedVersion: c.agreement(id).RowVersion}
	}
	end := func(c *icoCompany, at time.Time) (icoapi.Receipt, error) {
		return c.c.ICO.EndAgreement(c.approver, endCmd(c, at))
	}
	_, err := end(hk, time.Now().Add(29*24*time.Hour))
	hk.refusal(err, kernel.CodeInvalidKnownValue, "/args/ends_at", "30 days' notice")
	late, early := kernel.Instant(time.Now().Add(60*24*time.Hour)), kernel.Instant(time.Now().Add(40*24*time.Hour))
	once(hk, hk.approver, icoapi.CommandEndAgreement, hk.c.ICO.EndAgreement, endCmd(hk, late), func(c *icoapi.EndAgreement) { c.Reason = "其他" })
	_, err = end(hk, early)
	hk.refusal(err, kernel.CodeInvalidState, "/args/agreement_id", "gave notice before")
	x.carry()
	cn.must2(end(cn, early))
	x.carry()
	for _, c := range x.companies() {
		v := c.agreement(id)
		if v.State != "ended" || v.InForceVersion != 1 || !v.EndsAt.Equal(early) || len(v.Ends) != 2 || v.Ends[0].By.CompanyID != "company.A" {
			t.Fatalf("%s: %+v", c.home, v)
		}
	}
	_, err = cn.c.ICO.ProposeAgreement(cn.costing, cn.terms(func(p *icoapi.ProposeAgreement) { p.AgreementID, p.ExpectedVersion = id, cn.agreement(id).RowVersion }))
	cn.refusal(err, kernel.CodeInvalidState, "/args/agreement_id", "gave notice of the agreement's end")
	// The goods are free from the end on: another agreement begins then, and not a day before.
	begin := func(at time.Time) string {
		id := cn.propose(func(p *icoapi.ProposeAgreement) { p.Number, p.ValidFrom = "ICA-NEXT", kernel.FormatTimestamp(at) }).ObjectID
		return id
	}
	_, err = cn.c.ICO.SignAgreement(cn.approver, cn.signCmd(begin(early.Add(-24*time.Hour))))
	cn.refusal(err, icoapi.CodeAgreementOverlap, "/args/version", "ICA-2026-001")
	cn.sign(begin(early))
}
