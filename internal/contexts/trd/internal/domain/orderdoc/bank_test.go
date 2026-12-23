package orderdoc

import (
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
)

func account() *BankAccount {
	return &BankAccount{Ref: quote.Ref{Kind: "bank_account", ID: "bank.usd", Revision: 3}, HolderName: "SYNTHETIC EXPORTER CO., LTD.",
		BankName: "SYNTHETIC BANK, SHANGHAI BRANCH", BankAddress: "1 Synthetic Road, Shanghai, China", BIC: "SYNTCNSHXXX", AccountNumber: "TEST 1234 5678 90",
		Currency: "USD", IntermediaryBankName: "SYNTHETIC BANK, NEW YORK", IntermediaryBIC: "SYNTUS33"}
}

// paid is template t at order-text/0.2.0, with the section bank after the payment plan.
func paid(t Template) Template {
	t.RendererVersion = RendererVersion020
	t.Sections = slices.Insert(slices.Clone(t.Sections), slices.Index(t.Sections, SectionPayments)+1, SectionBank)
	return t
}

// The section as doc.go lays it out, written by hand.
const bankSection = `Bank details for payment by bank transfer:
Beneficiary: SYNTHETIC EXPORTER CO., LTD.
Bank: SYNTHETIC BANK, SHANGHAI BRANCH
Bank address: 1 Synthetic Road, Shanghai, China
SWIFT/BIC: SYNTCNSHXXX
Account number: TEST 1234 5678 90
Currency: USD
Intermediary bank: SYNTHETIC BANK, NEW YORK | SWIFT/BIC: SYNTUS33
Bank account record: bank.usd r3`

// Both kinds of order-text/0.2.0 say where to pay, and are otherwise order-text/0.1.0 byte for byte.
func TestOrderDocumentsSayWhereToPay(t *testing.T) {
	for kind, tpl := range map[string]Template{KindSalesContract: contractTemplate(), KindProformaInvoice: invoiceTemplate()} {
		plain := render(t, revisionOne(), tpl, facts(kind), "N-1")
		f := facts(kind)
		f.Bank = account()
		g := render(t, revisionOne(), paid(tpl), f, "N-1")
		if got := strings.Replace(string(g.File.Content), bankSection+"\n\n", "", 1); got != string(plain.File.Content) {
			t.Errorf("%s of 0.2.0:\n%s", kind, g.File.Content)
		}
		if g.Binding.RendererVersion != "order-text/0.2.0" || plain.Binding.RendererVersion != "order-text/0.1.0" || g.File.SHA256 == plain.File.SHA256 {
			t.Errorf("%s: %s and %s", kind, g.Binding.RendererVersion, plain.Binding.RendererVersion)
		}
	}
	// An account without an address of its bank and without an intermediary bank prints no line for them.
	f := facts(KindProformaInvoice)
	f.Bank = account()
	f.Bank.BankAddress, f.Bank.IntermediaryBankName, f.Bank.IntermediaryBIC = "", "", ""
	text := string(render(t, revisionOne(), paid(invoiceTemplate()), f, "N-1").File.Content)
	if !strings.Contains(text, "Bank: SYNTHETIC BANK, SHANGHAI BRANCH\nSWIFT/BIC: SYNTCNSHXXX\nAccount number: TEST 1234 5678 90\nCurrency: USD\nBank account record: bank.usd r3\n\n") {
		t.Errorf("the least an account prints:\n%s", text)
	}
}

// The payment terms decide what the section says: a stage by a letter of credit or a collection is not
// paid to the account, and when every stage is, the document asks for no transfer and needs no account.
func TestPaymentTermsDecideWhatTheBankSectionSays(t *testing.T) {
	pays := func(instruments ...string) *orderrev.Revision {
		r := revisionOne()
		for i, x := range instruments {
			r.Amounts.Payments[i].Instrument = x
		}
		return r
	}
	tpl := paid(invoiceTemplate())
	f := facts(KindProformaInvoice)
	f.Bank = account()
	mixed := pays("", "letter_of_credit")
	if text := string(render(t, mixed, tpl, f, "N-1").File.Content); !PrintsAccount(mixed, tpl) || !strings.Contains(text, bankSection+
		"\nPaid to this account: P1 (30%)\nNot paid to this account: P2 (70%, letter of credit)\n\n") {
		t.Errorf("a deposit by transfer and a balance by letter of credit:\n%s", text)
	}
	f.Bank = nil
	banks := pays("documents_against_payment", "documents_against_acceptance")
	if text := string(render(t, banks, tpl, f, "N-1").File.Content); PrintsAccount(banks, tpl) || strings.Contains(text, "SWIFT") || !strings.Contains(text,
		"\n\nBank details: this document asks for no bank transfer.\nPaid through the banks: P1 (30%, documents against payment); P2 (70%, documents against acceptance)\n\n") {
		t.Errorf("collections only:\n%s", text)
	}
	if PrintsAccount(pays(), invoiceTemplate()) {
		t.Error("order-text/0.1.0 prints no account")
	}
}

func TestBankSectionRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		tpl  func(*Template)
		bank func(*BankAccount) *BankAccount
		want string
	}{
		"no account":                {bank: func(*BankAccount) *BankAccount { return nil }, want: "REFERENCE_INVALID at /facts/bank"},
		"an account in EUR":         {bank: func(b *BankAccount) *BankAccount { b.Currency = "EUR"; return b }, want: "REFERENCE_INVALID at /facts/bank"},
		"an account without a BIC":  {bank: func(b *BankAccount) *BankAccount { b.BIC = ""; return b }, want: "REFERENCE_INVALID at /facts/bank"},
		"an account of nobody":      {bank: func(b *BankAccount) *BankAccount { b.HolderName = " "; return b }, want: "REFERENCE_INVALID at /facts/bank"},
		"the section left out":      {tpl: func(t *Template) { t.Sections = RequiredSections(t.DocumentKind) }, want: "REFERENCE_INVALID at /template/sections/9"},
		"the section in 0.1.0":      {tpl: func(t *Template) { t.RendererVersion = RendererVersion }, want: "REFERENCE_INVALID at /template/sections/8"},
		"a renderer nobody has yet": {tpl: func(t *Template) { t.RendererVersion = "order-text/0.3.0" }, want: "DEPENDENCY_NOT_SUPPORTED at /template/renderer_version"},
	} {
		tpl, f := paid(invoiceTemplate()), facts(KindProformaInvoice)
		f.Bank = account()
		if c.tpl != nil {
			c.tpl(&tpl)
		}
		if c.bank != nil {
			f.Bank = c.bank(f.Bank)
		}
		if _, err := Prepare(revisionOne(), tpl, f, generatedAt); code(err) != c.want {
			t.Errorf("%s: %s, want %s", name, code(err), c.want)
		}
	}
}
