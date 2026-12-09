//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The formal numbers of STL's documents (S7-12 batch 4; Context Map R33, NumberIssue v1): settlement.confirm numbers a
// customer statement (sales_statement) or a supplier statement (purchase_statement) by the statement's kind, fund.record
// a receipt voucher (fund_receipt) or a payment voucher (fund_payment) by the direction of the money, credit.confirm a
// credit note, charge.confirm a charge and payable_adjustment.confirm a payable adjustment — each in its preparation,
// before STL's transaction, from the company's one rule in force for the type (settlementNumbers: ARS-, APS-, CN-, RV-,
// PV-, CHG-, APA-).
//
// The world is R8's (stand-ins for TRD, FUL, PUR and CNX's purchase invoices; s5r_stl_settlement_integration_test.go)
// with S-A's order (order.sa: 100 PCS at USD 10.00; PUR's commitment.sa buys them for CNY 4,000.00, delivery.sa), its
// two shipments of 60 and 40, and sales.1 (sales_clerk), who requests credit notes. treasury.1 (treasury) confirms
// statements and charges and records funds; manager.1 (credit_manager) confirms credit notes and adjustments;
// treasury.2 holds both templates.

type stlNumberWorld struct {
	*r8World
	order stl.Order
	sales context.Context
}

func newStlNumberWorld(t *testing.T) *stlNumberWorld {
	t.Helper()
	w := &stlNumberWorld{r8World: newR8World(t)}
	w.order = w.saOrder()
	w.ful.shipped(w.order, "shipment.60", "60", "60000", time.Now().Add(-48*time.Hour))
	w.ful.shipped(w.order, "shipment.40", "40", "40000", time.Now().Add(-24*time.Hour))
	w.sales = w.assign("sales.1", "sales_clerk")
	return w
}

func (w *stlNumberWorld) purchaseCmd(id string) stlapi.ConfirmSettlement {
	return stlapi.ConfirmSettlement{IdempotencyKey: w.key(), StatementID: id, StatementKind: stlapi.StatementPurchase,
		Sources: []stlapi.SettlementSourceRef{{DeliveryID: "delivery.sa", LineID: "L1", Version: 1}}}
}

// numberOrNone is the number a read answered, "" when the document does not exist.
func (w *stlNumberWorld) numberOrNone(number string, err error) string {
	w.t.Helper()
	if code(err) == kernel.CodeNotFound {
		return ""
	}
	w.must(err)
	return number
}

func (w *stlNumberWorld) statementNumber(id string) string {
	w.t.Helper()
	v, err := w.stl.GetStatement(w.treasury, id)
	return w.numberOrNone(v.Number, err)
}

func (w *stlNumberWorld) fundNumber(id string) string {
	w.t.Helper()
	v, err := w.stl.GetFundRecord(w.treasury, id)
	return w.numberOrNone(v.Number, err)
}

func (w *stlNumberWorld) noteNumber(id string) string {
	w.t.Helper()
	v, err := w.stl.GetCreditNote(w.treasury, id)
	w.must(err)
	return v.Number
}

func (w *stlNumberWorld) chargeNumber(id string) string {
	w.t.Helper()
	v, err := w.stl.GetCharge(w.treasury, id)
	w.must(err)
	return v.Number
}

// adjustmentNumber is the number of adjustment id of purchase statement statement, as the payable's read shows it.
func (w *stlNumberWorld) adjustmentNumber(statement, id string) string {
	w.t.Helper()
	p, err := w.withCNX.GetPayable(w.treasury, statement)
	w.must(err)
	for _, a := range p.Adjustments {
		if a.AdjustmentID == id {
			return a.Number
		}
	}
	w.t.Fatalf("payable %s has no adjustment %s", statement, id)
	return ""
}

// drawnCmd is fund.record of a record of kind drawn on source (refund, returned remittance) in USD on the company's USD
// account.
func (w *stlNumberWorld) drawnCmd(id, kind, source, amount string) stlapi.RecordFund {
	return stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: id, FundKind: kind, SourceFundRecordID: source, Currency: stlRef(w.usd),
		BankAccount: stlRef(w.bankUSD), ReceivedAmount: amount, ValueDate: kernel.FormatTimestamp(time.Now()), BankReference: "ref." + id,
		EvidenceIDs: []string{w.advice}}
}

// stlEvent returns the payload of the last STL event of type typ that names id in member key, nil when there is none.
func (w *stlNumberWorld) stlEvent(typ, key, id string) map[string]any {
	return w.eventOf(stlapi.Source, typ, key, id)
}

