//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Posting vouchers for the external ledger (WBS S7-08; tactical model STL-AGG-GLExportBatch, SM-STL-GL-EXPORT, STL-INV-016,
// STL-INV-017; Context Map R33) on PostgreSQL 16. Python V0.50 has no STL.
//
// The world is the settlement number world's (stl_number_integration_test.go: S-A's order in USD, its two shipments, the
// purchases, CNX's red invoice) with an order in EUR with tax, a posting profile for Kingdee that has an account for every
// role, and the book rates USD 7.1 and EUR 7.8. treasury.1 prepares and discards batches and records the ledger's numbers
// (treasury), manager.1 releases them (credit_manager), treasury.2 holds both templates.

type glWorld struct {
	*stlNumberWorld
	eur, eurSettlement polapi.ConfigRef
	eurOrder           stl.Order
	profile            stlapi.ConfigRef
	rates              []stlapi.ConfigRef // USD, EUR
	from               time.Time          // before STL's first fact
}

func newGLWorld(t *testing.T) *glWorld {
	t.Helper()
	w := &glWorld{stlNumberWorld: newStlNumberWorld(t), from: time.Now()}
	w.eur = w.currency(w.editor, w.reviewer, "EUR", newWindow())
	w.eurSettlement = w.fxRate("cny.eur.settlement", "CNY", "EUR", "0.13", polapi.PurposeSettlement)
	w.rates = []stlapi.ConfigRef{stlRef(w.fxRate("usd.book", "USD", "CNY", "7.1", polapi.PurposeGLBooking)),
		stlRef(w.fxRate("eur.book", "EUR", "CNY", "7.8", polapi.PurposeGLBooking))}
	w.profile = w.postingProfile("ledger.cn", func(*polapi.GLPostingProfile) {})
	return w
}

// postingProfile publishes a posting profile: every role's account is "gl.<role>" with every dimension the role takes,
// freight has an expense account of its own, and the three bank accounts are "1002.<bank account>".
func (w *glWorld) postingProfile(id string, change func(*polapi.GLPostingProfile)) stlapi.ConfigRef {
	w.t.Helper()
	p := &polapi.GLPostingProfile{Name: "合成科目映射", TargetSystem: polapi.LedgerKingdee, BookCurrency: "CNY", TimeZone: "Asia/Shanghai", VoucherWord: "记",
		ChargeExpenses: []polapi.ChargeExpenseAccount{{FeeCategoryID: "freight", Code: "gl.freight", Dimensions: []string{polapi.AuxiliaryOrder}}}}
	for _, r := range polapi.PostingRoles() {
		p.Accounts = append(p.Accounts, polapi.PostingAccount{Role: r.Role, Code: "gl." + r.Role, Dimensions: r.Dimensions})
	}
	for _, b := range []string{"bank.usd", "bank.cny", "bank.cny.pay"} {
		p.BankAccounts = append(p.BankAccounts, polapi.LedgerBankAccount{BankAccountID: b, Code: "1002." + b})
	}
	change(p)
	return stlRef(w.configure(w.editor, w.reviewer, polapi.KindGLPostingProfile, id, 0, newWindow().from, time.Time{}, polapi.ConfigData{GLPostingProfile: p}, true))
}

func (w *glWorld) prepareCmd(id string, from, until time.Time) stlapi.PrepareGLExport {
	return stlapi.PrepareGLExport{IdempotencyKey: w.key(), BatchID: id, PostingProfile: w.profile, From: kernel.FormatTimestamp(from),
		Until: kernel.FormatTimestamp(until), Rates: w.rates}
}

func (w *glWorld) prepare(id string, from, until time.Time) stlapi.Receipt {
	w.t.Helper()
	r, err := w.stl.PrepareGLExport(w.treasury, w.prepareCmd(id, from, until))
	w.must(err)
	return r
}

func (w *glWorld) release(ctx context.Context, id string, version int64) (stlapi.Receipt, error) {
	return w.stl.ReleaseGLExport(ctx, stlapi.ReleaseGLExport{IdempotencyKey: w.key(), BatchID: id, ExpectedVersion: version})
}

func (w *glWorld) discard(ctx context.Context, id string, version int64) (stlapi.Receipt, error) {
	return w.stl.DiscardGLExport(ctx, stlapi.DiscardGLExport{IdempotencyKey: w.key(), BatchID: id, ExpectedVersion: version, Reason: "汇率取错，重新生成"})
}

func (w *glWorld) numbered(id string, version int64, vouchers ...stlapi.GLVoucherNumber) (stlapi.Receipt, error) {
	return w.stl.RecordGLPosted(w.treasury, stlapi.RecordGLPosted{IdempotencyKey: w.key(), BatchID: id, ExpectedVersion: version, Vouchers: vouchers})
}

func (w *glWorld) export(id string) stlapi.GLExportView {
	w.t.Helper()
	v, err := w.stl.GetGLExport(w.treasury, id)
	w.must(err)
	return v
}

// money records fund record id of kind: amount in currency on account now, of party or drawn on the record source.
func (w *glWorld) money(id, kind, party, source string, currency, account polapi.ConfigRef, amount string, change ...func(*stlapi.RecordFund)) {
	w.t.Helper()
	cmd := stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: id, FundKind: kind, CounterpartyID: party, SourceFundRecordID: source,
		Currency: stlRef(currency), BankAccount: stlRef(account), ReceivedAmount: amount, ValueDate: kernel.FormatTimestamp(time.Now()),
		BankReference: "ref." + id, EvidenceIDs: []string{w.advice}}
	for _, c := range change {
		c(&cmd)
	}
	w.must2(w.stl.RecordFund(w.treasury, cmd))
}

func remitted(amount string) func(*stlapi.RecordFund) {
	return func(c *stlapi.RecordFund) { c.RemittedAmount = amount }
}

func (w *glWorld) resolved(fund, resolution, amount string) {
	w.t.Helper()
	w.must2(w.stl.ResolveFundDifference(w.manager, stlapi.ResolveFundDifference{IdempotencyKey: w.key(), FundRecordID: fund, ExpectedVersion: 1,
		Resolution: resolution, Amount: amount, EvidenceIDs: []string{w.advice}, Reason: "经批准由我方承担"}))
}

// charged records charge id of amount CNY and confirms it.
func (w *glWorld) charged(id, amount string, change func(*stlapi.RecordCharge)) {
	w.t.Helper()
	cmd := w.estimate(id, "BILL-"+strings.ToUpper(id), amount, orderTarget("order.sa"))
	cmd.Status, cmd.EvidenceIDs = stlapi.ChargePending, []string{w.bill}
	change(&cmd)
	w.must2(w.record(w.officer, cmd))
	w.must2(w.confirmCharge(w.treasury, id, 1))
}

