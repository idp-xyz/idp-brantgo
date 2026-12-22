package insurance

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var usd = kernel.MustCurrency("USD", 2)

func money(t *testing.T, s string) kernel.Money {
	t.Helper()
	m, err := kernel.ParseAmount(usd, s)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func day(s string) time.Time { return at(s + "T00:00:00Z") }

func by(id string, t time.Time) fundrecord.Act {
	return fundrecord.Act{By: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id}, Epoch: 1, At: t}
}

// refused is err's code and the member at fault.
func refused(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func year(from string) Period {
	return Period{ValidFrom: day(from), ValidUntil: day(from).AddDate(1, 0, 0)}
}

func policy(t *testing.T) *Policy {
	t.Helper()
	p := &Policy{ID: "policy.1", Number: "SCH-2026-001", InsurerName: "中国信保", Currency: usd}
	must(t, p.Record(PolicyTerms{Commercial: kernel.DecimalFromInt(90), Political: kernel.DecimalFromInt(95), MaximumLiability: money(t, "2000000"),
		DeclareWithin: 30, ReportWithin: 60}, year("2026-01-01"), []string{"policy"}, by("officer", at("2026-01-05T02:00:00Z"))))
	return p
}

func approve(t *testing.T, l *BuyerLimit, p *Policy, amount string, in Period, when string) {
	t.Helper()
	must(t, l.Record(p, nil, LimitTerms{Approved: money(t, amount), MaxTermDays: 60, PaymentModes: []string{ModeOpenAccount}, ApprovalNumber: "A-1"}, in,
		[]string{"approval"}, by("officer", at(when))))
}

func buyerLimit(t *testing.T, p *Policy) *BuyerLimit {
	t.Helper()
	l := &BuyerLimit{ID: "limit.1", PolicyID: p.ID, PartyID: "customer.1", Currency: usd, OwnerActor: "officer", OwnerTeam: "credit"}
	approve(t, l, p, "50000.00", year("2026-01-01"), "2026-01-05T03:00:00Z")
	return l
}

// STL-INV-024: the entry that applies at an instant is the latest whose instant has come. A renewal recorded early leaves
// the current terms alone until it starts, an end may be the insurer's from earlier on, and new terms put the limit back.
func TestWhichEntryApplies(t *testing.T) {
	p := policy(t)
	l := buyerLimit(t, p)
	states := func(want map[string]string) {
		t.Helper()
		for when, s := range want {
			if got := l.Entries.State(at(when)); got != s {
				t.Errorf("at %s: %s, want %s", when, got, s)
			}
		}
	}
	states(map[string]string{"2026-01-05T02:59:59Z": StateNotYetValid, "2026-01-05T03:00:00Z": StateInForce, "2026-12-31T23:59:59Z": StateInForce,
		"2027-01-01T00:00:00Z": StateExpired})

	approve(t, l, p, "80000.00", year("2027-01-01"), "2026-12-01T00:00:00Z")
	if e := l.Entries.At(at("2026-12-15T00:00:00Z")); e.Version != 1 || e.Terms.Approved.Amount() != "50000.00" {
		t.Fatalf("a renewal recorded early applies already: %+v", e)
	}
	if e := l.Entries.At(day("2027-01-01")); e.Version != 2 || e.State(day("2027-01-01")) != StateInForce {
		t.Fatalf("the renewal does not apply when it starts: %+v", e)
	}

	must(t, l.End(day("2027-02-01"), []string{"notice"}, by("manager", at("2027-02-10T00:00:00Z"))))
	states(map[string]string{"2027-01-31T23:59:59Z": StateInForce, "2027-02-01T00:00:00Z": StateEnded, "2028-06-01T00:00:00Z": StateEnded})
	if got := refused(l.End(day("2027-03-01"), []string{"notice"}, by("manager", at("2027-02-11T00:00:00Z")))); got != "INVALID_STATE /args/insured_limit_id" {
		t.Errorf("a second end: %s", got)
	}

	must(t, p.Record(*p.Entries[0].Terms, year("2027-01-01"), []string{"renewal"}, by("officer", at("2026-12-01T00:00:00Z"))))
	approve(t, l, p, "30000.00", year("2027-01-01"), "2027-02-20T00:00:00Z")
	states(map[string]string{"2027-02-19T00:00:00Z": StateEnded, "2027-02-20T00:00:00Z": StateInForce})
	if l.Entries.Version() != 4 {
		t.Fatalf("%d entries", l.Entries.Version())
	}
}

// An insurer that ends the terms that run ends the renewal recorded for the next year with them; it ends none on a day no
// terms are valid.
func TestAnEndReachesTheRenewal(t *testing.T) {
	p := policy(t)
	must(t, p.Record(*p.Entries[0].Terms, year("2027-02-01"), []string{"renewal"}, by("officer", at("2026-12-01T00:00:00Z"))))
	told := by("manager", at("2026-12-10T00:00:00Z"))
	if got := refused(p.End(day("2027-01-15"), []string{"notice"}, told)); got != "INVALID_KNOWN_VALUE /args/ended_from" {
		t.Errorf("between the terms: %s", got)
	}
	must(t, p.End(day("2026-12-08"), []string{"notice"}, told))
	for when, want := range map[string]string{"2026-12-07T23:59:59Z": StateInForce, "2026-12-08T00:00:00Z": StateEnded, "2027-06-01T00:00:00Z": StateEnded} {
		if got := p.Entries.State(at(when)); got != want {
			t.Errorf("at %s: %s, want %s", when, got, want)
		}
	}
}

// What is shown is what applies, or what an end ended, or what is to come.
func TestShownTerms(t *testing.T) {
	p := policy(t)
	must(t, p.Record(*p.Entries[0].Terms, year("2027-01-01"), []string{"renewal"}, by("officer", at("2026-12-01T00:00:00Z"))))
	must(t, p.End(day("2027-06-01"), []string{"notice"}, by("manager", at("2027-06-02T00:00:00Z"))))
	for when, want := range map[string]int64{"2026-01-01T00:00:00Z": 1, "2026-12-31T00:00:00Z": 1, "2027-01-01T00:00:00Z": 2, "2027-07-01T00:00:00Z": 2} {
		if got := p.Entries.Shown(at(when)).Version; got != want {
			t.Errorf("at %s: entry %d, want %d", when, got, want)
		}
	}
}

// Nothing is recorded into the past, before it is valid, after its own end or out of its bounds.
func TestTermsRefused(t *testing.T) {
	now := at("2026-03-01T00:00:00Z")
	for name, c := range map[string]struct {
		change func(*PolicyTerms, *Period)
		want   string
	}{
		"an instant before now":       {func(_ *PolicyTerms, in *Period) { in.From = now.Add(-time.Microsecond) }, "INVALID_KNOWN_VALUE /args/effective_from"},
		"before they are valid":       {func(_ *PolicyTerms, in *Period) { in.ValidFrom, in.From = day("2026-04-01"), day("2026-03-31") }, "INVALID_KNOWN_VALUE /args/effective_from"},
		"over already":                {func(_ *PolicyTerms, in *Period) { in.ValidUntil = now }, "INVALID_KNOWN_VALUE /args/valid_until"},
		"over before they apply":      {func(_ *PolicyTerms, in *Period) { in.From = in.ValidUntil }, "INVALID_KNOWN_VALUE /args/valid_until"},
		"commercial risk above 100 %": {func(p *PolicyTerms, _ *Period) { p.Commercial = kernel.MustDecimal("100.01") }, "INVALID_KNOWN_VALUE /args/commercial_percent"},
		"political risk below 0 %":    {func(p *PolicyTerms, _ *Period) { p.Political = kernel.MustDecimal("-1") }, "INVALID_KNOWN_VALUE /args/political_percent"},
		"no liability":                {func(p *PolicyTerms, _ *Period) { p.MaximumLiability = money(t, "0") }, "INVALID_KNOWN_VALUE /args/maximum_liability"},
	} {
		p := policy(t)
		terms, in := *p.Entries[0].Terms, year("2026-01-01")
		c.change(&terms, &in)
		if got := refused(p.Record(terms, in, []string{"policy"}, by("officer", now))); got != c.want || len(p.Entries) != 1 {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
	p := policy(t)
	for _, when := range []string{"2025-12-31", "2027-01-01"} {
		if got := refused(p.End(day(when), []string{"notice"}, by("manager", now))); got != "INVALID_KNOWN_VALUE /args/ended_from" {
			t.Errorf("an end on %s: %s", when, got)
		}
	}
}

// Who the insurer and the buyer are, the number and the currency never change; a limit is not recorded under a policy that
// is over, not for nothing, and not beside another of the same buyer, currency and payment mode.
func TestIdentityAndOneLimitForAMode(t *testing.T) {
	p := policy(t)
	other := *p
	other.Number = "SCH-2026-002"
	if got := refused(p.Same(&other)); got != "INVALID_STATE /args/policy_number" {
		t.Error(got)
	}
	other = *p
	other.InsurerName, other.InsurerPartyID = "", "insurer.1"
	if got := refused(p.Same(&other)); got != "INVALID_STATE /args/insurer" {
		t.Error(got)
	}
	other = *p
	other.Currency = kernel.MustCurrency("EUR", 2)
	if got := refused(p.Same(&other)); got != "INVALID_STATE /args/currency" {
		t.Error(got)
	}
	l := buyerLimit(t, p)
	for member, change := range map[string]func(*BuyerLimit){"policy_id": func(l *BuyerLimit) { l.PolicyID = "policy.2" },
		"party_id": func(l *BuyerLimit) { l.PartyID = "customer.2" }, "currency": func(l *BuyerLimit) { l.Currency = kernel.MustCurrency("EUR", 2) }} {
		o := *l
		change(&o)
		if got := refused(l.Same(&o)); got != "INVALID_STATE /args/"+member {
			t.Errorf("%s: %s", member, got)
		}
	}
	terms := *l.Entries[0].Terms
	act := by("officer", at("2026-03-01T00:00:00Z"))
	second := &BuyerLimit{ID: "limit.2", PolicyID: p.ID, PartyID: l.PartyID, Currency: usd}
	if got := refused(second.Record(p, []BuyerLimit{*l}, terms, year("2026-01-01"), nil, act)); got != "BUSINESS_KEY_CONFLICT /args/payment_modes" {
		t.Errorf("a second limit for the same mode: %s", got)
	}
	must(t, l.End(day("2026-02-01"), nil, act))
	if got := refused(second.Record(p, []BuyerLimit{*l}, terms, year("2026-01-01"), nil, act)); got != "BUSINESS_KEY_CONFLICT /args/payment_modes" {
		t.Errorf("beside an ended one, whose shipments still count there: %s", got)
	}
	terms.PaymentModes = []string{ModeLetterOfCredit}
	must(t, second.Record(p, []BuyerLimit{*l}, terms, year("2026-01-01"), nil, act))
	terms.Approved = money(t, "0")
	if got := refused(second.Record(p, nil, terms, year("2026-01-01"), nil, act)); got != "INVALID_KNOWN_VALUE /args/approved_amount" {
		t.Error(got)
	}
	must(t, p.End(day("2026-02-01"), nil, act))
	if got := refused(second.Record(p, nil, *l.Entries[0].Terms, year("2026-01-01"), nil, act)); got != "INVALID_STATE /args/policy_id" {
		t.Error(got)
	}
}

// STL-INV-024: a credit limit rests on a buyer limit of its customer and currency that is in force when it starts, for no
// more than every amount the insurer approved while it is valid, and ends no later than the buyer limit.
func TestRests(t *testing.T) {
	now := at("2026-03-01T00:00:00Z")
	paths := Paths{Limit: "/limit", Amount: "/amount", Until: "/until"}
	for name, c := range map[string]struct {
		change func(*Policy, *BuyerLimit, *CreditLimit)
		want   string
	}{
		"all that is approved, to its last day": {func(*Policy, *BuyerLimit, *CreditLimit) {}, ""},
		"another customer":                      {func(_ *Policy, _ *BuyerLimit, c *CreditLimit) { c.PartyID = "customer.2" }, "REFERENCE_INVALID /limit"},
		"another currency": {func(_ *Policy, l *BuyerLimit, _ *CreditLimit) { l.Currency = kernel.MustCurrency("EUR", 2) },
			"FX_SCOPE_MISMATCH /limit"},
		"one cent more": {func(_ *Policy, _ *BuyerLimit, c *CreditLimit) { c.Amount = money(t, "50000.01") }, "INVALID_KNOWN_VALUE /amount"},
		"longer": {func(_ *Policy, _ *BuyerLimit, c *CreditLimit) { c.ValidUntil = c.ValidUntil.Add(time.Microsecond) },
			"INVALID_KNOWN_VALUE /until"},
		"ended": {func(_ *Policy, l *BuyerLimit, _ *CreditLimit) {
			must(t, l.End(day("2026-02-01"), nil, by("manager", now)))
		}, "INVALID_STATE /limit"},
		"the policy ended": {func(p *Policy, _ *BuyerLimit, _ *CreditLimit) {
			must(t, p.End(day("2026-02-01"), nil, by("manager", now)))
		}, "INVALID_STATE /limit"},
		"an end announced within its validity": {func(_ *Policy, l *BuyerLimit, _ *CreditLimit) {
			must(t, l.End(day("2026-06-01"), nil, by("manager", now)))
		}, "INVALID_KNOWN_VALUE /until"},
		"an end announced for the day it ends": {func(_ *Policy, l *BuyerLimit, c *CreditLimit) {
			must(t, l.End(day("2026-06-01"), nil, by("manager", now)))
			c.ValidUntil = day("2026-06-01")
		}, ""},
		"less approved from a day of its validity on": {func(p *Policy, l *BuyerLimit, _ *CreditLimit) {
			in := year("2026-01-01")
			in.From = day("2026-07-01")
			approve(t, l, p, "49999.99", in, "2026-02-01T00:00:00Z")
		}, "INVALID_KNOWN_VALUE /amount"},
		"less approved once and more again before it starts": {func(p *Policy, l *BuyerLimit, _ *CreditLimit) {
			approve(t, l, p, "1000.00", year("2026-01-01"), "2026-02-01T00:00:00Z")
			approve(t, l, p, "50000.00", year("2026-01-01"), "2026-02-02T00:00:00Z")
		}, ""},
		"starts before the limit": {func(p *Policy, l *BuyerLimit, _ *CreditLimit) {
			*l = BuyerLimit{ID: l.ID, PartyID: l.PartyID, Currency: usd}
			approve(t, l, p, "50000.00", Period{ValidFrom: day("2026-04-01"), ValidUntil: day("2027-01-01")}, "2026-02-01T00:00:00Z")
		}, "INVALID_STATE /limit"},
		"starts with the limit": {func(p *Policy, l *BuyerLimit, c *CreditLimit) {
			*l = BuyerLimit{ID: l.ID, PartyID: l.PartyID, Currency: usd}
			approve(t, l, p, "50000.00", Period{ValidFrom: day("2026-04-01"), ValidUntil: day("2027-01-01")}, "2026-02-01T00:00:00Z")
			c.ValidFrom = day("2026-04-01")
		}, ""},
	} {
		p := policy(t)
		l := buyerLimit(t, p)
		c0 := CreditLimit{PartyID: "customer.1", Amount: money(t, "50000.00"), ValidFrom: day("2026-01-01"), ValidUntil: day("2027-01-01")}
		c.change(p, l, &c0)
		if got := refused(Rests(p, l, c0, now, paths)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func opened(t *testing.T) *Declaration {
	t.Helper()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	must(t, err)
	p := policy(t)
	l := buyerLimit(t, p)
	// 17:00 UTC on 31 January is 1 February in Shanghai.
	s := Shipment{ID: "shipment.1", OrderID: "order.1", OnCredit: money(t, "800.00"), ShippedAt: at("2026-01-31T17:00:00Z")}
	return Open(s, *p.Entries[0].Terms, l, shanghai, by("system:inbox.stl.insurance_declaration", at("2026-01-31T17:00:05Z")))
}

// SM-STL-INSURANCE-DECLARATION: the days are the company's, the declaration is overdue from the first instant after the
// last day, a late one is recorded, a declared one only corrected.
func TestDeclaration(t *testing.T) {
	d := opened(t)
	if d.ShippedOn != day("2026-02-01") || d.DeclareBy != day("2026-03-03") || d.OverdueFrom != at("2026-03-03T16:00:00Z") || d.OwnerActor != "officer" ||
		d.OwnerTeam != "credit" || d.Version != 1 {
		t.Fatalf("%+v", d)
	}
	for when, want := range map[string]string{"2026-03-03T15:59:59Z": DeclarationOpen, "2026-03-03T16:00:00Z": StateOverdue} {
		if got := d.State(at(when)); got != want {
			t.Errorf("at %s: %s", when, got)
		}
	}
	in := Declared{On: day("2026-03-05"), Number: "D-1", Amount: money(t, "800.00"), By: by("officer", at("2026-03-05T01:00:00Z"))}
	if got := refused(d.Correct(in)); got != "INVALID_STATE /args/shipment_id" {
		t.Errorf("an open one corrected: %s", got)
	}
	for want, change := range map[string]func(*Declared){
		"INVALID_KNOWN_VALUE /args/declared_on": func(in *Declared) { in.On = day("2026-01-31") },
		"INVALID_KNOWN_VALUE /args/amount":      func(in *Declared) { in.Amount = money(t, "0") },
	} {
		bad := in
		change(&bad)
		if got := refused(d.Record(bad)); got != want {
			t.Errorf("%s: %s", want, got)
		}
	}
	tomorrow := in
	tomorrow.On = day("2026-03-06")
	if got := refused(d.Record(tomorrow)); got != "INVALID_KNOWN_VALUE /args/declared_on" {
		t.Errorf("dated tomorrow: %s", got)
	}
	if d.Changed() != d.Opened.At {
		t.Errorf("an open one moved at %s", d.Changed())
	}
	must(t, d.Record(in))
	if d.State(at("2026-04-01T00:00:00Z")) != DeclarationDeclared || d.Version != 2 || d.Entries[0].Version != 1 || d.Changed() != in.By.At {
		t.Fatalf("%+v", d)
	}
	if got := refused(d.Record(in)); got != "INVALID_STATE /args/shipment_id" {
		t.Errorf("declared twice: %s", got)
	}
	in.Amount = money(t, "750.00")
	must(t, d.Correct(in))
	if d.Version != 3 || len(d.Entries) != 2 || d.Entries[1].Version != 2 || d.Entries[0].Amount.Amount() != "800.00" {
		t.Fatalf("%+v", d)
	}
	if got := refused(d.Dismiss("officer", nil, by("manager", at("2026-03-06T00:00:00Z")))); got != "INVALID_STATE /args/shipment_id" {
		t.Errorf("a declared one dismissed: %s", got)
	}
}

// Who recorded the insurer's limit does not dismiss a declaration; another person does, for good.
func TestDismiss(t *testing.T) {
	d := opened(t)
	if got := refused(d.Dismiss("officer", []string{"note"}, by("officer", at("2026-02-10T00:00:00Z")))); got != "INDEPENDENT_REVIEW_REQUIRED /args/shipment_id" {
		t.Error(got)
	}
	must(t, d.Dismiss("officer", []string{"note"}, by("manager", at("2026-02-10T00:00:00Z"))))
	if d.State(at("2027-01-01T00:00:00Z")) != DeclarationDismissed || d.Version != 2 || d.Dismissed.By.ID != "manager" || d.Changed() != d.Dismissed.At {
		t.Fatalf("%+v", d)
	}
	if got := refused(d.Record(Declared{On: day("2026-02-10"), Amount: money(t, "1"), By: by("officer", at("2026-02-11T00:00:00Z"))})); got != "INVALID_STATE /args/shipment_id" {
		t.Errorf("a dismissed one declared: %s", got)
	}
}

// Non-payment is reported within days after the due day of the company's calendar.
func TestReportBy(t *testing.T) {
	d := opened(t)
	terms := PolicyTerms{ReportWithin: 60}
	if got := terms.ReportBy(at("2026-04-02T16:30:00Z"), d.Zone); got != day("2026-06-02") {
		t.Errorf("%s", got)
	}
}
