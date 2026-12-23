package orderdoc

import (
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
)

// inWords is template t at order-text/0.3.0, whose sections are 0.2.0's.
func inWords(t Template) Template {
	t = paid(t)
	t.RendererVersion = RendererVersion030
	return t
}

// customerFacts are the facts of kind with what 0.3.0 prints besides: the account, the zone, the contract's number
// and day, the buyer's own order number, the day of the amendment and the fee's name.
func customerFacts(kind string) Facts {
	f := facts(kind)
	f.Bank, f.Sequence.TimeZone = account(), "Asia/Shanghai"
	f.CustomerOrder, f.Amendment = "PO-7781", Amendment{Number: "SCA-2026-00002", At: time.Date(2026, 11, 1, 16, 30, 0, 0, time.UTC)}
	if kind == KindProformaInvoice {
		f.Contract = Paper{Number: "SC-2026-00007", Day: "2026-10-28"}
	}
	f.Fees = map[quote.Ref]string{ref(quote.KindFeeCategory, "freight.sale"): "Ocean freight", ref(quote.KindFeeCategory, "packing.sale"): "Export packing"}
	return f
}

// The S/C of BRC-001's order at revision 1 in order-text/0.3.0, written out by hand from the layout in
// doc.go.
const contractInWords = `SYNTHETIC SALES CONTRACT — EXAMPLE ONLY

Seller: SYNTHETIC Exporter — no actual trade
Synthetic Shanghai address
Registration: SYNTHETIC-NOT-REAL | Country: China

Buyer: Synthetic Buyer GmbH
Synthetic buyer address
Hamburg
Contact: Synthetic Contact 联系人

Number: SC-2026-00007
Date: 2026-11-02
Quotation: QT-2026-00001
Buyer's order number: PO-7781

Goods (amounts in USD):
No. | Item | Description | Quantity | Unit price | Amount
1 | ST01.red.S | ST01 衬衫 red S | 24 PCS | 8.00 | 192.00
2 | ST01.red.M | ST01 衬衫 red M | 36 PCS | 8.00 | 288.00
3 | ST01.blue.S | ST01 衬衫 blue S | 12 PCS | 8.00 | 96.00
4 | ST01.blue.M | ST01 衬衫 blue M | 48 PCS | 8.00 | 384.00

Net: USD 960.00
Tax: USD 0.00
Total: USD 960.00

Terms: FCA Hamburg (DEHAM) (Incoterms 2020)
Synthetic negotiated terms; not legal guidance

Delivery: 2027-01-31 (Asia/Shanghai), goods handed over

Payment terms:
30% | USD 288.00 | on confirmation of the order
70% | USD 672.00 | within 30 calendar days after shipment

Bank details for payment by bank transfer:
Beneficiary: SYNTHETIC EXPORTER CO., LTD.
Bank: SYNTHETIC BANK, SHANGHAI BRANCH
Bank address: 1 Synthetic Road, Shanghai, China
SWIFT/BIC: SYNTCNSHXXX
Account number: TEST 1234 5678 90
Currency: USD
Intermediary bank: SYNTHETIC BANK, NEW YORK | SWIFT/BIC: SYNTUS33

Clauses:
1. Packing: export cartons, 12 pieces each.
2. Inspection: the seller's QC before shipment; the buyer may inspect at its cost.
3. Force majeure: as agreed in writing.

Signatures:
Seller: SYNTHETIC Exporter — no actual trade
Buyer: Synthetic Buyer GmbH

Synthetic data. Not an actual contract.
`