// firstPeriod is a period of every kind of fact STL posts, and of those that post nothing: a deposit that stays on its
// stage, an opening receivable and an opening prepayment, and an internal charge. customer.1 trades in USD, customer.2 in EUR.
func (w *glWorld) firstPeriod() {
	w.t.Helper()
	// Openings: in the ledger already. What is applied between them posts.
	cutoff, bankUSD := time.Now().Add(-12*24*time.Hour), stlRef(w.bankUSD)
	opening := stlapi.RecordOpening{IdempotencyKey: w.key(), OpeningID: "ob.ar", OpeningKind: stlapi.OpeningReceivable, CutoffAt: kernel.FormatTimestamp(cutoff),
		Source:         stlapi.OpeningSource{Document: "AR-0107", IssuedAt: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -40)), Amount: "500.00"},
		CounterpartyID: "customer.1", Currency: stlRef(w.usd), Amount: "500.00", EvidenceIDs: []string{w.bill},
		Installments: []stlapi.OpeningInstallment{{Amount: "500.00", DueAt: kernel.FormatTimestamp(time.Now())}}}
	w.must2(w.stl.RecordOpening(w.treasury, opening))
	opening.IdempotencyKey, opening.OpeningID, opening.OpeningKind, opening.Installments = w.key(), "ob.pre", stlapi.OpeningCustomerPrepayment, nil
	opening.Source.Document, opening.Source.Amount, opening.Amount = "RCV-0311", "100.00", "100.00"
	opening.BankAccount, opening.BankReference, opening.ValueDate = &bankUSD, "MT103-0311", kernel.FormatTimestamp(cutoff.AddDate(0, 0, -20))
	w.must2(w.stl.RecordOpening(w.treasury, opening))
	w.must2(w.applyAt("app.ob", "ob.pre", toStatement(stlapi.TargetReceivable, "ob.ar", ""), "40.00", nil))

	// The buyer in USD: a receipt with a bank difference, two deposits, one of them moved to the first statement.
	w.money("fund.usd", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "670.00", remitted("672.00"))
	w.resolved("fund.usd", stlapi.ResolutionBankCharge, "2.00")
	w.must2(w.apply("app.pre", "fund.usd", "order.sa", "P1", "200.00"))
	w.activeOrder("order.next", "customer.1", w.usd, payStage("P1", "order_confirmed", "5000"))
	w.must2(w.apply("app.next", "fund.usd", "order.next", "P1", "50.00"))
	w.settle("st.600", "shipment.60")
	w.must2(w.applyTo("app.tmp", "fund.usd", "st.600", "P2", "10.00"))
	w.must2(w.unapply("app.tmp", 1))
	w.money("fund.refund", stlapi.FundRefund, "", "fund.usd", w.usd, w.bankUSD, "20.00")
	w.money("fund.returned", stlapi.FundReturnedRemittance, "", "fund.usd", w.usd, w.bankUSD, "5.00")
	w.money("fund.deposit", stlapi.FundNonGoods, "customer.1", "", w.usd, w.bankUSD, "30.00")
	w.money("fund.deposit.back", stlapi.FundRefund, "", "fund.deposit", w.usd, w.bankUSD, "10.00")
	w.money("fx.300", stlapi.FundFXConversion, "", "fund.usd", w.cny, w.bankCNY, "2110.00", func(c *stlapi.RecordFund) {
		c.FX = &stlapi.FXSale{SoldAmount: "300.00", BankRate: "7.05", Fee: "5.00"}
	})

	// The buyer in EUR, with tax: paid in CNY at the settlement rate, and credited.
	w.eurOrder = w.activeOrder("order.eur", "customer.2", w.eur, stl.OrderStage{StageID: "P1", Trigger: "after_shipment", Days: 30, Percent: "100", AmountMinor: "113000"})
	w.eurOrder.Analysis = &stl.OrderAnalysis{OrderCurrency: "EUR", Currency: "CNY", Rate: "7.7", CurrencyRevision: w.cny.Revision}
	w.orders.put(w.eurOrder)
	w.ful.shipped(w.eurOrder, "shipment.eur", "100", "113000", time.Now().Add(-time.Hour))
	w.ful.mu.Lock()
	line := w.ful.lines[stlapi.SettlementSourceRef{ShipmentID: "shipment.eur", LineID: "S1"}]
	line.Line.Currency, line.Line.BasisTax, line.Line.Net, line.Line.Tax = "EUR", "13000", "100000", "13000"
	w.ful.lines[stlapi.SettlementSourceRef{ShipmentID: "shipment.eur", LineID: "S1"}] = line
	w.ful.mu.Unlock()
	w.settle("st.eur", "shipment.eur")
	w.money("fund.cny", stlapi.FundReceipt, "customer.2", "", w.cny, w.bankCNY, "3000.00")
	w.must2(w.applyAt("app.cny", "fund.cny", toStatement(stlapi.TargetReceivable, "st.eur", "P1"), "3000.00", &w.eurSettlement))
	w.must2(w.requestCredit(w.sales, "cn.eur", "st.eur", "order.eur", stlapi.CreditPriceAllowance, "113.00"))
	w.must2(w.decideCredit(w.manager, "cn.eur", 1, stlapi.DecisionConfirm))
	w.must2(w.applyCredit("app.cn", "cn.eur", "st.eur", "100.00"))
	w.money("fund.cny.2", stlapi.FundReceipt, "customer.2", "", w.cny, w.bankCNY, "60.00", remitted("61.00"))
	w.resolved("fund.cny.2", stlapi.ResolutionDiscount, "1.00")

	// The supplier: a statement of one order with tax, one of two orders, an allowance on each, a payment and what came back.
	w.pur.bought(w.eurOrder, "commitment.eur", "supplier.sa", "delivery.eur", "100", "100000")
	w.pur.bought(w.eurOrder, "commitment.more", "supplier.sa", "delivery.more", "20", "20000")
	w.pur.mu.Lock()
	for id, tax := range map[string]string{"delivery.eur": "13000", "delivery.more": "2600"} {
		ref := stlapi.SettlementSourceRef{DeliveryID: id, LineID: "L1", Version: 1}
		d := w.pur.lines[ref]
		d.Line.LineTax = tax
		w.pur.lines[ref] = d
	}
	w.pur.mu.Unlock()
	w.invoices.set(stl.PurchaseInvoice{PurchaseInvoiceID: "inv.blue", Status: "verified", Colour: "blue", Number: "SYN0001", SupplierPartyID: "supplier.sa",
		CurrencyCode: "CNY", Matches: []stl.PurchaseInvoiceMatch{{LineNo: 1, CommitmentID: "commitment.sa", OrderLineID: "L1"},
			{LineNo: 2, CommitmentID: "commitment.eur", OrderLineID: "L1"}}, Reversal: "partial", ReversedBy: []string{"inv.red"}},
		stl.PurchaseInvoice{PurchaseInvoiceID: "inv.red", Status: "verified", Colour: "red", Number: "SYN0002", SupplierPartyID: "supplier.sa",
			CurrencyCode: "CNY", RedOf: "inv.blue"})
	w.must2(w.stl.ConfirmSettlement(w.treasury, purchaseCmd(w.key(), "st.p.eur", "delivery.eur")))
	w.must2(w.stl.ConfirmSettlement(w.treasury, purchaseCmd(w.key(), "st.p.two", "delivery.more", "delivery.sa")))
	w.requestAdjustment("adj.eur", "st.p.eur", "113.00")
	w.must(w.decideAdjustment(w.manager, "adj.eur", 1, stlapi.DecisionConfirm))
	w.requestAdjustment("adj.two", "st.p.two", "42.26")
	w.must(w.decideAdjustment(w.manager, "adj.two", 1, stlapi.DecisionConfirm))
	w.money("fund.pay", stlapi.FundPayment, "supplier.sa", "", w.cny, w.bankPay, "2000.00")
	w.must2(w.applyAt("app.pay", "fund.pay", toStatement(stlapi.TargetPayable, "st.p.eur", ""), "1017.00", nil))
	w.money("fund.pay.back", stlapi.FundReturnedRemittance, "", "fund.pay", w.cny, w.bankPay, "100.00")

	// Charges: a freight paid in part, documents advanced for the buyer of two orders, a cost of our own.
	w.charged("freight.1", "650.00", func(*stlapi.RecordCharge) {})
	w.charged("documents.1", "80.00", func(c *stlapi.RecordCharge) {
		c.Recharged, c.Beneficiaries = true, []stlapi.ChargeTarget{orderTarget("order.sa"), orderTarget("order.eur")}
	})
	w.charged("internal.1", "12.00", func(c *stlapi.RecordCharge) { c.Source = stlapi.ChargeSource{Kind: stlapi.ChargeSourceInternal} })
	w.money("fund.freight", stlapi.FundPayment, "forwarder.1", "", w.cny, w.bankPay, "650.00")
	w.must2(w.payCharge(w.treasury, "app.freight", "fund.freight", "freight.1", "400.00"))
}

// secondPeriod undoes facts of the first: the payment in CNY and the credit note come off the EUR receivable and its
// statement is reversed, the supplier's paid statement too, and the CNY receipt with the difference.
func (w *glWorld) secondPeriod() {
	w.t.Helper()
	w.must2(w.unapply("app.cny", 1))
	w.must2(w.unapply("app.cn", 1))
	w.must2(w.unapply("app.pay", 1))
	for _, id := range []string{"st.eur", "st.p.eur"} {
		s, err := w.stl.GetStatement(w.treasury, id)
		w.must(err)
		w.must2(w.reverse(w.manager, id, s.Version))
	}
	w.must2(w.stl.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.cny.2", ExpectedVersion: 2,
		Reason: "银行退回（合成）", EvidenceIDs: []string{w.advice}}))
}

// amountOf writes minor units of a currency with two of them, as "-12.34".
func amountOf(minor string) string {
	sign := strings.TrimSuffix(minor[:1], strings.TrimPrefix(minor[:1], "-"))
	digits := fmt.Sprintf("%03s", strings.TrimPrefix(minor, "-"))
	return sign + digits[:len(digits)-2] + "." + digits[len(digits)-2:]
}

// posted writes a voucher as "<source> <id> [reversed ← voucher]" and a line for each of its lines: side, posting role (the
// code, for a bank account), amount, "=" and the amount in CNY, and whom and what it states or misses ("!order").
func posted(t *testing.T, v stlapi.GLVoucherView) []string {
	t.Helper()
	head := v.Source + " " + v.SourceID
	if v.SourceSeq > 0 {
		head += "#" + strconv.Itoa(v.SourceSeq)
	}
	if v.Event == "reversed" {
		head += " reversed ← " + v.Reverses
	}
	out := []string{head}
	for _, l := range v.Lines {
		account := l.Role
		switch {
		case l.Role == "bank" || l.Account == "gl.freight":
			account = l.Account
		case l.Account != "gl."+l.Role:
			t.Errorf("%s: account %s of role %s", v.VoucherID, l.Account, l.Role)
		}
		s := map[string]string{"debit": "  Dr ", "credit": "  Cr "}[l.Side] + account + " " + l.Currency + " " + amountOf(l.AmountMinor)
		if l.Currency == "CNY" && l.AmountMinor != l.BookAmountMinor {
			t.Errorf("%s: %s CNY in the book currency is %s", v.VoucherID, l.AmountMinor, l.BookAmountMinor)
		} else if l.Currency != "CNY" {
			s += " = " + amountOf(l.BookAmountMinor)
		}
		for _, d := range []string{l.CustomerID, l.SupplierID, l.OrderID} {
			if d != "" {
				s += " " + d
			}
		}
		for _, m := range l.Missing {
			s += " !" + m
		}
		out = append(out, s)
	}
	return out
}