// A statement is confirmed with its number, of the document type of its kind: a sales statement's from the company's
// rule for customer statements (ARS-), a purchase statement's from its rule for supplier statements (APS-), each
// counting on its own; POL's record of the statement ID is of that type and of no other. A confirmation refused — of
// a source line FUL or PUR does not show, of a line a standing statement settles, under a statement ID taken (by
// another actor too, who does not see the statement) — takes no number; the same command again is replayed and the
// same request under another key refused as before, with no second number. The reads, the order's settlement position
// and the event that announces the statement show the number; the catalogue says settlement.confirm takes both types.
// The statement keeps its number when it is reversed; a statement of the lines its reversal freed is a new statement
// with a number of its own.
func TestStatementsAreConfirmedWithTheirNumbers(t *testing.T) {
	w := newStlNumberWorld(t)
	_, err := w.stl.ConfirmSettlement(w.treasury, salesCmd(w.key(), "st.none", "shipment.none"))
	wantRefused(t, "a line FUL does not show", err, kernel.CodeReferenceInvalid, "/args/sources/0")
	bad := w.purchaseCmd("st.none")
	bad.Sources[0].DeliveryID = "delivery.none"
	_, err = w.stl.ConfirmSettlement(w.treasury, bad)
	wantRefused(t, "a line PUR does not show", err, kernel.CodeReferenceInvalid, "/args/sources/0")
	if n, m := w.issuedOf(polapi.DocumentTypeSalesStatement), w.issuedOf(polapi.DocumentTypePurchaseStatement); n+m != 0 {
		t.Fatalf("refused confirmations took %d + %d numbers", n, m)
	}

	cmd := salesCmd(w.key(), "st.60", "shipment.60")
	first, err := w.stl.ConfirmSettlement(w.treasury, cmd)
	w.must(err)
	again, err := w.stl.ConfirmSettlement(w.treasury, cmd)
	w.must(err)
	cmd.IdempotencyKey = w.key()
	_, err = w.stl.ConfirmSettlement(w.treasury, cmd)
	wantRefused(t, "the same request under another key", err, kernel.CodeInvalidState, "/args/statement_id")
	_, err = w.stl.ConfirmSettlement(w.treasury, salesCmd(w.key(), "st.dup", "shipment.60"))
	wantRefused(t, "a line a standing statement settles", err, stlapi.CodeSettlementSourceDuplicate, "/args/sources/0")
	own := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "treasury.own"),
		Permissions: []string{stlapi.CommandConfirmSettlement, stlapi.PermissionRead, "number.issue"}, DataScope: authorizationScope("own")})
	_, err = w.stl.ConfirmSettlement(own, salesCmd(w.key(), "st.60", "shipment.40"))
	wantRefused(t, "a statement ID taken, by an actor who does not see it", err, kernel.CodeInvalidState, "/args/statement_id")
	purchase, err := w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.purchase"))
	w.must(err)
	if first.Replayed || !again.Replayed || purchase.StatementKind != stlapi.StatementPurchase || w.statementNumber("st.60") != numberOf("ARS-", 1) ||
		w.statementNumber("st.purchase") != numberOf("APS-", 1) || w.issuedOf(polapi.DocumentTypeSalesStatement) != 1 ||
		w.issuedOf(polapi.DocumentTypePurchaseStatement) != 1 {
		t.Fatalf("st.60 %q, st.purchase %q: %+v %+v", w.statementNumber("st.60"), w.statementNumber("st.purchase"), first, again)
	}
	if got := w.numbersFor(w.treasury, polapi.DocumentTypePurchaseStatement, "st.60"); len(got) != 0 {
		t.Fatalf("a sales statement took a number of the purchase type: %v", got)
	}
	if got := w.numbersFor(w.treasury, polapi.DocumentTypeSalesStatement, "st.purchase"); len(got) != 0 {
		t.Fatalf("a purchase statement took a number of the sales type: %v", got)
	}
	if got := w.numbersFor(w.treasury, polapi.DocumentTypeSalesStatement, "st.60"); !slices.Equal(got, []string{numberOf("ARS-", 1)}) {
		t.Fatalf("POL's record of st.60: %v", got)
	}
	w.settle("st.40", "shipment.40")
	if n := w.statementNumber("st.40"); n != numberOf("ARS-", 2) {
		t.Fatalf("st.40: %q", n)
	}

	// The reads and the event.
	r, err := w.stl.GetReceivable(w.treasury, "st.60")
	w.must(err)
	p, err := w.stl.GetPayable(w.treasury, "st.purchase")
	w.must(err)
	pos := w.position("order.sa")
	numbers := map[string]string{}
	for _, b := range slices.Concat(pos.Receivables, pos.Payables) {
		numbers[b.StatementID] = b.Number
	}
	if r.Number != numberOf("ARS-", 1) || p.Number != numberOf("APS-", 1) || numbers["st.60"] != numberOf("ARS-", 1) ||
		numbers["st.40"] != numberOf("ARS-", 2) || numbers["st.purchase"] != numberOf("APS-", 1) {
		t.Fatalf("receivable %q, payable %q, the order's position %v", r.Number, p.Number, numbers)
	}
	for id, want := range map[string]string{"st.60": numberOf("ARS-", 1), "st.purchase": numberOf("APS-", 1)} {
		if e := w.stlEvent(stlapi.EventSettlementConfirmed, "statement_id", id); e == nil || e["number"] != want {
			t.Fatalf("settlement_confirmed.v1 of %s: %v", id, e)
		}
	}
	for _, docType := range []string{polapi.DocumentTypeSalesStatement, polapi.DocumentTypePurchaseStatement} {
		if by := w.numberedBy(w.treasury, docType); !slices.Equal(by, []string{stlapi.CommandConfirmSettlement}) {
			t.Fatalf("the catalogue of %s: %v", docType, by)
		}
	}

	// Reversed, the statement keeps its number; the lines it freed are settled again by a new statement.
	_, err = w.reverse(w.treasury2, "st.40", 1)
	w.must(err)
	w.settle("st.40.again", "shipment.40")
	if a, b := w.statementNumber("st.40"), w.statementNumber("st.40.again"); a != numberOf("ARS-", 2) || b != numberOf("ARS-", 3) ||
		w.issuedOf(polapi.DocumentTypeSalesStatement) != 3 {
		t.Fatalf("after the reversal: st.40 %q, st.40.again %q", a, b)
	}
}