func TestSalesContractInTheWordsACustomerReads(t *testing.T) {
	g := render(t, revisionOne(), inWords(contractTemplate()), customerFacts(KindSalesContract), "SC-2026-00007")
	if string(g.File.Content) != contractInWords {
		t.Fatalf("S/C r1:\n%s", g.File.Content)
	}
	b := g.Binding
	if b.Day != "2026-11-02" || b.RendererVersion != "order-text/0.3.0" || b.Printed() != (Paper{Number: "SC-2026-00007", Day: "2026-11-02"}) ||
		b.Entries()[len(b.Entries())-1] != (quote.Entry{Name: "document_date", Value: "2026-11-02"}) {
		t.Errorf("binding: %+v", b)
	}
	// A document generated shortly before midnight UTC is of the next day where the numbers are counted.
	p, err := Prepare(revisionOne(), inWords(contractTemplate()), customerFacts(KindSalesContract), time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if g, err = p.Generate("SC-2027-00001"); err != nil || !strings.Contains(string(g.File.Content), "\nDate: 2027-01-01\n") {
		t.Errorf("%v\n%s", err, g.File.Content)
	}
	// The older versions print, and are referred to by, the UTC day of their instant.
	old := render(t, revisionOne(), contractTemplate(), facts(KindSalesContract), "SC-1").Binding
	if old.Day != "" || old.Printed() != (Paper{Number: "SC-1", Day: "2026-11-02"}) || slices.ContainsFunc(old.Entries(), func(e quote.Entry) bool { return e.Name == "document_date" }) {
		t.Errorf("binding of 0.1.0: %+v", old)
	}
}

// Every other form a paper takes, as golden texts: an amended order's proforma invoice whose balance is by
// letter of credit, with charges, legal terms, a discount and tax; an opening order of which the deposit is
// settled; an order in a currency without digits paid through the banks alone.
func TestOrderPapersInWords(t *testing.T) {
	amended := revisionTwo(t)
	amended.LegalTermsRef, amended.LegalTerms = legalTerms()
	amended.Amounts.Payments[1].Instrument, amended.Amounts.Payments[1].Days = "letter_of_credit", 0
	amended.Lines[1].DiscountRatio, amended.Lines[2].PriceBasisQuantity, amended.Lines[2].UnitPrice = "0.05", "100", "800"
	amended.Amounts.Lines[0].TaxMinor, amended.Amounts.Lines[0].PayableMinor = "100", "19300"
	amended.Amounts.Net, amended.Amounts.Tax, amended.Amounts.Payable = "242800", "100", "242900"
	amended.Amounts.Payments[0].AmountMinor, amended.Amounts.Payments[1].AmountMinor = "72870", "170030"
	amended.Charges = []orderrev.Charge{{ChargeID: "C1", FeeCategory: ref(quote.KindFeeCategory, "freight.sale"), ObligationKey: "freight.export", Inclusion: "separate"},
		{ChargeID: "C2", FeeCategory: ref(quote.KindFeeCategory, "packing.sale"), ObligationKey: "packing.export", Inclusion: "included_in_line", IncludedLineID: "L3"}}
	amended.Amounts.Charges = []quote.AmountLine{{ID: "C1", NetMinor: "150000", TaxMinor: "0", PayableMinor: "150000"}, {ID: "C2", NetMinor: "0", TaxMinor: "0", PayableMinor: "0"}}
	invoice := inWords(invoiceTemplate())
	invoice.Sections = append(invoice.Sections, SectionLaw)

	opening := revisionOne()
	opening.Contract, opening.Source = orderrev.OpeningContract, orderrev.Source{}
	opening.Opening = &orderrev.Opening{Number: "SO-2025-017", ContractDate: "2026-08-03", CutoffAt: "2026-10-31T16:00:00.000000Z", PaymentPlan: orderrev.PlanStated}
	opening.Amounts.Payments[0].AmountMinor, opening.Amounts.Payments[1].AmountMinor = "0", "96000"
	openingFacts := customerFacts(KindSalesContract)
	openingFacts.CustomerOrder = ""

	yen := revisionOne()
	yen.Currency = ref(quote.KindCurrency, "JPY")
	for i := range yen.Amounts.Payments {
		yen.Amounts.Payments[i].Instrument = []string{"documents_against_payment", "documents_against_acceptance"}[i]
	}
	yenFacts := customerFacts(KindProformaInvoice)
	yenFacts.Currency, yenFacts.Bank, yenFacts.Contract.Day = Currency{Ref: yen.Currency}, nil, ""

	for name, c := range map[string]struct {
		r *orderrev.Revision
		t Template
		f Facts
	}{
		"words-pi-amended-lc.txt": {amended, invoice, customerFacts(KindProformaInvoice)},
		"words-sc-opening.txt":    {opening, inWords(contractTemplate()), openingFacts},
		"words-pi-jpy-banks.txt":  {yen, inWords(invoiceTemplate()), yenFacts},
	} {
		text := render(t, c.r, c.t, c.f, "N-2026-00003").File.Content
		golden(t, name, text)
		for _, ours := range []string{"order.1", c.r.Hash, "quote.1", "acceptance.1", "amendment.1", " r1", " r2", ".000000Z", "bank.usd", "C1", "P1", "terms.fca", "legal.default", "freight.export"} {
			if strings.Contains(string(text), ours) {
				t.Errorf("%s prints %q", name, ours)
			}
		}
	}
}

// A settled stage of an opening order asks for no money, so an account is printed only for what is open.
func TestSettledStagesAskForNothing(t *testing.T) {
	r := revisionOne()
	r.Opening = &orderrev.Opening{Number: "SO-1", ContractDate: "2026-08-03", CutoffAt: "2026-10-31T16:00:00.000000Z", PaymentPlan: orderrev.PlanStated}
	r.Amounts.Payments[0].AmountMinor, r.Amounts.Payments[1].Instrument = "0", "letter_of_credit"
	tpl := inWords(invoiceTemplate())
	f := customerFacts(KindProformaInvoice)
	f.Bank = nil
	text := string(render(t, r, tpl, f, "N-1").File.Content)
	if PrintsAccount(r, tpl) || !strings.Contains(text, "\n\nBank details: this document asks for no bank transfer.\n"+
		"Paid through the banks: 70% within 30 calendar days after shipment, by irrevocable letter of credit\n\n") {
		t.Errorf("a settled deposit and a letter of credit:\n%s", text)
	}
	if !PrintsAccount(r, paid(invoiceTemplate())) {
		t.Error("order-text/0.2.0 prints the account for every stage of a transfer, as it did")
	}
	r.Amounts.Payments[1].AmountMinor = "0"
	if text = string(render(t, r, tpl, f, "N-1").File.Content); !strings.Contains(text, "asks for no bank transfer.\n\n") {
		t.Errorf("everything settled:\n%s", text)
	}
}

func TestWordsNeedTheirFacts(t *testing.T) {
	r := revisionTwo(t)
	r.Charges = []orderrev.Charge{{ChargeID: "C1", FeeCategory: ref(quote.KindFeeCategory, "freight.sale"), Inclusion: "separate"}}
	r.Amounts.Charges = []quote.AmountLine{{ID: "C1", NetMinor: "1", TaxMinor: "0", PayableMinor: "1"}}
	for _, c := range []struct {
		edit func(*Facts)
		want string
	}{
		{func(*Facts) {}, "OK"},
		{func(f *Facts) { f.Sequence.TimeZone = "" }, "REFERENCE_INVALID at /facts/sequence"},
		{func(f *Facts) { f.Amendment.Number = "" }, "OK"},
		{func(f *Facts) { f.Amendment.At = time.Time{} }, "REFERENCE_INVALID at /facts/amendment"},
		{func(f *Facts) { f.Fees = nil }, "REFERENCE_INVALID at /facts/fees/freight.sale"},
		{func(f *Facts) { f.Bank = nil }, "REFERENCE_INVALID at /facts/bank"},
	} {
		f := customerFacts(KindSalesContract)
		c.edit(&f)
		if _, err := Prepare(r, inWords(contractTemplate()), f, generatedAt); code(err) != c.want {
			t.Errorf("%s, want %s", code(err), c.want)
		}
	}
}

// The record says which revision of the account a document printed: POL's guard of it is in the evidence
// its bytes were sealed with.
func TestTheRecordSaysWhichAccountWasPrinted(t *testing.T) {
	e := func(names ...string) []quote.Entry {
		var out []quote.Entry
		for _, n := range names {
			out = append(out, quote.Entry{Name: n, Value: "in_force/x"})
		}
		return out
	}
	if got := BankAccountOf(e("command", "pol:order_document_template:pi.en@2", "pol:bank_account:bank:usd.1@13", "pol:number_sequence:s@1")); got == nil ||
		*got != (quote.Ref{Kind: "bank_account", ID: "bank:usd.1", Revision: 13}) {
		t.Errorf("%+v", got)
	}
	for _, none := range [][]quote.Entry{nil, e("pol:number_sequence:s@1"), e("pol:bank_account:x"), e("pol:bank_account:x@0"), e("pol:bank_account:@1")} {
		if got := BankAccountOf(none); got != nil {
			t.Errorf("%v: %+v", none, got)
		}
	}
}