func minorOf(t *testing.T, s string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// balanced fails unless every voucher of v debits what it credits in each currency, in that currency and in CNY.
func balanced(t *testing.T, v stlapi.GLExportView) {
	t.Helper()
	for _, x := range v.Vouchers {
		amounts, book := map[string]int64{}, map[string]int64{}
		for _, l := range x.Lines {
			sign := map[string]int64{"debit": 1, "credit": -1}[l.Side]
			amounts[l.Currency] += sign * minorOf(t, l.AmountMinor)
			book[l.Currency] += sign * minorOf(t, l.BookAmountMinor)
		}
		for c := range amounts {
			if amounts[c] != 0 || book[c] != 0 {
				t.Errorf("%s does not balance: %s %d, CNY %d", x.VoucherID, c, amounts[c], book[c])
			}
		}
	}
}

// ledgerRoles are the posting roles whose balance STL states itself.
var ledgerRoles = []string{"receivable", "payable", "customer_advances", "supplier_advances", "unverified_receipts", "credit_notes", "charges_payable"}

// inLedger is the balance of each account of ledgerRoles by party and currency, debit less credit, once batches are posted.
func (w *glWorld) inLedger(batches ...string) map[string]int64 {
	w.t.Helper()
	out := map[string]int64{}
	for _, id := range batches {
		for _, v := range w.export(id).Vouchers {
			for _, l := range v.Lines {
				if slices.Contains(ledgerRoles, l.Role) {
					out[l.Role+" "+l.CustomerID+l.SupplierID+" "+l.Currency] += map[string]int64{"debit": 1, "credit": -1}[l.Side] * minorOf(w.t, l.AmountMinor)
				}
			}
		}
	}
	maps.DeleteFunc(out, func(_ string, n int64) bool { return n == 0 })
	return out
}

// inSTL is the same as STL's own reads state it, less the opening items, which the ledger holds from before: what is open
// on receivables, payables and charges, available on fund records, waiting on payment stages, left of credit notes.
func (w *glWorld) inSTL() map[string]int64 {
	w.t.Helper()
	out := map[string]int64{}
	add := func(role, party, currency, minor string, sign int64) {
		out[role+" "+party+" "+currency] += sign * minorOf(w.t, minor)
	}
	receivables, err := w.stl.ListReceivables(w.treasury, stlapi.BalanceListQuery{Limit: 200})
	w.must(err)
	for _, r := range receivables.Receivables {
		v, err := w.stl.GetReceivable(w.treasury, r.StatementID)
		w.must(err)
		add("receivable", v.CounterpartyID, v.Currency, v.OpenMinor, 1)
	}
	payables, err := w.stl.ListPayables(w.treasury, stlapi.BalanceListQuery{Limit: 200})
	w.must(err)
	for _, p := range payables.Payables {
		v, err := w.stl.GetPayable(w.treasury, p.StatementID)
		w.must(err)
		add("payable", v.CounterpartyID, v.Currency, v.OpenMinor, -1)
	}
	funds, err := w.stl.ListFundRecords(w.treasury, stlapi.FundRecordListQuery{Limit: 200})
	w.must(err)
	for _, f := range funds.FundRecords {
		v, err := w.stl.GetFundRecord(w.treasury, f.FundRecordID)
		w.must(err)
		switch f.Kind {
		case stlapi.FundReceipt:
			add("customer_advances", v.CounterpartyID, v.Currency, v.AvailableMinor, -1)
			for _, a := range v.Allocations {
				if a.TargetKind == stlapi.TargetOrderStage && a.Status == stlapi.ApplicationApplied {
					add("customer_advances", v.CounterpartyID, v.Currency, a.AmountMinor, -1)
				}
			}
		case stlapi.FundNonGoods:
			add("unverified_receipts", v.CounterpartyID, v.Currency, v.AvailableMinor, -1)
		case stlapi.FundPayment:
			add("supplier_advances", v.CounterpartyID, v.Currency, v.AvailableMinor, 1)
		}
	}
	notes, err := w.stl.ListCreditNotes(w.treasury, stlapi.CreditNoteListQuery{Status: stlapi.CreditConfirmed, Limit: 200})
	w.must(err)
	for _, n := range notes.CreditNotes {
		v, err := w.stl.GetCreditNote(w.treasury, n.CreditNoteID)
		w.must(err)
		if v.Effective {
			add("credit_notes", n.CounterpartyID, n.Currency, v.RestMinor, -1)
		}
	}
	charges, err := w.stl.ListCharges(w.treasury, stlapi.ChargeListQuery{Status: stlapi.ChargeConfirmed, Limit: 200})
	w.must(err)
	for _, c := range charges.Charges {
		v, err := w.stl.GetCharge(w.treasury, c.ChargeID)
		w.must(err)
		if v.Source.Kind != stlapi.ChargeSourceInternal {
			add("charges_payable", v.Source.PartyID, v.Currency, v.OpenMinor, -1)
		}
	}
	for id, sign := range map[string]int64{"ob.ar": -1, "ob.pre": 1} {
		o, err := w.stl.GetOpening(w.treasury, id)
		w.must(err)
		add(map[string]string{"ob.ar": "receivable", "ob.pre": "customer_advances"}[id], o.CounterpartyID, o.Currency, o.AmountMinor, sign)
	}
	maps.DeleteFunc(out, func(_ string, n int64) bool { return n == 0 })
	return out
}

// The whole story on PG16. A period of every kind of fact is discarded once, prepared again, released and posted; the
// facts that undo part of it are the next period's. Every voucher is the one the rules state and balances in each
// currency and in the book currency; after each batch the ledger's receivables, payables, advances, credit notes and
// unpaid charges are STL's own, by party and currency; a period posted finds nothing more; a reverse voucher is the
// original below zero and carries its number in the ledger; a file is the same bytes on every download.
func TestGLExportOfTwoPeriods(t *testing.T) {
	w := newGLWorld(t)
	w.firstPeriod()
	until, today := time.Now(), time.Now().UTC().Format(time.DateOnly)

	draft := w.prepare("gl.draft", w.from, until)
	if draft.Status != stlapi.GLExportPrepared || draft.RowVersion != 1 {
		t.Fatalf("prepared %+v", draft)
	}
	_, err := w.stl.PrepareGLExport(w.treasury, w.prepareCmd("gl.1", w.from, until))
	wantRefused(t, "a period a prepared batch holds", err, stlapi.CodeGLPeriodEmpty, "/args/from")
	d, err := w.discard(w.treasury, "gl.draft", 1)
	w.must(err)
	if d.Status != stlapi.GLExportDiscarded || d.RowVersion != 2 || w.export("gl.draft").WaitingFacts != 0 {
		t.Fatalf("discarded %+v, waiting %d (no standing batch, so no first period)", d, w.export("gl.draft").WaitingFacts)
	}

	w.prepare("gl.1", w.from, until)
	first := w.export("gl.1")
	moved := first.Vouchers[4].SourceID // the deposit's replacement on the receivable
	var got []string
	for _, v := range first.Vouchers {
		got = append(got, posted(t, v)...)
	}
	if want := strings.Split(strings.TrimSpace(strings.ReplaceAll(firstPeriodVouchers, "<moved>", moved)), "\n"); !slices.Equal(got, want) {
		t.Errorf("the first period posts\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if a, err := w.stl.GetApplication(w.treasury, moved); err != nil || a.MovedFrom != "app.pre" {
		t.Errorf("the fifth voucher is of %+v %v", a, err)
	}
	balanced(t, first)
	if !slices.EqualFunc(first.Vouchers, w.export("gl.draft").Vouchers, func(a, b stlapi.GLVoucherView) bool {
		return a.SourceID == b.SourceID && slices.Equal(posted(t, a)[1:], posted(t, b)[1:])
	}) {
		t.Error("the discarded batch and the one prepared again differ")
	}
	if a, b := w.inLedger("gl.1"), w.inSTL(); !maps.Equal(a, b) {
		t.Errorf("after the first period the ledger holds\n%v\nSTL states\n%v", a, b)
	}

	_, err = w.numbered("gl.1", 1, stlapi.GLVoucherNumber{VoucherID: "gl.1:0001", ExternalNumber: "记-0001", PostedOn: today})
	wantRefused(t, "a number for a batch that is not released", err, kernel.CodeInvalidState, "/args/batch_id")
	_, err = w.stl.GetGLExportFile(w.treasury, "gl.1", stlapi.GLFormatCSV)
	wantRefused(t, "a file of a prepared batch", err, kernel.CodeInvalidState, "/id")
	r, err := w.release(w.manager, "gl.1", 1)
	w.must(err)
	if r.Status != stlapi.GLExportReleased || r.RowVersion != 2 {
		t.Fatalf("released %+v", r)
	}
	files := map[string][]byte{}
	for _, f := range w.export("gl.1").Files {
		files[f.Format] = w.download("gl.1", f)
	}
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, []string{"csv", "json", "kingdee"}) {
		t.Fatalf("files %v", got)
	}
	_, err = w.stl.GetGLExportFile(w.treasury, "gl.1", stlapi.GLFormatYonyou)
	wantRefused(t, "another ledger's layout", err, kernel.CodeInvalidKnownValue, "/format")
	w.csvHolds(files["csv"], first)
	_, err = w.discard(w.treasury, "gl.1", 2)
	wantRefused(t, "discarding a released batch", err, kernel.CodeInvalidState, "/args/batch_id")

	// The accountant reports the first voucher, then the rest; what was reported stays.
	number := func(v stlapi.GLVoucherView) stlapi.GLVoucherNumber {
		return stlapi.GLVoucherNumber{VoucherID: v.VoucherID, ExternalNumber: "记-" + v.VoucherID[len(v.VoucherID)-4:], PostedOn: today}
	}
	n, err := w.numbered("gl.1", 2, number(first.Vouchers[0]))
	w.must(err)
	if n.Status != stlapi.GLExportReleased || n.RowVersion != 3 {
		t.Fatalf("one number %+v", n)
	}
	if again, err := w.numbered("gl.1", 2, number(first.Vouchers[0])); err != nil || !again.Replayed || again.RowVersion != 3 {
		t.Fatalf("the same number again %+v %v", again, err)
	}
	other := number(first.Vouchers[0])
	other.ExternalNumber = "记-9999"
	_, err = w.numbered("gl.1", 3, other)
	wantRefused(t, "another number for a voucher", err, kernel.CodeInvalidState, "/args/vouchers/0/external_number")
	var all []stlapi.GLVoucherNumber
	for _, v := range first.Vouchers {
		all = append(all, number(v))
	}
	n, err = w.numbered("gl.1", 3, all...)
	w.must(err)
	if n.Status != stlapi.GLExportPosted || n.RowVersion != 4 {
		t.Fatalf("every number %+v", n)
	}
	if v := w.export("gl.1"); v.NumberedCount != v.VoucherCount || v.VoucherCount != len(first.Vouchers) || v.Vouchers[1].ExternalNumber != "记-0002" ||
		v.Vouchers[1].PostedOn != today || v.Vouchers[1].NumberedBy.ID != "treasury.1" || v.PostedAt.IsZero() {
		t.Errorf("the posted batch %+v", v.GLExportSummary)
	}

	// The next period.
	w.secondPeriod()
	if v := w.export("gl.1"); v.WaitingFacts != 0 {
		t.Errorf("%d facts from before the end of the first period wait", v.WaitingFacts)
	}
	w.prepare("gl.2", until, time.Now())
	second := w.export("gl.2")
	originals := map[string]stlapi.GLVoucherView{}
	for _, v := range first.Vouchers {
		originals[v.VoucherID] = v
	}
	var undone []string
	for _, v := range second.Vouchers {
		o, found := originals[v.Reverses]
		if undone = append(undone, v.Source+" "+v.SourceID); !found || v.Event != "reversed" || v.ReversesNumber != "记-"+v.Reverses[len(v.Reverses)-4:] ||
			v.ReversesPostedOn != today || o.SourceID != v.SourceID || o.SourceSeq != v.SourceSeq || len(o.Lines) != len(v.Lines) {
			t.Fatalf("%s reverses %q: %+v", v.VoucherID, v.Reverses, v)
		}
		for i, l := range v.Lines {
			l.AmountMinor, l.BookAmountMinor = strings.TrimPrefix(l.AmountMinor, "-"), strings.TrimPrefix(l.BookAmountMinor, "-")
			if fmt.Sprint(l) != fmt.Sprint(o.Lines[i]) || v.Lines[i].AmountMinor[0] != '-' {
				t.Errorf("%s line %d is not the original in red: %+v, %+v", v.VoucherID, i+1, v.Lines[i], o.Lines[i])
			}
		}
	}
	if want := []string{"application app.cny", "application app.cn", "application app.pay", "settlement_statement st.eur", "credit_note cn.eur",
		"settlement_statement st.p.eur", "payable_adjustment adj.eur", "fund_record fund.cny.2", "fund_difference fund.cny.2"}; !slices.Equal(undone, want) {
		t.Errorf("the second period undoes %v", undone)
	}
	balanced(t, second)
	if a, b := w.inLedger("gl.1", "gl.2"), w.inSTL(); !maps.Equal(a, b) {
		t.Errorf("after the second period the ledger holds\n%v\nSTL states\n%v", a, b)
	}
	w.must2(w.release(w.manager, "gl.2", 1))
	var red struct {
		Vouchers []struct {
			Reverses       string `json:"reverses"`
			ReversesNumber string `json:"reverses_number"`
		} `json:"vouchers"`
	}
	for _, f := range w.export("gl.2").Files {
		if content := w.download("gl.2", f); f.Format == stlapi.GLFormatJSON {
			w.must(json.Unmarshal(content, &red))
		}
	}
	if len(red.Vouchers) != len(second.Vouchers) || red.Vouchers[0].Reverses != second.Vouchers[0].Reverses || red.Vouchers[0].ReversesNumber != second.Vouchers[0].ReversesNumber {
		t.Errorf("the reverse vouchers in the file %+v", red)
	}

	// Both periods are exported: nothing is left in either, whatever the batch ID; the first batch's ID answers with it.
	for id, from := range map[string]time.Time{"gl.3": w.from, "gl.4": until} {
		_, err = w.stl.PrepareGLExport(w.treasury, w.prepareCmd(id, from, time.Now()))
		wantRefused(t, "an exported period", err, stlapi.CodeGLPeriodEmpty, "/args/from")
	}
	if again := w.prepare("gl.1", w.from, until); !again.Replayed || again.Status != stlapi.GLExportPosted || again.RowVersion != 4 {
		t.Errorf("the first batch prepared again %+v", again)
	}
	for format, content := range files {
		f, err := w.stl.GetGLExportFile(w.treasury, "gl.1", format)
		w.must(err)
		if !bytes.Equal(f.Content, content) {
			t.Errorf("the %s file changed", format)
		}
	}
	w.exportList(until)
	w.exportEvents(len(first.Vouchers), len(second.Vouchers))

	// Over HTTP the two reads answer what the contract says, every member of it.
	const exports = "/api/brant/v1/stl/gl_exports"
	p := documentProbe(t, w.platform, w.tenant, "treasury.1")
	at := url.QueryEscape(kernel.FormatTimestamp(until))
	listsAnswer(t, p, map[string][]string{exports: {"", "?status=posted&until=" + at + "&q=freight", "?from=" + at, "?q=nothing", "?limit=1"}})
	for _, id := range []string{"gl.draft", "gl.1", "gl.2"} {
		p.get(exports+"/{id}", exports+"/"+id)
	}
	if unmet := p.unmet(exports + "/{id}"); len(unmet) > 0 {
		t.Errorf("no batch held %q", unmet)
	}
}

// exportList checks gl_export.list after the story: the last prepared first, each filter, a page after the other.
func (w *glWorld) exportList(until time.Time) {
	w.t.Helper()
	at := kernel.FormatTimestamp(until)
	for _, c := range []struct {
		what string
		q    stlapi.GLExportListQuery
		want string
	}{
		{"no filter", stlapi.GLExportListQuery{}, "gl.2 gl.1 gl.draft"},
		{"a state", stlapi.GLExportListQuery{Status: stlapi.GLExportDiscarded}, "gl.draft"},
		{"a number in the ledger", stlapi.GLExportListQuery{Search: "记-0002"}, "gl.1"},
		{"a document's number", stlapi.GLExportListQuery{Search: strings.ToLower(w.statementNumber("st.eur"))}, "gl.2 gl.1 gl.draft"},
		{"a fact's ID", stlapi.GLExportListQuery{Search: "freight.1"}, "gl.1 gl.draft"},
		{"a batch ID", stlapi.GLExportListQuery{Search: "draft"}, "gl.draft"},
		{"from the second period on", stlapi.GLExportListQuery{From: at}, "gl.2"},
		{"until the second period", stlapi.GLExportListQuery{Until: at}, "gl.1 gl.draft"},
	} {
		page, err := w.stl.ListGLExports(w.treasury, c.q)
		w.must(err)
		var ids []string
		for _, x := range page.Exports {
			ids = append(ids, x.BatchID)
		}
		if got := strings.Join(ids, " "); got != c.want || page.Next != "" {
			w.t.Errorf("%s lists %q (next %q), want %q", c.what, got, page.Next, c.want)
		}
	}
	var paged []stlapi.GLExportSummary
	for q := (stlapi.GLExportListQuery{Limit: 1}); ; {
		page, err := w.stl.ListGLExports(w.treasury, q)
		w.must(err)
		if paged = append(paged, page.Exports...); page.Next == "" {
			break
		}
		q.After = page.Next
	}
	if len(paged) != 3 || paged[0].BatchID != "gl.2" || paged[2].BatchID != "gl.draft" {
		w.t.Fatalf("paged %+v", paged)
	}
	if x := paged[1]; x.VoucherCount != 30 || x.NumberedCount != 30 || x.Status != stlapi.GLExportPosted || x.Version != 4 || x.PreparedBy.ID != "treasury.1" ||
		x.ReleasedBy.ID != "manager.1" || x.TargetSystem != polapi.LedgerKingdee || x.BookCurrency != "CNY" || x.PostingProfile != w.profile || !x.Until.Equal(kernel.Instant(until)) {
		w.t.Errorf("the first batch is listed as %+v", x)
	}
	if x := paged[2]; x.DiscardedBy == nil || x.DiscardedBy.ID != "treasury.1" || x.ReleasedBy != nil || x.VoucherCount != 30 || x.NumberedCount != 0 {
		w.t.Errorf("the discarded batch is listed as %+v", x)
	}
}

// firstPeriodVouchers is what the first period posts, in the order it was recorded: USD at 7.1, EUR at 7.8.
const firstPeriodVouchers = `
application app.ob
  Dr customer_advances USD 40.00 = 284.00 customer.1
  Cr receivable USD 40.00 = 284.00 customer.1 !order
fund_record fund.usd
  Dr 1002.bank.usd USD 670.00 = 4757.00
  Cr customer_advances USD 670.00 = 4757.00 customer.1
fund_difference fund.usd#1
  Dr bank_charges USD 2.00 = 14.20
  Cr customer_advances USD 2.00 = 14.20 customer.1
settlement_statement st.600
  Dr receivable USD 600.00 = 4260.00 customer.1 order.sa
  Cr revenue USD 600.00 = 4260.00 customer.1 order.sa
application <moved>
  Dr customer_advances USD 200.00 = 1420.00 customer.1
  Cr receivable USD 200.00 = 1420.00 customer.1 order.sa
application app.tmp
  Dr customer_advances USD 10.00 = 71.00 customer.1
  Cr receivable USD 10.00 = 71.00 customer.1 order.sa
application app.tmp reversed ← gl.1:0006
  Dr customer_advances USD -10.00 = -71.00 customer.1
  Cr receivable USD -10.00 = -71.00 customer.1 order.sa
fund_record fund.refund
  Dr customer_advances USD 20.00 = 142.00 customer.1
  Cr 1002.bank.usd USD 20.00 = 142.00
fund_record fund.returned
  Dr customer_advances USD 5.00 = 35.50 customer.1
  Cr 1002.bank.usd USD 5.00 = 35.50
fund_record fund.deposit
  Dr 1002.bank.usd USD 30.00 = 213.00
  Cr unverified_receipts USD 30.00 = 213.00 customer.1
fund_record fund.deposit.back
  Dr unverified_receipts USD 10.00 = 71.00 customer.1
  Cr 1002.bank.usd USD 10.00 = 71.00
fund_record fx.300
  Dr 1002.bank.cny CNY 2110.00
  Dr bank_charges CNY 5.00
  Cr currency_clearing CNY 2115.00
  Dr currency_clearing USD 300.00 = 2130.00
  Cr 1002.bank.usd USD 300.00 = 2130.00
settlement_statement st.eur
  Dr receivable EUR 1130.00 = 8814.00 customer.2 order.eur
  Cr revenue EUR 1000.00 = 7800.00 customer.2 order.eur
  Cr output_tax EUR 130.00 = 1014.00 customer.2 order.eur
fund_record fund.cny
  Dr 1002.bank.cny CNY 3000.00
  Cr customer_advances CNY 3000.00 customer.2
application app.cny
  Dr customer_advances CNY 3000.00 customer.2
  Cr currency_clearing CNY 3003.00
  Dr currency_clearing EUR 390.00 = 3042.00
  Cr receivable EUR 390.00 = 3042.00 customer.2 order.eur
  Dr exchange_difference CNY 3.00 customer.2 order.eur
credit_note cn.eur
  Dr sales_allowances EUR 100.00 = 780.00 customer.2 order.eur
  Dr output_tax EUR 13.00 = 101.40 customer.2 order.eur
  Cr credit_notes EUR 113.00 = 881.40 customer.2 order.eur
application app.cn
  Dr credit_notes EUR 100.00 = 780.00 customer.2 order.eur
  Cr receivable EUR 100.00 = 780.00 customer.2 order.eur
fund_record fund.cny.2
  Dr 1002.bank.cny CNY 60.00
  Cr customer_advances CNY 60.00 customer.2
fund_difference fund.cny.2#1
  Dr customer_discounts CNY 1.00 customer.2
  Cr customer_advances CNY 1.00 customer.2
settlement_statement st.p.eur
  Dr purchases CNY 1000.00 supplier.sa order.eur
  Dr input_tax CNY 130.00 supplier.sa order.eur
  Cr payable CNY 1130.00 supplier.sa
settlement_statement st.p.two
  Dr purchases CNY 200.00 supplier.sa order.eur
  Dr input_tax CNY 26.00 supplier.sa order.eur
  Dr purchases CNY 4000.00 supplier.sa order.sa
  Cr payable CNY 4226.00 supplier.sa
payable_adjustment adj.eur
  Dr payable CNY 113.00 supplier.sa
  Cr purchases CNY 100.00 supplier.sa order.eur
  Cr input_tax CNY 13.00 supplier.sa order.eur
payable_adjustment adj.two
  Dr payable CNY 42.26 supplier.sa
  Cr purchases CNY 42.00 supplier.sa !order
  Cr input_tax CNY 0.26 supplier.sa !order
fund_record fund.pay
  Dr supplier_advances CNY 2000.00 supplier.sa
  Cr 1002.bank.cny.pay CNY 2000.00
application app.pay
  Dr payable CNY 1017.00 supplier.sa
  Cr supplier_advances CNY 1017.00 supplier.sa
fund_record fund.pay.back
  Dr 1002.bank.cny.pay CNY 100.00
  Cr supplier_advances CNY 100.00 supplier.sa
charge freight.1
  Dr gl.freight CNY 650.00 order.sa
  Cr charges_payable CNY 650.00 forwarder.1
charge documents.1
  Dr recharged_charges CNY 80.00 forwarder.1 !order
  Cr charges_payable CNY 80.00 forwarder.1
fund_record fund.freight
  Dr supplier_advances CNY 650.00 forwarder.1
  Cr 1002.bank.cny.pay CNY 650.00
application app.freight
  Dr charges_payable CNY 400.00 forwarder.1
  Cr supplier_advances CNY 400.00 forwarder.1
`

// download returns the bytes of file f of a batch: the same twice, of the name, size and hash the batch states.
func (w *glWorld) download(batch string, f stlapi.GLFileView) []byte {
	w.t.Helper()
	once, err := w.stl.GetGLExportFile(w.treasury, batch, f.Format)
	w.must(err)
	twice, err := w.stl.GetGLExportFile(w.treasury, batch, f.Format)
	w.must(err)
	hash := sha256.Sum256(once.Content)
	if !bytes.Equal(once.Content, twice.Content) || once.SHA256 != hex.EncodeToString(hash[:]) || once.SHA256 != f.SHA256 || once.FileName != f.FileName ||
		int64(len(once.Content)) != int64(f.Size) || f.Size == 0 {
		w.t.Fatalf("file %s of %s: %d bytes %s, stated %+v", f.Format, batch, len(once.Content), once.SHA256, f)
	}
	return once.Content
}

// csvHolds fails unless the standard CSV has a row for each line of v's vouchers with its amounts.
func (w *glWorld) csvHolds(content []byte, v stlapi.GLExportView) {
	w.t.Helper()
	rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(content, []byte("\ufeff")))).ReadAll()
	w.must(err)
	column := map[string]int{}
	for i, name := range rows[0] {
		column[name] = i
	}
	n := 0
	for _, x := range v.Vouchers {
		for _, l := range x.Lines {
			if n++; n >= len(rows) {
				w.t.Fatalf("the CSV has %d rows", len(rows))
			}
			row := rows[n]
			if row[column["voucher_id"]] != x.VoucherID || row[column["account"]] != l.Account || row[column["side"]] != l.Side ||
				row[column["amount"]] != amountOf(l.AmountMinor) || row[column["book_amount"]] != amountOf(l.BookAmountMinor) || row[column["order_id"]] != l.OrderID {
				w.t.Errorf("CSV row %d %v, voucher %s line %+v", n, row, x.VoucherID, l)
			}
		}
	}
	if len(rows) != n+1 {
		w.t.Errorf("the CSV has %d rows, the batch %d lines", len(rows), n)
	}
}

