//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Letters of credit and the presentations of a shipment's documents (WBS S8-01; tactical model STL-AGG-LetterOfCredit,
// STL-AGG-Presentation, SM-STL-LETTER-OF-CREDIT, SM-STL-PRESENTATION, STL-INV-019 to STL-INV-022; Context Map R30
// ShipmentDocumentRef v1, R32, R45 PaymentConditionGuard v2) on PostgreSQL 16. Python V0.50 has no STL. NOT VERIFIED: no
// bank, no SWIFT message and no expert on UCP 600 has checked what these tests hold to be right.
//
// The letter world is the fund world (stl_funds_integration_test.go), whose stand-in for TRD gives an order any payment
// stages and moves it to another revision, with a stand-in for FUL's shipments and their issued documents. doc.1 and doc.2
// hold the role template documentation, manager.1 credit_manager and treasury.1 treasury; clerk.manager holds documentation
// and credit_manager, to show that nobody accepts what they recorded. stl_letters_of_credit_http_integration_test.go runs the
// composed process over a real order.

type letterWorld struct {
	*fundWorld
	ful                *papers
	doc, doc2, clerkMg context.Context
	d                  *downstream
	swift              string // the evidence of what a bank wrote
}

// papers is the stand-in for FUL's ShipmentLineRef v1 and ShipmentDocumentRef v1: shipments with the documents issued for them.
type papers struct {
	mu        sync.Mutex
	shipments map[string]fulapi.ShipmentDocumentRef
}

func (f *papers) ResolveShipmentLines(context.Context, []fulapi.ShipmentLineKey) (map[fulapi.ShipmentLineKey]fulapi.ShipmentLineRef, error) {
	return map[fulapi.ShipmentLineKey]fulapi.ShipmentLineRef{}, nil
}

func (f *papers) ResolveOrderShipmentLines(_ context.Context, orders []string) (map[string][]fulapi.ShipmentLineRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string][]fulapi.ShipmentLineRef{}
	for id, s := range f.shipments {
		if o := s.Order.OrderID; slices.Contains(orders, o) {
			out[o] = append(out[o], fulapi.ShipmentLineRef{Key: fulapi.ShipmentLineKey{ShipmentID: id, LineID: "S1"}, ShipmentStatus: s.ShipmentStatus,
				Order: s.Order, OrderLineID: "L1", UnitID: "PCS", Quantity: "1"})
		}
	}
	return out, nil
}

func (f *papers) ResolveShipmentDocuments(_ context.Context, id string) (*fulapi.ShipmentDocumentRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.shipments[id]
	if !ok {
		return nil, nil
	}
	return &s, nil
}

func (f *papers) put(s fulapi.ShipmentDocumentRef) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shipments[s.ShipmentID] = s
}

func newLetterWorld(t *testing.T) *letterWorld {
	t.Helper()
	w := &letterWorld{fundWorld: newFundWorld(t), ful: &papers{shipments: map[string]fulapi.ShipmentDocumentRef{}}}
	w.doc, w.doc2 = w.assign("doc.1", "documentation"), w.assign("doc.2", "documentation")
	w.clerkMg = w.assign("clerk.manager", "documentation", "credit_manager")
	w.swift = w.source(w.editor, "swift.1", "合成银行来文：MT700／MT707／MT734（非真实报文）")
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	w.stl, err = stl.New(db, stl.Upstream{Orders: w.orders, Configs: w.c.POL, Parties: w.c.PTY, Sources: w.c.EVD,
		Shipments:  stl.FULShipmentLines(func() fulapi.ShipmentLineLookups { return w.ful }),
		Deliveries: stlDeliveries(w.c), Numbers: w.c.POL})
	w.must(err)
	w.d = newDownstream(w.world)
	return w
}

// paymentConditions asks PaymentConditionGuard in the caller's transaction: v2 for the shipment q names. Without one it asks v1
// and requires of v2 the same answer — the orders of v1's tests are paid by remittance, whose condition v2 leaves as it is.
func paymentConditions(ctx context.Context, exec bentopg.Executor, q stlapi.PaymentQuery) (stlapi.PaymentVerdict, error) {
	v2 := func(q stlapi.PaymentQuery) (stlapi.PaymentVerdict, error) {
		return stlapi.ScanPaymentConditionV2(q, exec.QueryRow(ctx, stlapi.PaymentConditionSQLV2, stlapi.PaymentConditionArgsV2(q)...).Scan)
	}
	if q.ShipmentID != "" {
		return v2(q)
	}
	v, err := stlapi.ScanPaymentCondition(q, exec.QueryRow(ctx, stlapi.PaymentConditionSQL, stlapi.PaymentConditionArgs(q)...).Scan)
	if err != nil {
		return v, err
	}
	other := q
	other.ShipmentID = "shipment.any"
	same, err := v2(other)
	same.Query = q
	if err == nil && !reflect.DeepEqual(v, same) {
		err = fmt.Errorf("PaymentConditionGuard v2 answers %+v, v1 %+v", same, v)
	}
	return v, err
}

func (w *letterWorld) must2(_ any, err error) {
	w.t.Helper()
	w.must(err)
}

// condition asks PaymentConditionGuard v2 for order at revision, for scope and shipment, on day at noon UTC, as FUL does.
func (w *letterWorld) condition(order string, revision int64, scope, shipment, on string) stlapi.PaymentVerdict {
	w.t.Helper()
	at, err := time.Parse(time.DateOnly, on)
	w.must(err)
	v, err := w.d.paymentGuard(stlapi.PaymentQuery{OrderID: order, OrderRevision: revision, Scope: scope, ShipmentID: shipment, At: at.Add(12 * time.Hour)})
	w.must(err)
	return v
}

// paidBy gives TRD's stand-in an active order of customer.1 in USD, FOB CNNGB and promised for handover in ten days, with its
// account open: P1 is remitted on confirmation, P2 paid by instrument after shipment (minor units).
func (w *letterWorld) paidBy(instrument, id, p1, p2 string) stl.Order {
	w.t.Helper()
	control := "documents"
	if instrument == stlapi.InstrumentDocumentsAgainstAcceptance {
		control = ""
	}
	return w.promised(w.activeOrder(id, "customer.1", w.usd, payStage("P1", "order_confirmed", p1), stl.OrderStage{StageID: "P2",
		Trigger: "after_shipment", Percent: "70", AmountMinor: p2, ReleaseControl: control, Instrument: instrument}))
}

// promised has TRD state o's Incoterm, place and delivery.
func (w *letterWorld) promised(o stl.Order) stl.Order {
	o.Incoterm, o.NamedPlace, o.Delivery.Milestone, o.Delivery.Date = "FOB", "CNNGB", "handover", day(10)
	w.orders.put(o)
	return o
}

// amended moves order o to its next revision with P2 at p2 minor units, and its account with it.
func (w *letterWorld) amended(o stl.Order, p2 string) stl.Order {
	w.t.Helper()
	o.Binding.OrderRevision++
	o.Binding.OrderHash = orderHashOf(o.Binding.OrderID, o.Binding.OrderRevision)
	o.Stages = slices.Clone(o.Stages)
	o.Stages[1].AmountMinor = p2
	w.orders.put(o)
	w.must2(w.stl.OpenPaymentPlanReview(w.system, stlapi.OpenPaymentPlanReview{IdempotencyKey: w.key(), OrderID: o.Binding.OrderID,
		OrderRevision: o.Binding.OrderRevision, OrderHash: o.Binding.OrderHash}))
	return o
}

// paid has customer.1 remit amount for a stage of order.
func (w *letterWorld) paid(order, stage, amount string) {
	w.t.Helper()
	id := order + "." + stage + "." + w.key()
	w.receipt("fund."+id, amount, "")
	w.must2(w.apply("app."+id, "fund."+id, order, stage, amount))
}

// letterTerms are the terms of a letter of credit for USD 672.00 of order.1 that fit it: the goods leave within 20 days, and it
// expires 21 days after.
func letterTerms(number string, changes ...func(*stlapi.LetterTerms)) stlapi.LetterTerms {
	t := stlapi.LetterTerms{Number: number, Form: "irrevocable", IssuingBank: stlapi.Bank{Name: "Synthetic Issuing Bank AG", BIC: "SYNTDEFFXXX"},
		AdvisingBank: stlapi.Bank{Name: "Synthetic Advising Bank", BIC: "SYNTCNBJ"}, ApplicantID: "customer.1", Currency: "USD", AmountMinor: "67200",
		AvailableBy: "sight_payment", IssuedOn: day(-3), LatestShipmentOn: day(20), ExpiresOn: day(41), ExpiryPlace: "Ningbo, China",
		PartialShipments: "allowed", Transhipment: "allowed", PortOfLoading: "CNNGB", PortOfDischarge: "DEHAM", Incoterm: "FOB",
		GoodsDescription: "120 PCS COTTON KNITTED T-SHIRTS\nAS PER ORDER 1", Documents: []stlapi.LetterDocument{{Kind: "commercial_invoice", Originals: 3},
			{Kind: "bill_of_lading", Originals: 3, Wording: "FULL SET CLEAN ON BOARD, TO ORDER, BLANK ENDORSED"}},
		Orders: []stlapi.LetterOrder{{OrderID: "order.1", AmountMinor: "67200"}}}
	for _, change := range changes {
		change(&t)
	}
	return t
}

// covering makes the letter of credit one for amount minor units of order.
func covering(order, amount string) func(*stlapi.LetterTerms) {
	return func(t *stlapi.LetterTerms) {
		t.AmountMinor, t.Orders = amount, []stlapi.LetterOrder{{OrderID: order, AmountMinor: amount}}
	}
}

func (w *letterWorld) record(ctx context.Context, id string, version int64, terms stlapi.LetterTerms) (stlapi.Receipt, error) {
	return w.stl.RecordLetterOfCredit(ctx, stlapi.RecordLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: id, ExpectedVersion: version,
		ReceivedOn: day(-1), Terms: terms, EvidenceIDs: []string{w.swift}})
}

func (w *letterWorld) review(ctx context.Context, id string, version int64, findings ...stlapi.LetterFindingInput) (stlapi.Receipt, error) {
	return w.stl.ReviewLetterOfCredit(ctx, stlapi.ReviewLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: id, ExpectedVersion: version,
		Findings: findings})
}

func (w *letterWorld) amendment(ctx context.Context, id string, version int64, no int, terms stlapi.LetterTerms) (stlapi.Receipt, error) {
	return w.stl.RecordLetterAmendment(ctx, stlapi.RecordLetterAmendment{IdempotencyKey: w.key(), LetterOfCreditID: id, ExpectedVersion: version,
		AmendmentNo: no, ReceivedOn: day(0), Terms: terms, EvidenceIDs: []string{w.swift}})
}

func (w *letterWorld) accept(ctx context.Context, id string, version int64, waivers ...stlapi.LetterFindingReason) (stlapi.Receipt, error) {
	return w.stl.AcceptLetterOfCredit(ctx, stlapi.AcceptLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: id, ExpectedVersion: version,
		Waivers: waivers})
}

// accepted has doc.1 record letter of credit id with terms and acceptAsItIs.
func (w *letterWorld) accepted(id string, terms stlapi.LetterTerms) {
	w.t.Helper()
	w.must2(w.record(w.doc, id, 0, terms))
	w.acceptAsItIs(id)
}

// acceptAsItIs has doc.2 review letter of credit id, just recorded, and manager.1 accept it, waiving what has to be amended.
func (w *letterWorld) acceptAsItIs(id string) {
	w.t.Helper()
	w.must2(w.review(w.doc2, id, 1))
	var waivers []stlapi.LetterFindingReason
	for _, f := range w.letter(id).Findings {
		if f.Status == "open" && f.Severity == stlapi.SeverityMustAmend {
			waivers = append(waivers, stlapi.LetterFindingReason{Finding: f.Finding, Reason: "合成：客户书面确认，按现状接受"})
		}
	}
	w.must2(w.accept(w.manager, id, 2, waivers...))
}

func (w *letterWorld) letter(id string) stlapi.LetterView {
	w.t.Helper()
	v, err := w.stl.GetLetterOfCredit(w.manager, id)
	w.must(err)
	return v
}