// A fund record is recorded with its number, of the document type of the money's direction (fundrecord.Record): money
// in — a receipt, a non-goods receipt, a conversion, a returned remittance of a payment — takes a receipt voucher's
// number (RV-), money out — a payment, a refund, a returned remittance of a receipt — a payment voucher's (PV-). The
// kind the request names does not decide it: two returned remittances take one each. A record refused — under a taken
// ID, a refund beyond what is available, of a source the actor does not see, under a bank reference the account has
// — takes no number. The number is kept through the resolution of a difference and the record's reversal; the read,
// FundRecordRef v1 and the event show it; the catalogue says fund.record takes both types.
func TestFundRecordsAreRecordedWithTheirNumbers(t *testing.T) {
	w := newStlNumberWorld(t)
	receipt := w.receiptCmd("fund.r", "500.00")
	receipt.RemittedAmount = "502.00"
	_, err := w.stl.RecordFund(w.treasury, receipt)
	w.must(err)
	w.payment("fund.p", "supplier.sa", "400.00")
	nonGoods := w.receiptCmd("fund.ng", "10.00")
	nonGoods.FundKind = stlapi.FundNonGoods
	_, err = w.stl.RecordFund(w.treasury, nonGoods)
	w.must(err)
	for _, c := range []stlapi.RecordFund{w.drawnCmd("fund.refund", stlapi.FundRefund, "fund.r", "50.00"),
		w.drawnCmd("fund.back.r", stlapi.FundReturnedRemittance, "fund.r", "20.00")} {
		_, err = w.stl.RecordFund(w.treasury, c)
		w.must(err)
	}
	back := w.drawnCmd("fund.back.p", stlapi.FundReturnedRemittance, "fund.p", "40.00")
	back.Currency, back.BankAccount = stlRef(w.cny), stlRef(w.bankPay)
	_, err = w.stl.RecordFund(w.treasury, back)
	w.must(err)
	w.convert("fund.fx", "fund.r", "100.00", "7.0", "700.00")

	refused := []struct {
		what, code, path string
		ctx              context.Context
		cmd              stlapi.RecordFund
	}{
		{"a taken ID", kernel.CodeInvalidState, "/args/fund_record_id", w.treasury, w.receiptCmd("fund.r", "1.00")},
		{"a refund beyond what is available", stlapi.CodeApplicationExceedsAvailable, "/args/received_amount", w.treasury,
			w.drawnCmd("fund.x", stlapi.FundRefund, "fund.r", "1000.00")},
		{"a bank reference the account has", stlapi.CodeBusinessKeyConflict, "/args/bank_reference", w.treasury, func() stlapi.RecordFund {
			c := w.receiptCmd("fund.x", "1.00")
			c.BankReference = "ref.fund.r"
			return c
		}()},
	}
	own := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "treasury.own"),
		Permissions: []string{stlapi.CommandRecordFund, stlapi.PermissionRead, "evd.read", "pty.read", "pol.read", "number.issue"},
		DataScope:   authorizationScope("own")})
	refused = append(refused, struct {
		what, code, path string
		ctx              context.Context
		cmd              stlapi.RecordFund
	}{"a source the actor does not see", kernel.CodeReferenceInvalid, "/args/source_fund_record_id", own,
		w.drawnCmd("fund.x", stlapi.FundRefund, "fund.r", "1.00")})
	for _, x := range refused {
		_, err = w.stl.RecordFund(x.ctx, x.cmd)
		wantRefused(t, x.what, err, x.code, x.path)
	}

	want := map[string]string{"fund.r": numberOf("RV-", 1), "fund.p": numberOf("PV-", 1), "fund.ng": numberOf("RV-", 2),
		"fund.refund": numberOf("PV-", 2), "fund.back.r": numberOf("PV-", 3), "fund.back.p": numberOf("RV-", 3), "fund.fx": numberOf("RV-", 4)}
	for id, n := range want {
		docType, other := polapi.DocumentTypeFundReceipt, polapi.DocumentTypeFundPayment
		if strings.HasPrefix(n, "PV-") {
			docType, other = other, docType
		}
		if got := w.fundNumber(id); got != n || !slices.Equal(w.numbersFor(w.treasury, docType, id), []string{n}) ||
			len(w.numbersFor(w.treasury, other, id)) != 0 {
			t.Fatalf("%s: %q (want %q); POL %v of %s, %v of %s", id, got, n, w.numbersFor(w.treasury, docType, id), docType,
				w.numbersFor(w.treasury, other, id), other)
		}
		if e := w.stlEvent(stlapi.EventFundRecorded, "fund_record_id", id); e == nil || e["number"] != n {
			t.Fatalf("fund_recorded.v1 of %s: %v", id, e)
		}
	}
	if r, p := w.issuedOf(polapi.DocumentTypeFundReceipt), w.issuedOf(polapi.DocumentTypeFundPayment); r != 4 || p != 3 {
		t.Fatalf("%d receipt and %d payment vouchers", r, p)
	}

	// Kept through a resolution of the difference and the record's reversal.
	_, err = w.resolve(w.manager, "fund.r", 1, "2.00")
	w.must(err)
	_, err = w.stl.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.ng", ExpectedVersion: 1, Reason: "重复登记"})
	w.must(err)
	refs, err := w.stl.ResolveFundRecords(w.treasury, []string{"fund.r", "fund.ng"})
	w.must(err)
	if refs["fund.r"].Number != want["fund.r"] || refs["fund.r"].Status != stlapi.FundDifferenceResolved || refs["fund.ng"].Number != want["fund.ng"] ||
		!refs["fund.ng"].Reversed() {
		t.Fatalf("FundRecordRef v1: %+v", refs)
	}
	for _, docType := range []string{polapi.DocumentTypeFundReceipt, polapi.DocumentTypeFundPayment} {
		if by := w.numberedBy(w.treasury, docType); !slices.Equal(by, []string{stlapi.CommandRecordFund}) {
			t.Fatalf("the catalogue of %s: %v", docType, by)
		}
	}
}

