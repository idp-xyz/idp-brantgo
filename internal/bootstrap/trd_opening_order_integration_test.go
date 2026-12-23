//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Opening orders (F11, baseline 11.2; TRD-INV-027; order.opening.record, order.opening.decide and its
// check) on the order world: "editor" (the author) records the open orders of the old system, "reviewer"
// decides them. The whole chains to the order's close are s5_opening_order_integration_test.go's. The
// data are synthetic: no customer's own open orders were at hand.

// openingCmd records order order.<id>, the old system's order number: 120 of its 150 PCS of sku.1 are open
// at 8 USD. Its cutoff is an hour ago.
func (q *trdWorld) openingCmd(id, number string) trdapi.RecordOpeningOrder {
	return trdapi.RecordOpeningOrder{IdempotencyKey: q.key(), OrderID: "order." + id, ReviewID: "review." + id, OldNumber: number,
		ContractDate: "2026-08-03", CutoffAt: kernel.FormatTimestamp(time.Now().Add(-time.Hour)), Evidence: q.proof, IssuerRef: tref(q.company),
		CustomerRef: trdapi.PartyRef{PartyID: "customer.1", Revision: 2}, ContactRef: trdapi.ContactRef{ContactID: "contact.1", RowVersion: 2},
		CustomerAddressRefs: []trdapi.AddressRoleRef{{PartyID: "customer.1", PartyRevision: 2, AddressID: "hq"}}, CurrencyRef: tref(q.usd),
		Terms: trdapi.AmendmentTerms{TradeTermsRef: tref(q.trade), NamedPlaceRef: dehamPlace, PaymentTermsRef: tref(q.payment), Delivery: handover},
		Lines: []trdapi.OpeningLine{{LineID: "L1", Sku: trdapi.SkuRef{SkuID: "sku.1", SpecRevision: q.spec}, ContractQuantity: "150", ShippedQuantity: "30",
			UnitRef: tref(q.pcs), UnitPrice: "8.00", PriceBasisQuantity: "1", DiscountRatio: "0", TaxApplicationRef: tref(q.sale)}}}
}

func (q *trdWorld) openingRecorded(id, number string) trdapi.OrderReceipt {
	q.t.Helper()
	r, err := q.c.TRD.RecordOpeningOrder(q.author, q.openingCmd(id, number))
	q.must(err)
	return r
}

func (q *trdWorld) openingDecision(o trdapi.OrderReceipt, decision string) trdapi.DecideOpeningOrder {
	id := strings.TrimPrefix(o.ObjectID, "order.")
	d := trdapi.DecideOpeningOrder{IdempotencyKey: q.key(), OrderID: o.ObjectID, ExpectedVersion: 1, ReviewID: "review." + id, OrderHash: o.OrderHash,
		Decision: decision}
	if decision == trdapi.DecisionReject {
		d.Reason = "旧订单已在旧系统取消"
	}
	return d
}

// openingActive records order.<id>, readies it for the guards of STL and CNX and has the reviewer approve it.
func (q *trdWorld) openingActive(id, number string) trdapi.OrderReceipt {
	q.t.Helper()
	o := q.openingRecorded(id, number)
	q.readyToActivate(o.ObjectID)
	r, err := q.c.TRD.DecideOpeningOrder(q.reviewer, q.openingDecision(o, trdapi.DecisionApprove))
	q.must(err)
	return r
}

// fieldsOf are the paths of a rejection with their reasons.
func fieldsOf(err error) map[string]string {
	out := map[string]string{}
	if rej, ok := kernel.AsRejection(err); ok {
		for _, f := range rej.Fields {
			out[f.Path] = f.Reason
		}
	}
	return out
}

