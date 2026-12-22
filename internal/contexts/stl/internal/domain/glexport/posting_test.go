package glexport

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	cny = kernel.MustCurrency("CNY", 2)
	usd = kernel.MustCurrency("USD", 2)
	eur = kernel.MustCurrency("EUR", 2)
	jpy = kernel.MustCurrency("JPY", 0)
	day = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
)

func money(t *testing.T, c kernel.Currency, s string) kernel.Money {
	t.Helper()
	neg := strings.HasPrefix(s, "-")
	m, err := kernel.ParseAmount(c, strings.TrimPrefix(s, "-"))
	if err != nil {
		t.Fatal(err)
	}
	if neg {
		m = m.Neg()
	}
	return m
}

func shanghai(t *testing.T) Profile {
	t.Helper()
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return Profile{ID: "ledger", Revision: 1, Hash: strings.Repeat("a", 64), TargetSystem: "kingdee", Book: cny, Zone: zone, VoucherWord: "记"}
}

// everyAccount gives every role an account named like the role, with every dimension the role can take, fee.freight an
// expense account of its own, and two bank accounts theirs.
func everyAccount() Accounts {
	party := map[string][]string{}
	for _, r := range []string{RoleReceivable, RoleRevenue, RoleOutputTax, RoleSalesAllowances, RoleCreditNotes, RoleExchangeDifference} {
		party[r] = []string{DimensionCustomer, DimensionOrder}
	}
	for _, r := range []string{RolePurchases, RoleInputTax, RoleChargeExpense, RoleRechargedCharges} {
		party[r] = []string{DimensionSupplier, DimensionOrder}
	}
	for _, r := range []string{RolePayable, RoleSupplierAdvances, RoleChargesPayable} {
		party[r] = []string{DimensionSupplier}
	}
	for _, r := range []string{RoleCustomerAdvances, RoleCustomerDiscounts, RoleUnverifiedReceipts} {
		party[r] = []string{DimensionCustomer}
	}
	party[RoleBankCharges], party[RoleCurrencyClearing] = nil, nil
	a := Accounts{Roles: map[string]Account{}, Expenses: map[string]Account{"fee.freight": {Code: "freight", Dimensions: []string{DimensionOrder}}},
		Banks: map[string]string{"bank.usd": "1002.02", "bank.cny": "1002.01"}}
	for r, d := range party {
		a.Roles[r] = Account{Code: r, Dimensions: d}
	}
	return a
}

func bookRates(t *testing.T, usdRate, eurRate string) []Rate {
	t.Helper()
	var out []Rate
	for c, s := range map[kernel.Currency]string{usd: usdRate, eur: eurRate, jpy: "0.0467"} {
		x, err := kernel.ParseExchangeRate(c, cny, s)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, Rate{ID: "fx." + c.Code(), Revision: 1, Value: x})
	}
	return out
}

func recorded(source, id string, at time.Time, p Posting) Fact {
	return Fact{Key: Key{Source: source, ID: id, Event: EventRecorded}, At: at, Posting: p}
}

func undone(f Fact, at time.Time) Fact {
	f.Key.Event, f.At, f.BusinessDate = EventReversed, at, ""
	return f
}

// show writes a line as "debit receivable customer.a order.1 113.00 EUR = 881.40", a missing dimension as "?order".
func (l Line) show() string {
	parts := []string{l.Side, l.Account}
	for _, d := range []string{l.Customer, l.Supplier, l.Order} {
		if d != "" {
			parts = append(parts, d)
		}
	}
	for _, d := range l.Missing {
		parts = append(parts, "?"+d)
	}
	return strings.Join(append(parts, l.Amount.String(), "=", l.Book.Amount()), " ")
}

func shown(v Voucher) []string {
	var out []string
	for _, l := range v.Lines {
		out = append(out, l.show())
	}
	return out
}

