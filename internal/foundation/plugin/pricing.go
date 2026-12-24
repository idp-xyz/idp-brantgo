package plugin

import (
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The parts of CostEstimateInput, CostEstimateOutput and QuoteValidationInput (ports.go). A context
// reads every value before it calls the plugin and hands it over typed: decimals are exact
// kernel.Decimal, amounts kernel.Money in minor units, never a float.

// Stages a quote is validated at.
const (
	StageFreeze   = "freeze"
	StageActivate = "activate"
)

// Statuses of a cost BOM revision as CST stores them.
const (
	BOMDraft      = "draft"
	BOMVerified   = "verified"
	BOMSuperseded = "superseded"
	BOMWithdrawn  = "withdrawn"
)

// Formula bases of a cost BOM line (design 4.2).
const (
	FormulaDirect = "direct_qty"
	FormulaWidth  = "width_length_m"
	FormulaGSM    = "gsm_weight_kg"
)

// Kinds, scopes and allocations of a cost BOM surcharge.
const (
	SurchargeDyeLot  = "dye_lot_mcq"
	SurchargeTrim    = "trim_moq_surcharge"
	SurchargeSample  = "sample_dev_fee"
	SurchargePattern = "pattern_fee"

	ScopePerColor = "per_color"
	ScopePerStyle = "per_style"
	ScopePerOrder = "per_order"

	AllocationLump = "order_lump_sum"
	AllocationQty  = "allocate_by_qty"
)

// Sourcing modes of a garment (owner decision 2026-11-26): how it is bought decides what the cost
// BOM contributes. There is no third mode and no default.
const (
	// SourcingFullPackage: the supplier delivers the finished garment, materials and labour in its
	// price. The cost is what the supply conditions say; the cost BOM is read for what it tells
	// (usage, the minimums it would reach) and contributes no component.
	SourcingFullPackage = "full_package"
	// SourcingCutMakeTrim: the company supplies the materials and the purchase price is the
	// processing fee. The cost BOM lists what the company supplies and its components are added; a
	// labour line or a size labour premium in it would count the fee's labour twice and is refused.
	SourcingCutMakeTrim = "cut_make_trim"
)

// Kinds of an estimated component.
const (
	ComponentMaterial  = "material"    // one cost BOM line over every demand line
	ComponentLabour    = "labour"      // the size labour premiums (size_cm_delta_minor)
	ComponentSurcharge = "surcharge"   // a dye lot or trim minimum that the usage did not reach
	ComponentOneOffFee = "one_off_fee" // a sample development or pattern fee
)

// Sample stages in the order a style passes them, and the policy value that requires none.
const (
	SampleProto    = "proto"
	SampleFit      = "fit"
	SamplePP       = "pp_sample"
	SampleShipment = "shipment"
	SampleNone     = "none"
)

// Kinds of a waiver an apparel quote may ask for (APP-VAL-05).
const (
	WaiverDyeLotTolerance = "dye_lot_tolerance"
	WaiverSizeSurcharge   = "size_surcharge"
)

// CostBOM is one cost BOM revision as CST read it.
type CostBOM struct {
	BomID         string
	Revision      int64
	ContentSHA256 string
	Status        string
	Lines         []CostBOMLine
	Surcharges    []CostBOMSurcharge
}

// CostSizeGrade is the net consumption of one size and its labour premium per piece (nil for none).
type CostSizeGrade struct {
	SizeCode    string
	Consumption kernel.Decimal
	LabourDelta *kernel.Money
}

// SupplyPrice is the verified price of a material: UnitPrice of the estimate's currency per Basis
// units of the BOM line's unit.
type SupplyPrice struct {
	UnitPrice kernel.Decimal
	Basis     kernel.Decimal
}

// CostBOMLine is one material. A size-graded line is read by the demand line's size only: a size
// without a grade is BOM_SIZE_GRADE_MISSING, never the base size. BaseWidthCM is the width the
// consumption was stated for and ActualWidthCM the effective width of the fabric (width_length_m);
// GSM is the weight per square metre (gsm_weight_kg). Price is nil when the line names no priced
// supply.
type CostBOMLine struct {
	LineID        string
	MaterialKind  string
	MaterialCode  string
	Unit          string
	SizeGraded    bool
	Consumption   kernel.Decimal
	Grades        []CostSizeGrade
	Wastage       kernel.Decimal
	Shrinkage     kernel.Decimal
	Formula       string
	BaseWidthCM   *kernel.Decimal
	ActualWidthCM *kernel.Decimal
	GSM           *kernel.Decimal
	Measured      bool
	Price         *SupplyPrice
}

// CostBOMSurcharge is a minimum (dye lot, trim) with its threshold, or a one-off fee. A threshold
// without an amount is CHARGE_SCOPE_UNRESOLVED, never zero.
type CostBOMSurcharge struct {
	SurchargeID   string
	Kind          string
	Scope         string
	ColorCode     string
	MaterialCode  string
	Threshold     *kernel.Decimal
	ThresholdUnit string
	Amount        *kernel.Money
	Allocation    string
	FeeCategory   string
}

// CostDemandLine is one demand line in pieces with the colour and size of its SKU in the style
// matrix (empty for a BOM bound to one SKU).
type CostDemandLine struct {
	LineID    string
	SkuID     string
	ColorCode string
	SizeCode  string
	Quantity  kernel.Decimal
}

// CostShare is what one demand line receives of a component: its exact usage or weight and its
// amount. The amounts of a component's shares sum to the component, to the minor unit.
type CostShare struct {
	LineID string
	Weight kernel.Decimal
	Amount kernel.Money
}

// CostComponent is one explicit cost: a material line, the size labour premiums, a triggered
// minimum surcharge (it keeps the colour, the usage and the threshold that triggered it) or a
// one-off fee. Usage is the total quantity in Unit; RawAmount the exact amount before rounding.
type CostComponent struct {
	ID           string
	Kind         string
	SourceLineID string // cost BOM line ID or surcharge ID
	ObligationID string
	MaterialCode string
	ColorCode    string
	Usage        kernel.Decimal
	Unit         string
	Threshold    *kernel.Decimal
	Allocation   string
	RawAmount    kernel.Decimal
	Amount       kernel.Money
	Shares       []CostShare
}

// CostUsage is what one cost BOM line uses over every demand line, in the line's unit: information
// in both sourcing modes, the basis of a material component only in cut_make_trim.
type CostUsage struct {
	SourceLineID string
	MaterialKind string
	MaterialCode string
	Unit         string
	Usage        kernel.Decimal
}

// CostMinimum is a minimum (dye lot, trim) as the estimate judged it for one group of demand lines:
// the usage against the threshold and whether it is below it. In cut_make_trim a triggered minimum
// is also a surcharge component; in full_package it is information only (the supplier bears it).
type CostMinimum struct {
	SurchargeID  string
	Kind         string
	MaterialCode string
	ColorCode    string
	Usage        kernel.Decimal
	Threshold    kernel.Decimal
	Unit         string
	Triggered    bool
}

// QuotePolicy is the company policy an apparel quote is validated under (APP-D01, APP-D03).
// RequiredSampleStage is a sample stage or SampleNone.
type QuotePolicy struct {
	RequiredSampleStage        string
	SampleMissingNeedsApproval bool
	UnmeasuredNeedsApproval    bool
}

// DefaultQuotePolicy is the policy of a company that published none: a pp_sample approval is
// required, a missing approval blocks and an unmeasured parameter blocks.
func DefaultQuotePolicy() QuotePolicy { return QuotePolicy{RequiredSampleStage: SamplePP} }

// StyleCell is one cell of a confirmed style revision: the colour and size a SKU stands for.
type StyleCell struct {
	ItemID          string
	Revision        int64
	DocumentProfile string
	StyleCode       string
	ColorCode       string
	SizeCode        string
	SpecRevision    int64
}

// SampleFact is SampleGuard v1's answer for one stage a line requires. FromPolicy tells the stage
// the company policy requires from one the line asked for. ApprovedAt is when the approval was
// given (zero when there is none): after a substitution with sample impact an approval counts only
// when it was given after the substitution (QuoteBOM.SampleRequiredFrom).
//
// Fallback marks the answer for DefaultSampleStage on a line of which neither the policy nor the
// line itself requires a stage. Nothing requires that sample as long as the cost BOM requires none;
// when QuoteBOM.SampleRequiredFrom is set, design 4.3 requires a new sample approval whatever the
// policy says, and this is the stage it is judged at. The caller supplies it for every such line.
type SampleFact struct {
	Stage                string
	FromPolicy           bool
	Approved             bool
	Code                 string
	ApprovedSpecRevision int64
	SampleApprovalID     string
	ApprovedAt           time.Time
	Fallback             bool
}

// DefaultSampleStage is the stage a new sample approval is required at after a substitution with
// sample impact when neither the company's policy nor the line names a stage: the default policy's.
const DefaultSampleStage = SamplePP

// QuoteLine is one quoted line: its quantity in the quoted unit, the quantity TRD's calculation
// converted it to in the RFQ's unit, the confirmed style cells that hold its SKU and the sample
// verdicts.
type QuoteLine struct {
	Index        int
	LineID       string
	RfqLineID    string
	SkuID        string
	SpecRevision int64
	Quantity     kernel.Decimal
	Unit         string
	Converted    kernel.Decimal
	BaseUnit     string
	Styles       []StyleCell
	Samples      []SampleFact
	// BomID is the cost BOM the line was estimated from, when the quote's cost rests on one for each
	// of several styles (QuoteValidationInput.FurtherBOMs); empty when there is one for every line.
	BomID string
}

// QuoteRfqLine is one line of the RFQ's verified matrix.
type QuoteRfqLine struct {
	LineID   string
	SkuID    string
	Quantity kernel.Decimal
	UOM      string
}

// QuoteBOM is the cost BOM a quote cites as CostBOMGuard v1 judged it: a verified revision whose
// lines are not all measured, a blocking substitution without a decision, and the sizes of the
// quote's lines the revision has no grade for.
type QuoteBOM struct {
	// Path is the member of the quote's data the findings point at: its cost_bom_ref, or its
	// cost_snapshot_ref when the BOM is the one the snapshot was estimated from. Empty is /cost_bom_ref.
	Path                   string
	BomID                  string
	Revision               int64
	Unmeasured             bool
	SubstitutionUnapproved bool
	MissingSizes           []string
	// UnmeasuredInputs names what of the estimate rests on an estimate rather than a measurement
	// besides the BOM's own lines (the style's fabric width): it is judged like Unmeasured.
	UnmeasuredInputs []string
	// SampleRequiredFrom is the instant of the latest approved substitution with sample impact that
	// produced the revision or an earlier one (design 4.3); zero when there is none. A sample
	// approval given at or before it is of the material the substitution replaced: it does not
	// satisfy the quote (APP-VAL-03).
	SampleRequiredFrom time.Time
}

// QuoteWaiver is a relaxation the quote asks for; it needs an explicit approval.
type QuoteWaiver struct {
	Index  int
	Kind   string
	Reason string
}

// CostProviderFor returns the cost provider registered for profile, or nil when none is.
func (r *Registry) CostProviderFor(profile DocumentProfile) CostProvider {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, reg := range r.plugins {
		if reg.Cost != nil && reg.Cost.DocumentProfile() == profile {
			return reg.Cost
		}
	}
	return nil
}

// QuoteValidatorFor returns the registration whose quote validator is bound to profile, or false
// when none is: the caller refuses the document, never accepts it unchecked.
func (r *Registry) QuoteValidatorFor(profile DocumentProfile) (Registration, bool) {
	if r == nil {
		return Registration{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, reg := range r.plugins {
		if reg.Quote != nil && reg.Quote.DocumentProfile() == profile {
			return reg, true
		}
	}
	return Registration{}, false
}
