package plugin

import (
	"strconv"

	"go.idp.xyz/idp-brant/internal/kernel"
)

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
	RuleID  string
	Verdict Verdict
	Code    string
	Path    string
	// Subject tells two findings of one rule at one path apart (the sample stage, the size, the
	// waiver kind). An approval covers a finding by rule, code, path and subject.
	Subject       string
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
	// SourcingMode is how the garment is sourced, SourcingFullPackage or SourcingCutMakeTrim: the
	// context states it, the provider never infers it from the BOM.
	SourcingMode string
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
	// Usages and Minimums are what the cost BOM tells in either sourcing mode: the usage of each
	// line, and each minimum against its threshold.
	Usages   []CostUsage
	Minimums []CostMinimum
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
	// FurtherBOMs are the cost BOMs of the further styles of a quote whose cost was estimated from
	// one for each of several; each line then names its own (QuoteLine.BomID).
	FurtherBOMs []QuoteBOM
	Waivers     []QuoteWaiver
}

// QuoteValidator runs after TRD's own checks on a freeze and on an activation.
type QuoteValidator interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	ValidateQuote(in QuoteValidationInput) ([]Finding, error)
}

// PackingValidationInput is packing.validate.v1 (apparel design 5.4): one packing record of a
// shipment as FUL read it, in typed values. FUL reads every fact before the call — the shipment's
// lines with the colour and size CAT's style matrix gives each, the packages of the request, the
// assortment rule and carton specification it states, and the container capacity of the POL
// container_spec revision it names — so the validator touches no database, clock or network.
//
// Kind is plan or actual. Assortment, Carton and Container are nil when the record states none;
// Container is also nil for a load that does not take a whole container (LCL). A finding's Path is
// a JSON pointer into the command's arguments (/args/packages/0/contents).
type PackingValidationInput struct {
	Kind       string
	Lines      []PackingLine
	Packages   []PackingPackage
	Assortment *PackingAssortment
	Carton     *PackingCarton
	Container  *PackingContainer
}

// Kinds of a packing record and modes of an assortment rule.
const (
	PackingPlan   = "plan"
	PackingActual = "actual"

	// AssortmentRatio: every full carton holds, of each colour in it, the stated units of every size.
	AssortmentRatio = "ratio"
	// AssortmentSolid: every full carton holds one colour and one size, UnitsPerCarton pieces.
	AssortmentSolid = "solid"
)

// PackingLine is a shipment line: what it ships, and the colour and size of its SKU in the style
// the assortment names (both empty when the record states no assortment, or the style's matrix
// does not hold the SKU).
type PackingLine struct {
	LineID    string
	ColorCode string
	SizeCode  string
	Quantity  kernel.Decimal
}

// PackingContent is what each carton of a package holds of one shipment line, and the dye lot the
// packer states for it ("" when none).
type PackingContent struct {
	LineID            string
	QuantityPerCarton kernel.Decimal
	DyeLotNo          string
}

// PackingPackage is a group of Cartons equal cartons. Remainder declares it a remainder carton,
// which does not follow the ratio. GrossWeightKg, NetWeightKg and VolumeCbm are per carton as
// stated, nil when a plan leaves them out.
type PackingPackage struct {
	Cartons       int64
	Remainder     bool
	Contents      []PackingContent
	GrossWeightKg *kernel.Decimal
	NetWeightKg   *kernel.Decimal
	VolumeCbm     *kernel.Decimal
}

// PackingSizeUnits is the units of one size a full ratio carton holds of each colour.
type PackingSizeUnits struct {
	SizeCode       string
	UnitsPerCarton kernel.Decimal
}

// PackingAssortment is the assortment rule: Mode ratio with Sizes, or Mode solid with
// UnitsPerCarton; whether a declared remainder carton is allowed; whether one carton holds one dye
// lot.
type PackingAssortment struct {
	Mode                 string
	Sizes                []PackingSizeUnits
	UnitsPerCarton       kernel.Decimal
	AllowRemainderCarton bool
	SameDyeLotPerCarton  bool
}

// PackingCarton is the carton specification: outer dimensions in centimetres and the net and gross
// weight of a full carton in kilograms.
type PackingCarton struct {
	LengthCm      kernel.Decimal
	WidthCm       kernel.Decimal
	HeightCm      kernel.Decimal
	NetWeightKg   kernel.Decimal
	GrossWeightKg kernel.Decimal
}