// A credit note, a charge and a payable adjustment take their numbers as they are confirmed: CN-, CHG-, APA-. Requested,
// recorded, billed, allocated or rejected, they have none; a confirmation refused — by the requester, by an agent, at
// another version, of a credit note beyond the receivable's room — takes none. Confirmed, each keeps its number (a
// charge through a later allocation). The reads — the credit note, the statement's credit notes, CreditNoteRef v1, the
// charge, the payable's and the statement's adjustments — and the events show them: credit_confirmed.v1
// credit_note_number, payable_adjustment_confirmed.v1 adjustment_number, charge_allocated.v1 number (charge.confirm
// publishes no event; an allocation before the confirmation names none).
func TestCreditNotesChargesAndAdjustmentsAreConfirmedWithTheirNumbers(t *testing.T) {
	w := newStlNumberWorld(t)
	w.settle("st.60", "shipment.60")
	_, err := w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
	w.must(err)

	// Credit notes.
	for _, id := range []string{"cn.1", "cn.rejected"} {
		_, err = w.requestCredit(w.sales, id, "st.60", "order.sa", stlapi.CreditReturn, "100.00")
		w.must(err)
	}
	self := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "clerk.manager"),
		Permissions: []string{stlapi.CommandRequestCreditNote, stlapi.CommandConfirmCredit, stlapi.PermissionRead, "evd.read", "number.issue"},
		DataScope:   "company"})
	_, err = w.requestCredit(self, "cn.self", "st.60", "order.sa", stlapi.CreditClaim, "1.00")
	w.must(err)
	_, err = w.decideCredit(self, "cn.self", 1, stlapi.DecisionConfirm)
	wantRefused(t, "the requester confirms", err, stlapi.CodeIndependentReviewRequired, "/args/credit_note_id")
	_, err = w.decideCredit(w.manager, "cn.1", 2, stlapi.DecisionConfirm)
	wantRefused(t, "another version", err, kernel.CodeVersionConflict, "/args/expected_version")
	_, err = w.requestCredit(w.sales, "cn.big", "st.60", "order.sa", stlapi.CreditReturn, "501.00")
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.rejected", 1, stlapi.DecisionReject)
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.1", 1, stlapi.DecisionConfirm)
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.big", 1, stlapi.DecisionConfirm)
	wantRefused(t, "beyond the room", err, stlapi.CodeApplicationExceedsOpen, "/args/amount")
	if a, b, c := w.noteNumber("cn.1"), w.noteNumber("cn.rejected"), w.noteNumber("cn.big"); a != numberOf("CN-", 1) || b != "" || c != "" ||
		w.issuedOf(polapi.DocumentTypeCreditNote) != 1 {
		t.Fatalf("credit notes: %q %q %q, %d numbers", a, b, c, w.issuedOf(polapi.DocumentTypeCreditNote))
	}
	st, err := w.stl.GetStatement(w.treasury, "st.60")
	w.must(err)
	listed := map[string]string{}
	for _, n := range st.CreditNotes {
		listed[n.CreditNoteID] = n.Number
	}
	refs, err := w.stl.ResolveCreditNotes(w.treasury, []string{"cn.1"})
	w.must(err)
	if listed["cn.1"] != numberOf("CN-", 1) || listed["cn.rejected"] != "" || refs["cn.1"].Number != numberOf("CN-", 1) || st.Number != numberOf("ARS-", 1) {
		t.Fatalf("the statement's credit notes %v, CreditNoteRef v1 %+v, the statement %q", listed, refs["cn.1"], st.Number)
	}
	if e := w.stlEvent(stlapi.EventCreditConfirmed, "credit_note_id", "cn.1"); e == nil || e["credit_note_number"] != numberOf("CN-", 1) ||
		e["statement_id"] != "st.60" {
		t.Fatalf("credit_confirmed.v1: %v", e)
	}

	// Charges: an estimate allocated, billed, confirmed and allocated again.
	w.saEstimate()
	_, err = w.allocate(w.officer, "freight.sa", 1, stlapi.AllocationByQuantity, stlapi.AllocationLine{LineID: "a1",
		Target: shipmentTarget("order.sa", "shipment.60"), Weight: "60"})
	w.must(err)
	if e := w.stlEvent(stlapi.EventChargeAllocated, "charge_id", "freight.sa"); e == nil || e["number"] != nil {
		t.Fatalf("charge_allocated.v1 before the confirmation: %v", e)
	}
	_, err = w.record(w.officer, w.billOf("freight.sa", 2, "BILL-SA", "650.00", "2026-11-10"))
	w.must(err)
	_, err = w.confirmCharge(w.agent, "freight.sa", 3)
	wantRefused(t, "an agent", err, kernel.CodePermissionDenied, "/")
	_, err = w.confirmCharge(w.treasury, "freight.sa", 2)
	wantRefused(t, "another version", err, kernel.CodeVersionConflict, "/args/expected_version")
	if n := w.chargeNumber("freight.sa"); n != "" || w.issuedOf(polapi.DocumentTypeCharge) != 0 {
		t.Fatalf("the charge before its confirmation: %q", n)
	}
	_, err = w.confirmCharge(w.treasury, "freight.sa", 3)
	w.must(err)
	_, err = w.confirmCharge(w.treasury, "freight.sa", 4)
	wantRefused(t, "confirmed again", err, kernel.CodeInvalidState, "/args/charge_id")
	_, err = w.allocate(w.officer, "freight.sa", 4, stlapi.AllocationByQuantity, stlapi.AllocationLine{LineID: "a1",
		Target: shipmentTarget("order.sa", "shipment.60"), Weight: "60"}, stlapi.AllocationLine{LineID: "a2",
		Target: shipmentTarget("order.sa", "shipment.40"), Weight: "40"})
	w.must(err)
	if n := w.chargeNumber("freight.sa"); n != numberOf("CHG-", 1) || w.issuedOf(polapi.DocumentTypeCharge) != 1 {
		t.Fatalf("the charge: %q, %d numbers", n, w.issuedOf(polapi.DocumentTypeCharge))
	}
	if e := w.stlEvent(stlapi.EventChargeAllocated, "charge_id", "freight.sa"); e == nil || e["number"] != numberOf("CHG-", 1) {
		t.Fatalf("charge_allocated.v1 after the confirmation: %v", e)
	}

	// Payable adjustments, on the red invoice CNX shows.
	blue := stl.PurchaseInvoice{PurchaseInvoiceID: "inv.blue", Status: "verified", Colour: "blue", Number: "SYN0001", SupplierPartyID: "supplier.sa",
		CurrencyCode: "CNY", Matches: []stl.PurchaseInvoiceMatch{{LineNo: 1, CommitmentID: "commitment.sa", OrderLineID: "L1"}},
		Reversal: "partial", ReversedBy: []string{"inv.red"}}
	red := stl.PurchaseInvoice{PurchaseInvoiceID: "inv.red", Status: "verified", Colour: "red", Number: "SYN0002", SupplierPartyID: "supplier.sa",
		CurrencyCode: "CNY", RedOf: "inv.blue"}
	w.invoices.set(blue, red)
	for _, id := range []string{"adj.1", "adj.rejected"} {
		_, err = w.withCNX.RequestPayableAdjustment(w.treasury, stlapi.RequestPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: id,
			StatementID: "st.p", AdjustmentKind: stlapi.AdjustmentPriceAllowance, Amount: "200.00", PurchaseInvoiceID: "inv.red",
			Basis: "工厂价格折让（合成）", EvidenceIDs: []string{w.bill}})
		w.must(err)
	}
	decide := func(ctx context.Context, id string, version int64, decision string) error {
		_, err := w.withCNX.ConfirmPayableAdjustment(ctx, stlapi.ConfirmPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: id,
			ExpectedVersion: version, Decision: decision, Reason: "红票核对一致"})
		return err
	}
	w.must(decide(w.manager, "adj.rejected", 1, stlapi.DecisionReject))
	wantRefused(t, "another version", decide(w.manager, "adj.1", 2, stlapi.DecisionConfirm), kernel.CodeVersionConflict, "/args/expected_version")
	w.must(decide(w.manager, "adj.1", 1, stlapi.DecisionConfirm))
	if a, b := w.adjustmentNumber("st.p", "adj.1"), w.adjustmentNumber("st.p", "adj.rejected"); a != numberOf("APA-", 1) || b != "" ||
		w.issuedOf(polapi.DocumentTypePayableAdjustment) != 1 {
		t.Fatalf("adjustments: %q %q", a, b)
	}
	ps, err := w.withCNX.GetStatement(w.treasury, "st.p")
	w.must(err)
	if len(ps.Adjustments) != 2 || ps.Adjustments[0].Number != numberOf("APA-", 1) || ps.Number != numberOf("APS-", 1) {
		t.Fatalf("the statement's adjustments %+v, the statement %q", ps.Adjustments, ps.Number)
	}
	if e := w.stlEvent(stlapi.EventPayableAdjustmentConfirmed, "adjustment_id", "adj.1"); e == nil || e["adjustment_number"] != numberOf("APA-", 1) {
		t.Fatalf("payable_adjustment_confirmed.v1: %v", e)
	}
	for docType, command := range map[string]string{polapi.DocumentTypeCreditNote: stlapi.CommandConfirmCredit,
		polapi.DocumentTypeCharge: stlapi.CommandConfirmCharge, polapi.DocumentTypePayableAdjustment: stlapi.CommandConfirmPayableAdjustment} {
		if by := w.numberedBy(w.treasury, docType); !slices.Equal(by, []string{command}) {
			t.Fatalf("the catalogue of %s: %v", docType, by)
		}
	}
}