// findings writes the findings of v in status as "code order" with "!" for one that has to be amended, sorted.
func findings(v stlapi.LetterView, status string) []string {
	var out []string
	for _, f := range v.Findings {
		if f.Status == status {
			s := strings.TrimSpace(f.Code + " " + f.OrderID)
			if f.Severity == stlapi.SeverityMustAmend {
				s += "!"
			}
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// The review of a letter of credit (审证), its amendment (改证) and its acceptance. One review of a letter of credit for four
// orders finds every kind of difference data show, each with both values; what has to be amended refuses the acceptance, and a
// person's finding does so too. The amendment settles the server's findings at the next review; whoever recorded the
// amendment does not accept it, and manager.1 accepts it, waiving the person's finding with a reason. A second amendment is
// refused whole and the accepted terms stay (UCP 600 article 10 c). When the order moves to a dearer revision the accepted
// letter of credit no longer fits: the list says that the order changed, the read shows the difference and the shipment is
// blocked for the rest. The bank's number stands once.
func TestALetterOfCreditIsReviewedAmendedAndAccepted(t *testing.T) {
	w := newLetterWorld(t)
	letterStage := func(amount string) stl.OrderStage {
		return stl.OrderStage{StageID: "P1", Trigger: "after_shipment", Percent: "100", AmountMinor: amount, ReleaseControl: "documents",
			Instrument: stlapi.InstrumentLetterOfCredit}
	}
	order := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "28800", "67200")
	for _, id := range []string{"shipment.a", "shipment.b"} {
		w.ful.put(fulapi.ShipmentDocumentRef{ShipmentID: id, ShipmentStatus: fulapi.StatusPrepared, Order: fulapi.OrderBinding{OrderID: "order.1", OrderRevision: 1}})
	}
	remitted := w.promised(w.activeOrder("order.tt", "customer.1", w.usd, payStage("P1", "order_confirmed", "10000")))
	remitted.Incoterm, remitted.NamedPlace, remitted.Delivery.Milestone, remitted.Delivery.Date = "CIF", "DEHAM", "arrival", day(30)
	w.orders.put(remitted)
	w.promised(w.activeOrder("order.cny", "customer.1", w.cny, letterStage("10000")))
	ended := w.promised(w.activeOrder("order.ended", "customer.1", w.usd, letterStage("50000")))
	ended.Status, ended.Ended = "closed", "closed"
	w.orders.put(ended)

	wrong := letterTerms("LC-2026-0001", func(c *stlapi.LetterTerms) {
		c.ApplicantID, c.AmountMinor, c.TolerancePlusPercent = "customer.2", "150000", 10
		c.LatestShipmentOn, c.ExpiresOn, c.Incoterm, c.PortOfLoading, c.PortOfDischarge, c.PartialShipments = day(5), day(5), "CIF", "CNSHA", "NLRTM", "prohibited"
		c.Documents = append(c.Documents, stlapi.LetterDocument{Kind: "insurance_policy", Originals: 1})
		c.Orders = []stlapi.LetterOrder{{OrderID: "order.1", AmountMinor: "50000"}, {OrderID: "order.tt", AmountMinor: "10000"},
			{OrderID: "order.cny", AmountMinor: "10000"}, {OrderID: "order.ended", AmountMinor: "60000"}}
	})
	recording := stlapi.RecordLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: "lc.1", ReceivedOn: day(-1), Terms: wrong, EvidenceIDs: []string{w.swift}}
	r, err := w.stl.RecordLetterOfCredit(w.doc, recording)
	w.must(err)
	if r.Status != stlapi.LetterReceived || r.RowVersion != 1 || r.ObjectID != "lc.1" {
		t.Fatalf("recorded %+v", r)
	}
	if again, err := w.stl.RecordLetterOfCredit(w.doc, recording); err != nil || !again.Replayed || again.ActionID != r.ActionID {
		t.Fatalf("the same command again %+v %v", again, err)
	}
	if rec, err := w.stl.Reconcile(w.doc, recording); err != nil || rec.State != kernel.ReconcileCommitted || rec.ActionID != r.ActionID || rec.ObjectID != "lc.1" {
		t.Fatalf("reconciled %+v %v", rec, err)
	}
	waits := func(revision int, reviewed bool) {
		t.Helper()
		if v := w.letter("lc.1"); v.WaitingRevision != revision || v.WaitingReviewed != reviewed {
			t.Errorf("revision %d waits, reviewed %v; want %d, %v", v.WaitingRevision, v.WaitingReviewed, revision, reviewed)
		}
	}
	waits(1, false)
	_, err = w.accept(w.manager, "lc.1", 1)
	wantRefused(t, "an acceptance before any review", err, kernel.CodeInvalidState, "/args/letter_of_credit_id")

	w.must2(w.review(w.doc2, "lc.1", 1, stlapi.LetterFindingInput{OrderID: "order.1", Severity: stlapi.SeverityMustAmend, Text: "货描写成 POLO SHIRTS，合同为 T-SHIRTS"}))
	v := w.letter("lc.1")
	if got, want := findings(v, "open"), []string{"amount_over order.ended", "amount_short order.1!", "applicant order.1!", "applicant order.cny!",
		"applicant order.ended!", "applicant order.tt!", "currency order.cny!", "delivery_date order.tt", "expiry order.1!", "expiry order.cny!",
		"expiry order.ended!", "incoterm order.1!", "incoterm order.cny!", "incoterm order.ended!", "insurance_document order.1!",
		"insurance_document order.cny!", "insurance_document order.ended!", "latest_shipment order.1!", "latest_shipment order.cny!",
		"latest_shipment order.ended!", "no_stage order.tt!", "order_ended order.ended!", "other order.1!", "partial_shipments order.1!",
		"partial_shipments!", "port_of_discharge order.tt!", "port_of_loading order.1!", "port_of_loading order.cny!", "port_of_loading order.ended!",
		"presentation_days!"}; !slices.Equal(got, want) {
		t.Fatalf("the review finds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, f := range v.Findings {
		if f.Code == "amount_short" && (f.Stated != "500.00 USD" || f.Expected != "672.00 USD") ||
			f.Code == "latest_shipment" && (f.Stated != day(5) || f.Expected != day(10)) || f.Code == "other" && (f.Source != "person" || f.FoundBy.ID != "doc.2") {
			t.Errorf("finding %+v", f)
		}
	}
	if len(v.Reviews) != 1 || len(v.Reviews[0].Orders) != 4 || v.Reviews[0].Orders[0] != (stlapi.LetterReviewedOrder{OrderID: "order.1", OrderRevision: 1,
		OrderHash: order.Binding.OrderHash, NeededMinor: "67200"}) || v.Reviews[0].ReviewedBy.ID != "doc.2" || v.OpenMustAmend != 28 ||
		!slices.Equal(v.Notices, []string{stlapi.NoticeBankHolidays}) || v.PresentationDays != 21 || v.PresentationDaysStated {
		t.Fatalf("after the review %+v", v)
	}
	number := func(code, order string) int {
		i := slices.IndexFunc(v.Findings, func(f stlapi.LetterFindingView) bool { return f.Code == code && f.OrderID == order })
		return v.Findings[i].Finding
	}
	_, err = w.accept(w.manager, "lc.1", 2)
	wantRefused(t, "an acceptance with findings open", err, stlapi.CodeLetterFindingsOpen, "/args/waivers")
	_, err = w.accept(w.manager, "lc.1", 2, stlapi.LetterFindingReason{Finding: number("currency", "order.cny"), Reason: "合成"})
	wantRefused(t, "a waiver of the currency", err, kernel.CodeInvalidKnownValue, "/args/waivers/0/finding")

	var ask []int
	for _, f := range v.Findings {
		if f.Severity == stlapi.SeverityMustAmend {
			ask = append(ask, f.Finding)
		}
	}
	w.must2(w.stl.RequestLetterAmendment(w.doc, stlapi.RequestLetterAmendment{IdempotencyKey: w.key(), LetterOfCreditID: "lc.1", ExpectedVersion: 2, Findings: ask,
		Text: "请贵司通知开证行修改如下条款……"}))
	if v = w.letter("lc.1"); v.Amendment != "requested" || len(v.Requests) != 1 || v.Requests[0].AnsweredBy != 0 {
		t.Fatalf("after the request %+v", v)
	}
	waits(1, true)
	right := letterTerms("LC-2026-0001")
	_, err = w.amendment(w.clerkMg, "lc.1", 3, 1, letterTerms("LC-2026-0002"))
	wantRefused(t, "an amendment to another number", err, kernel.CodeInvalidKnownValue, "/args/terms/number")
	w.must2(w.amendment(w.clerkMg, "lc.1", 3, 1, right))
	waits(2, false)
	w.must2(w.review(w.doc2, "lc.1", 4))
	waits(2, true)
	v = w.letter("lc.1")
	if got := findings(v, "open"); !slices.Equal(got, []string{"other order.1!"}) || v.Amendment != "received" || v.Requests[0].AnsweredBy != 2 ||
		v.Status != stlapi.LetterReceived || v.Revision != 2 || v.Revisions[0].Status != "received" || v.Revisions[1].AmendmentNo != 1 {
		t.Fatalf("after the amendment and its review: open %v, %+v", got, v)
	}
	person := stlapi.LetterFindingReason{Finding: number("other", "order.1"), Reason: "改证后的货描已为 T-SHIRTS，人工核对"}
	_, err = w.accept(w.clerkMg, "lc.1", 5, person)
	wantRefused(t, "an acceptance by who recorded the amendment", err, stlapi.CodeIndependentReviewRequired, "/args/letter_of_credit_id")
	r, err = w.accept(w.manager, "lc.1", 5, person)
	w.must(err)
	v = w.letter("lc.1")
	if r.Status != stlapi.LetterAccepted || v.Status != stlapi.LetterAccepted || v.Revision != 2 || v.AmountMinor != "67200" || v.OpenMustAmend != 0 ||
		v.Revisions[0].Status != "superseded" || v.Revisions[1].Status != "accepted" || v.Revisions[1].DecidedBy.ID != "manager.1" ||
		len(v.Revisions[1].Differences) != 0 || v.Amendment != "" || !slices.Equal(findings(v, "waived"), []string{"other order.1!"}) ||
		len(v.Orders) != 1 || v.Orders[0] != (stlapi.LetterOrderView{OrderID: "order.1", CoveredMinor: "67200", DrawnMinor: "0", OrderRevision: 1, NeededMinor: "67200"}) {
		t.Fatalf("accepted %+v", v)
	}
	if fmt.Sprintf("%+v", v.Revisions[1].Terms) != fmt.Sprintf("%+v", right) {
		t.Fatalf("the terms read back\n%+v\nwere recorded as\n%+v", v.Revisions[1].Terms, right)
	}

	waits(0, false)
	w.must2(w.amendment(w.doc, "lc.1", 6, 2, letterTerms("LC-2026-0001", func(c *stlapi.LetterTerms) { c.ExpiresOn = day(25) })))
	waits(3, false)
	_, err = w.accept(w.manager, "lc.1", 7)
	wantRefused(t, "an acceptance of an amendment not reviewed", err, kernel.CodeInvalidState, "/args/letter_of_credit_id")
	w.must2(w.stl.RejectLetterAmendment(w.manager, stlapi.RejectLetterAmendment{IdempotencyKey: w.key(), LetterOfCreditID: "lc.1", ExpectedVersion: 7,
		Reason: "效期过短，不接受"}))
	_, err = w.amendment(w.doc, "lc.1", 8, 2, right)
	wantRefused(t, "an amendment number again", err, kernel.CodeInvalidKnownValue, "/args/amendment_no")
	if v = w.letter("lc.1"); v.Revision != 2 || v.ExpiresOn != day(41) || v.Revisions[2].Status != "rejected" || v.Revisions[2].DecisionReason != "效期过短，不接受" {
		t.Fatalf("after the rejection %+v", v)
	}
	waits(0, false)

	w.paid("order.1", "P1", "288.00")
	if c := w.condition("order.1", 1, stlapi.ScopeShipment, "shipment.a", day(0)); !c.Satisfied() || c.SecuredMinor != "67200" ||
		!slices.Equal(c.LetterOfCreditIDs, []string{"lc.1"}) {
		t.Fatalf("shipment under the accepted letter of credit %+v", c)
	}
	w.amended(order, "80000")
	page, err := w.stl.ListLettersOfCredit(w.manager, stlapi.LetterListQuery{OrderID: "order.1"})
	w.must(err)
	v = w.letter("lc.1")
	if len(page.LettersOfCredit) != 1 || !page.LettersOfCredit[0].OrderChanged || v.Orders[0].OrderRevision != 2 || v.Orders[0].NeededMinor != "80000" ||
		len(v.Revisions[1].Differences) != 1 || v.Revisions[1].Differences[0].Code != "amount_short" || v.OpenMustAmend != 0 {
		t.Fatalf("after the order's amendment: listed %+v, read %+v", page, v)
	}
	if c := w.condition("order.1", 2, stlapi.ScopeShipment, "shipment.a", day(0)); c.Reason != stlapi.PaymentLetterInsufficient || c.ShortfallMinor != "12800" ||
		c.StageID != "P2" {
		t.Fatalf("shipment of the dearer revision %+v", c)
	}
	w.must2(w.review(w.doc2, "lc.1", 8))
	if v = w.letter("lc.1"); v.OpenMustAmend != 1 || v.OrderChanged || v.Status != stlapi.LetterAccepted {
		t.Fatalf("reviewed again %+v", v)
	}

	_, err = w.record(w.doc, "lc.2", 0, right)
	wantRefused(t, "the bank's number again", err, stlapi.CodeBusinessKeyConflict, "/args/terms/number")
	closing := func(outcome string, evidence ...string) error {
		_, err := w.stl.CloseLetterOfCredit(w.manager, stlapi.CloseLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: "lc.1", ExpectedVersion: 9,
			Outcome: outcome, Reason: "客户改为电汇，双方同意撤证", EvidenceIDs: evidence})
		return err
	}
	wantRefused(t, "used up with nothing drawn", closing("used_up"), kernel.CodeInvalidKnownValue, "/args/outcome")
	wantRefused(t, "expired before its expiry", closing("expired"), kernel.CodeInvalidKnownValue, "/args/outcome")
	wantRefused(t, "cancelled without the agreement", closing("cancelled"), kernel.CodeInvalidKnownValue, "/args/evidence_ids")
	w.must(closing("cancelled", w.swift))
	if v = w.letter("lc.1"); v.Status != stlapi.LetterClosed || v.UnusedMinor != "67200" || v.Outcome != "cancelled" || v.ClosedBy.ID != "manager.1" ||
		len(v.Revisions[1].Differences) != 0 {
		t.Fatalf("closed %+v", v)
	}
	_, err = w.review(w.doc2, "lc.1", 10)
	wantRefused(t, "a review of a closed one", err, kernel.CodeInvalidState, "/args/letter_of_credit_id")
	w.must2(w.record(w.doc, "lc.2", 0, right)) // the number is free once the other is closed
	if c := w.condition("order.1", 2, stlapi.ScopeShipment, "shipment.a", day(0)); c.Reason != stlapi.PaymentLetterNotAccepted || c.ShortfallMinor != "80000" {
		t.Fatalf("shipment once it is closed %+v", c)
	}

	var got []string
	for _, e := range w.events("company.A", stlapi.Source) {
		if e.Payload["letter_of_credit_id"] == "lc.1" {
			got = append(got, strings.TrimSuffix(strings.TrimPrefix(e.Type, "idp-brant.stl.letter_of_credit_"), ".v1")+fmt.Sprint(" r", e.Payload["revision"]))
		}
	}
	if want := []string{"recorded r1", "reviewed r1", "amendment_requested r1", "amendment_recorded r2", "reviewed r2", "accepted r2", "amendment_recorded r3",
		"amendment_rejected r3", "reviewed r2", "closed r2"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

// wantCondition requires v to be blocked for reason with shortfall, or satisfied for "", with secured minor units on the
// instruments and resting on the letters of credit and presentations ids.
func wantCondition(t *testing.T, what string, v stlapi.PaymentVerdict, reason, shortfall, secured string, ids ...string) {
	t.Helper()
	code := map[bool]string{true: "", false: stlapi.CodeCommercialReleaseBlocked}[reason == ""]
	if v.Satisfied() != (reason == "") || v.Reason != reason || v.Code != code || v.ShortfallMinor != shortfall || v.SecuredMinor != secured ||
		!slices.Equal(slices.Concat(v.LetterOfCreditIDs, v.PresentationIDs), ids) {
		t.Errorf("%s: %q short %q secured %q on %v %v, want %q short %q secured %q on %v", what, v.Reason, v.ShortfallMinor, v.SecuredMinor,
			v.LetterOfCreditIDs, v.PresentationIDs, reason, shortfall, secured, ids)
	}
}

// PaymentConditionGuard v2 for the shipment of an order whose P2 is paid by letter of credit (STL-INV-003, STL-INV-021):
// the deposit by remittance first, then a letter of credit that is there, accepted, in time on the UTC day asked about and
// large enough to the cent, its plus tolerance not counted. Money applied to the stage and a second letter of credit count; one
// in another currency does not. Without an account, or at another revision, it answers as v1.
func TestTheShipmentOfAnOrderPaidByLetterOfCreditIsBlockedUntilItIsCovered(t *testing.T) {
	w := newLetterWorld(t)
	o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "28800", "67200")
	shipment := func(on string) stlapi.PaymentVerdict {
		return w.condition("order.1", 1, stlapi.ScopeShipment, "shipment.1", on)
	}

	wantCondition(t, "no order account", w.condition("order.none", 1, stlapi.ScopeShipment, "shipment.1", day(0)), stlapi.PaymentNoAccount, "", "")
	wantCondition(t, "another revision", w.condition("order.1", 2, stlapi.ScopeShipment, "shipment.1", day(0)), stlapi.PaymentRevisionMismatch, "", "")
	v := shipment(day(0))
	wantCondition(t, "the deposit unpaid", v, stlapi.PaymentStageUnpaid, "28800", "0")
	if v.StageID != "P1" || v.StageInstrument != "" || v.RequiredMinor != "96000" {
		t.Errorf("the deposit unpaid %+v", v)
	}
	w.paid("order.1", "P1", "288.00")
	v = shipment(day(0))
	wantCondition(t, "no letter of credit", v, stlapi.PaymentLetterMissing, "67200", "0")
	if v.StageID != "P2" || v.StageInstrument != stlapi.InstrumentLetterOfCredit || v.StageTrigger != polapi.TriggerAfterShipment || v.AppliedMinor != "28800" ||
		v.OrderHash != o.Binding.OrderHash {
		t.Errorf("no letter of credit %+v", v)
	}

	short := letterTerms("LC-A", covering("order.1", "67199"), func(c *stlapi.LetterTerms) { c.TolerancePlusPercent = 10 })
	w.must2(w.record(w.doc, "lc.a", 0, short))
	wantCondition(t, "not accepted", shipment(day(0)), stlapi.PaymentLetterNotAccepted, "67200", "0", "lc.a")
	w.acceptAsItIs("lc.a")
	wantCondition(t, "one cent short", shipment(day(0)), stlapi.PaymentLetterInsufficient, "1", "67199", "lc.a")
	w.paid("order.1", "P2", "0.01")
	v = shipment(day(0))
	wantCondition(t, "the cent remitted", v, "", "", "67199", "lc.a")
	if v.RequiredMinor != "96000" || v.AppliedMinor != "28801" {
		t.Errorf("the cent remitted %+v", v)
	}
	wantCondition(t, "on the latest shipment date", shipment(day(20)), "", "", "67199", "lc.a")
	wantCondition(t, "a day after the latest shipment date", shipment(day(21)), stlapi.PaymentLetterLate, "67199", "0", "lc.a")

	// Two letters of credit, one without a latest shipment date: it gives until its expiry.
	w.paidBy(stlapi.InstrumentLetterOfCredit, "order.2", "0", "67200")
	second := func(on string) stlapi.PaymentVerdict {
		return w.condition("order.2", 1, stlapi.ScopeShipment, "shipment.2", on)
	}
	w.accepted("lc.b", letterTerms("LC-B", covering("order.2", "67000")))
	wantCondition(t, "the first of two", second(day(0)), stlapi.PaymentLetterInsufficient, "200", "67000", "lc.b")
	w.accepted("lc.c", letterTerms("LC-C", covering("order.2", "67200"), func(c *stlapi.LetterTerms) { c.LatestShipmentOn = "" }))
	wantCondition(t, "both", second(day(0)), "", "", "67200", "lc.b", "lc.c")
	wantCondition(t, "the second alone on its expiry", second(day(41)), "", "", "67200", "lc.c")
	wantCondition(t, "a day after its expiry", second(day(42)), stlapi.PaymentLetterLate, "67200", "0", "lc.b", "lc.c")

	// One letter of credit for two orders: what one order's shipment draws beyond its part is gone for the other's.
	third, fourth := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.3", "0", "50000"), w.paidBy(stlapi.InstrumentLetterOfCredit, "order.4", "0", "50000")
	w.accepted("lc.d", letterTerms("LC-D", func(c *stlapi.LetterTerms) {
		c.AmountMinor, c.Orders = "100000", []stlapi.LetterOrder{{OrderID: "order.3", AmountMinor: "50000"}, {OrderID: "order.4", AmountMinor: "50000"}}
	}))
	w.issued(third, "shipment.3", "70000", day(-1))
	wantCondition(t, "nothing drawn", w.condition("order.4", 1, stlapi.ScopeShipment, "shipment.4", day(0)), "", "", "50000", "lc.d")
	w.must2(w.prepare("p.3", underLetter("lc.d"), "shipment.3", "70000"))
	wantCondition(t, "the other order drew", w.condition("order.4", 1, stlapi.ScopeShipment, "shipment.4", day(0)), stlapi.PaymentLetterInsufficient, "20000",
		"30000", "lc.d")

	// A letter of credit in another currency than the order's gives it nothing.
	fourth.Currency = stl.CurrencyRef{ID: w.cny.ConfigID, Revision: w.cny.Revision}
	fourth.Binding.OrderID, fourth.Binding.OrderHash = "order.5", orderHashOf("order.5", 1)
	w.orders.put(fourth)
	w.must2(w.stl.OpenOrderAccount(w.system, w.openCmd(fourth)))
	w.must2(w.record(w.doc, "lc.e", 0, letterTerms("LC-E", covering("order.5", "50000"))))
	wantCondition(t, "another currency", w.condition("order.5", 1, stlapi.ScopeShipment, "shipment.5", day(0)), stlapi.PaymentLetterMissing, "50000", "0")
}

// issued has FUL confirm shipment id of o with its documents issued: the invoice asks payable minor units, and the bill of
// lading states onBoard, CNNGB and DEHAM.
func (w *letterWorld) issued(o stl.Order, id, payable, onBoard string) fulapi.ShipmentDocumentRef {
	document := func(kind, number string) fulapi.IssuedDocumentRef {
		return fulapi.IssuedDocumentRef{Kind: kind, Version: 1, Number: number + id, ContentSHA256: orderHashOf(number+id, 1)}
	}
	invoice, lading := document("commercial_invoice", "CI-"), document("bill_of_lading", "BL-")
	invoice.Currency, invoice.MinorUnits, invoice.PayableMinor = "USD", 2, payable
	lading.ShippedOnBoard, lading.PortOfLoading, lading.PortOfDischarge = onBoard, "CNNGB", "DEHAM"
	s := fulapi.ShipmentDocumentRef{ShipmentID: id, ShipmentStatus: fulapi.StatusConfirmed, Order: fulapi.OrderBinding(o.Binding),
		Issued: []fulapi.IssuedDocumentRef{invoice, document("packing_list", "PL-"), lading}}
	w.ful.put(s)
	return s
}

func underLetter(letter string) stlapi.PresentedUnder {
	return stlapi.PresentedUnder{LetterOfCreditID: letter}
}

// prepare has doc.1 prepare presentation id of shipment: three originals each of the invoice and the bill of lading, amount drawn.
func (w *letterWorld) prepare(id string, u stlapi.PresentedUnder, shipment, amount string, changes ...func(*stlapi.PreparePresentation)) (stlapi.Receipt, error) {
	cmd := stlapi.PreparePresentation{IdempotencyKey: w.key(), PresentationID: id, Under: u, ShipmentID: shipment, AmountMinor: amount,
		Documents: []stlapi.PresentedDocument{{Kind: "commercial_invoice", DocumentVersion: 1, Originals: 3}, {Kind: "bill_of_lading", DocumentVersion: 1, Originals: 3}}}
	for _, change := range changes {
		change(&cmd)
	}
	return w.stl.PreparePresentation(w.doc, cmd)
}

func (w *letterWorld) present(id string, version int64, on string) (stlapi.Receipt, error) {
	return w.stl.Present(w.doc, stlapi.Present{IdempotencyKey: w.key(), PresentationID: id, ExpectedVersion: version, PresentedOn: on, BankReference: "EXP-" + id,
		EvidenceIDs: []string{w.swift}})
}

// respond has treasury.1 record the bank's answer of today: complying, or discrepant with discrepancies.
func (w *letterWorld) respond(id string, version int64, discrepancies ...string) (stlapi.Receipt, error) {
	outcome := map[bool]string{true: stlapi.ResponseComplying, false: stlapi.ResponseDiscrepant}[len(discrepancies) == 0]
	return w.stl.RecordResponse(w.treasury, stlapi.RecordResponse{IdempotencyKey: w.key(), PresentationID: id, ExpectedVersion: version, ReceivedOn: day(0),
		Outcome: outcome, Discrepancies: discrepancies, EvidenceIDs: []string{w.swift}})
}

func (w *letterWorld) resolve(ctx context.Context, id string, version int64, no int, resolution string, evidence ...string) (stlapi.Receipt, error) {
	return w.stl.ResolveDiscrepancy(ctx, stlapi.ResolveDiscrepancy{IdempotencyKey: w.key(), PresentationID: id, ExpectedVersion: version, Discrepancy: no,
		Resolution: resolution, Reason: "合成：按来文处理", EvidenceIDs: evidence})
}

func (w *letterWorld) undertake(id string, version int64, outcome, maturesOn string) (stlapi.Receipt, error) {
	reason := map[bool]string{true: "开证行拒付，单据留存待指示"}[outcome == stlapi.PresentationRefused]
	return w.stl.RecordUndertaking(w.treasury, stlapi.RecordUndertaking{IdempotencyKey: w.key(), PresentationID: id, ExpectedVersion: version, Outcome: outcome,
		AnsweredOn: day(0), MaturesOn: maturesOn, Reason: reason, EvidenceIDs: []string{w.swift}})
}

func (w *letterWorld) presentation(id string) stlapi.PresentationView {
	w.t.Helper()
	v, err := w.stl.GetPresentation(w.manager, id)
	w.must(err)
	return v
}

// Two shipments of one order under a letter of credit that allows partial shipments (分批装运), each presented for its part.
// Without a presentation the documents stay with us; with one, and no discrepancy open, they go to the bank unpaid. A drawing
// of one cent more than what is left is a discrepancy and blocks its own shipment's documents alone. What a shipment draws
// blocks no other shipment, before or after the bank paid it, and is applied once; a refused presentation gives back what it
// drew. The letter of credit is closed when the bank has answered every presentation, and shows what was not used. A paid
// stage needs no presentation, but one with a discrepancy open holds the documents until it is settled or withdrawn.
func TestTwoPresentationsDrawOnOneLetterOfCredit(t *testing.T) {
	w := newLetterWorld(t)
	o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "28800", "67200")
	w.paid("order.1", "P1", "288.00")
	conditions := func(what, want string) {
		t.Helper()
		a, err := w.stl.GetOrderAccount(w.manager, "order.1")
		w.must(err)
		if got := fmt.Sprintf("%+v", a.Conditions); got != want {
			t.Errorf("the order account's conditions %s: %s, want %s", what, got, want)
		}
	}
	perShipment := "{Scope:documents Status:per_shipment Reason: RequiredMinor:28800 AppliedMinor:28800 SecuredMinor: StageID: ShortfallMinor: LetterOfCreditIDs:[]}"
	conditions("before the letter of credit", "[{Scope:shipment Status:blocked Reason:letter_of_credit_missing RequiredMinor:96000 AppliedMinor:28800 SecuredMinor:0 "+
		"StageID:P2 ShortfallMinor:67200 LetterOfCreditIDs:[]} "+perShipment+"]")
	w.accepted("lc.1", letterTerms("LC-1"))
	conditions("with it", "[{Scope:shipment Status:satisfied Reason: RequiredMinor:96000 AppliedMinor:28800 SecuredMinor:67200 StageID: ShortfallMinor: "+
		"LetterOfCreditIDs:[lc.1]} "+perShipment+"]")
	w.issued(o, "shipment.1", "50000", day(-2)) // of the invoices, 150.00 and 138.00 are the deposit
	w.issued(o, "shipment.2", "46000", day(-1))
	documents := func(shipment string) stlapi.PaymentVerdict {
		return w.condition("order.1", 1, stlapi.ScopeDocuments, shipment, day(0))
	}
	shipping := func(shipment string) stlapi.PaymentVerdict {
		return w.condition("order.1", 1, stlapi.ScopeShipment, shipment, day(0))
	}

	wantCondition(t, "no presentation", documents("shipment.1"), stlapi.PaymentPresentationMissing, "67200", "0")
	r, err := w.prepare("p.1", underLetter("lc.1"), "shipment.1", "35000")
	w.must(err)
	if r.Status != stlapi.PresentationPrepared || r.RowVersion != 1 || r.ObjectID != "p.1" {
		t.Fatalf("prepared %+v", r)
	}
	wantCondition(t, "the first presentation", documents("shipment.1"), "", "", "67200", "lc.1", "p.1")
	_, err = w.prepare("p.1b", underLetter("lc.1"), "shipment.1", "100")
	wantRefused(t, "a second presentation of the shipment", err, kernel.CodeInvalidState, "/args/shipment_id")

	w.must2(w.prepare("p.2", underLetter("lc.1"), "shipment.2", "32201"))
	v := w.presentation("p.2")
	if len(v.Discrepancies) != 1 || v.Discrepancies[0].Code != "drawing_exceeds_credit" || v.Discrepancies[0].Stated != "672.00 USD" ||
		v.Discrepancies[0].Found != "672.01 USD" || v.OpenDiscrepancies != 1 {
		t.Fatalf("a cent too much %+v", v.Discrepancies)
	}
	wantCondition(t, "a cent too much", documents("shipment.2"), stlapi.PaymentDiscrepancyOpen, "67200", "0", "lc.1", "p.2")
	wantCondition(t, "the first shipment beside it", documents("shipment.1"), "", "", "67200", "lc.1", "p.1")
	for _, shipment := range []string{"shipment.1", "shipment.2"} {
		wantCondition(t, "what the other drew blocks no shipment", shipping(shipment), "", "", "67200", "lc.1")
	}
	cancel := func(id string, version int64) {
		t.Helper()
		w.must2(w.stl.CancelPresentation(w.doc, stlapi.CancelPresentation{IdempotencyKey: w.key(), PresentationID: id, ExpectedVersion: version, Reason: "金额填错，重新制单"}))
	}
	cancel("p.2", 1)
	wantCondition(t, "cancelled", documents("shipment.2"), stlapi.PaymentPresentationMissing, "67200", "0")
	w.must2(w.prepare("p.3", underLetter("lc.1"), "shipment.2", "32200"))

	w.must2(w.present("p.1", 1, day(-1)))
	w.must2(w.respond("p.1", 2))
	w.must2(w.undertake("p.1", 3, stlapi.PresentationHonoured, ""))
	w.paid("order.1", "P2", "350.00")
	if v = w.presentation("p.1"); v.Status != stlapi.PresentationHonoured || v.Undertaking == nil || v.Undertaking.RecordedBy.ID != "treasury.1" || len(v.Stages) != 1 ||
		v.Stages[0].StageID != "P2" || v.Stages[0].AmountMinor != "67200" || v.Stages[0].AppliedMinor != "35000" || v.BankReference != "EXP-p.1" {
		t.Fatalf("honoured %+v", v)
	}
	wantCondition(t, "the second shipment once the first is paid", shipping("shipment.2"), "", "", "32200", "lc.1")
	wantCondition(t, "its documents", documents("shipment.2"), "", "", "32200", "lc.1", "p.3")
	closing := stlapi.CloseLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: "lc.1", ExpectedVersion: 3, Outcome: "used_up", Reason: "已用完"}
	_, err = w.stl.CloseLetterOfCredit(w.manager, closing)
	wantRefused(t, "closing while a presentation is out", err, kernel.CodeInvalidState, "/args/letter_of_credit_id")

	w.must2(w.present("p.3", 1, day(0)))
	w.must2(w.undertake("p.3", 2, stlapi.PresentationRefused, ""))
	wantCondition(t, "refused", documents("shipment.2"), stlapi.PaymentPresentationRefused, "32200", "0", "lc.1", "p.3")
	if l := w.letter("lc.1"); l.DrawnMinor != "35000" || len(l.Presentations) != 3 || l.Orders[0].DrawnMinor != "35000" || l.RemainingMinor != "32200" ||
		l.DrawableMinor != "32200" {
		t.Fatalf("after the refusal %+v", l)
	}
	w.must2(w.prepare("p.4", underLetter("lc.1"), "shipment.2", "32200"))
	wantCondition(t, "presented again", documents("shipment.2"), "", "", "32200", "lc.1", "p.4")
	w.must2(w.present("p.4", 1, day(0)))
	w.must2(w.undertake("p.4", 2, stlapi.PresentationHonoured, ""))
	w.paid("order.1", "P2", "322.00")
	wantCondition(t, "the stage paid, for a shipment without a presentation", documents("shipment.3"), "", "", "0")
	wantCondition(t, "and to ship it", shipping("shipment.3"), "", "", "0", "lc.1")
	closing.IdempotencyKey = w.key()
	w.must2(w.stl.CloseLetterOfCredit(w.manager, closing))
	if l := w.letter("lc.1"); l.Status != stlapi.LetterClosed || l.UnusedMinor != "0" || l.DrawnMinor != "67200" || l.RemainingMinor != "" || l.DrawableMinor != "" {
		t.Fatalf("used up %+v", l)
	}
	s, err := w.stl.GetOrderSettlement(w.manager, "order.1")
	w.must(err)
	if len(s.LettersOfCredit) != 1 || s.LettersOfCredit[0] != (stlapi.LetterRef{LetterOfCreditID: "lc.1", Number: "LC-1", Status: "closed", Currency: "USD",
		CoveredMinor: "67200", DrawnMinor: "67200", LatestShipmentOn: day(20), ExpiresOn: day(41)}) || len(s.Presentations) != 4 {
		t.Fatalf("the order's settlement %+v %+v", s.LettersOfCredit, s.Presentations)
	}

	// The customer pays the stage by remittance while the bank's discrepancy is open.
	second := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.2", "0", "67200")
	w.accepted("lc.2", letterTerms("LC-2", covering("order.2", "67200")))
	w.issued(second, "shipment.4", "67200", day(-1))
	w.must2(w.prepare("p.5", underLetter("lc.2"), "shipment.4", "67200"))
	w.must2(w.present("p.5", 1, day(0)))
	w.must2(w.respond("p.5", 2, "B/L CONSIGNEE NOT AS PER L/C"))
	w.paid("order.2", "P2", "672.00")
	paid := func() stlapi.PaymentVerdict {
		return w.condition("order.2", 1, stlapi.ScopeDocuments, "shipment.4", day(0))
	}
	wantCondition(t, "a paid stage with a discrepancy open", paid(), stlapi.PaymentDiscrepancyOpen, "0", "0", "lc.2", "p.5")
	cancel("p.5", 3)
	wantCondition(t, "withdrawn", paid(), "", "", "0")
}