// PackingContainer is the capacity of the full container the load is planned for, as the POL
// container_spec revision the record names states it.
type PackingContainer struct {
	ContainerType string
	NetVolumeCbm  kernel.Decimal
	PayloadKg     kernel.Decimal
}

// Utilisation is how far a load of volume CBM and gross KG fills the container: volume of its net volume
// and gross of its payload, in percent with two decimals, HALF_UP.
func (c PackingContainer) Utilisation(volume, gross kernel.Decimal) (volumePct, payloadPct string) {
	percent := func(part, whole kernel.Decimal) string {
		q, err := part.Mul(kernel.DecimalFromInt(100)).Quo(whole)
		if err != nil {
			return "?"
		}
		return q.StringFixed(2)
	}
	return percent(volume, c.NetVolumeCbm), percent(gross, c.PayloadKg)
}

// Load says what a load of cartons, volume CBM and gross KG takes of the container, with both
// utilisations.
func (c PackingContainer) Load(cartons int64, volume, gross kernel.Decimal) string {
	ofVolume, ofPayload := c.Utilisation(volume, gross)
	return strconv.FormatInt(cartons, 10) + " cartons take " + volume.String() + " CBM, " + ofVolume + " % of the " + c.NetVolumeCbm.String() +
		" CBM a " + c.ContainerType + " takes, and weigh " + gross.String() + " KG gross, " + ofPayload + " % of its " + c.PayloadKg.String() +
		" KG payload"
}

// PackingValidator checks assortment and carton rules.
type PackingValidator interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	ValidatePacking(in PackingValidationInput) ([]Finding, error)
}

// Dye lot policies of a style as an inspection binds them (CAT item dye_lot_policy).
const (
	DyeLotNone      = "none"
	DyeLotSameColor = "same_lot_per_color"
	DyeLotSameOrder = "same_lot_per_order"
)

// InspectionValidationInput is inspection.validate.v1: the inspections a quality release of an
// apparel subject is judged on. QLT reads them from its own records inside its transaction and
// hands them over; the validator reads nothing itself. Inspections are every valid (not superseded)
// inspection of the subject being released (Own), whether it states apparel checks or not, and the
// valid inspections with apparel checks of other subjects of the same order, style and colour (Own
// false), which only the dye lot rule reads.
type InspectionValidationInput struct {
	Inspections []ApparelInspection
}

// ApparelInspection is one valid inspection with apparel checks, and the style cell and
// specification it bound when it was recorded: the order, the style revision, the colour and size
// of the inspected SKU, the style's dye lot policy, its warp and weft shrinkage specification in
// percent and the lowest colour fastness grade it accepts (empty when it asks for none). Concession
// says that the inspection's disposition accepts goods by concession, on the customer's consent: it
// covers the dye lots the inspection states and nothing else. Unchecked says that the inspection
// states no apparel checks: nothing was measured, its dye lot is unknown and it bound no style cell
// (ItemID, the colour, the size, the policy and the specification are empty).
type ApparelInspection struct {
	InspectionID              string
	Own                       bool
	OrderID                   string
	ItemID                    string
	ItemRevision              int64
	ColorCode                 string
	SizeCode                  string
	DyeLotPolicy              string
	SpecWarpShrinkagePct      kernel.Decimal
	SpecWeftShrinkagePct      kernel.Decimal
	SpecColorFastnessGradeMin string
	Concession                bool
	Checks                    []ApparelCheck
	Unchecked                 bool
}

// ApparelCheck is what an inspection recorded of one dye lot. A value that was not measured is
// absent: an empty grade, a nil shrinkage, a nil pass. Absent is never zero and never a pass.
type ApparelCheck struct {
	DyeLotNo                 string
	ColorFastnessGrade       string
	WarpShrinkagePct         *kernel.Decimal
	WeftShrinkagePct         *kernel.Decimal
	MeasurementTolerancePass *bool
	EvidenceIDs              []string
}

// InspectionValidator checks apparel inspection parameters.
type InspectionValidator interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	ValidateInspection(in InspectionValidationInput) ([]Finding, error)
}
