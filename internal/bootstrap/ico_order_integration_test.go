//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// icoCommands are the commands of ICO, each with the permission of its name; only people run them.
var icoCommands = []string{icoapi.CommandRegisterCounterpart, icoapi.CommandCloseCounterpart, icoapi.CommandProposeAgreement, icoapi.CommandSignAgreement,
	icoapi.CommandDeclineAgreement, icoapi.CommandEndAgreement, icoapi.CommandPlaceOrder, icoapi.CommandAcceptOrder, icoapi.CommandDeclineOrder,
	icoapi.CommandCancelOrder, icoapi.CommandBindOrder, icoapi.CommandBindCommitments, icoapi.CommandStateSettlement, icoapi.CommandAcceptDifference,
	icoapi.CommandResendMessage}

// icoReads are what a person reads of the other contexts when running a command of ICO.
var icoReads = []string{icoapi.PermissionRead, "evd.read", "pty.read", "pol.read", "trd.read", "pur.read", "ful.read", "stl.read"}

// with gives the human id in the company the commands named, with the reads they need, and returns the request context.
func (c *icoCompany) with(id string, commands ...string) context.Context {
	c.t.Helper()
	return c.provision(bootstrap.Grant{Scope: c.scope(c.home), Actor: actorRef("human", id), Permissions: append(slices.Clone(commands), icoReads...), DataScope: "company"})
}

// once runs cmd, the command name, as who and proves of it what holds of every command of ICO: an AI actor that has every
// permission, a person who has every other one and a person who has it but works on their own data only are refused and
// change nothing; the same request again is answered with the receipt it got and changes nothing; another content under its
// key (cmd as other makes it) is refused; and a caller who lost the answer learns it without executing anything.
func once[C icoapi.Command](c *icoCompany, who context.Context, name string, run func(context.Context, C) (icoapi.Receipt, error), cmd C, other func(*C)) icoapi.Receipt {
	c.t.Helper()
	facts := func() string {
		c.t.Helper()
		f := c.icoFacts(c.home)
		delete(f, "audit_event")
		return fmt.Sprint(f)
	}
	before := facts()
	agent := c.provision(bootstrap.Grant{Scope: c.scope(c.home), Actor: actorRef("ai", "agent.ico"), Permissions: append(slices.Clone(icoCommands), icoReads...),
		DataScope: "company"})
	_, err := run(agent, cmd)
	c.want(err, kernel.CodePermissionDenied)
	_, err = run(c.with("everything.but", slices.DeleteFunc(slices.Clone(icoCommands), func(s string) bool { return s == name })...), cmd)
	c.want(err, kernel.CodePermissionDenied)
	_, err = run(c.provision(bootstrap.Grant{Scope: c.scope(c.home), Actor: actorRef("human", "own.data"), Permissions: append([]string{name}, icoReads...), DataScope: "own",
		Team: "trade"}), cmd)
	if r, refused := kernel.AsRejection(err); !refused || r.Code != kernel.CodeNotFound && r.Code != kernel.CodePermissionDenied {
		c.t.Fatalf("%s by a person of their own data only: %v", name, err)
	}
	if after := facts(); after != before {
		c.t.Fatalf("%s refused changed %s to %s", name, before, after)
	}
	if rec, err := c.c.ICO.Reconcile(who, cmd); err != nil || rec.State != kernel.ReconcileNotCommitted {
		c.t.Fatalf("%s before it ran: %+v %v", name, rec, err)
	}
	r, err := run(who, cmd)
	if err != nil || r.Replayed {
		c.t.Fatalf("%s: %+v %v", name, r, err)
	}
	done := facts()
	again, err := run(who, cmd)
	again.Replayed = !again.Replayed
	if err != nil || again != r {
		c.t.Fatalf("%s again: %+v %v, first %+v", name, again, err, r)
	}
	changed := cmd
	other(&changed)
	_, err = run(who, changed)
	c.want(err, kernel.CodeIdempotencyPayloadConflict)
	if rec, err := c.c.ICO.Reconcile(who, cmd); err != nil || rec.State != kernel.ReconcileCommitted || rec.Receipt == nil || rec.Receipt.ActionID != r.ActionID ||
		rec.ObjectID != r.ObjectID {
		c.t.Fatalf("%s reconciled: %+v %v", name, rec, err)
	}
	if rec, err := c.c.ICO.Reconcile(who, changed); err != nil || rec.State != kernel.ReconcilePayloadConflict {
		c.t.Fatalf("%s with another content reconciled: %+v %v", name, rec, err)
	}
	if after := facts(); after != done {
		c.t.Fatalf("%s again changed %s to %s", name, done, after)
	}
	return r
}

