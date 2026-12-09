//go:build integration

package bootstrap_test

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The formal numbers of a sales order and of a contract amendment (S7-12 batch 1; numbering design
// chapter 02, rows 3 and 4). order.activate has POL issue the order's own number (document type
// order, business reference the order ID) before TRD's transaction; order.document.generate numbers
// the sales contract for the same reference, so the order and its S/C carry one number, whichever
// command runs first. order.amendment.apply numbers the amendment.

var orderSeq = polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "order.seq", Revision: 1}

func orderNumber(n int) string {
	return "SC-" + shanghaiYear() + "-" + strings.Repeat("0", 4) + string(rune('0'+n))
}

// summaryOf returns order id's row of the order list.
func (q *trdWorld) summaryOf(id string, query trdapi.OrderListQuery) (trdapi.OrderSummary, bool) {
	q.t.Helper()
	page, err := q.c.TRD.ListOrders(q.author, query)
	q.must(err)
	for _, o := range page.Orders {
		if o.OrderID == id {
			return o, true
		}
	}
	return trdapi.OrderSummary{}, false
}

// orderNumbers is how many numbers of document type order POL issued in company.A.
func (q *trdWorld) orderNumbers() (n int) {
	q.t.Helper()
	q.must(q.execScan("company.A", `SELECT count(*) FROM brant_pol.issued_number WHERE document_type = 'order'`, &n))
	return n
}

// An activated order has a number of its own, which is not the number of the quote it converts:
// the read by ID and the list show both under names that say which is which, the list finds the
// order by its own number, the event of the activation carries it beside the quote's, and POL
// holds it for the order ID. A draft has none. The same activation sent again is a replay. The
// sales contract generated afterwards carries the order's number and issues none; the proforma
// invoice has a number of its own.
func TestAnActivatedOrderTakesItsOwnNumber(t *testing.T) {
	d := newDocWorld(t, true)
	o := d.legalDraftOrder("quote.n1")
	id := o.ObjectID
	draft := d.getOrder(id)
	quoteNumber := draft.QuoteNumber
	if draft.OrderNumber != "" || !strings.HasPrefix(quoteNumber, "QT-") || draft.Number != quoteNumber {
		t.Fatalf("a draft order: its number %q, the quote's %q (as number: %q)", draft.OrderNumber, quoteNumber, draft.Number)
	}
	if row, ok := d.summaryOf(id, trdapi.OrderListQuery{}); !ok || row.OrderNumber != "" || row.QuoteNumber != quoteNumber || row.Number != quoteNumber {
		t.Fatalf("a draft order in the list: %+v", row)
	}
	rvw := d.reviewed(o, "review.n1")
	cmd := d.activateOrderCmd(id, rvw.RowVersion, "review.n1")
	act, err := d.c.TRD.ActivateOrder(d.author, cmd)
	d.must(err)
	want := orderNumber(1)
	v := d.getOrder(id)
	if v.OrderNumber != want || v.QuoteNumber != quoteNumber || v.Number != quoteNumber || v.Status != trdapi.OrderActive {
		t.Fatalf("the active order: its number %q (want %s), the quote's %q and %q, %s", v.OrderNumber, want, v.QuoteNumber, v.Number, v.Status)
	}
	// The list: both numbers, and the order found by its own.
	if row, ok := d.summaryOf(id, trdapi.OrderListQuery{}); !ok || row.OrderNumber != want || row.QuoteNumber != quoteNumber || row.Number != quoteNumber {
		t.Fatalf("the list: %+v", row)
	}
	if row, ok := d.summaryOf(id, trdapi.OrderListQuery{OrderNumber: want}); !ok || row.OrderNumber != want {
		t.Fatalf("the list by the order's number: %+v", row)
	}
	if page, err := d.c.TRD.ListOrders(d.author, trdapi.OrderListQuery{OrderNumber: quoteNumber}); err != nil || len(page.Orders) != 0 {
		t.Fatalf("the list by the quote's number as an order's: %+v, %v", page, err)
	}
	if _, err = d.c.TRD.ListOrders(d.author, trdapi.OrderListQuery{OrderNumber: "sc 1"}); code(err) != kernel.CodeSchemaInvalid || path(err) != "/order_number" {
		t.Fatalf("the list by something that is no number: %v", err)
	}
	// The event: number is the quote's, as it always was; order_number is the order's own.
	events := d.eventsOf(trdapi.EventOrderActivated)
	if len(events) != 1 || events[0].Payload["order_number"] != want || events[0].Payload["number"] != quoteNumber {
		t.Fatalf("OrderActivated: %+v", events)
	}
	// POL's record: for the order ID, from the sequence in force for orders, by the activating human.
	issued := d.issuedFor(d.author, polapi.DocumentTypeOrder, id)
	if len(issued) != 1 || issued[0].Number != want || issued[0].Sequence != orderSeq || issued[0].IssuedBy.Kind != kernel.ActorHuman {
		t.Fatalf("POL's record: %+v", issued)
	}
	if again, err := d.c.TRD.ActivateOrder(d.author, cmd); err != nil || !again.Replayed || again.RowVersion != act.RowVersion || d.orderNumbers() != 1 {
		t.Fatalf("the replay: %+v, %v, %d numbers", again, err, d.orderNumbers())
	}
	// One sales order, one number: the S/C carries it and nothing more is issued for it.
	sc, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(id, 1, v.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq))
	d.must(err)
	pi, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(id, 1, v.OrderHash, trdapi.DocumentProformaInvoice, d.pi, d.piSeq))
	d.must(err)
	after := d.getOrder(id)
	if sc.Number != want || !strings.HasPrefix(pi.Number, "PI-") || d.orderNumbers() != 1 || after.OrderNumber != want || after.RowVersion != v.RowVersion {
		t.Fatalf("the S/C %q and the PI %q of order %q (%d order numbers)", sc.Number, pi.Number, after.OrderNumber, d.orderNumbers())
	}
	for _, doc := range after.Documents {
		if (doc.DocumentKind == trdapi.DocumentSalesContract) != (doc.Number == after.OrderNumber) {
			t.Fatalf("the documents of order %s: %+v", after.OrderNumber, after.Documents)
		}
	}
}

