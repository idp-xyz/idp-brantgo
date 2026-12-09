package bootstrap_test

import (
	"strings"
	"testing"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The business references of S7-12 batch 4 are the documents' own IDs: the statement ID, the fund record ID, the credit
// note ID, the charge ID and the adjustment ID, each the primary key of its document in the company
// (brant_stl.settlement_statement, fund_record, credit_note, charge, payable_adjustment), and POL keeps one number per
// document type and reference. A sales and a purchase statement share the statement's table and IDs, a receipt and a
// payment voucher the fund record's, so one ID is one document of one type. The reference is injective as long as every
// ID a command accepts is a reference POL accepts as it is, with nothing cut, joined or hashed: what this test holds,
// over the edges of an identifier — the command refuses the ID at its member exactly when POL refuses the reference.
func TestTheBusinessReferencesOfTheSettlementNumbersAreTheDocumentIDs(t *testing.T) {
	ids := []string{"a", "Z", "9", "x.y", "x_y", "x-y", "x:y", "a:b:c", strings.Repeat("a", 64), "A" + strings.Repeat(".:-_9", 12) + "zzz",
		strings.Repeat("a", 65), "", ".a", "-a", "_a", ":a", "a b", "a/b", "契约", "a\n"}
	for _, x := range []struct {
		docTypes []string
		member   string
		validate func(id string) error
	}{
		{[]string{polapi.DocumentTypeSalesStatement, polapi.DocumentTypePurchaseStatement}, "/args/statement_id",
			func(id string) error {
				return stlapi.ConfirmSettlement{IdempotencyKey: "k", StatementID: id}.Validate()
			}},
		{[]string{polapi.DocumentTypeFundReceipt, polapi.DocumentTypeFundPayment}, "/args/fund_record_id",
			func(id string) error { return stlapi.RecordFund{IdempotencyKey: "k", FundRecordID: id}.Validate() }},
		{[]string{polapi.DocumentTypeCreditNote}, "/args/credit_note_id",
			func(id string) error { return stlapi.ConfirmCredit{IdempotencyKey: "k", CreditNoteID: id}.Validate() }},
		{[]string{polapi.DocumentTypeCharge}, "/args/charge_id",
			func(id string) error { return stlapi.ConfirmCharge{IdempotencyKey: "k", ChargeID: id}.Validate() }},
		{[]string{polapi.DocumentTypePayableAdjustment}, "/args/adjustment_id",
			func(id string) error {
				return stlapi.ConfirmPayableAdjustment{IdempotencyKey: "k", AdjustmentID: id}.Validate()
			}},
	} {
		for _, documentType := range x.docTypes {
			for _, id := range ids {
				ref := polapi.IssueNumber{IdempotencyKey: "k", DocumentType: documentType, BusinessRef: id}.Validate() == nil
				rej, refused := kernel.AsRejection(x.validate(id))
				if !refused {
					t.Fatalf("%s: the command with ID %q and nothing else is accepted", documentType, id)
				}
				accepted := len(rej.Fields) == 0 || rej.Fields[0].Path != x.member
				if accepted != ref {
					t.Errorf("%s: the command accepts ID %q: %v; POL the reference: %v", documentType, id, accepted, ref)
				}
			}
		}
	}
}
