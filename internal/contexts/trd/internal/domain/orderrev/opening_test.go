package orderrev

import (
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/calc"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The opening order of the fixture is BRC-001's order as the old system knows it, SC-2025-118: the
// four lines at 8.00 USD, paid 30/70, signed 2026-09-01 and brought in at the cutoff of 2026-12-31.
var (
	cutoff    = time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	broughtIn = time.Date(2027, 1, 4, 2, 0, 0, 0, time.UTC)
	cny       = quote.Ref{Kind: quote.KindCurrency, ID: "CNY", Revision: 1}
	usdCNY    = quote.Ref{Kind: quote.KindFXRate, ID: "fx.usd-cny", Revision: 3}
)

func openLineOf(id, skuID, contract, gone string) OpenLine {
	return OpenLine{ContractQuantity: contract, ShippedQuantity: gone, ProposedLine: ProposedLine{LineID: id, Sku: sku(skuID), Unit: pcs,
		UnitPrice: "8.00", PriceBasisQuantity: "1", DiscountRatio: "0", TaxApplication: saleOf(skuID)}}
}

// saleOf is the sales tax application of a SKU.
func saleOf(skuID string) quote.Ref {
	return quote.Ref{Kind: quote.KindTaxApplication, ID: "tax." + skuID, Revision: 1}
}

func oldOrder(lines ...OpenLine) OpeningOrder {
	return OpeningOrder{Scope: Scope{Tenant: "tenant.1", Company: "company.live"}, OrderID: "order.old", Number: "SC-2025-118",
		ContractDate: "2026-09-01", Cutoff: cutoff, Evidence: proof,
		Parties: quote.PartySnapshots{Issuer: quote.IssuerSnapshot{CompanyID: "company.live", LegalName: "SYNTHETIC Exporter — no actual trade"},
			Customer: quote.CustomerSnapshot{PartyID: "customer.1", PartyRevision: 2, Addresses: []quote.AddressSnapshot{{AddressID: "hq", Role: "buyer",
				Address: "Synthetic buyer address\nHamburg"}}}},
		Customer: quote.PartyRef{PartyID: "customer.1", Revision: 2}, Contact: quote.ContactRef{ContactID: "contact.1", RowVersion: 2}, Currency: usd,
		Terms: Terms{TradeTerms: trade, NamedPlace: deham, PaymentTerms: payment, Delivery: handover}, Lines: lines}
}

func openingFacts() OpeningFacts {
	f := OpeningFacts{Facts: sealedFacts(false), At: broughtIn,
		Fees: map[quote.Ref]*calc.FeeCategory{freight: {Ref: quote.CalcRef(freight), Side: calc.FeeSalesCharge, Inclusion: calc.InclusionSeparate}}}
	f.Measures, f.Taxes = map[Measure]Measurement{}, map[quote.Ref]*calc.TaxApplication{
		chargeTx: {Ref: quote.CalcRef(chargeTx), Side: calc.SideSales, SubjectKind: calc.SubjectFeeCategory, SubjectID: freight.ID, Profile: zeroTax}}
	for _, l := range brc001 {
		f.Taxes[saleOf(l.sku)] = &calc.TaxApplication{Ref: quote.CalcRef(saleOf(l.sku)), Side: calc.SideSales, SubjectKind: calc.SubjectSku,
			SubjectID: l.sku, Profile: zeroTax}
		f.Measures[Measure{Sku: sku(l.sku), Unit: "PCS"}] = Measurement{CostUnit: "PCS"}
	}
	f.Stages = []Stage{{StageID: "deposit", Percent: "30", Trigger: "order_confirmed"}, {StageID: "balance", Percent: "70", Trigger: "after_shipment", Days: 30}}
	return f
}

func mustOpen(t *testing.T, o OpeningOrder) *Revision {
	t.Helper()
	r, problems := Open(o, openingFacts(), "/args")
	if len(problems) > 0 {
		t.Fatalf("Open: %v", codes(problems))
	}
	return r
}

func codes(problems []error) []string {
	var out []string
	for _, err := range problems {
		out = append(out, code(err))
	}
	return out
}

func plan(r *Revision) string {
	var out []string
	for _, p := range r.Amounts.Payments {
		out = append(out, p.StageID+" "+p.AmountMinor)
	}
	return strings.Join(out, ", ")
}

// A whole order brought in is priced as the quote it would have come from; a partly shipped one is
// about its remainder, and says of what.
func TestAnOpeningOrderIsAboutWhatIsStillOpen(t *testing.T) {
	var whole []OpenLine
	for _, l := range brc001 {
		whole = append(whole, openLineOf(l.id, l.sku, l.qty, "0"))
	}
	quoted := revisionOne(t)
	if r := mustOpen(t, oldOrder(whole...)); r.Amounts.Payable != quoted.Amounts.Payable ||
		r.Amounts.Net != quoted.Amounts.Net || plan(r) != "deposit 28800, balance 67200" {
		t.Fatalf("the whole order: payable %s, plan %s", r.Amounts.Payable, plan(r))
	}

	r := mustOpen(t, oldOrder(openLineOf("L4", "ST01.blue.M", "48", "40"), openLineOf("L1", "ST01.red.S", "24.000", "4")))
	if r.Lines[0].LineID != "L1" || r.Lines[0].Quantity != "20" || r.Lines[0].NormalizedQuantity != "20" || r.Lines[1].Quantity != "8" ||
		r.Amounts.Payable != "22400" || plan(r) != "deposit 6720, balance 15680" {
		t.Fatalf("the remainder: %+v, payable %s, plan %s", r.Lines, r.Amounts.Payable, plan(r))
	}
	want := []OpeningLine{{LineID: "L1", ContractQuantity: "24", ShippedQuantity: "4"}, {LineID: "L4", ContractQuantity: "48", ShippedQuantity: "40"}}
	if o := r.Opening; !slices.Equal(o.Lines, want) || o.Number != "SC-2025-118" || o.PaymentPlan != PlanTerms || o.Analysis != nil ||
		o.CutoffAt != "2026-12-31T16:00:00.000000Z" {
		t.Fatalf("what it is the remainder of: %+v", o)
	}
	doc := string(r.Document)
	if strings.Contains(doc, `"source"`) || strings.Contains(doc, `"analysis"`) || !strings.Contains(doc, `"revision_contract":"`+OpeningContract) {
		t.Fatalf("the document: %s", doc)
	}
	back, err := ParseOpening(r.Document, r.Hash)
	if err != nil || back.Hash != r.Hash || back.Opening.Number != "SC-2025-118" || back.Seal.Incoterm != "FCA" {
		t.Fatalf("read back: %v", err)
	}
	if _, err = Parse(r.Document, r.Hash); code(err) != "REFERENCE_INVALID at /revision" {
		t.Errorf("an opening order's first revision read as a later one: %v", err)
	}
	if _, err = ParseOpening(quoted.Document, quoted.Hash); code(err) != "REFERENCE_INVALID at /snapshot" {
		t.Errorf("a converted quote read as an opening order: %v", err)
	}
}

// An amendment of an opening order recalculates as any other and keeps where the order comes from.
func TestAnAmendmentOfAnOpeningOrder(t *testing.T) {
	base := mustOpen(t, oldOrder(openLineOf("L1", "ST01.red.S", "24", "4")))
	p := ProposalOf(base)
	p.Lines[0].Quantity = "30"
	next, diff, err := Next(base, amendment1, p, shipped(), openingFacts().Facts, "/args/proposal")
	if err != nil {
		t.Fatal(err)
	}
	if next.Amounts.Payable != "24000" || plan(next) != "deposit 7200, balance 16800" || next.Opening != base.Opening || len(diff.Lines) != 1 {
		t.Fatalf("payable %s, plan %s", next.Amounts.Payable, plan(next))
	}
	if back, err := Parse(next.Document, next.Hash); err != nil || back.Opening.Number != "SC-2025-118" {
		t.Fatalf("read back: %v", err)
	}
	both := *next
	both.Source = Source{QuoteID: "quote.1"}
	doc, hash, _ := encode(&both)
	if _, err = Parse(doc, hash); code(err) != "REFERENCE_INVALID at /revision" {
		t.Errorf("a revision with a source and an opening order: %v", err)
	}
}

// The deposit of the old order: settled in the old system it is stated at zero, and no amendment asks
// for it again until the parties agree new payment terms.
func TestTheStatedPaymentPlanOfAnOpeningOrder(t *testing.T) {
	o := oldOrder(openLineOf("L1", "ST01.red.S", "24", "4"))
	o.Payments = []OpenPayment{{StageID: "balance", AmountMinor: "16000"}, {StageID: "deposit", AmountMinor: "0"}}
	base := mustOpen(t, o)
	if plan(base) != "deposit 0, balance 16000" || base.Opening.PaymentPlan != PlanStated || base.Amounts.Payments[0].Percent != "30" {
		t.Fatalf("plan %s", plan(base))
	}
	p := ProposalOf(base)
	p.Lines[0].Quantity = "30"
	next, _, err := Next(base, amendment1, p, shipped(), facts(), "/args/proposal")
	if err != nil || plan(next) != "deposit 0, balance 24000" || next.Opening.PaymentPlan != PlanStated {
		t.Fatalf("amended: %v, plan %s", err, plan(next))
	}
	p.Terms.PaymentTerms.Revision = 2
	if next, _, err = Next(base, amendment1, p, shipped(), openingFacts().Facts, "/args/proposal"); err != nil ||
		plan(next) != "deposit 7200, balance 16800" || next.Opening.PaymentPlan != PlanTerms || base.Opening.PaymentPlan != PlanStated {
		t.Fatalf("new payment terms: %v, plan %s", err, plan(next))
	}

	for _, c := range []struct {
		want  string
		stage []OpenPayment
	}{
		{"PAYMENT_TOTAL_MISMATCH at /args/payment_plan", []OpenPayment{{"deposit", "4800"}, {"balance", "11201"}}},
		{"REFERENCE_INVALID at /args/payment_plan", []OpenPayment{{"balance", "16000"}}},
		{"REFERENCE_INVALID at /args/payment_plan/1/stage_id", []OpenPayment{{"balance", "16000"}, {"advance", "0"}}},
		{"DUPLICATE_LINE_ID at /args/payment_plan/1/stage_id", []OpenPayment{{"balance", "16000"}, {"balance", "0"}}},
		{"SCHEMA_INVALID at /args/payment_plan/0/amount_minor", []OpenPayment{{"deposit", "-1"}, {"balance", "16001"}}},
	} {
		o.Payments = c.stage
		if r, problems := Open(o, openingFacts(), "/args"); r != nil || !slices.Equal(codes(problems), []string{c.want}) {
			t.Errorf("%v: %v, want %s", c.stage, codes(problems), c.want)
		}
	}
}

// Every problem is named at its line and member, together.
func TestAnOpeningOrderNamesEveryProblem(t *testing.T) {
	bad := func(edit func(*OpenLine)) OpenLine {
		l := openLineOf("", "ST01.red.S", "24", "4")
		edit(&l)
		return l
	}
	o := oldOrder(
		openLineOf("L1", "ST01.red.S", "24", "24"),
		openLineOf("L2", "ST01.red.M", "36", "37"),
		openLineOf("L3", "ST01.blue.S", "12.5", "0"),
		openLineOf("L4", "ST01.blue.M", "48", "0.5"),
		openLineOf("L4", "ST01.blue.M", "48", "0"),
		bad(func(l *OpenLine) { l.LineID, l.UnitPrice = "L5", "8,00" }),
		bad(func(l *OpenLine) { l.LineID, l.TaxApplication.ID = "L6", "tax.other" }),
		bad(func(l *OpenLine) { l.LineID, l.Sku.SkuID = "L7", "ST02" }),
		bad(func(l *OpenLine) { l.LineID, l.ContractQuantity, l.ShippedQuantity = "L8", "0", "0" }),
		openLineOf("L9", "ST01.red.S", "1", ""),
		openLineOf("L10", "ST01.red.S", "10", "0"))
	o.ContractDate, o.Terms.Delivery.TimeZone = "2027-01-03", "Shanghai"
	r, problems := Open(o, openingFacts(), "/args")
	want := []string{
		"INVALID_KNOWN_VALUE at /args/contract_date",
		"INVALID_KNOWN_VALUE at /args/terms/delivery",
		"INVALID_KNOWN_VALUE at /args/lines/0/shipped_quantity",
		"INVALID_KNOWN_VALUE at /args/lines/1/shipped_quantity",
		"INVALID_KNOWN_VALUE at /args/lines/2/contract_quantity",
		"INVALID_KNOWN_VALUE at /args/lines/3/shipped_quantity",
		"DUPLICATE_LINE_ID at /args/lines/4/line_id",
		"SCHEMA_INVALID at /args/lines/5/unit_price",
		"REFERENCE_INVALID at /args/lines/6/tax_application_ref",
		"REFERENCE_INVALID at /args/lines/7/sku_ref",
		"INVALID_KNOWN_VALUE at /args/lines/8/contract_quantity",
		"SCHEMA_INVALID at /args/lines/9/shipped_quantity",
	}
	if r != nil || !slices.Equal(codes(problems), want) {
		t.Fatalf("problems:\n%s", strings.Join(codes(problems), "\n"))
	}
	o = oldOrder(openLineOf("L1", "ST01.red.S", "24", "0"))
	o.Cutoff = broughtIn.Add(time.Second)
	if _, problems = Open(o, openingFacts(), "/args"); !slices.Equal(codes(problems), []string{"INVALID_KNOWN_VALUE at /args/cutoff_at"}) {
		t.Errorf("a cutoff to come: %v", codes(problems))
	}
	if _, problems = Open(oldOrder(), openingFacts(), "/args"); !slices.Equal(codes(problems), []string{"INVALID_KNOWN_VALUE at /args/lines"}) {
		t.Errorf("no line: %v", codes(problems))
	}
	// Signed on the cutoff's own day, where the day began before the instant.
	o.ContractDate, o.Cutoff = "2027-01-01", cutoff
	if _, problems = Open(o, openingFacts(), "/args"); len(problems) > 0 {
		t.Errorf("signed on the day of the cutoff: %v", codes(problems))
	}
}

// Charges still to be charged are bound by the quote's rules.
func TestTheChargesOfAnOpeningOrder(t *testing.T) {
	o := oldOrder(openLineOf("L1", "ST01.red.S", "24", "4"))
	o.Charges = []OpenCharge{{ChargeID: "C1", FeeCategory: freight, ObligationKey: "freight.main", Amount: "50.00", Inclusion: "separate",
		TaxApplication: chargeTx}}
	r := mustOpen(t, o)
	if r.Amounts.Payable != "21000" || len(r.Charges) != 1 || r.Charges[0].Tax.Profile != zero || r.Amounts.Charges[0].PayableMinor != "5000" {
		t.Fatalf("payable %s, charges %+v", r.Amounts.Payable, r.Charges)
	}
	o.Charges = append(o.Charges, OpenCharge{ChargeID: "C2", FeeCategory: freight, ObligationKey: "freight.main", Amount: "1", Inclusion: "separate",
		TaxApplication: chargeTx})
	if _, problems := Open(o, openingFacts(), "/args"); !slices.Equal(codes(problems), []string{"CHARGE_DOUBLE_COUNT at /args/charges/1/obligation_key"}) {
		t.Errorf("one obligation twice: %v", codes(problems))
	}
}

// The analysis rate is a person's: named with its revision, from the order's currency, or absent.
func TestTheAnalysisOfAnOpeningOrder(t *testing.T) {
	rate := func(from, to string, purpose string) *StatedRate {
		return &StatedRate{From: from, To: to, Rate: kernel.MustDecimal("7.1250"), Purpose: purpose}
	}
	inCNY := &OpeningAnalysis{ComparisonCurrency: cny, FXRate: &usdCNY}
	for _, c := range []struct {
		name string
		a    *OpeningAnalysis
		fx   *StatedRate
		want string
		rate string
	}{
		{"a stated rate", inCNY, rate("USD", "CNY", calc.PurposeQuotation), "", "7.125"},
		{"its own currency", &OpeningAnalysis{ComparisonCurrency: usd}, nil, "", ""},
		{"a rate for its own currency", &OpeningAnalysis{ComparisonCurrency: usd, FXRate: &usdCNY}, rate("USD", "CNY", calc.PurposeQuotation),
			calc.CodeFXScopeMismatch, ""},
		{"another currency without a rate", &OpeningAnalysis{ComparisonCurrency: cny}, nil, calc.CodeFXScopeMismatch, ""},
		{"an inverted rate", inCNY, rate("CNY", "USD", calc.PurposeQuotation), calc.CodeFXScopeMismatch, ""},
		{"a cost rate", inCNY, rate("USD", "CNY", calc.PurposeCostEstimate), calc.CodeFXScopeMismatch, ""},
		{"an unknown rate", inCNY, nil, kernel.CodeReferenceInvalid, ""},
	} {
		o, f := oldOrder(openLineOf("L1", "ST01.red.S", "24", "4")), openingFacts()
		o.Analysis, f.FX = c.a, c.fx
		r, problems := Open(o, f, "/args")
		if c.want != "" {
			if !slices.Equal(codes(problems), []string{c.want + " at /args/analysis/fx_rate_ref"}) {
				t.Errorf("%s: %v", c.name, codes(problems))
			}
			continue
		}
		if len(problems) > 0 || r.Opening.Analysis.Rate != c.rate || r.Opening.Analysis.ComparisonCurrency != c.a.ComparisonCurrency {
			t.Errorf("%s: %v, %+v", c.name, codes(problems), r)
		}
	}
}

// What follows from a reference that does not hold is not said again; what does not is.
func TestProblemsAreSaidOnce(t *testing.T) {
	bad := func(code, path string) error { return kernel.Reject(code, path, "why") }
	settled := []error{bad(kernel.CodeReferenceInvalid, "/args/lines/2/sku_ref"), bad(kernel.CodeReferenceInvalid, "/args/terms/payment_terms_ref")}
	got := codes(Problems(settled, []error{bad(kernel.CodeReferenceInvalid, "/args/lines/2/tax_application_ref"),
		bad(kernel.CodeInvalidKnownValue, "/args/lines/2/shipped_quantity"), bad(kernel.CodeReferenceInvalid, "/args/terms/payment_terms_ref"),
		bad(kernel.CodeReferenceInvalid, "/args/lines/3/unit_ref")}))
	want := []string{"REFERENCE_INVALID at /args/lines/2/sku_ref", "REFERENCE_INVALID at /args/terms/payment_terms_ref",
		"INVALID_KNOWN_VALUE at /args/lines/2/shipped_quantity", "REFERENCE_INVALID at /args/lines/3/unit_ref"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
}