// The way of an opening order: checked without a trace, recorded by one person, refused to that person and
// to the commands of an order with a quote, asked compliance and credit, approved by another person — and
// from then on an active order of what was still open, which says where it comes from and nothing it has
// not: no quote, no acceptance, no cost estimate, no analysis rate.
func TestOpeningOrderIsRecordedByOnePersonAndApprovedByAnother(t *testing.T) {
	q := newCreditOrderWorld(t, "")
	cmd := q.openingCmd("o1", "SO-2025/017 甲")

	check, err := q.c.TRD.CheckOpeningOrder(q.author, cmd)
	q.must(err)
	if !check.Recordable || len(check.Problems) != 0 || check.Currency != "USD" || check.MinorUnits == nil || *check.MinorUnits != 2 || check.PayableMinor != "96000" ||
		len(check.Lines) != 1 || check.Lines[0] != (trdapi.OpeningLineAmount{LineID: "L1", OpenQuantity: "120", PayableMinor: "96000"}) ||
		len(check.PaymentPlan) != 2 || check.PaymentPlan[0].AmountMinor != "28800" || check.PaymentPlan[1].AmountMinor != "67200" {
		t.Fatalf("check %+v", check)
	}
	if n := q.count("company.A", "brant_trd.sales_order"); n != 0 {
		t.Fatalf("the check recorded %d orders", n)
	}

	o, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	q.must(err)
	again, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	q.must(err)
	replayed := func(first, second trdapi.OrderReceipt) bool {
		first.Replayed = true
		return second == first
	}
	if o.Status != trdapi.OrderDraft || o.RowVersion != 1 || !replayed(o, again) || q.count("company.A", "brant_trd.sales_order") != 1 {
		t.Fatalf("recorded %+v, again %+v", o, again)
	}
	other := cmd
	other.OldNumber = "SO-2025/018"
	_, err = q.c.TRD.RecordOpeningOrder(q.author, other)
	q.want(err, kernel.CodeIdempotencyPayloadConflict)
	rec, err := q.c.TRD.Reconcile(q.author, cmd)
	q.must(err)
	if rec.State != "committed" || rec.Receipt == nil || rec.Receipt.ObjectID != "order.o1" {
		t.Fatalf("reconcile %+v", rec)
	}

	// The way of an order with a quote is closed to it, and its recorder does not approve it.
	_, err = q.c.TRD.RequestOrderReview(q.author, q.requestCmd("order.o1", 1, "review.x"))
	wantRefused(t, "order.review.request", err, kernel.CodeInvalidState, "/args/order_id")
	_, err = q.c.TRD.DecideOrderReview(q.reviewer, q.decideCmd("order.o1", 1, "review.o1", o.OrderHash))
	wantRefused(t, "order.review.decide", err, kernel.CodeInvalidState, "/args/order_id")
	_, err = q.c.TRD.ActivateOrder(q.author, q.activateOrderCmd("order.o1", 1, "review.o1"))
	wantRefused(t, "order.activate", err, kernel.CodeInvalidState, "/args/order_id")
	if !strings.Contains(reasonOf(err), trdapi.CommandDecideOpeningOrder) {
		t.Fatalf("the refusal does not say what to do: %v", err)
	}
	approve := q.openingDecision(o, trdapi.DecisionApprove)
	_, err = q.c.TRD.DecideOpeningOrder(q.author, approve)
	q.want(err, trdapi.CodeReviewerNotIndependent)
	stale := approve
	stale.OrderHash = strings.Repeat("0", 64)
	_, err = q.c.TRD.DecideOpeningOrder(q.reviewer, stale)
	q.want(err, trdapi.CodeOrderReviewMismatch)

	// What protects any order protects this one: compliance, then the credit portion of what is open.
	wantCheck := func(code string) {
		t.Helper()
		v, err := q.c.TRD.CheckOrder(q.reviewer, "order.o1", "review.o1")
		q.must(err)
		if v.Activatable || v.Code != code {
			t.Fatalf("order.check %+v, want %s", v, code)
		}
	}
	wantCheck(cnxapi.CodeTradeComplianceNotClear)
	_, err = q.c.TRD.DecideOpeningOrder(q.reviewer, approve)
	wantRefused(t, "without compliance", err, cnxapi.CodeTradeComplianceNotClear, "/args/order_id")
	q.compliance().cleared("order.o1")
	wantCheck(stlapi.CodeCreditReservationRequired)
	_, err = q.c.TRD.DecideOpeningOrder(q.reviewer, approve)
	wantRefused(t, "without a reservation", err, stlapi.CodeCreditReservationRequired, "/args/order_id")
	if v := q.getOrder("order.o1"); v.Status != trdapi.OrderDraft || v.RowVersion != 1 {
		t.Fatalf("a refused approval left %s at %d", v.Status, v.RowVersion)
	}
	q.reserveCredit(q.orderBinding("order.o1"))
	if v, err := q.c.TRD.CheckOrder(q.reviewer, "order.o1", "review.o1"); err != nil || !v.Activatable || len(v.Risks) != 0 {
		t.Fatalf("order.check %+v, %v", v, err)
	}
	a, err := q.c.TRD.DecideOpeningOrder(q.reviewer, approve)
	q.must(err)
	twice, err := q.c.TRD.DecideOpeningOrder(q.reviewer, approve)
	q.must(err)
	if a.Status != trdapi.OrderActive || a.RowVersion != 2 || !replayed(a, twice) {
		t.Fatalf("approved %+v, again %+v", a, twice)
	}

	v := q.getOrder("order.o1")
	if v.Origin != trdapi.OriginOpening || v.Opening == nil || v.Opening.OldNumber != cmd.OldNumber || v.Opening.ContractDate != "2026-08-03" ||
		kernel.FormatTimestamp(v.Opening.CutoffAt) != cmd.CutoffAt || !slices.Equal(v.Opening.Evidence, q.proof) ||
		!slices.Equal(v.Opening.Lines, []trdapi.OpeningLineView{{LineID: "L1", ContractQuantity: "150", ShippedQuantity: "30"}}) ||
		v.Opening.PaymentPlan != trdapi.OpeningPlanTerms || v.Opening.Analysis != nil {
		t.Fatalf("the order does not say where it comes from: %+v %+v", v, v.Opening)
	}
	if v.QuoteID != "" || v.BusinessRevision != 0 || v.BusinessHash != "" || v.QuoteNumber != "" || v.Number != "" || v.AcceptanceID != "" ||
		v.AcceptanceVersion != 0 || !v.ArrivalAt.IsZero() || !v.QuoteExpiresAt.IsZero() || v.OrderNumber == "" || v.Slot != trdapi.OriginOpening {
		t.Fatalf("the order states a quote it has not: %+v", v)
	}
	if len(v.Reviews) != 1 || v.Reviews[0].DecisionState != trdapi.ReviewApproved || !v.Reviews[0].Activated || !v.Reviews[0].ExpiresAt.IsZero() ||
		v.Reviews[0].DecidedBy.ID != "reviewer" || v.Reviews[0].RequestedBy.ID != "editor" {
		t.Fatalf("review %+v", v.Reviews)
	}
	entries := v.Commits[0].Entries
	if entries["command"] != trdapi.CommandDecideOpeningOrder || entries["opening_number"] != cmd.OldNumber || entries[trdapi.GuardSTLCredit] != stlapi.CreditCovered ||
		!strings.HasPrefix(entries[trdapi.GuardCNXTradeCompliance], "clear/") || entries["quote_id"] != "" || entries["acceptance_id"] != "" {
		t.Fatalf("commit evidence %v", entries)
	}
	if strings.Contains(v.Snapshot, `"source":`) || !strings.Contains(v.Snapshot, trdapi.OpeningOrderSnapshotContract) || sha256Hex(v.Snapshot) != v.OrderHash {
		t.Fatalf("snapshot %s", v.Snapshot)
	}

	active, err := q.c.TRD.ResolveActiveOrders(q.author, []string{"order.o1"})
	q.must(err)
	fact := active["order.o1"]
	if fact.Origin != trdapi.OriginOpening || fact.OldNumber != cmd.OldNumber || fact.QuoteID != "" || fact.RfqRef.RfqID != "" || fact.CostSnapshotRef.SnapshotID != "" ||
		len(fact.Lines) != 1 || fact.Lines[0].Quantity != "120" || fact.Lines[0].CostMinor != "" {
		t.Fatalf("ActiveOrderRef %+v", fact)
	}
	snap := q.snapshots(q.author, "order.o1")["order.o1"]
	if snap.Origin != trdapi.OriginOpening || snap.OldNumber != cmd.OldNumber || snap.PayableMinor != "96000" || snap.CreditPortionMinor != "67200" ||
		snap.AnalysisFX.Stated() || snap.AcceptanceID != "" || snap.TradeTerms.Incoterm != "FCA" {
		t.Fatalf("OrderCommercialSnapshot %+v", snap)
	}

	// The lists name it by either number.
	for name, query := range map[string]trdapi.OrderListQuery{"old number, its case aside": {OldNumber: "so-2025/017 甲"}, "own number": {OrderNumber: v.OrderNumber},
		"customer": {CustomerID: "customer.1"}, "status": {Status: trdapi.OrderActive}} {
		page, err := q.c.TRD.ListOrders(q.author, query)
		q.must(err)
		if len(page.Orders) != 1 || page.Orders[0].OrderID != "order.o1" || page.Orders[0].Origin != trdapi.OriginOpening || page.Orders[0].OldNumber != cmd.OldNumber ||
			page.Orders[0].QuoteID != "" || page.Orders[0].CustomerID != "customer.1" || page.Orders[0].PayableMinor != "96000" ||
			kernel.FormatTimestamp(page.Orders[0].CutoffAt) != cmd.CutoffAt {
			t.Fatalf("list by %s: %+v", name, page.Orders)
		}
	}
	quotes, err := q.c.TRD.ListQuotes(q.author, trdapi.QuoteListQuery{})
	q.must(err)
	for _, x := range quotes.Quotes {
		if strings.Contains(x.QuoteID, "order.o1") {
			t.Fatalf("the quotes list an opening order's root: %+v", x)
		}
	}
	if _, err = q.c.TRD.GetQuote(q.author, "opening/order.o1"); err == nil {
		t.Fatal("a quote read reaches an opening order's root")
	}

	var kinds []string
	for _, e := range q.events("company.A", trdapi.Source) {
		if e.Payload["order_id"] != "order.o1" {
			continue
		}
		kinds = append(kinds, e.Type)
		if e.Payload["origin"] != trdapi.OriginOpening || e.Payload["old_number"] != cmd.OldNumber {
			t.Errorf("%s does not say where the order comes from: %v", e.Type, e.Payload)
		}
		for _, absent := range []string{"quote_id", "business_revision", "business_hash", "acceptance_id"} {
			if _, ok := e.Payload[absent]; ok {
				t.Errorf("%s states %s: %v", e.Type, absent, e.Payload)
			}
		}
	}
	if !slices.Equal(kinds, []string{trdapi.EventOrderPrepared, trdapi.EventOrderActivated}) {
		t.Fatalf("events %v", kinds)
	}
}

