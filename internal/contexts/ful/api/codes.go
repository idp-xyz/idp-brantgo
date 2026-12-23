package api

import "go.idp.xyz/idp-brant/internal/kernel"

// Codes FUL declares (error catalog V0.1 rows whose contexts include FUL, and the codes FUL gives or
// passes on that the catalog lists for other contexts), with the catalog's categories (422 invalid,
// 409 conflict). FUL also answers with the shared kernel codes (SCHEMA_INVALID, INVALID_KNOWN_VALUE,
// REFERENCE_INVALID, INVALID_STATE, VERSION_CONFLICT, NOT_FOUND, PERMISSION_DENIED and the rest).
const (
	// CodeCommercialReleaseBlocked (409): the payment condition of the release's scope is not met
	// (STL's PaymentConditionGuard v2) and no exception covers it, or the command needs a granted
	// release of its scope and there is none.
	CodeCommercialReleaseBlocked = "COMMERCIAL_RELEASE_BLOCKED"
	// CodeTradeComplianceNotClear (409): no valid clear trade compliance conclusion covers the order
	// revision the shipment binds (CNX's TradeComplianceGuard v1).
	CodeTradeComplianceNotClear = "TRADE_COMPLIANCE_NOT_CLEAR"
	// CodeExportLicenseRequired (409): the conclusion says the goods need an export licence and no
	// allocation covers the shipment's lines (CNX's ExportLicenseGuard v1).
	CodeExportLicenseRequired = "EXPORT_LICENSE_REQUIRED"
	// CodeShipmentQuantityExceeded (409): the confirmed shipments of an order line and this one
	// exceed the line's quantity (FUL-INV-001; zero tolerance in S5).
	CodeShipmentQuantityExceeded = "SHIPMENT_QUANTITY_EXCEEDED"
	// CodeDeliveryToleranceExceeded (409): the confirmed shipments of an apparel order and this one
	// exceed what its delivery tolerance allows of a line, floor(ordered × (1 + per_line_over_pct)), or
	// of the whole order, floor(total ordered × (1 + over_pct)) (ADR-BR-EXT-007; a generic order keeps
	// SHIPMENT_QUANTITY_EXCEEDED).
	CodeDeliveryToleranceExceeded = "DELIVERY_TOLERANCE_EXCEEDED"
	// CodeQualityReleaseRequired (409): a line's quality release is unknown, revoked or outside its
	// validity (QLT's QualityReleaseGuard v1).
	CodeQualityReleaseRequired = "QUALITY_RELEASE_REQUIRED"
	// CodeQualityReleaseInsufficient (409): the shipment would ship more on a quality release than
	// the release has left after FUL's confirmed shipments.
	CodeQualityReleaseInsufficient = "QUALITY_RELEASE_INSUFFICIENT"
	// CodeSupplierDeliveryUnverified (409): a line's supplier delivery is not verified (PUR's
	// SupplierDeliveryGuard v2; a supplier's claim never counts).
	CodeSupplierDeliveryUnverified = "SUPPLIER_DELIVERY_UNVERIFIED"
	// CodeSupplierDeliveryInsufficient (409): the shipment would ship more of a supplier delivery
	// line than its verified quantity less FUL's confirmed shipments, or more of a purchase
	// commitment line than its verified deliveries less its approved dispositions less FUL's
	// confirmed shipments (FUL-INV-003, S5R-D05).
	CodeSupplierDeliveryInsufficient = "SUPPLIER_DELIVERY_INSUFFICIENT"
	// CodePartyScreeningNotClear (409): a party of the order is not screened clear now (PTY's
	// PartyScreeningGuard v1).
	CodePartyScreeningNotClear = "PARTY_SCREENING_NOT_CLEAR"
	// CodeOrderNotActive: the order is not active (TRD's verdict).
	CodeOrderNotActive = "ORDER_NOT_ACTIVE"
	// CodeOrderApprovalRequired and CodeOrderApprovalRevoked: the order's activating approval is
	// missing or was revoked (TRD's verdicts, passed on).
	CodeOrderApprovalRequired = "ORDER_APPROVAL_REQUIRED"
	CodeOrderApprovalRevoked  = "ORDER_APPROVAL_REVOKED"
	// CodeReferenceStale (409): the order moved to another revision or hash, or the supplier
	// delivery to another version, than the shipment binds.
	CodeReferenceStale = "REFERENCE_STALE"
	// CodeBusinessKeyConflict (409): the shipment ID holds another request.
	CodeBusinessKeyConflict = "BUSINESS_KEY_CONFLICT"
	// CodeDependencyNotSupported: STK is not enabled for a stock-route shipment, or a unit conversion
	// between an order line and its release or delivery.
	CodeDependencyNotSupported = "DEPENDENCY_NOT_SUPPORTED"
	// CodeStockInsufficient (409): the stock balance does not cover a stock-route line
	// (StockAvailability v2, STK-INV-001). cost_short uses the same code.
	CodeStockInsufficient = "STOCK_INSUFFICIENT"
	// CodeStockReservationConflict (409): the named reservation does not cover the line, or holds the
	// goods for another order line (StockAvailability v2).
	CodeStockReservationConflict = "STOCK_RESERVATION_CONFLICT"
	// CodeShipmentDocumentsUnreconciled (409): a difference of the document set is neither resolved
	// nor acknowledged, or the set lacks a required document (FUL-INV-004, BT12; S5-08).
	CodeShipmentDocumentsUnreconciled = "SHIPMENT_DOCUMENTS_UNRECONCILED"
	// CodeDocumentIntegrityFailure: a stored document's bytes are not the ones bound (the catalog
	// row lists TRD; FUL reads its renditions the same way).
	CodeDocumentIntegrityFailure = "DOCUMENT_INTEGRITY_FAILURE"
	// CodeInsuranceCoverageInsufficient (422): the insured amount of a CIF or CIP policy is below the
	// contract percentage (default 110 %) of the commercial invoice's value, or in another currency
	// (FUL-INV-005; S5-16).
	CodeInsuranceCoverageInsufficient = "INSURANCE_COVERAGE_INSUFFICIENT"
	// CodeCertificateNotApplicable (409): the certificate result a certificate of origin record names
	// does not apply to the shipment — another kind, market or specification, or outside its validity
	// (CNX's CertificateResultRef v1; CNX-INV-007; S5 C5).
	CodeCertificateNotApplicable = "CERTIFICATE_NOT_APPLICABLE"
	// CodeIndependentReviewRequired (422): the credit manager who would grant a payment-condition
	// exception evaluated the release (S5R-D28; role templates' independence row of
	// commercial_release.grant_exception).
	CodeIndependentReviewRequired = "INDEPENDENT_REVIEW_REQUIRED"
	// CodePackingRatioMismatch (422): an apparel packing breaks its assortment rule, does not add up
	// to the pieces shipped, or states a volume or weight the carton specification does not give
	// (apparel design 5.4; packing_apparel.go).
	CodePackingRatioMismatch = "PACKING_RATIO_MISMATCH"
	// CodeContainerCapacityExceeded (422): the cartons' total volume or gross weight is beyond the
	// net volume or payload of the container booked (apparel design 5.4, APP-D06), or those of the
	// shipments of a consolidation beyond its container's (FUL-INV-008; S7-05).
	CodeContainerCapacityExceeded = "CONTAINER_CAPACITY_EXCEEDED"
	// CodeConsolidationCustomerMismatch and CodeConsolidationProfileMismatch (422): a shipment of
	// another customer, or of another document profile, than the others of its consolidation
	// (FUL-INV-008; S7-05).
	CodeConsolidationCustomerMismatch = "CONSOLIDATION_CUSTOMER_MISMATCH"
	CodeConsolidationProfileMismatch  = "CONSOLIDATION_PROFILE_MISMATCH"
	// CodeShipmentAlreadyConsolidated (409): the shipment is in another standing consolidation.
	CodeShipmentAlreadyConsolidated = "SHIPMENT_ALREADY_CONSOLIDATED"
	// CodeConsolidationNotReady (409): the consolidation is not loaded, has an open review, or holds a
	// shipment without an actual packing, and the command needs that (FUL-INV-009; S7-05).
	CodeConsolidationNotReady = "CONSOLIDATION_NOT_READY"
)