// The sales contract generated first: the number POL issues for it is the order's own, and the
// order shows it from then on — as a draft, without its row version moving — and is activated with
// it. Nothing is issued twice, and the next order takes the next number.
func TestTheSalesContractGeneratedFirstGivesTheOrderItsNumber(t *testing.T) {
	d := newDocWorld(t, true)
	o := d.legalDraftOrder("quote.n2")
	id := o.ObjectID
	before := d.getOrder(id)
	sc, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(id, 1, before.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq))
	d.must(err)
	draft := d.getOrder(id)
	if sc.Number != orderNumber(1) || draft.OrderNumber != sc.Number || draft.Status != trdapi.OrderDraft || draft.RowVersion != before.RowVersion {
		t.Fatalf("the draft after its S/C %q: number %q, %s, row version %d (was %d)", sc.Number, draft.OrderNumber, draft.Status, draft.RowVersion,
			before.RowVersion)
	}
	if row, ok := d.summaryOf(id, trdapi.OrderListQuery{OrderNumber: sc.Number}); !ok || row.Status != trdapi.OrderDraft {
		t.Fatalf("the draft in the list by its number: %+v", row)
	}
	rvw := d.reviewed(o, "review.n2")
	_, err = d.c.TRD.ActivateOrder(d.author, d.activateOrderCmd(id, rvw.RowVersion, "review.n2"))
	d.must(err)
	events := d.eventsOf(trdapi.EventOrderActivated)
	if v := d.getOrder(id); v.OrderNumber != sc.Number || v.Status != trdapi.OrderActive || d.orderNumbers() != 1 || len(events) != 1 ||
		events[0].Payload["order_number"] != sc.Number {
		t.Fatalf("the order activated after its S/C: %q, %s, %d order numbers, %+v", v.OrderNumber, v.Status, d.orderNumbers(), events)
	}
	// The next order takes the next number.
	next := d.legalDraftOrder("quote.n3")
	rvw = d.reviewed(next, "review.n3")
	_, err = d.c.TRD.ActivateOrder(d.author, d.activateOrderCmd(next.ObjectID, rvw.RowVersion, "review.n3"))
	d.must(err)
	if v := d.getOrder(next.ObjectID); v.OrderNumber != orderNumber(2) {
		t.Fatalf("the next order: %q", v.OrderNumber)
	}
}

