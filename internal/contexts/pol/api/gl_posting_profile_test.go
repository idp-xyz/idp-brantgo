package api

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The kind gl_posting_profile (WBS S7-08): the target system, the book currency, the time zone and the
// voucher word, an account for each posting role once with dimensions the role can take, one for a fee
// category and one for a bank account.
func TestGLPostingProfileContract(t *testing.T) {
	for _, c := range []struct {
		edit func(*GLPostingProfile)
		want string
	}{
		{func(*GLPostingProfile) {}, "OK"},
		{func(p *GLPostingProfile) { p.ChargeExpenses, p.BankAccounts = nil, nil }, "OK"},
		{func(p *GLPostingProfile) { p.TargetSystem = LedgerStandard }, "OK"},
		{func(p *GLPostingProfile) { p.TargetSystem = "sap" }, "SCHEMA_INVALID /args/data/target_system"},
		{func(p *GLPostingProfile) { p.Name = "" }, "SCHEMA_INVALID /args/data/name"},
		{func(p *GLPostingProfile) { p.BookCurrency = "cny" }, "SCHEMA_INVALID /args/data/book_currency"},
		{func(p *GLPostingProfile) { p.TimeZone = "" }, "SCHEMA_INVALID /args/data/time_zone"},
		{func(p *GLPostingProfile) { p.VoucherWord = " " }, "SCHEMA_INVALID /args/data/voucher_word"},
		{func(p *GLPostingProfile) { p.VoucherWord = "一二三四五六七八九十一" }, "SCHEMA_INVALID /args/data/voucher_word"},
		{func(p *GLPostingProfile) { p.Accounts = nil }, "SCHEMA_INVALID /args/data/accounts"},
		{func(p *GLPostingProfile) { p.Accounts[1].Role = "bank" }, "SCHEMA_INVALID /args/data/accounts/1/role"},
		{func(p *GLPostingProfile) { p.Accounts[1].Role = PostingReceivable }, "SCHEMA_INVALID /args/data/accounts/1/role"},
		{func(p *GLPostingProfile) { p.Accounts[1].Code = "=1122" }, "SCHEMA_INVALID /args/data/accounts/1/code"},
		{func(p *GLPostingProfile) { p.Accounts[1].Code = "" }, "SCHEMA_INVALID /args/data/accounts/1/code"},
		{func(p *GLPostingProfile) { p.Accounts[1].Dimensions = []string{AuxiliarySupplier} }, "SCHEMA_INVALID /args/data/accounts/1/dimensions"},
		{func(p *GLPostingProfile) { p.Accounts[0].Dimensions = []string{AuxiliaryOrder, AuxiliaryOrder} },
			"SCHEMA_INVALID /args/data/accounts/0/dimensions"},
		{func(p *GLPostingProfile) { p.ChargeExpenses[0].FeeCategoryID = "" }, "SCHEMA_INVALID /args/data/charge_expenses/0/fee_category_id"},
		{func(p *GLPostingProfile) { p.ChargeExpenses = append(p.ChargeExpenses, p.ChargeExpenses[0]) },
			"SCHEMA_INVALID /args/data/charge_expenses/1/fee_category_id"},
		{func(p *GLPostingProfile) { p.ChargeExpenses[0].Dimensions = []string{AuxiliaryCustomer} },
			"SCHEMA_INVALID /args/data/charge_expenses/0/dimensions"},
		{func(p *GLPostingProfile) { p.BankAccounts = append(p.BankAccounts, p.BankAccounts[0]) },
			"SCHEMA_INVALID /args/data/bank_accounts/1/bank_account_id"},
		{func(p *GLPostingProfile) { p.BankAccounts[0].Code = "10 02" }, "SCHEMA_INVALID /args/data/bank_accounts/0/code"},
		{func(p *GLPostingProfile) { p.BankAccounts = make([]LedgerBankAccount, MaxPostingOverrides+1) }, "SCHEMA_INVALID /args/data/bank_accounts"},
	} {
		d := valid()[KindGLPostingProfile]
		p := *d.GLPostingProfile
		p.Accounts = slices.Clone(p.Accounts)
		p.ChargeExpenses, p.BankAccounts = slices.Clone(p.ChargeExpenses), slices.Clone(p.BankAccounts)
		c.edit(&p)
		d.GLPostingProfile = &p
		if got := code(save(KindGLPostingProfile, d).Validate()); got != c.want {
			t.Errorf("%+v: %s, want %s", p, got, c.want)
		}
	}
	if !KindKnown(KindGLPostingProfile) || !KindImplemented(KindGLPostingProfile) {
		t.Fatal("gl_posting_profile is a kind POL accepts")
	}
	// The role templates name no publisher of posting profiles: the rule of the general kinds applies.
	if PublishCapability(KindGLPostingProfile) != PermissionAdministerConfigs {
		t.Fatal(PublishCapability(KindGLPostingProfile))
	}
}

// The closed sets the contract document states for a profile are the ones POL accepts.
func TestGLPostingProfileStatesItsClosedSets(t *testing.T) {
	enum := func(v any, member string) []string {
		f, _ := reflect.TypeOf(v).FieldByName(member)
		return strings.Split(f.Tag.Get("enum"), ",")
	}
	if got := enum(GLPostingProfile{}, "TargetSystem"); !slices.Equal(got, ledgers) {
		t.Errorf("target systems %v, want %v", got, ledgers)
	}
	var roles []string
	for _, r := range PostingRoles() {
		roles = append(roles, r.Role)
	}
	if got := enum(PostingAccount{}, "Role"); !slices.Equal(got, roles) {
		t.Errorf("posting roles %v, want %v", got, roles)
	}
}

// A rate that states vouchers in the book currency has its own purpose, and no calculation snapshot is
// captured for it.
func TestGLBookingIsARatePurpose(t *testing.T) {
	d := valid()[KindFXRate]
	x := *d.FXRate
	x.Purpose = PurposeGLBooking
	d.FXRate = &x
	if got := code(save(KindFXRate, d).Validate()); got != "OK" {
		t.Fatal(got)
	}
	if slices.Contains(snapshotPurposes, PurposeGLBooking) {
		t.Fatal("gl_booking is not a snapshot purpose")
	}
}
