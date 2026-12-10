//go:build integration

package bootstrap_test

import (
	"strings"
	"testing"
	"time"

	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// stl/000012 (S7-12 batch 4) as brant-migrate applies it (newOldSchema: STL's schema of its earlier files holding rows of
// two tenants that STL's commands wrote, copied without the new columns with every constraint checked as they arrive;
// then the file as the migrator, in one transaction, with no scope set): the rows stay, none is numbered. And the writes
// of the binary before the file, run as the application role in a company's scope on the schema after it.

// openings records an opening receivable of customer.1 and an opening prepayment of customer.1 on the USD account.
func (w *stlNumberWorld) openings() {
	w.t.Helper()
	cutoff := kernel.Instant(time.Now().Add(-12 * 24 * time.Hour).Truncate(time.Second))
	bank := stlRef(w.bankUSD)
	for _, c := range []stlapi.RecordOpening{
		{IdempotencyKey: w.key(), OpeningID: "ob.ar", OpeningKind: stlapi.OpeningReceivable, CutoffAt: kernel.FormatTimestamp(cutoff),
			Source:         stlapi.OpeningSource{Document: "AR-2026-0042", IssuedAt: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -40)), Amount: "800.00"},
			CounterpartyID: "customer.1", OrderReference: "SO-LEGACY-42", Currency: stlRef(w.usd), Amount: "650.00", EvidenceIDs: []string{w.advice},
			Installments: []stlapi.OpeningInstallment{{Amount: "650.00", DueAt: kernel.FormatTimestamp(time.Now().Add(20 * 24 * time.Hour))}}},
		{IdempotencyKey: w.key(), OpeningID: "ob.pre", OpeningKind: stlapi.OpeningCustomerPrepayment, CutoffAt: kernel.FormatTimestamp(cutoff),
			Source:         stlapi.OpeningSource{Document: "PRE-2026-0003", IssuedAt: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -20)), Amount: "120.00"},
			CounterpartyID: "customer.1", Currency: stlRef(w.usd), Amount: "120.00", BankAccount: &bank, BankReference: "MT103-OB-1",
			ValueDate: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -20)), EvidenceIDs: []string{w.advice}},
	} {
		_, err := w.stl.RecordOpening(w.treasury, c)
		w.must(err)
	}
}

// stl/000012 on the settlement documents of two tenants: sales statements (one reversed) and a purchase statement;
// receipts, a payment, a refund, a conversion, a receipt resolved and one reversed; credit notes confirmed, rejected
// and requested; a charge estimated, billed, confirmed and allocated and one estimated; adjustments confirmed, rejected
// and requested; an opening receivable and an opening prepayment — with the applications, allocations and accounts they
// stand on.
func TestTheSettlementNumberMigrationAsItIsApplied(t *testing.T) {
	var tenants []string
	for range 2 {
		w := newStlNumberWorld(t)
		w.settle("st.60", "shipment.60")
		w.settle("st.40", "shipment.40")
		_, err := w.reverse(w.treasury2, "st.40", 1)
		w.must(err)
		_, err = w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
		w.must(err)
		receipt := w.receiptCmd("fund.r", "300.00")
		receipt.RemittedAmount = "301.00"
		_, err = w.stl.RecordFund(w.treasury, receipt)
		w.must(err)
		_, err = w.resolve(w.manager, "fund.r", 1, "1.00")
		w.must(err)
		_, err = w.applyTo("app.1", "fund.r", "st.60", "", "100.00")
		w.must(err)
		_, err = w.stl.RecordFund(w.treasury, w.drawnCmd("fund.refund", stlapi.FundRefund, "fund.r", "10.00"))
		w.must(err)
		w.convert("fund.fx", "fund.r", "50.00", "7.0", "350.00")
		w.usdReceipt("fund.reversed", "5.00")
		_, err = w.stl.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.reversed", ExpectedVersion: 1,
			Reason: "重复登记"})
		w.must(err)
		w.payment("fund.p", "supplier.sa", "100.00")
		for _, id := range []string{"cn.confirmed", "cn.rejected", "cn.requested"} {
			_, err = w.requestCredit(w.sales, id, "st.60", "order.sa", stlapi.CreditReturn, "10.00")
			w.must(err)
		}
		_, err = w.decideCredit(w.manager, "cn.confirmed", 1, stlapi.DecisionConfirm)
		w.must(err)
		_, err = w.decideCredit(w.manager, "cn.rejected", 1, stlapi.DecisionReject)
		w.must(err)
		w.saEstimate()
		w.saFreightBilled() // billed, confirmed and allocated
		_, err = w.record(w.officer, w.estimate("freight.2", "OFFER-2", "100.00", orderTarget("order.sa")))
		w.must(err)
		w.redInvoice()
		for _, id := range []string{"adj.confirmed", "adj.rejected", "adj.requested"} {
			w.requestAdjustment(id, "st.p", "10.00")
		}
		w.must(w.decideAdjustment(w.manager, "adj.confirmed", 1, stlapi.DecisionConfirm))
		w.must(w.decideAdjustment(w.manager, "adj.rejected", 1, stlapi.DecisionReject))
		w.openings()
		tenants = append(tenants, w.tenant)
	}
	newOldSchema(t, "stl", "000012_stl_settlement_numbers.sql").applied(tenants, "settlement_statement", "fund_record", "credit_note",
		"payable_adjustment", "charge")
}

