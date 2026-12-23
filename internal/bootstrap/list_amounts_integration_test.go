//go:build integration

package bootstrap_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// about is an amount as a list states it: "USD 96000/2" is 960.00 USD; "" when the row states none.
func about(currency, minor string, minorUnits *int) string {
	if currency == "" && minor == "" && minorUnits == nil {
		return ""
	}
	if minorUnits == nil {
		return currency + " " + minor + " without its decimal places"
	}
	return fmt.Sprintf("%s %s/%d", currency, minor, *minorUnits)
}

// trd/quotes says of a quote the payable total of its latest frozen revision and the number of its active one, or of the
// one that was active last, each with the revision it is of, at every step of a quote's life; it finds the quote by the
// number of any of its revisions, for those who see it. A customer response keeps the number of the revision it answers.
// The reader has no permission of POL, whose decimal places the amounts state.
func TestQuoteListSaysTheNumberAndTheAmount(t *testing.T) {
	q := newOrderWorld(t)
	reader := q.regrant("amounts.reader", "company", []string{"trd.read"})
	stranger := q.regrant("amounts.stranger", "own", []string{"trd.read"})
	listed := func(query trdapi.QuoteListQuery) map[string]trdapi.QuoteSummary {
		t.Helper()
		p, err := q.c.TRD.ListQuotes(reader, query)
		q.must(err)
		rows := map[string]trdapi.QuoteSummary{}
		for _, r := range p.Quotes {
			rows[r.QuoteID] = r
		}
		return rows
	}
	says := func(step, id, amount string, of int64, number string, numbered int64) {
		t.Helper()
		r := listed(trdapi.QuoteListQuery{})[id]
		if got := about(r.Currency, r.PayableMinor, r.MinorUnits); got != amount || max(deref(r.AmountRevision), 0) != of ||
			r.QuoteNumber != number || max(deref(r.QuoteNumberRevision), 0) != numbered {
			t.Errorf("%s: %s is listed with %q of revision %d and number %q of revision %d, want %q of %d and %q of %d", step, id, got,
				deref(r.AmountRevision), r.QuoteNumber, deref(r.QuoteNumberRevision), amount, of, number, numbered)
		}
		for _, rev := range q.getQuote(id).Revisions {
			if rev.Revision == of && rev.Calculation.PayableMinor != r.PayableMinor {
				t.Errorf("%s: quote.get says %s of revision %d of %s, the list %s", step, rev.Calculation.PayableMinor, of, id, r.PayableMinor)
			}
			if rev.Revision == numbered && rev.Formal.Number != number {
				t.Errorf("%s: quote.get says number %s of revision %d of %s, the list %s", step, rev.Formal.Number, numbered, id, number)
			}
		}
	}
	// priced revises revision 1 of quote id, sets the unit price and freezes the new revision: 120 PCS at it.
	priced := func(id, price string) trdapi.FreezeReceipt {
		t.Helper()
		_, err := q.c.TRD.Revise(q.author, trdapi.Revise{IdempotencyKey: q.key(), QuoteID: id, ExpectedVersion: q.getQuote(id).RootVersion, BaseRevision: 1})
		q.must(err)
		v := q.getQuote(id)
		d := q.data()
		d.Lines[0].UnitPrice = price
		saved, err := q.saveQuote(q.author, id, v.RootVersion, d)
		q.must(err)
		f, err := q.freezeQuote(q.author, id, saved.RowVersion, v.WorkingRevision)
		q.must(err)
		return f
	}
	// replaced has the frozen revision f of quote id approved to replace active, and replace it.
	replaced := func(id string, f trdapi.FreezeReceipt, active int64) {
		t.Helper()
		name := fmt.Sprintf("%s.%d", id, f.BusinessRevision)
		s, err := q.c.TRD.SubmitReview(q.author, trdapi.SubmitReview{IdempotencyKey: q.key(), QuoteID: id, ExpectedVersion: q.getQuote(id).RootVersion,
			BusinessRevision: f.BusinessRevision, ReviewRequestID: "review." + name, TargetCommand: trdapi.TargetReplace, ExpectedActiveRevision: active})
		q.must(err)
		d, err := q.c.TRD.DecideReview(q.reviewer, q.approval(id, s.RowVersion, "review."+name, f.BusinessHash, "approval."+name))
		q.must(err)
		cmd := q.replaceCmd(id, d.RowVersion, f.BusinessRevision, "approval."+name)
		cmd.ExpectedActiveRevision = active
		_, err = q.c.TRD.Replace(q.author, cmd)
		q.must(err)
	}

	q.drafted("quote.life")
	says("a draft", "quote.life", "", 0, "", 0)
	f, err := q.freezeQuote(q.author, "quote.life", 1, 1)
	q.must(err)
	says("frozen", "quote.life", "USD 96000/2", 1, "", 0)
	_, err = q.submit(q.author, "quote.life", f.RowVersion, 1, "review.life")
	q.must(err)
	d, err := q.c.TRD.DecideReview(q.reviewer, q.approval("quote.life", f.RowVersion+1, "review.life", f.BusinessHash, "approval.life"))
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.life", d.RowVersion, 1, "approval.life"))
	q.must(err)
	says("active", "quote.life", "USD 96000/2", 1, number(1), 1)
	_, err = q.c.TRD.RecordResponse(q.author, q.reply("response.life", "quote.life", 1, f.BusinessHash, trdapi.ClassificationConditional,
		time.Now(), trdapi.ArrivalChannelServer))
	q.must(err)
	second := priced("quote.life", "9.0000")
	says("a second revision frozen", "quote.life", "USD 108000/2", 2, number(1), 1)
	replaced("quote.life", second, 1)
	says("the second active", "quote.life", "USD 108000/2", 2, number(2), 2)
	_, err = q.c.TRD.Revise(q.author, trdapi.Revise{IdempotencyKey: q.key(), QuoteID: "quote.life", ExpectedVersion: q.getQuote("quote.life").RootVersion,
		BaseRevision: 2})
	q.must(err)
	says("a third revision begun", "quote.life", "USD 108000/2", 2, number(2), 2)
	_, err = q.c.TRD.Cancel(q.author, trdapi.Cancel{IdempotencyKey: q.key(), QuoteID: "quote.life", ExpectedVersion: q.getQuote("quote.life").RootVersion,
		BusinessRevision: 2, Reason: "客户改期", Evidence: q.proof})
	q.must(err)
	says("the active revision cancelled", "quote.life", "USD 108000/2", 2, number(2), 2)

	// Revision 3 becomes active before revision 2 does: the number is that of the revision in force, not the highest one's.
	q.activated("quote.back")
	two, three := priced("quote.back", "9.0000"), priced("quote.back", "10.0000")
	replaced("quote.back", three, 1)
	replaced("quote.back", two, 3)
	says("an earlier revision in force", "quote.back", "USD 120000/2", 3, number(5), 2)

	for number, want := range map[string]string{number(1): "quote.life", number(2): "quote.life", number(3): "quote.back", number(4): "quote.back",
		number(5): "quote.back", number(6): ""} {
		if rows := listed(trdapi.QuoteListQuery{QuoteNumber: number}); (want == "") != (len(rows) == 0) || (want != "" && (len(rows) != 1 || rows[want].QuoteID != want)) {
			t.Errorf("the quotes of number %s: %v, want %q", number, rows, want)
		}
		if p, err := q.c.TRD.ListQuotes(stranger, trdapi.QuoteListQuery{QuoteNumber: number}); err != nil || len(p.Quotes) != 0 {
			t.Errorf("who sees no quote is answered %+v for number %s, %v", p.Quotes, number, err)
		}
	}
	if _, err = q.c.TRD.ListQuotes(reader, trdapi.QuoteListQuery{QuoteNumber: "qt 1"}); code(err) != kernel.CodeSchemaInvalid || path(err) != "/quote_number" {
		t.Errorf("something that is no number: %v", err)
	}
	responses, err := q.c.TRD.ListResponses(reader, trdapi.ResponseListQuery{})
	q.must(err)
	if len(responses.Responses) != 1 || responses.Responses[0].QuoteNumber != number(1) {
		t.Errorf("the response to revision 1, called %s: %+v", number(1), responses.Responses)
	}

	// Over HTTP: the parameter reaches the list, and a row without a number or an amount has no member for it.
	q.drafted("quote.new")
	l := newListProof(t, q.world, "trade", "editor", "amounts.mate", "trd.read", "trd.audit")
	const quotes = apiRoot + "/trd/quotes"
	if status, body := l.reader.do(http.MethodGet, quotes+"?quote_number="+number(4), nil); status != http.StatusOK || len(body["quotes"].([]any)) != 1 {
		t.Errorf("GET %s by a number: %d %v", quotes, status, body)
	}
	if back := oneOf(l.reader, quotes, "quotes", is("quote_id", "quote.back")); back["minor_units"] != 2.0 || back["amount_revision"] != 3.0 ||
		back["quote_number_revision"] != 2.0 || back["currency"] != "USD" || back["payable_minor"] != "120000" || back["quote_number"] != number(5) {
		t.Errorf("GET %s says %v", quotes, back)
	}
	fresh := oneOf(l.reader, quotes, "quotes", is("quote_id", "quote.new"))
	for _, member := range []string{"currency", "payable_minor", "minor_units", "amount_revision", "quote_number", "quote_number_revision"} {
		if v, ok := fresh[member]; ok {
			t.Errorf("a draft says %s %v", member, v)
		}
	}
}

