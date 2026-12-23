//go:build integration

package bootstrap_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ICO-INV-001, CN-M01: nothing crosses between two companies before each registered the other. A company that nobody
// asked learns nothing and holds nothing, whatever is said to it: not a row of ICO is written in it. What was said waits
// with the company that said it, refused with one reason that does not tell why, and goes the moment the other company
// registers. Another tenant's company of the same name is another company.
func TestNothingCrossesBeforeBothCompaniesRegistered(t *testing.T) {
	x := newIcoWorld(t)
	x.hk.ground()
	x.hk.letIn()
	// The same two companies in another tenant: there cn registered hk and its channel is let in.
	other := newIcoWorld(t)
	other.cn.ground()
	other.cn.letIn()
	other.cn.register(0)
	stranger := other.cn.icoFacts("company.B")

	r := once(x.hk, x.hk.admin, icoapi.CommandRegisterCounterpart, x.hk.c.ICO.RegisterCounterpart, x.hk.registerCmd(0),
		func(c *icoapi.RegisterCounterpart) { c.Side = icoapi.SideBoth })
	if r.Status != icoapi.RegistrationOpen || r.RowVersion != 1 || r.ObjectID != "company.B" {
		t.Fatalf("receipt %+v", r)
	}
	x.carry()
	const notOpen = "company.B has not registered company.A as an open counterpart, or its channel is not set up"
	refused := func(when string, attempts int64) icoapi.MessageView {
		t.Helper()
		m := x.hk.messages(icoapi.MessageListQuery{})
		if len(m) != 1 || m[0].State != "refused" || m[0].RefusalCode != icoapi.CodeCounterpartNotOpen || m[0].RefusalReason != notOpen || m[0].Attempts != attempts {
			t.Fatalf("%s: %+v", when, m)
		}
		x.hk.icoNothing("company.B", when)
		return m[0]
	}
	refused("cn does not know hk", 1)
	v := x.hk.counterpart()
	if v.Open || v.TheirState != "" || v.Waiting != 1 {
		t.Fatalf("registration %+v", v)
	}
	// Nothing else can be said to it either.
	_, err := x.hk.c.ICO.ProposeAgreement(x.hk.costing, x.hk.terms(nil))
	x.hk.refusal(err, icoapi.CodeCounterpartNotOpen, "/args/counterpart_company_id", "company.B has not registered this company yet")

	// cn lets the channel in, and still has not registered hk: the same answer.
	x.cn.letIn()
	m := x.hk.messages(icoapi.MessageListQuery{})[0]
	once(x.hk, x.hk.admin, icoapi.CommandResendMessage, x.hk.c.ICO.ResendMessage, x.hk.resendCmd(m), func(c *icoapi.ResendMessage) { c.MessageID = "another" })
	x.carry()
	refused("cn let the channel in", 2)

	// It registers hk: what waits goes, in both directions.
	x.cn.ground()
	x.cn.register(0)
	x.carry()
	for _, c := range x.companies() {
		v := c.counterpart()
		if !v.Open || v.State != icoapi.RegistrationOpen || v.TheirState != icoapi.RegistrationOpen || v.TheirSide == v.Side || v.Sent != 1 || v.Received != 1 || v.Waiting != 0 {
			t.Fatalf("%s: %+v", c.home, v)
		}
	}
	if again := other.cn.icoFacts("company.B"); len(again) != len(stranger) || again["incoming_message"] != 0 || other.cn.counterpart().TheirState != "" {
		t.Fatalf("another tenant's company.B: %v, before %v", again, stranger)
	}
}