// Everything wrong with an old order is said at once, each at its line and member with what to do, by the
// check as problems and by the command as one refusal; nothing is written.
func TestOpeningOrderNamesEveryProblemAtOnce(t *testing.T) {
	q := newOrderWorld(t)
	cmd := q.openingCmd("bad", "SO-9")
	cmd.ContactRef.RowVersion = 1
	cmd.LegalTermsRef = &trdapi.ConfigRef{Kind: "legal_terms", ID: "nowhere", Revision: 1}
	l2, l3 := cmd.Lines[0], cmd.Lines[0]
	l2.LineID, l2.ShippedQuantity = "L2", "150"
	l3.LineID, l3.Sku.SkuID, l3.ContractQuantity = "L3", "sku.unknown", "10.5"
	cmd.Lines = append(cmd.Lines, l2, l3)
	cmd.Lines[0].UnitPrice = "8.001"

	want := []string{"/args/contact_ref", "/args/legal_terms_ref", "/args/lines/1/shipped_quantity", "/args/lines/2/sku_ref"}
	check, err := q.c.TRD.CheckOpeningOrder(q.author, cmd)
	q.must(err)
	var paths []string
	for _, p := range check.Problems {
		paths = append(paths, p.Path)
		if p.Code == "" || p.Reason == "" || p.Reason == p.Code {
			t.Errorf("a problem without a reason: %+v", p)
		}
	}
	for _, p := range want {
		if !slices.Contains(paths, p) {
			t.Errorf("the check does not name %s: %+v", p, check.Problems)
		}
	}
	if check.Recordable || check.PayableMinor != "" {
		t.Fatalf("check %+v", check)
	}
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	fields := fieldsOf(err)
	for _, p := range check.Problems {
		if _, ok := fields[p.Path]; !ok {
			t.Errorf("the command does not name %s: %v", p.Path, err)
		}
	}
	if code(err) != check.Problems[0].Code || q.count("company.A", "brant_trd.sales_order") != 0 {
		t.Fatalf("the command: %v", err)
	}
	t.Logf("problems: %+v", check.Problems)

	// What stands in the way of recording but not of computing leaves the amounts: a contract that is
	// not registered yet does not keep the person from comparing them with the old system.
	cmd = q.openingCmd("bad", "SO-9")
	whole, err := q.c.TRD.CheckOpeningOrder(q.author, cmd)
	q.must(err)
	cmd.Evidence = []trdapi.Evidence{{SourceID: "src.not.there", Locator: "p. 1"}}
	check, err = q.c.TRD.CheckOpeningOrder(q.author, cmd)
	q.must(err)
	if check.Recordable || len(check.Problems) != 1 || !strings.HasPrefix(check.Problems[0].Path, "/args/evidence/0") || whole.PayableMinor == "" ||
		check.PayableMinor != whole.PayableMinor || len(check.Lines) != len(whole.Lines) || len(check.PaymentPlan) != len(whole.PaymentPlan) {
		t.Fatalf("without the source: %+v, with it: %+v", check, whole)
	}

	// What breaks the form is said at once too, by the check as a problem.
	cmd = q.openingCmd("bad", "")
	cmd.ContractDate, cmd.Lines[0].DiscountRatio = "03.08.2026", "1"
	check, err = q.c.TRD.CheckOpeningOrder(q.author, cmd)
	q.must(err)
	if len(check.Problems) != 3 || check.Problems[0].Path != "/args/old_number" || check.Problems[1].Path != "/args/contract_date" ||
		check.Problems[2].Path != "/args/lines/0/discount_ratio" || check.Problems[0].Code != kernel.CodeSchemaInvalid {
		t.Fatalf("form %+v", check)
	}
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	if code(err) != kernel.CodeSchemaInvalid || len(fieldsOf(err)) != 3 {
		t.Fatalf("form: %v", err)
	}

	// The cutoff is not in the future, and a contract is not signed after it.
	cmd = q.openingCmd("bad", "SO-9")
	cmd.CutoffAt = kernel.FormatTimestamp(time.Now().Add(time.Hour))
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	wantRefused(t, "a cutoff to come", err, kernel.CodeInvalidKnownValue, "/args/cutoff_at")
	cmd = q.openingCmd("bad", "SO-9")
	cmd.ContractDate = time.Now().Add(72 * time.Hour).Format(time.DateOnly)
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	wantRefused(t, "a contract after the cutoff", err, kernel.CodeInvalidKnownValue, "/args/contract_date")
	// Evidence is a source the person who records reads.
	cmd = q.openingCmd("bad", "SO-9")
	cmd.Evidence = []trdapi.Evidence{{SourceID: "no.such.source", Locator: "p. 1"}}
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	if path(err) != "/args/evidence/0" && path(err) != "/args/evidence/0/source_id" {
		t.Fatalf("evidence nobody has: %v", err)
	}
}