// trd/orders says of an order the payable total of its current revision, which order.snapshot.get states: of the whole
// quote, of the part an order takes of it, and of what an amendment left; and when it became active, which a draft did not.
func TestOrderListSaysTheAmountAndWhenItBecameActive(t *testing.T) {
	q := newOrderWorld(t)
	reader := q.regrant("amounts.reader", "company", []string{"trd.read"})
	q.prepared("draft")
	q.activeOrder("whole")
	q.activeOrder("changed")
	q.applyAmend("order.changed", "amendment.1", "140")
	q.applyAmend("order.changed", "amendment.2", "130")
	q.activePartial(q.multiAccepted("cap", "1200", false), "order.part", "700")

	page, err := q.c.TRD.ListOrders(reader, trdapi.OrderListQuery{})
	q.must(err)
	want := map[string]string{"order.draft": "USD 96000/2", "order.whole": "USD 96000/2", "order.changed": "USD 104000/2", "order.part": "USD 560000/2"}
	if len(page.Orders) != len(want) {
		t.Fatalf("the orders %+v", page.Orders)
	}
	for _, o := range page.Orders {
		v := q.getOrder(o.OrderID)
		s, err := q.c.TRD.GetOrderSnapshot(reader, o.OrderID)
		q.must(err)
		if got := about(o.Currency, o.PayableMinor, o.MinorUnits); got != want[o.OrderID] || o.PayableMinor != s.PayableMinor || o.Currency != s.CurrencyRef.ID ||
			o.OrderRevision != s.Binding.OrderRevision {
			t.Errorf("%s is listed with %q of revision %d, want %q; order.snapshot.get says %s %s of revision %d", o.OrderID, got, o.OrderRevision,
				want[o.OrderID], s.CurrencyRef.ID, s.PayableMinor, s.Binding.OrderRevision)
		}
		if o.OrderID == "order.draft" {
			if !o.ActivatedAt.IsZero() {
				t.Errorf("a draft became active at %v", o.ActivatedAt)
			}
		} else if len(v.Commits) != 1 || o.ActivatedAt.IsZero() || !o.ActivatedAt.Equal(v.Commits[0].CommittedAt) {
			t.Errorf("%s became active at %v, order.get says %+v", o.OrderID, o.ActivatedAt, v.Commits)
		}
	}
}