// The channel gives each message to the other company once (ICO-INV-002): a crash after it was received and before it was
// marked delivered, an event relayed twice, two workers at the same time and another parcel under the ID change nothing the
// second time.
func TestAMessageIsReceivedOnce(t *testing.T) {
	x := newIcoWorld(t).grounded().registered()
	id := x.cn.propose(nil).ObjectID
	from, to := x.cn.channel(), x.hk.channel()

	// The worker dies between its two transactions: hk has the message, cn does not know.
	p, err := x.cn.c.ICO.Waiting(from, "company.A")
	x.cn.must(err)
	x.hk.must(x.hk.c.ICO.Deliver(to, *p))
	if m := x.cn.messages(icoapi.MessageListQuery{ObjectID: id}); len(m) != 1 || m[0].State != "sealed" || m[0].Attempts != 0 {
		t.Fatalf("cn after the crash: %+v", m)
	}
	received := x.hk.messages(icoapi.MessageListQuery{ObjectID: id})
	if len(received) != 1 || received[0].State != "received" || received[0].ContentSHA256 != p.SHA256 {
		t.Fatalf("hk after the crash: %+v", received)
	}
	held, version := x.hk.icoFacts("company.A"), x.hk.agreement(id).RowVersion
	unchanged := func(when string) {
		t.Helper()
		m := x.cn.messages(icoapi.MessageListQuery{ObjectID: id})
		if len(m) != 1 || m[0].State != "delivered" || m[0].Attempts != 1 {
			t.Fatalf("%s: cn has %+v", when, m)
		}
		if again := x.hk.icoFacts("company.A"); fmt.Sprint(again) != fmt.Sprint(held) || x.hk.agreement(id).RowVersion != version {
			t.Fatalf("%s: hk holds %v at version %d, before %v at %d", when, again, x.hk.agreement(id).RowVersion, held, version)
		}
	}
	events := x.relay.fresh(x.cn.scope("company.B"), icoapi.Source)
	if len(events) != 1 {
		t.Fatalf("events of the proposal: %+v", events)
	}
	held["audit_event"]++ // hk.agreement is an audited read
	for _, when := range []string{"the event is relayed", "it is relayed again"} {
		x.cn.must(x.relay.dispatcher.Publish(context.Background(), events[0]))
		unchanged(when)
		held["audit_event"]++
	}
	// Two more workers with the parcel in hand, at the same time.
	failed := make(chan error, 2)
	for range 2 {
		go func() { failed <- x.hk.c.ICO.Deliver(to, *p) }()
	}
	x.hk.must(errors.Join(<-failed, <-failed))
	unchanged("two workers deliver it again")

	// Another content under the ID of a message hk has is refused, and recorded.
	forged := *p
	forged.Content = strings.Replace(forged.Content, "ICA-2026-001", "ICA-2026-999", 1)
	sum := sha256.Sum256([]byte(forged.Content))
	forged.SHA256 = hex.EncodeToString(sum[:])
	x.hk.refusal(x.hk.c.ICO.Deliver(to, forged), icoapi.CodeMessageNotIntact, "/", "was received with another content")
	if a := x.hk.icoAudit("channel.receive", "rejected"); len(a) != 1 || a[0].Code != icoapi.CodeMessageNotIntact || a[0].ObjectID != p.MessageID || a[0].Actor.ID != icoapi.ChannelActorID {
		t.Fatalf("audit %+v", a)
	}
}

// Of two workers that offer a message hk does not have yet, one gives it and the other finds it there.
func TestTwoWorkersGiveAMessageOnce(t *testing.T) {
	x := newIcoWorld(t).grounded().registered()
	id := x.cn.propose(nil).ObjectID
	p, err := x.cn.c.ICO.Waiting(x.cn.channel(), "company.A")
	x.cn.must(err)
	failed := make(chan error, 4)
	for range cap(failed) {
		go func() { failed <- x.hk.c.ICO.Deliver(x.hk.channel(), *p) }()
	}
	for range cap(failed) {
		x.hk.must(<-failed)
	}
	if n := x.hk.count("company.A", "brant_ico.incoming_message"); n != 2 || x.hk.agreement(id).State != "proposed" {
		t.Fatalf("hk received %d messages", n)
	}
	x.carry()
}

