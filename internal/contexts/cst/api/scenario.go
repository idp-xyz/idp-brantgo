package api

import (
	"context"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// A cost scenario (CostScenario, T02 §7, §13.3; SM-CST-SCENARIO) selects, for the demand lines of
// one verified costing context revision, the supply condition lines they are bought under
// (SupplyConditionRef v1 of a supplier offer or purchase terms revision), the logistics offer
// revisions whose charges it adds and the cost_estimate exchange rates it adopts. A draft is saved
// whole; cost_scenario.evaluate computes an immutable evaluation of the current draft without
// changing its root version; cost_snapshot.freeze (snapshot.go) freezes a verified and comparable
// evaluation once.

const (
	// EventCostScenarioEvaluated is the event catalog's CostScenarioEvaluated.
	EventCostScenarioEvaluated = "idp-brant.cst.cost_scenario_evaluated.v1"

	CommandSaveScenario     = "cost_scenario.save_draft"
	CommandEvaluateScenario = "cost_scenario.evaluate"

	// Statuses of a scenario, and the receipt status of an evaluation.
	ScenarioDraft   = "draft"
	ScenarioFrozen  = "frozen"
	StatusEvaluated = "evaluated"

	// Kinds of the supply a scenario selects (SupplyConditionRef v1) and of its exchange rates.
	SupplySupplierOffer  = "supplier_offer"
	SupplyPurchaseTerms  = "purchase_terms"
	SupplyLogisticsOffer = "logistics_offer"
	KindFXRate           = "fx_rate"

	// Outcomes of an evaluation (CST-INV-001): only a verified and comparable one may be frozen.
	VerificationVerified    = "verified"
	VerificationProvisional = "provisional"
	ComparisonComparable    = "comparable"
	ComparisonNotComparable = "not_comparable"

	// Upstream contexts and uses of the inputs an evaluation binds (BoundInput).
	InputFromCST  = "cst"
	InputFromINQ  = "inq"
	InputFromCAT  = "cat"
	InputFromPOL  = "pol"
	InputFromSUP  = "sup"
	UseInput      = "input"      // in force for the evaluation; a freeze re-guards it
	UseAnchor     = "anchor"     // the verified event a delivery counts from
	UseProvenance = "provenance" // the source offer of independent purchase terms, history only

	MaxAllocations     = 200
	MaxLogisticsOffers = 200
	MaxCostBOMs        = 20 // styles of one industry scenario, CostBOMRef included
	MaxFXRefs          = 200
)

// SupplyRef is SupplyConditionRef v1: a supply condition kind (supplier_offer, purchase_terms or
// logistics_offer), its ID and the exact revision.
type SupplyRef struct {
	Kind     string
	ID       string
	Revision int64
}

// SupplyLineRef is a condition line of a supplier offer or purchase terms revision.
type SupplyLineRef struct {
	Kind            string `enum:"supplier_offer,purchase_terms"` // supplier_offer or purchase_terms
	ID              string
	Revision        int64
	ConditionLineID string
}

// ScenarioAllocation buys PurchaseQuantity (a decimal string, never a float) of demand line
// RfqLineID in the POL unit PurchaseUnitRef under condition line Source.
type ScenarioAllocation struct {
	RfqLineID        string
	PurchaseQuantity string
	PurchaseUnitRef  ConfigRef
	Source           SupplyLineRef
}

// ScenarioData is the content of a scenario draft. A draft may lack any field; an evaluation needs
// ContextRef, at least one allocation and SelectionReason. Omitted LogisticsOfferRefs and FXRefs
// select none (a charge the comparison basis requires is then missing, never zero).
type ScenarioData struct {
	ContextRef         *ContextRef
	Allocations        []ScenarioAllocation
	LogisticsOfferRefs []SupplyRef // kind logistics_offer
	FXRefs             []ConfigRef // POL fx_rate revisions
	SelectionReason    string
	// CostBOMRef cites the cost BOM revision the cost provider of the RFQ's document profile
	// estimates from (WBS S7-03; design 4.2). A scenario of an apparel RFQ needs it; a generic one is
	// refused with it. Omitted from the request hash when nil, so a request without it replays as it
	// did. ai:"-" keeps it out of the Q01 tool schema (the wave's rule: S7-04 changes the bundle on
	// purpose); the HTTP decoder and the gateway's Go type still take it.
	CostBOMRef *ScenarioBOMRef `json:",omitempty" ai:"-"`
	// FurtherCostBOMRefs cites one cost BOM revision for each further style of an apparel RFQ that
	// asks for several: every demand line is estimated from the cited BOM of its own style, and each
	// style's colour, size, minimums and one-off fees are its own. The order says nothing. Out of the
	// Q01 tool schema and of the request hash when empty, like CostBOMRef.
	FurtherCostBOMRefs []ScenarioBOMRef `json:",omitempty" ai:"-"`
	// SourcingMode states how the garment of an apparel scenario is sourced: full_package or
	// cut_make_trim. An apparel scenario must state it (no default, no inference from the BOM); a
	// generic one is refused with it. Out of the Q01 tool schema and of the request hash when empty,
	// like CostBOMRef.
	SourcingMode string `json:",omitempty" ai:"-" enum:"full_package,cut_make_trim"`
}

// Sourcing modes of an industry scenario (owner decision 2026-11-26). full_package: the supplier
// delivers the finished garment, and the cost is what the supply conditions say; the cost BOM is
// cited, guarded and read for what it tells (usage, the minimums it would reach) and contributes no
// cost component. cut_make_trim: the purchase allocation's price is the processing fee and the cost
// BOM lists what the company itself supplies; its components are added, and a labor_cm line or a
// size labour premium in it is refused (CHARGE_DOUBLE_COUNT).
const (
	SourcingFullPackage = "full_package"
	SourcingCutMakeTrim = "cut_make_trim"
)

// ScenarioBOMRef names one revision of a cost BOM.
type ScenarioBOMRef struct {
	BomID    string
	Revision int64
}

// SaveScenario creates a scenario at ExpectedVersion 0 or replaces its draft whole at the current
// root version (Python cost_scenario.save_draft). Every reference it states must be known to its
// owner and visible to the caller; whether it is in force is judged when the draft is evaluated.
type SaveScenario struct {
	IdempotencyKey  string
	ScenarioID      string
	ExpectedVersion int64
	Data            ScenarioData
}

// EvaluateScenario evaluates the current draft at ExpectedVersion (Python cost_scenario.evaluate).
// It appends an immutable evaluation and leaves the root version as it is.
type EvaluateScenario struct {
	IdempotencyKey  string
	ScenarioID      string
	ExpectedVersion int64
}

func (SaveScenario) cstCommand()     {}
func (EvaluateScenario) cstCommand() {}

// Validate checks the closed contract (Python commands.schema.json, cost_scenario.save_draft).
func (c SaveScenario) Validate() error {
	if err := head(c.IdempotencyKey, c.ScenarioID, c.ExpectedVersion, 0); err != nil {
		return err
	}
	return c.Data.validate("/args/data")
}

// Validate checks the closed contract (Python commands.schema.json, cost_scenario.evaluate).
func (c EvaluateScenario) Validate() error {
	return head(c.IdempotencyKey, c.ScenarioID, c.ExpectedVersion, 1)
}

func (d ScenarioData) validate(p string) error {
	if r := d.ContextRef; r != nil {
		if !kernel.ValidIdentifier(r.ContextID) {
			return schema(p + "/context_ref/context_id")
		}
		if err := revision(r.Revision, p+"/context_ref/revision"); err != nil {
			return err
		}
	}
	if d.Allocations != nil && (len(d.Allocations) < 1 || len(d.Allocations) > MaxAllocations) {
		return schema(p + "/allocations")
	}
	for i, a := range d.Allocations {
		ap := index(p+"/allocations", i)
		switch {
		case !kernel.ValidIdentifier(a.RfqLineID):
			return schema(ap + "/rfq_line_id")
		case !decimalQuantity(a.PurchaseQuantity):
			return schema(ap + "/purchase_quantity")
		}
		if err := a.PurchaseUnitRef.Validate(ap + "/purchase_unit_ref"); err != nil {
			return err
		}
		if a.PurchaseUnitRef.Kind != KindUnit {
			return schema(ap + "/purchase_unit_ref/kind")
		}
		s := a.Source
		switch {
		case s.Kind != SupplySupplierOffer && s.Kind != SupplyPurchaseTerms:
			return schema(ap + "/source/kind")
		case !kernel.ValidIdentifier(s.ID):
			return schema(ap + "/source/id")
		case !kernel.ValidIdentifier(s.ConditionLineID):
			return schema(ap + "/source/condition_line_id")
		}
		if err := revision(s.Revision, ap+"/source/revision"); err != nil {
			return err
		}
	}
	if len(d.LogisticsOfferRefs) > MaxLogisticsOffers {
		return schema(p + "/logistics_offer_refs")
	}
	for i, r := range d.LogisticsOfferRefs {
		rp := index(p+"/logistics_offer_refs", i)
		if r.Kind != SupplyLogisticsOffer {
			return schema(rp + "/kind")
		}
		if err := ref(r.Kind, r.ID, r.Revision, rp); err != nil {
			return err
		}
	}
	if len(d.FXRefs) > MaxFXRefs {
		return schema(p + "/fx_refs")
	}
	for i, r := range d.FXRefs {
		rp := index(p+"/fx_refs", i)
		if err := r.Validate(rp); err != nil {
			return err
		}
		if r.Kind != KindFXRate {
			return schema(rp + "/kind")
		}
	}
	if d.SelectionReason != "" && !text(d.SelectionReason, maxText) {
		return schema(p + "/selection_reason")
	}
	if d.SourcingMode != "" && d.SourcingMode != SourcingFullPackage && d.SourcingMode != SourcingCutMakeTrim {
		return schema(p + "/sourcing_mode")
	}
	if r := d.CostBOMRef; r != nil {
		if err := r.validate(p + "/cost_bom_ref"); err != nil {
			return err
		}
	}
	further := p + "/further_cost_bom_refs"
	if n := len(d.FurtherCostBOMRefs); n > 0 && (d.CostBOMRef == nil || n >= MaxCostBOMs) {
		return schema(further)
	}
	for i, r := range d.FurtherCostBOMRefs {
		if err := r.validate(index(further, i)); err != nil {
			return err
		}
		if r.BomID == d.CostBOMRef.BomID || slices.ContainsFunc(d.FurtherCostBOMRefs[:i], func(o ScenarioBOMRef) bool { return o.BomID == r.BomID }) {
			return schema(index(further, i) + "/bom_id")
		}
	}
	return nil
}

func (r ScenarioBOMRef) validate(p string) error {
	if !kernel.ValidIdentifier(r.BomID) {
		return schema(p + "/bom_id")
	}
	return revision(r.Revision, p+"/revision")
}

// decimalQuantity reports whether s is a decimal of the quantity format; its sign and its unit's
// precision are judged by the evaluation (INVALID_KNOWN_VALUE).
func decimalQuantity(s string) bool {
	_, err := kernel.ParseDecimal(s, kernel.QuantityFormat)
	return err == nil
}

// EvaluationReceipt is the answer of cost_scenario.evaluate: the command receipt (ObjectID is the
// evaluation ID, as Python's object_id is the result ID; RowVersion the scenario's root version,
// which evaluating leaves unchanged; Status "evaluated") and what the evaluation found.
type EvaluationReceipt struct {
	Receipt
	ScenarioID         string
	EvaluationID       string
	Number             int64
	ScenarioVersion    int64
	EngineVersion      string
	InputHash          string
	ResultHash         string
	VerificationStatus string
	ComparisonStatus   string
	Currency           string
	TotalMinor         string
}

// ScenarioCommands are the scenario commands of CST. Errors are as for Commands.
type ScenarioCommands interface {
	SaveScenario(ctx context.Context, cmd SaveScenario) (Receipt, error)
	EvaluateScenario(ctx context.Context, cmd EvaluateScenario) (EvaluationReceipt, error)
}

// EvaluationSummary is one evaluation of a scenario as its view lists it, in one of two forms.
// An evaluation cost_evaluation.get would show the caller is summarized in full, Restricted false.
// One it would refuse with PERMISSION_DENIED (the caller sees the scenario and does not read an
// input the evaluation bound) is summarized with Restricted true and what identifies it only: its
// ID, its number, the scenario version it evaluated, who made it and when. Nothing of its result
// is there: no hash of its input or result, no verification or comparison status, no total.
type EvaluationSummary struct {
	EvaluationID       string
	Number             int64
	ScenarioVersion    int64
	EvaluatedBy        kernel.ActorRef
	EvaluatedAt        time.Time
	Restricted         bool
	InputHash          string
	ResultHash         string
	VerificationStatus string `enum:"verified,provisional"`
	ComparisonStatus   string `enum:"comparable,not_comparable"`
	TotalMinor         string
}

// ScenarioView is a scenario with its draft and the evaluations computed from it, oldest first.
type ScenarioView struct {
	ScenarioID     string
	RootVersion    int64
	Status         string `enum:"draft,frozen"`
	ContentHash    string
	Data           ScenarioData
	Contributors   []string
	SavedBy        kernel.ActorRef
	SavedAt        time.Time
	LastEvaluation int64
	Evaluations    []EvaluationSummary
}

// BoundInput is one revision an evaluation read: its upstream context (cst, inq, cat, pol, sup, or
// evd for a source an input rests on, kind source, revision 1, use evidence), kind, ID, revision or
// row version, the content hash its owner gave (an RFQ's line set hash; a source's content SHA-256;
// empty for a CAT specification revision, which never changes) and its use.
type BoundInput struct {
	Context     string `json:"context"`
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Revision    int64  `json:"revision"`
	ContentHash string `json:"content_hash"`
	Use         string `json:"use"`
}

// EvaluationView is one stored evaluation: who computed it when, on which scenario version, the
// engine and normalization versions, the canonical documents with their SHA-256 hashes (Input is
// the normalized input, Document the result), the result and every input it bound.
type EvaluationView struct {
	EvaluationID         string
	ScenarioID           string
	Number               int64
	ScenarioVersion      int64
	EvaluatedBy          kernel.ActorRef
	AuthorityEpoch       int64
	EvaluatedAt          time.Time
	EngineVersion        string
	NormalizationVersion string
	Input                string
	InputHash            string
	Document             string
	ResultHash           string
	Result               EvaluationResult
	Inputs               []BoundInput
}

// EvaluationResult is the result document of an evaluation. Amounts are integer minor units as
// decimal strings; the JSON names are those of the stored document.
type EvaluationResult struct {
	EngineVersion          string                `json:"engine_version"`
	InputHash              string                `json:"input_hash"`
	ScenarioID             string                `json:"scenario_id"`
	ContextRef             EvaluatedContext      `json:"context_ref"`
	ContextKind            string                `json:"context_kind" enum:"actual,what_if"`
	Rfq                    EvaluatedRfq          `json:"rfq"`
	Currency               string                `json:"currency"`
	MinorUnits             int                   `json:"minor_units"`
	VerificationStatus     string                `json:"verification_status" enum:"verified,provisional"`
	ComparisonStatus       string                `json:"comparison_status" enum:"comparable,not_comparable"`
	TotalMinor             string                `json:"total_minor"`
	Components             []CostComponent       `json:"components"`
	ExcludedComponents     []ExcludedCharge      `json:"excluded_components"`
	Differences            []Difference          `json:"differences"`
	DeliveryChecks         []DeliveryCheck       `json:"delivery_checks"`
	CommercialChecks       []CommercialCheck     `json:"commercial_checks"`
	Assumptions            []EvaluatedAssumption `json:"assumptions"`
	CostBasis              string                `json:"cost_basis" enum:"nominal_direct_cost"`
	ExcludedCostCategories []string              `json:"excluded_cost_categories"`
	Budget                 BudgetUsage           `json:"budget"`
	SelectionReason        string                `json:"selection_reason"`
	Lines                  []LineTotal           `json:"lines"`
	Purchases              []PurchaseLine        `json:"purchases"`
	Charges                []ChargeDecision      `json:"charges"`
	// Estimate is the evidence of the industry estimate the result includes (WBS S7-03): absent
	// for a generic costing.
	Estimate *EvaluatedEstimate `json:"estimate,omitempty"`
	// FurtherEstimates are the estimates of the further styles of a costing that cites several cost
	// BOMs, in cost BOM ID order: each is of the demand lines of its own style. Their components are
	// among the result's with an ID that starts with the style's ordinal ("2/bom:<line>"). Absent for
	// a costing of one style.
	FurtherEstimates []EvaluatedEstimate `json:"further_estimates,omitempty"`
}

// EvaluatedEstimate records an industry estimate in a result: the provider, the cost BOM revision
// and style revision it read, the colour and size each demand line was costed for, what triggered
// each surcharge and fee, and the obligations that were not charged a second time. Its components
// are among the result's, with kind material, labour, surcharge or one_off_fee and source kind
// cost_bom.
type EvaluatedEstimate struct {
	ProviderID string `json:"provider_id"`
	// SourcingMode is full_package or cut_make_trim. In full_package the result holds no component
	// of the cost BOM: Usages and Minimums are what the BOM tells.
	SourcingMode string             `json:"sourcing_mode" enum:"full_package,cut_make_trim"`
	Usages       []EstimatedUsage   `json:"usage"`
	Minimums     []EstimatedMinimum `json:"minimums"`
	BOM          EvaluatedBOM       `json:"cost_bom_ref"`
	BOMHash      string             `json:"cost_bom_content_sha256"`
	StyleID      string             `json:"style_item_id,omitempty"`
	StyleRev     int64              `json:"style_revision,omitempty"`
	StyleHash    string             `json:"style_content_hash,omitempty"`
	Lines        []EstimatedLine    `json:"lines"`
	Triggers     []EstimatedTrigger `json:"triggers"`
	Skipped      []string           `json:"skipped_obligations"`
	// Unmeasured names what of the estimate rests on an estimate rather than a measurement
	// ("cost_bom_line:<id>", "style:fabric_width"); a quote on the snapshot is judged on it.
	Unmeasured []string `json:"unmeasured_inputs"`
}

// EstimatedUsage is what one cost BOM line uses over every demand line.
type EstimatedUsage struct {
	SourceLineID string `json:"cost_bom_line_id"`
	MaterialKind string `json:"material_kind" enum:"shell_fabric,lining,interlining,trim,packaging,labor_cm"`
	MaterialCode string `json:"material_code"`
	Usage        string `json:"usage"`
	Unit         string `json:"unit"`
}

// EstimatedMinimum is a minimum of the cost BOM against the usage of one group of demand lines:
// triggered means the usage is below the threshold. Only cut_make_trim charges it.
type EstimatedMinimum struct {
	SurchargeID  string `json:"surcharge_id"`
	Kind         string `json:"kind" enum:"dye_lot_mcq,trim_moq_surcharge"`
	MaterialCode string `json:"material_code"`
	ColorCode    string `json:"color_code,omitempty"`
	Usage        string `json:"usage"`
	Threshold    string `json:"threshold"`
	Unit         string `json:"unit"`
	Triggered    bool   `json:"triggered"`
}

// EvaluatedBOM is the cost BOM revision an estimate read.
type EvaluatedBOM struct {
	BomID    string `json:"bom_id"`
	Revision int64  `json:"revision"`
}

// EstimatedLine is the colour and size a demand line was estimated for.
type EstimatedLine struct {
	LineID    string `json:"line_id"`
	SkuID     string `json:"sku_id"`
	ColorCode string `json:"color_code,omitempty"`
	SizeCode  string `json:"size_code,omitempty"`
}

// EstimatedTrigger keeps why a surcharge or fee was charged.
type EstimatedTrigger struct {
	ComponentID  string `json:"component_id"`
	Kind         string `json:"kind" enum:"surcharge,one_off_fee"`
	MaterialCode string `json:"material_code,omitempty"`
	ColorCode    string `json:"color_code,omitempty"`
	Usage        string `json:"usage,omitempty"`
	Threshold    string `json:"threshold,omitempty"`
	Unit         string `json:"unit,omitempty"`
	Allocation   string `json:"allocation" enum:"order_lump_sum,allocate_by_qty"`
}

// EvaluatedContext is the costing context revision an evaluation costed.
type EvaluatedContext struct {
	ContextID string `json:"context_id"`
	Revision  int64  `json:"revision"`
}

// EvaluatedRfq is the RfqRef v1 the costing context bound.
type EvaluatedRfq struct {
	RfqID      string `json:"rfq_id"`
	RowVersion int64  `json:"row_version"`
	LinesHash  string `json:"lines_hash"`
}

// CostComponent is a purchase component or a payable charge (T02 §13.3): its exact amount in its
// own currency, its tax split there in minor units, the cost after recovery, the exchange rate and
// the amount in the calculation currency, allocated to lines in integer minor units (CST-INV-004).
type CostComponent struct {
	ComponentID    string           `json:"id"`
	Kind           string           `json:"kind" enum:"purchase,charge,material,labour,surcharge,one_off_fee"` // purchase or charge
	Source         EvaluatedRef     `json:"source"`
	SourceLineID   string           `json:"source_line_id"`
	ObligationID   string           `json:"obligation_id"`
	Quantity       string           `json:"quantity"`
	Unit           string           `json:"unit"`
	Currency       string           `json:"currency"`
	RawAmount      string           `json:"raw_amount"`
	NetMinor       string           `json:"net_minor"`
	TaxMinor       string           `json:"tax_minor"`
	GrossMinor     string           `json:"gross_minor"`
	RecoveredMinor string           `json:"recovered_minor"`
	CostMinor      string           `json:"cost_minor"`
	TaxProfile     EvaluatedRef     `json:"tax_profile_ref"`
	FXRate         string           `json:"fx_rate_ref,omitempty"`
	AmountMinor    string           `json:"amount_minor"`
	Allocations    []LineAllocation `json:"allocations"`
}

// EvaluatedRef is a typed reference to an exact revision in a result.
type EvaluatedRef struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

// LineAllocation is what one demand line receives of a component: its integer weight and amount.
type LineAllocation struct {
	LineID      string `json:"line_id"`
	Basis       string `json:"basis" enum:"quantity,weight,volume,amount,explicit,usage"`
	BaseInteger string `json:"base_integer"`
	AmountMinor string `json:"amount_minor"`
}

// ExcludedCharge is a charge shown but not added: included in another component or borne by the
// customer.
type ExcludedCharge struct {
	ComponentID  string       `json:"id"`
	Source       EvaluatedRef `json:"source"`
	SourceLineID string       `json:"source_line_id"`
	ObligationID string       `json:"obligation_id"`
	IncludedIn   string       `json:"included_in_component_ref,omitempty"`
	ReasonCode   string       `json:"reason_code"`
	Reason       string       `json:"reason"`
}

// Difference is a finding that keeps a result from being comparable or verified without refusing
// it.
type Difference struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// DeliveryCheck is a delivery rule as the evaluation resolved it: a date, or unresolved with the
// reason no date was assumed.
type DeliveryCheck struct {
	Path      string `json:"path"`
	Role      string `json:"role" enum:"requirement,supply"`
	Milestone string `json:"milestone" enum:"goods_ready,handover,arrival"`
	Place     string `json:"place"`
	TimeZone  string `json:"time_zone"`
	Status    string `json:"status" enum:"resolved,unresolved"`
	Date      string `json:"date,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// CommercialCheck records how a commercial term was reconciled for nominal direct cost.
type CommercialCheck struct {
	Path     string   `json:"path"`
	Category string   `json:"category"`
	Status   string   `json:"status" enum:"matched,normalized,different_cashflow,customer_borne,mismatch"`
	Reason   string   `json:"reason"`
	Refs     []string `json:"refs"`
}

// EvaluatedAssumption is an assumption of the costing context as the evaluation bound it: always
// unverified, with its proposer (T02 §15.2).
type EvaluatedAssumption struct {
	ID                 string `json:"id"`
	Path               string `json:"path"`
	ValueText          string `json:"value_text"`
	Reason             string `json:"reason"`
	ProposedByKind     string `json:"proposed_by_kind" enum:"human,ai"`
	ProposedByID       string `json:"proposed_by_id"`
	ProposedAt         string `json:"proposed_at"`
	VerificationStatus string `json:"verification_status" enum:"unverified"`
}

// BudgetUsage is what the calculation used of the resource budget (T02 §16.4).
type BudgetUsage struct {
	ExpandedNodes  int   `json:"expanded_nodes"`
	LoadedObjects  int   `json:"loaded_objects"`
	Operations     int   `json:"operations"`
	LoadedBytes    int64 `json:"loaded_bytes"`
	Components     int   `json:"components"`
	Packages       int   `json:"packages"`
	InclusionEdges int   `json:"inclusion_edges"`
}

// LineTotal is one demand line's cost.
type LineTotal struct {
	LineID      string `json:"line_id"`
	Quantity    string `json:"quantity"`
	Unit        string `json:"unit"`
	AmountMinor string `json:"amount_minor"`
}

// PurchaseLine is what the scenario buys under one condition line after aggregation.
type PurchaseLine struct {
	ComponentID string       `json:"component_id"`
	Source      EvaluatedRef `json:"source"`
	LineID      string       `json:"condition_line_id"`
	Quantity    string       `json:"quantity"`
	Unit        string       `json:"unit"`
}

// ChargeDecision is how one component counts in the charge graph (CST-INV-003).
type ChargeDecision struct {
	ComponentID  string `json:"component_id"`
	ObligationID string `json:"obligation_id"`
	Status       string `json:"status" enum:"payable,included,customer_borne"` // payable, included or customer_borne
	IncludedIn   string `json:"included_in_component_ref,omitempty"`
}

// ScenarioQueries is CST's audited read side of scenarios.
type ScenarioQueries interface {
	// GetScenario returns a scenario the caller sees, audited as cost_scenario.get. What each of
	// its evaluations computed is in it only for a caller cost_evaluation.get would show that
	// evaluation (EvaluationSummary).
	GetScenario(ctx context.Context, scenarioID string) (ScenarioView, error)
	// GetEvaluation returns an evaluation of a scenario the caller sees, audited as
	// cost_evaluation.get. Every input it bound must still be readable by the caller (Python
	// _history_access): PERMISSION_DENIED otherwise.
	GetEvaluation(ctx context.Context, evaluationID string) (EvaluationView, error)
}

// BoundEvaluation is the latest evaluation of a scenario as a freeze reads it (CST-INV-001): the
// scenario version it was computed on, the engine and normalization versions, the input and result
// hashes, the outcome and every input it bound, so the freeze re-guards them (RfqGuard v1 for the
// RFQ, ConfigGuard v1 for each POL input, SupplyConditionGuard v1 for each SUP input, the CST
// context and measurement revisions FOR SHARE) and compares the hashes.
type BoundEvaluation struct {
	EvaluationID         string
	ScenarioID           string
	Number               int64
	ScenarioVersion      int64
	ScenarioStatus       string
	ScenarioRootVersion  int64
	EvaluatedAt          time.Time
	EngineVersion        string
	NormalizationVersion string
	InputHash            string
	ResultHash           string
	VerificationStatus   string
	ComparisonStatus     string
	Currency             string
	TotalMinor           string
	Context              ContextRef
	Rfq                  RfqBinding
	Inputs               []BoundInput // sorted by context, kind, ID, revision and use
}

// Freezable returns nil for a verified and comparable result computed on the scenario's current
// version (CST-INV-001), and otherwise COST_INPUT_NOT_READY at path/verification_status for a
// provisional result, COMPARISON_BASIS_MISMATCH at path/comparison_status for a result that is not
// comparable, and REFERENCE_STALE at path/scenario_version when the draft changed since.
func (b BoundEvaluation) Freezable(path string) error {
	switch {
	case b.VerificationStatus != VerificationVerified:
		return kernel.RejectAs(CodeCostInputNotReady, kernel.CategoryInvalid, path+"/verification_status",
			"A provisional result is not frozen")
	case b.ComparisonStatus != ComparisonComparable:
		return kernel.RejectAs(CodeComparisonBasisMismatch, kernel.CategoryInvalid, path+"/comparison_status",
			"A result that is not comparable is not frozen")
	case b.ScenarioVersion != b.ScenarioRootVersion:
		return Reject(CodeReferenceStale, path+"/scenario_version")
	}
	return nil
}

// EvaluationLookups gives the freeze what an evaluation bound. It needs no permission beyond an
// active grant and is not audited; a scenario outside the caller's data scope or without an
// evaluation is NOT_FOUND. Inside its own transaction the freeze reads the same rows through CST's
// store, after locking the scenario root FOR UPDATE.
type EvaluationLookups interface {
	LatestEvaluation(ctx context.Context, scenarioID string) (BoundEvaluation, error)
}
