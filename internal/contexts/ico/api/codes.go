package api

import "go.idp.xyz/idp-brant/internal/kernel"

// Codes ICO declares, with the error catalog's categories. ICO also answers with the shared kernel codes and passes on
// the verdicts of the guards and lookups it asks (REFERENCE_STALE, ORDER_NOT_ACTIVE, ORDER_APPROVAL_REVOKED, POL's
// configuration and FX codes).
const (
	CodeCounterpartNotOpen      = "COUNTERPART_NOT_OPEN"        // 409: the two companies are not both registered with each other and open
	CodeAgreementNotInForce     = "AGREEMENT_NOT_IN_FORCE"      // 422: no version signed by both is in force now, or not for these goods
	CodeAgreementOverlap        = "AGREEMENT_OVERLAP"           // 409: another agreement has the direction, goods and time
	CodeInternalQuantity        = "INTERNAL_QUANTITY_EXCEEDED"  // 409: more than the external order's line has open for internal orders
	CodeInternalOrderMismatch   = "INTERNAL_ORDER_MISMATCH"     // 409: a document is not what the internal order says
	CodeMessageNotIntact        = "MESSAGE_NOT_INTACT"          // 409: a message whose content is not what was sealed, or not for this company
	CodeMessageOutOfOrder       = "MESSAGE_OUT_OF_ORDER"        // 409: a message that does not follow the last one received
	CodeQuantityBelowShipped    = "QUANTITY_BELOW_SHIPPED"      // 422: less than was shipped or delivered
	CodeIndependentReviewNeeded = "INDEPENDENT_REVIEW_REQUIRED" // 422: two different people act
	CodeReferenceStale          = "REFERENCE_STALE"             // 409: an upstream fact changed while it was read
	CodeFXScopeMismatch         = "FX_SCOPE_MISMATCH"           // 422: a rate that is missing, or not of these currencies
	CodeBusinessKeyConflict     = "BUSINESS_KEY_CONFLICT"       // 409: the document is bound to another internal order
)

var codes = map[string]kernel.Category{
	CodeCounterpartNotOpen:      kernel.CategoryConflict,
	CodeAgreementNotInForce:     kernel.CategoryInvalid,
	CodeAgreementOverlap:        kernel.CategoryConflict,
	CodeInternalQuantity:        kernel.CategoryConflict,
	CodeInternalOrderMismatch:   kernel.CategoryConflict,
	CodeMessageNotIntact:        kernel.CategoryConflict,
	CodeMessageOutOfOrder:       kernel.CategoryConflict,
	CodeQuantityBelowShipped:    kernel.CategoryInvalid,
	CodeIndependentReviewNeeded: kernel.CategoryInvalid,
	CodeReferenceStale:          kernel.CategoryConflict,
	CodeFXScopeMismatch:         kernel.CategoryInvalid,
	CodeBusinessKeyConflict:     kernel.CategoryConflict,
}

// Codes returns the codes ICO declares with their categories.
func Codes() map[string]kernel.Category {
	out := make(map[string]kernel.Category, len(codes))
	for k, v := range codes {
		out[k] = v
	}
	return out
}

// Reject returns a rejection with a code ICO declares, at path. It panics on a code ICO does not declare.
func Reject(code, path, reason string) *kernel.Rejection {
	c, ok := codes[code]
	if !ok {
		panic("ico: undeclared rejection code " + code)
	}
	return kernel.RejectAs(code, c, path, reason)
}
