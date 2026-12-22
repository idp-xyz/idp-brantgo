package config

import (
	"slices"
	"testing"
	"time"
)

func postingProfile(edit ...func(*GLPostingProfile)) Content {
	p := &GLPostingProfile{Name: "Kingdee mapping", TargetSystem: "kingdee", BookCurrency: "CNY", TimeZone: "Asia/Shanghai", VoucherWord: "记",
		Accounts: []PostingAccount{{Role: "receivable", Code: "1122", Dimensions: []string{"customer", "order"}},
			{Role: "credit_notes", Code: "1122", Dimensions: []string{"order", "customer"}}, {Role: "bank_charges", Code: "6603.02"}},
		ChargeExpenses: []ChargeExpenseAccount{{FeeCategoryID: "fee.freight", Code: "6601.05"}},
		BankAccounts:   []LedgerBankAccount{{BankAccountID: "bank.usd", Code: "1002.02"}}}
	for _, e := range edit {
		e(p)
	}
	return Content{Kind: KindGLPostingProfile, ValidFrom: g4aFrom, GLPostingProfile: p}
}

// postingFacts are the configurations postingProfile names, in force; the bank account is owner's.
func postingFacts(owner string) Facts {
	inForce := func(c Content) Fact { return Fact{Rev: &Revision{Status: Active, Content: c}} }
	return Facts{Company: "company.1", Configs: map[Target]Fact{
		{Kind: KindCurrency, ID: "CNY"}:            inForce(currency("CNY", 2, "yuan")),
		{Kind: KindFeeCategory, ID: "fee.freight"}: inForce(Content{Kind: KindFeeCategory, FeeCategory: &FeeCategory{Name: "freight"}}),
		{Kind: KindBankAccount, ID: "bank.usd"}: inForce(Content{Kind: KindBankAccount,
			BankAccount: &BankAccount{OwnerKind: owner, OwnerID: "company.1", Currency: "USD"}})}}
}

// A posting profile (WBS S7-08) names a time zone that exists, gives an account code one set of
// dimensions wherever it names it, and maps configured fee categories and the company's own bank
// accounts.
func TestPostingProfileContent(t *testing.T) {
	missing := postingFacts(OwnerCompany)
	delete(missing.Configs, Target{Kind: KindFeeCategory, ID: "fee.freight"})
	for _, c := range []struct {
		content Content
		facts   Facts
		want    string
	}{
		{postingProfile(), postingFacts(OwnerCompany), "OK"},
		{postingProfile(func(p *GLPostingProfile) { p.TimeZone = "Asia/Nowhere" }), postingFacts(OwnerCompany), "INVALID_KNOWN_VALUE /args/data/time_zone"},
		{postingProfile(func(p *GLPostingProfile) { p.Accounts[1].Dimensions = []string{"customer"} }), postingFacts(OwnerCompany),
			"INVALID_KNOWN_VALUE /args/data/accounts/1/dimensions"},
		{postingProfile(func(p *GLPostingProfile) { p.ChargeExpenses[0].Code = "1122" }), postingFacts(OwnerCompany),
			"INVALID_KNOWN_VALUE /args/data/charge_expenses/0/dimensions"},
		{postingProfile(func(p *GLPostingProfile) { p.BankAccounts[0].Code = "1122" }), postingFacts(OwnerCompany),
			"INVALID_KNOWN_VALUE /args/data/bank_accounts/0/code"},
		{postingProfile(), missing, "REFERENCE_INVALID /args/data/charge_expenses/0/fee_category_id"},
		{postingProfile(), postingFacts(OwnerParty), "REFERENCE_INVALID /args/data/bank_accounts/0/bank_account_id"},
	} {
		got := code(Validate("ledger.kingdee", c.content))
		if got == "OK" {
			got = code(CheckReferences("ledger.kingdee", c.content, c.facts))
		}
		if got != c.want {
			t.Errorf("%+v: %s, want %s", *c.content.GLPostingProfile, got, c.want)
		}
	}
	c := postingProfile()
	raw, err := c.DataJSON()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"Kingdee mapping","target_system":"kingdee","book_currency":"CNY","time_zone":"Asia/Shanghai","voucher_word":"记",` +
		`"accounts":[{"role":"receivable","code":"1122","dimensions":["customer","order"]},{"role":"credit_notes","code":"1122",` +
		`"dimensions":["order","customer"]},{"role":"bank_charges","code":"6603.02"}],"charge_expenses":[{"fee_category_id":"fee.freight",` +
		`"code":"6601.05"}],"bank_accounts":[{"bank_account_id":"bank.usd","code":"1002.02"}]}`; string(raw) != want {
		t.Fatalf("stores %s", raw)
	}
	back := Content{Kind: KindGLPostingProfile, ValidFrom: g4aFrom}
	if err = back.DecodeData(raw); err != nil || back.GLPostingProfile.BankAccounts[0] != c.GLPostingProfile.BankAccounts[0] ||
		!slices.Equal(back.GLPostingProfile.Accounts[0].Dimensions, []string{"customer", "order"}) {
		t.Fatalf("%s reads back as %+v (%v)", raw, back.GLPostingProfile, err)
	}
}

// A posting profile stays the mapping of one ledger: a later revision may move an account, never the
// target system or the book currency.
func TestPostingProfileKeepsItsLedger(t *testing.T) {
	next := func(edit func(*GLPostingProfile)) error {
		r := New(KindGLPostingProfile, "ledger.kingdee")
		facts := postingFacts(OwnerCompany)
		facts.Configs[Target{Kind: KindCurrency, ID: "USD"}] = Fact{Rev: &Revision{Status: Active, Content: currency("USD", 2, "dollar")}}
		mustSave(t, r, postingProfile(), editor, 1, g4aFrom)
		if _, err := r.Publish(1, facts, reviewer, 1, []string{"evidence"}, g4aFrom.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		mustSave(t, r, postingProfile(edit), editor, 1, g4aFrom.Add(2*time.Hour))
		_, err := r.Publish(2, facts, reviewer, 1, []string{"evidence"}, g4aFrom.Add(3*time.Hour))
		return err
	}
	if got := code(next(func(p *GLPostingProfile) { p.Accounts[2].Code = "6603.03" })); got != "OK" {
		t.Fatal(got)
	}
	for _, edit := range []func(*GLPostingProfile){func(p *GLPostingProfile) { p.TargetSystem = "yonyou" },
		func(p *GLPostingProfile) { p.BookCurrency = "USD" }} {
		if got := code(next(edit)); got != "IMMUTABLE_DEFINITION /args/revision" {
			t.Fatal(got)
		}
	}
}