// A letter of credit with a plus tolerance has room for more than the order's stages paid by it. What is drawn beyond them is no
// discrepancy, as no bank objects to it, but a person is told of it: of the presentation that goes beyond, not of the one before
// it. The letter of credit says what is left of its amount and what may still be drawn, never less than nothing.
func TestADrawingBeyondTheOrdersStagesIsNamed(t *testing.T) {
	w := newLetterWorld(t)
	o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "28800", "67200")
	w.accepted("lc.1", letterTerms("LC-1", func(c *stlapi.LetterTerms) { c.TolerancePlusPercent = 5 }))
	left := func(what, drawn, remaining, drawable string) {
		t.Helper()
		if l := w.letter("lc.1"); l.DrawnMinor != drawn || l.RemainingMinor != remaining || l.DrawableMinor != drawable {
			t.Errorf("%s: drawn %s, remaining %s, drawable %s; want %s, %s, %s", what, l.DrawnMinor, l.RemainingMinor, l.DrawableMinor, drawn, remaining, drawable)
		}
	}
	beyond := func(id string) string {
		t.Helper()
		v := w.presentation(id)
		if len(v.Discrepancies) != 0 {
			t.Errorf("%s: %+v", id, v.Discrepancies)
		}
		for _, c := range v.Checks {
			if c.Code == "drawing_beyond_stages" {
				return c.Text
			}
		}
		return ""
	}
	left("before any presentation", "0", "67200", "70560")

	// The advance is spread over both invoices in no way data know: each drawing is less than its invoice.
	w.issued(o, "shipment.1", "50000", day(-2))
	w.issued(o, "shipment.2", "46000", day(-1))
	w.must2(w.prepare("p.1", underLetter("lc.1"), "shipment.1", "35000"))
	left("the first drawn", "35000", "32200", "35560")
	w.must2(w.prepare("p.2", underLetter("lc.1"), "shipment.2", "35560"))
	left("all drawn that may be", "70560", "0", "0")
	if first, second := beyond("p.1"), beyond("p.2"); first != "" || second != "The order's payment stages by letter of credit leave 322.00 USD: 355.60 USD is drawn" {
		t.Errorf("the first is told %q, the second %q", first, second)
	}
	w.must2(w.stl.CancelPresentation(w.doc, stlapi.CancelPresentation{IdempotencyKey: w.key(), PresentationID: "p.2", ExpectedVersion: 1, Reason: "多画了，重新制单"}))
	w.must2(w.prepare("p.3", underLetter("lc.1"), "shipment.2", "32200"))
	if got := beyond("p.3"); got != "" {
		t.Errorf("what the stages leave is drawn: told %q", got)
	}
}

