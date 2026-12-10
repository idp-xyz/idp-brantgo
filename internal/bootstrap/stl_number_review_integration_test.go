//go:build integration

package bootstrap_test

import (
	"testing"
	"time"

	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The review round of S7-12 batch 4, item 1: a refund that cites an approved CLM refund remedy settles it once
// (S6-D03); a second refund of the same remedy is refused CLAIM_REMEDY_ALREADY_SETTLED at /args/remedy_id. Whether
// the remedy is settled is STL's own row (brant_stl.claim_remedy_settlement), so fund.record's preparation judges
// it before it asks for a number: the three refunds after the first take no payment voucher's number (before the
// item each took one, refused only at the remedy's primary key in the transaction). On the composed contexts: BRC-001's
// order shipped, a claim with an approved refund remedy of 100.00, a receipt of 200.00 the refunds draw on.
func TestARefundOfASettledRemedyTakesNoNumber(t *testing.T) {
	w := newStatementWorld(t)
	order := w.order.ObjectID
	reviewer := w.assign("reviewer.refund", "order_reviewer")
	w.prepaid()
	w.shipped("shipment.1", "120", w.verified("delivery.1", "120", "120"))
	_, err := w.c.CLM.OpenClaim(w.merch, clmapi.OpenClaim{IdempotencyKey: w.key(), ClaimID: "claim.refund", OrderID: order,
		ShipmentID: "shipment.1", ShipmentLineID: "S1", Reason: "客户要求退款"})
	w.must(err)
	_, err = w.c.CLM.DecideRemedy(reviewer, clmapi.DecideRemedy{IdempotencyKey: w.key(), ClaimID: "claim.refund", RemedyID: "rem.refund",
		RemedyKind: clmapi.KindRefund, AmountMinor: "10000", Reason: "退回部分货款", ExpectedVersion: 1})
	w.must(err)
	w.fund("fund.spare", stlapi.FundReceipt, "200.00", "200.00")
	refund := func(id, amount string) error {
		_, err := w.c.STL.RecordFund(w.treasury, stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: id, FundKind: stlapi.FundRefund,
			SourceFundRecordID: "fund.spare", Currency: stlRef(w.usd), BankAccount: stlRef(w.bankUSD), ReceivedAmount: amount,
			ValueDate: kernel.FormatTimestamp(time.Now()), BankReference: "ref." + id, EvidenceIDs: []string{"evidence"},
			ClaimID: "claim.refund", RemedyID: "rem.refund", OrderID: order})
		return err
	}
	w.must(refund("refund.1", "40.00"))
	if n := w.issuedOf(polapi.DocumentTypeFundPayment); n != 1 {
		t.Fatalf("the first refund: %d payment vouchers", n)
	}
	for _, id := range []string{"refund.2", "refund.3", "refund.4"} {
		wantRefused(t, id, refund(id, "10.00"), stlapi.CodeClaimRemedyAlreadySettled, "/args/remedy_id")
	}
	if n := w.issuedOf(polapi.DocumentTypeFundPayment); n != 1 {
		t.Fatalf("refunds of a settled remedy took numbers: %d payment vouchers, want 1", n)
	}
	f, err := w.c.STL.GetFundRecord(w.treasury, "refund.1")
	w.must(err)
	if f.Number != numberOf("PV-", 1) {
		t.Fatalf("the first refund: %q", f.Number)
	}
}
