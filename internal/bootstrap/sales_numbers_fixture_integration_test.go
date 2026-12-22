//go:build integration

package bootstrap_test

import (
	"fmt"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
)

// salesNumbers gives the company the number sequences the sales chain numbers its documents from
// since S7-12 batch 1: one in force for customer inquiries (rfq.seq, INQ-<year>-NNNNN), one for sales
// orders (order.seq, SC-<year>-NNNNN, the format the order document tests published theirs in) and
// one for contract amendments (amendment.seq, SCA-<year>-NNNNN), years counted in Asia/Shanghai.
// rfq.confirm_scope, order.activate and order.amendment.apply name no sequence in the tests written
// before that batch and use the one in force for their document type; a company without one is
// refused (TestACompanyWithoutASequenceIsRefusedItsNumber).
//
// The sequences are stored the way publishedBeforeTheRule stores one — published and valid since
// longAgo, by SQL — so that the fixture is the state "the company's rules are in force" and nothing
// else: no actor is provisioned, no authority epoch moves, no command, audit entry or event is
// recorded in the world of a test that counts them. It runs once per world, on the first use of a
// fixture that confirms an inquiry or prepares the sales chain.
//
// Since S7-12 batch 2 it gives the company the rules of purchasing and production as well
// (purchaseNumbers), since batch 3 those of quality, shipping, customs, stock and claims
// (fulfilmentNumbers), and since batch 4 those of settlement (settlementNumbers): every purchasing,
// fulfilment and settlement flow of the tests starts from a confirmed inquiry, and a company whose
// documents are numbered by type has a rule in force for each of them.
func (w *world) salesNumbers() {
	w.purchaseNumbers()
	w.fulfilmentNumbers()
	w.settlementNumbers()
	w.numbered.Do(func() {
		for _, s := range [][3]string{{"rfq.seq", polapi.DocumentTypeRfq, "INQ-"}, {"order.seq", polapi.DocumentTypeOrder, "SC-"},
			{"amendment.seq", polapi.DocumentTypeOrderAmendment, "SCA-"}} {
			w.publishedBeforeTheRule(s[0], fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`, s[1], s[2]))
		}
	})
}

// purchaseNumbers gives the company the number sequences purchasing and production number their
// documents from since S7-12 batch 2, stored as salesNumbers stores its own: one in force for
// supplier RFQs (supplier_rfq.seq, RFQ-<year>-NNNNN), purchase order changes (po_change.seq,
// POA-<year>-NNNNN), supplier delivery notes (delivery.seq, SDN-<year>-NNNNN) and subcontract orders
// (subcontract.seq, SUB-<year>-NNNNN), years counted in Asia/Shanghai. supplier_rfq.save_draft,
// purchase.commitment.change.apply, supplier_delivery.verify and subcontract_order.issue name no
// sequence and use the one in force for their document type; a company without one is refused
// (TestPurchasingWithoutARuleIsRefusedAndTakesNothing). It runs once per world, from the fixtures
// that save supplier RFQs, apply changes, verify deliveries or issue subcontracts.
func (w *world) purchaseNumbers() {
	w.purchaseNumbered.Do(func() {
		for _, s := range [][3]string{{"supplier_rfq.seq", polapi.DocumentTypeSupplierRfq, "RFQ-"},
			{"po_change.seq", polapi.DocumentTypePurchaseOrderChange, "POA-"}, {"delivery.seq", polapi.DocumentTypeSupplierDelivery, "SDN-"},
			{"subcontract.seq", polapi.DocumentTypeSubcontractOrder, "SUB-"}} {
			w.publishedBeforeTheRule(s[0], fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`, s[1], s[2]))
		}
	})
}

// fulfilmentNumbers gives the company the number sequences quality, shipping, customs, stock and
// claims number their documents from since S7-12 batch 3, stored as salesNumbers stores its own:
// one in force for inspection reports (inspection.seq, QC-<year>-NNNNN), shipments (shipment.seq,
// SH-<year>-NNNNN), export declarations (export_declaration.seq, DEC-<year>-NNNNN), goods receipts
// (stock_receipt.seq, GRN-<year>-NNNNN), goods issues (stock_issue.seq, GIN-<year>-NNNNN), stock
// adjustments (stock_adjustment.seq, SAJ-<year>-NNNNN) and claims (claim.seq, CLM-<year>-NNNNN),
// years counted in Asia/Shanghai. inspection.record, shipment.prepare, declaration_case.confirm,
// stock.receive, stock.issue, stock.adjust and claim.open name no sequence and use the one in force
// for their document type; a company without one is refused (TestFulfilmentWithoutARuleIsRefused).
// It runs once per world, from salesNumbers and from the fixtures of worlds that record inspections,
// prepare shipments, confirm declarations, move stock or open claims without a confirmed inquiry.
func (w *world) fulfilmentNumbers() {
	w.fulfilmentNumbered.Do(func() {
		for _, s := range [][3]string{{"inspection.seq", polapi.DocumentTypeInspection, "QC-"}, {"shipment.seq", polapi.DocumentTypeShipment, "SH-"},
			{"export_declaration.seq", polapi.DocumentTypeExportDeclaration, "DEC-"}, {"stock_receipt.seq", polapi.DocumentTypeStockReceipt, "GRN-"},
			{"stock_issue.seq", polapi.DocumentTypeStockIssue, "GIN-"}, {"stock_adjustment.seq", polapi.DocumentTypeStockAdjustment, "SAJ-"},
			{"claim.seq", polapi.DocumentTypeClaim, "CLM-"}} {
			w.publishedBeforeTheRule(s[0], fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`, s[1], s[2]))
		}
	})
}

// settlementNumbers gives the company the number sequences settlement numbers its documents from since
// S7-12 batch 4, stored as salesNumbers stores its own: one in force for customer statements
// (sales_statement.seq, ARS-<year>-NNNNN), supplier statements (purchase_statement.seq, APS-<year>-NNNNN),
// credit notes (credit_note.seq, CN-<year>-NNNNN), receipt vouchers (fund_receipt.seq, RV-<year>-NNNNN),
// payment vouchers (fund_payment.seq, PV-<year>-NNNNN), charges (charge.seq, CHG-<year>-NNNNN) and payable
// adjustments (payable_adjustment.seq, APA-<year>-NNNNN), years counted in Asia/Shanghai (the fixture
// counts by year, as the others do; the standard rule of these types counts by month). settlement.confirm,
// fund.record, credit.confirm, charge.confirm and payable_adjustment.confirm name no sequence and use the
// one in force for their document type; a company without one is refused (TestSettlementWithoutARuleIsRefused).
// It runs once per world, from salesNumbers and from the fixtures of worlds that settle without a
// confirmed inquiry (STL's worlds with a stand-in for TRD's orders).
func (w *world) settlementNumbers() {
	w.settlementNumbered.Do(func() {
		for _, s := range [][3]string{{"sales_statement.seq", polapi.DocumentTypeSalesStatement, "ARS-"},
			{"purchase_statement.seq", polapi.DocumentTypePurchaseStatement, "APS-"}, {"credit_note.seq", polapi.DocumentTypeCreditNote, "CN-"},
			{"fund_receipt.seq", polapi.DocumentTypeFundReceipt, "RV-"}, {"fund_payment.seq", polapi.DocumentTypeFundPayment, "PV-"},
			{"charge.seq", polapi.DocumentTypeCharge, "CHG-"}, {"payable_adjustment.seq", polapi.DocumentTypePayableAdjustment, "APA-"}} {
			w.publishedBeforeTheRule(s[0], fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`, s[1], s[2]))
		}
	})
}
