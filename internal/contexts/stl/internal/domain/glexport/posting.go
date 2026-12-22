// Package glexport holds STL's posting rules and the batch that exports their vouchers (tactical model
// STL-AGG-GLExportBatch, SM-STL-GL-EXPORT, STL-INV-016, STL-INV-017; WBS S7-08; Context Map R33, external relationship
// "外部 ERP／总账 → STL").
//
// Brant is not the statutory ledger: it exports posting instructions (过账指令), the company's accountant imports
// them, and the ledger's own voucher numbers come back. A fact of STL posts one voucher when it is recorded and the
// reverse of that voucher when it is undone. The rules state debit and credit by posting role; a POL
// gl_posting_profile gives each role its account and the auxiliary dimensions the account takes.
//
//	fact                                             debit                              credit
//	sales statement confirmed                        receivable                         revenue (net), output_tax (tax)
//	purchase statement confirmed, by order           purchases (net), input_tax (tax)   payable
//	credit note confirmed                            sales_allowances (net),            credit_notes
//	                                                 output_tax (tax)
//	payable adjustment confirmed                     payable                            purchases (net), input_tax (tax)
//	receipt recorded, what the bank credited         bank                               customer_advances
//	non-goods receipt recorded                       bank                               unverified_receipts
//	payment recorded                                 supplier_advances                  bank
//	refund, or returned remittance, of a receipt     customer_advances                  bank
//	the same of a non-goods receipt                  unverified_receipts                bank
//	returned remittance of a payment                 bank                               supplier_advances
//	conversion recorded, in the currency bought      bank, bank_charges (fee)           currency_clearing
//	conversion recorded, in the currency sold        currency_clearing                  bank (the source receipt's)
//	receipt's difference resolved as a bank charge   bank_charges                       customer_advances
//	receipt's difference resolved as a discount      customer_discounts                 customer_advances
//	receipt applied to a receivable                  customer_advances                  receivable
//	credit note applied to a receivable              credit_notes                       receivable
//	payment applied to a payable                     payable                            supplier_advances
//	payment applied to a charge                      charges_payable                    supplier_advances
//	charge confirmed                                 charge_expense, or the account     charges_payable
//	                                                 of its fee category
//	charge confirmed, recharged to the buyer         recharged_charges                  charges_payable
//
// An application between two currencies posts each side against currency_clearing in its own currency; its settlement
// FX difference is a gain when positive (debit currency_clearing, credit exchange_difference) and a loss when
// negative (the other way), in the order's analysis currency.
//
// What posts nothing: an application to a payment stage (the money stays an advance; its replacement on the
// receivable, made when the goods are settled, posts), an opening receivable, payable or prepayment (it is in the
// ledger already; what is applied to it, credited on it or paid back from it posts), the unexplained part of a
// receipt's difference, and an internal charge (it owes nobody: its cost reaches the ledger from the ledger's own
// source). What is recovered from the buyer for a recharged charge is a non-goods receipt: the accountant clears
// recharged_charges against unverified_receipts.
//
// A confirmed credit note has a role of its own, not the customer's advances, so that the ledger's advances are
// what STL's receipts have available; a company that keeps one account names it for both roles.
//
// Undone are a statement (settlement.reverse: its own voucher, and that of each confirmed credit note or payable
// adjustment of it, which stop counting with it), a fund record (fund.reverse: its own, and that of each resolution
// of its difference) and an application (application.unapply). The reverse voucher is the original in red (红字): the
// same accounts, sides and dimensions with negative amounts, in the book currency too. One form serves every target
// system: Kingdee and Yonyou both take a negative amount as a red entry (NOT VERIFIED against an import).
//
// Every voucher balances in each currency it touches, and in the book currency: the total of a currency is converted
// once, HALF_UP, and split over the lines of each side by the largest remainder.
package glexport

