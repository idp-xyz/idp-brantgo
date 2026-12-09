//go:build integration

package bootstrap_test

import (
	"fmt"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
)

// salesNumbers gives company.A the number sequences the sales chain numbers its documents from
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
// (purchaseNumbers): every purchasing flow of the tests starts from a confirmed inquiry, and a
// company whose documents are numbered by type has a rule in force for each of them.
func (w *world) salesNumbers() {
	w.purchaseNumbers()
	w.numbered.Do(func() {
		for _, s := range [][3]string{{"rfq.seq", polapi.DocumentTypeRfq, "INQ-"}, {"order.seq", polapi.DocumentTypeOrder, "SC-"},
			{"amendment.seq", polapi.DocumentTypeOrderAmendment, "SCA-"}} {
			w.publishedBeforeTheRule(s[0], fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`, s[1], s[2]))
		}
	})
}

// purchaseNumbers gives company.A the number sequences purchasing and production number their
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
