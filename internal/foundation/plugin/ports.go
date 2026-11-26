package plugin

import "go.idp.xyz/idp-brant/internal/kernel"

// DocumentProfile is the industry template of one document. Empty means generic.
type DocumentProfile string

const (
	ProfileGeneric DocumentProfile = "generic"
	ProfileApparel DocumentProfile = "apparel"
)

// Uniform returns the one profile in profiles. An empty set is generic. A mix is
// DOCUMENT_PROFILE_MISMATCH at path, with the instruction to split the shipment.
func Uniform(profiles []string, path string) (DocumentProfile, error) {
	if len(profiles) == 0 {
		return ProfileGeneric, nil
	}
	first, err := Canonical(profiles[0], path)
	if err != nil {
		return "", err
	}
	for _, p := range profiles[1:] {
		got, err := Canonical(p, path)
		if err != nil {
			return "", err
		}
		if got != first {
			return "", ProfileMismatch(path)
		}
	}
	return first, nil
}

// Canonical returns generic for an empty or generic profile and apparel for apparel.
// Anything else is SCHEMA_INVALID at path.
func Canonical(profile, path string) (DocumentProfile, error) {
	switch DocumentProfile(profile) {
	case "", ProfileGeneric:
		return ProfileGeneric, nil
	case ProfileApparel:
		return ProfileApparel, nil
	default:
		return "", kernel.Reject(kernel.CodeSchemaInvalid, path, "")
	}
}

// Verdict is the merged result of industry findings. reject dominates, then requires_approval.
type Verdict string

const (
	VerdictPass             Verdict = "pass"
	VerdictRequiresApproval Verdict = "requires_approval"
	VerdictReject           Verdict = "reject"
)

// Finding is one industry rule result. MergeFindings keeps every finding; the verdict is separate.
type Finding struct {
	RuleID        string
	Verdict       Verdict
	Code          string
	Path          string
	Message       string
	Waivable      bool
	ApprovalScope string
	EvidenceIDs   []string
}

// MergeFindings returns the strict aggregate. Order does not matter. The caller keeps findings.
func MergeFindings(findings []Finding) Verdict {
	out := VerdictPass
	for _, f := range findings {
		switch f.Verdict {
		case VerdictReject:
			return VerdictReject
		case VerdictRequiresApproval:
			out = VerdictRequiresApproval
		}
	}
	return out
}

// CostEstimateInput is what cost.estimate.v1 reads (design 4.2): the verified cost BOM revision with
// the supply price of each line, the demand lines in pieces with the colour and size the style
// matrix gives their SKU, and the company's measurement policy. The context read every value before
// the call; pricing.go declares the parts. Money stays in minor units.
type CostEstimateInput struct {
	// Currency is the calculation currency. Every price, labour delta and fee is stated in it.
	Currency kernel.Currency
	BOM      CostBOM
	Lines    []CostDemandLine
	// RequireMeasured is the company policy APP-D03: an unmeasured required parameter makes the
	// estimate not adoptable.
	RequireMeasured bool
	// Charged are the obligation IDs other components of the costing already pay. An obligation
	// is never charged twice.
	Charged []string
}

// CostEstimateOutput is the deterministic estimate. It is not a selling price. Adoptable false
// carries the findings that say why (BOM_UNVERIFIED) and no amount.
type CostEstimateOutput struct {
	Amount     kernel.Money
	Adoptable  bool
	Findings   []Finding
	Components []CostComponent
	// Skipped are the surcharges whose obligation was already charged.
	Skipped []string
}

// CostProvider is cost.estimate.v1 bound to one document profile. It does not touch a database.
type CostProvider interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	Estimate(in CostEstimateInput) (CostEstimateOutput, error)
}

// QuoteValidationInput is what quote.validate.v1 reads (design 5.2): the quote's lines with the
// style cells and the sample verdicts TRD read for them, the RFQ's verified matrix, the cited cost
// BOM as CostBOMGuard v1 judged it, the waivers the quote asks for and the company policy.
// pricing.go declares the parts. Paths in the findings are relative to the quote's data.
type QuoteValidationInput struct {
	Stage    string // StageFreeze or StageActivate
	Policy   QuotePolicy
	Lines    []QuoteLine
	RfqLines []QuoteRfqLine
	BOM      *QuoteBOM
	Waivers  []QuoteWaiver
}

// QuoteValidator runs after TRD's own checks on a freeze and on an activation.
type QuoteValidator interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	ValidateQuote(in QuoteValidationInput) ([]Finding, error)
}

// PackingValidationInput is packing.validate.v1. S7-03 fills it.
type PackingValidationInput struct{}

// PackingValidator checks assortment and carton rules.
type PackingValidator interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	ValidatePacking(in PackingValidationInput) ([]Finding, error)
}

// InspectionValidationInput is inspection.validate.v1. S7-03 fills it.
type InspectionValidationInput struct{}

// InspectionValidator checks apparel inspection parameters.
type InspectionValidator interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	ValidateInspection(in InspectionValidationInput) ([]Finding, error)
}