import (
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Sources of a posting fact.
const (
	SourceStatement   = "settlement_statement"
	SourceCreditNote  = "credit_note"
	SourceAdjustment  = "payable_adjustment"
	SourceFund        = "fund_record"
	SourceDifference  = "fund_difference" // a resolution of a receipt's difference: the fund record and its sequence
	SourceApplication = "application"
	SourceCharge      = "charge"
)

// sources orders the facts recorded at one instant: a statement comes before the applications its confirmation moved.
var sources = []string{SourceStatement, SourceCreditNote, SourceAdjustment, SourceFund, SourceDifference, SourceApplication, SourceCharge}

// Events of a posting fact.
const (
	EventRecorded = "recorded" // confirmed, recorded, resolved or applied
	EventReversed = "reversed" // the same fact undone
)

// Posting roles (POL gl_posting_profile), and RoleBank, whose account is that of the bank account the money moved on.
const (
	RoleReceivable         = "receivable"
	RolePayable            = "payable"
	RoleCustomerAdvances   = "customer_advances"
	RoleSupplierAdvances   = "supplier_advances"
	RoleRevenue            = "revenue"
	RoleOutputTax          = "output_tax"
	RolePurchases          = "purchases"
	RoleInputTax           = "input_tax"
	RoleSalesAllowances    = "sales_allowances"
	RoleCreditNotes        = "credit_notes"
	RoleBankCharges        = "bank_charges"
	RoleCustomerDiscounts  = "customer_discounts"
	RoleUnverifiedReceipts = "unverified_receipts"
	RoleCurrencyClearing   = "currency_clearing"
	RoleExchangeDifference = "exchange_difference"
	RoleChargesPayable     = "charges_payable"
	RoleChargeExpense      = "charge_expense"
	RoleRechargedCharges   = "recharged_charges"
	RoleBank               = "bank"
)

// Sides of a line.
const (
	Debit  = "debit"
	Credit = "credit"
)

// Key names one posting event of one fact. Seq is the sequence of a difference's resolution, 0 for any other fact.
type Key struct {
	Source string
	ID     string
	Seq    int
	Event  string
}

// Recorded is the event k undoes, or k itself.
func (k Key) Recorded() Key {
	k.Event = EventRecorded
	return k
}

// Fact is one fact of STL that posts a voucher. At is when STL recorded it: the batch's period and the voucher's date
// go by it. BusinessDate is the calendar date the fact states for itself (a fund record's value date, a charge's
// occurrence; "" for the others), Number its formal number ("" when it has none). A reversed fact has the Posting of
// what it undoes.
type Fact struct {
	Key          Key
	At           time.Time
	BusinessDate string
	Number       string
	Posting      Posting
}

// Posting is what a fact posts: its entries and how a voucher names it.
type Posting interface {
	entries() []entry
	summary(document string) string
}

// entry is one side of a posting before the profile gives it an account.
type entry struct {
	side     string
	role     string
	amount   kernel.Money
	customer string
	supplier string
	order    string
	bank     string // role bank: the bank account
	fee      string // role charge_expense: the fee category
}

func on(side, role string, amount kernel.Money) entry {
	return entry{side: side, role: role, amount: amount}
}

func bankOn(side, account string, amount kernel.Money) entry {
	e := on(side, RoleBank, amount)
	e.bank = account
	return e
}

func (e entry) ofCustomer(customer, order string) entry {
	e.customer, e.order = customer, order
	return e
}

func (e entry) ofSupplier(supplier, order string) entry {
	e.supplier, e.order = supplier, order
	return e
}

func sum(a, b kernel.Money) kernel.Money {
	s, err := a.Add(b)
	if err != nil {
		panic("stl: a posting's amounts in one currency: " + err.Error())
	}
	return s
}

// Sale is a confirmed sales statement: what Customer owes for Order.
type Sale struct {
	Customer, Order string
	Net, Tax        kernel.Money
}

func (p Sale) summary(document string) string { return "确认应收 " + document }

func (p Sale) entries() []entry {
	return []entry{on(Debit, RoleReceivable, sum(p.Net, p.Tax)).ofCustomer(p.Customer, p.Order),
		on(Credit, RoleRevenue, p.Net).ofCustomer(p.Customer, p.Order), on(Credit, RoleOutputTax, p.Tax).ofCustomer(p.Customer, p.Order)}
}

// Purchase is a confirmed purchase statement: what the company owes Supplier, by the order each part was bought for.
type Purchase struct {
	Supplier string
	Parts    []OrderPart
}

// OrderPart is the net and tax a purchase statement settles for one order.
type OrderPart struct {
	Order    string
	Net, Tax kernel.Money
}

func (p Purchase) summary(document string) string { return "确认应付 " + document }

func (p Purchase) entries() []entry {
	var out []entry
	for _, x := range p.Parts {
		out = append(out, on(Debit, RolePurchases, x.Net).ofSupplier(p.Supplier, x.Order), on(Debit, RoleInputTax, x.Tax).ofSupplier(p.Supplier, x.Order))
	}
	for _, x := range p.Parts {
		out = append(out, on(Credit, RolePayable, sum(x.Net, x.Tax)).ofSupplier(p.Supplier, ""))
	}
	return out
}

// CreditNote is a confirmed credit note on Customer's receivable of Order.
type CreditNote struct {
	Customer, Order string
	Net, Tax        kernel.Money
}

func (p CreditNote) summary(document string) string { return "确认贷项 " + document }

func (p CreditNote) entries() []entry {
	return []entry{on(Debit, RoleSalesAllowances, p.Net).ofCustomer(p.Customer, p.Order), on(Debit, RoleOutputTax, p.Tax).ofCustomer(p.Customer, p.Order),
		on(Credit, RoleCreditNotes, sum(p.Net, p.Tax)).ofCustomer(p.Customer, p.Order)}
}

// Adjustment is a confirmed adjustment of Supplier's payable. Order is the order of its statement, "" when the
// statement settles several: the adjustment does not say whose cost it lowers.
type Adjustment struct {
	Supplier, Order string
	Net, Tax        kernel.Money
}

func (p Adjustment) summary(document string) string { return "应付调整 " + document }

func (p Adjustment) entries() []entry {
	return []entry{on(Debit, RolePayable, sum(p.Net, p.Tax)).ofSupplier(p.Supplier, ""),
		on(Credit, RolePurchases, p.Net).ofSupplier(p.Supplier, p.Order), on(Credit, RoleInputTax, p.Tax).ofSupplier(p.Supplier, p.Order)}
}

// Movements of money: what a fund record that is no conversion is.
const (
	MoveReceipt         = "receipt"          // of a customer
	MoveNonGoods        = "non_goods"        // waiting for verification
	MovePayment         = "payment"          // to a supplier
	MoveRefund          = "refund"           // of a receipt or a non-goods receipt, out
	MoveReturnedReceipt = "returned_receipt" // a returned remittance of either, out
	MoveReturnedPayment = "returned_payment" // a returned remittance of a payment, in
)

// Movement is a fund record that is no conversion: Amount in or out of BankAccount, from or to Party. NonGoods says
// that what a refund or a returned receipt gives back was received as non-goods money.
type Movement struct {
	Kind        string
	Party       string
	BankAccount string
	NonGoods    bool
	Amount      kernel.Money
}

var movementNames = map[string]string{MoveReceipt: "收款", MoveNonGoods: "非货款收款", MovePayment: "付款", MoveRefund: "退款",
	MoveReturnedReceipt: "收款退汇", MoveReturnedPayment: "付款退汇"}

func (p Movement) summary(document string) string { return movementNames[p.Kind] + " " + document }

func (p Movement) entries() []entry {
	party := func(side string) entry {
		switch {
		case p.Kind == MovePayment || p.Kind == MoveReturnedPayment:
			return on(side, RoleSupplierAdvances, p.Amount).ofSupplier(p.Party, "")
		case p.Kind == MoveNonGoods || p.NonGoods:
			return on(side, RoleUnverifiedReceipts, p.Amount).ofCustomer(p.Party, "")
		}
		return on(side, RoleCustomerAdvances, p.Amount).ofCustomer(p.Party, "")
	}
	switch p.Kind {
	case MoveReceipt, MoveNonGoods, MoveReturnedPayment:
		return []entry{bankOn(Debit, p.BankAccount, p.Amount), party(Credit)}
	}
	return []entry{party(Debit), bankOn(Credit, p.BankAccount, p.Amount)}
}

// Conversion is an FX conversion: Sold left the source receipt's account SourceAccount, Received reached BankAccount,
// the bank kept Fee.
type Conversion struct {
	SourceAccount string
	Sold          kernel.Money
	BankAccount   string
	Received, Fee kernel.Money
}

func (p Conversion) summary(document string) string { return "外币兑换 " + document }

func (p Conversion) entries() []entry {
	return []entry{bankOn(Debit, p.BankAccount, p.Received), on(Debit, RoleBankCharges, p.Fee), on(Credit, RoleCurrencyClearing, sum(p.Received, p.Fee)),
		on(Debit, RoleCurrencyClearing, p.Sold), bankOn(Credit, p.SourceAccount, p.Sold)}
}

// Difference is a resolved part of the difference between what Customer remitted and what the bank credited: a
// discount borne by us, or a bank charge.
type Difference struct {
	Customer string
	Discount bool
	Amount   kernel.Money
}

func (p Difference) summary(document string) string {
	if p.Discount {
		return "收款差额作折让 " + document
	}
	return "收款差额作手续费 " + document
}

func (p Difference) entries() []entry {
	debit := on(Debit, RoleBankCharges, p.Amount)
	if p.Discount {
		debit = on(Debit, RoleCustomerDiscounts, p.Amount).ofCustomer(p.Customer, "")
	}
	return []entry{debit, on(Credit, RoleCustomerAdvances, p.Amount).ofCustomer(p.Customer, "")}
}

// Application is a standing application to a receivable of Customer and Order, or of a payment to Supplier's payable
// or charge. Taken is what it takes from its source — a fund record of FundParty, or a credit note —, Given what the
// target receives. Difference is the settlement FX difference (nil: none). SourceDocument and TargetDocument are the
// two documents' formal numbers or IDs.
type Application struct {
	Target         string // RoleReceivable, RolePayable or RoleChargesPayable
	CreditNote     bool
	FundParty      string
	Customer       string
	Order          string
	Supplier       string
	Taken, Given   kernel.Money
	Difference     *kernel.Money
	SourceDocument string
	TargetDocument string
}

func (p Application) summary(string) string {
	source, target := "收款 ", " 核销应收 "
	switch {
	case p.CreditNote:
		source = "贷项 "
	case p.Target == RolePayable:
		source, target = "付款 ", " 核销应付 "
	case p.Target == RoleChargesPayable:
		source, target = "付款 ", " 核销费用 "
	}
	return source + p.SourceDocument + target + p.TargetDocument
}

func (p Application) entries() []entry {
	var debit, credit entry
	switch {
	case p.Target != RoleReceivable:
		debit = on(Debit, p.Target, p.Given).ofSupplier(p.Supplier, "")
		credit = on(Credit, RoleSupplierAdvances, p.Taken).ofSupplier(p.FundParty, "")
	case p.CreditNote:
		debit = on(Debit, RoleCreditNotes, p.Taken).ofCustomer(p.Customer, p.Order)
		credit = on(Credit, RoleReceivable, p.Given).ofCustomer(p.Customer, p.Order)
	default:
		debit = on(Debit, RoleCustomerAdvances, p.Taken).ofCustomer(p.FundParty, "")
		credit = on(Credit, RoleReceivable, p.Given).ofCustomer(p.Customer, p.Order)
	}
	if p.Taken.Currency() == p.Given.Currency() {
		return []entry{debit, credit}
	}
	out := []entry{debit, on(Credit, RoleCurrencyClearing, debit.amount), on(Debit, RoleCurrencyClearing, credit.amount), credit}
	switch d := p.Difference; {
	case d == nil:
	case d.Sign() > 0:
		out = append(out, on(Debit, RoleCurrencyClearing, *d), on(Credit, RoleExchangeDifference, *d).ofCustomer(p.Customer, p.Order))
	case d.Sign() < 0:
		out = append(out, on(Debit, RoleExchangeDifference, d.Neg()).ofCustomer(p.Customer, p.Order), on(Credit, RoleCurrencyClearing, d.Neg()))
	}
	return out
}

// Charge is a confirmed charge owed to Supplier, below zero when it adjusts one down. Order is the one order it
// benefits, "" when it benefits several: its allocation, which may change, splits it. Recharged is a charge advanced
// for the buyer: a claim, not our expense.
type Charge struct {
	Supplier, Order string
	FeeCategory     string
	Recharged       bool
	Amount          kernel.Money
}

func (p Charge) summary(document string) string {
	if p.Recharged {
		return "确认代垫费用 " + document
	}
	return "确认费用 " + document
}

func (p Charge) entries() []entry {
	debit := on(Debit, RoleRechargedCharges, p.Amount).ofSupplier(p.Supplier, p.Order)
	if !p.Recharged {
		debit.role, debit.fee = RoleChargeExpense, p.FeeCategory
	}
	return []entry{debit, on(Credit, RoleChargesPayable, p.Amount).ofSupplier(p.Supplier, "")}
}