// An opening item is not a document (numbering design 2.3): opening_balance.record writes an opening statement or an
// opening prepayment's fund record without a number and asks POL for none — in a company that has the rules of
// statements and fund records in force. A fund record and a statement the same company confirms afterwards take theirs.
func TestOpeningBalancesTakeNoNumber(t *testing.T) {
	ow := newOpeningWorld(t)
	ow.record(ow.statementItem("ob.ar", stlapi.OpeningReceivable, "AR-2026-0042", "8000.00", "6500.00", "6500.00", 20))
	ow.record(ow.statementItem("ob.ap", stlapi.OpeningPayable, "AP-2026-0007", "3000.00", "3000.00", "3000.00", 10))
	ow.record(ow.prepaymentItem("ob.pre", stlapi.OpeningCustomerPrepayment, "PRE-2026-0003", "1200.00", "1200.00", "MT103-OB-1"))
	ow.record(ow.prepaymentItem("ob.supplier", stlapi.OpeningSupplierPrepayment, "PP-2026-0009", "800.00", "800.00", "MT103-OB-2"))
	for _, id := range []string{"ob.ar", "ob.ap"} {
		st, err := ow.stl.GetStatement(ow.treasury, id)
		ow.must(err)
		if st.Number != "" {
			ow.t.Fatalf("opening statement %s: %q", id, st.Number)
		}
	}
	for _, id := range []string{"ob.pre", "ob.supplier"} {
		f, err := ow.stl.GetFundRecord(ow.treasury, id)
		ow.must(err)
		if f.Number != "" {
			t.Fatalf("opening prepayment %s: %q", id, f.Number)
		}
	}
	for _, docType := range []string{polapi.DocumentTypeSalesStatement, polapi.DocumentTypePurchaseStatement, polapi.DocumentTypeFundReceipt,
		polapi.DocumentTypeFundPayment} {
		if n := ow.issuedOf(docType); n != 0 {
			t.Fatalf("opening items took %d numbers of %s", n, docType)
		}
	}
	ow.fund("fund.1", stlapi.FundReceipt, "100.00")
	ow.fund("fund.2", stlapi.FundPayment, "100.00")
	for id, want := range map[string]string{"fund.1": numberOf("RV-", 1), "fund.2": numberOf("PV-", 1)} {
		f, err := ow.stl.GetFundRecord(ow.treasury, id)
		ow.must(err)
		if f.Number != want {
			t.Fatalf("%s after the opening items: %q", id, f.Number)
		}
	}
}

