package order

import (
	"bytes"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/calc"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var broughtInOn = time.Date(2027, 1, 4, 2, 0, 0, 0, time.UTC)

// openingOrder is order.old recorded by the clerk with review.old: 60 of 100 PCS at 10.00 USD still open of the old
// system's order 2025-EXP-88, all paid after shipment.
func openingOrder(t *testing.T) *Order {
	t.Helper()
	ref := func(kind, id string) quote.Ref { return quote.Ref{Kind: kind, ID: id, Revision: 1} }
	usd, pcs, tax := ref(quote.KindCurrency, "USD"), ref(quote.KindUnit, "PCS"), ref(quote.KindTaxApplication, "sales.sku.1")
	goods := quote.SkuRef{SkuID: "sku.1", SpecRevision: 1}
	place := quote.BusinessRef{Kind: "location", ID: "DEHAM", Revision: 1}
	r, problems := orderrev.Open(orderrev.OpeningOrder{Scope: orderrev.Scope{Tenant: string(scope.Tenant), Company: string(scope.Company)},
		OrderID: "order.old", Number: "2025-EXP-88", ContractDate: "2026-09-01", Cutoff: broughtInOn.Add(-48 * time.Hour),
		Evidence: []quote.Evidence{{SourceID: "contract", Locator: "p. 1"}}, Issuer: ref(quote.KindCompanyProfile, "company.A"),
		Parties: quote.PartySnapshots{Issuer: quote.IssuerSnapshot{CompanyID: "company.A", LegalName: "SYNTHETIC"},
			Customer: quote.CustomerSnapshot{PartyID: "customer.1", PartyRevision: 2, Addresses: []quote.AddressSnapshot{{AddressID: "hq", Role: "buyer", Address: "A"}}}},
		Customer: customer, Contact: contact, Currency: usd,
		Terms: orderrev.Terms{TradeTerms: ref(quote.KindTradeTerms, "FCA"), NamedPlace: place, PaymentTerms: ref(quote.KindPaymentTerms, "net30"),
			Delivery: quote.Delivery{Kind: "fixed", Date: "2027-02-28", Milestone: "handover", Place: place, TimeZone: "Asia/Shanghai"}},
		Lines: []orderrev.OpenLine{{ContractQuantity: "100", ShippedQuantity: "40", ProposedLine: orderrev.ProposedLine{LineID: "L1", Sku: goods, Unit: pcs,
			UnitPrice: "10.00", PriceBasisQuantity: "1", DiscountRatio: "0", TaxApplication: tax}}}},
		orderrev.OpeningFacts{At: broughtInOn, Facts: orderrev.Facts{Currency: kernel.MustCurrency("USD", 2), Units: map[string]calc.Unit{"PCS": {Code: "PCS"}},
			Measures: map[orderrev.Measure]orderrev.Measurement{{Sku: goods, Unit: "PCS"}: {CostUnit: "PCS"}},
			Taxes: map[quote.Ref]*calc.TaxApplication{tax: {Ref: quote.CalcRef(tax), Side: calc.SideSales, SubjectKind: calc.SubjectSku, SubjectID: "sku.1",
				Profile: calc.TaxProfile{Ref: quote.CalcRef(ref(quote.KindTaxProfile, "zero")), PriceBasis: calc.TaxExclusive, Recovery: calc.Nonrecoverable}}},
			Stages: []orderrev.Stage{{StageID: "P1", Percent: "100", Trigger: "after_shipment", Days: 30}}}}, "/args")
	if len(problems) > 0 {
		t.Fatalf("Open: %v", problems)
	}
	o, err := RecordOpening(r, "", "review.old", clerk, 3, broughtInOn)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func openingDecision(o *Order, approve bool, acknowledged ...Risk) Decision {
	d := Decision{ReviewID: "review.old", OrderHash: o.OrderHash, Approve: approve, Acknowledged: acknowledged}
	if !approve {
		d.Reason = "已在旧系统取消"
	}
	return d
}

func upstreamOf(risks ...Risk) func() (Activation, error) {
	return func() (Activation, error) { return Activation{IdempotencyKey: "k1", Risks: risks}, nil }
}

// TRD-INV-027: an opening order is recorded as a draft with its review open, names the old system's order and no
// quote, and verifies against its own snapshot only.
func TestAnOpeningOrderNamesTheOldOrderAndNoQuote(t *testing.T) {
	o := openingOrder(t)
	if o.Status != Draft || o.RowVersion != 1 || o.OrderRevision != 1 || len(o.Reviews) != 1 || o.Reviews[0].Status != ReviewOpen ||
		o.RootID() != "opening/order.old" || !IsOpeningRoot(o.RootID()) || kernel.ValidIdentifier(o.RootID()) || o.Source != (Source{}) ||
		o.Old.Number != "2025-EXP-88" || o.Old.CustomerID != "customer.1" || o.Old.ContractDate != "2026-09-01" {
		t.Fatalf("%+v %+v", o, o.Old)
	}
	if err := o.ConvertsQuote(); code(err) != "INVALID_STATE /args/order_id" {
		t.Fatalf("a command of an order with a quote: %v", err)
	}
	s, err := o.Verify(scope, "/args/order_id")
	if err != nil || s.Opening == nil || s.Commercial.Data.Customer != customer {
		t.Fatalf("Verify %+v, %v", s, err)
	}
	for what, change := range map[string]func(o *Order){
		"another old number": func(o *Order) { o.Old.Number = "2025-EXP-89" },
		"another cutoff":     func(o *Order) { o.Old.CutoffAt = o.Old.CutoffAt.Add(time.Second) },
		"another order":      func(o *Order) { o.ID = "order.other" },
		"a changed snapshot": func(o *Order) { o.Snapshot = bytes.Replace(o.Snapshot, []byte(`"100"`), []byte(`"101"`), 1) },
	} {
		x := openingOrder(t)
		change(x)
		if _, err := x.Verify(scope, "/args/order_id"); err == nil {
			t.Errorf("%s verifies", what)
		}
	}
	if _, err := openingOrder(t).Verify(kernel.Scope{Tenant: scope.Tenant, Company: "company.B"}, "/args/order_id"); err == nil {
		t.Error("another company's order verifies")
	}
}

// TRD-INV-027: another person than the recorder decides. Approved, the order is active at once on what upstream
// said, each risk acknowledged; rejected, it is cancelled for the reason. Decided, it is not decided again.
func TestAnOpeningOrderIsDecidedByAnotherPerson(t *testing.T) {
	at := broughtInOn.Add(time.Hour)
	lapsed := Risk{Path: "/contact_ref", Code: "REFERENCE_STALE"}
	for what, c := range map[string]struct {
		d        func(o *Order) Decision
		by       kernel.ActorRef
		upstream []Risk
		want     string
	}{
		"the recorder":               {func(o *Order) Decision { return openingDecision(o, true) }, clerk, nil, "REVIEWER_NOT_INDEPENDENT /args/review_id"},
		"the recorder rejects":       {func(o *Order) Decision { return openingDecision(o, false) }, clerk, nil, "REVIEWER_NOT_INDEPENDENT /args/review_id"},
		"another hash":               {func(o *Order) Decision { d := openingDecision(o, true); d.OrderHash = "0"; return d }, reviewer, nil, "ORDER_REVIEW_MISMATCH /args/order_hash"},
		"a risk not acknowledged":    {func(o *Order) Decision { return openingDecision(o, true) }, reviewer, []Risk{lapsed}, "ORDER_RISK_UNACKNOWLEDGED /args/risk_acknowledgements"},
		"a risk that nobody found":   {func(o *Order) Decision { return openingDecision(o, true, lapsed) }, reviewer, nil, "REFERENCE_INVALID /args/risk_acknowledgements/0"},
		"a review that is not there": {func(o *Order) Decision { d := openingDecision(o, true); d.ReviewID = "review.x"; return d }, reviewer, nil, "NOT_FOUND /args/review_id"},
	} {
		o := openingOrder(t)
		if _, _, err := o.DecideOpening(c.d(o), c.by, 4, upstreamOf(c.upstream...), at); code(err) != c.want {
			t.Errorf("%s: %s, want %s", what, code(err), c.want)
		}
		if o.Status != Draft {
			t.Errorf("%s left the order %s", what, o.Status)
		}
	}

	o := openingOrder(t)
	r, c, err := o.DecideOpening(openingDecision(o, true, lapsed), reviewer, 4, upstreamOf(lapsed), at)
	if err != nil || r.Status != ReviewApproved || c == nil || c.RowVersion != 2 || o.Status != Active || o.RowVersion != 2 || o.ActivatedReview != "review.old" {
		t.Fatalf("approved %+v %+v %+v, %v", r, c, o, err)
	}
	if _, _, err = o.DecideOpening(openingDecision(o, true), reviewer, 4, upstreamOf(), at); code(err) != "ORDER_REVIEW_IMMUTABLE /args/review_id" {
		t.Fatalf("decided twice: %v", err)
	}
	x := openingOrder(t)
	r, c, err = x.DecideOpening(openingDecision(x, false), reviewer, 4, func() (Activation, error) {
		t.Fatal("a rejection asks upstream nothing")
		return Activation{}, nil
	}, at)
	if err != nil || r.Status != ReviewRejected || c != nil || x.Status != Cancelled || x.RowVersion != 2 || x.Closure == nil || x.Closure.Closed.Reason != "已在旧系统取消" {
		t.Fatalf("rejected %+v %+v, %v", r, x, err)
	}
	q, _ := prepared(t)
	if _, _, err = q.DecideOpening(openingDecision(q, true), reviewer, 4, upstreamOf(), at); code(err) != "INVALID_STATE /args/order_id" {
		t.Fatalf("an order of a quote: %v", err)
	}
}