// exportEvents checks the Outbox after the story: each change of a batch once, a command that changed nothing never.
func (w *glWorld) exportEvents(first, second int) {
	w.t.Helper()
	var got []string
	for _, e := range w.events("company.A", stlapi.Source) {
		p := e.Payload
		switch e.Type {
		case stlapi.EventGLExportPrepared:
			got = append(got, fmt.Sprintf("prepared %v v%v %v %v", p["batch_id"], p["aggregate_version"], p["target_system"], p["vouchers"]))
		case stlapi.EventGLExportDiscarded:
			got = append(got, fmt.Sprintf("discarded %v v%v %v", p["batch_id"], p["aggregate_version"], p["reason"]))
		case stlapi.EventGLExportReleased:
			got = append(got, fmt.Sprintf("released %v v%v %v", p["batch_id"], p["aggregate_version"], p["vouchers"]))
		case stlapi.EventGLExportNumbered:
			got = append(got, fmt.Sprintf("numbered %v v%v %v %d", p["batch_id"], p["aggregate_version"], p["status"], len(p["vouchers"].([]any))))
		}
	}
	want := []string{fmt.Sprintf("prepared gl.draft v1 kingdee %d", first), "discarded gl.draft v2 汇率取错，重新生成", fmt.Sprintf("prepared gl.1 v1 kingdee %d", first),
		fmt.Sprintf("released gl.1 v2 %d", first), "numbered gl.1 v3 released 1", fmt.Sprintf("numbered gl.1 v4 posted %d", first-1),
		fmt.Sprintf("prepared gl.2 v1 kingdee %d", second), fmt.Sprintf("released gl.2 v2 %d", second)}
	if !slices.Equal(got, want) {
		w.t.Errorf("events\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// rawBatch are the statements of batch id with one voucher of the receipt fund: debit 100, credit credit.
func rawBatch(id, fund string, credit int) []string {
	const scope = "current_setting('app.tenant_id'), current_setting('app.company_id'), "
	return []string{
		`INSERT INTO brant_stl.gl_export_batch (tenant_id, company_id, batch_id, status, version, posting_profile_id, posting_profile_revision,
			posting_profile_hash, target_system, voucher_word, time_zone, book_currency, book_minor_units, period_from, period_until, voucher_count,
			content_sha256, prepared_by_kind, prepared_by_id, prepare_epoch, prepared_at)
			SELECT ` + scope + `'` + id + `', 'prepared', 1, 'ledger', 1, repeat('a', 64), 'standard', '记', 'UTC', 'CNY', 2, now() - interval '2 hours',
			now() - interval '1 hour', 1, repeat('a', 64), 'human', 'raw', 1, now()`,
		`INSERT INTO brant_stl.gl_voucher (tenant_id, company_id, voucher_id, batch_id, seq, source, source_id, source_seq, event, voucher_date,
			business_date, summary, line_count, standing)
			SELECT ` + scope + `'` + id + `:0001', '` + id + `', 1, 'fund_record', '` + fund + `', 0, 'recorded', current_date, current_date, '收款', 2, true`,
		`INSERT INTO brant_stl.gl_voucher_line (tenant_id, company_id, voucher_id, seq, side, role, account_code, currency, minor_units, amount_minor,
			book_minor, missing)
			SELECT ` + scope + `'` + id + `:0001', x.seq, x.side, 'bank', '1002', 'CNY', 2, x.amount, x.amount, '{}'
			FROM (VALUES (1, 'debit', 100), (2, 'credit', ` + strconv.Itoa(credit) + `)) x(seq, side, amount)`,
	}
}

// Two batches prepared at once hold a fact once (STL-INV-017). An open transaction holds a voucher of the first fact, so
// both have collected the same facts when they wait for it. Once it rolls back, one of them stands and the other, which
// the command ledger runs again, holds what that one left: the longer batch the fact after the shorter one's period, the
// shorter nothing (GL_PERIOD_EMPTY).
func TestConcurrentGLExportsHoldAFactOnce(t *testing.T) {
	w := newGLWorld(t)
	for _, id := range []string{"fund.a", "fund.b"} {
		w.money(id, stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "10.00")
	}
	short := time.Now()
	w.money("fund.c", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "10.00")
	pid, release := w.holding(rawBatch("gl.held", "fund.a", 100)[:2]...)

	type result struct {
		id  string
		err error
	}
	results := make(chan result, 2)
	for id, until := range map[string]time.Time{"gl.short": short, "gl.long": time.Now()} {
		cmd := w.prepareCmd(id, w.from, until)
		go func() {
			_, err := w.stl.PrepareGLExport(w.treasury, cmd)
			results <- result{id, err}
		}()
	}
	for deadline := time.Now().Add(20 * time.Second); len(blockedBy(t, pid)) < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the two batches do not both wait for the first fact")
		}
	}
	release()
	outcome := map[string]error{}
	for range 2 {
		r := <-results
		outcome[r.id] = r.err
	}
	w.must(outcome["gl.long"]) // it always finds fund.c
	want := "fund.a gl.long, fund.b gl.long, fund.c gl.long"
	if outcome["gl.short"] == nil {
		want = "fund.a gl.short, fund.b gl.short, fund.c gl.long"
	} else {
		wantRefused(t, "the shorter batch after the longer", outcome["gl.short"], stlapi.CodeGLPeriodEmpty, "/args/from")
	}
	if got := w.sum(`SELECT string_agg(source_id || ' ' || batch_id, ', ' ORDER BY source_id) FROM brant_stl.gl_voucher WHERE standing`); got != want {
		t.Fatalf("the vouchers that stand: %s, want %s", got, want)
	}
}

// Discarding a batch and preparing one that reverses its voucher meet at the batch's row: whichever comes second sees what
// the first did. The batch prepared first holds the voucher it reverses, and the discard is refused; after the discard, the
// receipt's reversal has no voucher to name, and the receipt waits for a batch again.
func TestGLExportDiscardAndItsReverseVoucherMeet(t *testing.T) {
	w := newGLWorld(t)
	for _, discardFirst := range []bool{false, true} {
		n := map[bool]string{false: "a", true: "b"}[discardFirst]
		from := time.Now()
		w.money("fund."+n, stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "10.00")
		until := time.Now()
		w.prepare("gl."+n, from, until)
		w.must2(w.stl.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund." + n, ExpectedVersion: 1, Reason: "银行退回（合成）"}))
		pid, release := w.holding(`SELECT 1 FROM brant_stl.gl_export_batch WHERE batch_id = 'gl.` + n + `' FOR UPDATE`)
		cmd := w.prepareCmd("gl.red."+n, until, time.Now())
		prepared, discarded := make(chan error, 1), make(chan error, 1)
		steps := []func(){
			func() { _, err := w.stl.PrepareGLExport(w.treasury, cmd); prepared <- err },
			func() { _, err := w.discard(w.treasury, "gl."+n, 1); discarded <- err },
		}
		if discardFirst {
			slices.Reverse(steps)
		}
		for _, step := range steps { // the second waits behind the first
			go step()
			for deadline := time.Now().Add(20 * time.Second); len(blockedBy(t, pid)) == 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("nobody waits for the batch")
				}
			}
			pid = blockedBy(t, pid)[0]
		}
		release()
		w.must(<-prepared)
		err, reverses, standing := <-discarded, "gl."+n+":0001", 2
		if discardFirst {
			w.must(err)
			reverses, standing = "", 1
		} else {
			wantRefused(t, "discarding what a batch reverses", err, kernel.CodeInvalidState, "/args/batch_id")
		}
		if v := w.export("gl.red." + n).Vouchers[0]; v.Reverses != reverses || v.Event != "reversed" || v.Lines[0].BookAmountMinor != "-7100" {
			t.Errorf("discard first %v: the reverse voucher %+v", discardFirst, v)
		}
		if got := w.sum(`SELECT count(*)::text FROM brant_stl.gl_voucher WHERE standing AND source_id = 'fund.` + n + `'`); got != strconv.Itoa(standing) {
			t.Errorf("discard first %v: %s vouchers of the receipt stand", discardFirst, got)
		}
	}
}