// What the channel does not take (ICO-INV-002): a content that is not what was sealed, a message for another company, of
// another tenant or from a company this one does not know, and one that does not follow the last. Each is refused with its
// reason, recorded, shown to the company that sealed it, and changes nothing.
func TestTheChannelRefusesWhatWasNotSealedForIt(t *testing.T) {
	x := newIcoWorld(t).grounded().registered()
	foreign := newIcoWorld(t).grounded().registered()
	id := x.cn.propose(nil).ObjectID
	p, err := x.cn.c.ICO.Waiting(x.cn.channel(), "company.A")
	x.cn.must(err)
	to, before := x.hk.channel(), x.hk.icoFacts("company.A")
	rehash := func(content string) (string, string) {
		sum := sha256.Sum256([]byte(content))
		return content, hex.EncodeToString(sum[:])
	}
	for _, c := range []struct {
		what, code, text string
		change           func(content, sha, from *string)
	}{
		{"changed content", icoapi.CodeMessageNotIntact, "its SHA-256 is another", func(content, _, _ *string) { *content += " " }},
		{"no message at all", icoapi.CodeMessageNotIntact, "not a sealed message", func(content, sha, _ *string) { *content, *sha = rehash("{}") }},
		{"for another company", icoapi.CodeMessageNotIntact, "for another company", func(content, sha, _ *string) {
			*content, *sha = rehash(strings.Replace(*content, `"company.A"`, `"company.C"`, 1))
		}},
		{"sealed by another company", icoapi.CodeMessageNotIntact, "sealed by another company", func(content, sha, _ *string) {
			*content, *sha = rehash(strings.Replace(*content, `"from_company_id":"company.B"`, `"from_company_id":"company.C"`, 1))
		}},
		{"of another tenant", icoapi.CodeMessageNotIntact, "of another tenant", func(content, sha, _ *string) {
			*content, *sha = rehash(strings.Replace(*content, x.cn.tenant, foreign.cn.tenant, 1))
		}},
		{"not what it says it is", icoapi.CodeMessageNotIntact, "not what the message says it is", func(content, sha, _ *string) {
			*content, *sha = rehash(strings.Replace(*content, `"sequence":2`, `"sequence":3`, 1))
		}},
		{"from a company hk does not know", icoapi.CodeCounterpartNotOpen, "company.A has not registered company.C", func(_, _, from *string) { *from = "company.C" }},
	} {
		parcel := *p
		c.change(&parcel.Content, &parcel.SHA256, &parcel.From)
		if parcel == *p {
			t.Fatalf("%s: the case changes nothing", c.what)
		}
		x.hk.refusal(x.hk.c.ICO.Deliver(to, parcel), c.code, "/", c.text)
	}
	// The message as it is, in the other tenant's company.A, which has a company.B registered of its own.
	x.hk.refusal(foreign.hk.c.ICO.Deliver(foreign.hk.channel(), *p), icoapi.CodeMessageNotIntact, "/", "of another tenant")
	if n := foreign.hk.count("company.A", "brant_ico.incoming_message"); n != 1 {
		t.Fatalf("the other tenant's hk received %d messages", n)
	}
	before["audit_event"] += 6 // each refusal of a message of the registered company is recorded
	if after := x.hk.icoFacts("company.A"); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("hk holds %v, before %v", after, before)
	}

	// Someone with the database in hand changes what waits in cn: hk refuses it, and cn is shown it. Put right it goes.
	alter := func(from, to string) {
		x.cn.tamper("outgoing_message", fmt.Sprintf("UPDATE brant_ico.outgoing_message SET content = replace(content, '%s', '%s') WHERE message_id = '%s'",
			from, to, p.MessageID))
	}
	alter("ICA-2026-001", "ICA-2026-007")
	x.carry()
	m := x.cn.messages(icoapi.MessageListQuery{State: "refused"})
	if len(m) != 1 || m[0].RefusalCode != icoapi.CodeMessageNotIntact || !strings.Contains(m[0].RefusalReason, "its SHA-256 is another") || m[0].MessageID != p.MessageID {
		t.Fatalf("refused %+v", m)
	}
	// A refused message holds up those behind it.
	cmd := x.cn.registerCmd(1)
	x.cn.must2(x.cn.c.ICO.RegisterCounterpart(x.cn.admin, cmd))
	x.carry()
	if m = x.cn.messages(icoapi.MessageListQuery{Direction: "out"}); len(m) != 3 || m[0].State == "delivered" || x.cn.counterpart().Waiting != 2 {
		t.Fatalf("behind the refused message: %+v", m)
	}
	alter("ICA-2026-007", "ICA-2026-001")
	x.cn.must2(x.cn.c.ICO.ResendMessage(x.cn.admin, x.cn.resendCmd(x.cn.messages(icoapi.MessageListQuery{State: "refused"})[0])))
	x.carry()
	if v := x.hk.agreement(id); v.State != "proposed" || x.cn.counterpart().Waiting != 0 {
		t.Fatalf("put right: %+v, %d wait", v, x.cn.counterpart().Waiting)
	}

	// A message that is lost on the way is not skipped: the next one is refused until the lost one is there.
	x.cn.propose(func(c *icoapi.ProposeAgreement) { c.Number = "ICA-LOST" })
	x.cn.propose(func(c *icoapi.ProposeAgreement) { c.Number = "ICA-NEXT" })
	lost, err := x.cn.c.ICO.Waiting(x.cn.channel(), "company.A")
	x.cn.must(err)
	x.cn.must(x.cn.c.ICO.Settle(x.cn.channel(), *lost, nil))
	next, err := x.cn.c.ICO.Waiting(x.cn.channel(), "company.A")
	x.cn.must(err)
	x.hk.refusal(x.hk.c.ICO.Deliver(to, *next), icoapi.CodeMessageOutOfOrder, "/", "Message 5 of company.B does not follow message 3")
	x.hk.must(x.hk.c.ICO.Deliver(to, *lost))
	x.hk.must(x.hk.c.ICO.Deliver(to, *next))
}