// Each of the five commands sent again with its key after a transaction that did not commit (a failure injected into
// STL's action_result after POL issued) writes the number POL issued the first time — the real preparation: the derived
// key, no rule named — and POL issues no other; two commands for one document at once, under two keys, write it once,
// with one number.
func TestSettlementNumbersAcrossARollbackAndARace(t *testing.T) {
	w := newStlNumberWorld(t)
	w.settle("st.60", "shipment.60")
	_, err := w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
	w.must(err)
	w.saEstimate()
	_, err = w.requestCredit(w.sales, "cn.1", "st.60", "order.sa", stlapi.CreditReturn, "10.00")
	w.must(err)
	_, err = w.requestCredit(w.sales, "cn.race", "st.60", "order.sa", stlapi.CreditReturn, "10.00")
	w.must(err)
	w.invoices.set(stl.PurchaseInvoice{PurchaseInvoiceID: "inv.red", Status: "verified", Colour: "red", Number: "SYN0002",
		SupplierPartyID: "supplier.sa", CurrencyCode: "CNY", RedOf: "inv.blue"}, stl.PurchaseInvoice{PurchaseInvoiceID: "inv.blue", Status: "verified",
		Colour: "blue", Number: "SYN0001", SupplierPartyID: "supplier.sa", CurrencyCode: "CNY", Reversal: "partial", ReversedBy: []string{"inv.red"},
		Matches: []stl.PurchaseInvoiceMatch{{LineNo: 1, CommitmentID: "commitment.sa", OrderLineID: "L1"}}})
	for _, id := range []string{"adj.1", "adj.race"} {
		_, err = w.withCNX.RequestPayableAdjustment(w.treasury, stlapi.RequestPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: id,
			StatementID: "st.p", AdjustmentKind: stlapi.AdjustmentPriceAllowance, Amount: "10.00", PurchaseInvoiceID: "inv.red",
			Basis: "工厂价格折让（合成）", EvidenceIDs: []string{w.bill}})
		w.must(err)
	}
	r, err := w.record(w.officer, w.estimate("freight.race", "OFFER-RACE", "100.00", orderTarget("order.sa")))
	w.must(err)
	w.pur.bought(w.order, "commitment.race", "supplier.sa", "delivery.race", "10", "40000")
	if r.RowVersion != 1 {
		t.Fatalf("freight.race %+v", r)
	}

	type command struct {
		docType, prefix string
		send            func(key string) error // the command for the document of the rollback, sent under key
		number          func() string
	}
	statement := salesCmd("", "st.40", "shipment.40")
	fund := w.receiptCmd("fund.1", "10.00")
	for _, c := range []command{
		{polapi.DocumentTypeSalesStatement, "ARS-", func(key string) error {
			statement.IdempotencyKey = key
			_, err := w.stl.ConfirmSettlement(w.treasury, statement)
			return err
		}, func() string { return w.statementNumber("st.40") }},
		{polapi.DocumentTypeFundReceipt, "RV-", func(key string) error {
			fund.IdempotencyKey = key
			_, err := w.stl.RecordFund(w.treasury, fund)
			return err
		}, func() string { return w.fundNumber("fund.1") }},
		{polapi.DocumentTypeCreditNote, "CN-", func(key string) error {
			_, err := w.stl.ConfirmCredit(w.manager, stlapi.ConfirmCredit{IdempotencyKey: key, CreditNoteID: "cn.1", ExpectedVersion: 1,
				Decision: stlapi.DecisionConfirm, Reason: "核准"})
			return err
		}, func() string { return w.noteNumber("cn.1") }},
		{polapi.DocumentTypeCharge, "CHG-", func(key string) error {
			_, err := w.stl.ConfirmCharge(w.treasury, stlapi.ConfirmCharge{IdempotencyKey: key, ChargeID: "freight.sa", ExpectedVersion: 1,
				EvidenceIDs: []string{w.bill}, Reason: "核对无误"})
			return err
		}, func() string { return w.chargeNumber("freight.sa") }},
		{polapi.DocumentTypePayableAdjustment, "APA-", func(key string) error {
			_, err := w.withCNX.ConfirmPayableAdjustment(w.manager, stlapi.ConfirmPayableAdjustment{IdempotencyKey: key, AdjustmentID: "adj.1",
				ExpectedVersion: 1, Decision: stlapi.DecisionConfirm, Reason: "核准"})
			return err
		}, func() string { return w.adjustmentNumber("st.p", "adj.1") }},
	} {
		key, before := w.key(), w.issuedOf(c.docType)
		drop := failInsertIn(w.world, "brant_stl.action_result")
		err := c.send(key)
		drop()
		if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
			t.Fatalf("%s whose transaction fails: %v", c.docType, err)
		}
		if n := c.number(); n != "" || w.issuedOf(c.docType) != before+1 {
			t.Fatalf("%s after the rollback: %q, %d numbers (%d before)", c.docType, n, w.issuedOf(c.docType), before)
		}
		w.must(c.send(key))
		if n := c.number(); n != numberOf(c.prefix, before+1) || w.issuedOf(c.docType) != before+1 {
			t.Fatalf("%s sent again: %q, %d numbers (%d before)", c.docType, n, w.issuedOf(c.docType), before)
		}
	}

	// Two at once, under two keys: one document, one number.
	race := func(docType string, send func() error) {
		t.Helper()
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = send() }()
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || w.issuedOf(docType) != 2 {
			t.Fatalf("%s twice at once: %v %v, %d numbers", docType, errs[0], errs[1], w.issuedOf(docType))
		}
	}
	race(polapi.DocumentTypePurchaseStatement, func() error {
		c := w.purchaseCmd("st.race")
		c.Sources = []stlapi.SettlementSourceRef{{DeliveryID: "delivery.race", LineID: "L1", Version: 1}}
		_, err := w.stl.ConfirmSettlement(w.treasury, c)
		return err
	})
	race(polapi.DocumentTypeFundReceipt, func() error { _, err := w.stl.RecordFund(w.treasury, w.receiptCmd("fund.race", "10.00")); return err })
	race(polapi.DocumentTypeCreditNote, func() error {
		_, err := w.decideCredit(w.manager, "cn.race", 1, stlapi.DecisionConfirm)
		return err
	})
	race(polapi.DocumentTypeCharge, func() error { _, err := w.confirmCharge(w.treasury, "freight.race", 1); return err })
	race(polapi.DocumentTypePayableAdjustment, func() error {
		_, err := w.withCNX.ConfirmPayableAdjustment(w.manager, stlapi.ConfirmPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: "adj.race",
			ExpectedVersion: 1, Decision: stlapi.DecisionConfirm, Reason: "核准"})
		return err
	})
	if a, b := w.statementNumber("st.race"), w.fundNumber("fund.race"); a != numberOf("APS-", 2) || b != numberOf("RV-", 2) {
		t.Fatalf("the raced statement %q and fund record %q", a, b)
	}
}

// redInvoice has CNX show the supplier's blue invoice of commitment.sa partly reversed by the red one, inv.red, which a
// price allowance on the purchase statement cites.
func (w *stlNumberWorld) redInvoice() {
	w.invoices.set(stl.PurchaseInvoice{PurchaseInvoiceID: "inv.blue", Status: "verified", Colour: "blue", Number: "SYN0001",
		SupplierPartyID: "supplier.sa", CurrencyCode: "CNY", Matches: []stl.PurchaseInvoiceMatch{{LineNo: 1, CommitmentID: "commitment.sa",
			OrderLineID: "L1"}}, Reversal: "partial", ReversedBy: []string{"inv.red"}},
		stl.PurchaseInvoice{PurchaseInvoiceID: "inv.red", Status: "verified", Colour: "red", Number: "SYN0002", SupplierPartyID: "supplier.sa",
			CurrencyCode: "CNY", RedOf: "inv.blue"})
}

func (w *stlNumberWorld) requestAdjustment(id, statement, amount string) {
	w.t.Helper()
	_, err := w.withCNX.RequestPayableAdjustment(w.treasury, stlapi.RequestPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: id,
		StatementID: statement, AdjustmentKind: stlapi.AdjustmentPriceAllowance, Amount: amount, PurchaseInvoiceID: "inv.red",
		Basis: "工厂价格折让（合成）", EvidenceIDs: []string{w.bill}})
	w.must(err)
}

func (w *stlNumberWorld) decideAdjustment(ctx context.Context, id string, version int64, decision string) error {
	_, err := w.withCNX.ConfirmPayableAdjustment(ctx, stlapi.ConfirmPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: id,
		ExpectedVersion: version, Decision: decision, Reason: "红票核对一致"})
	return err
}