func refused(err error) string {
	var r *kernel.Rejection
	if !errors.As(err, &r) {
		return fmt.Sprint(err)
	}
	return r.Code + " " + r.Fields[0].Path
}

// Every rule of the package comment, one fact each: which account it debits and credits, in the fact's currency and at
// 7.20 CNY for a dollar and 7.80 for a euro in the book currency.
func TestEachFactPostsItsRule(t *testing.T) {
	m := func(c kernel.Currency, s string) kernel.Money { return money(t, c, s) }
	diff := func(s string) *kernel.Money { d := m(usd, s); return &d }
	for _, c := range []struct {
		name    string
		posting Posting
		summary string
		want    []string
	}{
		{"sales statement", Sale{Customer: "customer.a", Order: "order.1", Net: m(eur, "100.00"), Tax: m(eur, "13.00")}, "确认应收 D-1",
			[]string{"debit receivable customer.a order.1 113.00 EUR = 881.40", "credit revenue customer.a order.1 100.00 EUR = 780.00",
				"credit output_tax customer.a order.1 13.00 EUR = 101.40"}},
		{"export sale without tax", Sale{Customer: "customer.a", Order: "order.1", Net: m(usd, "100.00"), Tax: m(usd, "0.00")}, "确认应收 D-1",
			[]string{"debit receivable customer.a order.1 100.00 USD = 720.00", "credit revenue customer.a order.1 100.00 USD = 720.00"}},
		{"purchase statement of two orders", Purchase{Supplier: "supplier.s", Parts: []OrderPart{{"order.1", m(cny, "200.00"), m(cny, "26.00")},
			{"order.2", m(cny, "50.00"), m(cny, "6.50")}}}, "确认应付 D-1",
			[]string{"debit purchases supplier.s order.1 200.00 CNY = 200.00", "debit input_tax supplier.s order.1 26.00 CNY = 26.00",
				"debit purchases supplier.s order.2 50.00 CNY = 50.00", "debit input_tax supplier.s order.2 6.50 CNY = 6.50",
				"credit payable supplier.s 282.50 CNY = 282.50"}},
		{"credit note", CreditNote{Customer: "customer.a", Order: "order.1", Net: m(eur, "10.00"), Tax: m(eur, "1.30")}, "确认贷项 D-1",
			[]string{"debit sales_allowances customer.a order.1 10.00 EUR = 78.00", "debit output_tax customer.a order.1 1.30 EUR = 10.14",
				"credit credit_notes customer.a order.1 11.30 EUR = 88.14"}},
		{"credit note on an opening receivable", CreditNote{Customer: "customer.a", Net: m(eur, "10.00"), Tax: m(eur, "0.00")}, "确认贷项 D-1",
			[]string{"debit sales_allowances customer.a ?order 10.00 EUR = 78.00", "credit credit_notes customer.a ?order 10.00 EUR = 78.00"}},
		{"payable adjustment", Adjustment{Supplier: "supplier.s", Order: "order.1", Net: m(cny, "20.00"), Tax: m(cny, "2.60")}, "应付调整 D-1",
			[]string{"debit payable supplier.s 22.60 CNY = 22.60", "credit purchases supplier.s order.1 20.00 CNY = 20.00",
				"credit input_tax supplier.s order.1 2.60 CNY = 2.60"}},
		{"receipt", Movement{Kind: MoveReceipt, Party: "customer.a", BankAccount: "bank.usd", Amount: m(usd, "990.00")}, "收款 D-1",
			[]string{"debit 1002.02 990.00 USD = 7128.00", "credit customer_advances customer.a 990.00 USD = 7128.00"}},
		{"non-goods receipt", Movement{Kind: MoveNonGoods, Party: "customer.a", BankAccount: "bank.usd", Amount: m(usd, "50.00")}, "非货款收款 D-1",
			[]string{"debit 1002.02 50.00 USD = 360.00", "credit unverified_receipts customer.a 50.00 USD = 360.00"}},
		{"payment", Movement{Kind: MovePayment, Party: "supplier.s", BankAccount: "bank.cny", Amount: m(cny, "200.00")}, "付款 D-1",
			[]string{"debit supplier_advances supplier.s 200.00 CNY = 200.00", "credit 1002.01 200.00 CNY = 200.00"}},
		{"refund of a receipt", Movement{Kind: MoveRefund, Party: "customer.a", BankAccount: "bank.usd", Amount: m(usd, "5.00")}, "退款 D-1",
			[]string{"debit customer_advances customer.a 5.00 USD = 36.00", "credit 1002.02 5.00 USD = 36.00"}},
		{"refund of a non-goods receipt", Movement{Kind: MoveRefund, NonGoods: true, Party: "customer.a", BankAccount: "bank.usd", Amount: m(usd, "5.00")}, "退款 D-1",
			[]string{"debit unverified_receipts customer.a 5.00 USD = 36.00", "credit 1002.02 5.00 USD = 36.00"}},
		{"returned receipt", Movement{Kind: MoveReturnedReceipt, Party: "customer.a", BankAccount: "bank.usd", Amount: m(usd, "5.00")}, "收款退汇 D-1",
			[]string{"debit customer_advances customer.a 5.00 USD = 36.00", "credit 1002.02 5.00 USD = 36.00"}},
		{"returned payment", Movement{Kind: MoveReturnedPayment, Party: "supplier.s", BankAccount: "bank.cny", Amount: m(cny, "5.00")}, "付款退汇 D-1",
			[]string{"debit 1002.01 5.00 CNY = 5.00", "credit supplier_advances supplier.s 5.00 CNY = 5.00"}},
		{"conversion", Conversion{SourceAccount: "bank.usd", Sold: m(usd, "100.00"), BankAccount: "bank.cny", Received: m(cny, "710.00"), Fee: m(cny, "5.00")},
			"外币兑换 D-1", []string{"debit 1002.01 710.00 CNY = 710.00", "debit bank_charges 5.00 CNY = 5.00", "credit currency_clearing 715.00 CNY = 715.00",
				"debit currency_clearing 100.00 USD = 720.00", "credit 1002.02 100.00 USD = 720.00"}},
		{"difference as a bank charge", Difference{Customer: "customer.a", Amount: m(usd, "10.00")}, "收款差额作手续费 D-1",
			[]string{"debit bank_charges 10.00 USD = 72.00", "credit customer_advances customer.a 10.00 USD = 72.00"}},
		{"difference as a discount", Difference{Customer: "customer.a", Discount: true, Amount: m(usd, "10.00")}, "收款差额作折让 D-1",
			[]string{"debit customer_discounts customer.a 10.00 USD = 72.00", "credit customer_advances customer.a 10.00 USD = 72.00"}},
		{"receipt applied to a receivable, paid by another party", Application{Target: RoleReceivable, FundParty: "payer.p", Customer: "customer.a",
			Order: "order.1", Taken: m(eur, "60.00"), Given: m(eur, "60.00"), SourceDocument: "RC-1", TargetDocument: "SI-1"}, "收款 RC-1 核销应收 SI-1",
			[]string{"debit customer_advances payer.p 60.00 EUR = 468.00", "credit receivable customer.a order.1 60.00 EUR = 468.00"}},
		{"receipt in dollars on a receivable in euros, a gain", Application{Target: RoleReceivable, FundParty: "customer.a", Customer: "customer.a",
			Order: "order.1", Taken: m(usd, "110.00"), Given: m(eur, "100.00"), Difference: diff("2.00"), SourceDocument: "RC-1", TargetDocument: "SI-1"},
			"收款 RC-1 核销应收 SI-1", []string{"debit customer_advances customer.a 110.00 USD = 792.00", "credit currency_clearing 110.00 USD = 792.00",
				"debit currency_clearing 100.00 EUR = 780.00", "credit receivable customer.a order.1 100.00 EUR = 780.00",
				"debit currency_clearing 2.00 USD = 14.40", "credit exchange_difference customer.a order.1 2.00 USD = 14.40"}},
		{"the same, a loss", Application{Target: RoleReceivable, FundParty: "customer.a", Customer: "customer.a", Order: "order.1", Taken: m(usd, "108.00"),
			Given: m(eur, "100.00"), Difference: diff("-2.00"), SourceDocument: "RC-1", TargetDocument: "SI-1"}, "收款 RC-1 核销应收 SI-1",
			[]string{"debit customer_advances customer.a 108.00 USD = 777.60", "credit currency_clearing 110.00 USD = 792.00",
				"debit currency_clearing 100.00 EUR = 780.00", "credit receivable customer.a order.1 100.00 EUR = 780.00",
				"debit exchange_difference customer.a order.1 2.00 USD = 14.40"}},
		{"credit note applied", Application{Target: RoleReceivable, CreditNote: true, Customer: "customer.a", Order: "order.1", Taken: m(eur, "11.30"),
			Given: m(eur, "11.30"), SourceDocument: "CN-1", TargetDocument: "SI-1"}, "贷项 CN-1 核销应收 SI-1",
			[]string{"debit credit_notes customer.a order.1 11.30 EUR = 88.14", "credit receivable customer.a order.1 11.30 EUR = 88.14"}},
		{"payment applied to a payable", Application{Target: RolePayable, FundParty: "supplier.s", Supplier: "supplier.s", Taken: m(cny, "200.00"),
			Given: m(cny, "200.00"), SourceDocument: "PY-1", TargetDocument: "PI-1"}, "付款 PY-1 核销应付 PI-1",
			[]string{"debit payable supplier.s 200.00 CNY = 200.00", "credit supplier_advances supplier.s 200.00 CNY = 200.00"}},
		{"payment in dollars applied to a charge in yuan", Application{Target: RoleChargesPayable, FundParty: "forwarder.f", Supplier: "forwarder.f",
			Taken: m(usd, "10.00"), Given: m(cny, "71.00"), SourceDocument: "PY-1", TargetDocument: "CH-1"}, "付款 PY-1 核销费用 CH-1",
			[]string{"debit charges_payable forwarder.f 71.00 CNY = 71.00", "credit currency_clearing 71.00 CNY = 71.00",
				"debit currency_clearing 10.00 USD = 72.00", "credit supplier_advances forwarder.f 10.00 USD = 72.00"}},
		{"charge of a fee category with an account", Charge{Supplier: "forwarder.f", Order: "order.1", FeeCategory: "fee.freight", Amount: m(cny, "300.00")},
			"确认费用 D-1", []string{"debit freight order.1 300.00 CNY = 300.00", "credit charges_payable forwarder.f 300.00 CNY = 300.00"}},
		{"charge of any other fee category, of several orders", Charge{Supplier: "forwarder.f", FeeCategory: "fee.docs", Amount: m(cny, "300.00")},
			"确认费用 D-1", []string{"debit charge_expense forwarder.f ?order 300.00 CNY = 300.00", "credit charges_payable forwarder.f 300.00 CNY = 300.00"}},
		{"charge recharged to the buyer", Charge{Supplier: "forwarder.f", Order: "order.1", FeeCategory: "fee.freight", Recharged: true, Amount: m(usd, "30.00")},
			"确认代垫费用 D-1", []string{"debit recharged_charges forwarder.f order.1 30.00 USD = 216.00", "credit charges_payable forwarder.f 30.00 USD = 216.00"}},
		{"charge adjusted down", Charge{Supplier: "forwarder.f", Order: "order.1", FeeCategory: "fee.freight", Amount: m(usd, "-3.33")}, "确认费用 D-1",
			[]string{"debit freight order.1 -3.33 USD = -23.98", "credit charges_payable forwarder.f -3.33 USD = -23.98"}},
	} {
		f := recorded("fact", "fact.1", day, c.posting)
		f.Number = "D-1"
		vs, err := Build("GL-1", shanghai(t), everyAccount(), bookRates(t, "7.20", "7.80"), []Fact{f}, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := shown(vs[0]); !slices.Equal(got, c.want) || vs[0].Summary != c.summary {
			t.Errorf("%s: %q\n  %s\nwant %q\n  %s", c.name, vs[0].Summary, strings.Join(got, "\n  "), c.summary, strings.Join(c.want, "\n  "))
		}
	}
}

// What a statement of several orders posts to an account that does not take the order is one line.
func TestEntriesOfOneAccountJoin(t *testing.T) {
	a := everyAccount()
	a.Roles[RolePurchases] = Account{Code: "1405", Dimensions: []string{DimensionSupplier}}
	a.Roles[RoleInputTax] = Account{Code: "2221.01"}
	vs, err := Build("GL-1", shanghai(t), a, nil, []Fact{recorded(SourceStatement, "PS-1", day, Purchase{Supplier: "supplier.s", Parts: []OrderPart{
		{"order.1", money(t, cny, "200.00"), money(t, cny, "26.00")}, {"order.2", money(t, cny, "50.00"), money(t, cny, "6.50")}}})}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := shown(vs[0]), []string{"debit 1405 supplier.s 250.00 CNY = 250.00", "debit 2221.01 32.50 CNY = 32.50",
		"credit payable supplier.s 282.50 CNY = 282.50"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// The book amounts of a voucher are the total converted once, HALF_UP, and split over each side: 10.01 USD at 7.125 is
// 71.32 CNY, and the three debits of 3.34, 3.34 and 3.33, each 23.80, 23.80 and 23.73 when converted alone, share it.
func TestBookAmountsShareOneConversion(t *testing.T) {
	parts := []OrderPart{{"order.1", money(t, usd, "3.34"), money(t, usd, "0.00")}, {"order.2", money(t, usd, "3.34"), money(t, usd, "0.00")},
		{"order.3", money(t, usd, "3.33"), money(t, usd, "0.00")}}
	vs, err := Build("GL-1", shanghai(t), everyAccount(), bookRates(t, "7.125", "7.80"), []Fact{recorded(SourceStatement, "PS-1", day,
		Purchase{Supplier: "supplier.s", Parts: parts})}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := shown(vs[0]), []string{"debit purchases supplier.s order.1 3.34 USD = 23.80", "debit purchases supplier.s order.2 3.34 USD = 23.80",
		"debit purchases supplier.s order.3 3.33 USD = 23.72", "credit payable supplier.s 10.01 USD = 71.32"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// A reverse voucher is the exported voucher in red, whatever the profile's accounts and the rates are now; the red form
// of the rule when no batch of the profile exported it; and the red form of a voucher of its own batch.
func TestReverseVouchers(t *testing.T) {
	sale := recorded(SourceStatement, "SS-1", day, Sale{Customer: "customer.a", Order: "order.1", Net: money(t, eur, "100.00"), Tax: money(t, eur, "13.00")})
	first, err := Build("GL-1", shanghai(t), everyAccount(), bookRates(t, "7.20", "7.80"), []Fact{sale}, nil)
	if err != nil {
		t.Fatal(err)
	}
	moved := everyAccount()
	moved.Roles[RoleReceivable] = Account{Code: "1122"}
	back := undone(sale, day.AddDate(0, 1, 0))
	red := []string{"debit receivable customer.a order.1 -113.00 EUR = -881.40", "credit revenue customer.a order.1 -100.00 EUR = -780.00",
		"credit output_tax customer.a order.1 -13.00 EUR = -101.40"}
	next, err := Build("GL-2", shanghai(t), moved, bookRates(t, "7.10", "7.70"), []Fact{back}, map[Key]Voucher{sale.Key: first[0]})
	if err != nil {
		t.Fatal(err)
	}
	if v := next[0]; v.Reverses != "GL-1:0001" || !slices.Equal(shown(v), red) || v.Summary != "红字冲销 确认应收 SS-1" || v.Date != "2027-01-01" {
		t.Fatalf("%+v %q", v, shown(v))
	}
	if first[0].Lines[0].Amount.Sign() < 0 {
		t.Fatal("reversing changed the exported voucher")
	}
	alone, err := Build("GL-2", shanghai(t), moved, bookRates(t, "7.10", "7.70"), []Fact{back}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := alone[0]; v.Reverses != "" || v.Lines[0].show() != "debit 1122 -113.00 EUR = -870.10" {
		t.Fatalf("%+v %q", v, shown(v))
	}
	both, err := Build("GL-3", shanghai(t), everyAccount(), bookRates(t, "7.20", "7.80"), []Fact{sale, undone(sale, day.Add(time.Hour))}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if both[1].ID != "GL-3:0002" || both[1].Reverses != "GL-3:0001" || !slices.Equal(shown(both[1]), red) {
		t.Fatalf("%+v", both[1])
	}
}

// A voucher is dated in the profile's time zone, and states the date its document gives itself.
func TestVoucherDates(t *testing.T) {
	late := recorded(SourceFund, "FR-1", time.Date(2026, 11, 30, 16, 30, 0, 0, time.UTC), Movement{Kind: MoveReceipt, Party: "customer.a", BankAccount: "bank.cny",
		Amount: money(t, cny, "1.00")})
	late.BusinessDate = "2026-11-28"
	vs, err := Build("GL-1", shanghai(t), everyAccount(), nil, []Fact{late, undone(late, day)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if vs[0].Date != "2026-12-01" || vs[0].BusinessDate != "2026-11-28" || vs[1].Date != "2026-12-01" || vs[1].BusinessDate != "2026-12-01" {
		t.Fatalf("%+v", vs)
	}
}

// What the profile or the rates lack is refused at once, one field each, the accounts before the rates; never guessed.
func TestWhatIsMissingIsNamed(t *testing.T) {
	facts := []Fact{
		recorded(SourceStatement, "SS-1", day, Sale{Customer: "customer.a", Order: "order.1", Net: money(t, eur, "100.00"), Tax: money(t, eur, "13.00")}),
		recorded(SourceStatement, "SS-2", day, Sale{Customer: "customer.a", Order: "order.2", Net: money(t, usd, "100.00"), Tax: money(t, usd, "13.00")}),
		recorded(SourceFund, "FR-1", day, Movement{Kind: MoveReceipt, Party: "customer.a", BankAccount: "bank.eur", Amount: money(t, eur, "1.00")}),
		recorded(SourceCharge, "CH-1", day, Charge{Supplier: "forwarder.f", FeeCategory: "fee.docs", Amount: money(t, cny, "1.00")}),
	}
	a := everyAccount()
	delete(a.Roles, RoleOutputTax)
	delete(a.Roles, RoleChargeExpense)
	_, err := Build("GL-1", shanghai(t), a, nil, facts, nil)
	var r *kernel.Rejection
	if !errors.As(err, &r) || r.Code != CodeAccountUnmapped || len(r.Fields) != 3 {
		t.Fatalf("%v %+v", err, r)
	}
	for i, want := range []string{"role output_tax; settlement_statement SS-1", "bank account bank.eur; fund_record FR-1",
		"role charge_expense or fee category fee.docs; charge CH-1"} {
		if f := r.Fields[i]; f.Path != "/args/posting_profile" || !strings.Contains(f.Reason, want) {
			t.Errorf("%+v does not name %s", f, want)
		}
	}
	a = everyAccount()
	a.Banks["bank.eur"] = "1002.03"
	_, err = Build("GL-1", shanghai(t), a, nil, facts, nil)
	if !errors.As(err, &r) || r.Code != "FX_SCOPE_MISMATCH" || len(r.Fields) != 2 || r.Fields[0].Path != "/args/rates" ||
		!strings.Contains(r.Fields[0].Reason, "EUR") || !strings.Contains(r.Fields[1].Reason, "USD") {
		t.Fatalf("%v %+v", err, r)
	}
	huge, _ := kernel.ParseExchangeRate(jpy, cny, "999999999999")
	most, _ := kernel.ParseMinor(jpy, strings.Repeat("9", 24))
	_, err = Build("GL-1", shanghai(t), everyAccount(), []Rate{{Value: huge}}, []Fact{recorded(SourceFund, "FR-1", day,
		Movement{Kind: MoveReceipt, Party: "customer.a", BankAccount: "bank.cny", Amount: most})}, nil)
	if got := refused(err); got != "INVALID_KNOWN_VALUE /args/rates" {
		t.Fatal(got)
	}
}

// Facts are posted in the order STL recorded them; what one transaction recorded, a statement before the applications
// it moved.
func TestFactsAreInTheOrderOfRecording(t *testing.T) {
	keys := []Key{{SourceStatement, "SS-1", 0, EventRecorded}, {SourceApplication, "AP-1", 0, EventRecorded}, {SourceApplication, "AP-2", 0, EventRecorded},
		{SourceDifference, "FR-1", 1, EventRecorded}, {SourceDifference, "FR-1", 2, EventRecorded}, {SourceStatement, "SS-0", 0, EventRecorded}}
	var facts []Fact
	for i, k := range keys {
		facts = append(facts, Fact{Key: k, At: day.Add(time.Duration(i/3) * time.Hour)})
	}
	facts[5].At = day.Add(2 * time.Hour)
	want := slices.Clone(facts)
	rand.New(rand.NewPCG(1, 2)).Shuffle(len(facts), func(i, j int) { facts[i], facts[j] = facts[j], facts[i] })
	if Sort(facts); !reflect.DeepEqual(facts, want) {
		t.Fatalf("%+v", facts)
	}
}

// The property the acceptance of WBS S7-08 asks for: whatever the amounts, taxes, fees, differences, rates and
// dimensions, every voucher and its reverse balance in each currency and in the book currency, no line is zero, every
// line is on the side and of the sign of its voucher, and the book total of a currency is its one conversion.
func TestEveryVoucherBalances(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261222, 7))
	currencies := []kernel.Currency{cny, usd, eur, jpy}
	amount := func(c kernel.Currency, zero bool) kernel.Money {
		n := rng.Int64N(1 << (1 + rng.Uint64N(40)))
		if n == 0 && !zero {
			n = 1
		}
		m, err := kernel.NewMoney(c, n)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	pick := func(of ...string) string { return of[rng.IntN(len(of))] }
	posting := func() (string, Posting) {
		c, d := currencies[rng.IntN(4)], currencies[rng.IntN(4)]
		order := pick("order.1", "order.2", "")
		switch rng.IntN(9) {
		case 0:
			return SourceStatement, Sale{Customer: "customer.a", Order: order, Net: amount(c, false), Tax: amount(c, true)}
		case 1:
			p := Purchase{Supplier: "supplier.s"}
			for i := range 1 + rng.IntN(6) {
				p.Parts = append(p.Parts, OrderPart{fmt.Sprint("order.", i), amount(c, false), amount(c, true)})
			}
			return SourceStatement, p
		case 2:
			return SourceCreditNote, CreditNote{Customer: "customer.a", Order: order, Net: amount(c, false), Tax: amount(c, true)}
		case 3:
			return SourceAdjustment, Adjustment{Supplier: "supplier.s", Order: order, Net: amount(c, false), Tax: amount(c, true)}
		case 4:
			return SourceFund, Movement{Kind: pick(MoveReceipt, MoveNonGoods, MovePayment, MoveRefund, MoveReturnedReceipt, MoveReturnedPayment),
				Party: "party.p", BankAccount: "bank.usd", NonGoods: rng.IntN(2) == 0, Amount: amount(c, false)}
		case 5:
			return SourceFund, Conversion{SourceAccount: "bank.usd", Sold: amount(c, false), BankAccount: "bank.cny", Received: amount(d, false), Fee: amount(d, true)}
		case 6:
			return SourceDifference, Difference{Customer: "customer.a", Discount: rng.IntN(2) == 0, Amount: amount(c, false)}
		case 7:
			a := Application{Target: pick(RoleReceivable, RolePayable, RoleChargesPayable), FundParty: "party.p", Customer: "customer.a", Order: order,
				Supplier: "supplier.s", Taken: amount(c, false), Given: amount(d, false)}
			if a.CreditNote = a.Target == RoleReceivable && rng.IntN(3) == 0; a.CreditNote || c == d {
				a.Given = a.Taken
			} else if x := amount(c, true); a.Target == RoleReceivable && rng.IntN(3) > 0 {
				if rng.IntN(2) == 0 {
					x = x.Neg()
				}
				a.Difference = &x
			}
			return SourceApplication, a
		}
		x := amount(c, false)
		if rng.IntN(3) == 0 {
			x = x.Neg()
		}
		return SourceCharge, Charge{Supplier: "forwarder.f", Order: order, FeeCategory: pick("fee.freight", "fee.docs"), Recharged: rng.IntN(3) == 0, Amount: x}
	}
	for round := range 300 {
		var rates []Rate
		values := map[kernel.Currency]kernel.ExchangeRate{}
		for _, c := range currencies[1:] {
			x, err := kernel.ParseExchangeRate(c, cny, fmt.Sprintf("%d.%06d", rng.IntN(12), 1+rng.IntN(999999)))
			if err != nil {
				t.Fatal(err)
			}
			values[c], rates = x, append(rates, Rate{Value: x})
		}
		a := everyAccount()
		for r, account := range a.Roles { // an account may take fewer dimensions than its role has
			account.Dimensions = account.Dimensions[:rng.IntN(len(account.Dimensions)+1)]
			a.Roles[r] = account
		}
		var facts []Fact
		for i := range 40 {
			source, p := posting()
			f := recorded(source, fmt.Sprint("fact.", i), day.Add(time.Duration(i)*time.Minute), p)
			facts = append(facts, f, undone(f, f.At.Add(24*time.Hour)))
		}
		Sort(facts)
		vs, err := Build("GL-1", shanghai(t), a, rates, facts, nil)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if len(vs) != len(facts) {
			t.Fatalf("round %d: %d vouchers of %d facts", round, len(vs), len(facts))
		}
		for _, v := range vs {
			if err = v.balanced(); err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
			all, err := totals(v.Lines)
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range all {
				want := unsigned(x.Debit)
				if c := want.Currency(); c != cny {
					if want, err = values[c].Convert(want); err != nil {
						t.Fatal(err)
					}
				}
				if !unsigned(x.BookDebit).Equal(want) {
					t.Fatalf("round %d: %s states %s as %s, one conversion is %s", round, v.ID, x.Debit, x.BookDebit, want)
				}
				for _, l := range v.Lines {
					if l.Amount.IsZero() || (l.Amount.Currency() == x.Debit.Currency() && l.Amount.Sign() != x.Debit.Sign()) || l.Book.Sign()*l.Amount.Sign() < 0 {
						t.Fatalf("round %d: %s has the line %s", round, v.ID, l.show())
					}
				}
			}
		}
		whole, err := Totals(vs)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range whole { // each fact is undone in the same batch
			if !x.Debit.IsZero() || !x.Credit.IsZero() || !x.BookDebit.IsZero() || !x.BookCredit.IsZero() {
				t.Fatalf("round %d: %+v is left of facts that were all undone", round, x)
			}
		}
	}
}
