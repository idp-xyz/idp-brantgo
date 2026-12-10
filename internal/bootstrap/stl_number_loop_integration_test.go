//go:build integration

package bootstrap_test

import (
	"testing"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
)

// The preparation of STL's numbered commands (S7-12 batch 4; numbering design 3.8) judges the command on STL's own rows
// as read and asks POL for a number only when the command would write its document; the transaction judges again under
// its locks. When a command that commits meanwhile makes a command pass that its preparation found refused — the
// preparation took no number — the transaction writes nothing and the command is prepared again (runNumbered), never an
// internal error. Each test below makes that order certain: a session holds a row both commands lock, the enabling
// command is sent and waits for it, the numbered command is sent and — after its preparation, which read the state
// before the enabling command — waits too (waiters counts the test's own sessions, behind one another); no number is
// taken while both wait; then the row is released. With the re-preparation switched off (maxPreparations 1), each fails
// with VERSION_CONFLICT at its document's member.

// queued runs enable, then numbered, while release's row is held: each waits for it in turn (waiters 1, then 2), and no
// number of docType is taken by then beyond before. Then the row is released and the two answers are returned.
func queued(t *testing.T, w *stlNumberWorld, docType string, before int, release func(), enable, numbered func() error) (error, error) {
	t.Helper()
	until := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				release()
				t.Fatalf("%d sessions waiting, want %d", waiters(t), n)
			}
		}
	}
	enabled, done := make(chan error, 1), make(chan error, 1)
	go func() { enabled <- enable() }()
	until(1)
	go func() { done <- numbered() }()
	until(2)
	if n := w.issuedOf(docType); n != before {
		release()
		t.Fatalf("the command prepared on the state before took a number: %d of %s, %d before", n, docType, before)
	}
	release()
	return <-enabled, <-done
}

// A credit note confirmed as its receivable reopens: the receivable has 30.00 open beyond the credit note's 50.00 when the
// confirmation is prepared (APPLICATION_EXCEEDS_OPEN as read: no number); an unapplication that reopens 20.00 commits
// first, and the confirmation is prepared again and confirms the credit note with CN-<year>-00001.
func TestACreditNoteConfirmedAsItsReceivableReopens(t *testing.T) {
	w := newStlNumberWorld(t)
	w.settle("st.60", "shipment.60")
	w.usdReceipt("fund.r", "600.00")
	for _, x := range [][3]string{{"app.1", "P1", "200.00"}, {"app.2", "P2", "350.00"}} {
		_, err := w.applyTo(x[0], "fund.r", "st.60", x[1], x[2])
		w.must(err)
	}
	_, err := w.requestCredit(w.sales, "cn.1", "st.60", "order.sa", stlapi.CreditReturn, "50.00")
	w.must(err)
	_, err = w.applyTo("app.3", "fund.r", "st.60", "P2", "20.00")
	w.must(err)
	enabled, err := queued(t, w, polapi.DocumentTypeCreditNote, 0, holdRow(t, w.world, "brant_stl.settlement_statement", "statement_id = 'st.60'"),
		func() error { _, err := w.unapply("app.3", 1); return err },
		func() error { _, err := w.decideCredit(w.manager, "cn.1", 1, stlapi.DecisionConfirm); return err })
	w.must(enabled)
	w.must(err)
	if n := w.noteNumber("cn.1"); n != numberOf("CN-", 1) || w.issuedOf(polapi.DocumentTypeCreditNote) != 1 {
		t.Fatalf("the credit note: %q", n)
	}
}

// The same for a payable adjustment: the payable has 50.00 open beyond the adjustment's 100.00 when its confirmation is
// prepared; the payment's second application is unapplied first, and the adjustment is confirmed with APA-<year>-00001.
func TestAnAdjustmentConfirmedAsItsPayableReopens(t *testing.T) {
	w := newStlNumberWorld(t)
	_, err := w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
	w.must(err)
	w.payment("fund.pay", "supplier.sa", "4000.00")
	pay := func(id, amount string) {
		_, err := w.stl.Apply(w.treasury, stlapi.Apply{IdempotencyKey: w.key(), ApplicationID: id, FundRecordID: "fund.pay",
			Target: toStatement(stlapi.TargetPayable, "st.p", ""), Amount: amount})
		w.must(err)
	}
	pay("app.1", "3900.00")
	w.redInvoice()
	w.requestAdjustment("adj.1", "st.p", "100.00")
	pay("app.2", "50.00")
	enabled, err := queued(t, w, polapi.DocumentTypePayableAdjustment, 0, holdRow(t, w.world, "brant_stl.settlement_statement", "statement_id = 'st.p'"),
		func() error { _, err := w.unapply("app.2", 1); return err },
		func() error { return w.decideAdjustment(w.manager, "adj.1", 1, stlapi.DecisionConfirm) })
	w.must(enabled)
	w.must(err)
	if n := w.adjustmentNumber("st.p", "adj.1"); n != numberOf("APA-", 1) || w.issuedOf(polapi.DocumentTypePayableAdjustment) != 1 {
		t.Fatalf("the adjustment: %q", n)
	}
}

