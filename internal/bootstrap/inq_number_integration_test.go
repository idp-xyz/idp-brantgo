//go:build integration

package bootstrap_test

import (
	"context"
	"regexp"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The formal number of a customer inquiry (S7-12 batch 1; numbering design chapter 02, row 1):
// rfq.confirm_scope has POL issue a number of document type rfq for the RFQ before INQ's
// transaction and stores it as the RFQ becomes ready.

// issuedFor returns the numbers POL holds in company.A for business reference ref of documentType,
// read as ctx.
func (w *world) issuedFor(ctx context.Context, documentType, ref string) []polapi.IssuedNumber {
	w.t.Helper()
	page, err := w.c.POL.ListIssuedNumbers(ctx, polapi.IssuedNumberQuery{DocumentType: documentType, BusinessRef: ref})
	w.must(err)
	return page.Numbers
}

// draftRfq saves a complete draft like readyArgs' as RFQ id (readyArgs registered its references).
func (w *world) draftRfq(ctx context.Context, args inqapi.SaveRfq, id string) {
	w.t.Helper()
	args.RfqID, args.IdempotencyKey = id, ""
	_, err := w.save(ctx, args)
	w.must(err)
}

func (w *world) rfqNumber(ctx context.Context, id string) (number, status string) {
	w.t.Helper()
	v, err := w.c.INQ.GetRfq(ctx, id)
	w.must(err)
	return v.Number, v.Status
}

// A confirmed inquiry has its number: the read by ID and the list show it, the list finds the
// inquiry by it, the event that announces the confirmed scope carries it, and POL holds it for the
// RFQ ID from the sequence in force for inquiries. A draft has none. The same confirmation sent
// again is a replay and issues nothing; the number stays when the inquiry is closed.
func TestAConfirmedInquiryTakesItsNumber(t *testing.T) {
	w := newWorld(t)
	w.salesNumbers()
	ctx := w.actor("human.1", allPermissions...)
	args := w.readyArgs(ctx)
	w.draftRfq(ctx, args, "rfq.1")
	w.draftRfq(ctx, args, "rfq.2")
	if n, status := w.rfqNumber(ctx, "rfq.1"); n != "" || status != inqapi.StatusDraft {
		t.Fatalf("a draft: number %q, %s", n, status)
	}
	confirm := inqapi.ConfirmRfqScope{IdempotencyKey: "k.confirm", RfqID: "rfq.1", ExpectedVersion: 1, EvidenceIDs: []string{"src.1"}}
	ready, err := w.c.INQ.ConfirmRfqScope(ctx, confirm)
	w.must(err)
	want := "INQ-" + shanghaiYear() + "-00001"
	if n, status := w.rfqNumber(ctx, "rfq.1"); n != want || status != inqapi.StatusReady {
		t.Fatalf("the confirmed inquiry: number %q, %s; want %s", n, status, want)
	}
	// The list shows it and finds the inquiry by it.
	all, err := w.c.INQ.ListRfqs(ctx, inqapi.RfqQuery{})
	w.must(err)
	for _, r := range all.Rfqs {
		if (r.RfqID == "rfq.1") != (r.Number == want) || (r.RfqID != "rfq.1" && r.Number != "") {
			t.Fatalf("the list: %+v", all.Rfqs)
		}
	}
	found, err := w.c.INQ.ListRfqs(ctx, inqapi.RfqQuery{Number: want})
	if err != nil || len(found.Rfqs) != 1 || found.Rfqs[0].RfqID != "rfq.1" || found.Rfqs[0].Number != want {
		t.Fatalf("the list by number: %+v, %v", found, err)
	}
	if none, err := w.c.INQ.ListRfqs(ctx, inqapi.RfqQuery{Number: "INQ-1999-00001"}); err != nil || len(none.Rfqs) != 0 {
		t.Fatalf("the list by a number no inquiry has: %+v, %v", none, err)
	}
	if _, err = w.c.INQ.ListRfqs(ctx, inqapi.RfqQuery{Number: "inq 1"}); code(err) != kernel.CodeSchemaInvalid || path(err) != "/number" {
		t.Fatalf("the list by something that is no number: %v", err)
	}
	// The event that announces the confirmed scope to other contexts names the inquiry by it too.
	var confirmed []event
	for _, e := range w.events("company.A", inqapi.Source) {
		if e.Type == inqapi.EventRfqScopeConfirmed {
			confirmed = append(confirmed, e)
		}
	}
	if len(confirmed) != 1 || confirmed[0].Payload["number"] != want || confirmed[0].Payload["rfq_id"] != "rfq.1" {
		t.Fatalf("the event: %+v", confirmed)
	}
	// POL holds the number for the RFQ, from the sequence in force for inquiries, issued by the
	// confirming human.
	issued := w.issuedFor(ctx, polapi.DocumentTypeRfq, "rfq.1")
	if len(issued) != 1 || issued[0].Number != want || issued[0].Sequence != (polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "rfq.seq", Revision: 1}) ||
		issued[0].IssuedBy.ID != "human.1" || issued[0].Value != 1 {
		t.Fatalf("POL's record: %+v", issued)
	}
	// The same confirmation again is a replay: nothing is issued.
	again, err := w.c.INQ.ConfirmRfqScope(ctx, confirm)
	if err != nil || !again.Replayed || again.RowVersion != ready.RowVersion || w.count("company.A", "brant_pol.issued_number") != 1 {
		t.Fatalf("the replay: %+v, %v", again, err)
	}
	// The next inquiry takes the next number, and a closed inquiry keeps its own.
	_, err = w.confirm(ctx, "rfq.2", 1, "src.1")
	w.must(err)
	_, err = w.c.INQ.CloseRfq(ctx, inqapi.CloseRfq{IdempotencyKey: w.key(), RfqID: "rfq.1", ExpectedVersion: ready.RowVersion, Reason: "客户不再推进"})
	w.must(err)
	first, status := w.rfqNumber(ctx, "rfq.1")
	if second, _ := w.rfqNumber(ctx, "rfq.2"); first != want || status != inqapi.StatusClosed || second != "INQ-"+shanghaiYear()+"-00002" {
		t.Fatalf("after the second confirmation and the close: %q (%s), %q", first, status, second)
	}
}