// holding runs statements in a transaction of company.A and holds it open until release, which rolls it back.
func (w *glWorld) holding(statements ...string) (pid int32, release func()) {
	w.t.Helper()
	db, err := bentopg.NewDB(pgtest.AppPool(w.t))
	w.must(err)
	hold, pids, done := make(chan struct{}), make(chan int32, 1), make(chan error, 1)
	go func() {
		done <- bento.ScopeTransactor{DB: db, Scope: w.scope("company.A")}.WithinTransaction(context.Background(), func(ctx context.Context) error {
			exec, err := db.RequireExecutor(ctx)
			if err != nil {
				return err
			}
			for _, s := range statements {
				if _, err = exec.Exec(ctx, s); err != nil {
					return err
				}
			}
			var p int32
			if err = exec.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&p); err != nil {
				return err
			}
			pids <- p
			<-hold
			return context.Canceled
		})
	}()
	select {
	case pid = <-pids:
	case err := <-done:
		w.t.Fatalf("holder: %v", err)
	}
	release = sync.OnceFunc(func() {
		close(hold)
		if err := <-done; !errors.Is(err, context.Canceled) {
			w.t.Errorf("the holder did not roll back: %v", err)
		}
	})
	w.t.Cleanup(release)
	return pid, release
}

// What is refused, by whom and where, and that nothing is guessed: a missing account, a missing rate or one that does not
// apply is named, never filled in. A batch is prepared, seen and moved only with company data scope, released by another
// person than its preparer, never by an AI agent, and seen by no other company; a batch and the one that reverses it are
// released and discarded in order; the database holds the rules whatever the code does.
func TestGLExportRefusals(t *testing.T) {
	w := newGLWorld(t)
	w.money("fund.1", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "10.00")
	until := time.Now()
	commands := []string{stlapi.CommandPrepareGLExport, stlapi.CommandDiscardGLExport, stlapi.CommandReleaseGLExport, stlapi.CommandRecordGLPosted}
	all := append(slices.Clone(commands), stlapi.PermissionRead, "pol.read")
	agent := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.ledger"), Permissions: all, DataScope: "company"})
	own := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "clerk.own"), Permissions: all, DataScope: "own"})
	other := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "treasury.b"), Permissions: all, DataScope: "company"})

	second := stlRef(w.fxRate("usd.second", "USD", "CNY", "7.3", polapi.PurposeGLBooking))
	settlement := stlRef(w.fxRate("usd.settlement", "USD", "CNY", "7.0", polapi.PurposeSettlement))
	intoEUR := stlRef(w.fxRate("usd.eur", "USD", "EUR", "0.9", polapi.PurposeGLBooking))
	gaps := w.postingProfile("ledger.gaps", func(p *polapi.GLPostingProfile) {
		p.BankAccounts = p.BankAccounts[1:]
		p.Accounts = slices.DeleteFunc(p.Accounts, func(a polapi.PostingAccount) bool { return a.Role == polapi.PostingCustomerAdvances })
	})
	from := time.Now()
	later := stlRef(w.configure(w.editor, w.reviewer, polapi.KindFXRate, "usd.book", 2, from, from.Add(24*time.Hour), polapi.ConfigData{FXRate: &polapi.FXRate{
		FromCurrency: "USD", ToCurrency: "CNY", Rate: "7.2", Purpose: polapi.PurposeGLBooking, SourceName: "SYNTHETIC BOOK RATE",
		ObservedAt: kernel.FormatTimestamp(from)}}, true))
	for _, c := range []struct {
		what   string
		ctx    context.Context
		change func(*stlapi.PrepareGLExport)
		code   string
		path   string
		names  []string
	}{
		{"a period that is not over", w.treasury, func(c *stlapi.PrepareGLExport) { c.Until = kernel.FormatTimestamp(time.Now().Add(time.Hour)) },
			kernel.CodeInvalidKnownValue, "/args/until", nil},
		{"no rate for a currency of the period", w.treasury, func(c *stlapi.PrepareGLExport) { c.Rates = c.Rates[1:] }, stlapi.CodeFXScopeMismatch, "/args/rates",
			[]string{"USD"}},
		{"a rate of another purpose", w.treasury, func(c *stlapi.PrepareGLExport) { c.Rates = []stlapi.ConfigRef{settlement} }, stlapi.CodeFXScopeMismatch, "/args/rates/0",
			[]string{"gl_booking", "CNY"}},
		{"a rate into another currency", w.treasury, func(c *stlapi.PrepareGLExport) { c.Rates = []stlapi.ConfigRef{intoEUR} }, stlapi.CodeFXScopeMismatch, "/args/rates/0",
			[]string{"gl_booking", "CNY"}},
		{"two rates of a currency", w.treasury, func(c *stlapi.PrepareGLExport) { c.Rates = append(slices.Clone(c.Rates), second) }, kernel.CodeInvalidKnownValue,
			"/args/rates/2", []string{"USD"}},
		{"a revision that did not apply yet", w.treasury, func(c *stlapi.PrepareGLExport) { c.Rates = []stlapi.ConfigRef{later} }, stlapi.CodeReferenceStale, "/args/rates/0",
			[]string{"Revision 1"}},
		{"accounts the profile does not name", w.treasury, func(c *stlapi.PrepareGLExport) { c.PostingProfile = gaps }, stlapi.CodeGLAccountUnmapped,
			"/args/posting_profile", []string{"customer_advances", "bank.usd"}},
		{"a profile POL does not know", w.treasury, func(c *stlapi.PrepareGLExport) { c.PostingProfile.ConfigID = "ledger.none" }, kernel.CodeReferenceInvalid,
			"/args/posting_profile", nil},
		{"a person without the permission", w.sales, func(*stlapi.PrepareGLExport) {}, kernel.CodePermissionDenied, "/", nil},
		{"a person who sees only what is theirs", own, func(*stlapi.PrepareGLExport) {}, kernel.CodePermissionDenied, "/", nil},
		{"an AI agent", agent, func(*stlapi.PrepareGLExport) {}, kernel.CodePermissionDenied, "/", nil},
	} {
		cmd := w.prepareCmd("gl.1", w.from, until)
		c.change(&cmd)
		_, err := w.stl.PrepareGLExport(c.ctx, cmd)
		wantRefused(t, c.what, err, c.code, c.path)
		rej, _ := kernel.AsRejection(err)
		var reasons string
		for _, f := range rej.Fields {
			reasons += f.Reason + "\n"
		}
		for _, name := range c.names {
			if !strings.Contains(reasons, name) {
				t.Errorf("%s: %q does not name %s", c.what, reasons, name)
			}
		}
	}
	if n := w.count("company.A", "brant_stl.gl_export_batch"); n != 0 {
		t.Fatalf("%d batches of refused commands", n)
	}

	// treasury.2, who may do both, prepares; another releases.
	cmd := w.prepareCmd("gl.1", w.from, until)
	first, err := w.stl.PrepareGLExport(w.treasury2, cmd)
	w.must(err)
	if again, err := w.stl.PrepareGLExport(w.treasury2, cmd); err != nil || !again.Replayed || again.ActionID != first.ActionID {
		t.Fatalf("the same command again %+v %v", again, err)
	}
	_, err = w.stl.PrepareGLExport(w.treasury, w.prepareCmd("gl.1", w.from, until.Add(-time.Microsecond)))
	wantRefused(t, "the batch ID with another period", err, kernel.CodeInvalidState, "/args/batch_id")
	_, err = w.release(w.treasury2, "gl.1", 1)
	wantRefused(t, "the preparer", err, stlapi.CodeIndependentReviewRequired, "/args/batch_id")
	_, err = w.release(w.treasury, "gl.1", 1)
	wantRefused(t, "a person without credit_manager", err, kernel.CodePermissionDenied, "/")
	_, err = w.release(w.manager, "gl.1", 2)
	wantRefused(t, "a stale version", err, kernel.CodeVersionConflict, "/args/expected_version")
	number := stlapi.GLVoucherNumber{VoucherID: "gl.1:0001", ExternalNumber: "记-1", PostedOn: time.Now().UTC().Format(time.DateOnly)}
	for who, c := range map[string]struct {
		ctx        context.Context
		batch      string
		code, path string
	}{
		"an AI agent": {agent, "gl.1", kernel.CodePermissionDenied, "/"}, "a person who sees only what is theirs": {own, "gl.1", kernel.CodeNotFound, "/args/batch_id"},
		"another company": {other, "gl.1", kernel.CodeNotFound, "/args/batch_id"}, "a batch that is not there": {w.treasury2, "gl.none", kernel.CodeNotFound, "/args/batch_id"},
	} {
		_, err = w.discard(c.ctx, c.batch, 1)
		wantRefused(t, who+" discards", err, c.code, c.path)
		_, err = w.release(c.ctx, c.batch, 1)
		wantRefused(t, who+" releases", err, c.code, c.path)
		_, err = w.stl.RecordGLPosted(c.ctx, stlapi.RecordGLPosted{IdempotencyKey: w.key(), BatchID: c.batch, ExpectedVersion: 1,
			Vouchers: []stlapi.GLVoucherNumber{number}})
		wantRefused(t, who+" records a number", err, c.code, c.path)
	}
	for who, ctx := range map[string]context.Context{"a person who sees only what is theirs": own, "another company": other} {
		if page, err := w.stl.ListGLExports(ctx, stlapi.GLExportListQuery{}); err != nil || len(page.Exports) != 0 {
			t.Errorf("%s lists %+v %v", who, page, err)
		}
		_, err = w.stl.GetGLExport(ctx, "gl.1")
		wantRefused(t, who+" reads the batch", err, kernel.CodeNotFound, "/id")
	}

	// The receipt is undone: its reverse voucher holds the first batch, and waits for it.
	w.must2(w.stl.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.1", ExpectedVersion: 1, Reason: "银行退回（合成）"}))
	reversed := time.Now()
	w.rates = []stlapi.ConfigRef{later}
	w.prepare("gl.2", until, reversed)
	_, err = w.release(w.manager, "gl.2", 1)
	wantRefused(t, "a reverse voucher before what it reverses", err, kernel.CodeInvalidState, "/args/batch_id")
	_, err = w.discard(w.treasury, "gl.1", 1)
	wantRefused(t, "discarding what another batch reverses", err, kernel.CodeInvalidState, "/args/batch_id")
	w.must2(w.release(w.manager, "gl.1", 1))
	w.must2(w.release(w.manager, "gl.2", 1))
	if v := w.export("gl.2").Vouchers[0]; v.Lines[0].BookAmountMinor != "-7100" {
		t.Errorf("a reverse voucher at another rate than its original's: %+v", v.Lines[0]) // USD 10.00 at 7.1, though the period's rate is 7.2
	}
	for what, c := range map[string]struct {
		n          stlapi.GLVoucherNumber
		code, path string
	}{
		"a voucher of another batch": {stlapi.GLVoucherNumber{VoucherID: "gl.2:0001", ExternalNumber: "记-1", PostedOn: number.PostedOn}, kernel.CodeReferenceInvalid,
			"/args/vouchers/0/voucher_id"},
		"a date to come": {stlapi.GLVoucherNumber{VoucherID: "gl.1:0001", ExternalNumber: "记-1", PostedOn: time.Now().AddDate(0, 0, 2).Format(time.DateOnly)},
			kernel.CodeInvalidKnownValue, "/args/vouchers/0/posted_on"},
	} {
		_, err = w.numbered("gl.1", 2, c.n)
		wantRefused(t, what, err, c.code, c.path)
	}

	// A period that leaves a fact out says so, until another batch holds it.
	w.money("fund.2", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "10.00")
	gap := time.Now()
	w.money("fund.3", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "10.00")
	w.prepare("gl.4", gap, time.Now())
	if n := w.export("gl.4").WaitingFacts; n != 1 {
		t.Errorf("%d facts wait before the gap's end, want fund.2", n)
	}
	w.prepare("gl.3", reversed, gap)
	if n := w.export("gl.4").WaitingFacts; n != 0 {
		t.Errorf("%d facts wait once fund.2 is exported", n)
	}

	// The database.
	w.must2(w.numbered("gl.2", 2, stlapi.GLVoucherNumber{VoucherID: "gl.2:0001", ExternalNumber: "记-2", PostedOn: number.PostedOn}))
	for _, table := range []string{"gl_export_batch", "gl_export_rate", "gl_voucher", "gl_voucher_line", "gl_voucher_number", "gl_export_file"} {
		if a, b := w.count("company.A", "brant_stl."+table), w.count("company.B", "brant_stl."+table); a == 0 || b != 0 {
			t.Errorf("%s: company.A sees %d rows, company.B %d", table, a, b)
		}
	}
	if err = w.world.exec("company.B", strings.Replace(rawBatch("gl.b", "fund.b", 100)[0], "current_setting('app.company_id')", "'company.A'", 1)); err == nil ||
		!strings.Contains(err.Error(), "row-level security") {
		t.Errorf("a batch written for another company: %v", err)
	}
	const posting = `UPDATE brant_stl.gl_export_batch SET status = 'posted', version = version + 1, posted_by_kind = 'human', posted_by_id = 'raw', post_epoch = 1,
		posted_at = now() WHERE batch_id = `
	for what, c := range map[string]struct {
		statements []string
		want       string
	}{
		"a voucher that does not balance":           {rawBatch("gl.raw", "fund.raw", 99), "STL-INV-016"},
		"a second voucher of a fact":                {rawBatch("gl.raw", "fund.2", 100), "gl_voucher_fact"},
		"a batch without the vouchers it states":    {rawBatch("gl.raw", "fund.raw", 100)[:1], "does not hold the vouchers it states"},
		"a voucher without its lines":               {rawBatch("gl.raw", "fund.raw", 100)[:2], "does not hold the vouchers it states"},
		"a voucher that stops standing":             {[]string{`UPDATE brant_stl.gl_voucher SET standing = false WHERE batch_id = 'gl.3'`}, "a voucher never changes"},
		"a voucher given to another fact":           {[]string{`UPDATE brant_stl.gl_voucher SET source_id = 'x' WHERE batch_id = 'gl.3'`}, "permission denied"},
		"a voucher deleted":                         {[]string{`DELETE FROM brant_stl.gl_voucher`}, "permission denied"},
		"a batch posted without the numbers":        {[]string{posting + `'gl.1'`}, "does not hold the vouchers it states"},
		"a batch posted before its release":         {[]string{posting + `'gl.3'`}, "SM-STL-GL-EXPORT"},
		"a number for a batch that is not released": {[]string{rawNumber("gl.3:0001")}, "written once"},
		"the last number of a batch not posted":     {[]string{rawNumber("gl.1:0001")}, "posted with the last number"},
		"a line more in an exported voucher": {[]string{`INSERT INTO brant_stl.gl_voucher_line SELECT tenant_id, company_id, voucher_id, 3, side, role, account_code,
			currency, minor_units, amount_minor, book_minor, customer_id, supplier_id, order_id, missing FROM brant_stl.gl_voucher_line WHERE voucher_id = 'gl.1:0001'
			AND seq = 1`}, "written once"},
		"a release by the preparer": {[]string{`UPDATE brant_stl.gl_export_batch SET status = 'released', version = version + 1, released_by_kind = 'human',
			released_by_id = prepared_by_id, release_epoch = 1, released_at = now() WHERE batch_id = 'gl.3'`}, "check constraint"},
	} {
		if err := w.exec(c.statements...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", what, err, c.want)
		}
	}
	w.must(w.exec(rawBatch("gl.raw", "fund.raw", 100)...)) // the same batch is accepted when it balances
}

