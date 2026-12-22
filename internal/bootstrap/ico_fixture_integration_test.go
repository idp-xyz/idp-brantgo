//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ICO on PostgreSQL 16 (WBS S8-02; tactical model ICO-AGG-Counterpart, ICO-AGG-InternalAgreement, ICO-AGG-InternalOrder,
// ICO-AGG-InternalSettlement; ICO-INV-001..009; Context Map R97–R103). Python V0.50 has no ICO.
//
// The group is one tenant with two companies: hk (company.A) sells to the customer abroad and buys inside the group, cn
// (company.B) sells inside the group. In hk the party supplier.A stands for cn, in cn customer.1 stands for hk. Each company
// has its own people, and each of them one role template and nothing else: what a test does here, the roles allow.
type icoWorld struct {
	t      *testing.T
	hk, cn *icoCompany
	others []*icoCompany // further companies of the group
	relay  *orderEvents  // the relay of brant-worker -dispatch, with ICO's carrier
}

type icoCompany struct {
	*world
	other string // the other company of the group
	party string // what stands for it here
	side  string // what this company does in the trade
	// Its people, by role template.
	admin, costing, approver, purchaser, reviewer, merchandiser, treasury, credit context.Context
	s                                                                             *s5sc // its trade over HTTP (newIcoTrade)
}

// newIcoWorld is the group with nothing between its companies: no registration, and the channel let into neither.
func newIcoWorld(t *testing.T) *icoWorld {
	t.Helper()
	return newIcoWorldIn(newWorld(t))
}

func newIcoWorldIn(w *world) *icoWorld {
	x := &icoWorld{t: w.t, hk: newIcoCompany(w, "company.B", "supplier.A", icoapi.SideBuys),
		cn: newIcoCompany(w.in("company.B"), "company.A", "customer.1", icoapi.SideSells), relay: newOrderEvents(w.t, w.c.Subscriptions()...)}
	x.relay.dispatcher.SetCarrier(w.c.ICO.Carrier())
	for _, c := range x.companies() {
		_, err := w.platform.ProvisionInbox(context.Background(), c.scope(c.home), w.c.Subscriptions())
		w.must(err)
	}
	return x
}

func newIcoCompany(w *world, other, party, side string) *icoCompany {
	c := &icoCompany{world: w, other: other, party: party, side: side}
	for role, ctx := range map[string]*context.Context{"administrator": &c.admin, "costing": &c.costing, "margin_approver": &c.approver,
		"purchaser": &c.purchaser, "order_reviewer": &c.reviewer, "merchandiser": &c.merchandiser, "treasury": &c.treasury, "credit_manager": &c.credit} {
		*ctx = w.assign(strings.ReplaceAll(role, "_", ".")+"."+strings.TrimPrefix(w.home, "company."), role)
	}
	return c
}

func (x *icoWorld) companies() []*icoCompany { return []*icoCompany{x.hk, x.cn} }

// ground gives a company what ICO reads of its other contexts: the evidence, USD and the party that stands for the other
// company, confirmed. A company that trades has them from its own work (s5sc's foundation).
func (c *icoCompany) ground() {
	c.t.Helper()
	editor, reviewer := c.polActors()
	c.currency(editor, reviewer, "USD", newWindow())
	c.stands(editor, c.party)
}

// stands confirms party id as a customer and a supplier.
func (c *icoCompany) stands(ctx context.Context, id string) {
	c.t.Helper()
	_, err := c.c.PTY.SaveParty(ctx, ptyapi.SaveParty{IdempotencyKey: c.key(), PartyID: id, Name: id, Roles: []string{ptyapi.RoleCustomer, ptyapi.RoleSupplier}})
	c.must(err)
	_, err = c.c.PTY.ConfirmParty(ctx, ptyapi.ConfirmParty{IdempotencyKey: c.key(), PartyID: id, ExpectedVersion: 1, EvidenceIDs: []string{"evidence"}})
	c.must(err)
}

// letIn is brant-admin channel in the company.
func (c *icoCompany) letIn() {
	c.t.Helper()
	_, err := c.platform.ProvisionChannelFor(context.Background(), c.tenant, c.home)
	c.must(err)
}

func (c *icoCompany) registerCmd(expected int64) icoapi.RegisterCounterpart {
	return icoapi.RegisterCounterpart{IdempotencyKey: c.key(), CounterpartCompanyID: c.other, PartyID: c.party, Side: c.side, EvidenceIDs: []string{"evidence"},
		ExpectedVersion: expected}
}

// register has the administrator register the other company, or change the registration at expected.
func (c *icoCompany) register(expected int64) icoapi.Receipt {
	c.t.Helper()
	r, err := c.c.ICO.RegisterCounterpart(c.admin, c.registerCmd(expected))
	c.must(err)
	return r
}

// registered has both companies ready, registered with each other and the registrations delivered.
func (x *icoWorld) registered() *icoWorld {
	x.t.Helper()
	for _, c := range x.companies() {
		c.letIn()
		c.register(0)
	}
	x.carry()
	for _, c := range x.companies() {
		if v := c.counterpart(); !v.Open || v.Waiting != 0 {
			x.t.Fatalf("%s: the registrations are not with both: %+v", c.home, v)
		}
	}
	return x
}

func (c *icoCompany) counterpart() icoapi.CounterpartView {
	c.t.Helper()
	v, err := c.c.ICO.GetCounterpart(c.admin, c.other)
	c.must(err)
	return v
}