// pur/purchase_commitments says of a commitment the total its document in force adds up to, which CommitmentRef v1 states:
// the draft's, that of the last change applied, and after the cancellation still that.
func TestCommitmentListSaysTheTotalInForce(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	d, err := w.prepare(w.author, "purchase.total", "120", "offer.1")
	w.must(err)
	c.x.issued("commitment.1", d)
	says := func(step, want string, revision int64) {
		t.Helper()
		p, err := w.pur.ListCommitments(w.author, purapi.CommitmentListQuery{})
		w.must(err)
		refs, err := w.pur.ResolveCommitments(w.author, []string{"commitment.1"})
		w.must(err)
		if len(p.Commitments) != 1 {
			t.Fatalf("%s: %+v", step, p.Commitments)
		}
		e, ref := p.Commitments[0], refs["commitment.1"]
		if got := about(e.Currency, e.GrossMinor, e.MinorUnits); got != want || deref(e.Revision) != revision ||
			about(ref.Currency, ref.GrossMinor, &ref.MinorUnits) != want || ref.Revision != revision {
			t.Errorf("%s: listed with %q at revision %d, want %q at %d; CommitmentRef v1 says %+v", step, got, deref(e.Revision), want, revision, ref)
		}
	}
	says("as drafted", "USD "+d.GrossMinor+"/2", 1)
	c.approved("change.1", "commitment.1", 1, changeLine("110", "offer.1", ""))
	says("a change approved and not applied", "USD "+d.GrossMinor+"/2", 1)
	_, err = c.apply(w.author, "change.1", 2)
	w.must(err)
	says("changed", "USD 55000/2", 2)
	version := c.x.p.view(w.author, "commitment.1").RowVersion
	_, err = c.cancel(w.author, "commitment.1", version)
	w.must(err)
	says("cancelled", "USD 55000/2", 3)
	if d.GrossMinor != "60000" {
		t.Errorf("120 PCS at 5.00 USD: %s", d.GrossMinor)
	}
}
