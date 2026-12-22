package api

import (
	"regexp"
	"slices"
	"strconv"
)

// The systems a gl_posting_profile maps accounts of: the company's external general ledger. A ledger
// that is neither Kingdee nor Yonyou takes STL's standard files.
const (
	LedgerStandard = "standard"
	LedgerKingdee  = "kingdee" // 金蝶
	LedgerYonyou   = "yonyou"  // 用友
)

// Posting roles: what an account of the ledger is for in STL's posting rules, which state which fact
// debits and credits which role (STL domain package glexport; WBS S7-08).
const (
	PostingReceivable         = "receivable"          // 应收账款
	PostingPayable            = "payable"             // 应付账款: what purchase statements owe suppliers
	PostingCustomerAdvances   = "customer_advances"   // 预收账款: received and not applied to a receivable
	PostingSupplierAdvances   = "supplier_advances"   // 预付账款: paid and not applied to a payable or a charge
	PostingRevenue            = "revenue"             // 主营业务收入
	PostingOutputTax          = "output_tax"          // 销项税额
	PostingPurchases          = "purchases"           // 商品采购
	PostingInputTax           = "input_tax"           // 进项税额
	PostingSalesAllowances    = "sales_allowances"    // 销售折让与退回
	PostingCreditNotes        = "credit_notes"        // confirmed credit notes not applied yet
	PostingBankCharges        = "bank_charges"        // 银行手续费
	PostingCustomerDiscounts  = "customer_discounts"  // receipt differences borne as a discount
	PostingUnverifiedReceipts = "unverified_receipts" // non-goods receipts waiting for verification
	PostingCurrencyClearing   = "currency_clearing"   // 外币兑换: between the two currencies of one fact
	PostingExchangeDifference = "exchange_difference" // 汇兑损益
	PostingChargesPayable     = "charges_payable"     // 应付费用: what confirmed charges owe their source
	PostingChargeExpense      = "charge_expense"      // charges whose fee category has no account of its own
	PostingRechargedCharges   = "recharged_charges"   // 代垫费用: charges advanced for the buyer
)

// Auxiliary dimensions (辅助核算) an account takes on each of its lines: the customer or the supplier
// (a PTY party) and the order.
const (
	AuxiliaryCustomer = "customer"
	AuxiliarySupplier = "supplier"
	AuxiliaryOrder    = "order"
)

// PostingRole is a posting role with the auxiliary dimensions its facts can state. An account takes a
// dimension only in a role that has it.
type PostingRole struct {
	Role       string
	Dimensions []string
}