// carry relays every new event of the companies, as brant-worker -dispatch does, until none has another. None is left
// unpublished.
func (x *icoWorld) carry() {
	x.t.Helper()
	for {
		n := 0
		for _, c := range append(x.companies(), x.others...) {
			sent := x.relay.copyFrom(c.scope(c.home), "")
			x.relay.drain(x.relay.relay(5))
			x.relay.published(sent...)
			n += len(sent)
		}
		if n == 0 {
			return
		}
	}
}

// messages returns what the channel of c holds that q keeps, latest first.
func (c *icoCompany) messages(q icoapi.MessageListQuery) []icoapi.MessageView {
	c.t.Helper()
	q.Limit = kernel.MaxListPage
	p, err := c.c.ICO.ListMessages(c.admin, q)
	c.must(err)
	return p.Messages
}

// icoTables are ICO's tables with a company's facts.
var icoTables = []string{"counterpart", "counterpart_version", "outgoing_message", "incoming_message", "agreement", "internal_order", "external_order",
	"binding", "bound_document", "internal_settlement", "action_result", "audit_event"}

// icoFacts counts what company holds in every table of ICO, as the application role reads it in that company's scope.
func (w *world) icoFacts(company string) map[string]int {
	w.t.Helper()
	out := map[string]int{}
	for _, table := range icoTables {
		if n := w.count(company, "brant_ico."+table); n != 0 {
			out[table] = n
		}
	}
	return out
}

// icoNothing fails the test unless ICO holds nothing at all in company.
func (w *world) icoNothing(company, when string) {
	w.t.Helper()
	if facts := w.icoFacts(company); len(facts) != 0 {
		w.t.Fatalf("%s: ICO wrote in %s: %v", when, company, facts)
	}
}

// refusal requires err to be the refusal code with a field at path whose reason holds every one of texts.
func (w *world) refusal(err error, wantCode, at string, texts ...string) {
	w.t.Helper()
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != wantCode {
		w.t.Fatalf("want %s, got %v", wantCode, err)
	}
	if !slices.ContainsFunc(rej.Fields, func(f kernel.FieldError) bool {
		return f.Path == at && !slices.ContainsFunc(texts, func(s string) bool { return !strings.Contains(f.Reason, s) })
	}) {
		w.t.Fatalf("%s at %s with %q: got %+v", wantCode, at, texts, rej.Fields)
	}
}

// terms are the terms of an agreement in USD in which hk buys from cn, proposed by c: stated prices unless change says
// otherwise, all goods, in force for the day.
func (c *icoCompany) terms(change func(*icoapi.ProposeAgreement)) icoapi.ProposeAgreement {
	cmd := icoapi.ProposeAgreement{IdempotencyKey: c.key(), CounterpartCompanyID: c.other, Side: c.side, Number: "ICA-2026-001", Currency: "USD", GroupCurrency: "USD",
		Price:      icoapi.PriceRule{Rule: icoapi.RuleStated, Digits: 4, Items: []icoapi.PriceItem{{SkuID: "sku.1", UnitID: "PCS", Amount: "6.7599"}}},
		TradeTerms: "FOB Shanghai, Incoterms 2020", PaymentDays: 30, NoticeDays: 0, ValidFrom: kernel.FormatTimestamp(time.Now().Add(-time.Hour)),
		ValidUntil: kernel.FormatTimestamp(time.Now().Add(365 * 24 * time.Hour)), DisclosesCost: true, EvidenceIDs: []string{"evidence"}}
	if change != nil {
		change(&cmd)
	}
	return cmd
}

func (c *icoCompany) propose(change func(*icoapi.ProposeAgreement)) icoapi.Receipt {
	c.t.Helper()
	r, err := c.c.ICO.ProposeAgreement(c.costing, c.terms(change))
	c.must(err)
	return r
}

func (c *icoCompany) agreement(id string) icoapi.AgreementView {
	c.t.Helper()
	v, err := c.c.ICO.GetAgreement(c.approver, id)
	c.must(err)
	return v
}

// signCmd signs the latest version of agreement id as c holds it.
func (c *icoCompany) signCmd(id string) icoapi.SignAgreement {
	c.t.Helper()
	v := c.agreement(id)
	last := v.Versions[len(v.Versions)-1]
	return icoapi.SignAgreement{IdempotencyKey: c.key(), AgreementID: id, Version: last.Version, ContentSHA256: last.ContentSHA256, ExpectedVersion: v.RowVersion}
}

func (c *icoCompany) sign(id string) icoapi.Receipt {
	c.t.Helper()
	r, err := c.c.ICO.SignAgreement(c.approver, c.signCmd(id))
	c.must(err)
	return r
}

// agreed is an agreement cn proposed that both companies signed, delivered to both.
func (x *icoWorld) agreed(change func(*icoapi.ProposeAgreement)) string {
	x.t.Helper()
	id := x.cn.propose(change).ObjectID
	x.carry()
	x.hk.sign(id)
	x.cn.sign(id)
	x.carry()
	for _, c := range x.companies() {
		if v := c.agreement(id); v.State != "signed" || v.InForceVersion != v.Versions[len(v.Versions)-1].Version {
			x.t.Fatalf("%s: agreement %+v", c.home, v)
		}
	}
	return id
}