// The same old order stands once: under any case, at any cutoff, of one customer; two people who record it
// at the same moment get one order. Cancelled or rejected it frees its number, and the order ID stays taken.
func TestTheSameOldOrderStandsOnce(t *testing.T) {
	q := newOrderWorld(t)
	first := q.openingRecorded("o1", "SO-17")
	cmd := q.openingCmd("o2", "so-17")
	cmd.CutoffAt = kernel.FormatTimestamp(time.Now().Add(-48 * time.Hour))
	_, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	wantRefused(t, "the same old order", err, trdapi.CodeOpeningOrderDuplicate, "/args/old_number")
	if !strings.Contains(reasonOf(err), "order.o1") {
		t.Fatalf("the refusal does not name the order there is: %v", err)
	}
	if check, err := q.c.TRD.CheckOpeningOrder(q.author, cmd); err != nil || len(check.Problems) != 1 || check.Problems[0].Code != trdapi.CodeOpeningOrderDuplicate {
		t.Fatalf("check %+v, %v", check, err)
	}
	// Somebody who does not see the order learns that there is one, not which.
	stranger := q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: actorRef("human", "stranger"), DataScope: "own",
		Permissions: []string{trdapi.CommandRecordOpeningOrder, "trd.read", "evd.read", "pty.read", "cat.read", "pol.read"}})
	cmd.IdempotencyKey = q.key()
	if check, err := q.c.TRD.CheckOpeningOrder(stranger, cmd); err != nil || !slices.ContainsFunc(check.Problems, func(p trdapi.OpeningProblem) bool {
		return p.Code == trdapi.CodeOpeningOrderDuplicate && !strings.Contains(p.Reason, "order.o1")
	}) {
		t.Fatalf("a stranger's check %+v, %v", check, err)
	}
	taken := q.openingCmd("o1", "SO-18")
	_, err = q.c.TRD.RecordOpeningOrder(q.author, taken)
	wantRefused(t, "the order ID of another", err, trdapi.CodeBusinessKeyConflict, "/args/order_id")

	reject := q.openingDecision(first, trdapi.DecisionReject)
	_, err = q.c.TRD.DecideOpeningOrder(q.author, reject)
	q.want(err, trdapi.CodeReviewerNotIndependent)
	r, err := q.c.TRD.DecideOpeningOrder(q.reviewer, reject)
	q.must(err)
	if v := q.getOrder("order.o1"); r.Status != trdapi.OrderCancelled || v.Status != trdapi.OrderCancelled || v.OrderNumber != "" ||
		v.Reviews[0].Status != "rejected" || v.Reviews[0].Reason != reject.Reason {
		t.Fatalf("rejected %+v: %+v", r, v)
	}
	_, err = q.c.TRD.RecordOpeningOrder(q.author, q.openingCmd("o1", "SO-17"))
	wantRefused(t, "a rejected order's ID", err, trdapi.CodeBusinessKeyConflict, "/args/order_id")

	// Two at once.
	var wg sync.WaitGroup
	results := make([]error, 2)
	cmds := []trdapi.RecordOpeningOrder{q.openingCmd("c1", "SO-17"), q.openingCmd("c2", "SO-17")}
	for i := range results {
		wg.Go(func() { _, results[i] = q.c.TRD.RecordOpeningOrder(q.author, cmds[i]) })
	}
	wg.Wait()
	slices.SortFunc(results, func(a, b error) int { return strings.Compare(code(a), code(b)) })
	if code(results[0]) != trdapi.CodeOpeningOrderDuplicate && code(results[1]) != trdapi.CodeOpeningOrderDuplicate || results[0] != nil && results[1] != nil {
		t.Fatalf("two at once: %v, %v", results[0], results[1])
	}
	if n := q.count("company.A", "brant_trd.sales_order WHERE status = 'draft'"); n != 1 {
		t.Fatalf("%d drafts of one old order", n)
	}
}