// discrepancies writes those of v as "code source status", with the resolution of a settled one.
func discrepancies(v stlapi.PresentationView) []string {
	var out []string
	for _, d := range v.Discrepancies {
		out = append(out, strings.TrimSpace(d.Code+" "+d.Source+" "+d.Status+" "+d.Resolution))
	}
	return out
}

// The discrepancies of a presentation (不符点), found by data, by a person and by the bank, and each way to settle one. A
// corrected document has to settle what it is given for, and settles at once whatever else data no longer prove; the preparer
// does not judge a discrepancy to be none, nor does anyone the bank's; what was shipped late cannot be corrected, only
// accepted. The documents are not presented, and not honoured, while one is open. The read keeps every document presented,
// every answer and who did what, and lists what a person has to compare.
func TestTheDiscrepanciesOfAPresentationAreSettled(t *testing.T) {
	w := newLetterWorld(t)
	o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "28800", "67200")
	w.accepted("lc.1", letterTerms("LC-1", func(c *stlapi.LetterTerms) {
		c.LatestShipmentOn, c.PresentationDays, c.PartialShipments, c.Transhipment = day(-5), 10, "prohibited", "prohibited"
		c.AdditionalConditions = []string{"ALL DOCUMENTS MUST QUOTE THIS L/C NUMBER"}
		c.Documents = append(c.Documents, stlapi.LetterDocument{Kind: "packing_list", Originals: 2, Copies: 2}, stlapi.LetterDocument{Kind: "certificate_of_origin", Originals: 1},
			stlapi.LetterDocument{Kind: "inspection_certificate", Copies: 1})
	}))
	s := w.issued(o, "shipment.1", "96000", day(-3))
	s.Issued[2].PortOfLoading = "CNSHA"
	report := w.source(w.editor, "inspection.1", "合成检验证书：合格")
	version := func(kind string, of int64) *fulapi.IssuedDocumentRef { // issued now, in place of the version before
		s.Issued = slices.Clone(s.Issued)
		i := slices.IndexFunc(s.Issued, func(d fulapi.IssuedDocumentRef) bool { return d.Kind == kind })
		if i < 0 {
			s.Issued, i = append(s.Issued, fulapi.IssuedDocumentRef{Kind: kind, Number: kind}), len(s.Issued)
		}
		s.Issued[i].Version, s.Issued[i].ContentSHA256 = of, orderHashOf(kind, of)
		return &s.Issued[i]
	}

	w.must2(w.prepare("p.1", underLetter("lc.1"), "shipment.1", "67200", func(c *stlapi.PreparePresentation) {
		c.Documents[1].Originals = 2
		c.Documents = append(c.Documents, stlapi.PresentedDocument{Kind: "packing_list", DocumentVersion: 1, Originals: 1, Copies: 1},
			stlapi.PresentedDocument{Kind: "inspection_certificate", SourceID: report, Originals: 1})
		c.Discrepancies = []string{"发票签章不清晰"}
	}))
	v := w.presentation("p.1")
	if got, want := discrepancies(v), []string{"originals_short server open", "originals_short server open", "document_missing server open", "shipped_late server open",
		"port_of_loading server open", "other person open"}; !slices.Equal(got, want) {
		t.Fatalf("prepared with %v, want %v", got, want)
	}
	if v.LastDay != day(7) || v.ShippedOn != day(-3) || v.PresentationDays != 10 || v.LetterRevision != 1 || v.OrderRevision != 1 ||
		!slices.Equal(v.Checks, []stlapi.PresentationCheck{{Code: "document_wording", Text: "bill_of_lading: FULL SET CLEAN ON BOARD, TO ORDER, BLANK ENDORSED"},
			{Code: "goods", Text: "120 PCS COTTON KNITTED T-SHIRTS\nAS PER ORDER 1"}, {Code: "condition", Text: "ALL DOCUMENTS MUST QUOTE THIS L/C NUMBER"},
			{Code: "transhipment", Text: "prohibited"}}) || !slices.Equal(v.Notices, []string{stlapi.NoticeBankHolidays}) {
		t.Fatalf("prepared %+v", v)
	}
	_, err := w.present("p.1", 1, day(0))
	wantRefused(t, "presented with discrepancies open", err, stlapi.CodeDiscrepancyOpen, "/args/presentation_id")

	correct := func(version int64, no int, document stlapi.PresentedDocument) error {
		_, err := w.stl.ResolveDiscrepancy(w.doc, stlapi.ResolveDiscrepancy{IdempotencyKey: w.key(), PresentationID: "p.1", ExpectedVersion: version, Discrepancy: no,
			Resolution: stlapi.ResolutionCorrected, Document: &document, CorrectedOn: day(0), Reason: "已换单"})
		return err
	}
	lading := stlapi.PresentedDocument{Kind: "bill_of_lading", DocumentVersion: 2, Originals: 3}
	wantRefused(t, "a version not issued", correct(1, 5, lading), stlapi.CodeReferenceStale, "/args/document/document_version")
	version("bill_of_lading", 2).PortOfLoading = "CNNGB"
	w.ful.put(s)
	wantRefused(t, "another document than the missing one", correct(1, 3, lading), kernel.CodeInvalidKnownValue, "/args/document")
	w.must(correct(1, 5, lading)) // the port, and the third original with it
	v = w.presentation("p.1")
	if got, want := discrepancies(v), []string{"originals_short server resolved corrected", "originals_short server open", "document_missing server open",
		"shipped_late server open", "port_of_loading server resolved corrected", "other person open"}; !slices.Equal(got, want) {
		t.Fatalf("a new bill of lading leaves %v, want %v", got, want)
	}
	if d := v.Documents[1]; d.Kind != "bill_of_lading" || !d.Replaced || d.DocumentVersion != 1 || d.IssuedVersion != 2 || len(v.Documents) != 5 ||
		v.Documents[4].DocumentVersion != 2 || v.Documents[4].Replaced || v.Documents[4].DocumentSHA256 != orderHashOf("bill_of_lading", 2) {
		t.Fatalf("the documents after it %+v", v.Documents)
	}
	w.must(correct(2, 2, stlapi.PresentedDocument{Kind: "packing_list", DocumentVersion: 1, Originals: 2, Copies: 2}))
	version("certificate_of_origin", 1)
	w.ful.put(s)
	w.must(correct(3, 3, stlapi.PresentedDocument{Kind: "certificate_of_origin", DocumentVersion: 1, Originals: 1}))
	_, err = w.resolve(w.doc, "p.1", 4, 6, stlapi.ResolutionNotADiscrepancy)
	wantRefused(t, "judged by the preparer", err, stlapi.CodeIndependentReviewRequired, "/args/resolution")
	w.must2(w.resolve(w.manager, "p.1", 4, 6, stlapi.ResolutionNotADiscrepancy))
	_, err = w.resolve(w.doc, "p.1", 5, 4, stlapi.ResolutionAcceptedByApplicant, "evidence.none")
	wantRefused(t, "accepted on evidence EVD does not have", err, kernel.CodeReferenceInvalid, "/args/evidence_ids/0")
	w.must2(w.resolve(w.doc, "p.1", 5, 4, stlapi.ResolutionAcceptedByApplicant, w.swift))
	_, err = w.resolve(w.doc, "p.1", 6, 4, stlapi.ResolutionAcceptedByBank, w.swift)
	wantRefused(t, "a settled one again", err, kernel.CodeInvalidKnownValue, "/args/discrepancy")

	w.must2(w.present("p.1", 6, day(0)))
	_, err = w.undertake("p.1", 7, stlapi.PresentationAccepted, day(60))
	wantRefused(t, "a draft accepted under a letter of credit payable at sight", err, kernel.CodeInvalidKnownValue, "/args/outcome")
	w.must2(w.respond("p.1", 7, "GOODS DESCRIPTION ON B/L DIFFERS", "LATE SHIPMENT"))
	_, err = w.undertake("p.1", 8, stlapi.PresentationHonoured, "")
	wantRefused(t, "honoured with the bank's discrepancies open", err, stlapi.CodeDiscrepancyOpen, "/args/presentation_id")
	_, err = w.resolve(w.manager, "p.1", 8, 7, stlapi.ResolutionNotADiscrepancy)
	wantRefused(t, "the bank's judged to be none", err, kernel.CodeInvalidKnownValue, "/args/resolution")
	w.must2(w.resolve(w.manager, "p.1", 8, 7, stlapi.ResolutionAcceptedByApplicant, w.swift))
	w.must2(w.respond("p.1", 9))
	w.must2(w.undertake("p.1", 10, stlapi.PresentationHonoured, ""))
	_, err = w.respond("p.1", 11)
	wantRefused(t, "an answer after the bank paid", err, kernel.CodeInvalidState, "/args/presentation_id")

	v = w.presentation("p.1")
	if got, want := discrepancies(v)[5:], []string{"other person resolved not_a_discrepancy", "bank bank resolved accepted_by_applicant",
		"bank bank resolved accepted_by_bank"}; !slices.Equal(got, want) {
		t.Fatalf("at the end %v, want %v", got, want)
	}
	if d := v.Discrepancies[3]; d.Stated != day(-5) || d.Found != day(-3) || d.ResolvedBy == nil || d.ResolvedBy.ID != "doc.1" || d.Reason == "" ||
		!slices.Equal(d.EvidenceIDs, []string{w.swift}) || d.RaisedBy.ID != "doc.1" {
		t.Fatalf("shipped late %+v", d)
	}
	if d := v.Discrepancies[1]; d.CorrectedOn != day(0) || d.ResolvedBy == nil || d.Reason != "已换单" {
		t.Fatalf("the packing list %+v", d)
	}
	if v.Status != stlapi.PresentationHonoured || v.OpenDiscrepancies != 0 || v.Version != 11 || len(v.Responses) != 2 || v.Responses[0].Outcome != stlapi.ResponseDiscrepant ||
		v.Responses[1].Outcome != stlapi.ResponseComplying || v.Responses[1].RecordedBy.ID != "treasury.1" || v.PresentedOn != day(0) || v.PresentedBy.ID != "doc.1" ||
		!slices.Equal(v.PresentedEvidenceIDs, []string{w.swift}) || v.Undertaking.AnsweredOn != day(0) || len(v.Documents) != 7 {
		t.Fatalf("at the end %+v", v)
	}
	var got []string
	for _, e := range w.events("company.A", stlapi.Source) {
		if e.Payload["presentation_id"] == "p.1" {
			got = append(got, fmt.Sprintf("%s %v %v", strings.TrimSuffix(strings.TrimPrefix(e.Type, "idp-brant.stl.presentation_"), ".v1"), e.Payload["status"],
				e.Payload["open_discrepancies"]))
		}
	}
	if want := []string{"prepared prepared 6", "discrepancy_resolved prepared 4", "discrepancy_resolved prepared 3", "discrepancy_resolved prepared 2",
		"discrepancy_resolved prepared 1", "discrepancy_resolved prepared 0", "presented presented 0", "response_recorded presented 2",
		"discrepancy_resolved presented 1", "response_recorded presented 0", "undertaking_recorded honoured 0"}; !slices.Equal(got, want) {
		t.Fatalf("events\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// On board a month ago, the last day to present has passed. Partial shipments are prohibited and all of the amount is drawn, so
	// a second drawing is one too many; and the invoice asks a cent more than the letter of credit and the deposit carry.
	w.issued(o, "shipment.2", "96001", day(-30))
	w.must2(w.prepare("p.2", underLetter("lc.1"), "shipment.2", "67200", func(c *stlapi.PreparePresentation) { c.Documents = c.Documents[:2] }))
	v = w.presentation("p.2")
	if got, want := discrepancies(v), []string{"document_missing server open", "document_missing server open", "document_missing server open", "invoice_amount server open",
		"drawing_exceeds_credit server open", "partial_shipment server open", "presented_late server open"}; !slices.Equal(got, want) || v.LastDay != day(-20) {
		t.Fatalf("the second presentation: %v by %s, want %v", got, v.LastDay, want)
	}
}

// The documents leave as they were judged (STL-INV-021, STL-INV-022). A presentation is judged by the terms in force when it is
// prepared, so an amendment is not accepted while one is prepared and not presented; prepared anew, it is judged by the amended
// terms. Once the bank has the documents an amendment changes nothing of them and is accepted. The documents of a presentation
// that is only prepared stay with us from the day after its last day to present, unless presenting late was accepted. The guard
// names the version of the bill of lading that was judged, for FUL to release no other.
func TestTheDocumentsLeaveAsTheyWereJudged(t *testing.T) {
	w := newLetterWorld(t)
	o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "0", "67200")
	w.accepted("lc.1", letterTerms("LC-1"))
	s := w.issued(o, "shipment.1", "67200", day(-2))
	w.must2(w.prepare("p.1", underLetter("lc.1"), "shipment.1", "67200"))
	documents := func(on string) stlapi.PaymentVerdict {
		return w.condition("order.1", 1, stlapi.ScopeDocuments, "shipment.1", on)
	}
	lading := func(what string, v stlapi.PaymentVerdict, want ...int64) {
		t.Helper()
		if !slices.Equal(v.BillOfLadingVersions, want) {
			t.Errorf("%s: the bill of lading judged is %v, want %v", what, v.BillOfLadingVersions, want)
		}
	}
	if v := w.presentation("p.1"); v.LastDay != day(19) {
		t.Fatalf("the last day to present is %s", v.LastDay)
	}
	v := documents(day(19))
	wantCondition(t, "on the last day", v, "", "", "67200", "lc.1", "p.1")
	lading("prepared", v, 1)
	v = documents(day(20))
	wantCondition(t, "a day after the last day", v, stlapi.PaymentPresentationLate, "67200", "0", "lc.1", "p.1")
	if !strings.Contains(v.Explain(), "last day to present") {
		t.Errorf("it says %q", v.Explain())
	}
	s.Issued = slices.Clone(s.Issued)
	s.Issued[2].Version, s.Issued[2].ContentSHA256 = 2, orderHashOf("BL-2", 1)
	w.ful.put(s)
	lading("another version is issued", documents(day(0)), 1)

	stricter := func(expires string) stlapi.LetterTerms {
		return letterTerms("LC-1", func(c *stlapi.LetterTerms) {
			c.ExpiresOn, c.Documents = expires, append(c.Documents, stlapi.LetterDocument{Kind: "inspection_certificate", Originals: 1})
		})
	}
	w.must2(w.amendment(w.doc, "lc.1", 3, 1, stricter(day(41))))
	w.must2(w.review(w.doc2, "lc.1", 4))
	_, err := w.accept(w.manager, "lc.1", 5)
	wantRefused(t, "an amendment accepted while a presentation is prepared by the terms before", err, kernel.CodeInvalidState, "/args/letter_of_credit_id")
	w.must2(w.stl.CancelPresentation(w.doc, stlapi.CancelPresentation{IdempotencyKey: w.key(), PresentationID: "p.1", ExpectedVersion: 1, Reason: "改证后重新制单"}))
	w.must2(w.accept(w.manager, "lc.1", 5))
	second := func(c *stlapi.PreparePresentation) { c.Documents[1].DocumentVersion = 2 }
	w.must2(w.prepare("p.2", underLetter("lc.1"), "shipment.1", "67200", second))
	if v := w.presentation("p.2"); v.LetterRevision != 2 || !slices.Equal(discrepancies(v), []string{"document_missing server open"}) {
		t.Fatalf("by the amended terms: revision %d, %v", v.LetterRevision, discrepancies(v))
	}
	v = documents(day(0))
	wantCondition(t, "what the amendment asks for is missing", v, stlapi.PaymentDiscrepancyOpen, "67200", "0", "lc.1", "p.2")
	lading("prepared anew", v, 2)
	report := w.source(w.editor, "inspection.1", "合成检验证书：合格")
	w.must2(w.stl.ResolveDiscrepancy(w.doc, stlapi.ResolveDiscrepancy{IdempotencyKey: w.key(), PresentationID: "p.2", ExpectedVersion: 1, Discrepancy: 1,
		Resolution: stlapi.ResolutionCorrected, Document: &stlapi.PresentedDocument{Kind: "inspection_certificate", SourceID: report, Originals: 1},
		CorrectedOn: day(0), Reason: "补交检验证书"}))
	w.must2(w.present("p.2", 2, day(0)))
	w.must2(w.amendment(w.doc, "lc.1", 6, 2, stricter(day(45))))
	w.must2(w.review(w.doc2, "lc.1", 7))
	w.must2(w.accept(w.manager, "lc.1", 8))
	if v := w.presentation("p.2"); v.LetterRevision != 2 || v.LastDay != day(19) {
		t.Fatalf("with the bank: revision %d by %s", v.LetterRevision, v.LastDay)
	}
	wantCondition(t, "with the bank, after the last day", documents(day(20)), "", "", "67200", "lc.1", "p.2")

	// On board a month ago: too late from the start, and the applicant accepts it.
	w.issued(w.paidBy(stlapi.InstrumentLetterOfCredit, "order.2", "0", "67200"), "shipment.2", "67200", day(-30))
	w.accepted("lc.2", letterTerms("LC-2", covering("order.2", "67200")))
	w.must2(w.prepare("p.3", underLetter("lc.2"), "shipment.2", "67200"))
	late := func() stlapi.PaymentVerdict {
		return w.condition("order.2", 1, stlapi.ScopeDocuments, "shipment.2", day(0))
	}
	wantCondition(t, "prepared late", late(), stlapi.PaymentDiscrepancyOpen, "67200", "0", "lc.2", "p.3")
	w.must2(w.resolve(w.doc, "p.3", 1, 1, stlapi.ResolutionAcceptedByApplicant, w.swift))
	wantCondition(t, "presenting late was accepted", late(), "", "", "67200", "lc.2", "p.3")
	w.paid("order.2", "P2", "672.00")
	wantCondition(t, "a paid stage asks for no presentation in time", w.condition("order.2", 1, stlapi.ScopeDocuments, "shipment.2", day(60)), "", "", "0", "lc.2", "p.3")
}

