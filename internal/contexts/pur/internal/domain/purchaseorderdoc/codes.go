package purchaseorderdoc

import "go.idp.xyz/idp-brant/internal/kernel"

// Codes of the document rules (error catalog V0.1) with the catalog's categories; the api package declares the
// same codes for callers.
const (
	CodeBusinessKeyConflict      = "BUSINESS_KEY_CONFLICT"      // 409: the revision has its document in that language
	CodeDocumentIntegrityFailure = "DOCUMENT_INTEGRITY_FAILURE" // the stored bytes are not the bound ones
	CodeDependencyNotSupported   = "DEPENDENCY_NOT_SUPPORTED"   // a renderer or language not delivered
	CodeCalculationLimitExceeded = "CALCULATION_LIMIT_EXCEEDED" // a document beyond 1 MiB
)

// Codes maps this package's codes to their categories.
var Codes = map[string]kernel.Category{
	CodeBusinessKeyConflict:      kernel.CategoryConflict,
	CodeDocumentIntegrityFailure: kernel.CategoryInvalid,
	CodeDependencyNotSupported:   kernel.CategoryInvalid,
	CodeCalculationLimitExceeded: kernel.CategoryInvalid,
}

func fail(code, path, reason string) error {
	if c, ok := Codes[code]; ok {
		return kernel.RejectAs(code, c, path, reason)
	}
	return kernel.Reject(code, path, reason)
}