// What lapsed upstream since the recording is a risk the approval acknowledges: the contact was revised,
// the payment terms retired. A party no longer screened clear is a refusal nobody acknowledges.
func TestOpeningOrderApprovalAcknowledgesWhatLapsed(t *testing.T) {
	q := newOrderWorld(t)
	o := q.openingRecorded("o1", "SO-17")
	q.readyToActivate("order.o1")
	_, err := q.c.PTY.ReviseContact(q.author, ptyapi.ReviseContact{IdempotencyKey: q.key(), ContactID: "contact.1", ExpectedVersion: 2, Reason: "改名"})
	q.must(err)
	approve := q.openingDecision(o, trdapi.DecisionApprove)
	_, err = q.c.TRD.DecideOpeningOrder(q.reviewer, approve)
	q.want(err, trdapi.CodeOrderRiskUnacknowledged)
	check, err := q.c.TRD.CheckOrder(q.reviewer, "order.o1", "review.o1")
	q.must(err)
	if !check.Activatable || len(check.Risks) != 1 || check.Risks[0].Path != "/contact_ref" || len(check.Unacknowledged) != 1 {
		t.Fatalf("order.check %+v", check)
	}
	approve.IdempotencyKey, approve.RiskAcknowledgements = q.key(), []trdapi.RiskAcknowledgement{ack(check.Risks[0]), {Path: "/terms/payment_terms_ref", Code: "CONFIG_NOT_ACTIVE"}}
	_, err = q.c.TRD.DecideOpeningOrder(q.reviewer, approve)
	if err == nil {
		t.Fatal("a risk nobody found was acknowledged")
	}
	approve.IdempotencyKey, approve.RiskAcknowledgements = q.key(), approve.RiskAcknowledgements[:1]
	r, err := q.c.TRD.DecideOpeningOrder(q.reviewer, approve)
	q.must(err)
	v := q.getOrder("order.o1")
	if r.Status != trdapi.OrderActive || len(v.Reviews) != 1 || len(v.Reviews[0].Acknowledged) != 1 || v.Reviews[0].Acknowledged[0].Path != "/contact_ref" {
		t.Fatalf("approved %+v: %+v", r, v.Reviews)
	}
}