// A closed registration stops both directions, whatever is under way; the closing itself is told. What waits goes when it is
// opened again (ICO-INV-001).
func TestAClosedRegistrationStopsTheChannel(t *testing.T) {
	x := newIcoWorld(t).grounded().registered()
	id := x.cn.propose(nil).ObjectID // sealed before hk closes
	once(x.hk, x.hk.admin, icoapi.CommandCloseCounterpart, x.hk.c.ICO.CloseCounterpart, icoapi.CloseCounterpart{IdempotencyKey: x.hk.key(),
		CounterpartCompanyID: "company.B", Reason: "年度复核前暂停", ExpectedVersion: 1}, func(c *icoapi.CloseCounterpart) { c.Reason = "其他" })
	for range 2 { // hk's closing arrives after cn's proposal was refused, or before
		x.carry()
	}
	if m := x.cn.messages(icoapi.MessageListQuery{ObjectID: id}); m[0].State != "refused" || m[0].RefusalCode != icoapi.CodeCounterpartNotOpen {
		t.Fatalf("cn's proposal %+v", m)
	}
	if v := x.cn.counterpart(); v.Open || v.State != "open" || v.TheirState != "closed" {
		t.Fatalf("cn %+v", v)
	}
	_, err := x.cn.c.ICO.ProposeAgreement(x.cn.costing, x.cn.terms(nil))
	x.cn.refusal(err, icoapi.CodeCounterpartNotOpen, "/args/counterpart_company_id", "company.A closed its registration of this company")
	_, err = x.hk.c.ICO.ProposeAgreement(x.hk.costing, x.hk.terms(nil))
	x.hk.refusal(err, icoapi.CodeCounterpartNotOpen, "/args/counterpart_company_id", "This company closed the registration of company.B")
	_, err = x.hk.c.ICO.CloseCounterpart(x.hk.admin, icoapi.CloseCounterpart{IdempotencyKey: x.hk.key(), CounterpartCompanyID: "company.B", Reason: "再次关闭", ExpectedVersion: 2})
	x.hk.refusal(err, kernel.CodeInvalidState, "/args/counterpart_company_id", "The registration is closed")

	x.hk.register(2)
	x.carry()
	if v := x.hk.agreement(id); v.State != "proposed" || !x.cn.counterpart().Open || !x.hk.counterpart().Open {
		t.Fatalf("opened again: %+v", v)
	}
	h := x.hk.counterpart().History
	if len(h) != 3 || h[1].State != "closed" || h[1].Reason != "年度复核前暂停" || h[2].State != "open" || h[2].By.ID != "administrator.A" {
		t.Fatalf("history %+v", h)
	}
}

// grounded gives both companies what ICO reads of their other contexts.
func (x *icoWorld) grounded() *icoWorld {
	x.t.Helper()
	x.hk.ground()
	x.cn.ground()
	return x
}

// channel is the request context of system:ico.channel in the company.
func (c *icoCompany) channel() context.Context {
	c.t.Helper()
	ctx, err := identity.WithPrincipal(context.Background(), identity.Principal{Actor: actorRef("system", icoapi.ChannelActorID), Scope: c.scope(c.home)})
	c.must(err)
	return ctx
}

func (c *icoCompany) resendCmd(m icoapi.MessageView) icoapi.ResendMessage {
	return icoapi.ResendMessage{IdempotencyKey: c.key(), MessageID: m.MessageID, ExpectedVersion: m.RowVersion}
}

func (c *icoCompany) must2(_ icoapi.Receipt, err error) {
	c.t.Helper()
	c.must(err)
}

// icoAudit returns ICO's audit entries of command with outcome in the company, latest first.
func (c *icoCompany) icoAudit(command, outcome string) []kernel.AuditEntry {
	c.t.Helper()
	p, err := c.c.ICO.AuditPage(c.admin, kernel.AuditQuery{Command: command, Outcomes: []string{outcome}, Limit: kernel.MaxListPage})
	c.must(err)
	return p.Entries
}

// tamper runs sql in the company's scope as the schema's owner with table's guards lifted for it alone: what someone with
// the database in hand could do.
func (c *icoCompany) tamper(table, sql string) {
	c.t.Helper()
	ctx := context.Background()
	tx, err := migratorOf(c.t).Begin(ctx)
	c.must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)", c.tenant, c.home)
	c.must(err)
	for _, statement := range []string{"ALTER TABLE brant_ico." + table + " DISABLE TRIGGER USER", sql, "ALTER TABLE brant_ico." + table + " ENABLE TRIGGER USER"} {
		_, err = tx.Exec(ctx, statement)
		c.must(err)
	}
	c.must(tx.Commit(ctx))
}
