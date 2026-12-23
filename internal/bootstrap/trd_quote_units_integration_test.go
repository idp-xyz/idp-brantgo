//go:build integration

package bootstrap_test

import (
	"strings"
	"testing"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// A company whose quotation template prints minor units (quote-text/0.2.0) sends amounts a customer
// can read once it publishes a revision of the template with quote-text/0.4.0: the quotes made with
// that revision are printed in the currency's units, dated and valid to the second, and the document
// sent before keeps its bytes. The versions print the same frozen calculation.
func TestANewTemplateRevisionStatesAmountsInTheCurrencysUnits(t *testing.T) {
	l := newLegalWorld(t)
	formal := func(id string, layout polapi.ConfigRef) trdapi.FormalDocument {
		d := l.draft()
		d.DocumentTemplateRef = trefp(layout)
		_, err := l.saveQuote(l.author, id, 0, d)
		l.must(err)
		f, err := l.freezeQuote(l.author, id, 1, 1)
		l.must(err)
		_, err = l.submit(l.author, id, f.RowVersion, 1, "review."+id)
		l.must(err)
		a, err := l.c.TRD.DecideReview(l.reviewer, l.approval(id, f.RowVersion+1, "review."+id, f.BusinessHash, "approval."+id))
		l.must(err)
		_, err = l.c.TRD.Activate(l.author, l.activateCmd(id, a.RowVersion, 1, "approval."+id))
		l.must(err)
		doc, err := l.c.TRD.GetFormalDocument(l.author, id, 1)
		l.must(err)
		return doc
	}
	before := formal("quote.minor", l.layout)
	if text := string(before.Content); before.Formal.RendererVersion != polapi.QuoteRendererVersion020 ||
		!strings.Contains(text, "\nNet: 96000 | Tax: 0 | Payable: 96000\n") {
		t.Fatalf("%s:\n%s", before.Formal.RendererVersion, text)
	}

	next := l.configure(l.author, l.reviewer, polapi.KindQuoteDocumentTemplate, "quote.legal",
		l.rootVersion(polapi.KindQuoteDocumentTemplate, "quote.legal"), l.win.from, time.Time{},
		polapi.ConfigData{QuoteDocumentTemplate: &polapi.QuoteDocumentTemplate{Name: "formal in the currency's units", Language: polapi.LanguageEn,
			RendererVersion: polapi.QuoteRendererVersion040, Title: "Quotation", Sections: polapi.QuoteSectionsFor(polapi.QuoteRendererVersion040),
			FooterNote: "合成测试，不构成要约"}}, true)
	after := formal("quote.units", next)
	v := l.getQuote("quote.units").Revisions[0]
	text := string(after.Content)
	for _, want := range []string{
		"\nDate: " + v.IssuedAt.UTC().Truncate(time.Second).Format(time.RFC3339) + "\n",
		"\n\nLines (amounts in USD):\nL1 | ",
		" | 120 PCS | price 8 per 1 PCS | discount 0 | net 960.00 | tax 0.00 | total 960.00\n",
		"\nCurrency: USD\nNet: 960.00 | Tax: 0.00 | Total: 960.00\n",
		"\n\nPayment plan (planned amounts, not receipts):\n",
		"\n\nValid until: " + v.ExpiresAt.UTC().Truncate(time.Second).Format(time.RFC3339) + " (exclusive)\n",
		"\n\nLegal terms: legal.default r1\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if after.Formal.RendererVersion != polapi.QuoteRendererVersion040 || strings.Contains(text, "96000") {
		t.Errorf("%s:\n%s", after.Formal.RendererVersion, text)
	}

	// quote-text/0.6.0 prints the same calculation in the words a customer reads.
	inWords := formal("quote.words", l.configure(l.author, l.reviewer, polapi.KindQuoteDocumentTemplate, "quote.legal",
		l.rootVersion(polapi.KindQuoteDocumentTemplate, "quote.legal"), l.win.from, time.Time{},
		polapi.ConfigData{QuoteDocumentTemplate: &polapi.QuoteDocumentTemplate{Name: "formal in a customer's words", Language: polapi.LanguageEn,
			RendererVersion: polapi.QuoteRendererVersion060, Title: "Quotation", Sections: polapi.QuoteSectionsFor(polapi.QuoteRendererVersion060),
			FooterNote: "合成测试，不构成要约"}}, true))
	v = l.getQuote("quote.words").Revisions[0]
	text = string(inWords.Content)
	for _, want := range []string{
		"\nNumber: " + inWords.Formal.Number + "\n", "\nDate: " + shanghaiDay(v.IssuedAt) + "\n", "\n\nGoods (amounts in USD):\nNo. | Item | Description | ",
		" | 120 PCS | 8.00 | 960.00\n", "\nTotal: USD 960.00\n", "\n\nPayment terms:\n", "\n\nValid until: ", "\nGoverning law: ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if found := oursOnPaper.FindAllString(text, -1); len(found) > 0 || inWords.Formal.RendererVersion != polapi.QuoteRendererVersion060 {
		t.Errorf("%s prints %q of ours:\n%s", inWords.Formal.RendererVersion, found, text)
	}
	if again, err := l.c.TRD.GetFormalDocument(l.author, "quote.minor", 1); err != nil || string(again.Content) != string(before.Content) {
		t.Errorf("the document sent before changed: %v", err)
	}
}