// Without the company's rule of the document's type, or by an actor holding the command without number.issue, none of
// the seven documents is written or numbered: POL's refusal at the member that names it (/args/statement_id,
// /args/fund_record_id, /args/credit_note_id, /args/charge_id, /args/adjustment_id), with a reason that says what to
// do; no rule, two rules in force, the rule exhausted (refusedByTheRule). With a rule again, it goes through.
func TestSettlementWithoutARuleIsRefused(t *testing.T) {
	commands := []string{stlapi.CommandConfirmSettlement, stlapi.CommandRecordFund, stlapi.CommandConfirmCredit, stlapi.CommandConfirmCharge,
		stlapi.CommandConfirmPayableAdjustment, stlapi.PermissionRead}
	for _, x := range []struct {
		docType, path string
		setup         func(w *stlNumberWorld)
		actor         func(w *stlNumberWorld) context.Context
		run           func(w *stlNumberWorld, ctx context.Context) error
		written       func(w *stlNumberWorld) bool
	}{
		{polapi.DocumentTypeSalesStatement, "/args/statement_id", nil, func(w *stlNumberWorld) context.Context { return w.treasury },
			func(w *stlNumberWorld, ctx context.Context) error {
				_, err := w.stl.ConfirmSettlement(ctx, salesCmd(w.key(), "st.x", "shipment.60"))
				return err
			}, func(w *stlNumberWorld) bool { return w.statementNumber("st.x") != "" }},
		{polapi.DocumentTypePurchaseStatement, "/args/statement_id", nil, func(w *stlNumberWorld) context.Context { return w.treasury },
			func(w *stlNumberWorld, ctx context.Context) error {
				_, err := w.stl.ConfirmSettlement(ctx, w.purchaseCmd("st.x"))
				return err
			}, func(w *stlNumberWorld) bool { return w.statementNumber("st.x") != "" }},
		{polapi.DocumentTypeFundReceipt, "/args/fund_record_id", nil, func(w *stlNumberWorld) context.Context { return w.treasury },
			func(w *stlNumberWorld, ctx context.Context) error {
				_, err := w.stl.RecordFund(ctx, w.receiptCmd("fund.x", "10.00"))
				return err
			}, func(w *stlNumberWorld) bool { return w.fundNumber("fund.x") != "" }},
		{polapi.DocumentTypeFundPayment, "/args/fund_record_id", nil, func(w *stlNumberWorld) context.Context { return w.treasury },
			func(w *stlNumberWorld, ctx context.Context) error {
				_, err := w.stl.RecordFund(ctx, stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: "fund.x", FundKind: stlapi.FundPayment,
					CounterpartyID: "supplier.sa", Currency: stlRef(w.cny), BankAccount: stlRef(w.bankPay), ReceivedAmount: "10.00",
					ValueDate: kernel.FormatTimestamp(time.Now()), BankReference: "pay.x", EvidenceIDs: []string{w.advice}})
				return err
			}, func(w *stlNumberWorld) bool { return w.fundNumber("fund.x") != "" }},
		{polapi.DocumentTypeCreditNote, "/args/credit_note_id", func(w *stlNumberWorld) {
			w.settle("st.60", "shipment.60")
			_, err := w.requestCredit(w.sales, "cn.x", "st.60", "order.sa", stlapi.CreditReturn, "10.00")
			w.must(err)
		}, func(w *stlNumberWorld) context.Context { return w.manager },
			func(w *stlNumberWorld, ctx context.Context) error {
				_, err := w.decideCredit(ctx, "cn.x", 1, stlapi.DecisionConfirm)
				return err
			}, func(w *stlNumberWorld) bool { return w.noteNumber("cn.x") != "" }},
		{polapi.DocumentTypeCharge, "/args/charge_id", func(w *stlNumberWorld) { w.saEstimate() },
			func(w *stlNumberWorld) context.Context { return w.treasury },
			func(w *stlNumberWorld, ctx context.Context) error {
				_, err := w.confirmCharge(ctx, "freight.sa", 1)
				return err
			}, func(w *stlNumberWorld) bool { return w.chargeNumber("freight.sa") != "" }},
		{polapi.DocumentTypePayableAdjustment, "/args/adjustment_id", func(w *stlNumberWorld) {
			_, err := w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
			w.must(err)
			w.redInvoice()
			w.requestAdjustment("adj.x", "st.p", "10.00")
		}, func(w *stlNumberWorld) context.Context { return w.manager },
			func(w *stlNumberWorld, ctx context.Context) error {
				return w.decideAdjustment(ctx, "adj.x", 1, stlapi.DecisionConfirm)
			},
			func(w *stlNumberWorld) bool { return w.adjustmentNumber("st.p", "adj.x") != "" }},
	} {
		t.Run(x.docType, func(t *testing.T) {
			w := newStlNumberWorld(t)
			if x.setup != nil {
				x.setup(w)
			}
			refusedByTheRule(t, w.world, ruleRefusals{docType: x.docType, fixture: x.docType + ".seq", path: x.path, actor: x.actor(w),
				bare: withoutNumberIssue(w.world, "stl.bare", commands...), run: func(ctx context.Context) error { return x.run(w, ctx) },
				written: func() bool { return x.written(w) }})
		})
	}
}

// One command numbers two types, and the document decides which, never another member: with the company's rule for
// payment vouchers retired, a receipt is still recorded (a receipt voucher's number) and a refund of it — money out —
// is refused for want of the payment voucher's rule, though it names the receipt; with the rule for supplier
// statements retired, a sales statement is still confirmed and a purchase statement refused. No number stands in.
func TestTheDocumentDecidesItsType(t *testing.T) {
	w := newStlNumberWorld(t)
	reviewer := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "rule.keeper"), Permissions: allPermissions,
		DataScope: "company", Team: "trade"})
	w.retireRule(reviewer, "fund_payment.seq", 2)
	w.retireRule(reviewer, "purchase_statement.seq", 2)
	w.usdReceipt("fund.r", "100.00")
	_, err := w.stl.RecordFund(w.treasury, w.drawnCmd("fund.refund", stlapi.FundRefund, "fund.r", "10.00"))
	wantRefused(t, "a refund without the payment voucher's rule", err, polapi.CodeConfigNotActive, "/args/fund_record_id")
	if !strings.Contains(reason(err), polapi.DocumentTypeFundPayment) {
		t.Fatalf("the refusal names %q", reason(err))
	}
	_, err = w.stl.RecordFund(w.treasury, w.drawnCmd("fund.back", stlapi.FundReturnedRemittance, "fund.r", "10.00"))
	wantRefused(t, "a returned receipt without the payment voucher's rule", err, polapi.CodeConfigNotActive, "/args/fund_record_id")
	w.settle("st.60", "shipment.60")
	_, err = w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
	wantRefused(t, "a purchase statement without the supplier statement's rule", err, polapi.CodeConfigNotActive, "/args/statement_id")
	if !strings.Contains(reason(err), polapi.DocumentTypePurchaseStatement) {
		t.Fatalf("the refusal names %q", reason(err))
	}
	if a, b, c, d := w.fundNumber("fund.r"), w.fundNumber("fund.refund"), w.statementNumber("st.60"), w.statementNumber("st.p"); a != numberOf("RV-", 1) ||
		b != "" || c != numberOf("ARS-", 1) || d != "" || w.issuedOf(polapi.DocumentTypeFundPayment) != 0 ||
		w.issuedOf(polapi.DocumentTypePurchaseStatement) != 0 {
		t.Fatalf("fund.r %q, fund.refund %q, st.60 %q, st.p %q", a, b, c, d)
	}
}