// A discrepancy and the release of the shipment's documents meet (STL-INV-022, ADR-BR-004 option B). FUL's release (a
// downstream stand-in: it locks its root, calls PaymentConditionGuard v2 and writes) and STL's record_response are decided in
// the order they commit. The bank's discrepancy first: the release is refused. The release first: the answer waits until it
// has committed, and the next evaluation is blocked. The answer holding the presentation: the release waits, sees the
// discrepancy it did not see when it asked, and is refused.
func TestADiscrepancyAndTheReleaseOfTheDocumentsMeet(t *testing.T) {
	w := newLetterWorld(t)
	presented := func(n string) stlapi.PaymentQuery {
		o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order."+n, "0", "67200")
		w.accepted("lc."+n, letterTerms("LC-"+n, covering("order."+n, "67200")))
		w.issued(o, "shipment."+n, "67200", day(-1))
		w.must2(w.prepare("p."+n, underLetter("lc."+n), "shipment."+n, "67200"))
		w.must2(w.present("p."+n, 1, day(0)))
		w.d.createQuote("q." + n)
		return stlapi.PaymentQuery{OrderID: "order." + n, OrderRevision: 1, Scope: stlapi.ScopeDocuments, ShipmentID: "shipment." + n, At: time.Now()}
	}
	refused := func(what string, v stlapi.PaymentVerdict, err error, n string) {
		t.Helper()
		status, adopted := w.d.quote("q." + n)
		if code(err) != stlapi.CodeCommercialReleaseBlocked || v.Reason != stlapi.PaymentDiscrepancyOpen || status != "draft" || adopted != 0 {
			t.Fatalf("%s: %v, verdict %+v, shipment %s with %d bindings", what, err, v, status, adopted)
		}
	}

	q := presented("1")
	w.must2(w.respond("p.1", 2, "B/L NOT CLEAN"))
	v, err := w.d.release("q.1", q, stage{})
	refused("the bank first", v, err, "1")

	q = presented("2")
	answered, pids := make(chan error, 1), make(chan int32, 1)
	v, err = w.d.release("q.2", q, stage{pid: pids, hold: func() {
		pid := <-pids
		go func() {
			_, err := w.respond("p.2", 2, "B/L NOT CLEAN")
			answered <- err
		}()
		await(t, "the answer waits for the release", func() bool { return w.d.blocks(pid) }, answered)
	}})
	w.must(err)
	w.must(<-answered)
	if status, adopted := w.d.quote("q.2"); !v.Satisfied() || status != "active" || adopted != 1 {
		t.Fatalf("the release first: %+v, shipment %s with %d bindings", v, status, adopted)
	}
	wantCondition(t, "the next evaluation", w.condition("order.2", 1, stlapi.ScopeDocuments, "shipment.2", day(0)), stlapi.PaymentDiscrepancyOpen, "67200", "0",
		"lc.2", "p.2")

	q = presented("3")
	key := w.key()
	unblock := w.stlKeyBlocker(stlapi.CommandRecordResponse, key)
	go func() {
		_, err := w.stl.RecordResponse(w.treasury, stlapi.RecordResponse{IdempotencyKey: key, PresentationID: "p.3", ExpectedVersion: 2, ReceivedOn: day(0),
			Outcome: stlapi.ResponseDiscrepant, Discrepancies: []string{"B/L NOT CLEAN"}, EvidenceIDs: []string{w.swift}})
		answered <- err
	}()
	waitFor(t, "the answer, holding the presentation, to wait for its key", func() (waiting bool) {
		w.must(w.d.app.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock' AND position('INSERT INTO brant_stl.action_result' in query) > 0)`).Scan(&waiting))
		return waiting
	})
	type release struct {
		v   stlapi.PaymentVerdict
		err error
	}
	released := make(chan release, 1)
	go func() {
		v, err := w.d.release("q.3", q, stage{pid: pids})
		released <- release{v, err}
	}()
	pid := <-pids
	await(t, "the release waits for the answer", func() bool { return w.d.waitsForLock(pid) }, released)
	unblock()
	w.must(<-answered)
	r := <-released
	refused("the answer holding the presentation", r.v, r.err, "3")
}

// Two presentations for the last of a letter of credit's amount, prepared at the same moment for two shipments: the letter of
// credit is locked, so one is judged after the other and has the discrepancy, whichever comes first; together they never pass
// for what is there. Two of the same shipment, under a letter of credit or a collection, which locks none: one stands, the
// other is refused as if it came later.
func TestTwoPresentationsPreparedAtTheSameMoment(t *testing.T) {
	w := newLetterWorld(t)
	both := func(a, b func() (stlapi.Receipt, error)) (errs [2]error) {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i, prepare := range []func() (stlapi.Receipt, error){a, b} {
			wg.Go(func() {
				<-start
				_, errs[i] = prepare()
			})
		}
		close(start)
		wg.Wait()
		return errs
	}
	for round := range 5 {
		n := fmt.Sprint(round)
		o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order."+n, "0", "67200")
		w.accepted("lc."+n, letterTerms("LC-"+n, covering("order."+n, "67200")))
		w.issued(o, "shipment.a"+n, "35000", day(-1))
		w.issued(o, "shipment.b"+n, "35000", day(-1))
		errs := both(func() (stlapi.Receipt, error) {
			return w.prepare("p.a"+n, underLetter("lc."+n), "shipment.a"+n, "35000")
		},
			func() (stlapi.Receipt, error) {
				return w.prepare("p.b"+n, underLetter("lc."+n), "shipment.b"+n, "35000")
			})
		w.must(errs[0])
		w.must(errs[1])
		a, b := discrepancies(w.presentation("p.a"+n)), discrepancies(w.presentation("p.b"+n))
		if got := slices.Concat(a, b); !slices.Equal(got, []string{"drawing_exceeds_credit server open"}) {
			t.Fatalf("round %d: %v and %v, want one of them beyond the amount", round, a, b)
		}

		c := w.paidBy(stlapi.InstrumentDocumentsAgainstPayment, "order.c"+n, "0", "67200")
		w.issued(c, "shipment.c"+n, "67200", day(-1))
		errs = both(func() (stlapi.Receipt, error) {
			return w.prepare("p.c"+n, collection(stlapi.InstrumentDocumentsAgainstPayment, 0), "shipment.c"+n, "67200")
		},
			func() (stlapi.Receipt, error) {
				return w.prepare("p.d"+n, collection(stlapi.InstrumentDocumentsAgainstPayment, 0), "shipment.c"+n, "67200")
			})
		if errs[0] == nil {
			errs[0], errs[1] = errs[1], errs[0]
		}
		wantRefused(t, "the second of the same shipment", errs[0], kernel.CodeInvalidState, "/args/shipment_id")
		w.must(errs[1])
	}
}

// collection is a documentary collection by instrument, with a draft at days after the bill of lading's date unless 0.
func collection(instrument string, days int) stlapi.PresentedUnder {
	c := &stlapi.Collection{Instrument: instrument, RemittingBank: stlapi.Bank{Name: "Synthetic Remitting Bank", BIC: "SYNTCNBJ"},
		CollectingBank: stlapi.Bank{Name: "Synthetic Collecting Bank", BIC: "SYNTDEFF"}, TenorDays: days}
	if days > 0 {
		c.TenorFrom = "shipment_date"
	}
	return stlapi.PresentedUnder{Collection: c}
}

// What FUL asks one after the other of a shipment of an order on insured credit (PaymentConditionGuard v2, CreditInsuranceGuard
// v2; stl_credit_insurance_integration_test.go has the insurer's side): USD 700.00 is paid by letter of credit and 300.00
// against acceptance (D/A) in 30 days. The letter of credit holds the goods and takes nothing of the insurer's limit; what the
// customer only accepts leaves on credit, by a way the insurer has to approve, and takes it, to the cent.
func TestAnInsurersLimitIsTakenByWhatIsAcceptedNotByALetterOfCredit(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("300.00")
	w.creditLimit("limit.1", "300.00", "buyer.1")
	o := w.onCredit("order.mixed", "30000",
		stl.OrderStage{StageID: "P1", Trigger: "after_shipment", Percent: "70", AmountMinor: "70000", ReleaseControl: "documents", Instrument: stlapi.InstrumentLetterOfCredit},
		stl.OrderStage{StageID: "P2", Trigger: "after_shipment", Days: 30, Percent: "30", AmountMinor: "30000", Instrument: stlapi.InstrumentDocumentsAgainstAcceptance})
	paid, err := w.d.paymentGuard(stlapi.PaymentQuery{OrderID: o.Binding.OrderID, OrderRevision: 1, Scope: stlapi.ScopeShipment, ShipmentID: "s.1", At: time.Now()})
	w.must(err)
	if paid.Reason != stlapi.PaymentLetterMissing || paid.StageID != "P1" || paid.StageInstrument != stlapi.InstrumentLetterOfCredit {
		t.Fatalf("to ship without a letter of credit: %+v", paid)
	}
	if v := w.guard(asks(o, "s.1", "0", "70000")); v.Status != stlapi.CreditNothingOnCredit {
		t.Fatalf("goods the letter of credit pays: %+v", v)
	}
	whole := func() stlapi.CreditInsuranceVerdict { return w.guard(asks(o, "s.1", "0", "100000")) }
	blocked(t, "a limit for open account", whole(), stlapi.InsuranceModeNotApproved, "stage P2 is on documents against acceptance", "covers open account:")
	approve := func(version int64, amount string) {
		t.Helper()
		c := w.buyerLimitCmd("buyer.1", version, amount)
		c.PaymentModes = []string{stlapi.ModeDocumentsAgainstAcceptance}
		w.must2(w.stl.RecordBuyerLimit(w.officer, c))
	}
	approve(1, "300.00")
	if v := whole(); v.Status != stlapi.CreditWithinInsuredLimit || v.OnCredit.String() != "300.00 USD" || v.Share.String() != "300.00 USD" {
		t.Fatalf("the whole order: %+v", v)
	}
	approve(2, "299.99")
	blocked(t, "a cent less approved", whole(), stlapi.InsuranceLimitUsedUp)
}

// Collections (托收). The documents of a shipment to be paid against documents (D/P) go to the bank once a presentation is
// prepared; refused by the customer, they do not go a second time, until they are presented again or the stage is paid
// otherwise. Under documents against acceptance (D/A) the customer owes what it accepted until it falls due: an open account,
// which holds back no document. Neither blocks a shipment, neither has a last day, and an order whose stages name no such
// instrument has no presentation of the kind. A drawing below the invoice is no discrepancy, but the read says so.
func TestCollectionsArePresentedAndPaid(t *testing.T) {
	w := newLetterWorld(t)
	dp, da := stlapi.InstrumentDocumentsAgainstPayment, stlapi.InstrumentDocumentsAgainstAcceptance
	o := w.paidBy(dp, "order.dp", "28800", "67200")
	w.paid("order.dp", "P1", "288.00")
	w.issued(o, "shipment.dp", "96000", day(-2))
	documents := func(order, shipment string) stlapi.PaymentVerdict {
		return w.condition(order, 1, stlapi.ScopeDocuments, shipment, day(0))
	}
	v := w.condition("order.dp", 1, stlapi.ScopeShipment, "shipment.dp", day(0))
	wantCondition(t, "to ship against D/P", v, "", "", "")
	v = documents("order.dp", "shipment.dp")
	wantCondition(t, "D/P without a presentation", v, stlapi.PaymentPresentationMissing, "67200", "0")
	if v.StageInstrument != dp || v.StageID != "P2" {
		t.Errorf("D/P without a presentation %+v", v)
	}
	_, err := w.prepare("p.dp", collection(da, 60), "shipment.dp", "67200")
	wantRefused(t, "D/A for an order paid against documents", err, kernel.CodeInvalidKnownValue, "/args/under/collection/instrument")
	// A tenth of the claim, typed by mistake: the documents could leave for it, so the read tells the preparer.
	w.must2(w.prepare("p.slip", collection(dp, 0), "shipment.dp", "6720"))
	p := w.presentation("p.slip")
	if len(p.Discrepancies) != 0 || !slices.Equal(p.Checks, []stlapi.PresentationCheck{{Code: "drawing_below_invoice",
		Text: "The invoice asks 672.00 USD beyond the order's other payment stages: 67.20 USD is drawn"}}) {
		t.Fatalf("a tenth of the claim drawn %+v", p)
	}
	w.must2(w.stl.CancelPresentation(w.doc, stlapi.CancelPresentation{IdempotencyKey: w.key(), PresentationID: "p.slip", ExpectedVersion: 1, Reason: "金额填错，重新制单"}))
	w.must2(w.prepare("p.dp", collection(dp, 0), "shipment.dp", "67200"))
	wantCondition(t, "D/P with its presentation", documents("order.dp", "shipment.dp"), "", "", "67200", "p.dp")
	w.must2(w.present("p.dp", 1, day(-1)))
	w.must2(w.undertake("p.dp", 2, stlapi.PresentationRefused, ""))
	wantCondition(t, "D/P refused", documents("order.dp", "shipment.dp"), stlapi.PaymentPresentationRefused, "67200", "0", "p.dp")
	w.must2(w.prepare("p.dp2", collection(dp, 0), "shipment.dp", "67200"))
	w.must2(w.present("p.dp2", 1, day(0)))
	_, err = w.undertake("p.dp2", 2, stlapi.PresentationAccepted, day(60))
	wantRefused(t, "a draft accepted against D/P", err, kernel.CodeInvalidKnownValue, "/args/outcome")
	w.must2(w.undertake("p.dp2", 2, stlapi.PresentationHonoured, ""))
	w.paid("order.dp", "P2", "672.00")
	p = w.presentation("p.dp2")
	if p.Status != stlapi.PresentationHonoured || p.LastDay != "" || p.LetterOfCreditID != "" || p.Collection == nil ||
		*p.Collection != *collection(dp, 0).Collection || p.ShippedOn != day(-2) || len(p.Checks) != 0 || len(p.Notices) != 0 || p.Stages[0].AppliedMinor != "67200" {
		t.Fatalf("D/P paid %+v", p)
	}
	wantCondition(t, "D/P paid", documents("order.dp", "shipment.dp"), "", "", "0", "p.dp2")

	o = w.paidBy(da, "order.da", "0", "67200")
	w.issued(o, "shipment.da", "67200", day(-2))
	wantCondition(t, "D/A without a presentation", documents("order.da", "shipment.da"), "", "", "")
	w.must2(w.prepare("p.da", collection(da, 60), "shipment.da", "67201"))
	if p = w.presentation("p.da"); !slices.Equal(discrepancies(p), []string{"drawing_exceeds_invoice server open"}) || p.Collection.TenorDays != 60 ||
		p.Collection.TenorFrom != "shipment_date" {
		t.Fatalf("a draft of a cent more than the invoice %+v", p)
	}
	w.must2(w.stl.CancelPresentation(w.doc, stlapi.CancelPresentation{IdempotencyKey: w.key(), PresentationID: "p.da", ExpectedVersion: 1, Reason: "金额填错"}))
	w.must2(w.prepare("p.da2", collection(da, 60), "shipment.da", "67200"))
	w.must2(w.present("p.da2", 1, day(0)))
	w.must2(w.undertake("p.da2", 2, stlapi.PresentationAccepted, day(58)))
	if p = w.presentation("p.da2"); p.Status != stlapi.PresentationAccepted || p.MaturesOn != day(58) || p.Stages[0].AppliedMinor != "0" {
		t.Fatalf("D/A accepted %+v", p)
	}
	remitted := w.activeOrder("order.tt", "customer.1", w.usd, payStage("P1", "order_confirmed", "10000"))
	w.issued(remitted, "shipment.tt", "10000", day(-1))
	for _, instrument := range []string{dp, da} {
		_, err = w.prepare("p.tt", collection(instrument, 30), "shipment.tt", "10000")
		wantRefused(t, "a collection for an order paid by remittance", err, kernel.CodeInvalidKnownValue, "/args/under/collection/instrument")
	}
}

// Who may do what, and what is refused with which code and where: every command is for a person whose role holds it, never for
// an AI agent or the system; a person whose data scope is their own sees what they recorded and what covers only orders whose
// account is theirs, and another company sees nothing. What a command names upstream has to be there. The database holds
// the rules whatever the code does.
func TestLettersOfCreditAndPresentationsAreRefused(t *testing.T) {
	w := newLetterWorld(t)
	o := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "28800", "67200")
	w.accepted("lc.1", letterTerms("LC-1"))
	w.must2(w.record(w.doc, "lc.2", 0, letterTerms("LC-2", covering("order.1", "100"))))
	w.issued(o, "shipment.1", "96000", day(-1))
	w.must2(w.prepare("p.1", underLetter("lc.1"), "shipment.1", "67200", func(c *stlapi.PreparePresentation) { c.Discrepancies = []string{"签字不清"} }))

	terms, evidence := letterTerms("LC-3", covering("order.1", "100")), []string{w.swift}
	finding := []stlapi.LetterFindingReason{{Finding: 1, Reason: "合成"}}
	commands := []struct {
		name string
		run  func(ctx context.Context, letter, presentation string) (stlapi.Receipt, error)
	}{
		{stlapi.CommandRecordLetterOfCredit, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) {
			return w.record(ctx, letter, 1, terms)
		}},
		{stlapi.CommandReviewLetterOfCredit, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) { return w.review(ctx, letter, 1) }},
		{stlapi.CommandRequestLetterAmendment, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) {
			return w.stl.RequestLetterAmendment(ctx, stlapi.RequestLetterAmendment{IdempotencyKey: w.key(), LetterOfCreditID: letter, ExpectedVersion: 1, Findings: []int{1}, Text: "请改证"})
		}},
		{stlapi.CommandRecordLetterAmendment, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) {
			return w.amendment(ctx, letter, 1, 1, terms)
		}},
		{stlapi.CommandAcceptLetterOfCredit, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) {
			return w.accept(ctx, letter, 1, finding...)
		}},
		{stlapi.CommandRejectLetterAmendment, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) {
			return w.stl.RejectLetterAmendment(ctx, stlapi.RejectLetterAmendment{IdempotencyKey: w.key(), LetterOfCreditID: letter, ExpectedVersion: 1, Reason: "合成"})
		}},
		{stlapi.CommandCloseLetterOfCredit, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) {
			return w.stl.CloseLetterOfCredit(ctx, stlapi.CloseLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: letter, ExpectedVersion: 1, Outcome: "cancelled",
				Reason: "合成", EvidenceIDs: evidence})
		}},
		{stlapi.CommandPresent, func(ctx context.Context, _, presentation string) (stlapi.Receipt, error) {
			return w.stl.Present(ctx, stlapi.Present{IdempotencyKey: w.key(), PresentationID: presentation, ExpectedVersion: 1, PresentedOn: day(0), BankReference: "EXP",
				EvidenceIDs: evidence})
		}},
		{stlapi.CommandRecordResponse, func(ctx context.Context, _, presentation string) (stlapi.Receipt, error) {
			return w.stl.RecordResponse(ctx, stlapi.RecordResponse{IdempotencyKey: w.key(), PresentationID: presentation, ExpectedVersion: 1, ReceivedOn: day(0),
				Outcome: stlapi.ResponseComplying, EvidenceIDs: evidence})
		}},
		{stlapi.CommandResolveDiscrepancy, func(ctx context.Context, _, presentation string) (stlapi.Receipt, error) {
			return w.resolve(ctx, presentation, 1, 1, stlapi.ResolutionNotADiscrepancy)
		}},
		{stlapi.CommandRecordUndertaking, func(ctx context.Context, _, presentation string) (stlapi.Receipt, error) {
			return w.stl.RecordUndertaking(ctx, stlapi.RecordUndertaking{IdempotencyKey: w.key(), PresentationID: presentation, ExpectedVersion: 1, Outcome: "honoured",
				AnsweredOn: day(0), EvidenceIDs: evidence})
		}},
		{stlapi.CommandCancelPresentation, func(ctx context.Context, _, presentation string) (stlapi.Receipt, error) {
			return w.stl.CancelPresentation(ctx, stlapi.CancelPresentation{IdempotencyKey: w.key(), PresentationID: presentation, ExpectedVersion: 1, Reason: "合成"})
		}},
		{stlapi.CommandPreparePresentation, func(ctx context.Context, letter, _ string) (stlapi.Receipt, error) {
			return w.stl.PreparePresentation(ctx, stlapi.PreparePresentation{IdempotencyKey: w.key(), PresentationID: "p.new", Under: underLetter(letter), ShipmentID: "shipment.1",
				AmountMinor: "100", Documents: []stlapi.PresentedDocument{{Kind: "commercial_invoice", DocumentVersion: 1, Originals: 1}}})
		}},
	}
	every := []string{stlapi.PermissionRead, "evd.read", "pol.read", "pty.read", "order_account.open"}
	for _, c := range commands {
		every = append(every, c.name)
	}
	person := func(company, id, scope string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: actorRef("human", id), Permissions: permissions, DataScope: authorizationScope(scope)})
	}
	agent := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.letters"), Permissions: every, DataScope: "company"})
	system := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("system", "system:letters"), Permissions: every, DataScope: "company"})
	reader := person("company.A", "reader.1", "company", []string{stlapi.PermissionRead})
	own, other := person("company.A", "clerk.own", "own", every), person("company.B", "clerk.b", "company", every)
	for _, c := range commands {
		for who, ctx := range map[string]context.Context{"an AI agent": agent, "the system": system, "a person without the permission": reader} {
			_, err := c.run(ctx, "lc.2", "p.1")
			wantRefused(t, who+": "+c.name, err, kernel.CodePermissionDenied, "/")
		}
		wantCode, wantPath := kernel.CodeNotFound, "/args/letter_of_credit_id"
		switch {
		case c.name == stlapi.CommandPreparePresentation:
			wantCode, wantPath = kernel.CodeReferenceInvalid, "/args/under/letter_of_credit_id"
		case strings.HasPrefix(c.name, "presentation."):
			wantPath = "/args/presentation_id"
		}
		for who, ctx := range map[string]context.Context{"a person who sees what is theirs": own, "another company": other} {
			_, err := c.run(ctx, "lc.1", "p.1")
			wantRefused(t, who+": "+c.name, err, wantCode, wantPath)
		}
		_, err := c.run(w.clerkMg, "lc.none", "p.none")
		if c.name == stlapi.CommandRecordResponse || c.name == stlapi.CommandRecordUndertaking {
			_, err = c.run(w.treasury, "lc.none", "p.none")
		}
		wantRefused(t, "nothing there: "+c.name, err, wantCode, wantPath)
	}
	for who, ctx := range map[string]context.Context{"a person who sees what is theirs": own, "another company": other} {
		letters, err := w.stl.ListLettersOfCredit(ctx, stlapi.LetterListQuery{})
		w.must(err)
		presentations, err := w.stl.ListPresentations(ctx, stlapi.PresentationListQuery{})
		w.must(err)
		if len(letters.LettersOfCredit)+len(presentations.Presentations) != 0 {
			t.Errorf("%s lists %+v %+v", who, letters, presentations)
		}
		_, err = w.stl.GetLetterOfCredit(ctx, "lc.1")
		wantRefused(t, who+" reads the letter of credit", err, kernel.CodeNotFound, "/id")
		_, err = w.stl.GetPresentation(ctx, "p.1")
		wantRefused(t, who+" reads the presentation", err, kernel.CodeNotFound, "/id")
	}
	// Whoever opened an order's account sees what covers that order alone, whoever recorded it.
	theirs := stl.Order{Binding: stl.OrderBinding{OrderID: "order.own", OrderRevision: 1, OrderHash: orderHashOf("order.own", 1)}, Status: stl.OrderActive, CustomerID: "customer.1",
		Currency: o.Currency, Stages: o.Stages}
	w.promised(theirs)
	w.must2(w.stl.OpenOrderAccount(own, w.openCmd(theirs)))
	w.accepted("lc.own", letterTerms("LC-OWN", covering("order.own", "67200")))
	w.must2(w.record(w.doc, "lc.both", 0, letterTerms("LC-BOTH", func(c *stlapi.LetterTerms) {
		c.Orders = []stlapi.LetterOrder{{OrderID: "order.own", AmountMinor: "100"}, {OrderID: "order.1", AmountMinor: "100"}}
	})))
	w.issued(theirs, "shipment.own", "96000", day(-1))
	w.must2(w.prepare("p.own", underLetter("lc.own"), "shipment.own", "67200"))
	letters, err := w.stl.ListLettersOfCredit(own, stlapi.LetterListQuery{})
	w.must(err)
	presentations, err := w.stl.ListPresentations(own, stlapi.PresentationListQuery{})
	w.must(err)
	if len(letters.LettersOfCredit) != 1 || letters.LettersOfCredit[0].LetterOfCreditID != "lc.own" || len(presentations.Presentations) != 1 ||
		presentations.Presentations[0].PresentationID != "p.own" {
		t.Errorf("the owner of an account lists %+v %+v", letters, presentations)
	}
	if v, err := w.stl.GetLetterOfCredit(own, "lc.own"); err != nil || len(v.Presentations) != 1 {
		t.Errorf("the owner of an account reads %+v %v", v, err)
	}

	recording := func() stlapi.RecordLetterOfCredit {
		return stlapi.RecordLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: "lc.4", ReceivedOn: day(-1), Terms: letterTerms("LC-4"), EvidenceIDs: evidence}
	}
	for what, c := range map[string]struct {
		change     func(*stlapi.RecordLetterOfCredit)
		code, path string
	}{
		"an applicant PTY does not know":  {func(c *stlapi.RecordLetterOfCredit) { c.Terms.ApplicantID = "customer.none" }, kernel.CodeReferenceInvalid, "/args/terms/applicant_id"},
		"an order TRD does not know":      {func(c *stlapi.RecordLetterOfCredit) { c.Terms.Orders[0].OrderID = "order.none" }, kernel.CodeReferenceInvalid, "/args/terms/orders/0/order_id"},
		"a currency not in force":         {func(c *stlapi.RecordLetterOfCredit) { c.Terms.Currency = "JPY" }, kernel.CodeReferenceInvalid, "/args/terms/currency"},
		"evidence EVD does not have":      {func(c *stlapi.RecordLetterOfCredit) { c.EvidenceIDs = []string{"none"} }, kernel.CodeReferenceInvalid, "/args/evidence_ids/0"},
		"received in the future":          {func(c *stlapi.RecordLetterOfCredit) { c.ReceivedOn = day(3) }, kernel.CodeInvalidKnownValue, "/args/received_on"},
		"received before it was issued":   {func(c *stlapi.RecordLetterOfCredit) { c.ReceivedOn = day(-4) }, kernel.CodeInvalidKnownValue, "/args/received_on"},
		"covered for more than it is for": {func(c *stlapi.RecordLetterOfCredit) { c.Terms.Orders[0].AmountMinor = "67201" }, kernel.CodeInvalidKnownValue, "/args/terms/orders"},
		"a standing one as new":           {func(c *stlapi.RecordLetterOfCredit) { c.LetterOfCreditID = "lc.2" }, kernel.CodeVersionConflict, "/args/expected_version"},
		"an accepted one again": {func(c *stlapi.RecordLetterOfCredit) { c.LetterOfCreditID, c.ExpectedVersion = "lc.1", 3 }, kernel.CodeInvalidState,
			"/args/letter_of_credit_id"},
	} {
		cmd := recording()
		c.change(&cmd)
		_, err := w.stl.RecordLetterOfCredit(w.doc, cmd)
		wantRefused(t, what, err, c.code, c.path)
	}

	cancelled := w.issued(o, "shipment.gone", "96000", day(-1))
	cancelled.ShipmentStatus = fulapi.StatusCancelled
	w.ful.put(cancelled)
	bare := w.issued(o, "shipment.bare", "96000", day(-1))
	bare.ShipmentStatus, bare.Issued = fulapi.StatusPrepared, nil
	w.ful.put(bare)
	w.issued(o, "shipment.4", "96000", day(-1))
	w.issued(w.promised(w.activeOrder("order.2", "customer.1", w.usd, payStage("P1", "order_confirmed", "100"))), "shipment.2", "100", day(-1))
	unopened := o
	unopened.Binding.OrderID, unopened.Binding.OrderHash = "order.3", orderHashOf("order.3", 1)
	w.orders.put(unopened)
	w.issued(unopened, "shipment.3", "96000", day(-1))
	w.accepted("lc.3", letterTerms("LC-3", covering("order.3", "67200")))
	for what, c := range map[string]struct {
		id, letter, shipment string
		document             stlapi.PresentedDocument
		code, path           string
	}{
		"an ID that is taken":                      {"p.1", "lc.1", "shipment.4", stlapi.PresentedDocument{}, kernel.CodeInvalidState, "/args/presentation_id"},
		"a letter of credit not accepted":          {"p.2", "lc.2", "shipment.4", stlapi.PresentedDocument{}, kernel.CodeInvalidState, "/args/under/letter_of_credit_id"},
		"a shipment FUL does not know":             {"p.2", "lc.1", "shipment.none", stlapi.PresentedDocument{}, kernel.CodeReferenceInvalid, "/args/shipment_id"},
		"a cancelled shipment":                     {"p.2", "lc.1", "shipment.gone", stlapi.PresentedDocument{}, kernel.CodeReferenceInvalid, "/args/shipment_id"},
		"a shipment of an order it does not cover": {"p.2", "lc.1", "shipment.2", stlapi.PresentedDocument{}, kernel.CodeInvalidKnownValue, "/args/shipment_id"},
		"an order without an account":              {"p.2", "lc.3", "shipment.3", stlapi.PresentedDocument{}, kernel.CodeInvalidState, "/args/shipment_id"},
		"a document that is not issued":            {"p.2", "lc.1", "shipment.bare", stlapi.PresentedDocument{}, kernel.CodeReferenceInvalid, "/args/documents/0/document_version"},
		"another version than the one issued": {"p.2", "lc.1", "shipment.4", stlapi.PresentedDocument{Kind: "packing_list", DocumentVersion: 2, Originals: 1},
			stlapi.CodeReferenceStale, "/args/documents/2/document_version"},
		"a source EVD does not have": {"p.2", "lc.1", "shipment.4", stlapi.PresentedDocument{Kind: "inspection_certificate", SourceID: "none", Originals: 1},
			kernel.CodeReferenceInvalid, "/args/documents/2/source_id"},
	} {
		_, err := w.prepare(c.id, underLetter(c.letter), c.shipment, "100", func(p *stlapi.PreparePresentation) {
			if c.document.Kind != "" {
				p.Documents = append(p.Documents, c.document)
			}
		})
		wantRefused(t, what, err, c.code, c.path)
	}
	if a, b := w.count("company.A", "brant_stl.presentation WHERE presentation_id = 'p.2'"), w.count("company.A", "brant_stl.letter_of_credit WHERE letter_of_credit_id = 'lc.4'"); a+b != 0 {
		t.Errorf("refused commands left %d presentations and %d letters of credit", a, b)
	}

	// The database, as the application role.
	w.must2(w.stl.RequestLetterAmendment(w.doc, stlapi.RequestLetterAmendment{IdempotencyKey: w.key(), LetterOfCreditID: "lc.1", ExpectedVersion: 4, Findings: []int{w.found("lc.1")},
		Text: "请改证"}))
	w.must2(w.amendment(w.doc, "lc.1", 5, 1, letterTerms("LC-1")))
	w.must2(w.present("p.own", 1, day(0)))
	w.must2(w.respond("p.own", 2, "B/L NOT CLEAN"))
	for _, table := range []string{"letter_of_credit", "letter_of_credit_revision", "letter_of_credit_order", "letter_of_credit_finding", "letter_of_credit_review",
		"letter_of_credit_request", "presentation", "presentation_document", "presentation_discrepancy", "presentation_response"} {
		if a, b := w.count("company.A", "brant_stl."+table), w.count("company.B", "brant_stl."+table); a == 0 || b != 0 {
			t.Errorf("%s: company.A sees %d rows, company.B %d", table, a, b)
		}
	}
	const (
		decide = `UPDATE brant_stl.letter_of_credit_revision SET status = 'accepted', decided_by_kind = 'human', decide_epoch = 1, decided_at = now(), decision_reason = '',
			decided_by_id = `
		accept = `UPDATE brant_stl.letter_of_credit SET status = 'accepted', row_version = row_version + 1, updated_at = now() WHERE letter_of_credit_id = `
		honour = `UPDATE brant_stl.presentation SET status = 'honoured', row_version = row_version + 1, updated_at = now(), answered_on = current_date,
			answer_evidence_ids = '{x}', answer_reason = '', answered_by_kind = 'human', answered_by_id = 'raw', answer_epoch = 1, answered_at = now() WHERE presentation_id = `
		resolving = `UPDATE brant_stl.presentation_discrepancy SET status = 'resolved', evidence_ids = '{}', resolved_by_kind = 'human', resolve_epoch = 1,
			resolved_at = now(), resolve_reason = 'raw', resolution = 'not_a_discrepancy', resolved_by_id = `
	)
	for what, c := range map[string]struct {
		statements []string
		want       string
	}{
		"terms accepted by who recorded them":           {[]string{decide + `recorded_by_id WHERE letter_of_credit_id = 'lc.2'`}, "check constraint"},
		"a letter of credit accepted without its terms": {[]string{accept + `'lc.2'`}, "does not stand on the terms that count"},
		"terms accepted without the letter of credit": {[]string{decide + `'raw' WHERE letter_of_credit_id = 'lc.2'`,
			`UPDATE brant_stl.letter_of_credit SET row_version = row_version + 1 WHERE letter_of_credit_id = 'lc.2'`}, "does not stand on the terms that count"},
		"terms accepted with a finding open": {[]string{`INSERT INTO brant_stl.letter_of_credit_finding (tenant_id, company_id, letter_of_credit_id, finding, revision, source,
			code, order_id, must_amend, stated, expected, detail, status, found_by_kind, found_by_id, find_epoch, found_at) SELECT tenant_id, company_id, letter_of_credit_id, 1, 1,
			'person', 'other', '', true, '', '', 'raw', 'open', 'human', 'raw', 1, now() FROM brant_stl.letter_of_credit WHERE letter_of_credit_id = 'lc.2'`,
			decide + `'raw' WHERE letter_of_credit_id = 'lc.2'`, accept + `'lc.2'`}, "STL-INV-020"},
		"an amendment accepted while a presentation is prepared by the terms before": {[]string{
			`UPDATE brant_stl.letter_of_credit_revision SET status = 'superseded' WHERE letter_of_credit_id = 'lc.1' AND revision = 1`,
			decide + `'raw' WHERE letter_of_credit_id = 'lc.1' AND revision = 2`,
			`UPDATE brant_stl.letter_of_credit SET revision = 2, row_version = row_version + 1, updated_at = now() WHERE letter_of_credit_id = 'lc.1'`}, "STL-INV-021"},
		"terms rewritten":                   {[]string{`UPDATE brant_stl.letter_of_credit_revision SET terms = '{}' WHERE letter_of_credit_id = 'lc.2'`}, "permission denied"},
		"an accepted letter received again": {[]string{`UPDATE brant_stl.letter_of_credit SET status = 'received', row_version = row_version + 1 WHERE letter_of_credit_id = 'lc.1'`}, "state machine"},
		"a letter of credit deleted":        {[]string{`DELETE FROM brant_stl.letter_of_credit`}, "permission denied"},
		"an order covered in addition": {[]string{`INSERT INTO brant_stl.letter_of_credit_order SELECT tenant_id, company_id, letter_of_credit_id, 1, 'order.9', 1
			FROM brant_stl.letter_of_credit WHERE letter_of_credit_id = 'lc.1'`, `UPDATE brant_stl.letter_of_credit SET row_version = row_version + 1
			WHERE letter_of_credit_id = 'lc.1'`}, "does not stand on the terms that count"},
		"the currency waived": {[]string{`UPDATE brant_stl.letter_of_credit_finding SET status = 'waived', settled_by_kind = 'human', settled_by_id = 'raw', settle_epoch = 1,
			settled_at = now(), settle_reason = '' WHERE letter_of_credit_id = 'lc.1'`}, "check constraint"},
		"honoured with a discrepancy open": {[]string{honour + `'p.own'`}, "STL-INV-022"},
		"honoured before it was presented": {[]string{honour + `'p.1'`}, "state machine"},
		"the preparer's discrepancy judged by them": {[]string{resolving + `'doc.1' WHERE presentation_id = 'p.1'`, `UPDATE brant_stl.presentation SET row_version = row_version + 1
			WHERE presentation_id = 'p.1'`}, "STL-INV-022"},
		"the bank's judged to be none": {[]string{resolving + `'raw' WHERE presentation_id = 'p.own'`}, "check constraint"},
		"a second presentation of a shipment": {[]string{`INSERT INTO brant_stl.presentation SELECT (jsonb_populate_record(p, '{"presentation_id": "p.raw"}')).*
			FROM brant_stl.presentation p WHERE p.presentation_id = 'p.1'`}, "presentation_standing"},
		"a presentation of another company": {[]string{`INSERT INTO brant_stl.presentation SELECT (jsonb_populate_record(p, '{"presentation_id": "p.raw", "company_id": "company.B"}')).*
			FROM brant_stl.presentation p WHERE p.presentation_id = 'p.1'`}, "row-level security"},
		"a document changed":        {[]string{`UPDATE brant_stl.presentation_document SET originals = 9`}, "permission denied"},
		"the bank's answer changed": {[]string{`UPDATE brant_stl.presentation_response SET outcome = 'complying'`}, "permission denied"},
	} {
		if err := w.exec(c.statements...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", what, err, c.want)
		}
	}
	if _, err := w.d.paymentGuard(stlapi.PaymentQuery{OrderID: "order.1", OrderRevision: 1, Scope: "elsewhere", ShipmentID: "shipment.1", At: time.Now()}); err == nil {
		t.Error("PaymentConditionGuard v2 answers a scope it does not have")
	}
}