// A charge allocated and confirmed at once: the confirmation, sent for the version the allocation will produce, is
// prepared while the charge is still at the version before (VERSION_CONFLICT as read: no number); the allocation commits
// first, and the charge is confirmed with CHG-<year>-00001.
func TestAChargeAllocatedAndConfirmedAtOnce(t *testing.T) {
	w := newStlNumberWorld(t)
	w.saEstimate()
	enabled, err := queued(t, w, polapi.DocumentTypeCharge, 0, holdRow(t, w.world, "brant_stl.charge", "charge_id = 'freight.sa'"),
		func() error {
			_, err := w.allocate(w.officer, "freight.sa", 1, stlapi.AllocationByQuantity, stlapi.AllocationLine{LineID: "a1",
				Target: shipmentTarget("order.sa", "shipment.60"), Weight: "60"})
			return err
		},
		func() error { _, err := w.confirmCharge(w.treasury, "freight.sa", 2); return err })
	w.must(enabled)
	w.must(err)
	if n := w.chargeNumber("freight.sa"); n != numberOf("CHG-", 1) || w.issuedOf(polapi.DocumentTypeCharge) != 1 {
		t.Fatalf("the charge: %q", n)
	}
}

// A statement confirmed as the statement that settled its line is reversed: the line is settled by st.40 when the new
// statement is prepared (SETTLEMENT_SOURCE_DUPLICATE as read: no number); the reversal, waiting for the order account
// first, commits first, and the new statement is confirmed with ARS-<year>-00002.
func TestAStatementConfirmedAsItsLineIsFreed(t *testing.T) {
	w := newStlNumberWorld(t)
	w.settle("st.40", "shipment.40")
	enabled, err := queued(t, w, polapi.DocumentTypeSalesStatement, 1, holdRow(t, w.world, "brant_stl.order_account", "order_id = 'order.sa'"),
		func() error { _, err := w.reverse(w.treasury2, "st.40", 1); return err },
		func() error {
			_, err := w.stl.ConfirmSettlement(w.treasury, salesCmd(w.key(), "st.40.again", "shipment.40"))
			return err
		})
	w.must(enabled)
	w.must(err)
	if n := w.statementNumber("st.40.again"); n != numberOf("ARS-", 2) || w.issuedOf(polapi.DocumentTypeSalesStatement) != 2 {
		t.Fatalf("the statement: %q", n)
	}
}

// A refund recorded as its receipt is unapplied: nothing of the receipt is available when the refund is prepared
// (APPLICATION_EXCEEDS_AVAILABLE as read: no number); the unapplication, waiting for the receipt first, commits first,
// and the refund — money out — is recorded with PV-<year>-00001.
func TestARefundRecordedAsItsReceiptIsUnapplied(t *testing.T) {
	w := newStlNumberWorld(t)
	w.settle("st.60", "shipment.60")
	w.usdReceipt("fund.r", "100.00")
	_, err := w.applyTo("app.1", "fund.r", "st.60", "", "100.00")
	w.must(err)
	enabled, err := queued(t, w, polapi.DocumentTypeFundPayment, 0, holdRow(t, w.world, "brant_stl.fund_record", "fund_record_id = 'fund.r'"),
		func() error { _, err := w.unapply("app.1", 1); return err },
		func() error {
			_, err := w.stl.RecordFund(w.treasury, w.drawnCmd("fund.refund", stlapi.FundRefund, "fund.r", "50.00"))
			return err
		})
	w.must(enabled)
	w.must(err)
	if n := w.fundNumber("fund.refund"); n != numberOf("PV-", 1) || w.issuedOf(polapi.DocumentTypeFundPayment) != 1 {
		t.Fatalf("the refund: %q", n)
	}
}

// fund.record's preparation takes the record's number without locking POL's configurations (design 3.8): with the bank
// account's revision held FOR UPDATE by another transaction, POL issues the receipt voucher's number and the command then
// waits in its own transaction, at ConfigGuard v1, after the receipt's own rows; released, it records the receipt with it.
func TestTheFundRecordsNumberIsTakenWithoutLockingUpstream(t *testing.T) {
	w := newStlNumberWorld(t)
	w.must(numberedWhileHeld(t, w.world, polapi.DocumentTypeFundReceipt, holdRow(t, w.world, "brant_pol.config_revision",
		"kind = 'bank_account' AND config_id = 'bank.usd' AND revision = 1"),
		func() error { _, err := w.stl.RecordFund(w.treasury, w.receiptCmd("fund.r", "10.00")); return err }))
	if n := w.fundNumber("fund.r"); n != numberOf("RV-", 1) {
		t.Fatalf("the receipt: %q", n)
	}
}
