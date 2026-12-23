package shipmentdocumentset

import (
	"slices"
	"strings"
	"testing"
)

func receiving(ts []Template) []Bank {
	out := make([]Bank, len(ts))
	for i := range ts {
		out[i] = Bank{Ref: Ref{Kind: "bank_account", ID: "bank.usd", Revision: 3}, Hash: strings.Repeat("e", 64), HolderName: "SYNTHETIC EXPORTER CO., LTD.",
			BankName: "SYNTHETIC BANK, SHANGHAI BRANCH", BankAddress: "1 Synthetic Road, Shanghai, China", BIC: "SYNTCNSHXXX",
			AccountNumber: "TEST 1234 5678 90", Currency: "USD", IntermediaryBankName: "SYNTHETIC BANK, NEW YORK", IntermediaryBIC: "SYNTUS33"}
	}
	return out
}

// paid is the invoice request of the fixture with templates of shipment-text/0.2.0, the section bank
// after the terms.
func paid() Request {
	req := request(KindCommercialInvoice)
	for i := range req.Templates {
		t := &req.Templates[i]
		t.RendererVersion = RendererVersion020
		t.Sections = slices.Insert(slices.Clone(t.Sections), slices.Index(t.Sections, "terms")+1, sectionBank)
	}
	return req
}

