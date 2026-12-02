//go:build integration

package bootstrap_test

import (
	"context"
	"os"
	"regexp"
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

// Which sequence numbers an order, as for an inquiry (TestWhichSequenceNumbersAnInquiry): the one
// in force for orders when the activation names none; refused with none in force
// (CONFIG_NOT_ACTIVE) or several (BUSINESS_KEY_CONFLICT), at /args/sequence_ref, with the order
// left a draft at its row version and no number taken; the one the activation names, in whatever
// format (here one that counts months); never one of another document type (REFERENCE_INVALID). An
// order that has its number keeps it: an activation that names another sequence than the one it
// came from is refused, and one that names none takes the number the order has, however many
// sequences are in force.
func TestWhichSequenceNumbersAnOrder(t *testing.T) {
	q := newOrderWorld(t)
	activate := func(as context.Context, o, decided trdapi.OrderReceipt, review string, seq *polapi.ConfigRef) error {
		cmd := q.activateOrderCmd(o.ObjectID, decided.RowVersion, review)
		if seq != nil {
			cmd.SequenceRef = trefp(*seq)
		}
		_, err := q.c.TRD.ActivateOrder(as, cmd)
		return err
	}
	untouched := func(o, decided trdapi.OrderReceipt, when string) {
		t.Helper()
		v := q.getOrder(o.ObjectID)
		if v.OrderNumber != "" || v.Status != trdapi.OrderDraft || v.RowVersion != decided.RowVersion ||
			len(q.issuedFor(q.author, polapi.DocumentTypeOrder, o.ObjectID)) != 0 {
			t.Fatalf("%s: the order is %s at row version %d with number %q", when, v.Status, v.RowVersion, v.OrderNumber)
		}
	}
	_, first := q.prepared("s1")
	decided := q.reviewed(first, "review.s1")
	// No sequence in force for orders.
	_, err := q.c.POL.Retire(q.reviewer, polapi.Retire{IdempotencyKey: q.key(), Kind: orderSeq.Kind, ConfigID: orderSeq.ConfigID, ExpectedVersion: 2,
		Reason: "停用"})
	q.must(err)
	err = activate(q.author, first, decided, "review.s1", nil)
	if code(err) != polapi.CodeConfigNotActive || path(err) != "/args/sequence_ref" || !strings.Contains(reason(err), "document type order") {
		t.Fatalf("no sequence in force: %v (%s)", err, reason(err))
	}
	untouched(first, decided, "no sequence in force")
	// The retired one, named; and the quotes' sequence, named.
	if err = activate(q.author, first, decided, "review.s1", &orderSeq); code(err) != polapi.CodeConfigNotActive || path(err) != "/args/sequence_ref" {
		t.Fatalf("a retired sequence: %v", err)
	}
	if err = activate(q.author, first, decided, "review.s1", &q.seq); code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/sequence_ref" {
		t.Fatalf("the quotes' sequence for an order: %v", err)
	}
	untouched(first, decided, "a sequence that cannot number it")
	// One in force, counting months: the activation that names none uses it.
	monthly := q.configure(q.author, q.reviewer, polapi.KindNumberSequence, "order.monthly", 0, q.win.from, time.Time{},
		polapi.ConfigData{NumberSequence: ptr(templateSequence(polapi.DocumentTypeOrder, "SO-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "Asia/Shanghai"))}, true)
	q.must(activate(q.author, first, decided, "review.s1", nil))
	issued := q.issuedFor(q.author, polapi.DocumentTypeOrder, first.ObjectID)
	if v := q.getOrder(first.ObjectID); !regexp.MustCompile(`^SO-\d{6}-0001$`).MatchString(v.OrderNumber) || len(issued) != 1 ||
		issued[0].Number != v.OrderNumber || issued[0].Sequence != monthly || v.OrderNumber != "SO-"+issued[0].Period+"-0001" {
		t.Fatalf("numbered by the one sequence in force, monthly: %q, %+v", v.OrderNumber, issued)
	}
	// Two in force.
	other := q.configure(q.author, q.reviewer, polapi.KindNumberSequence, "order.b", 0, q.win.from, time.Time{},
		polapi.ConfigData{NumberSequence: ptr(templateSequence(polapi.DocumentTypeOrder, "SCB-{yyyy}-{seq:5}", polapi.ResetAnnual, "Asia/Shanghai"))}, true)
	_, second := q.prepared("s2")
	decided = q.reviewed(second, "review.s2")
	err = activate(q.author, second, decided, "review.s2", nil)
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/sequence_ref" || !strings.Contains(reason(err), "order.b revision 1") ||
		!strings.Contains(reason(err), "order.monthly revision 1") {
		t.Fatalf("two sequences in force: %v (%s)", err, reason(err))
	}
	untouched(second, decided, "two sequences in force")
	// The number is issued as the activating human: without number.issue there is no activation.
	plain := q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: actorRef("human", "human.plain"),
		Permissions: without(allPermissions, "number.issue"), DataScope: "company"})
	if err = activate(plain, second, decided, "review.s2", &other); code(err) != kernel.CodePermissionDenied {
		t.Fatalf("an activation without number.issue: %v", err)
	}
	untouched(second, decided, "without number.issue")
	q.must(activate(q.author, second, decided, "review.s2", &other))
	if v := q.getOrder(second.ObjectID); v.OrderNumber != "SCB-"+shanghaiYear()+"-00001" {
		t.Fatalf("numbered by the sequence named: %q", v.OrderNumber)
	}
	// An order that has its number — POL issued it from the monthly sequence, and TRD's transaction
	// did not commit — is not renumbered from another sequence, and takes its own when none is named.
	_, third := q.prepared("s3")
	decided = q.reviewed(third, "review.s3")
	held, err := q.issue(q.author, monthly, third.ObjectID)
	q.must(err)
	if err = activate(q.author, third, decided, "review.s3", &other); code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/sequence_ref" {
		t.Fatalf("an order numbered from one sequence, activated naming another: %v", err)
	}
	untouchedButHeld := q.getOrder(third.ObjectID)
	q.must(activate(q.author, third, decided, "review.s3", nil))
	if v := q.getOrder(third.ObjectID); untouchedButHeld.OrderNumber != "" || v.OrderNumber != held || held != "SO-"+issued[0].Period+"-0002" || q.orderNumbers() != 3 {
		t.Fatalf("the order that had its number: %q then %q, POL held %q, %d order numbers", untouchedButHeld.OrderNumber, v.OrderNumber, held, q.orderNumbers())
	}
	// The closed contract of the member.
	bad := q.activateOrderCmd(third.ObjectID, decided.RowVersion, "review.s3")
	bad.SequenceRef = &trdapi.ConfigRef{Kind: polapi.KindCurrency, ID: "USD", Revision: 1}
	if _, err = q.c.TRD.ActivateOrder(q.author, bad); code(err) != kernel.CodeSchemaInvalid || path(err) != "/args/sequence_ref/kind" {
		t.Fatalf("a currency as the sequence: %v", err)
	}
}

// What an activation that does not commit leaves, as for an inquiry: one that TRD refuses takes no
// number, since every check of the transaction runs on the order as read before POL is asked; one
// rolled back after POL answered leaves the number with the order ID, and the activation sent again
// activates with it; two activations of one order at once have one winner and the order one number.
func TestAnOrdersNumberAcrossARefusalARollbackAndARace(t *testing.T) {
	q := newOrderWorld(t)
	_, first := q.prepared("r1")
	decided := q.reviewed(first, "review.r1")
	// Refused by TRD: another row version, a review that does not exist, a review that is not approved.
	for want, cmd := range map[string]trdapi.ActivateOrder{
		kernel.CodeVersionConflict: q.activateOrderCmd(first.ObjectID, decided.RowVersion+5, "review.r1"),
		kernel.CodeNotFound:        q.activateOrderCmd("order.none", 1, "review.r1"),
	} {
		if _, err := q.c.TRD.ActivateOrder(q.author, cmd); code(err) != want {
			t.Fatalf("an activation to be refused %s: %v", want, err)
		}
	}
	if _, err := q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd(first.ObjectID, decided.RowVersion, "review.unknown")); err == nil {
		t.Fatal("an activation on a review that does not exist was accepted")
	}
	if n := q.orderNumbers(); n != 0 {
		t.Fatalf("refused activations took %d numbers", n)
	}
	// Rolled back after POL answered (the state is made by asking POL as the preparation does).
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
// none. The sequence is settled as for the order.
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
	// The quotes' sequence does not number an amendment.
	wrong := q.applyCmd(id, "amendment.1", decided.RowVersion)
	wrong.SequenceRef = trefp(q.seq)
	if _, err = q.c.TRD.ApplyAmendment(q.author, wrong); code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/sequence_ref" || amendmentNumbers() != 0 {
		t.Fatalf("the quotes' sequence for an amendment: %v", err)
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
	if ref != id+":amendment.1" || len(issued) != 1 || issued[0].Number != want || issued[0].Sequence.ConfigID != "amendment.seq" {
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
		path(err) != "/args/sequence_ref" || amendment("amendment.2").Status != trdapi.AmendmentApproved {
		t.Fatalf("no sequence in force for amendments: %v", err)
	}
	monthly := q.configure(q.author, q.reviewer, polapi.KindNumberSequence, "amendment.monthly", 0, q.win.from, time.Time{}, polapi.ConfigData{
		NumberSequence: ptr(templateSequence(polapi.DocumentTypeOrderAmendment, "AM-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "Asia/Shanghai"))}, true)
	named := q.applyCmd(id, "amendment.2", decided.RowVersion)
	named.SequenceRef = trefp(monthly)
	_, err = q.c.TRD.ApplyAmendment(q.author, named)
	q.must(err)
	if a := amendment("amendment.2"); !regexp.MustCompile(`^AM-\d{6}-0001$`).MatchString(a.Number) || amendment("amendment.1").Number != want {
		t.Fatalf("the second amendment: %q; the first: %q", a.Number, amendment("amendment.1").Number)
	}
}

// The business reference of an amendment's number: the two IDs joined while that is an identifier
// POL takes, a digest of them otherwise, never the same for two amendments.
func TestAmendmentRef(t *testing.T) {
	long := strings.Repeat("o", 40)
	a, b := trdapi.AmendmentRef(long, strings.Repeat("a", 40)), trdapi.AmendmentRef(long, strings.Repeat("b", 40))
	if trdapi.AmendmentRef("order.1", "amendment.1") != "order.1:amendment.1" || a == b || !kernel.ValidIdentifier(a) || !strings.HasPrefix(a, "amd.") ||
		len(a) != 64 || trdapi.AmendmentRef(strings.Repeat("o", 32), strings.Repeat("a", 31)) != strings.Repeat("o", 32)+":"+strings.Repeat("a", 31) {
		t.Fatalf("%s, %s", a, b)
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

// Orders from before orders were numbered (trd/000017). One that has a sales contract document has
// its number already — POL issued it for the order ID — and the migration's own statement copies
// it to the order. One that has none keeps none: its reads show no number of its own, the list does
// not find it by one, it is amended and its amendment numbered like any other, and it takes its
// number when its sales contract is generated. Its quote's number is shown as before.
func TestOrdersFromBeforeOrdersWereNumbered(t *testing.T) {
	d := newDocWorld(t, true)
	activated := func(n string) trdapi.OrderView {
		t.Helper()
		o := d.legalDraftOrder("quote." + n)
		rvw := d.reviewed(o, "review."+n)
		_, err := d.c.TRD.ActivateOrder(d.author, d.activateOrderCmd(o.ObjectID, rvw.RowVersion, "review."+n))
		d.must(err)
		return d.getOrder(o.ObjectID)
	}
	withContract, without := activated("old1"), activated("old2")
	sc, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(withContract.OrderID, 1, withContract.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq))
	d.must(err)
	d.unnumbered(withContract.OrderID)
	d.unnumbered(without.OrderID)
	for _, o := range []trdapi.OrderView{withContract, without} {
		v := d.getOrder(o.OrderID)
		row, listed := d.summaryOf(o.OrderID, trdapi.OrderListQuery{})
		if v.OrderNumber != "" || v.QuoteNumber != o.QuoteNumber || v.Number != o.QuoteNumber || v.Status != trdapi.OrderActive || !listed ||
			row.OrderNumber != "" || row.QuoteNumber != o.QuoteNumber {
			t.Fatalf("an order from before: %q, quote %q, %s; in the list %+v", v.OrderNumber, v.QuoteNumber, v.Status, row)
		}
		if _, found := d.summaryOf(o.OrderID, trdapi.OrderListQuery{OrderNumber: o.OrderNumber}); found {
			t.Fatalf("order %s is found by a number it does not have", o.OrderID)
		}
	}
	// The migration's statement, as the file has it, on this company's rows.
	raw, err := os.ReadFile("../../migrations/trd/000017_trd_order_numbers.sql")
	d.must(err)
	backfill := regexp.MustCompile(`(?s)UPDATE brant_trd\.sales_order o SET order_number = d\.number.*?;`).FindString(string(raw))
	if backfill == "" {
		t.Fatal("migrations/trd/000017 has no backfill statement")
	}
	d.asMigrator(`ALTER TABLE brant_trd.sales_order DISABLE TRIGGER sales_order_guard`, backfill,
		`ALTER TABLE brant_trd.sales_order ENABLE TRIGGER sales_order_guard`)
	if a, b := d.getOrder(withContract.OrderID), d.getOrder(without.OrderID); a.OrderNumber != sc.Number || sc.Number != withContract.OrderNumber ||
		b.OrderNumber != "" {
		t.Fatalf("after the migration's statement: the order with an S/C %q (its S/C %q), the one without %q", a.OrderNumber, sc.Number, b.OrderNumber)
	}
	// The order without a number lives on: it is amended, and its amendment is numbered.
	applied := d.applied(d.amendCmd(without.OrderID, "amendment.old", 0, without.OrderRevision, without.OrderHash, "110"))
	v := d.getOrder(without.OrderID)
	if v.OrderNumber != "" || v.OrderRevision != 2 || len(v.Amendments) != 1 || !strings.HasPrefix(v.Amendments[0].Number, "SCA-") || applied.RowVersion == 0 {
		t.Fatalf("the unnumbered order amended: number %q, revision %d, amendments %+v", v.OrderNumber, v.OrderRevision, v.Amendments)
	}
	// It takes its number when its sales contract is generated: nobody numbered it in between.
	late, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(without.OrderID, 2, v.OrderHash, trdapi.DocumentSalesContract, d.sc, d.scSeq))
	d.must(err)
	if after := d.getOrder(without.OrderID); after.OrderNumber != late.Number || late.Number == "" || after.RowVersion != v.RowVersion {
		t.Fatalf("the order after its S/C %q: %q", late.Number, after.OrderNumber)
	}
}

// A company without a number sequence for a document of the sales chain is refused that
// document's number and with it the command — the fixture of every other test of the chain puts
// the three sequences in force (salesNumbers) — and is told at /args/sequence_ref what to do.
func TestACompanyWithoutASequenceIsRefusedItsNumber(t *testing.T) {
	w := newWorld(t)
	ctx := w.actor("human.1", allPermissions...)
	args := w.readyArgs(ctx)
	w.draftRfq(ctx, args, "rfq.1")
	_, err := w.c.INQ.ConfirmRfqScope(ctx, inqapi.ConfirmRfqScope{IdempotencyKey: w.key(), RfqID: "rfq.1", ExpectedVersion: 1, EvidenceIDs: []string{"src.1"}})
	if code(err) != polapi.CodeConfigNotActive || path(err) != "/args/sequence_ref" ||
		reason(err) != "No number sequence is in force for document type rfq; publish one, or name the sequence to use" {
		t.Fatalf("an inquiry confirmed in a company without a sequence: %v (%s)", err, reason(err))
	}
	if n, status := w.rfqNumber(ctx, "rfq.1"); n != "" || status != "draft" || w.count("company.A", "brant_pol.issued_number") != 0 {
		t.Fatalf("the inquiry after the refusal: %q, %s", n, status)
	}
}

// Over HTTP: the three commands take sequence_ref as an optional member, the reads carry the
// numbers under the member names the contract states, the lists find a document by its number, and
// a refusal of the sequence is answered at /args/sequence_ref. The read of an inquiry answers what
// its 200 schema says, number included.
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

	// An inquiry: the fixture's is confirmed and numbered; a second one is confirmed over HTTP naming
	// the sequence.
	stored, err := d.c.INQ.GetRfq(d.author, "rfq.1")
	d.must(err)
	draft := inqapi.SaveRfq{RfqID: "rfq.http", CustomerID: stored.CustomerID, ContactID: stored.ContactID, SourceIDs: stored.SourceIDs,
		UnresolvedFields: []string{}}
	for _, l := range stored.Lines {
		draft.Lines = append(draft.Lines, l.RfqLine)
	}
	draft.IdempotencyKey = d.key()
	_, err = d.c.INQ.SaveRfq(d.author, draft)
	d.must(err)
	args := map[string]any{"id": "rfq.http", "expected_version": 1, "evidence_ids": stored.SourceIDs}
	wrong := map[string]any{"id": "rfq.http", "expected_version": 1, "evidence_ids": stored.SourceIDs, "sequence_ref": seq("order.seq")}
	if status, out := ed.try("inq", inqapi.Contract, "rfq.confirm_scope", wrong); status != 422 || out["code"] != kernel.CodeReferenceInvalid ||
		brcDig(out, "field_errors", 0, "path") != "/args/sequence_ref" {
		t.Fatalf("an inquiry numbered from the orders' sequence: %d %v", status, out)
	}
	args["sequence_ref"] = seq("rfq.seq")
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

	// An order: activated over HTTP naming the sequence.
	o := d.legalDraftOrder("quote.h1")
	rvw := d.reviewed(o, "review.h1")
	activate := map[string]any{"order_id": o.ObjectID, "expected_version": rvw.RowVersion, "review_id": "review.h1", "sequence_ref": seq("quote.seq")}
	if status, out := ed.try("trd", trdapi.Contract, "order.activate", activate); status != 422 || out["code"] != kernel.CodeReferenceInvalid ||
		brcDig(out, "field_errors", 0, "path") != "/args/sequence_ref" {
		t.Fatalf("an order numbered from the quotes' sequence: %d %v", status, out)
	}
	activate["sequence_ref"] = seq("order.seq")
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

	// An amendment: applied over HTTP naming the sequence.
	v := d.getOrder(o.ObjectID)
	prepared, err := d.c.TRD.PrepareAmendment(d.author, d.amendCmd(o.ObjectID, "amendment.h1", 0, v.OrderRevision, v.OrderHash, "110"))
	d.must(err)
	decided := d.decidedAmendment(o.ObjectID, "amendment.h1", prepared.RowVersion)
	d.readyToApply(o.ObjectID, "amendment.h1")
	ed.command("trd", trdapi.Contract, "order.amendment.apply", map[string]any{"order_id": o.ObjectID, "amendment_id": "amendment.h1",
		"expected_version": decided.RowVersion, "sequence_ref": seq("amendment.seq")})
	_, order = ed.do("GET", api+"/trd/orders/"+o.ObjectID, nil)
	if brcDig(order, "amendments", 0, "number") != "SCA-"+year+"-00001" || order["order_number"] != want {
		t.Fatalf("the amended order over HTTP: %v, amendment %v", order["order_number"], brcDig(order, "amendments", 0, "number"))
	}
}
