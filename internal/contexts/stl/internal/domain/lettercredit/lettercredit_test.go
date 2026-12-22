package lettercredit

import (
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

var usd = kernel.MustCurrency("USD", 2)

func money(t *testing.T, minor int64) kernel.Money {
	t.Helper()
	m, err := kernel.NewMoney(usd, minor)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func by(id, reason string) Act {
	return Act{By: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id}, Epoch: 1, At: time.Date(2027, 1, 31, 9, 59, 0, 0, time.UTC), Reason: reason}
}

func code(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code
	}
	return ""
}

// field returns the first field a refusal names and why.
func field(err error) (path, reason string) {
	if r, ok := kernel.AsRejection(err); ok && len(r.Fields) > 0 {
		return r.Fields[0].Path, r.Fields[0].Reason
	}
	return "", ""
}

// terms is a letter of credit for 672.00 of order.1 that fits it: shipped FOB Ningbo until 28 February, 21 days to present.
func terms() Terms {
	return Terms{Number: "LC-2027-001", Form: "irrevocable", IssuingBank: Bank{Name: "Issuing Bank", BIC: "DEUTDEHH"},
		AdvisingBank: Bank{Name: "Advising Bank", BIC: "BKCHCNBJ92A"}, ApplicantID: "customer.1", Currency: "USD", MinorUnits: 2, AmountMinor: "67200",
		AvailableBy: SightPayment, IssuedOn: "2027-01-04", LatestShipment: "2027-02-28", ExpiresOn: "2027-03-21", ExpiryPlace: "Ningbo",
		PresentationDays: SilentPresentationDays, PartialShipments: Allowed, Transhipment: Allowed, PortOfLoading: "CNNGB", PortOfDischarge: "DEHAM",
		Incoterm: "FOB", Goods: "120 PCS GARMENTS", Documents: []RequiredDocument{{Kind: "commercial_invoice", Originals: 3, Copies: 0, Wording: "SIGNED"}},
		Conditions: []string{}, Orders: []Cover{{OrderID: "order.1", AmountMinor: "67200"}}}
}

func order(t *testing.T) Order {
	return Order{ID: "order.1", Revision: 1, Hash: strings.Repeat("a", 64), Status: "active", CustomerID: "customer.1",
		Needed: money(t, 67200), Other: money(t, 0), Incoterm: "FOB", Place: "CNNGB", ShipBy: "2027-01-31", Shipments: 1}
}