func invoiced(t *testing.T, req Request, up Upstream) *Document {
	t.Helper()
	d, err := Prepare(NewSet("docs.1", fixtureShipment(), "", act()), req, fixtureFacts(), up, act())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The section in both languages as render.go lays it out, written by hand.
var bankSections = map[string]string{
	LanguageEn: `Bank details for payment by bank transfer:
Beneficiary: SYNTHETIC EXPORTER CO., LTD.
Bank: SYNTHETIC BANK, SHANGHAI BRANCH
Bank address: 1 Synthetic Road, Shanghai, China
SWIFT/BIC: SYNTCNSHXXX
Account number: TEST 1234 5678 90
Currency: USD
Intermediary bank: SYNTHETIC BANK, NEW YORK | SWIFT/BIC: SYNTUS33
Bank account record: bank.usd r3`,
	LanguageZhCN: `汇款收款账户：
收款人：SYNTHETIC EXPORTER CO., LTD.
开户行：SYNTHETIC BANK, SHANGHAI BRANCH
开户行地址：1 Synthetic Road, Shanghai, China
SWIFT/BIC：SYNTCNSHXXX
账号：TEST 1234 5678 90
币种：USD
中间行：SYNTHETIC BANK, NEW YORK | SWIFT/BIC：SYNTUS33
账户档案：bank.usd r3`,
}

// An invoice of shipment-text/0.2.0 says where to pay in both languages, keeps the account in its
// content, and is otherwise one of 0.1.0 byte for byte. The contents of 0.1.0 hash as they did before
// there was a bank in them (the hashes are those of the code of 80f00f07, computed there).
func TestInvoicesSayWhereToPay(t *testing.T) {
	plain := invoiced(t, request(KindCommercialInvoice), fixtureUpstream("CI-2026-00001"))
	packing := invoiced(t, request(KindPackingList), fixtureUpstream("PL-2026-00001"))
	if plain.ContentSHA256 != "995020b3ef3f5827fba54b0fc6949987365a6d1eeff61f388e5e211b1004bb04" || packing.ContentSHA256 != "bf5fa3e50e6c1ec749f08182fd4d5685cb2cb9551b1f5394b966bd442b6538f4" ||
		plain.RendererVersion != "shipment-text/0.1.0" {
		t.Fatalf("0.1.0: %s, content %s and %s", plain.RendererVersion, plain.ContentSHA256, packing.ContentSHA256)
	}
	up := fixtureUpstream("CI-2026-00001")
	up.Banks = receiving(paid().Templates)
	d := invoiced(t, paid(), up)
	for language, want := range bankSections {
		got := string(d.Rendition(language).Content)
		if strings.Replace(got, want+"\n\n", "", 1) != string(plain.Rendition(language).Content) {
			t.Errorf("%s:\n%s", language, got)
		}
	}
	b := d.Content.Bank
	if d.RendererVersion != "shipment-text/0.2.0" || b == nil || b.BankAccountID != "bank.usd" || b.BankAccountRevision != 3 ||
		b.ContentHash != strings.Repeat("e", 64) || b.AccountNumber != "TEST 1234 5678 90" || d.ContentSHA256 == plain.ContentSHA256 {
		t.Errorf("%s, %+v", d.RendererVersion, b)
	}
}

// The payment terms decide what the section says: a stage by a letter of credit or a collection is not
// paid to the account, and when every stage is, no transfer is asked for and no account needed.
func TestPaymentTermsDecideWhatTheInvoiceSaysOfTheBank(t *testing.T) {
	up := fixtureUpstream("CI-2026-00001")
	up.Banks = receiving(paid().Templates)
	up.Order.Stages[1].Instrument = "letter_of_credit"
	d := invoiced(t, paid(), up)
	for language, want := range map[string]string{
		LanguageEn:   "\nPaid to this account: P1 (30%)\nNot paid to this account: P2 (70%, letter of credit)\n\n",
		LanguageZhCN: "\n汇入本账户：P1（30%）\n不汇入本账户：P2（70%，信用证）\n\n",
	} {
		if text := string(d.Rendition(language).Content); !strings.Contains(text, bankSections[language]+want) {
			t.Errorf("a deposit by transfer and a balance by letter of credit, %s:\n%s", language, text)
		}
	}
	up.Banks = nil
	up.Order.Stages[0].Instrument = "documents_against_payment"
	if PrintsAccount(paid(), up.Order) {
		t.Error("nothing is paid by transfer")
	}
	d = invoiced(t, paid(), up)
	for language, want := range map[string]string{
		LanguageEn: "\n\nBank details: this document asks for no bank transfer.\nPaid through the banks: P1 (30%, documents against payment); " +
			"P2 (70%, letter of credit)\n\n",
		LanguageZhCN: "\n\n收款账户：本单据不要求汇款。\n经银行办理：P1（30%，付款交单）；P2（70%，信用证）\n\n",
	} {
		if text := string(d.Rendition(language).Content); d.Content.Bank != nil || strings.Contains(text, "SWIFT") || !strings.Contains(text, want) {
			t.Errorf("nothing by transfer, %s:\n%s", language, text)
		}
	}
}

func TestInvoiceBankRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		req  func(*Request)
		up   func(*Upstream)
		want string
	}{
		"no account": {up: func(u *Upstream) { u.Banks = nil }, want: "REFERENCE_INVALID /args/templates"},
		"an account in EUR": {up: func(u *Upstream) { u.Banks[0].Currency, u.Banks[1].Currency = "EUR", "EUR" },
			want: "REFERENCE_INVALID /args/templates/0"},
		"the languages name two accounts": {up: func(u *Upstream) { u.Banks[1].Ref.ID = "bank.usd2" }, want: "REFERENCE_INVALID /args/templates/1"},
		"one language says where to pay, one does not": {req: func(r *Request) { r.Templates[1] = request(KindCommercialInvoice).Templates[1] },
			want: "REFERENCE_INVALID /args/templates/1"},
		"the section left out": {req: func(r *Request) { r.Templates[0].Sections = ciSections }, want: "REFERENCE_INVALID /args/templates/0"},
		"the section in 0.1.0": {req: func(r *Request) {
			r.Templates[0].RendererVersion, r.Templates[1].RendererVersion = RendererVersion, RendererVersion
		}, want: "REFERENCE_INVALID /args/templates/0"},
		"a packing list": {req: func(r *Request) {
			*r = request(KindPackingList)
			r.Templates[0].RendererVersion = RendererVersion020
		}, want: "DEPENDENCY_NOT_SUPPORTED /args/templates/0"},
	} {
		req, up := paid(), fixtureUpstream("CI-2026-00001")
		up.Banks = receiving(req.Templates)
		if c.req != nil {
			c.req(&req)
		}
		if c.up != nil {
			c.up(&up)
		}
		if _, err := Prepare(NewSet("docs.1", fixtureShipment(), "", act()), req, fixtureFacts(), up, act()); outcome(err) != c.want {
			t.Errorf("%s: %s, want %s", name, outcome(err), c.want)
		}
	}
}
