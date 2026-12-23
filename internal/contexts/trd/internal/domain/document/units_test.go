package document

import (
	"os"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/calc"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// sealIn freezes the fixture in currency c at price per PCS: with a charge of its own, issued and
// expiring within a second, under legal terms when they are given, for a template of renderer.
func sealIn(t *testing.T, c kernel.Currency, price, charge, renderer string, legal *quote.Legal) (Revision, Template, Facts) {
	t.Helper()
	currency := quote.Ref{Kind: quote.KindCurrency, ID: c.Code(), Revision: 1}
	d, qf := draft(), freezeFacts()
	d.Currency, d.Lines[0].UnitPrice, d.ExpiresAt = &currency, price, "2026-10-28T08:00:00.999999Z"
	d.Charges = []quote.Charge{{ChargeID: "C1", FeeCategory: freight, ObligationKey: "freight.export", Amount: charge,
		Inclusion: quote.InclusionSeparate, TaxApplication: chargeTax, Evidence: proof}}
	qf.Configs[currency] = quote.Config{ContentHash: hashOf(c.Code())}
	qf.Configs[templateRef] = quote.Config{ContentHash: hashOf("template"), Renderer: renderer}
	if legal != nil {
		d.LegalTerms = &hamburg
		qf.Configs[hamburg] = quote.Config{ContentHash: hashOf("hamburg"), Legal: legal}
	}
	return sealAs(t, 1, d, qf, renderer, c)
}

// sealAs freezes d as revision n of quote.1 for a template of renderer.
func sealAs(t *testing.T, n int64, d quote.Data, qf quote.Facts, renderer string, c kernel.Currency, edits ...calcEdit) (Revision, Template, Facts) {
	t.Helper()
	base := calcEdit(func(q *calc.Quote, f *calc.Facts, stages map[string]quote.Stage) {
		q.Currency, f.Policy.CalculationCurrency = c, c
		f.Cost.Total, _ = kernel.NewMoney(c, 50000)
		f.Stages = []calc.Stage{{StageID: "P1", Percent: kernel.MustDecimal("30")}, {StageID: "P2", Percent: kernel.MustDecimal("70")}}
		stages["P1"] = quote.Stage{Trigger: "order_confirmed"}
		stages["P2"] = quote.Stage{Trigger: "after_shipment", Days: 30, DayBasis: "working", Calendar: &calendar}
	})
	s, err := quote.SealDraft("quote.1", n, d, qf, calculator(d, append([]calcEdit{base}, edits...)...), issuedAt.Add(654321*time.Microsecond))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	tpl, f := template(), facts()
	tpl.RendererVersion, tpl.Sections = renderer, SectionsFor(renderer)
	f.Currency = Currency{Ref: *d.Currency, ContentHash: hashOf(c.Code()), MinorUnits: c.MinorUnits()}
	return Revision{Commercial: s.Commercial, BusinessHash: s.BusinessHash}, tpl, f
}

// A customer reads amounts in the currency's units (quote-text/0.3.0, and 0.4.0 for a quote with
// legal terms), with the digits the currency has: two for USD, none for JPY, three for KWD. The
// document is dated, its validity is cut to the second and so never ends after the sealed one, and
// a line names its unit after the price basis. The golden texts are testdata/units-*.txt.
func TestQuotesStateAmountsInTheCurrencysUnits(t *testing.T) {
	for _, c := range []struct {
		golden, renderer string
		currency         kernel.Currency
		price, charge    string
		legal            *quote.Legal
	}{
		{"units-usd.txt", RendererVersion030, kernel.MustCurrency("USD", 2), "7.6", "50.5", nil},
		{"units-jpy.txt", RendererVersion030, kernel.MustCurrency("JPY", 0), "1100", "7575", nil},
		{"units-kwd-legal.txt", RendererVersion040, kernel.MustCurrency("KWD", 3), "2.345", "15.505", &hamburgArbitration},
	} {
		want, err := os.ReadFile("testdata/" + c.golden)
		if err != nil {
			t.Fatal(err)
		}
		r, tpl, f := sealIn(t, c.currency, c.price, c.charge, c.renderer, c.legal)
		formal := formalize(t, r, tpl, f, "SYN-Q-2026-00001")
		if got := string(formal.File.Content); got != string(want) {
			t.Errorf("%s at byte %d:\n%s", c.golden, firstDifference(formal.File.Content, want), got)
		}
		if formal.Binding.RendererVersion != c.renderer {
			t.Errorf("%s: bound to %s", c.golden, formal.Binding.RendererVersion)
		}
	}
}

// The new versions print what the old ones print but for how: the same revision's amounts are the
// same numbers, and a quote is rendered by 0.4.0 exactly when it seals legal terms, as by 0.2.0.
func TestUnitsRenderersFollowTheRulesOfTheOldOnes(t *testing.T) {
	usd := kernel.MustCurrency("USD", 2)
	plain, tpl, f := sealIn(t, usd, "7.6", "50.5", RendererVersion030, nil)
	minor := tpl
	minor.RendererVersion = RendererVersion
	text := string(formalize(t, plain, minor, f, "Q-1").File.Content)
	for _, want := range []string{"net 91200 | tax 0 | payable 91200\n", "Net: 96250 | Tax: 0 | Payable: 96250\n", "P1 | 30% | 28875 |"} {
		if !strings.Contains(text, want) {
			t.Errorf("0.1.0 lacks %q:\n%s", want, text)
		}
	}
	legal, tpl, f := sealIn(t, usd, "7.6", "50.5", RendererVersion040, &hamburgArbitration)
	without := tpl
	without.RendererVersion, without.Sections = RendererVersion030, Sections()
	if _, err := Prepare(legal, without, f); code(err) != "DEPENDENCY_NOT_SUPPORTED at /template/renderer_version" {
		t.Errorf("0.3.0 with legal terms: %s", code(err))
	}
	if _, err := Prepare(plain, tpl, f); code(err) != "REFERENCE_INVALID at /legal_terms" {
		t.Errorf("0.4.0 without legal terms: %s", code(err))
	}
	ten := tpl
	ten.Sections = Sections()
	if code(ten.Supported()) != "REFERENCE_INVALID at /template/sections" {
		t.Errorf("0.4.0 with ten sections: %s", code(ten.Supported()))
	}
}
