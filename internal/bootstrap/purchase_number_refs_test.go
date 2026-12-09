package bootstrap_test

import (
	"strings"
	"testing"

	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
)

// The business references of S7-12 batch 2 are the documents' own IDs: the supplier RFQ ID, the
// change ID, the delivery ID and the subcontract ID, each the key of its document in the company
// (the primary keys of brant_sup.supplier_rfq, brant_pur.purchase_commitment_change,
// brant_pur.supplier_delivery and brant_mfg.subcontract_order), and POL keeps one number per document
// type and reference. So the reference is injective — two documents of one type never share one —
// as long as every ID a command accepts is a reference POL accepts as it is, with nothing cut,
// joined or hashed: what this test holds, over the edges of an identifier (one character, 64, the
// separators, the first character) and what is not one.
func TestTheBusinessReferencesOfThePurchasingNumbersAreTheDocumentIDs(t *testing.T) {
	ids := []string{"a", "Z", "9", "x.y", "x_y", "x-y", "x:y", "a:b:c", strings.Repeat("a", 64), "A" + strings.Repeat(".:-_9", 12) + "zzz",
		strings.Repeat("a", 65), "", ".a", "-a", "_a", ":a", "a b", "a/b", "契约", "a\n"}
	for _, documentType := range []string{polapi.DocumentTypeSupplierRfq, polapi.DocumentTypePurchaseOrderChange, polapi.DocumentTypeSupplierDelivery,
		polapi.DocumentTypeSubcontractOrder} {
		for _, id := range ids {
			ref := polapi.IssueNumber{IdempotencyKey: "k", DocumentType: documentType, BusinessRef: id}.Validate() == nil
			var accepted bool
			switch documentType {
			case polapi.DocumentTypeSupplierRfq:
				accepted = supapi.SaveSupplierRfq{IdempotencyKey: "k", SupplierRfqID: id}.Validate() == nil
			case polapi.DocumentTypePurchaseOrderChange:
				accepted = purapi.ApplyCommitmentChange{IdempotencyKey: "k", ChangeID: id, ExpectedVersion: 2}.Validate() == nil
			case polapi.DocumentTypeSupplierDelivery:
				accepted = purapi.VerifySupplierDelivery{IdempotencyKey: "k", DeliveryID: id, ExpectedVersion: 1, Decision: purapi.DecisionReject,
					Reason: "x"}.Validate() == nil
			case polapi.DocumentTypeSubcontractOrder:
				accepted = mfgapi.IssueSubcontract{IdempotencyKey: "k", SubcontractID: id, PlanID: "plan.1", OperationID: "op.1", Quantity: "1",
					UnitID: "PCS", UnitRevision: 1, Currency: "USD", MinorUnits: 2, ProcessingFeeMinor: "0", OrderID: "order.1",
					OrderLineID: "L1"}.Validate() == nil
			}
			if accepted && !ref {
				t.Errorf("%s: the command accepts ID %q, which POL refuses as a business reference", documentType, id)
			}
			if accepted != ref {
				t.Errorf("%s: the command accepts ID %q: %v; POL the reference: %v", documentType, id, accepted, ref)
			}
		}
	}
}