// A person states what is still to be paid stage by stage: a deposit paid to the old system is "0" and never
// asked for again, and the plan adds up to what is open.
func TestOpeningOrderStatesWhatIsStillToBePaid(t *testing.T) {
	q := newCreditOrderWorld(t, "")
	cmd := q.openingCmd("o1", "SO-17")
	cmd.PaymentPlan = []trdapi.OpeningPayment{{StageID: "P1", AmountMinor: "0"}, {StageID: "P2", AmountMinor: "90000"}}
	_, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	wantRefused(t, "a plan of another total", err, trdapi.CodePaymentTotalMismatch, "/args/payment_plan")
	if !strings.Contains(reasonOf(err), "96000") {
		t.Fatalf("the refusal does not say the total: %v", err)
	}
	cmd.PaymentPlan = cmd.PaymentPlan[1:]
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	if err == nil {
		t.Fatal("a plan without a stage of the payment terms")
	}
	cmd.PaymentPlan = []trdapi.OpeningPayment{{StageID: "P1", AmountMinor: "0"}, {StageID: "P2", AmountMinor: "96000"}}
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	q.must(err)
	snap := q.snapshots(q.author, "order.o1")["order.o1"]
	if len(snap.Stages) != 2 || snap.Stages[0].AmountMinor != "0" || snap.Stages[1].AmountMinor != "96000" || snap.CreditPortionMinor != "96000" ||
		q.getOrder("order.o1").Opening.PaymentPlan != trdapi.OpeningPlanStated {
		t.Fatalf("stages %+v", snap.Stages)
	}
}

// The analysis rate of an opening order is a person's statement of a POL quotation rate, by revision, whatever its
// age: never today's, never the inverse of another, and in the order's own currency none.
func TestOpeningOrderStatesItsAnalysisRate(t *testing.T) {
	q := newOrderWorld(t)
	cmd := q.openingCmd("o1", "SO-17")
	eur := tref(q.euro())
	rate := func(from, to, purpose string) *trdapi.ConfigRef {
		r := q.fxRate(from, to, "0.9", purpose, time.Now().Add(-20*time.Hour))
		return &trdapi.ConfigRef{Kind: r.Kind, ID: r.ID, Revision: r.Revision}
	}
	for what, a := range map[string]trdapi.OpeningAnalysisRef{
		"no rate into another currency": {ComparisonCurrencyRef: eur},
		"the inverse":                   {ComparisonCurrencyRef: eur, FXRateRef: rate("EUR", "USD", polapi.PurposeQuotation)},
		"a settlement rate":             {ComparisonCurrencyRef: eur, FXRateRef: rate("USD", "EUR", polapi.PurposeSettlement)},
		"a rate into its own currency":  {ComparisonCurrencyRef: tref(q.usd), FXRateRef: rate("USD", "EUR", polapi.PurposeQuotation)},
	} {
		cmd.IdempotencyKey, cmd.Analysis = q.key(), &a
		_, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
		if !strings.HasPrefix(path(err), "/args/analysis") {
			t.Errorf("%s: %v", what, err)
		}
	}
	good := rate("USD", "EUR", polapi.PurposeQuotation)
	cmd.IdempotencyKey, cmd.Analysis = q.key(), &trdapi.OpeningAnalysisRef{ComparisonCurrencyRef: eur, FXRateRef: good}
	_, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	q.must(err)
	fx := q.snapshots(q.author, "order.o1")["order.o1"].AnalysisFX
	if fx.OrderCurrency != "USD" || fx.ComparisonCurrencyRef != eur || fx.FXRateRef == nil || *fx.FXRateRef != *good || fx.Rate != "0.9" {
		t.Fatalf("analysis rate %+v", fx)
	}
	if v := q.getOrder("order.o1").Opening.Analysis; v == nil || v.Rate != "0.9" || v.FXRateRef == nil {
		t.Fatalf("the order does not state its analysis rate: %+v", v)
	}
	own := q.openingCmd("o2", "SO-18")
	own.Analysis = &trdapi.OpeningAnalysisRef{ComparisonCurrencyRef: tref(q.usd)}
	_, err = q.c.TRD.RecordOpeningOrder(q.author, own)
	q.must(err)
	if fx := q.snapshots(q.author, "order.o2")["order.o2"].AnalysisFX; fx.OrderCurrency != "USD" || fx.FXRateRef != nil || fx.Rate != "" {
		t.Fatalf("analysis in its own currency %+v", fx)
	}
}