// An inquiry is numbered by the company's numbering rule in force for inquiries and by nothing else
// (the owner's decision of 2026-12-02: which rule numbers a document is determinate, and there is
// no falling back). The confirmation names no sequence. With no rule in force it is refused
// CONFIG_NOT_ACTIVE at the RFQ with a reason an administrator can act on — a standard rule that is
// only drafted, a rule that was retired and another document type's rule in force stand in for
// nothing — and the draft stays a draft with no number taken. With a rule in force it takes that
// rule's number, in whatever format the rule has (here one that counts months). A rule is changed
// by a new revision of its own configuration: the next inquiry follows it, and an inquiry already
// numbered keeps its number. A company that has two rules in force for the type, from rows that
// predate the one-rule invariant, is refused BUSINESS_KEY_CONFLICT naming both until one is
// retired: nothing is chosen for it. The number is issued as the confirming human, who needs
// number.issue.
func TestAnInquiryIsNumberedByTheCompanysRuleAndNothingElse(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	ctx := w.actor("human.1", allPermissions...)
	args := w.readyArgs(ctx)
	for _, id := range []string{"rfq.1", "rfq.2", "rfq.3", "rfq.4"} {
		w.draftRfq(ctx, args, id)
	}
	confirm := func(as context.Context, id string) error {
		_, err := w.c.INQ.ConfirmRfqScope(as, inqapi.ConfirmRfqScope{IdempotencyKey: w.key(), RfqID: id, ExpectedVersion: 1, EvidenceIDs: []string{"src.1"}})
		return err
	}
	untouched := func(id, when string) {
		t.Helper()
		if n, status := w.rfqNumber(ctx, id); n != "" || status != inqapi.StatusDraft || len(w.issuedFor(ctx, polapi.DocumentTypeRfq, id)) != 0 {
			t.Fatalf("%s: %s is %s with number %q, POL holds %v", when, id, status, n, w.issuedFor(ctx, polapi.DocumentTypeRfq, id))
		}
	}
	const noRule = "This company has no numbering rule in force for 客户询价 (document type rfq); publish one in 设置 › 单据编号"
	refused := func(when string) {
		t.Helper()
		err := confirm(ctx, "rfq.1")
		if code(err) != polapi.CodeConfigNotActive || path(err) != "/args/id" || reason(err) != noRule {
			t.Fatalf("%s: %v (%s)", when, err, reason(err))
		}
		untouched("rfq.1", when)
	}
	win := newWindow()
	sequence := func(id, documentType, template, reset string, publish bool) polapi.ConfigRef {
		return w.configure(editor, reviewer, polapi.KindNumberSequence, id, 0, win.from, time.Time{},
			polapi.ConfigData{NumberSequence: ptr(templateSequence(documentType, template, reset, "Asia/Shanghai"))}, publish)
	}
	// No rule at all; then the standard rule as a draft nobody published; then a rule that was
	// retired; then another document type's rule in force: nothing stands in.
	refused("no rule")
	sequence("number.rfq", polapi.DocumentTypeRfq, "INQ-{yyyy}-{seq:6}", polapi.ResetAnnual, false)
	refused("the standard rule drafted, not published")
	old := sequence("rfq.old", polapi.DocumentTypeRfq, "RO-{yyyy}-{seq:5}", polapi.ResetAnnual, true)
	_, err := w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: old.Kind, ConfigID: old.ConfigID, ExpectedVersion: 2, Reason: "停用"})
	w.must(err)
	refused("a retired rule")
	sequence("quote.seq", polapi.DocumentTypeQuote, "QT-{yyyy}-{seq:5}", polapi.ResetAnnual, true)
	refused("the quotes' rule in force")
	if n := w.count("company.A", "brant_pol.issued_number"); n != 0 {
		t.Fatalf("refused confirmations took %d numbers", n)
	}
	// The rule in force, counting months.
	monthly := sequence("rfq.monthly", polapi.DocumentTypeRfq, "RQ-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, true)
	w.must(confirm(ctx, "rfq.1"))
	first, _ := w.rfqNumber(ctx, "rfq.1")
	issued := w.issuedFor(ctx, polapi.DocumentTypeRfq, "rfq.1")
	if !regexp.MustCompile(`^RQ-\d{6}-0001$`).MatchString(first) || len(issued) != 1 || issued[0].Number != first || issued[0].Sequence != monthly ||
		first != "RQ-"+issued[0].Period+"-0001" {
		t.Fatalf("numbered by the rule in force, monthly: %q, %+v", first, issued)
	}
	period := issued[0].Period
	// The rule is changed by a new revision of its own configuration: the next inquiry follows the
	// rule as it is now, and the inquiry already numbered keeps its number.
	changed := templateSequence(polapi.DocumentTypeRfq, "RQ-{yyyy}{mm}-{seq:6}", polapi.ResetMonthly, "Asia/Shanghai")
	saved, err := w.saveConfig(editor, polapi.KindNumberSequence, "rfq.monthly", 2, win.from, time.Time{}, polapi.ConfigData{NumberSequence: &changed})
	w.must(err)
	_, err = w.publish(reviewer, polapi.KindNumberSequence, "rfq.monthly", saved.RowVersion, 2)
	w.must(err)
	w.must(confirm(ctx, "rfq.2"))
	second, _ := w.rfqNumber(ctx, "rfq.2")
	if again, _ := w.rfqNumber(ctx, "rfq.1"); second != "RQ-"+period+"-000002" || again != first {
		t.Fatalf("after the rule's new revision: the next inquiry %q, the first %q (was %q)", second, again, first)
	}
	// A company from before the one-rule invariant: a second rule of the type in force, stored as
	// such a company has it. Nothing is chosen for it.
	w.publishedBeforeTheRule("rfq.legacy", `{"document_type":"rfq","prefix":"RL-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	err = confirm(ctx, "rfq.3")
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/id" || reason(err) !=
		"This company has 2 numbering rules in force for 客户询价 (document type rfq) (rfq.legacy revision 1, rfq.monthly revision 2); retire all but one in 设置 › 单据编号" {
		t.Fatalf("two rules in force: %v (%s)", err, reason(err))
	}
	untouched("rfq.3", "two rules in force")
	// Without number.issue there is no confirmation, and nothing is said of the company's rules.
	plain := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "human.2"),
		Permissions: without(allPermissions, "number.issue"), DataScope: "company"})
	if err = confirm(plain, "rfq.4"); code(err) != kernel.CodePermissionDenied {
		t.Fatalf("a confirmation without number.issue: %v", err)
	}
	untouched("rfq.4", "without number.issue")
	// One of the two retired: the other is the rule, and the numbered inquiries keep their numbers.
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: monthly.Kind, ConfigID: monthly.ConfigID, ExpectedVersion: 4, Reason: "改用旧规则"})
	w.must(err)
	w.must(confirm(ctx, "rfq.3"))
	third, _ := w.rfqNumber(ctx, "rfq.3")
	a, _ := w.rfqNumber(ctx, "rfq.1")
	b, _ := w.rfqNumber(ctx, "rfq.2")
	if third != "RL-"+shanghaiYear()+"-00001" || a != first || b != second {
		t.Fatalf("after one rule was retired: %q; the numbered inquiries %q and %q", third, a, b)
	}
}

// What a confirmation that does not commit leaves. One that INQ refuses takes no number: it is
// judged before POL is asked. One that was rolled back after POL answered leaves the number with
// the RFQ's business reference, and the confirmation sent again confirms with that number, not the
// next one. Two confirmations of one inquiry at once have one winner, and the inquiry one number.
func TestAnInquirysNumberAcrossARefusalARollbackAndARace(t *testing.T) {
	w := newWorld(t)
	w.salesNumbers()
	ctx := w.actor("human.1", allPermissions...)
	args := w.readyArgs(ctx)
	for _, id := range []string{"rfq.1", "rfq.2", "rfq.3"} {
		w.draftRfq(ctx, args, id)
	}
	seq := polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "rfq.seq", Revision: 1}
	year := shanghaiYear()
	// Refused by INQ: the wrong version, evidence that does not cover the sources, an open question.
	_, err := w.confirm(ctx, "rfq.1", 7, "src.1")
	if code(err) != kernel.CodeVersionConflict {
		t.Fatalf("a confirmation at another version: %v", err)
	}
	if _, err = w.confirm(ctx, "rfq.1", 1, "evidence.unknown"); err == nil {
		t.Fatal("a confirmation on evidence nobody registered was accepted")
	}
	open := args
	open.RfqID, open.UnresolvedFields, open.IdempotencyKey = "rfq.open", []string{"客户未给出交期"}, ""
	_, err = w.save(ctx, open)
	w.must(err)
	if _, err = w.confirm(ctx, "rfq.open", 1, "src.1"); code(err) != kernel.CodeDraftNotReady {
		t.Fatalf("a confirmation with an open question: %v", err)
	}
	if n := w.count("company.A", "brant_pol.issued_number"); n != 0 {
		t.Fatalf("refused confirmations took %d numbers", n)
	}
	// Rolled back after POL answered: POL holds a number for rfq.1 and INQ nothing. (The state is
	// made by asking POL as the confirmation's preparation does.)
	held, err := w.issue(ctx, seq, "rfq.1")
	w.must(err)
	if n, status := w.rfqNumber(ctx, "rfq.1"); held != "INQ-"+year+"-00001" || n != "" || status != inqapi.StatusDraft {
		t.Fatalf("after the rollback: POL %q, the RFQ %q (%s)", held, n, status)
	}
	// Another inquiry is confirmed meanwhile and takes the next number.
	_, err = w.confirm(ctx, "rfq.2", 1, "src.1")
	w.must(err)
	// The confirmation sent again takes the number its reference has.
	_, err = w.confirm(ctx, "rfq.1", 1, "src.1")
	w.must(err)
	first, _ := w.rfqNumber(ctx, "rfq.1")
	second, _ := w.rfqNumber(ctx, "rfq.2")
	if first != held || second != "INQ-"+year+"-00002" || w.count("company.A", "brant_pol.issued_number") != 2 {
		t.Fatalf("after the retry: rfq.1 %q, rfq.2 %q, %d numbers", first, second, w.count("company.A", "brant_pol.issued_number"))
	}
	// Two confirmations of rfq.3 at once.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = w.c.INQ.ConfirmRfqScope(ctx, inqapi.ConfirmRfqScope{IdempotencyKey: w.key(), RfqID: "rfq.3", ExpectedVersion: 1,
				EvidenceIDs: []string{"src.1"}})
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch code(err) {
		case "OK":
			won++
		case kernel.CodeVersionConflict, kernel.CodeInvalidState:
		default:
			t.Fatalf("a confirmation that lost the race: %v", err)
		}
	}
	third, status := w.rfqNumber(ctx, "rfq.3")
	issued := w.issuedFor(ctx, polapi.DocumentTypeRfq, "rfq.3")
	if won != 1 || status != inqapi.StatusReady || third != "INQ-"+year+"-00003" || len(issued) != 1 || issued[0].Number != third ||
		w.count("company.A", "brant_pol.issued_number") != 3 {
		t.Fatalf("the race: %d winners (%v), rfq.3 %q (%s), POL %+v", won, errs, third, status, issued)
	}
}
