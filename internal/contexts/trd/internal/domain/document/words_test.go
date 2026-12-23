package document

import (
	"os"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// checkGolden compares text with testdata/<name>; BRANT_UPDATE_GOLDEN=1 writes it, to be read before it is kept.
func checkGolden(t *testing.T, name string, text []byte) {
	t.Helper()
	if os.Getenv("BRANT_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile("testdata/"+name, text, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != string(want) {
		t.Errorf("%s at byte %d:\n%s", name, firstDifference(text, want), text)
	}
}

// A quotation of 0.5.0 (0.6.0 with legal terms) says in a customer's words what the same revision said in
// ours: the golden texts are testdata/words-*.txt, in currencies of two, no and three digits.
func TestQuotesInTheWordsACustomerReads(t *testing.T) {
	for _, c := range []struct {
		golden, renderer string
		currency         kernel.Currency
		price, charge    string
		legal            *quote.Legal
	}{
		{"words-usd.txt", RendererVersion050, kernel.MustCurrency("USD", 2), "76.5", "1050.5", nil},
		{"words-jpy.txt", RendererVersion050, kernel.MustCurrency("JPY", 0), "1100", "7575", nil},
		{"words-kwd-legal.txt", RendererVersion060, kernel.MustCurrency("KWD", 3), "22.345", "15.505", &hamburgArbitration},
	} {
		r, tpl, f := sealIn(t, c.currency, c.price, c.charge, c.renderer, c.legal)
		formal := formalize(t, r, tpl, f, "SYN-Q-2026-00001")
		checkGolden(t, c.golden, formal.File.Content)
		if formal.Binding.RendererVersion != c.renderer {
			t.Errorf("%s: bound to %s", c.golden, formal.Binding.RendererVersion)
		}
		for _, ours := range []string{"quote.1", r.BusinessHash, "sku.1 r1", ".000000", "C1", "freight.export", "payment.calendar", "calendar r", "P1"} {
			if strings.Contains(string(formal.File.Content), ours) {
				t.Errorf("%s prints %q", c.golden, ours)
			}
		}
	}
}

// The second revision of a quote says so; a discount and a price of 100 units have their words, a charge
// that is in a line's price says in which, a quote without notes has no empty section, and one that ends at
// midnight ends at 24:00 of the day before.
func TestTheWordsOfARevisedQuote(t *testing.T) {
	usd2 := kernel.MustCurrency("USD", 2)
	d, qf := draft(), freezeFacts()
	none := ""
	d.CustomerNotes, d.ExpiresAt = &none, "2026-10-28T16:00:00.000000Z"
	d.Lines[0].UnitPrice, d.Lines[0].PriceBasisQuantity, d.Lines[0].DiscountRatio = "123450", "100", "0.025"
	d.Charges = []quote.Charge{{ChargeID: "C1", FeeCategory: freight, ObligationKey: "freight.export", Amount: "10",
		Inclusion: quote.InclusionIncludedInLine, IncludedLineID: "L1", TaxApplication: chargeTax, Evidence: proof}}
	qf.Configs[templateRef] = quote.Config{ContentHash: hashOf("template"), Renderer: RendererVersion050}
	qf.Configs[usd] = quote.Config{ContentHash: hashOf("USD")}
	r, tpl, f := sealAs(t, 2, d, qf, RendererVersion050, usd2)
	tpl.FooterNote = " "
	text := string(formalize(t, r, tpl, f, "Q-2").File.Content)
	for _, want := range []string{"Number: Q-2\nVersion: 2\nDate: 2026-10-22\n",
		"No. | Item | Description | Quantity | Unit price | Discount | Amount\n1 | sku.1 | 合成商品 | 120 PCS | 123,450.00 per 100 PCS | 2.5% | 144,436.50\n",
		"\nOcean freight | included in line 1 | ", "\n\nValid until: 2026-10-28 24:00 (Asia/Shanghai)\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if !strings.HasSuffix(text, "(Asia/Shanghai)\n") || strings.Contains(text, "\n\n\n") {
		t.Errorf("an empty section is printed:\n%s", text)
	}
}

// The facts only 0.5.0 and 0.6.0 print are the ones the document pins; the older versions need none.
func TestTheWordsNeedTheirFacts(t *testing.T) {
	r, tpl, f := sealIn(t, kernel.MustCurrency("USD", 2), "7.6", "50.5", RendererVersion050, nil)
	for _, c := range []struct {
		edit func(*Facts)
		want string
	}{
		{func(f *Facts) { f.Sequence.Ref.Revision = 2 }, "REFERENCE_INVALID at /data/sequence_ref"},
		{func(f *Facts) { f.Sequence.ContentHash = hashOf("other") }, "REFERENCE_STALE at /data/sequence_ref"},
		{func(f *Facts) { f.Sequence.TimeZone = "" }, "REFERENCE_INVALID at /data/sequence_ref"},
		{func(f *Facts) { f.Fees = nil }, "REFERENCE_INVALID at /data/charges/0/fee_category_ref"},
		{func(f *Facts) { f.Fees = map[quote.Ref]Fee{freight: {ContentHash: hashOf("other"), Name: "x"}} }, "REFERENCE_STALE at /data/charges/0/fee_category_ref"},
	} {
		x := f
		c.edit(&x)
		if _, err := Prepare(r, tpl, x); code(err) != c.want {
			t.Errorf("%s, want %s", code(err), c.want)
		}
	}
	old := tpl
	old.RendererVersion = RendererVersion030
	f.Sequence, f.Fees = Sequence{}, nil
	if _, err := Prepare(r, old, f); err != nil {
		t.Errorf("0.3.0: %v", err)
	}
}

// Every form of delivery, dispute and line has its words.
func TestWordsOfTerms(t *testing.T) {
	anchor := func(id string) *quote.BusinessRef {
		return &quote.BusinessRef{Kind: "delivery_anchor", ID: id, Revision: 1}
	}
	for _, c := range []struct {
		d    quote.Delivery
		want string
	}{
		{quote.Delivery{Kind: "fixed", Date: "2027-02-15", Milestone: "goods_ready", TimeZone: "Asia/Shanghai"}, "2027-02-15 (Asia/Shanghai), goods ready"},
		{quote.Delivery{Kind: "fixed", Date: "2027-02-15", Milestone: "arrival", TimeZone: "UTC"}, "2027-02-15 (UTC), goods arrived"},
		{quote.Delivery{Kind: "lead_time", Days: 45, DayBasis: "calendar", Anchor: anchor("order:o.1"), Milestone: "handover", TimeZone: "Asia/Shanghai"},
			"45 calendar days after confirmation of the order (Asia/Shanghai), goods handed over"},
		{quote.Delivery{Kind: "lead_time", Days: 1, DayBasis: "working", Anchor: anchor("deposit_received"), Milestone: "goods_ready", TimeZone: "UTC"},
			"1 working day after receipt of the deposit (UTC), goods ready"},
		{quote.Delivery{Kind: "lead_time", Days: 30, DayBasis: "calendar", Anchor: anchor("technical.approved"), Milestone: "x_y", TimeZone: "UTC"},
			"30 calendar days after approval of the technical documents (UTC), x y"},
		{quote.Delivery{Kind: "lead_time", Days: 30, DayBasis: "calendar", Anchor: anchor("0f3c"), Milestone: "goods_ready", TimeZone: "UTC"},
			"30 calendar days after the agreed event (UTC), goods ready"},
	} {
		if got := DeliveryWords(c.d); got != "Delivery: "+c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	formation := quote.Formation{Rule: quote.FormationArrival, Basis: quote.FormationBasisPRC}
	court := quote.LegalTerms{GoverningLaw: "CN", CISG: quote.CISGExcluded, Formation: formation,
		DisputeResolution: quote.DisputeResolution{Method: quote.DisputeLitigation, Court: "Shanghai Maritime Court"}}
	lines, err := LegalWords(court, "/legal_terms")
	if got := strings.Join(lines, "\n"); err != nil || got != "Governing law: China\nCISG: excluded\n"+
		"Contract formation: acceptance effective on arrival (PRC Civil Code Art. 137, 483, 484)\nDisputes: litigation before Shanghai Maritime Court" {
		t.Errorf("%v\n%s", err, got)
	}
	court.DisputeResolution = quote.DisputeResolution{Method: quote.DisputeArbitration, Institution: "HKIAC", Seat: "Hong Kong", Language: "th"}
	if lines, err = LegalWords(court, "/legal_terms"); err != nil || lines[3] != "Disputes: arbitration by HKIAC, seat Hong Kong, language th" {
		t.Error(err, lines)
	}
	court.DisputeResolution.Seat = ""
	if _, err = LegalWords(court, "/legal_terms"); code(err) != "REFERENCE_INVALID at /legal_terms/dispute_resolution" {
		t.Error(code(err))
	}
}

// The plan of an opening order whose stages were stated one by one says of a stage without an open amount
// that it is settled.
func TestPaymentWordsOfAnOriginalOrder(t *testing.T) {
	stages := []quote.Payment{{StageID: "a", Percent: "30", Trigger: "order_confirmed", AmountMinor: "0"},
		{StageID: "b", Percent: "70", Trigger: "after_shipment", Days: 60, AmountMinor: "2282000", Instrument: "letter_of_credit"}}
	out, err := PaymentWords(kernel.MustCurrency("USD", 2), stages, true)
	if err != nil || strings.Join(out, "\n") != "Payment terms:\n30% of the original order | USD 0.00 | settled\n"+
		"70% of the original order | USD 22,820.00 | within 60 calendar days after shipment, by irrevocable letter of credit" {
		t.Error(err, strings.Join(out, "\n"))
	}
	if out, _ = PaymentWords(kernel.MustCurrency("USD", 2), stages, false); out[1] != "30% | USD 0.00 | on confirmation of the order" {
		t.Error(out[1])
	}
}
