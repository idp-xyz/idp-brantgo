package api

import (
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// QuoteView is a quote root with all its revisions, oldest first.
type QuoteView struct {
	QuoteID         string
	DocumentProfile string `enum:"generic,apparel"`
	RootVersion     int64
	WorkingRevision int64 // 0: none
	ActiveRevision  int64 // 0: none
	LastRevision    int64
	Labels          []string
	InternalNote    string
	Control         ControlView
	Revisions       []RevisionView
	Reviews         []ReviewView   // in the order they were requested
	Approvals       []ApprovalView // in the order they were given
	Holds           []HoldView     // risk holds, in the order they were registered
	Conversion      *ConversionView
	// MultiOrderLedger is the quote-line consumption of a multi_order quote (TRD-INV-024). Nil,
	// and omitted from the quote read, when the quote is single_full and nothing has been consumed.
	MultiOrderLedger *MultiOrderLedger
	// PluginSnapshots are the findings the industry plugin of the quote's document profile gave
	// each revision when it was frozen and when it was activated (WBS S7-03; design 5.2, 7.1), with
	// what ran. They stay readable after the plugin is disabled. Empty for a generic quote.
	PluginSnapshots []PluginSnapshotView
}

// PluginSnapshotView is one validation of one revision: the stage (freeze or activate), the plugin
// with its exact version, contract version and manifest hash, the business hash the findings are
// of, the company policy they were judged under, the merged verdict (pass or requires_approval; a
// rejecting validation refuses its command and stores nothing), every finding, and the snapshot's
// SHA-256, which quote.review.decide restates to approve the findings that require approval.
type PluginSnapshotView struct {
	BusinessRevision int64
	Stage            string `enum:"freeze,activate"`
	PluginID         string
	PluginVersion    string
	ContractVersion  string
	ManifestSHA256   string
	BusinessHash     string
	Policy           PluginPolicyView
	// CostBasis is the cost basis the revision was frozen on and its activation guards: nil only
	// for a snapshot stored without one.
	CostBasis       *PluginCostBasisView
	Verdict         string `enum:"pass,requires_approval"`
	Findings        []PluginFindingView
	SnapshotSHA256  string
	ApprovalRuleIDs []string // the rule IDs of the findings that require approval, sorted
	RecordedBy      kernel.ActorRef
	RecordedAt      time.Time
}

// PluginPolicyView is the apparel policy of the quote's pricing policy revision as applied.
type PluginPolicyView struct {
	RequiredSampleStage string
	SampleMissing       string
	Unmeasured          string
}

// PluginCostBasisView is the cost BOM revision and content hash the quote's cost snapshot was
// estimated from, the style revision that gave the lines their colour and size, and the inputs of
// the estimate that are estimates rather than measurements.
type PluginCostBasisView struct {
	// SourcingMode is full_package (the cost is the supply conditions'; the cost BOM adds no
	// component) or cut_make_trim (a processing fee plus the company's materials from the BOM).
	SourcingMode     string `enum:"full_package,cut_make_trim"`
	BomID            string
	Revision         int64
	ContentSHA256    string
	StyleItemID      string
	StyleRevision    int64
	StyleContentHash string
	UnmeasuredInputs []string
	// FurtherStyles are the cost BOMs and styles of the further styles of a quote whose cost was
	// estimated from one cost BOM for each of several; empty for one.
	FurtherStyles []PluginStyleBasisView
}

// PluginStyleBasisView is PluginCostBasisView of one further style.
type PluginStyleBasisView struct {
	BomID            string
	Revision         int64
	ContentSHA256    string
	StyleItemID      string
	StyleRevision    int64
	StyleContentHash string
	UnmeasuredInputs []string
}

// PluginFindingView is one finding. Path points into the revision's commercial data; Subject tells
// two findings of one rule at one path apart (the sample stage, the size, the unmeasured input).
type PluginFindingView struct {
	RuleID        string
	Verdict       string `enum:"pass,requires_approval"`
	Code          string
	Path          string
	Subject       string
	Message       string
	Waivable      bool
	ApprovalScope string
	EvidenceIDs   []string
}

// MultiOrderLedger is the remaining quantity of each line of the active multi_order revision.
type MultiOrderLedger struct {
	Lines []MultiOrderLedgerLine
}

// MultiOrderLedgerLine is one line: the cap (empty when uncapped), what the ledger has consumed
// and what remains. Remaining is empty when the line is uncapped.
type MultiOrderLedgerLine struct {
	LineID           string
	QuotedQuantity   string
	MaxOrderQuantity string
	Uncapped         bool
	Consumed         string
	Remaining        string
}

// ControlView is the root's object control (control.go). A root that is not unbound names its task
// and, when bound from TRD 000009 on, the delegation its last bind or handoff recorded: the task's
// initiator and AI agent (S4 decision D-5).
type ControlView struct {
	State        string `enum:"unbound,bound,stopping,manual"` // unbound, bound, stopping or manual
	ControlEpoch int64
	TaskID       string // bound, stopping and manual
	InitiatorID  string
	AgentID      string
	ChangedBy    kernel.ActorRef
	ChangedAt    time.Time
}

// RevisionView is one business revision. Data is the draft as saved (for a frozen revision, as it
// was frozen; ExpiresAt in kernel.FormatTimestamp form). A frozen revision has its business hash,
// its issued_at and expires_at, who froze it, and Commercial: the normalized canonical commercial
// document, byte for byte what the business hash covers (Python protocol.business_hash). A
// discarded revision has who ended it, why and on which evidence.
type RevisionView struct {
	Revision       int64
	Status         string `enum:"working,frozen,pending_approval,active,superseded,withdrawn,cancelled,discarded"`
	BaseRevision   int64  // 0: none
	ContentHash    string
	Data           QuoteData
	Contributors   []string
	SavedBy        kernel.ActorRef
	SavedAt        time.Time
	BusinessHash   string
	IssuedAt       time.Time
	ExpiresAt      time.Time
	FrozenBy       kernel.ActorRef
	FreezeEpoch    int64
	FrozenAt       time.Time
	Commercial     string
	Calculation    *CalculationView // frozen: the server calculation Commercial seals
	DiscardedBy    kernel.ActorRef
	DiscardedAt    time.Time
	DiscardReason  string
	DiscardProofs  []Evidence
	AuthorityEpoch int64        // of the last save
	Formal         *FormalView  // active, superseded or cancelled: its formal document and commit evidence
	Closed         *ClosureView // withdrawn or cancelled
}

// CalculationView is the server calculation a frozen revision seals (its commercial document's
// calculation): amounts in minor units of the quote currency as integer strings (the comparison
// amounts in the comparison currency's), the margin verdict with the exact minimum margin and
// shortfall (major units of the comparison currency; "0" when the margin passes), the pricing
// policy revision and calculation version it was computed under, and the payment plan.
type CalculationView struct {
	NetMinor               string
	TaxMinor               string
	PayableMinor           string
	ComparisonCurrencyRef  ConfigRef
	SalesFXRef             *ConfigRef
	ComparisonRevenueMinor string
	CostMinor              string
	ProfitMinor            string
	MinimumMargin          string
	MarginRule             string // pass or requires_approval
	MarginShortfall        string
	PricingPolicyRef       ConfigRef
	CalculationVersion     string
	Payments               []PaymentView
}

// PaymentView is one stage of a payment plan: what it is due on and how many days after, by calendar or working days, whether
// FUL holds the shipping documents back until it is paid (ReleaseControl), and what the customer pays it by, absent for a
// remittance.
type PaymentView struct {
	StageID        string
	Percent        string
	AmountMinor    string
	Trigger        string `enum:"order_confirmed,before_shipment,after_shipment,after_invoice"`
	Days           int
	DayBasis       string `enum:"calendar,working"`
	ReleaseControl string `enum:"documents"`
	Instrument     string `enum:"letter_of_credit,documents_against_payment,documents_against_acceptance"`
}