func (c *icoCompany) order(id string) icoapi.InternalOrderView {
	c.t.Helper()
	v, err := c.c.ICO.GetOrder(c.purchaser, id)
	c.must(err)
	return v
}

// orderText is an internal order as both companies hold it, or fails the test when they do not hold the same: its state,
// the version in force and the one that waits, and of each version its quantities with the answer.
func (x *icoWorld) orderText(id string) string {
	x.t.Helper()
	of := func(v icoapi.InternalOrderView) string {
		out := fmt.Sprintf("%s %d %d", v.State, v.CurrentVersion, v.WaitingVersion)
		for _, one := range v.Versions {
			text := "cancels"
			if !one.Cancels {
				text = ""
				for _, l := range one.Lines {
					text += l.LineID + ":" + l.Quantity + "@" + l.UnitPrice
				}
			}
			switch {
			case one.Answer == nil:
				text += "?"
			case one.Answer.Accepted:
				text += "+"
			default:
				text += "-"
			}
			out += " " + text
		}
		return out
	}
	a, b := x.hk.order(id), x.cn.order(id)
	if of(a) != of(b) || a.Versions[len(a.Versions)-1].ContentSHA256 != b.Versions[len(b.Versions)-1].ContentSHA256 {
		x.t.Fatalf("the two copies differ: %s, %s", of(a), of(b))
	}
	return of(a)
}

// placement is what the read before an internal order says of the buyer's export order: its status, the currency and
// version of the terms and why nothing can be placed; of each line the quantity less what other internal orders hold, the
// unit price and the amount of what is open or why there is none, and what was delivered.
func (c *icoCompany) placement(q icoapi.PlacementQuery) string {
	c.t.Helper()
	v, err := c.c.ICO.GetPlacement(c.purchaser, q)
	c.must(err)
	why := func(r *icoapi.Refusal) string {
		if r == nil {
			return ""
		}
		return fmt.Sprintf(" (%s %s: %s)", r.Code, r.Path, r.Reason)
	}
	out := v.OrderStatus
	if v.AgreementID != "" {
		out += fmt.Sprintf(" %s v%d", v.Currency, v.AgreementVersion)
	}
	out += why(v.Refusal)
	for _, l := range v.Lines {
		out += fmt.Sprintf("; %s %s-%s=%s", l.LineID, l.Quantity, l.HeldElsewhere, l.Open)
		if l.UnitPrice != "" {
			out += fmt.Sprintf(" @%s %s", l.UnitPrice, l.AmountMinor)
		}
		if l.Delivered != "" {
			out += " delivered " + l.Delivered
		}
		out += why(l.Refusal)
	}
	return out
}