var codes = map[string]kernel.Category{
	CodeCommercialReleaseBlocked:     kernel.CategoryConflict,
	CodeTradeComplianceNotClear:      kernel.CategoryConflict,
	CodeExportLicenseRequired:        kernel.CategoryConflict,
	CodeShipmentQuantityExceeded:     kernel.CategoryConflict,
	CodeDeliveryToleranceExceeded:    kernel.CategoryConflict,
	CodeQualityReleaseRequired:       kernel.CategoryConflict,
	CodeQualityReleaseInsufficient:   kernel.CategoryConflict,
	CodeSupplierDeliveryUnverified:   kernel.CategoryConflict,
	CodeSupplierDeliveryInsufficient: kernel.CategoryConflict,
	CodePartyScreeningNotClear:       kernel.CategoryConflict,
	CodeOrderNotActive:               kernel.CategoryInvalid,
	CodeOrderApprovalRequired:        kernel.CategoryInvalid,
	CodeOrderApprovalRevoked:         kernel.CategoryInvalid,
	CodeReferenceStale:               kernel.CategoryConflict,
	CodeBusinessKeyConflict:          kernel.CategoryConflict,
	CodeDependencyNotSupported:       kernel.CategoryInvalid,
	CodeStockInsufficient:            kernel.CategoryConflict,
	CodeStockReservationConflict:     kernel.CategoryConflict,
	// S5-08
	CodeShipmentDocumentsUnreconciled: kernel.CategoryConflict,
	CodeDocumentIntegrityFailure:      kernel.CategoryInvalid,
	// S5-16
	CodeInsuranceCoverageInsufficient: kernel.CategoryInvalid,
	// S5 C5
	CodeCertificateNotApplicable: kernel.CategoryConflict,
	// S5R-D28
	CodeIndependentReviewRequired: kernel.CategoryInvalid,
	// S7-03 packing
	CodePackingRatioMismatch:      kernel.CategoryInvalid,
	CodeContainerCapacityExceeded: kernel.CategoryInvalid,
	// S7-05 consolidation
	CodeConsolidationCustomerMismatch: kernel.CategoryInvalid,
	CodeConsolidationProfileMismatch:  kernel.CategoryInvalid,
	CodeShipmentAlreadyConsolidated:   kernel.CategoryConflict,
	CodeConsolidationNotReady:         kernel.CategoryConflict,
}

// Category returns the category of a code FUL declares.
func Category(code string) (kernel.Category, bool) {
	c, ok := codes[code]
	return c, ok
}

// Codes returns the codes FUL declares with their categories.
func Codes() map[string]kernel.Category {
	out := make(map[string]kernel.Category, len(codes))
	for k, v := range codes {
		out[k] = v
	}
	return out
}

// Reject returns a rejection with a code FUL declares, at path. It panics on a code FUL does not
// declare.
func Reject(code, path, reason string) *kernel.Rejection {
	c, ok := codes[code]
	if !ok {
		panic("ful: undeclared rejection code " + code)
	}
	return kernel.RejectAs(code, c, path, reason)
}