// Amendments, documents, the short close and the cancellation are those of any order. An amendment prices
// by the order's own lines — an opening order was never calculated here — and keeps what the order says of
// the old one; a customer's response is no source of it, for want of a quote.
func TestOpeningOrderIsAmendedAndEndedLikeAnyOrder(t *testing.T) {
	q := newOrderWorld(t)
	o := q.openingActive("o1", "SO-17")
	cmd := q.amendCmd("order.o1", "am.1", 0, 1, o.OrderHash, "110")
	cmd.Source = trdapi.AmendmentSource{Kind: trdapi.SourceCustomerResponse, ResponseID: "response.1"}
	_, err := q.c.TRD.PrepareAmendment(q.author, cmd)
	wantRefused(t, "a customer's response", err, kernel.CodeReferenceInvalid, "/args/source/kind")

	a := q.approvedAmendment("order.o1", "am.1", 1, o.OrderHash, "110")
	q.readyToApply("order.o1", "am.1")
	r, err := q.c.TRD.ApplyAmendment(q.reviewer, trdapi.ApplyAmendment{IdempotencyKey: q.key(), OrderID: "order.o1", AmendmentID: "am.1", ExpectedVersion: a.RowVersion})
	q.must(err)
	v := q.getOrder("order.o1")
	if v.OrderRevision != 2 || v.OrderHash == o.OrderHash || v.Origin != trdapi.OriginOpening || v.Opening == nil || v.Opening.OldNumber != "SO-17" ||
		v.Opening.Lines[0].ContractQuantity != "150" {
		t.Fatalf("amended %+v: %+v", r, v)
	}
	snap := q.snapshots(q.author, "order.o1")["order.o1"]
	if snap.PayableMinor != "88000" || snap.OldNumber != "SO-17" || snap.AnalysisFX.Stated() {
		t.Fatalf("amended snapshot %+v", snap)
	}
	for revision, quantity := range map[int64]string{1: "120", 2: "110"} {
		key := trdapi.OrderRevisionKey{OrderID: "order.o1", OrderRevision: revision}
		facts, err := q.c.TRD.ResolveOrderRevisions(q.author, []trdapi.OrderRevisionKey{key})
		q.must(err)
		f := facts[key]
		if f.Code != "" || f.Origin != trdapi.OriginOpening || len(f.Lines) != 1 || f.Lines[0].Quantity != quantity {
			t.Fatalf("revision %d: %+v", revision, f)
		}
	}
	ended, err := q.endCancel("order.o1")
	q.must(err)
	if ended.Status != trdapi.OrderCancelled {
		t.Fatalf("cancelled %+v", ended)
	}
	q.openingRecorded("o2", "SO-17") // the old order stands again
}

// An opening order of an apparel style is one of the apparel document profile, recorded only while
// industry.apparel is active, and approved only once the pre-production sample of its specification
// revision is: it names no pricing policy, so the default apparel policy holds, which blocks. The sample the
// old contract was made on is approved in CAT on its evidence.
func TestOpeningOrderOfAnApparelStyleNeedsItsSample(t *testing.T) {
	q := newCreditOrderWorld(t, "")
	q.apparelBasis()
	cmd := q.openingCmd("a1", "AP-1")
	cmd.Lines[0].Sku, cmd.Lines[0].TaxApplicationRef = trdapi.SkuRef{SkuID: apparelSKU, SpecRevision: 1}, tref(q.apparelSale)

	_, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	wantRefused(t, "an apparel style on a generic order", err, plugin.CodeDocumentProfileMismatch, "/args/lines/0/sku_ref")
	cmd.IdempotencyKey, cmd.DocumentProfile = q.key(), string(plugin.ProfileApparel)
	_, err = q.c.TRD.RecordOpeningOrder(q.author, cmd)
	wantRefused(t, "industry.apparel is not enabled", err, plugin.CodePluginNotEnabled, "/args/document_profile")
	_, err = q.c.EXT.Enable(q.author, plugin.EnablePlugin{IdempotencyKey: q.key(), PluginID: plugin.ApparelPluginID})
	q.must(err)
	generic := cmd
	generic.IdempotencyKey, generic.Lines = q.key(), q.openingCmd("a1", "AP-1").Lines
	_, err = q.c.TRD.RecordOpeningOrder(q.author, generic)
	wantRefused(t, "a generic SKU on an apparel order", err, plugin.CodeDocumentProfileMismatch, "/args/lines/0/sku_ref")
	cmd.IdempotencyKey = q.key()
	o, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	q.must(err)
	q.readyToActivate(o.ObjectID)

	_, err = q.c.TRD.DecideOpeningOrder(q.reviewer, q.openingDecision(o, trdapi.DecisionApprove))
	wantRefused(t, "no sample", err, catapi.CodeSampleApprovalRequired, "/order/lines/0/sku_ref")
	check, err := q.c.TRD.CheckOrder(q.reviewer, o.ObjectID, "review.a1")
	q.must(err)
	if check.Activatable || check.Code != catapi.CodeSampleApprovalRequired || check.Path != "/order/lines/0/sku_ref" {
		t.Fatalf("check without a sample %+v", check)
	}
	q.approvedSample("sample.a1", apparelSKU, 1, catapi.StagePPSample)
	active, err := q.c.TRD.DecideOpeningOrder(q.reviewer, q.openingDecision(o, trdapi.DecisionApprove))
	q.must(err)
	facts, err := q.c.TRD.ResolveActiveOrders(q.author, []string{o.ObjectID})
	q.must(err)
	if f := facts[o.ObjectID]; active.Status != trdapi.OrderActive || f.Code != "" || f.DocumentProfile != string(plugin.ProfileApparel) || f.Lines[0].Quantity != "120" {
		t.Fatalf("approved %+v, facts %+v", active, f)
	}
}