func rawNumber(voucher string) string {
	return `INSERT INTO brant_stl.gl_voucher_number (tenant_id, company_id, voucher_id, external_number, posted_on, recorded_by_kind, recorded_by_id, record_epoch,
		recorded_at) SELECT current_setting('app.tenant_id'), current_setting('app.company_id'), '` + voucher + `', '记-1', current_date, 'human', 'raw', 1, now()`
}

// Over HTTP with OIDC access tokens on the composed platform: the treasurer prepares (replayed and reconciled with the same
// action), the credit manager releases, the treasurer lists, reads and downloads the batch — the bytes whose SHA-256 the
// header states — and records the ledger's number. An AI agent holding every permission is refused each command.
func TestGLExportOverHTTP(t *testing.T) {
	w := newGLWorld(t)
	w.money("fund.http", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "100.00")
	until := time.Now()
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.ledger"), DataScope: "company", Permissions: []string{
		stlapi.CommandPrepareGLExport, stlapi.CommandDiscardGLExport, stlapi.CommandReleaseGLExport, stlapi.CommandRecordGLPosted, stlapi.PermissionRead, "pol.read"}})
	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	treasurer := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "treasury.1", "human"), n: 300}
	manager := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "manager.1", "human"), n: 400}
	agent := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "agent.ledger", "ai"), n: 500}

	ref := func(r stlapi.ConfigRef) map[string]any {
		return map[string]any{"kind": r.Kind, "id": r.ConfigID, "revision": r.Revision}
	}
	prepare := map[string]any{"batch_id": "gl.http", "posting_profile": ref(w.profile), "from": kernel.FormatTimestamp(w.from),
		"until": kernel.FormatTimestamp(until), "rates": []any{ref(w.rates[0])}}
	release := map[string]any{"batch_id": "gl.http", "expected_version": 1}
	record := map[string]any{"batch_id": "gl.http", "expected_version": 2, "vouchers": []any{map[string]any{"voucher_id": "gl.http:0001", "external_number": "记-0012",
		"posted_on": time.Now().UTC().Format(time.DateOnly)}}}
	for command, args := range map[string]map[string]any{stlapi.CommandPrepareGLExport: prepare, stlapi.CommandReleaseGLExport: release,
		stlapi.CommandRecordGLPosted: record, stlapi.CommandDiscardGLExport: {"batch_id": "gl.http", "expected_version": 1, "reason": "x"}} {
		if status, out := agent.try("stl", stlapi.Contract, command, args); status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
			t.Errorf("an agent's %s: %d %v", command, status, out)
		}
	}
	const commands, exports = "/api/brant/v1/stl/commands/", "/api/brant/v1/stl/gl_exports"
	envelope := map[string]any{"contract": stlapi.Contract, "command": stlapi.CommandPrepareGLExport, "idempotency_key": "gl.http.prepare", "args": prepare}
	status, prepared := treasurer.do("POST", commands+stlapi.CommandPrepareGLExport, envelope)
	if status != http.StatusOK || prepared["object_id"] != "gl.http" || prepared["status"] != stlapi.GLExportPrepared || prepared["row_version"] != float64(1) {
		t.Fatalf("gl_export.prepare %d %v", status, prepared)
	}
	if status, again := treasurer.do("POST", commands+stlapi.CommandPrepareGLExport, envelope); status != http.StatusOK || again["action_id"] != prepared["action_id"] ||
		again["replayed"] != true {
		t.Errorf("the same request again %d %v", status, again)
	}
	if status, rec := treasurer.do("POST", commands+stlapi.CommandPrepareGLExport+"/reconcile", envelope); status != http.StatusOK || rec["state"] != "committed" ||
		rec["action_id"] != prepared["action_id"] {
		t.Errorf("reconcile %d %v", status, rec)
	}
	if status, out := treasurer.try("stl", stlapi.Contract, stlapi.CommandReleaseGLExport, release); status != http.StatusForbidden {
		t.Errorf("the treasurer releases: %d %v", status, out)
	}
	if status, out := treasurer.do("GET", exports+"/gl.http/file?format=csv", nil); status != http.StatusUnprocessableEntity || out["code"] != kernel.CodeInvalidState {
		t.Errorf("a file before the release: %d %v", status, out)
	}
	manager.command("stl", stlapi.Contract, stlapi.CommandReleaseGLExport, release)

	status, list := treasurer.do("GET", exports+"?status=released&q=fund.http", nil)
	entries, _ := list["exports"].([]any)
	if status != http.StatusOK || len(entries) != 1 || entries[0].(map[string]any)["batch_id"] != "gl.http" || entries[0].(map[string]any)["voucher_count"] != float64(1) {
		t.Fatalf("gl_export.list %d %v", status, list)
	}
	status, view := treasurer.do("GET", exports+"/gl.http", nil)
	vouchers, _ := view["vouchers"].([]any)
	if status != http.StatusOK || view["status"] != stlapi.GLExportReleased || len(vouchers) != 1 || vouchers[0].(map[string]any)["source_id"] != "fund.http" ||
		vouchers[0].(map[string]any)["lines"].([]any)[0].(map[string]any)["book_amount_minor"] != "71000" {
		t.Fatalf("gl_export.get %d %v", status, view)
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL+exports+"/gl.http/file?format=kingdee", nil)
	w.must(err)
	req.Header.Set("Authorization", "Bearer "+treasurer.token)
	resp, err := http.DefaultClient.Do(req)
	w.must(err)
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	w.must(err)
	hash := sha256.Sum256(content)
	if h := resp.Header; resp.StatusCode != http.StatusOK || h.Get("X-Content-SHA256") != hex.EncodeToString(hash[:]) || h.Get("Content-Type") != "text/csv; charset=utf-8" ||
		h.Get("Content-Disposition") != `attachment; filename="gl-export_gl.http_kingdee.csv"` || !bytes.HasPrefix(content, []byte("\ufeff\"凭证日期\"")) {
		t.Fatalf("the file %d %v %q", resp.StatusCode, resp.Header, content)
	}
	if status, out := treasurer.do("GET", exports+"/gl.http/file?format=yonyou", nil); status != http.StatusUnprocessableEntity || out["code"] != kernel.CodeInvalidKnownValue {
		t.Errorf("another ledger's layout: %d %v", status, out)
	}
	if out := treasurer.command("stl", stlapi.Contract, stlapi.CommandRecordGLPosted, record); out["status"] != stlapi.GLExportPosted || out["row_version"] != float64(3) {
		t.Errorf("gl_export.record_posted %v", out)
	}
}