// ICO-INV-005: an internal order takes lines of the buyer's own active export order, at most what no other internal order
// holds of them, at the price the server finds. What is placed holds its quantity before it is answered; what is declined or
// cancelled gives it back. Of two placements that race for the same open quantity one is refused. Each change is a version
// that the other company accepts, by another person; until then the version before stays in force. Cancelling needs both.
// Before each step the read says how much the step can take, at which price, and what it would be refused with.
func TestInternalOrdersTakeWhatTheExportOrderHasOpen(t *testing.T) {
	x := newIcoTrade(t)
	hk, cn := x.hk, x.cn
	ico := hk.c.ICO
	external := &s5scDeal{id: "hk", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"L1", "ST01.red.S", "24", "8.05", "5.00"},
		{"L2", "ST01.red.M", "36", "8.00", "5.00"}}}
	hk.sells(external)
	draft := &s5scDeal{id: "draft", consignee: "cons.de", freight: "10.00", lines: external.lines[:1]}
	hk.s.form(draft)
	x.carry()
	agreement := x.agreed(func(c *icoapi.ProposeAgreement) {
		c.SkuIDs = []string{"ST01.red.S"}
		c.Price = icoapi.PriceRule{Rule: icoapi.RuleStated, Digits: 2, Items: []icoapi.PriceItem{{SkuID: "ST01.red.S", UnitID: "PCS", Amount: "5.01"}}}
	})
	place := func(line, quantity string) icoapi.PlaceOrder {
		return icoapi.PlaceOrder{IdempotencyKey: hk.key(), AgreementID: agreement, OrderID: external.order(), Lines: []icoapi.PlacedLine{{OrderLineID: line, Quantity: quantity}}}
	}
	next := func(id, quantity string) icoapi.PlaceOrder {
		cmd := place("L1", quantity)
		cmd.InternalOrderID, cmd.ExpectedVersion = id, hk.order(id).RowVersion
		return cmd
	}
	refused := func(cmd icoapi.PlaceOrder, code, path string, texts ...string) {
		t.Helper()
		_, err := ico.PlaceOrder(hk.purchaser, cmd)
		hk.refusal(err, code, path, texts...)
	}
	accept := func(id string) icoapi.AcceptOrder {
		v := cn.order(id)
		return icoapi.AcceptOrder{IdempotencyKey: cn.key(), InternalOrderID: id, Version: v.WaitingVersion, ExpectedVersion: v.RowVersion}
	}
	want := func(id, text string) {
		t.Helper()
		x.carry()
		if got := x.orderText(id); got != text {
			t.Fatalf("internal order: %s, want %s", got, text)
		}
	}

	open := func(q icoapi.PlacementQuery, text string) {
		t.Helper()
		if got := hk.placement(q); got != text {
			t.Fatalf("the placement read of %+v:\n%s, want\n%s", q, got, text)
		}
	}
	under := icoapi.PlacementQuery{OrderID: external.order(), AgreementID: agreement}
	of := func(id string) icoapi.PlacementQuery {
		return icoapi.PlacementQuery{OrderID: external.order(), InternalOrderID: id}
	}
	unknown := func(c *icoCompany, q icoapi.PlacementQuery, code, path string) {
		t.Helper()
		_, err := ico.GetPlacement(c.purchaser, q)
		c.refusal(err, code, path)
	}
	const medium = "L2 36-0=36 (AGREEMENT_NOT_IN_FORCE /args/lines: The agreement does not cover SKU ST01.red.M)"
	open(icoapi.PlacementQuery{OrderID: external.order()}, "active; L1 24-0=24; L2 36-0=36")
	open(under, "active USD v1; L1 24-0=24 @5.01 12024; "+medium)
	open(icoapi.PlacementQuery{OrderID: draft.order(), AgreementID: agreement}, "draft USD v1 (ORDER_NOT_ACTIVE /args/order_id: ORDER_NOT_ACTIVE); L1 24-0=0 @5.01 0")
	unknown(hk, icoapi.PlacementQuery{OrderID: "order.none", AgreementID: agreement}, kernel.CodeNotFound, "/id")
	unknown(hk, icoapi.PlacementQuery{OrderID: external.order(), AgreementID: "ica.none"}, kernel.CodeNotFound, "/agreement_id")
	unknown(hk, of("ico.none"), kernel.CodeNotFound, "/internal_order_id")
	unknown(cn, under, kernel.CodeNotFound, "/id") // the other company's export order

	// What is not an internal order of this export order under this agreement.
	refused(place("L2", "1"), icoapi.CodeAgreementNotInForce, "/args/lines/0/order_line_id", "The agreement does not cover SKU ST01.red.M")
	refused(place("L9", "1"), kernel.CodeReferenceInvalid, "/args/lines/0/order_line_id", "The export order has no line L9")
	refused(place("L1", "25"), icoapi.CodeInternalQuantity, "/args/lines/0/quantity", "Line L1 sells 24, other internal orders hold 0: 24 is open, not 25")
	wrong := place("L1", "1")
	wrong.OrderID = draft.order()
	refused(wrong, trdapi.CodeOrderNotActive, "/args/order_id")
	wrong.OrderID = "order.none"
	refused(wrong, kernel.CodeReferenceInvalid, "/args/order_id", "No such export order")
	_, err := ico.PlaceOrder(cn.purchaser, place("L1", "1"))
	cn.refusal(err, kernel.CodeInvalidState, "/args/agreement_id", "The buying company places internal orders, and this company sells under the agreement")

	// The first two placements on the export order at the same time, each for 14 of the 24.
	type outcome struct {
		icoapi.Receipt
		err error
	}
	race := make(chan outcome, 2)
	for range cap(race) {
		cmd := place("L1", "14")
		go func() {
			r, err := ico.PlaceOrder(hk.purchaser, cmd)
			race <- outcome{r, err}
		}()
	}
	won, lost := <-race, <-race
	if won.err != nil {
		won, lost = lost, won
	}
	hk.must(won.err)
	hk.refusal(lost.err, icoapi.CodeInternalQuantity, "/args/lines/0/quantity", "Line L1 sells 24, other internal orders hold 14: 10 is open, not 14")
	second := won.ObjectID
	want(second, "placed 0 1 L1:14@5.01?")
	open(under, "active USD v1; L1 24-14=10 @5.01 5010; "+medium)
	open(of(second), "active USD v1; L1 24-0=24 @5.01 12024; "+medium)

	// The other 10. What is placed is held before cn has answered.
	first := once(hk, hk.purchaser, icoapi.CommandPlaceOrder, ico.PlaceOrder, place("L1", "10"), func(c *icoapi.PlaceOrder) {
		c.Lines = []icoapi.PlacedLine{{OrderLineID: "L1", Quantity: "9"}}
	}).ObjectID
	want(first, "placed 0 1 L1:10@5.01?")
	refused(place("L1", "1"), icoapi.CodeInternalQuantity, "/args/lines/0/quantity", "Line L1 sells 24, other internal orders hold 24: 0 is open, not 1")

	// cn accepts the first, by someone who did not place it, and declines the second, whose 14 are open again.
	_, err = ico.AcceptOrder(cn.with("purchaser.A", icoapi.CommandAcceptOrder), accept(first))
	cn.refusal(err, icoapi.CodeIndependentReviewNeeded, "/", "Who placed the version does not answer it")
	_, err = ico.AcceptOrder(hk.reviewer, accept(first))
	hk.refusal(err, kernel.CodeInvalidState, "/args/internal_order_id")
	once(cn, cn.reviewer, icoapi.CommandAcceptOrder, ico.AcceptOrder, accept(first), func(c *icoapi.AcceptOrder) { c.Version++ })
	want(first, "accepted 1 0 L1:10@5.01+")
	once(cn, cn.reviewer, icoapi.CommandDeclineOrder, ico.DeclineOrder, icoapi.DeclineOrder{IdempotencyKey: cn.key(), InternalOrderID: second, Version: 1,
		Reason: "产能不足", ExpectedVersion: cn.order(second).RowVersion}, func(c *icoapi.DeclineOrder) { c.Reason = "其他" })
	want(second, "declined 0 0 L1:14@5.01-")
	open(under, "active USD v1; L1 24-10=14 @5.01 7014; "+medium)
	unknown(hk, icoapi.PlacementQuery{OrderID: draft.order(), InternalOrderID: second}, kernel.CodeInvalidKnownValue, "/internal_order_id")
	unknown(hk, icoapi.PlacementQuery{OrderID: external.order(), AgreementID: "ica.other", InternalOrderID: second}, kernel.CodeInvalidKnownValue, "/agreement_id")
	hk.must2(ico.PlaceOrder(hk.purchaser, next(second, "12")))
	want(second, "placed 0 2 L1:14@5.01- L1:12@5.01?")
	cn.must2(ico.AcceptOrder(cn.reviewer, accept(second)))
	want(second, "accepted 2 0 L1:14@5.01- L1:12@5.01+")

	// A change is a version: 12 of the first instead of 10, all that is left. Until cn answers, 10 stay in force and 12 are
	// held. It declines; the next version is accepted.
	open(of(first), "active USD v1; L1 24-12=12 @5.01 6012; "+medium)
	refused(next(first, "13"), icoapi.CodeInternalQuantity, "/args/lines/0/quantity", "Line L1 sells 24, other internal orders hold 12: 12 is open, not 13")
	stale := next(first, "12")
	stale.ExpectedVersion--
	refused(stale, kernel.CodeVersionConflict, "/args/expected_version")
	hk.must2(ico.PlaceOrder(hk.purchaser, next(first, "12")))
	want(first, "accepted 1 2 L1:10@5.01+ L1:12@5.01?")
	refused(next(second, "13"), icoapi.CodeInternalQuantity, "/args/lines/0/quantity", "other internal orders hold 12: 12 is open, not 13")
	cn.must2(ico.DeclineOrder(cn.reviewer, icoapi.DeclineOrder{IdempotencyKey: cn.key(), InternalOrderID: first, Version: 2, Reason: "交期来不及",
		ExpectedVersion: cn.order(first).RowVersion}))
	want(first, "accepted 1 0 L1:10@5.01+ L1:12@5.01-")
	hk.must2(ico.PlaceOrder(hk.purchaser, next(first, "9")))
	// cn does not know the version before the channel brought it.
	_, err = ico.AcceptOrder(cn.reviewer, icoapi.AcceptOrder{IdempotencyKey: cn.key(), InternalOrderID: first, Version: 3, ExpectedVersion: cn.order(first).RowVersion})
	cn.refusal(err, kernel.CodeInvalidState, "/args/version", "The internal order has no such version")
	want(first, "accepted 1 3 L1:10@5.01+ L1:12@5.01- L1:9@5.01?")
	cn.must2(ico.AcceptOrder(cn.reviewer, accept(first)))
	want(first, "accepted 3 0 L1:10@5.01+ L1:12@5.01- L1:9@5.01+")

	// The buyer cancels with a version that the seller accepts; the seller asks and the buyer's cancellation is its consent,
	// by another person. Then nothing more is done to it, and its goods are open.
	cancel := func(c *icoCompany, id string) icoapi.CancelOrder {
		return icoapi.CancelOrder{IdempotencyKey: c.key(), InternalOrderID: id, Reason: "客户取消", ExpectedVersion: c.order(id).RowVersion}
	}
	once(hk, hk.purchaser, icoapi.CommandCancelOrder, ico.CancelOrder, cancel(hk, first), func(c *icoapi.CancelOrder) { c.Reason = "其他" })
	want(first, "accepted 3 4 L1:10@5.01+ L1:12@5.01- L1:9@5.01+ cancels?")
	_, err = ico.CancelOrder(hk.purchaser, cancel(hk, first))
	hk.refusal(err, kernel.CodeInvalidState, "/args/internal_order_id", "The cancellation waits for the selling company")
	cn.must2(ico.AcceptOrder(cn.reviewer, accept(first)))
	want(first, "cancelled 4 0 L1:10@5.01+ L1:12@5.01- L1:9@5.01+ cancels+")
	refused(next(first, "1"), kernel.CodeInvalidState, "/args/internal_order_id", "The internal order is cancelled")
	open(of(first), "active USD v1 (INVALID_STATE /args/internal_order_id: The internal order is cancelled); L1 24-12=12 @5.01 6012; "+medium)

	cn.must2(ico.CancelOrder(cn.reviewer, cancel(cn, second)))
	x.carry()
	if v := hk.order(second); v.CancelRequested == nil || v.CancelRequested.By.Actor.ID != "order.reviewer.B" || v.State != "accepted" ||
		v.SettlementState != "awaiting" {
		t.Fatalf("asked to cancel: %+v", v)
	}
	_, err = ico.CancelOrder(hk.with("order.reviewer.B", icoapi.CommandCancelOrder), cancel(hk, second))
	hk.refusal(err, icoapi.CodeIndependentReviewNeeded, "/", "Two different people cancel an internal order")
	hk.must2(ico.CancelOrder(hk.reviewer, cancel(hk, second)))
	want(second, "cancelled 3 0 L1:14@5.01- L1:12@5.01+ cancels+")
	for _, c := range x.companies() { // nothing is left to settle, and there is no margin
		settlements, err := ico.ListSettlements(c.treasury, icoapi.SettlementListQuery{})
		c.must(err)
		margins, err := ico.ListGroupMargins(c.treasury, icoapi.GroupMarginListQuery{})
		c.must(err)
		if v := c.order(second); v.SettlementState != "" || len(settlements.Settlements) != 0 || len(margins.Margins) != 0 || len(margins.Totals) != 0 {
			t.Fatalf("%s after the cancellations: %+v, %+v, %+v", c.home, v, settlements, margins)
		}
		_, err = ico.GetSettlement(c.treasury, second)
		c.want(err, kernel.CodeNotFound)
		_, err = ico.GetGroupMargin(c.treasury, second)
		c.want(err, kernel.CodeNotFound)
	}
	third, err := ico.PlaceOrder(hk.purchaser, place("L1", "24"))
	hk.must(err)
	want(third.ObjectID, "placed 0 1 L1:24@5.01?")
	open(under, "active USD v1; L1 24-24=0 @5.01 0; "+medium)
	// Of an agreement that has ended the read says so, and still what is open; what was placed under it keeps its terms.
	hk.must2(ico.EndAgreement(hk.approver, icoapi.EndAgreement{IdempotencyKey: hk.key(), AgreementID: agreement, EndsAt: kernel.FormatTimestamp(kernel.Instant(time.Now().Add(time.Second))),
		Reason: "调整交易结构", ExpectedVersion: hk.agreement(agreement).RowVersion}))
	time.Sleep(1100 * time.Millisecond)
	open(under, "active  v0 (AGREEMENT_NOT_IN_FORCE /args/agreement_id: No version signed by both companies is in force now); L1 24-24=0; L2 36-0=36")
	open(of(third.ObjectID), "active USD v1; L1 24-0=24 @5.01 12024; "+medium)

	// Who did what stands in both companies' audit trails, each with its own people.
	for _, c := range []struct {
		*icoCompany
		command string
		n       int
		by      string
	}{{hk, icoapi.CommandPlaceOrder, 6, "purchaser.A"}, {cn, icoapi.CommandAcceptOrder, 4, "order.reviewer.B"}} {
		a := c.icoAudit(c.command, "succeeded")
		if len(a) != c.n || slices.ContainsFunc(a, func(e kernel.AuditEntry) bool { return e.Actor.ID != c.by }) {
			t.Fatalf("%s: %d %s in the audit trail, %+v", c.home, len(a), c.command, a)
		}
	}
}