// The binary before stl/000012 writes no number: its insert of a statement is refused, its insert of a fund record is
// refused at commit, and its confirmation of a credit note, a payable adjustment and a charge is refused (each a trigger
// of the test's tenant takes the number off, as the earlier statement leaves it). Its writes that number nothing go
// through: an opening receivable and an opening prepayment, the rejection of a credit note and of an adjustment, the bill
// of a charge. Nothing takes a number off, changes it or sets it but the command that numbers the document: the
// application role may not write a statement's or a fund record's number, and the guards refuse the migrator a
// renumbering, a number on an opening statement or an opening prepayment, and a number set at any other step.
func TestTheEarlierBinarysSettlementWritesAreRefused(t *testing.T) {
	w := newStlNumberWorld(t)
	refused := func(what string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	drop := stripOnInsert(w.world, "brant_stl.settlement_statement")
	_, err := w.stl.ConfirmSettlement(w.treasury, salesCmd(w.key(), "st.old", "shipment.60"))
	refused("the earlier binary's statement", err, "a statement is confirmed with its number")
	drop()
	drop = stripOnInsert(w.world, "brant_stl.fund_record")
	_, err = w.stl.RecordFund(w.treasury, w.receiptCmd("fund.old", "10.00"))
	refused("the earlier binary's fund record", err, "a fund record is recorded with its number")
	w.openings() // its opening receivable and opening prepayment name no number: they go through
	drop()

	w.settle("st.60", "shipment.60")
	_, err = w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
	w.must(err)
	for _, id := range []string{"cn.1", "cn.2"} {
		_, err = w.requestCredit(w.sales, id, "st.60", "order.sa", stlapi.CreditReturn, "10.00")
		w.must(err)
	}
	w.redInvoice()
	for _, id := range []string{"adj.1", "adj.2"} {
		w.requestAdjustment(id, "st.p", "10.00")
	}
	w.saEstimate()
	drops := []func(){stripNumber(w.world, "brant_stl.credit_note"), stripNumber(w.world, "brant_stl.payable_adjustment"),
		stripNumber(w.world, "brant_stl.charge")}
	_, err = w.decideCredit(w.manager, "cn.1", 1, stlapi.DecisionConfirm)
	refused("the earlier binary's confirmation of a credit note", err, "a credit note is confirmed with its number")
	_, err = w.decideCredit(w.manager, "cn.2", 1, stlapi.DecisionReject)
	w.must(err)
	refused("the earlier binary's confirmation of an adjustment", w.decideAdjustment(w.manager, "adj.1", 1, stlapi.DecisionConfirm),
		"a payable adjustment is confirmed with its number")
	w.must(w.decideAdjustment(w.manager, "adj.2", 1, stlapi.DecisionReject))
	_, err = w.record(w.officer, w.billOf("freight.sa", 1, "BILL-SA", "650.00", "2026-11-10"))
	w.must(err)
	_, err = w.confirmCharge(w.treasury, "freight.sa", 2)
	refused("the earlier binary's confirmation of a charge", err, "a charge is confirmed with its number")
	for _, d := range drops {
		d()
	}
	_, err = w.decideCredit(w.manager, "cn.1", 1, stlapi.DecisionConfirm)
	w.must(err)
	_, err = w.confirmCharge(w.treasury, "freight.sa", 2)
	w.must(err)
	w.usdReceipt("fund.r", "10.00")

	// The application role may not write a statement's or a fund record's number: the insert writes it.
	for _, x := range []struct{ what, sql string }{
		{"a statement renumbered", `UPDATE brant_stl.settlement_statement SET number = 'ARS-X-1' WHERE statement_id = 'st.60'`},
		{"a fund record renumbered", `UPDATE brant_stl.fund_record SET number = 'RV-X-1' WHERE fund_record_id = 'fund.r'`},
	} {
		refused(x.what+" by the application", w.appTx(x.sql), "permission denied")
	}
	// The number guards refuse the migrator, each with the table's own guard lifted for the statement (it refuses
	// these first otherwise: it keeps every column but the state).
	for _, x := range []struct{ what, table, guard, sql, want string }{
		{"a statement renumbered", "settlement_statement", "settlement_statement_guard",
			`UPDATE brant_stl.settlement_statement SET number = 'ARS-X-1' WHERE statement_id = 'st.60'`, "keeps the number it was confirmed with"},
		{"an opening statement numbered", "settlement_statement", "settlement_statement_guard",
			`UPDATE brant_stl.settlement_statement SET number = 'ARS-X-2' WHERE statement_id = 'ob.ar'`, "keeps the number it was confirmed with"},
		{"a fund record renumbered", "fund_record", "fund_record_guard",
			`UPDATE brant_stl.fund_record SET number = 'RV-X-1' WHERE fund_record_id = 'fund.r'`, "keeps the number it was recorded with"},
		{"an opening prepayment numbered", "fund_record", "fund_record_guard",
			`UPDATE brant_stl.fund_record SET number = 'RV-X-2' WHERE fund_record_id = 'ob.pre'`, "keeps the number it was recorded with"},
		{"a credit note's number taken off", "credit_note", "credit_note_guard",
			`UPDATE brant_stl.credit_note SET number = NULL WHERE credit_note_id = 'cn.1'`, "keeps its number"},
		{"a charge's number taken off", "charge", "charge_guard", `UPDATE brant_stl.charge SET number = NULL WHERE charge_id = 'freight.sa'`,
			"keeps its number"},
	} {
		refused(x.what, migratorTx(w.world, "ALTER TABLE brant_stl."+x.table+" DISABLE TRIGGER "+x.guard, x.sql,
			"ALTER TABLE brant_stl."+x.table+" ENABLE TRIGGER "+x.guard), x.want)
	}
	// With every guard in place: a number on a rejection, on an opening statement inserted, on a credit note requested,
	// and on the fund record an opening item names (checked at once instead of at commit).
	w.requestAdjustment("adj.3", "st.p", "10.00")
	for _, x := range []struct {
		what string
		sql  []string
		want string
	}{
		{"a rejection with a number", []string{`UPDATE brant_stl.payable_adjustment SET status = 'rejected', version = 2, decided_by_kind = 'human',
			decided_by_id = 'manager.1', decide_epoch = 1, decided_at = now(), decision_reason = 'x', updated_at = now(), number = 'APA-X-1'
			WHERE adjustment_id = 'adj.3'`}, "takes its number as it is confirmed"},
		{"an opening statement inserted with a number", []string{`INSERT INTO brant_stl.settlement_statement (tenant_id, company_id, statement_id,
			kind, status, version, counterparty_id, currency, minor_units, net_minor, tax_minor, amount_minor, evidence_ids, owner_actor_id,
			confirmed_by_kind, confirmed_by_id, confirm_epoch, confirmed_at, updated_at, opening, number) VALUES ('` + w.tenant + `', 'company.A',
			'ob.x', 'sales', 'confirmed', 1, 'customer.1', 'USD', 2, 100, 0, 100, '{}', 'treasury.1', 'human', 'treasury.1', 1, now(), now(), true,
			'ARS-X-3')`}, "an opening statement takes no number"},
		{"a credit note requested with a number", []string{`INSERT INTO brant_stl.credit_note (tenant_id, company_id, credit_note_id, statement_id,
			order_id, kind, status, version, currency, minor_units, amount_minor, basis, evidence_ids, owner_actor_id, requested_by_kind,
			requested_by_id, request_epoch, requested_at, updated_at, number) VALUES ('` + w.tenant + `', 'company.A', 'cn.x', 'st.60', 'order.sa',
			'return', 'requested', 1, 'USD', 2, 100, 'x', '{e}', 'sales.1', 'human', 'sales.1', 1, now(), now(), 'CN-X-1')`},
			"a credit note is requested without a number"},
		{"an opening item of a numbered fund record", []string{"ALTER TABLE brant_stl.opening_balance DISABLE TRIGGER opening_balance_guard",
			`INSERT INTO brant_stl.opening_balance (tenant_id, company_id, opening_id, kind, status, cutoff_at, source_document, source_issued_at,
			source_amount_minor, amount_minor, currency, minor_units, currency_revision, counterparty_id, fund_record_id, evidence_ids,
			owner_actor_id, recorded_by_kind, recorded_by_id, record_epoch, recorded_at, updated_at)
			SELECT tenant_id, company_id, fund_record_id, 'customer_prepayment', 'recorded', recorded_at - interval '1 day', 'PRE-X',
			recorded_at - interval '2 days', received_minor, received_minor, currency, minor_units, currency_revision, counterparty_id,
			fund_record_id, evidence_ids, owner_actor_id, recorded_by_kind, recorded_by_id, record_epoch, recorded_at, updated_at
			FROM brant_stl.fund_record WHERE fund_record_id = 'fund.r'`,
			"SET CONSTRAINTS brant_stl.opening_balance_fund_unnumbered IMMEDIATE",
			"ALTER TABLE brant_stl.opening_balance ENABLE TRIGGER opening_balance_guard"}, "takes no number"},
	} {
		refused(x.what, migratorTx(w.world, x.sql...), x.want)
	}
}