var (
	ledgers      = []string{LedgerStandard, LedgerKingdee, LedgerYonyou}
	postingRoles = []PostingRole{
		{PostingReceivable, []string{AuxiliaryCustomer, AuxiliaryOrder}},
		{PostingPayable, []string{AuxiliarySupplier}},
		{PostingCustomerAdvances, []string{AuxiliaryCustomer}},
		{PostingSupplierAdvances, []string{AuxiliarySupplier}},
		{PostingRevenue, []string{AuxiliaryCustomer, AuxiliaryOrder}},
		{PostingOutputTax, []string{AuxiliaryCustomer, AuxiliaryOrder}},
		{PostingPurchases, []string{AuxiliarySupplier, AuxiliaryOrder}},
		{PostingInputTax, []string{AuxiliarySupplier, AuxiliaryOrder}},
		{PostingSalesAllowances, []string{AuxiliaryCustomer, AuxiliaryOrder}},
		{PostingCreditNotes, []string{AuxiliaryCustomer, AuxiliaryOrder}},
		{PostingBankCharges, nil},
		{PostingCustomerDiscounts, []string{AuxiliaryCustomer}},
		{PostingUnverifiedReceipts, []string{AuxiliaryCustomer}},
		{PostingCurrencyClearing, nil},
		{PostingExchangeDifference, []string{AuxiliaryCustomer, AuxiliaryOrder}},
		{PostingChargesPayable, []string{AuxiliarySupplier}},
		{PostingChargeExpense, []string{AuxiliarySupplier, AuxiliaryOrder}},
		{PostingRechargedCharges, []string{AuxiliarySupplier, AuxiliaryOrder}},
	}
	accountCode = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,39}$`)
)

// PostingRoles returns the posting roles, each with the dimensions it can take.
func PostingRoles() []PostingRole { return slices.Clone(postingRoles) }

// Limits of a posting profile.
const (
	// MaxPostingOverrides bounds the fee categories and the bank accounts a profile maps.
	MaxPostingOverrides = 100
	maxVoucherWord      = 10
)

// GLPostingProfile is the kind gl_posting_profile (科目映射, WBS S7-08): how STL's facts become posting
// instructions (过账指令) for the company's external general ledger. Brant is not the statutory ledger:
// STL exports the instructions in batches, the company's accountant imports them and reports the
// ledger's voucher numbers back (Context Map R33 POL->STL).
//
// TargetSystem is the ledger the account codes are of, BookCurrency its book currency (记账本位币),
// TimeZone the IANA time zone in which an instant is a voucher date, VoucherWord the voucher type word
// (凭证字) of every voucher. Accounts gives each posting role its account; a role the profile leaves out
// has none, and STL refuses a batch that needs it: an account is never guessed. ChargeExpenses gives a
// fee category its own expense account in place of role charge_expense, BankAccounts gives each POL
// bank_account of the company the ledger's account of it. An account is one account of the ledger, so a
// code named twice takes the same dimensions each time.
//
// A profile stays the mapping of one ledger: its target system and book currency are its definition
// (IMMUTABLE_DEFINITION), so a voucher and the voucher that reverses it later are in one book. Life
// cycle, publication by a second person, ConfigRef v1 and ConfigGuard v1 are those of every kind.
// Whether an account code exists in the ledger is not verified here.
type GLPostingProfile struct {
	Name           string
	TargetSystem   string `enum:"standard,kingdee,yonyou"`
	BookCurrency   string // currency code, configured and in force
	TimeZone       string // such as Asia/Shanghai
	VoucherWord    string // 1–10 characters, such as 记
	Accounts       []PostingAccount
	ChargeExpenses []ChargeExpenseAccount // at most MaxPostingOverrides
	BankAccounts   []LedgerBankAccount    // at most MaxPostingOverrides
}

// PostingAccount is the account of one posting role: its code in the ledger and the auxiliary
// dimensions it takes, among those of the role.
type PostingAccount struct {
	Role       string   `enum:"receivable,payable,customer_advances,supplier_advances,revenue,output_tax,purchases,input_tax,sales_allowances,credit_notes,bank_charges,customer_discounts,unverified_receipts,currency_clearing,exchange_difference,charges_payable,charge_expense,recharged_charges"`
	Code       string   // ^[0-9A-Za-z][0-9A-Za-z._-]{0,39}$
	Dimensions []string `enum:"customer,supplier,order"`
}

// ChargeExpenseAccount is the expense account of the charges of one fee category, with the dimensions
// it takes among those of role charge_expense.
type ChargeExpenseAccount struct {
	FeeCategoryID string // a fee_category's config_id
	Code          string
	Dimensions    []string `enum:"customer,supplier,order"`
}

// LedgerBankAccount is the ledger's account of one of the company's bank accounts.
type LedgerBankAccount struct {
	BankAccountID string // a bank_account's config_id
	Code          string
}

func (p *GLPostingProfile) validate() error {
	if err := first(field{"name", name(p.Name)}, field{"target_system", slices.Contains(ledgers, p.TargetSystem)},
		field{"book_currency", currencyCode(p.BookCurrency)}, field{"time_zone", text(p.TimeZone, maxTimeZoneCharacters)},
		field{"voucher_word", nonBlank(p.VoucherWord, maxVoucherWord)}, field{"accounts", len(p.Accounts) >= 1 && len(p.Accounts) <= len(postingRoles)},
		field{"charge_expenses", len(p.ChargeExpenses) <= MaxPostingOverrides}, field{"bank_accounts", len(p.BankAccounts) <= MaxPostingOverrides}); err != nil {
		return err
	}
	seen := map[string]bool{}
	named := func(id string) bool { // named once
		again := seen[id]
		seen[id] = true
		return !again
	}
	for i, a := range p.Accounts {
		at := "accounts/" + strconv.Itoa(i)
		dims, known := postingDimensions(a.Role)
		if err := first(field{at + "/role", known && named("role/"+a.Role)}, field{at + "/code", accountCode.MatchString(a.Code)},
			field{at + "/dimensions", among(a.Dimensions, dims)}); err != nil {
			return err
		}
	}
	expense, _ := postingDimensions(PostingChargeExpense)
	for i, a := range p.ChargeExpenses {
		at := "charge_expenses/" + strconv.Itoa(i)
		if err := first(field{at + "/fee_category_id", ValidConfigID(a.FeeCategoryID) && named("fee/"+a.FeeCategoryID)},
			field{at + "/code", accountCode.MatchString(a.Code)}, field{at + "/dimensions", among(a.Dimensions, expense)}); err != nil {
			return err
		}
	}
	for i, a := range p.BankAccounts {
		at := "bank_accounts/" + strconv.Itoa(i)
		if err := first(field{at + "/bank_account_id", ValidConfigID(a.BankAccountID) && named("bank/"+a.BankAccountID)},
			field{at + "/code", accountCode.MatchString(a.Code)}); err != nil {
			return err
		}
	}
	return nil
}

// postingDimensions returns the dimensions role can take and whether role is a posting role.
func postingDimensions(role string) ([]string, bool) {
	for _, r := range postingRoles {
		if r.Role == role {
			return r.Dimensions, true
		}
	}
	return nil, false
}

// among reports whether list names only members of allowed, each once.
func among(list, allowed []string) bool {
	for i, s := range list {
		if !slices.Contains(allowed, s) || slices.Index(list, s) != i {
			return false
		}
	}
	return true
}