// Only people bring an open order in, each with the permission; an actor of another company neither sees
// nor decides it, and the number is free in its company.
func TestOpeningOrderPermissionsAndScope(t *testing.T) {
	q := newOrderWorld(t)
	for _, kind := range []kernel.ActorKind{kernel.ActorAI, kernel.ActorSystem} {
		ctx := q.actorOf(kind, "robot."+string(kind))
		_, err := q.c.TRD.RecordOpeningOrder(ctx, q.openingCmd("r1", "SO-1"))
		q.want(err, kernel.CodePermissionDenied)
		_, err = q.c.TRD.CheckOpeningOrder(ctx, q.openingCmd("r1", "SO-1"))
		q.want(err, kernel.CodePermissionDenied)
	}
	o := q.openingRecorded("o1", "SO-17")
	_, err := q.c.TRD.DecideOpeningOrder(q.actorOf(kernel.ActorAI, "robot.ai"), q.openingDecision(o, trdapi.DecisionApprove))
	q.want(err, kernel.CodePermissionDenied)
	person := func(id string, permissions ...string) context.Context {
		return q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: actorRef("human", id), Permissions: permissions, DataScope: "company"})
	}
	reader := person("reader", "trd.read", "order.prepare", "order.review.decide")
	_, err = q.c.TRD.RecordOpeningOrder(reader, q.openingCmd("o2", "SO-18"))
	q.want(err, kernel.CodePermissionDenied)
	_, err = q.c.TRD.CheckOpeningOrder(reader, q.openingCmd("o2", "SO-18"))
	q.want(err, kernel.CodePermissionDenied)
	_, err = q.c.TRD.DecideOpeningOrder(reader, q.openingDecision(o, trdapi.DecisionReject))
	q.want(err, kernel.CodePermissionDenied)
	// Who decides reads the order.
	_, err = q.c.TRD.DecideOpeningOrder(person("blind", trdapi.CommandDecideOpeningOrder), q.openingDecision(o, trdapi.DecisionReject))
	q.want(err, kernel.CodePermissionDenied)

	elsewhere := q.provision(bootstrap.Grant{Scope: q.scope("company.B"), Actor: actorRef("human", "reviewer"), Permissions: allPermissions, DataScope: "company"})
	_, err = q.c.TRD.GetOrder(elsewhere, "order.o1")
	q.want(err, kernel.CodeNotFound)
	_, err = q.c.TRD.DecideOpeningOrder(elsewhere, q.openingDecision(o, trdapi.DecisionReject))
	q.want(err, kernel.CodeNotFound)
	// A person of own data scope sees what they recorded, and not another's.
	grant := bootstrap.Grant{Scope: q.scope("company.A"), Actor: actorRef("human", "own"), Permissions: allPermissions, DataScope: "company"}
	_, err = q.c.TRD.RecordOpeningOrder(q.provision(grant), q.openingCmd("o3", "SO-19"))
	q.must(err)
	grant.DataScope = "own"
	own := q.provision(grant)
	_, err = q.c.TRD.GetOrder(own, "order.o1")
	q.want(err, kernel.CodeNotFound)
	_, err = q.c.TRD.GetOrder(own, "order.o3")
	q.must(err)
	page, err := q.c.TRD.ListOrders(own, trdapi.OrderListQuery{})
	q.must(err)
	if len(page.Orders) != 1 || page.Orders[0].OrderID != "order.o3" {
		t.Fatalf("own scope lists %+v", page.Orders)
	}
}

// The database keeps the two kinds of order apart: an order of a quote is as strict as before, an opening
// order has no source and says what it was, and neither turns into the other.
func TestDatabaseKeepsOpeningOrdersApart(t *testing.T) {
	q := newOrderWorld(t)
	_, normal := q.prepared("n1")
	q.openingRecorded("o1", "SO-17")
	refused := func(what, sql string) {
		t.Helper()
		if err := q.exec("company.A", sql); err == nil {
			t.Errorf("%s: the database let it pass", what)
		} else if errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	refused("an order of a quote without its acceptance", `UPDATE brant_trd.sales_order SET acceptance_id = NULL WHERE order_id = '`+normal.ObjectID+`'`)
	refused("an order of a quote made an opening order", `UPDATE brant_trd.sales_order SET slot = 'opening' WHERE order_id = '`+normal.ObjectID+`'`)
	refused("an opening order given a quote", `UPDATE brant_trd.sales_order SET slot = 'full_v1' WHERE order_id = 'order.o1'`)
	refused("another old number", `UPDATE brant_trd.sales_order SET opening_number = 'SO-18' WHERE order_id = 'order.o1'`)
	refused("an activation without its evidence", `UPDATE brant_trd.sales_order SET status = 'active', row_version = 2 WHERE order_id = 'order.o1'`)
	refused("a root turned into a quote's", `UPDATE brant_trd.quote_root SET kind = 'quote' WHERE quote_id = 'opening/order.o1'`)
	refused("a quote revision on an opening order's root", `INSERT INTO brant_trd.quote_revision SELECT r.* FROM brant_trd.quote_revision r WHERE false
		UNION ALL SELECT (jsonb_populate_record(r, '{"quote_id": "opening/order.o1"}')).* FROM brant_trd.quote_revision r`)
}