// found returns the first finding of letter of credit id, which a person makes when the comparison made none.
func (w *letterWorld) found(id string) int {
	w.t.Helper()
	w.must2(w.review(w.doc2, id, w.letter(id).Version, stlapi.LetterFindingInput{Severity: stlapi.SeverityNote, Text: "合成"}))
	return w.letter(id).Findings[0].Finding
}

// The worklists over HTTP, as list_proof_integration_test.go proves a list, and each entry is what the read by ID shows of it. own
// and mate, of one team, wrote some of what is listed; mate opened the accounts of order.4 and order.5, so the team sees besides
// what others wrote of these — but not a letter of credit that covers order.2 too.
func TestLettersOfCreditAndPresentationsAreListed(t *testing.T) {
	w := newLetterWorld(t)
	clerk := func(id string) *letterWorld {
		as := *w
		as.doc = w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id),
			Permissions: append(templatePermissions(t, "documentation"), "order_account.open"), DataScope: authorization.DataScopeCompany, Team: "east"})
		return &as
	}
	own, mate := clerk("own"), clerk("mate")
	ofMate := func(id, instrument string) stl.Order {
		o := w.promised(w.ordered(id, 1, "customer.2", w.usd, stl.OrderStage{StageID: "P2", Trigger: "after_shipment", Percent: "100", AmountMinor: "67200",
			ReleaseControl: "documents", Instrument: instrument}))
		w.must2(w.stl.OpenOrderAccount(mate.doc, w.openCmd(o)))
		return o
	}
	first, second := w.paidBy(stlapi.InstrumentLetterOfCredit, "order.1", "0", "67200"), w.paidBy(stlapi.InstrumentLetterOfCredit, "order.2", "0", "67200")
	third := w.paidBy(stlapi.InstrumentDocumentsAgainstAcceptance, "order.3", "0", "67200")
	ofMate("order.4", stlapi.InstrumentLetterOfCredit)
	fifth := ofMate("order.5", stlapi.InstrumentDocumentsAgainstPayment)

	own.accepted("lc.a", letterTerms("AB-100/26"))
	w.accepted("lc.b", letterTerms("ab-200/26", covering("order.2", "67200"), func(c *stlapi.LetterTerms) { c.LatestShipmentOn, c.ExpiresOn = day(12), day(33) }))
	mate.accepted("lc.c", letterTerms("CD-300/26", covering("order.2", "100"), func(c *stlapi.LetterTerms) { c.LatestShipmentOn = "" }))
	w.must2(w.record(w.doc, "lc.d", 0, letterTerms("EF-400/26", covering("order.4", "67200"), func(c *stlapi.LetterTerms) { c.ApplicantID = "customer.2" })))
	w.must2(w.stl.RequestLetterAmendment(w.doc, stlapi.RequestLetterAmendment{IdempotencyKey: w.key(), LetterOfCreditID: "lc.d",
		Findings: []int{w.found("lc.d")}, ExpectedVersion: 2, Text: "PLEASE AMEND"}))
	w.must2(w.record(w.doc, "lc.e", 0, letterTerms("EF-500/26", func(c *stlapi.LetterTerms) {
		c.Orders = []stlapi.LetterOrder{{OrderID: "order.4", AmountMinor: "100"}, {OrderID: "order.2", AmountMinor: "100"}}
	})))
	w.must2(w.stl.CloseLetterOfCredit(w.manager, stlapi.CloseLetterOfCredit{IdempotencyKey: w.key(), LetterOfCreditID: "lc.c", ExpectedVersion: 3, Outcome: "cancelled",
		Reason: "合成", EvidenceIDs: []string{w.swift}}))
	w.issued(first, "shipment.1", "67200", day(-1))
	w.issued(second, "shipment.2", "67200", day(-9)) // to be presented by day 12
	w.issued(third, "shipment.3", "67200", day(-1))
	w.issued(fifth, "shipment.5", "67200", day(-1))
	w.must2(own.prepare("p.1", underLetter("lc.a"), "shipment.1", "67200"))
	w.must2(w.prepare("p.2", underLetter("lc.b"), "shipment.2", "67200", func(c *stlapi.PreparePresentation) { c.Discrepancies = []string{"签字不清"} }))
	w.must2(mate.prepare("p.3", collection(stlapi.InstrumentDocumentsAgainstAcceptance, 60), "shipment.3", "67200"))
	w.must2(w.prepare("p.5", collection(stlapi.InstrumentDocumentsAgainstPayment, 0), "shipment.5", "67200", func(c *stlapi.PreparePresentation) {
		c.Discrepancies = []string{"签字不清"}
	}))
	w.must2(w.stl.CancelPresentation(w.doc, stlapi.CancelPresentation{IdempotencyKey: w.key(), PresentationID: "p.5", ExpectedVersion: 1, Reason: "重新制单"}))
	w.must2(w.amendment(w.doc, "lc.b", 3, 1, letterTerms("ab-200/26", covering("order.2", "70000"))))
	w.must2(w.present("p.3", 1, day(0)))
	w.must2(w.undertake("p.3", 2, stlapi.PresentationAccepted, day(59)))
	w.must2(w.present("p.1", 1, day(0)))

	const letters, presentations = apiRoot + "/stl/letters_of_credit", apiRoot + "/stl/presentations"
	l := newListProof(t, w.world, "east", "own", "mate", stlapi.PermissionRead, stlapi.PermissionAudit)
	l.prove(t, provedList{route: letters, rows: "letters_of_credit", id: by("letter_of_credit_id"), at: "updated_at", command: "stl/letter_of_credit.list",
		get: under(letters, "letter_of_credit_id"), filters: map[string]func(row) bool{
			"status=accepted":                   is("status", stlapi.LetterAccepted),
			"customer_id=customer.2":            is("applicant_id", "customer.2"),
			"order_id=order.2":                  func(r row) bool { return slices.Contains(r["order_ids"].([]any), any("order.2")) },
			"expires_before=" + day(41):         before("expires_on", day(41)),
			"latest_shipment_before=" + day(20): is("letter_of_credit_id", "lc.b"),
			"latest_shipment_before=" + day(41) + "&expires_before=" + day(41): is("letter_of_credit_id", "lc.b"),
			// lc.c states no latest shipment date: its goods leave by its expiry.
			"latest_shipment_before=" + day(42) + "&q=CD-": is("letter_of_credit_id", "lc.c"),
			"amendment=requested":                          is("letter_of_credit_id", "lc.d"),
			"amendment=received":                           is("letter_of_credit_id", "lc.b"),
			// lc.b's amendment came and lc.e was never reviewed; of lc.d we asked the customer for an amendment.
			"waiting=true":          func(r row) bool { return slices.Contains([]any{"lc.b", "lc.e"}, r["letter_of_credit_id"]) },
			"q=Ab-":                 func(r row) bool { return strings.HasPrefix(strings.ToLower(r["number"].(string)), "ab-") },
			"q=LC.&status=received": is("status", stlapi.LetterReceived),
		}})
	l.prove(t, provedList{route: presentations, rows: "presentations", id: by("presentation_id"), at: "updated_at", command: "stl/presentation.list",
		get: under(presentations, "presentation_id"), filters: map[string]func(row) bool{
			"status=presented":              is("status", stlapi.PresentationPresented),
			"order_id=order.5":              is("order_id", "order.5"),
			"shipment_id=shipment.2":        is("shipment_id", "shipment.2"),
			"letter_of_credit_id=lc.a":      is("letter_of_credit_id", "lc.a"),
			"last_day_before=" + day(60):    is("presentation_id", "p.2"), // p.1 is presented, a collection has no last day
			"discrepancy=open":              is("presentation_id", "p.2"), // p.5 is cancelled
			"q=exp-P":                       func(r row) bool { return r["bank_reference"] != nil },
			"q=P.&letter_of_credit_id=lc.b": is("letter_of_credit_id", "lc.b"),
		}})
	if _, page := l.reader.do(http.MethodGet, presentations+"?last_day_before="+day(12), nil); page["presentations"] != nil {
		t.Errorf("to be presented before day 12, its last day: %v", page)
	}

	for who, sees := range map[string]map[string][]string{"own": {letters: {"lc.a"}, presentations: {"p.1"}},
		"team": {letters: {"lc.a", "lc.c", "lc.d"}, presentations: {"p.1", "p.3", "p.5"}}} {
		for route, want := range sees {
			rows, id := "letters_of_credit", "letter_of_credit_id"
			if route == presentations {
				rows, id = "presentations", "presentation_id"
			}
			var got []string
			for _, r := range every(l.others[who], route+"?", rows) {
				got = append(got, r[id].(string))
				_, one := l.others[who].do(http.MethodGet, route+"/"+r[id].(string), nil)
				for member, listed := range r {
					if !reflect.DeepEqual(listed, one[member]) {
						t.Errorf("%s: listed %s %v, read by ID %v", r[id], member, listed, one[member])
					}
				}
			}
			if slices.Sort(got); !slices.Equal(got, want) {
				t.Errorf("%s is listed %v, want %v", who, got, want)
			}
		}
	}
}
