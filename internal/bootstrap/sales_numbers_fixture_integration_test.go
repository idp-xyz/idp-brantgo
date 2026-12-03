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
func (w *world) salesNumbers() {
	w.numbered.Do(func() {
		for _, s := range [][3]string{{"rfq.seq", polapi.DocumentTypeRfq, "INQ-"}, {"order.seq", polapi.DocumentTypeOrder, "SC-"},
			{"amendment.seq", polapi.DocumentTypeOrderAmendment, "SCA-"}} {
			w.publishedBeforeTheRule(s[0], fmt.Sprintf(`{"document_type":"%s","prefix":"%s","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`, s[1], s[2]))
		}
	})
}