// Documents from before the release have no number and keep none; today's commands carry them on: a credit note of a
// statement from before is confirmed (and takes its number), a fund record from before is applied, resolved and
// reversed, a credit note confirmed before is applied, a charge confirmed before is allocated (its event names no
// number), an adjustment is confirmed on a purchase statement from before, and a statement from before is reversed.
// No command asks POL for a number of a document from before: POL records exactly two number.issue actions meanwhile,
// the new credit note's and the new adjustment's (a request for a document from before would be a third, even though
// POL answers it with the number it holds for the ID: unnumbered takes only STL's column off — review round, item 5).
func TestSettlementDocumentsFromBeforeTheyWereNumbered(t *testing.T) {
	w := newStlNumberWorld(t)
	w.settle("st.old", "shipment.60")
	w.settle("st.40.old", "shipment.40")
	_, err := w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p.old"))
	w.must(err)
	receipt := w.receiptCmd("fund.old", "100.00")
	receipt.RemittedAmount = "101.00"
	_, err = w.stl.RecordFund(w.treasury, receipt)
	w.must(err)
	_, err = w.requestCredit(w.sales, "cn.old", "st.old", "order.sa", stlapi.CreditReturn, "10.00")
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.old", 1, stlapi.DecisionConfirm)
	w.must(err)
	w.saEstimate()
	_, err = w.confirmCharge(w.treasury, "freight.sa", 1)
	w.must(err)
	w.redInvoice()
	w.requestAdjustment("adj.old", "st.p.old", "10.00")
	w.must(w.decideAdjustment(w.manager, "adj.old", 1, stlapi.DecisionConfirm))
	for _, x := range [][3]string{{"brant_stl.settlement_statement", "statement_id", "st.old"},
		{"brant_stl.settlement_statement", "statement_id", "st.40.old"}, {"brant_stl.settlement_statement", "statement_id", "st.p.old"},
		{"brant_stl.fund_record", "fund_record_id", "fund.old"}, {"brant_stl.credit_note", "credit_note_id", "cn.old"},
		{"brant_stl.charge", "charge_id", "freight.sa"}, {"brant_stl.payable_adjustment", "adjustment_id", "adj.old"}} {
		unnumbered(w.world, x[0], x[1], x[2])
	}
	issued := map[string]int{}
	for _, docType := range []string{polapi.DocumentTypeSalesStatement, polapi.DocumentTypePurchaseStatement, polapi.DocumentTypeFundReceipt,
		polapi.DocumentTypeCreditNote, polapi.DocumentTypeCharge, polapi.DocumentTypePayableAdjustment} {
		issued[docType] = w.issuedOf(docType)
	}
	requests := w.numberRequests()

	_, err = w.requestCredit(w.sales, "cn.new", "st.old", "order.sa", stlapi.CreditReturn, "10.00")
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.new", 1, stlapi.DecisionConfirm)
	w.must(err)
	_, err = w.applyCredit("app.cn.old", "cn.old", "st.old", "10.00")
	w.must(err)
	_, err = w.resolve(w.manager, "fund.old", 1, "1.00")
	w.must(err)
	_, err = w.applyTo("app.old", "fund.old", "st.old", "", "50.00")
	w.must(err)
	_, err = w.allocate(w.officer, "freight.sa", 2, stlapi.AllocationByQuantity, stlapi.AllocationLine{LineID: "a1",
		Target: shipmentTarget("order.sa", "shipment.60"), Weight: "60"})
	w.must(err)
	w.requestAdjustment("adj.new", "st.p.old", "10.00")
	w.must(w.decideAdjustment(w.manager, "adj.new", 1, stlapi.DecisionConfirm))
	_, err = w.reverse(w.treasury2, "st.40.old", 1)
	w.must(err)
	_, err = w.unapply("app.old", 1)
	w.must(err)
	_, err = w.stl.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.old", ExpectedVersion: 2, Reason: "重复登记"})
	w.must(err)

	for what, n := range map[string]string{"st.old": w.statementNumber("st.old"), "st.40.old": w.statementNumber("st.40.old"),
		"st.p.old": w.statementNumber("st.p.old"),
		"fund.old": w.fundNumber("fund.old"), "cn.old": w.noteNumber("cn.old"), "freight.sa": w.chargeNumber("freight.sa"),
		"adj.old": w.adjustmentNumber("st.p.old", "adj.old")} {
		if n != "" {
			t.Fatalf("%s from before took %q", what, n)
		}
	}
	if e := w.stlEvent(stlapi.EventChargeAllocated, "charge_id", "freight.sa"); e == nil || e["number"] != nil {
		t.Fatalf("the allocation of a charge from before: %v", e)
	}
	if a, b := w.noteNumber("cn.new"), w.adjustmentNumber("st.p.old", "adj.new"); a != numberOf("CN-", 2) || b != numberOf("APA-", 2) {
		t.Fatalf("the documents of today: %q %q", a, b)
	}
	issued[polapi.DocumentTypeCreditNote]++
	issued[polapi.DocumentTypePayableAdjustment]++
	for docType, n := range issued {
		if got := w.issuedOf(docType); got != n {
			t.Fatalf("%s: %d numbers, want %d", docType, got, n)
		}
	}
	if n := w.numberRequests() - requests; n != 2 {
		t.Fatalf("POL was asked for %d numbers while the documents from before were carried on, want 2 (cn.new, adj.new)", n)
	}
}

// numberRequests is how many number.issue actions POL recorded in company.A: one per request a command made, a
// request for a reference that has its number included (POL answers it with that number and records the action).
func (w *stlNumberWorld) numberRequests() (n int) {
	w.t.Helper()
	w.must(w.scanRow("company.A", `SELECT count(*) FROM brant_pol.action_result WHERE command = 'number.issue'`, &n))
	return n
}
