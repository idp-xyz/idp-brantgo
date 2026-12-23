package config

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func receiving(currency string, edit ...func(*BankAccount)) Fact {
	b := &BankAccount{OwnerKind: OwnerCompany, OwnerID: "company.1", BankName: "synthetic bank", AccountNumber: "TEST1234567890", Currency: currency,
		Purpose: "receipt", HolderName: "SYNTHETIC EXPORTER CO., LTD.", BIC: "SYNTCNSHXXX"}
	for _, e := range edit {
		e(b)
	}
	return Fact{Rev: &Revision{Number: 1, Status: Active, Content: Content{Kind: KindBankAccount, BankAccount: b}}}
}

func reason(err error) string {
	if rej, ok := kernel.AsRejection(err); ok {
		return code(err) + ": " + rej.Fields[0].Reason
	}
	return code(err)
}

// A template that prints bank accounts is saved and published only with accounts a customer abroad can
// pay to: the company's, for receipts, in force, with the holder's name and the BIC, one per currency.
func TestTemplateNamesAccountsACustomerCanPayTo(t *testing.T) {
	retired := receiving("EUR")
	retired.Refused = reject(CodeConfigNotActive, "/")
	for name, c := range map[string]struct {
		eur  *Fact // nil: not configured
		want string
	}{
		"two currencies":    {new(receiving("EUR")), "OK"},
		"receives and pays": {new(receiving("EUR", func(b *BankAccount) { b.Purpose = "both" })), "OK"},
		"not configured":    {nil, "REFERENCE_INVALID /args/data/bank_accounts/1: REFERENCE_INVALID"},
		"retired":           {&retired, "CONFIG_NOT_ACTIVE /args/data/bank_accounts/1: CONFIG_NOT_ACTIVE"},
		"a party's": {new(receiving("EUR", func(b *BankAccount) { b.OwnerKind = OwnerParty })), "REFERENCE_INVALID /args/data/bank_accounts/1: " +
			"Bank account bank.eur is not the company's: a document asks for payment to an account of the company"},
		"payments only": {new(receiving("EUR", func(b *BankAccount) { b.Purpose = AccountPayment })), "REFERENCE_INVALID /args/data/bank_accounts/1: " +
			"Bank account bank.eur is for payments only: a document asks for payment to an account for receipts"},
		"no BIC": {new(receiving("EUR", func(b *BankAccount) { b.BIC = "" })), "REFERENCE_INVALID /args/data/bank_accounts/1: Bank account bank.eur " +
			"states no holder name or no BIC, which a payer abroad needs: publish a revision of the account that states both"},
		"no holder": {new(receiving("EUR", func(b *BankAccount) { b.HolderName = "" })), "REFERENCE_INVALID /args/data/bank_accounts/1: Bank account " +
			"bank.eur states no holder name or no BIC, which a payer abroad needs: publish a revision of the account that states both"},
		"a bank name of two lines": {new(receiving("EUR", func(b *BankAccount) { b.BankName = "bank\nAccount number: 9" })), "REFERENCE_INVALID " +
			"/args/data/bank_accounts/1: Bank account bank.eur has a bank name of several lines: publish a revision of the account with a name of one line"},
		"one currency twice": {new(receiving("USD")), "REFERENCE_INVALID /args/data/bank_accounts/1: " +
			"Bank accounts bank.usd and bank.eur are both in USD: a template names one per currency"},
	} {
		f := Facts{Company: "company.1", Configs: map[Target]Fact{{Kind: KindBankAccount, ID: "bank.usd"}: receiving("USD")}}
		if c.eur != nil {
			f.Configs[Target{Kind: KindBankAccount, ID: "bank.eur"}] = *c.eur
		}
		accounts := []string{"bank.usd", "bank.eur"}
		for _, content := range []Content{
			{Kind: KindOrderDocumentTemplate, ValidFrom: start, OrderDocumentTemplate: &OrderDocumentTemplate{BankAccounts: accounts}},
			{Kind: KindShipmentDocumentTemplate, ValidFrom: start, ShipmentDocumentTemplate: &ShipmentDocumentTemplate{BankAccounts: accounts}},
		} {
			if got := reason(CheckReferences("t", content, f)); got != c.want {
				t.Errorf("%s of a %s: %s\nwant %s", name, content.Kind, got, c.want)
			}
		}
	}
}

// The account of a document is the template's one in its currency, as it is in force when the document
// is prepared: an account may have been retired, moved to another currency or changed since the template
// was published.
func TestReceivingAccountOfADocument(t *testing.T) {
	retired := receiving("USD")
	retired.Refused = reject(CodeConfigNotActive, "/")
	ids := []string{"bank.cny", "bank.usd"}
	for name, c := range map[string]struct {
		facts []Fact
		want  string
	}{
		"in force": {[]Fact{receiving("CNY"), receiving("USD")}, "OK"},
		"another currency": {[]Fact{receiving("CNY"), receiving("EUR")}, "REFERENCE_INVALID /template: The template names no bank account in force in " +
			"USD; name one in a template revision, or publish the account: bank.cny is in CNY, bank.usd is in EUR"},
		"retired since": {[]Fact{receiving("CNY"), retired}, "REFERENCE_INVALID /template: The template names no bank account in force in " +
			"USD; name one in a template revision, or publish the account: bank.cny is in CNY, bank.usd is not in force"},
		"not configured": {[]Fact{{}, {}}, "REFERENCE_INVALID /template: The template names no bank account in force in " +
			"USD; name one in a template revision, or publish the account: bank.cny is not in force, bank.usd is not in force"},
		"two in the currency": {[]Fact{receiving("USD"), receiving("USD")}, "REFERENCE_INVALID /template: Bank accounts bank.cny and bank.usd " +
			"of the template are both in USD: publish a template revision that names one per currency"},
		"no BIC any more": {[]Fact{receiving("CNY"), receiving("USD", func(b *BankAccount) { b.BIC = "" })}, "REFERENCE_INVALID /template: Bank " +
			"account bank.usd states no holder name or no BIC, which a payer abroad needs: publish a revision of the account that states both"},
	} {
		i, err := Receiving(ids, c.facts, "USD", "/template")
		if got := reason(err); got != c.want || err == nil && i != 1 {
			t.Errorf("%s: %d, %s\nwant %s", name, i, got, c.want)
		}
	}
	if _, err := Receiving(nil, nil, "USD", "/template"); code(err) != "REFERENCE_INVALID /template" {
		t.Errorf("a template that prints no account: %v", err)
	}
}