// An order is numbered by the company's numbering rule in force for orders and by nothing else, as
// an inquiry is (TestAnInquiryIsNumberedByTheCompanysRuleAndNothingElse; the owner's decision of
// 2026-12-02). The activation names no sequence. With no rule in force it is refused
// CONFIG_NOT_ACTIVE at the order, and the order stays a draft at its row version without a number
// of its own: the quote's number does not stand in for it. With a rule in force it takes that
// rule's number, in the rule's format (here one that counts months). A company with two rules in
// force for orders, from rows that predate the one-rule invariant, is refused BUSINESS_KEY_CONFLICT
// naming both until one is retired. An order that has its number keeps it whatever happens to the
// rule: retired and replaced by another, the order is activated with the number it has.
func TestAnOrderIsNumberedByTheCompanysRuleAndNothingElse(t *testing.T) {
	q := newOrderWorld(t)
	activate := func(as context.Context, o, decided trdapi.OrderReceipt, review string) error {
		_, err := q.c.TRD.ActivateOrder(as, q.activateOrderCmd(o.ObjectID, decided.RowVersion, review))
		return err
	}
	untouched := func(o, decided trdapi.OrderReceipt, when string) {
		t.Helper()
		v := q.getOrder(o.ObjectID)
		if v.OrderNumber != "" || v.QuoteNumber == "" || v.Status != trdapi.OrderDraft || v.RowVersion != decided.RowVersion ||
			len(q.issuedFor(q.author, polapi.DocumentTypeOrder, o.ObjectID)) != 0 {
			t.Fatalf("%s: the order is %s at row version %d with number %q (its quote's: %q)", when, v.Status, v.RowVersion, v.OrderNumber, v.QuoteNumber)
		}
	}
	retire := func(id string, version int64) {
		t.Helper()
		_, err := q.c.POL.Retire(q.reviewer, polapi.Retire{IdempotencyKey: q.key(), Kind: polapi.KindNumberSequence, ConfigID: id, ExpectedVersion: version,
			Reason: "停用"})
		q.must(err)
	}
	rule := func(id, template, reset string) polapi.ConfigRef {
		return q.configure(q.author, q.reviewer, polapi.KindNumberSequence, id, 0, q.win.from, time.Time{},
			polapi.ConfigData{NumberSequence: ptr(templateSequence(polapi.DocumentTypeOrder, template, reset, "Asia/Shanghai"))}, true)
	}
	_, first := q.prepared("s1")
	decided := q.reviewed(first, "review.s1")
	// No rule in force for orders: the fixture's is retired. The quotes' rule is in force, and the
	// order's quote has a number; neither stands in.
	retire(orderSeq.ConfigID, 2)
	err := activate(q.author, first, decided, "review.s1")
	if code(err) != polapi.CodeConfigNotActive || path(err) != "/args/order_id" ||
		reason(err) != "This company has no numbering rule in force for 销售订单（销售合同） (document type order); publish one in 设置 › 单据编号" {
		t.Fatalf("no rule in force: %v (%s)", err, reason(err))
	}
	untouched(first, decided, "no rule in force")
	// The rule in force, counting months.
	monthly := rule("order.monthly", "SO-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly)
	q.must(activate(q.author, first, decided, "review.s1"))
	issued := q.issuedFor(q.author, polapi.DocumentTypeOrder, first.ObjectID)
	if v := q.getOrder(first.ObjectID); !regexp.MustCompile(`^SO-\d{6}-0001$`).MatchString(v.OrderNumber) || len(issued) != 1 ||
		issued[0].Number != v.OrderNumber || issued[0].Sequence != monthly || v.OrderNumber != "SO-"+issued[0].Period+"-0001" {
		t.Fatalf("numbered by the rule in force, monthly: %q, %+v", v.OrderNumber, issued)
	}
	period := issued[0].Period
	// A company from before the one-rule invariant: a second rule of the type in force.
	q.publishedBeforeTheRule("order.legacy", `{"document_type":"order","prefix":"SL-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	_, second := q.prepared("s2")
	decided = q.reviewed(second, "review.s2")
	err = activate(q.author, second, decided, "review.s2")
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/order_id" || reason(err) !=
		"This company has 2 numbering rules in force for 销售订单（销售合同） (document type order); retire all but one in 设置 › 单据编号: order.legacy revision 1, order.monthly revision 1" {
		t.Fatalf("two rules in force: %v (%s)", err, reason(err))
	}
	untouched(second, decided, "two rules in force")
	// The number is issued as the activating human: without number.issue there is no activation.
	plain := q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: actorRef("human", "human.plain"),
		Permissions: without(allPermissions, "number.issue"), DataScope: "company"})
	if err = activate(plain, second, decided, "review.s2"); code(err) != kernel.CodePermissionDenied {
		t.Fatalf("an activation without number.issue: %v", err)
	}
	untouched(second, decided, "without number.issue")
	retire("order.legacy", 2)
	q.must(activate(q.author, second, decided, "review.s2"))
	if v := q.getOrder(second.ObjectID); v.OrderNumber != "SO-"+period+"-0002" {
		t.Fatalf("after one rule was retired: %q", v.OrderNumber)
	}
	// An order that has its number — POL issued it by the monthly rule, and TRD's transaction did not
	// commit — keeps it when the rule is retired and another takes its place.
	_, third := q.prepared("s3")
	decided = q.reviewed(third, "review.s3")
	r, err := q.c.POL.IssueNumber(q.author, polapi.IssueNumber{IdempotencyKey: q.key(), DocumentType: polapi.DocumentTypeOrder, BusinessRef: third.ObjectID})
	q.must(err)
	held := r.ObjectID
	retire("order.monthly", 2)
	rule("number.order", "SC-{yyyy}-{seq:6}", polapi.ResetAnnual)
	q.must(activate(q.author, third, decided, "review.s3"))
	if v := q.getOrder(third.ObjectID); v.OrderNumber != held || held != "SO-"+period+"-0003" || q.orderNumbers() != 3 {
		t.Fatalf("the order that had its number: %q, POL held %q, %d order numbers", v.OrderNumber, held, q.orderNumbers())
	}
	// And the next order follows the rule in force now.
	fourth := q.activeOrder("s4")
	if v := q.getOrder(fourth.ObjectID); v.OrderNumber != "SC-"+shanghaiYear()+"-000001" {
		t.Fatalf("the next order: %q", v.OrderNumber)
	}
}

// What an activation that does not commit leaves, as for an inquiry: one that TRD refuses on its
// own rows takes no number, since those checks run on the order as read before POL is asked; one
// rolled back after POL answered leaves the number with the order ID, and the activation sent again
// activates with it (as one an upstream guard refuses in the transaction does:
// TestAnActivationAnUpstreamGuardRefusesKeepsItsNumber); two activations of one order at once have
// one winner and the order one number.
func TestAnOrdersNumberAcrossARefusalARollbackAndARace(t *testing.T) {
	q := newOrderWorld(t)
	_, first := q.prepared("r1")
	decided := q.reviewed(first, "review.r1")
	// Refused by TRD: another row version, an order that does not exist, a review that does not
	// exist, a review that is not approved. Every one is judged on the order as read, before POL is
	// asked.
	_, pending := q.prepared("r0")
	requested, err := q.c.TRD.RequestOrderReview(q.author, q.requestCmd(pending.ObjectID, q.orderVersion(pending.ObjectID), "review.r0"))
	q.must(err)
	for name, c := range map[string]struct {
		cmd        trdapi.ActivateOrder
		code, path string
	}{
		"another row version":           {q.activateOrderCmd(first.ObjectID, decided.RowVersion+5, "review.r1"), kernel.CodeVersionConflict, "/args/expected_version"},
		"an order that does not exist":  {q.activateOrderCmd("order.none", 1, "review.r1"), kernel.CodeNotFound, "/args/order_id"},
		"a review that does not exist":  {q.activateOrderCmd(first.ObjectID, decided.RowVersion, "review.unknown"), kernel.CodeNotFound, "/args/review_id"},
		"a review that is not approved": {q.activateOrderCmd(pending.ObjectID, requested.RowVersion, "review.r0"), trdapi.CodeOrderApprovalRequired, "/args/review_id"},
	} {
		if _, err := q.c.TRD.ActivateOrder(q.author, c.cmd); code(err) != c.code || path(err) != c.path {
			t.Fatalf("%s: %v, want %s at %s", name, err, c.code, c.path)
		}
	}
	if n := q.orderNumbers(); n != 0 {
		t.Fatalf("refused activations took %d numbers", n)
	}
	// POL holds a number for the order and TRD nothing (what a transaction that did not commit
	// leaves; TestTheSameCommandAfterARollbackKeepsItsNumber does it with the command itself).
	held, err := q.issue(q.author, orderSeq, first.ObjectID)
	q.must(err)
	if v := q.getOrder(first.ObjectID); held != orderNumber(1) || v.OrderNumber != "" || v.Status != trdapi.OrderDraft {
		t.Fatalf("after the rollback: POL %q, the order %q (%s)", held, v.OrderNumber, v.Status)
	}
	second := q.activeOrder("r2") // another order is activated meanwhile and takes the next number
	_, err = q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd(first.ObjectID, decided.RowVersion, "review.r1"))
	q.must(err)
	if a, b := q.getOrder(first.ObjectID), q.getOrder(second.ObjectID); a.OrderNumber != held || b.OrderNumber != orderNumber(2) || q.orderNumbers() != 2 {
		t.Fatalf("after the retry: %q and %q, %d order numbers", a.OrderNumber, b.OrderNumber, q.orderNumbers())
	}
	// Two activations at once.
	_, third := q.prepared("r3")
	decided = q.reviewed(third, "review.r3")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd(third.ObjectID, decided.RowVersion, "review.r3"))
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch code(err) {
		case "OK":
			won++
		case kernel.CodeVersionConflict, trdapi.CodeOrderNotDraft:
		default:
			t.Fatalf("an activation that lost the race: %v", err)
		}
	}
	issued := q.issuedFor(q.author, polapi.DocumentTypeOrder, third.ObjectID)
	if v := q.getOrder(third.ObjectID); won != 1 || v.Status != trdapi.OrderActive || v.OrderNumber != orderNumber(3) || len(issued) != 1 ||
		issued[0].Number != v.OrderNumber || q.orderNumbers() != 3 || len(q.eventsOf(trdapi.EventOrderActivated)) != 3 {
		t.Fatalf("the race: %d winners (%v), order %q (%s), POL %+v", won, errs, v.OrderNumber, v.Status, issued)
	}
}

// Several orders converted from one quote each take a number of their own, and all of them show
// the one number of the quote they convert.
func TestPartialOrdersOfOneQuoteEachTakeANumber(t *testing.T) {
	q := newOrderWorld(t)
	a := q.multiAccepted("m1", "120", false)
	first := q.activePartial(a, "order.m1.a", "50")
	second := q.activePartial(a, "order.m1.b", "70")
	x, y := q.getOrder(first.ObjectID), q.getOrder(second.ObjectID)
	if x.OrderNumber != orderNumber(1) || y.OrderNumber != orderNumber(2) || x.QuoteNumber == "" || x.QuoteNumber != y.QuoteNumber || x.QuoteID != y.QuoteID {
		t.Fatalf("two orders of one quote: %q and %q of quote %q and %q", x.OrderNumber, y.OrderNumber, x.QuoteNumber, y.QuoteNumber)
	}
	page, err := q.c.TRD.ListOrders(q.author, trdapi.OrderListQuery{QuoteID: x.QuoteID})
	q.must(err)
	numbers := map[string]string{}
	for _, o := range page.Orders {
		numbers[o.OrderNumber] = o.QuoteNumber
	}
	if len(page.Orders) != 2 || numbers[x.OrderNumber] != x.QuoteNumber || numbers[y.OrderNumber] != x.QuoteNumber {
		t.Fatalf("the orders of the quote in the list: %+v", page.Orders)
	}
}

// An applied amendment has its number: the order's read shows it on the amendment, the event of
// the amendment carries it, and POL holds it for the amendment's business reference. An amendment
// that is not applied has none, and one whose application TRD refuses before asking POL takes
// none. It is numbered by the company's rule in force for amendments and by nothing else; an
// amendment numbered under a rule that was retired since keeps its number.
func TestAnAppliedAmendmentTakesItsNumber(t *testing.T) {
	q := newOrderWorld(t)
	o := q.activeOrder("a1")
	id := o.ObjectID
	amendment := func(amendmentID string) trdapi.OrderAmendmentView {
		t.Helper()
		for _, a := range q.getOrder(id).Amendments {
			if a.AmendmentID == amendmentID {
				return a
			}
		}
		t.Fatalf("order %s has no amendment %s", id, amendmentID)
		return trdapi.OrderAmendmentView{}
	}
	amendmentNumbers := func() (n int) {
		q.must(q.execScan("company.A", `SELECT count(*) FROM brant_pol.issued_number WHERE document_type = 'order_amendment'`, &n))
		return n
	}
	// Prepared, submitted and approved: no number yet. An application at another version is refused
	// and takes none.
	p, err := q.c.TRD.PrepareAmendment(q.author, q.amendCmd(id, "amendment.1", 0, o.OrderRevision, o.OrderHash, "110"))
	q.must(err)
	decided := q.decidedAmendment(id, "amendment.1", p.RowVersion)
	q.readyToApply(id, "amendment.1")
	if a := amendment("amendment.1"); a.Number != "" || a.Status != trdapi.AmendmentApproved {
		t.Fatalf("an approved amendment: %+v", a)
	}
	if _, err = q.c.TRD.ApplyAmendment(q.author, q.applyCmd(id, "amendment.1", decided.RowVersion+3)); code(err) != kernel.CodeVersionConflict || amendmentNumbers() != 0 {
		t.Fatalf("an application at another version: %v, %d numbers", err, amendmentNumbers())
	}
	apply := q.applyCmd(id, "amendment.1", decided.RowVersion)
	applied, err := q.c.TRD.ApplyAmendment(q.author, apply)
	q.must(err)
	want := "SCA-" + shanghaiYear() + "-00001"
	if a := amendment("amendment.1"); a.Number != want || a.Status != trdapi.AmendmentApplied {
		t.Fatalf("the applied amendment: %+v, want number %s", a, want)
	}
	events := q.eventsOf(trdapi.EventOrderAmended)
	if len(events) != 1 || events[0].Payload["amendment_number"] != want || events[0].Payload["amendment_id"] != "amendment.1" {
		t.Fatalf("OrderAmended: %+v", events)
	}
	ref := trdapi.AmendmentRef(id, "amendment.1")
	issued := q.issuedFor(q.author, polapi.DocumentTypeOrderAmendment, ref)
	if ref != strconv.Itoa(len(id))+":"+id+":amendment.1" || len(issued) != 1 || issued[0].Number != want || issued[0].Sequence.ConfigID != "amendment.seq" {
		t.Fatalf("POL's record for %s: %+v", ref, issued)
	}
	if again, err := q.c.TRD.ApplyAmendment(q.author, apply); err != nil || !again.Replayed || again.RowVersion != applied.RowVersion || amendmentNumbers() != 1 {
		t.Fatalf("the replay: %+v, %v", again, err)
	}
	// The order's own number is not the amendment's and did not change.
	if v := q.getOrder(id); v.OrderNumber != orderNumber(1) || v.OrderRevision != 2 {
		t.Fatalf("the amended order: number %q at revision %d", v.OrderNumber, v.OrderRevision)
	}
	// The next amendment of the order takes the next number; none in force is refused.
	v := q.getOrder(id)
	p, err = q.c.TRD.PrepareAmendment(q.author, q.amendCmd(id, "amendment.2", 0, v.OrderRevision, v.OrderHash, "100"))
	q.must(err)
	decided = q.decidedAmendment(id, "amendment.2", p.RowVersion)
	q.readyToApply(id, "amendment.2")
	_, err = q.c.POL.Retire(q.reviewer, polapi.Retire{IdempotencyKey: q.key(), Kind: polapi.KindNumberSequence, ConfigID: "amendment.seq", ExpectedVersion: 2,
		Reason: "停用"})
	q.must(err)
	if _, err = q.c.TRD.ApplyAmendment(q.author, q.applyCmd(id, "amendment.2", decided.RowVersion)); code(err) != polapi.CodeConfigNotActive ||
		path(err) != "/args/amendment_id" || amendment("amendment.2").Status != trdapi.AmendmentApproved || amendmentNumbers() != 1 ||
		reason(err) != "This company has no numbering rule in force for 合同变更 (document type order_amendment); publish one in 设置 › 单据编号" {
		t.Fatalf("no rule in force for amendments: %v (%s)", err, reason(err))
	}
	q.configure(q.author, q.reviewer, polapi.KindNumberSequence, "amendment.monthly", 0, q.win.from, time.Time{}, polapi.ConfigData{
		NumberSequence: ptr(templateSequence(polapi.DocumentTypeOrderAmendment, "AM-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "Asia/Shanghai"))}, true)
	_, err = q.c.TRD.ApplyAmendment(q.author, q.applyCmd(id, "amendment.2", decided.RowVersion))
	q.must(err)
	if a := amendment("amendment.2"); !regexp.MustCompile(`^AM-\d{6}-0001$`).MatchString(a.Number) || amendment("amendment.1").Number != want {
		t.Fatalf("the second amendment: %q; the first: %q", a.Number, amendment("amendment.1").Number)
	}
}

// The business reference of an amendment's number is one reference per pair of an order ID and an
// amendment ID: no two pairs share one, whatever the IDs hold — a colon is legal in both, so
// order.c1 with z:am and order.c1:z with am must not meet, as they did when the IDs were joined by
// a colon. Short pairs keep both IDs readable behind the order ID's length; pairs too long for an
// identifier are a digest, which no readable reference can equal.
func TestAmendmentRef(t *testing.T) {
	if a, b := trdapi.AmendmentRef("order.c1", "z:am"), trdapi.AmendmentRef("order.c1:z", "am"); a != "8:order.c1:z:am" || b != "10:order.c1:z:am" {
		t.Fatalf("the two pairs a colon made one: %q and %q", a, b)
	}
	// Every pair over IDs made to collide: colons, digits that read as a length, one ID a prefix of
	// another, the lengths at which the readable form no longer fits.
	ids := []string{"a", "1", "1:a", "a:1", "a:", "a::", "1:1", "11", "11:1:1", "2:ab", "ab", "ab:2", "order.c1", "order.c1:z", "z:am", "am", "8:order.c1",
		"amd.x", strings.Repeat("o", 30), strings.Repeat("o", 31), strings.Repeat("o", 32), strings.Repeat("o", 61), strings.Repeat("o", 64),
		strings.Repeat("o", 30) + ":" + strings.Repeat("a", 30), strings.Repeat("a", 64), "o:" + strings.Repeat("a", 60)}
	seen := map[string][2]string{}
	for _, order := range ids {
		for _, amendment := range ids {
			if !kernel.ValidIdentifier(order) || !kernel.ValidIdentifier(amendment) {
				t.Fatalf("%q or %q is no identifier", order, amendment)
			}
			ref := trdapi.AmendmentRef(order, amendment)
			if other, taken := seen[ref]; taken {
				t.Fatalf("%q is the reference of (%q, %q) and of (%q, %q)", ref, other[0], other[1], order, amendment)
			}
			seen[ref] = [2]string{order, amendment}
			if !kernel.ValidIdentifier(ref) {
				t.Fatalf("(%q, %q): %q is no business reference POL takes", order, amendment, ref)
			}
			// The readable form says both IDs back; the digest form is taken only when it must be.
			readable := strconv.Itoa(len(order)) + ":" + order + ":" + amendment
			switch {
			case len(readable) <= 64 && ref != readable:
				t.Fatalf("(%q, %q): %q, want %q", order, amendment, ref, readable)
			case len(readable) > 64 && (!strings.HasPrefix(ref, "amd.") || len(ref) != 64):
				t.Fatalf("(%q, %q), too long to be read back: %q", order, amendment, ref)
			}
			if n, rest, ok := strings.Cut(ref, ":"); len(readable) <= 64 {
				size, err := strconv.Atoi(n)
				if !ok || err != nil || size > len(rest) || rest[:size] != order || rest[size:] != ":"+amendment {
					t.Fatalf("%q does not read back as (%q, %q)", ref, order, amendment)
				}
			}
		}
	}
}

// unnumbered puts order id of company.A into the state of an order from before orders were
// numbered: without a number of its own. No command leads there, so the migrator writes it with the
// order guard switched off for its transaction (the table is locked for that long, and no other
// session sees the guard off).
func (q *trdWorld) unnumbered(id string) {
	q.t.Helper()
	q.asMigrator(`ALTER TABLE brant_trd.sales_order DISABLE TRIGGER sales_order_guard`,
		`UPDATE brant_trd.sales_order SET order_number = NULL WHERE order_id = '`+id+`'`,
		`ALTER TABLE brant_trd.sales_order ENABLE TRIGGER sales_order_guard`)
}

// asMigrator runs statements in one transaction of the migrator in the scope of company.A.
func (q *trdWorld) asMigrator(statements ...string) {
	q.t.Helper()
	ctx := context.Background()
	q.must(pgx.BeginFunc(ctx, pgtest.MigratorPool(q.t), func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, q.tenant); err != nil {
			return err
		}
		for _, s := range statements {
			if _, err := tx.Exec(ctx, s); err != nil {
				return err
			}
		}
		return nil
	}))
}

// An order from before orders were numbered that has no sales contract keeps no number (trd/000017
// gives the orders that have a contract its number: TestTheOrderNumberMigrationAsItIsApplied, on
// the file itself). Its reads show no number of its own, the list does not find it by one, it is
// amended and its amendment numbered like any other, and it takes its number when its sales
// contract is generated. Its quote's number is shown as before.
func TestAnOrderFromBeforeOrdersWereNumbered(t *testing.T) {
	d := newDocWorld(t, true)
	o := d.legalDraftOrder("quote.old1")
	rvw := d.reviewed(o, "review.old1")
	_, err := d.c.TRD.ActivateOrder(d.author, d.activateOrderCmd(o.ObjectID, rvw.RowVersion, "review.old1"))
	d.must(err)
	numbered := d.getOrder(o.ObjectID)
	d.unnumbered(o.ObjectID)
	before := d.getOrder(o.ObjectID)
	row, listed := d.summaryOf(o.ObjectID, trdapi.OrderListQuery{})
	if before.OrderNumber != "" || before.QuoteNumber != numbered.QuoteNumber || before.Number != numbered.QuoteNumber || before.Status != trdapi.OrderActive ||
		!listed || row.OrderNumber != "" || row.QuoteNumber != numbered.QuoteNumber {
		t.Fatalf("an order from before: %q, quote %q, %s; in the list %+v", before.OrderNumber, before.QuoteNumber, before.Status, row)
	}
	if _, found := d.summaryOf(o.ObjectID, trdapi.OrderListQuery{OrderNumber: numbered.OrderNumber}); found {
		t.Fatalf("order %s is found by a number it does not have", o.ObjectID)
	}
	// It lives on: it is amended, and its amendment is numbered.
	applied := d.applied(d.amendCmd(o.ObjectID, "amendment.old", 0, before.OrderRevision, before.OrderHash, "110"))
	v := d.getOrder(o.ObjectID)
	if v.OrderNumber != "" || v.OrderRevision != 2 || len(v.Amendments) != 1 || !strings.HasPrefix(v.Amendments[0].Number, "SCA-") || applied.RowVersion == 0 {
		t.Fatalf("the unnumbered order amended: number %q, revision %d, amendments %+v", v.OrderNumber, v.OrderRevision, v.Amendments)
	}
	// It takes its number when its sales contract is generated, by that act and no other.
	late, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(o.ObjectID, 2, v.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq))
	d.must(err)
	if after := d.getOrder(o.ObjectID); after.OrderNumber != late.Number || late.Number == "" || after.RowVersion != v.RowVersion {
		t.Fatalf("the order after its S/C %q: %q", late.Number, after.OrderNumber)
	}
}

// A company without a numbering rule for a document of the sales chain is refused that document's
// number and with it the command — the fixture of every other test of the chain puts the three
// rules in force (salesNumbers) — and is told what to do, at the document the command names.
func TestACompanyWithoutARuleIsRefusedItsNumber(t *testing.T) {
	w := newWorld(t)
	ctx := w.actor("human.1", allPermissions...)
	args := w.readyArgs(ctx)
	w.draftRfq(ctx, args, "rfq.1")
	_, err := w.c.INQ.ConfirmRfqScope(ctx, inqapi.ConfirmRfqScope{IdempotencyKey: w.key(), RfqID: "rfq.1", ExpectedVersion: 1, EvidenceIDs: []string{"src.1"}})
	if code(err) != polapi.CodeConfigNotActive || path(err) != "/args/id" ||
		reason(err) != "This company has no numbering rule in force for 客户询价 (document type rfq); publish one in 设置 › 单据编号" {
		t.Fatalf("an inquiry confirmed in a company without a rule: %v (%s)", err, reason(err))
	}
	if n, status := w.rfqNumber(ctx, "rfq.1"); n != "" || status != "draft" || w.count("company.A", "brant_pol.issued_number") != 0 {
		t.Fatalf("the inquiry after the refusal: %q, %s", n, status)
	}
}

// Over HTTP: the three commands name no sequence — sequence_ref is no member of theirs, and a
// request that sends one is refused as any unknown member is — the reads carry the numbers under
// the member names the contract states, and the lists find a document by its number. The read of
// an inquiry answers what its 200 schema says, number included.
func TestTheSalesNumbersOverHTTP(t *testing.T) {
	d := newDocWorld(t, true)
	base, is := e2eListen(t, d.platform, false)
	ed := &client{t: t, base: base, token: is.token(d.tenant, "company.A", "editor", "human")}
	p := newSchemaProbe(t, ed)
	const api = "/api/brant/v1"
	seq := func(id string) map[string]any {
		return map[string]any{"kind": "number_sequence", "id": id, "revision": 1}
	}
	year := shanghaiYear()
	unknown := func(bc, contract, command string, args map[string]any, sequence string) {
		t.Helper()
		with := map[string]any{"sequence_ref": seq(sequence)}
		for k, v := range args {
			with[k] = v
		}
		if status, out := ed.try(bc, contract, command, with); status != 422 || out["code"] != kernel.CodeSchemaInvalid ||
			brcDig(out, "field_errors", 0, "path") != "/args/sequence_ref" {
			t.Fatalf("%s with a sequence_ref: %d %v", command, status, out)
		}
	}

	// An inquiry: the fixture's is confirmed and numbered; a second one is confirmed over HTTP.
	stored, err := d.c.INQ.GetRfq(d.author, "rfq.1")
	d.must(err)
	draft := inqapi.SaveRfq{IdempotencyKey: d.key(), RfqID: "rfq.http", CustomerID: stored.CustomerID, ContactID: stored.ContactID,
		SourceIDs: stored.SourceIDs, UnresolvedFields: []string{}}
	for _, l := range stored.Lines {
		draft.Lines = append(draft.Lines, l.RfqLine)
	}
	_, err = d.c.INQ.SaveRfq(d.author, draft)
	d.must(err)
	args := map[string]any{"id": "rfq.http", "expected_version": 1, "evidence_ids": stored.SourceIDs}
	unknown("inq", inqapi.Contract, "rfq.confirm_scope", args, "rfq.seq")
	ed.command("inq", inqapi.Contract, "rfq.confirm_scope", args)
	const rfqRoute = api + "/inq/rfqs/{id}"
	first, second := p.get(rfqRoute, api+"/inq/rfqs/rfq.1"), p.get(rfqRoute, api+"/inq/rfqs/rfq.http")
	if first["number"] != "INQ-"+year+"-00001" || second["number"] != "INQ-"+year+"-00002" {
		t.Fatalf("the inquiries' numbers: %v, %v", first["number"], second["number"])
	}
	if _, out := ed.do("GET", api+"/inq/rfqs?number=INQ-"+year+"-00002", nil); len(brcList(out["rfqs"])) != 1 || brcDig(out, "rfqs", 0, "rfq_id") != "rfq.http" ||
		brcDig(out, "rfqs", 0, "number") != "INQ-"+year+"-00002" {
		t.Fatalf("the list of inquiries by number: %v", out)
	}

	// An order: activated over HTTP.
	o := d.legalDraftOrder("quote.h1")
	rvw := d.reviewed(o, "review.h1")
	activate := map[string]any{"order_id": o.ObjectID, "expected_version": rvw.RowVersion, "review_id": "review.h1"}
	unknown("trd", trdapi.Contract, "order.activate", activate, "order.seq")
	ed.command("trd", trdapi.Contract, "order.activate", activate)
	_, order := ed.do("GET", api+"/trd/orders/"+o.ObjectID, nil)
	want := orderNumber(1)
	if order["order_number"] != want || order["quote_number"] != order["number"] || !strings.HasPrefix(order["quote_number"].(string), "QT-") {
		t.Fatalf("the order over HTTP: order_number %v, quote_number %v, number %v", order["order_number"], order["quote_number"], order["number"])
	}
	if _, out := ed.do("GET", api+"/trd/orders?order_number="+want, nil); len(brcList(out["orders"])) != 1 || brcDig(out, "orders", 0, "order_id") != o.ObjectID ||
		brcDig(out, "orders", 0, "order_number") != want || brcDig(out, "orders", 0, "quote_number") != order["quote_number"] ||
		brcDig(out, "orders", 0, "number") != order["quote_number"] {
		t.Fatalf("the list of orders by number: %v", out)
	}

	// An amendment: applied over HTTP.
	v := d.getOrder(o.ObjectID)
	prepared, err := d.c.TRD.PrepareAmendment(d.author, d.amendCmd(o.ObjectID, "amendment.h1", 0, v.OrderRevision, v.OrderHash, "110"))
	d.must(err)
	decided := d.decidedAmendment(o.ObjectID, "amendment.h1", prepared.RowVersion)
	d.readyToApply(o.ObjectID, "amendment.h1")
	apply := map[string]any{"order_id": o.ObjectID, "amendment_id": "amendment.h1", "expected_version": decided.RowVersion}
	unknown("trd", trdapi.Contract, "order.amendment.apply", apply, "amendment.seq")
	ed.command("trd", trdapi.Contract, "order.amendment.apply", apply)
	_, order = ed.do("GET", api+"/trd/orders/"+o.ObjectID, nil)
	if brcDig(order, "amendments", 0, "number") != "SCA-"+year+"-00001" || order["order_number"] != want {
		t.Fatalf("the amended order over HTTP: %v, amendment %v", order["order_number"], brcDig(order, "amendments", 0, "number"))
	}
}

// The number a document took stays its number whatever happens to the rule afterwards. An order
// numbered by a rule that was then retired and replaced by another keeps its number: its sales
// contract, generated naming the rule in force now, carries the order's number and issues nothing,
// and so does the S/C of its next revision; the next order follows the new rule.
func TestADocumentKeepsItsNumberWhenTheRuleIsReplaced(t *testing.T) {
	d := newDocWorld(t, true)
	activated := func(n string) trdapi.OrderView {
		t.Helper()
		o := d.legalDraftOrder("quote." + n)
		rvw := d.reviewed(o, "review."+n)
		_, err := d.c.TRD.ActivateOrder(d.author, d.activateOrderCmd(o.ObjectID, rvw.RowVersion, "review."+n))
		d.must(err)
		return d.getOrder(o.ObjectID)
	}
	old := activated("k1")
	if old.OrderNumber != orderNumber(1) {
		t.Fatalf("the order under the first rule: %q", old.OrderNumber)
	}
	_, err := d.c.POL.Retire(d.reviewer, polapi.Retire{IdempotencyKey: d.key(), Kind: orderSeq.Kind, ConfigID: orderSeq.ConfigID, ExpectedVersion: 2, Reason: "改用标准方案"})
	d.must(err)
	rule := d.configure(d.author, d.reviewer, polapi.KindNumberSequence, "number.order", 0, d.win.from, time.Time{},
		polapi.ConfigData{NumberSequence: ptr(templateSequence(polapi.DocumentTypeOrder, "SO-{yyyy}-{seq:6}", polapi.ResetAnnual, "Asia/Shanghai"))}, true)
	// The retired rule is no rule to generate with; the rule in force is, and the S/C carries the
	// order's number.
	_, err = d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(old.OrderID, 1, old.OrderHash, trdapi.DocumentSalesContract, d.sc, orderSeq))
	if code(err) != polapi.CodeConfigNotActive || path(err) != "/args/sequence_ref" {
		t.Fatalf("an S/C generated naming the retired rule: %v", err)
	}
	sc, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(old.OrderID, 1, old.OrderHash, trdapi.DocumentSalesContract, d.sc, rule))
	d.must(err)
	if v := d.getOrder(old.OrderID); sc.Number != old.OrderNumber || v.OrderNumber != old.OrderNumber || d.orderNumbers() != 1 {
		t.Fatalf("the S/C %q of order %q after the rule was replaced (%d order numbers)", sc.Number, v.OrderNumber, d.orderNumbers())
	}
	// What the document stores as the sequence its number was issued from is the revision that
	// issued it — the retired rule — and not the rule named at its generation, which could not have
	// formed SC-…: in the binding, in the commit evidence and in the event. That the rule named was
	// in force when the document was generated is the guard's evidence, beside it.
	issuing, named := "number_sequence:order.seq@1", "pol:number_sequence:number.order@1"
	doc := d.document(old.OrderID, 1, trdapi.DocumentSalesContract).Document
	events := d.eventsOf(trdapi.EventOrderDocumentGenerated)
	if doc.SequenceRef != tref(orderSeq) || doc.Entries["sequence_ref"] != issuing || !strings.HasPrefix(doc.Entries[named], "in_force/") ||
		len(events) != 1 || events[0].Payload["sequence_ref"] != issuing || events[0].Payload["number"] != old.OrderNumber {
		t.Fatalf("the S/C's binding names %+v (entries %q, guard %q); the event %v", doc.SequenceRef, doc.Entries["sequence_ref"], doc.Entries[named],
			events[0].Payload["sequence_ref"])
	}
	// Amended: the next revision's S/C carries the same number, and the amendment its own.
	d.applied(d.amendCmd(old.OrderID, "amendment.k1", 0, old.OrderRevision, old.OrderHash, "110"))
	v := d.getOrder(old.OrderID)
	sc2, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(old.OrderID, 2, v.OrderHash, trdapi.DocumentSalesContract, d.sc, rule))
	d.must(err)
	if doc2 := d.document(old.OrderID, 2, trdapi.DocumentSalesContract).Document; sc2.Number != old.OrderNumber || v.OrderNumber != old.OrderNumber ||
		d.orderNumbers() != 1 || doc2.SequenceRef != tref(orderSeq) {
		t.Fatalf("the S/C of revision 2: %q from %+v, the order %q", sc2.Number, doc2.SequenceRef, v.OrderNumber)
	}
	// The next order follows the rule in force: its format, on the document type's counter of the
	// year, which goes on from the number the retired rule issued. Its S/C, whose number that rule
	// issues, names that rule.
	next := activated("k2")
	_, err = d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(next.OrderID, 1, next.OrderHash, trdapi.DocumentSalesContract, d.sc, rule))
	d.must(err)
	if doc := d.document(next.OrderID, 1, trdapi.DocumentSalesContract).Document; next.OrderNumber != "SO-"+shanghaiYear()+"-000002" ||
		doc.Number != next.OrderNumber || doc.SequenceRef != tref(rule) {
		t.Fatalf("the next order: %q, its S/C %q from %+v", next.OrderNumber, doc.Number, doc.SequenceRef)
	}
}