func codes(list []Difference) string {
	var out []string
	for _, d := range list {
		s := d.Code
		if d.MustAmend {
			s += "!"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestCompareFindsEachKindOfDifference(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(l *Terms, o *Order)
		want string
	}{
		{"nothing", func(*Terms, *Order) {}, ""},
		{"the order has ended", func(_ *Terms, o *Order) { o.Status, o.Ended = "cancelled", true }, "order_ended!"},
		{"another applicant", func(l *Terms, _ *Order) { l.ApplicantID = "customer.2" }, "applicant!"},
		{"another currency", func(l *Terms, _ *Order) { l.Currency = "EUR" }, "currency!"},
		{"no stage by letter of credit", func(_ *Terms, o *Order) { o.Needed = money(t, 0) }, "no_stage!"},
		{"a cent short", func(l *Terms, _ *Order) { l.AmountMinor, l.Orders[0].AmountMinor = "67199", "67199" }, "amount_short!"},
		{"short within the plus tolerance", func(l *Terms, _ *Order) {
			l.AmountMinor, l.Orders[0].AmountMinor, l.TolerancePlus = "64000", "64000", 5
		}, "amount_short"},
		{"a cent beyond the plus tolerance", func(l *Terms, _ *Order) {
			l.AmountMinor, l.Orders[0].AmountMinor, l.TolerancePlus = "63999", "63999", 5
		}, "amount_short!"},
		{"another letter of credit gives the rest", func(l *Terms, o *Order) {
			l.AmountMinor, l.Orders[0].AmountMinor, o.Other = "60000", "60000", money(t, 7200)
		}, ""},
		{"more than the order needs", func(_ *Terms, o *Order) { o.Other = money(t, 1) }, "amount_over"},
		{"promised after the latest shipment date", func(_ *Terms, o *Order) { o.ShipBy = "2027-03-01" }, "latest_shipment!"},
		{"promised after the expiry", func(_ *Terms, o *Order) { o.ShipBy = "2027-03-22" }, "expiry! latest_shipment!"},
		{"no day promised", func(_ *Terms, o *Order) { o.ShipBy, o.Promise = "", "lead_time 45 working days" }, "delivery_date"},
		{"expiry before the latest shipment", func(l *Terms, _ *Order) { l.ExpiresOn = "2027-02-27" }, "expiry!"},
		{"no day left to present", func(l *Terms, _ *Order) { l.ExpiresOn = "2027-02-28" }, "presentation_days!"},
		{"fewer days than the period", func(l *Terms, _ *Order) { l.ExpiresOn = "2027-03-20" }, "presentation_days"},
		{"no latest shipment date: from the promised day", func(l *Terms, _ *Order) { l.LatestShipment, l.ExpiresOn = "", "2027-02-20" }, "presentation_days"},
		{"another Incoterm", func(l *Terms, _ *Order) { l.Incoterm = "CIF" }, "incoterm!"},
		{"no Incoterm stated", func(l *Terms, _ *Order) { l.Incoterm = "" }, ""},
		{"another port of loading", func(l *Terms, _ *Order) { l.PortOfLoading = "CNSHA" }, "port_of_loading!"},
		{"a port in words", func(l *Terms, _ *Order) { l.PortOfLoading = "ANY CHINESE PORT" }, "port_of_loading"},
		{"another port of discharge", func(l *Terms, o *Order) { l.Incoterm, o.Incoterm, o.Place = "CFR", "CFR", "NLRTM" }, "port_of_discharge!"},
		{"insurance under FOB", func(l *Terms, _ *Order) {
			l.Documents = append(l.Documents, RequiredDocument{Kind: DocumentInsurancePolicy, Originals: 2})
		}, "insurance_document!"},
		{"insurance under CIF", func(l *Terms, o *Order) {
			l.Documents = append(l.Documents, RequiredDocument{Kind: DocumentInsurancePolicy, Originals: 2})
			l.Incoterm, o.Incoterm, o.Place = "CIF", "CIF", "DEHAM"
		}, ""},
		{"a split order", func(l *Terms, o *Order) { l.PartialShipments, o.Shipments = Prohibited, 2 }, "partial_shipments!"},
		{"one shipment", func(l *Terms, _ *Order) { l.PartialShipments = Prohibited }, ""},
		{"two orders without partial shipments", func(l *Terms, _ *Order) {
			l.PartialShipments, l.AmountMinor = Prohibited, "67300"
			l.Orders = append(l.Orders, Cover{OrderID: "order.2", AmountMinor: "100"})
		}, "partial_shipments!"},
	} {
		l, o := terms(), order(t)
		tc.edit(&l, &o)
		if got := codes(Compare(l, []Order{o})); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTermsThatContradictThemselvesAreRefused(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		edit       func(l *Terms)
	}{
		{"the orders are covered for more", "/args/terms/orders", func(l *Terms) { l.Orders = append(l.Orders, Cover{OrderID: "order.2", AmountMinor: "1"}) }},
		{"nothing", "/args/terms/amount_minor", func(l *Terms) { l.AmountMinor = "0" }},
		{"expired when issued", "/args/terms/expires_on", func(l *Terms) { l.ExpiresOn = "2027-01-03" }},
		{"a usance without a tenor", "/args/terms/tenor_days", func(l *Terms) { l.AvailableBy = DeferredPayment }},
		{"days that count from nothing", "/args/terms/tenor_days", func(l *Terms) { l.AvailableBy, l.TenorDays = Negotiation, 60 }},
		{"a tenor at sight", "/args/terms/tenor_days", func(l *Terms) { l.TenorDays, l.TenorFrom = 60, "sight" }},
		{"received before it was issued", "/args/received_on", func(l *Terms) { l.IssuedOn = "2027-01-06" }},
	} {
		l := terms()
		tc.edit(&l)
		_, err := Record("lc.1", l, "2027-01-05", []string{"advice"}, by("doc.1", ""), "docs")
		if path, _ := field(err); code(err) != kernel.CodeInvalidKnownValue || path != tc.path {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	usance := terms()
	usance.AvailableBy, usance.TenorDays, usance.TenorFrom = Negotiation, 60, "shipment_date"
	if err := usance.check(); err != nil {
		t.Errorf("a negotiation of usance drafts: %v", err)
	}
	plus := terms()
	plus.AmountMinor, plus.TolerancePlus = "333", 5
	if got := plus.Most().MinorString(); got != "349" { // 349.65
		t.Errorf("most to be drawn %s", got)
	}
}

// must fails the test on an error.
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// STL-INV-020: accepted by another person, after a review that still holds, with every finding amended or waived.
func TestAcceptanceNeedsAReviewAnotherPersonAndNothingLeftToAmend(t *testing.T) {
	short := terms()
	short.AmountMinor, short.Orders[0].AmountMinor = "67100", "67100"
	l, err := Record("lc.1", short, "2027-01-05", []string{"advice"}, by("doc.1", ""), "docs")
	must(t, err)
	orders := []Order{order(t)}

	if err = l.Accept(orders, nil, by("credit.1", "")); code(err) != kernel.CodeInvalidState {
		t.Fatalf("accepted without a review: %v", err)
	}
	must(t, l.Review(orders, []Added{{OrderID: "order.1", MustAmend: true, Text: "The consignee is misspelt"}, {Text: "The bank is slow"}}, nil, by("doc.1", "")))
	if got := numbers(l.Open()); got != "1, 2" || l.Findings[0].Code != FindingAmountShort || l.Findings[1].Source != SourcePerson {
		t.Fatalf("findings %+v", l.Findings)
	}
	if err = l.Accept(orders, nil, by("doc.1", "")); code(err) != CodeIndependentReviewRequired {
		t.Fatalf("accepted by its recorder: %v", err)
	}
	err = l.Accept(orders, []Settled{{1, "we ship less"}}, by("credit.1", ""))
	if _, reason := field(err); code(err) != CodeFindingsOpen || !strings.HasSuffix(reason, ": 2") {
		t.Fatalf("a finding left open: %v %q", err, reason)
	}
	moved := order(t)
	moved.Needed = money(t, 67300)
	if err = l.Accept([]Order{moved}, nil, by("credit.1", "")); code(err) != CodeReferenceStale {
		t.Fatalf("the order moved on after the review: %v", err)
	}

	// Letter lc.1 of this test was changed by the refused acceptance in memory only: the command rolls back. Start over.
	l, err = Record("lc.1", short, "2027-01-05", []string{"advice"}, by("doc.1", ""), "docs")
	must(t, err)
	must(t, l.Review(orders, nil, nil, by("doc.1", "")))
	must(t, l.Accept(orders, []Settled{{1, "we ship less"}}, by("credit.1", "")))
	if l.Status != StatusAccepted || l.InForce().No != 1 || l.Waiting() != nil || l.Findings[0].Status != FindingWaived ||
		l.Findings[0].Settled.Reason != "we ship less" || l.Version != 3 {
		t.Fatalf("accepted %+v", l)
	}
	if err = l.Replace(terms(), "2027-01-06", nil, by("doc.1", "")); code(err) != kernel.CodeInvalidState {
		t.Fatalf("recorded again after the acceptance: %v", err)
	}

	// The waiver holds for the revision it was accepted with: a later review does not find the difference again, until an
	// amendment leaves it as it is.
	must(t, l.Review(orders, nil, nil, by("doc.1", "")))
	if len(l.Findings) != 1 || l.Findings[0].Status != FindingWaived {
		t.Fatalf("a waived difference is found again: %+v", l.Findings)
	}
	must(t, l.RecordAmendment(1, short, "2027-01-08", nil, by("doc.1", "")))
	must(t, l.Review(orders, nil, nil, by("doc.1", "")))
	if got := numbers(l.Open()); got != "2" {
		t.Fatalf("the amendment leaves the difference: open %q", got)
	}
}

func TestAnotherCurrencyIsNeitherWaivedNorAmended(t *testing.T) {
	euro := terms()
	euro.Currency = "EUR"
	l, err := Record("lc.1", euro, "2027-01-05", []string{"advice"}, by("doc.1", ""), "docs")
	must(t, err)
	orders := []Order{order(t)}
	must(t, l.Review(orders, nil, nil, by("doc.1", "")))
	if err = l.Accept(orders, []Settled{{1, "fine"}}, by("credit.1", "")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("waived: %v", err)
	}
	for path, edit := range map[string]func(l *Terms){"/args/terms/currency": func(l *Terms) { l.Currency = "USD" },
		"/args/terms/number": func(l *Terms) { l.Number = "LC-2027-002" }, "/args/terms/issuing_bank/bic": func(l *Terms) { l.IssuingBank.BIC = "DEUTDEFF" }} {
		amended := euro
		edit(&amended)
		err = l.RecordAmendment(1, amended, "2027-01-08", nil, by("doc.1", ""))
		if at, _ := field(err); code(err) != kernel.CodeInvalidKnownValue || at != path {
			t.Errorf("an amendment of %s: %v", path, err)
		}
	}
}

// UCP 600 article 10 c: the terms before an amendment stay in force until we accept it, whole.
func TestAnAmendmentCountsOnlyOnceAccepted(t *testing.T) {
	short := terms()
	short.LatestShipment = "2027-01-20"
	l, err := Record("lc.1", short, "2027-01-05", []string{"advice"}, by("doc.1", ""), "docs")
	must(t, err)
	orders := []Order{order(t)}
	must(t, l.Review(orders, nil, nil, by("doc.1", "")))
	must(t, l.RequestAmendment([]int{1}, "Please extend the latest shipment date to 28 February 2027.", by("doc.1", "")))
	if l.Amendment() != AmendmentRequested {
		t.Fatalf("amendment %q", l.Amendment())
	}
	if err = l.RequestAmendment([]int{2}, "?", by("doc.1", "")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("an amendment for a finding there is not: %v", err)
	}

	must(t, l.RecordAmendment(1, terms(), "2027-01-08", []string{"mt707"}, by("doc.1", "")))
	if l.Amendment() != AmendmentReceived || l.Requests[0].Answered != 2 || l.Current().No != 2 || l.InForce() != nil {
		t.Fatalf("amendment 1 %+v", l)
	}
	must(t, l.Review(orders, nil, nil, by("doc.1", "")))
	if f := l.Findings[0]; f.Status != FindingCleared || len(l.Open()) != 0 {
		t.Fatalf("the amendment settles the finding: %+v", f)
	}

	// Rejected: the terms as issued wait again, to be reviewed again.
	rejected := *l
	rejected.Revisions, rejected.Findings, rejected.Reviews = slices.Clone(l.Revisions), slices.Clone(l.Findings), slices.Clone(l.Reviews)
	must(t, rejected.RejectAmendment(by("credit.1", "the bank asks a fee")))
	if rejected.Current().No != 1 || rejected.Revisions[1].Status != RevisionRejected {
		t.Fatalf("rejected %+v", rejected.Revisions)
	}
	if err = rejected.Accept(orders, nil, by("credit.1", "")); code(err) != kernel.CodeInvalidState {
		t.Fatalf("the terms before it accepted on the review of the rejected ones: %v", err)
	}
	must(t, rejected.Review(orders, nil, nil, by("doc.1", "")))
	if got := numbers(rejected.Open()); got != "2" {
		t.Fatalf("found again %q", got)
	}
	if err = rejected.RecordAmendment(1, terms(), "2027-01-09", nil, by("doc.1", "")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("amendment 1 recorded after its rejection: %v", err)
	}

	must(t, l.Accept(orders, nil, by("credit.1", "")))
	if l.InForce().No != 2 || l.Revisions[0].Status != RevisionSuperseded {
		t.Fatalf("accepted %+v", l.Revisions)
	}

	// A second amendment waits: the first stays in force; recorded again it replaces what was recorded of it; the third
	// stands on the second.
	more := terms()
	more.ExpiresOn = "2027-03-31"
	must(t, l.RecordAmendment(2, more, "2027-01-10", nil, by("doc.1", "")))
	must(t, l.RecordAmendment(2, more, "2027-01-11", nil, by("doc.1", "")))
	must(t, l.RecordAmendment(3, more, "2027-01-12", nil, by("doc.1", "")))
	var states []string
	for _, r := range l.Revisions {
		states = append(states, r.Status)
	}
	if got := strings.Join(states, " "); got != "superseded accepted superseded received received" || l.InForce().No != 2 || l.Current().No != 5 {
		t.Fatalf("revisions %s", got)
	}
	must(t, l.RejectAmendment(by("credit.1", "not agreed")))
	if l.Current().No != 4 || l.InForce().No != 2 {
		t.Fatalf("amendment 3 rejected: %+v", l.Revisions)
	}
}

func TestAPersonsFindingStaysUntilAPersonClearsIt(t *testing.T) {
	l, err := Record("lc.1", terms(), "2027-01-05", []string{"advice"}, by("doc.1", ""), "docs")
	must(t, err)
	orders := []Order{order(t)}
	must(t, l.Review(orders, []Added{{MustAmend: true, Text: "The goods are misdescribed"}}, nil, by("doc.1", "")))
	must(t, l.RecordAmendment(1, terms(), "2027-01-08", nil, by("doc.1", "")))
	must(t, l.Review(orders, nil, nil, by("doc.1", "")))
	if got := numbers(l.Open()); got != "1" {
		t.Fatalf("open %q", got)
	}
	must(t, l.Review(orders, nil, []Settled{{1, "amendment 1 corrects it"}}, by("doc.1", "")))
	if len(l.Open()) != 0 || l.Findings[0].Settled.Reason != "amendment 1 corrects it" {
		t.Fatalf("cleared %+v", l.Findings)
	}
	if err = l.Review(orders, nil, []Settled{{1, "again"}}, by("doc.1", "")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("cleared twice: %v", err)
	}
	if err = l.Review(orders, []Added{{OrderID: "order.9", Text: "?"}}, nil, by("doc.1", "")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("a finding on another order: %v", err)
	}
}

func TestClosingStatesWhatWasNotDrawn(t *testing.T) {
	accepted := func() *Letter {
		l, err := Record("lc.1", terms(), "2027-01-05", []string{"advice"}, by("doc.1", ""), "docs")
		must(t, err)
		must(t, l.Review([]Order{order(t)}, nil, nil, by("doc.1", "")))
		must(t, l.Accept([]Order{order(t)}, nil, by("credit.1", "")))
		return l
	}
	for _, tc := range []struct {
		outcome, today string
		drawn          int64
		evidence       []string
		code, unused   string
	}{
		{OutcomeUsedUp, "2027-02-01", 0, nil, kernel.CodeInvalidKnownValue, ""},
		{OutcomeUsedUp, "2027-02-01", 67000, nil, "", "200"},
		{OutcomeUsedUp, "2027-02-01", 67300, nil, "", "0"},
		{OutcomeExpired, "2027-03-21", 0, nil, kernel.CodeInvalidKnownValue, ""},
		{OutcomeExpired, "2027-03-22", 0, nil, "", "67200"},
		{OutcomeCancelled, "2027-02-01", 0, nil, kernel.CodeInvalidKnownValue, ""},
		{OutcomeCancelled, "2027-02-01", 0, []string{"agreement"}, "", "67200"},
	} {
		l := accepted()
		err := l.Close(tc.outcome, money(t, tc.drawn), tc.today, tc.evidence, by("credit.1", "done"))
		if code(err) != tc.code || (tc.code == "" && (l.Status != StatusClosed || l.Closing.Unused.MinorString() != tc.unused)) {
			t.Errorf("%s on %s with %d drawn: %v, %+v", tc.outcome, tc.today, tc.drawn, err, l.Closing)
		}
		if tc.code == "" {
			for name, again := range map[string]error{"close": l.Close(tc.outcome, money(t, 0), tc.today, nil, by("credit.1", "")),
				"review": l.Review(nil, nil, nil, by("doc.1", "")), "accept": l.Accept(nil, nil, by("credit.1", "")),
				"amend": l.RecordAmendment(1, terms(), tc.today, nil, by("doc.1", "")), "request": l.RequestAmendment(nil, "?", by("doc.1", "")),
				"reject": l.RejectAmendment(by("credit.1", "")), "record": l.Replace(terms(), tc.today, nil, by("doc.1", ""))} {
				if code(again) != kernel.CodeInvalidState {
					t.Errorf("%s after closing: %v", name, again)
				}
			}
		}
	}
}

// A calendar day begins at UTC+14 first: at 09:59 UTC the next day has begun nowhere, a minute later it has.
func TestNothingIsRecordedOfADayToCome(t *testing.T) {
	act := by("doc.1", "")
	if _, err := Record("lc.1", terms(), "2027-02-01", []string{"advice"}, act, "docs"); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("received tomorrow: %v", err)
	}
	act.At = act.At.Add(time.Minute)
	_, err := Record("lc.1", terms(), "2027-02-01", []string{"advice"}, act, "docs")
	must(t, err)
}

func TestOnlyPeopleDecide(t *testing.T) {
	ai := Act{By: kernel.ActorRef{Kind: kernel.ActorAI, ID: "ai.1"}, Epoch: 1}
	if _, err := Record("lc.1", terms(), "2027-01-05", nil, ai, ""); code(err) != kernel.CodePermissionDenied {
		t.Errorf("record: %v", err)
	}
	l, err := Record("lc.1", terms(), "2027-01-05", nil, by("doc.1", ""), "")
	must(t, err)
	for name, err := range map[string]error{"review": l.Review(nil, nil, nil, ai), "accept": l.Accept(nil, nil, ai), "reject": l.RejectAmendment(ai),
		"request": l.RequestAmendment(nil, "", ai), "close": l.Close(OutcomeExpired, money(t, 0), "2028-01-01", nil, ai)} {
		if code(err) != kernel.CodePermissionDenied {
			t.Errorf("%s: %v", name, err)
		}
	}
}
