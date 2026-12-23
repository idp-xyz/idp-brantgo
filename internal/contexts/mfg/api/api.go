// Package api is MFG's published contract (production collaboration and subcontracting, WBS S6-02;
// MFG-AGG-CollaborationPlan, MFG-AGG-SubcontractOrder; SM-MFG-PLAN, SM-MFG-SUBCONTRACT;
// MFG-INV-001, MFG-INV-002; S6-D02). Python has no manufacturing context. The company switch
// defaults to off.
//
//	mfg.module.configure       human only, administrator: enables or disables the company.
//	                           expected_version 0 inserts the setting.
//	collaboration_plan.publish human or AI, merchandiser: saves a draft or moves SM-MFG-PLAN.
//	                           expected_version 0 creates the plan. target draft saves it.
//	                           Publishing needs a material responsibility and an operation.
//	subcontract_order.issue    human only, purchaser: creates the subcontract issued. A cited
//	                           commitment is read from PUR before the transaction (R23).
//	operation.record_progress  human or AI, merchandiser: a source claim on the subcontract.
//	                           It does not move the plan, write stock or release quality.
//	material.handover          human only, purchaser: material of the plan handed to the factory of a
//	                           subcontract, used there, returned or scrapped (MFG-INV-002). The stock
//	                           movement is STK's, recorded in STK's own transaction before MFG
//	                           associates it with the subcontract (MaterialHandover v1, R42).
//
// HTTP writing routes refuse an AI actor before the body is read.
//
// Request members in snake_case. Scope, actor and tenant come from the principal.
package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Source is MFG's event source.
const Source = "idp-brant.mfg"

// Contract is the envelope contract on POST /api/brant/v1/mfg/commands/<command>.
const Contract = "brant.manufacturing/0.1.0"

// Commands, reads and events.
const (
	CommandConfigure = "mfg.module.configure"
	CommandPublish   = "collaboration_plan.publish"
	CommandIssue     = "subcontract_order.issue"
	CommandProgress  = "operation.record_progress"
	CommandHandover  = "material.handover"

	CommandGetSetting       = "mfg.setting.get"
	CommandGetPlan          = "collaboration_plan.get"
	CommandGetSubcontract   = "subcontract_order.get"
	CommandListSubcontracts = "subcontract_order.list"
	CommandGetSubject       = "inspection_subject.get"
	CommandAudit            = "mfg.audit"
	PermissionRead          = "mfg.read"
	PermissionAudit         = "mfg.audit"

	EventPlanPublished     = "idp-brant.mfg.collaboration_plan_published.v1"
	EventSubcontractIssued = "idp-brant.mfg.subcontract_order_issued.v1"
	EventProgressRecorded  = "idp-brant.mfg.operation_progress_recorded.v1"

	StatusDraft      = "draft"
	StatusPublished  = "published"
	StatusInProgress = "in_progress"
	StatusPaused     = "paused"
	StatusCompleted  = "completed"
	StatusCancelled  = "cancelled"
	StatusIssued     = "issued"
	StatusEnabled    = "enabled"
	StatusDisabled   = "disabled"

	MaterialFactoryPurchased = "factory_purchased"
	MaterialOurSupply        = "our_supply"
	MaterialCustomerSupply   = "customer_supply"
	MaterialMixed            = "mixed"

	HandoverTransfer = "handover_transfer"
	HandoverConsume  = "handover_consume"
	HandoverReturn   = "handover_return"
	HandoverScrap    = "handover_scrap"

	// SubjectSubcontractOperation is the inspection subject kind MFG publishes (R25).
	SubjectSubcontractOperation = "mfg_subcontract_operation"

	MaxNote   = 1000
	MaxName   = 200
	MaxReason = 1000
	MaxLoss   = 200
)

// Receipt is the closed success of a command.
type Receipt struct {
	ActionID   string
	ObjectID   string
	RowVersion int64
	Status     string
	Replayed   bool
}

// Reconciliation is what became of a command whose caller lost the answer.
type Reconciliation struct {
	State    kernel.ReconcileState
	ActionID string
	ObjectID string
	Receipt  *Receipt
}

// ConfigureModule sets the company switch. ExpectedVersion 0 creates it. Human only.
type ConfigureModule struct {
	IdempotencyKey  string
	Enabled         bool
	ExpectedVersion int64
}

// OperationInput is one operation task saved with the plan.
type OperationInput struct {
	OperationID  string
	Name         string
	Sequence     int64
	SkuID        string
	SpecRevision int64
	Quantity     string
	UnitID       string
	UnitRevision int64
}

// MaterialInput is one material responsibility saved with the plan.
type MaterialInput struct {
	MaterialID   string
	Kind         string
	SkuID        string
	Quantity     string
	UnitID       string
	UnitRevision int64
	LossBasis    string
}

// PublishPlan creates a plan or moves it. Target is the resulting state. ExpectedVersion 0
// creates it: target draft saves a draft, target published or cancelled applies that edge from
// draft in the same command. A later command sends the stored version. While the plan is a draft a
// note, and operations and materials, given replace those stored, and what is not given stays; a
// plan that left draft keeps what it was published with, whatever a later command states of them.
// Human or AI.
type PublishPlan struct {
	IdempotencyKey  string
	PlanID          string
	ExpectedVersion int64
	Target          string
	FactoryPartyID  string
	Note            string
	Operations      []OperationInput
	Materials       []MaterialInput
}

// IssueSubcontract creates subcontract SubcontractID against an operation of a published,
// in-progress or paused plan. CommitmentID, when set, cites PUR SubcontractDemand v1 (R23);
// the processing quantity is not a sales demand. Human only.
//
// The subcontract is issued with its formal number (S7-12; POL document type subcontract_order):
// POL issues it before MFG's transaction, as the issuing human (number.issue, NumberIssue v1, R90),
// for the subcontract ID as business reference, so an issue tried again gets the same number. It
// is asked only when the issue, judged on the plan and the subcontract as read with every check of
// the command, would create the subcontract; an issue the transaction refuses after that leaves the
// number with the subcontract ID, and one never issued leaves a gap. An issue answered from the
// subcontract it already created asks nothing. The command names no sequence: the company's
// numbering rule in force for subcontract orders numbers it, and there is no other way (the owner's
// decision of 2026-12-02). A company with no rule in force for the type is refused
// CONFIG_NOT_ACTIVE, one with several from before that invariant BUSINESS_KEY_CONFLICT, an
// exhausted rule SEQUENCE_EXHAUSTED, each at /args/subcontract_id with a reason that says what an
// administrator does (设置 › 单据编号); nothing is issued and nothing is taken.
type IssueSubcontract struct {
	IdempotencyKey     string
	SubcontractID      string
	PlanID             string
	OperationID        string
	Quantity           string
	UnitID             string
	UnitRevision       int64
	Currency           string
	MinorUnits         int
	ProcessingFeeMinor string
	CommitmentID       string
	OrderID            string
	OrderLineID        string
}

// RecordProgress records one source claim and moves the subcontract. It does not move the plan.
// Human or AI.
type RecordProgress struct {
	IdempotencyKey  string
	SubcontractID   string
	ProgressID      string
	ExpectedVersion int64
	OperationID     string
	ProgressKind    string
	Quantity        string
	UnitID          string
	ReportedAt      string
}

// RecordMaterialHandover records material handed over under a subcontract (material.handover). It
// takes subcontract_order.issue here and stock.issue and stk.read in STK, which records the movement of
// MovementID out of the balance named and, for a transfer to the factory or a return from it, the
// arrival CounterMovementID in the balance of the destination; material used or scrapped at the
// factory names neither (MFG-INV-002). The SKU is one of the plan's materials, the unit the
// subcontract's. The subcontract is one the caller sees and is not cancelled. Both modules are on.
// STK's movement stands before MFG stores the association: a command whose answer was lost is sent
// again with its key, which records nothing twice. Human only.
type RecordMaterialHandover struct {
	IdempotencyKey    string
	SubcontractID     string
	MovementID        string
	CounterMovementID string
	HandoverKind      string `json:"kind" enum:"handover_transfer,handover_consume,handover_return,handover_scrap"`
	SkuID             string
	LocationID        string
	BatchID           string
	CustodyKind       string `enum:"own_warehouse,external_factory_material,external_factory_wip,in_transit"`
	ToLocationID      string
	ToBatchID         string
	ToCustodyKind     string `enum:"own_warehouse,external_factory_material,external_factory_wip,in_transit"`
	Quantity          string
	UnitID            string
	UnitRevision      int64
	Reason            string
}

// Command is one of MFG's commands.
type Command interface{ mfgCommand() }

func (ConfigureModule) mfgCommand()        {}
func (PublishPlan) mfgCommand()            {}
func (IssueSubcontract) mfgCommand()       {}
func (RecordProgress) mfgCommand()         {}
func (RecordMaterialHandover) mfgCommand() {}

// Commands is MFG's command entry point.
type Commands interface {
	ConfigureModule(ctx context.Context, cmd ConfigureModule) (Receipt, error)
	PublishPlan(ctx context.Context, cmd PublishPlan) (Receipt, error)
	IssueSubcontract(ctx context.Context, cmd IssueSubcontract) (Receipt, error)
	RecordProgress(ctx context.Context, cmd RecordProgress) (Receipt, error)
	RecordMaterialHandover(ctx context.Context, cmd RecordMaterialHandover) (Receipt, error)
}

// SettingView is the company switch. A company that was never configured is disabled at version 0.
type SettingView struct {
	Enabled    bool
	RowVersion int64            // what module.configure expects
	UpdatedBy  *kernel.ActorRef // who last set it; nil when nobody ever did
	UpdatedAt  time.Time        // when; zero when nobody ever did
}

// OperationView is one operation of a plan.
type OperationView struct {
	OperationID  string
	Name         string
	Sequence     int64
	SkuID        string
	SpecRevision int64
	Quantity     string
	UnitID       string
	UnitRevision int64
}

// MaterialView is one material responsibility.
type MaterialView struct {
	MaterialID   string
	Kind         string `enum:"factory_purchased,our_supply,customer_supply,mixed"`
	SkuID        string
	Quantity     string
	UnitID       string
	UnitRevision int64
	LossBasis    string
}

// PlanView is a collaboration plan.
type PlanView struct {
	PlanID         string
	Status         string `enum:"draft,published,in_progress,paused,completed,cancelled"`
	RowVersion     int64
	FactoryPartyID string
	Note           string
	Operations     []OperationView
	Materials      []MaterialView
}

// SubcontractView is a subcontract order. CommitmentID is empty when the issue cited none.
// Number is its formal number (S7-12; POL document type subcontract_order), which it is issued with:
// empty for a subcontract issued before subcontract orders were numbered.
//
// The members after OrderLineID (S7-12 follow-up, the HTTP read GET /mfg/subcontracts/{id}) are what
// the issue bound besides: the factory, the SKU specification revision and the order revision, who
// issued it and when, and Progress, the factory's source claims recorded on it, oldest first (by the
// time reported, then ID). A claim is not a stock receipt or a quality release (MFG-INV-001).
//
// Handovers are the material handovers recorded under it, oldest first (material.handover). A
// handover is seen as its stock movement is, by who sees whoever recorded it: HandoversWithheld says
// that there are others the caller does not see, so what is listed is not all that was handed over.
type SubcontractView struct {
	SubcontractID      string
	Number             string
	Status             string `enum:"issued,in_progress,completed,cancelled"`
	RowVersion         int64
	PlanID             string
	OperationID        string
	Quantity           string
	UnitID             string
	UnitRevision       int64
	Currency           string
	MinorUnits         int
	ProcessingFeeMinor string
	CommitmentID       string
	OrderID            string
	OrderLineID        string
	FactoryPartyID     string
	SkuID              string
	SpecRevision       int64
	OrderRevision      int64
	IssuedBy           kernel.ActorRef
	IssuedAt           time.Time
	Progress           []ProgressView
	Handovers          []HandoverView
	HandoversWithheld  bool
}

// HandoverView is material handed over under a subcontract, as material.handover recorded it.
// CounterMovementID and the destination are set for a transfer and a return.
type HandoverView struct {
	MovementID        string
	CounterMovementID string
	Kind              string `enum:"handover_transfer,handover_consume,handover_return,handover_scrap"`
	SkuID             string
	LocationID        string
	BatchID           string
	CustodyKind       string `enum:"own_warehouse,external_factory_material,external_factory_wip,in_transit"`
	ToLocationID      string
	ToBatchID         string
	ToCustodyKind     string `enum:"own_warehouse,external_factory_material,external_factory_wip,in_transit"`
	Quantity          string
	UnitID            string
	UnitRevision      int64
	Reason            string
	OwnerActorID      string
	RecordedAt        time.Time
}

// ProgressView is one source claim of a subcontract (operation.record_progress): the kind the
// factory reported, the quantity, when it says, and who recorded it.
type ProgressView struct {
	ProgressID  string
	OperationID string
	Kind        string `enum:"in_progress,completed,cancelled"`
	Quantity    string
	UnitID      string
	ReportedAt  time.Time
	RecordedBy  kernel.ActorRef
}

// InspectionSubject is InspectionSubject v1 for kind mfg_subcontract_operation (R25). Code is
// empty when the subcontract can be inspected. Quantity is the subcontracted quantity, a source
// claim's completion is not a release, and this value is not a stock receipt.
//
// DocumentProfile is the document profile of the sales order the operation serves, as TRD's
// OrderProfile v1 states it (generic or apparel; WBS S7-03, apparel plugin design 5.4: QLT takes
// apparel checks on a subcontract operation of an apparel order and judges its release by them, as
// for a purchase commitment line). The profile is the order's, whoever asks. A subcontract issued
// without a demand commitment names its order unverified, so TRD may have no such order: then
// DocumentProfile is "" and ProfileCode (REFERENCE_INVALID) and ProfileReason ("TRD has no order
// <id>") say so, and QLT grants no release on the operation until TRD has the order. An MFG
// composed without the port to TRD states neither. Nothing TRD did not say is passed off as a
// profile.
type InspectionSubject struct {
	SubcontractID string
	OperationID   string
	PlanID        string
	FactoryID     string
	Status        string
	Revision      int64
	Hash          string
	OrderID       string
	OrderRevision int64
	OrderHash     string
	OrderLineID   string
	SkuID         string
	SpecRevision  int64
	UnitID        string
	UnitRevision  int64
	Quantity      string
	Code          string
	// DocumentProfile and the two members after it are last so that a value written without them
	// stays valid.
	DocumentProfile string
	ProfileCode     string
	ProfileReason   string
}

// Queries are MFG's audited reads. GetPlan and GetSubcontract are also the HTTP reads
// GET /mfg/collaboration_plans/{id} and GET /mfg/subcontracts/{id} (S7-12 follow-up).
type Queries interface {
	GetSetting(ctx context.Context) (SettingView, error)
	GetPlan(ctx context.Context, planID string) (PlanView, error)
	GetSubcontract(ctx context.Context, subcontractID string) (SubcontractView, error)
	ResolveInspectionSubject(ctx context.Context, subcontractID, operationID string) (InspectionSubject, error)
}

// Auditor is the audit trail.
type Auditor interface {
	Audit(ctx context.Context) ([]kernel.AuditEntry, error)
	// AuditPage returns a page of that trail, most recently recorded first.
	AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error)
	AuditRejected(ctx context.Context, command, objectID, code string) error
}

// Reconciler answers what became of a command without executing it.
type Reconciler interface {
	Reconcile(ctx context.Context, cmd Command) (Reconciliation, error)
}

// HandoverRequest is one material handover the composition root records in STK (MaterialHandover
// v1, R42) before MFG stores the association. MFG does not import STK; the composition root
// implements Handovers.
type HandoverRequest struct {
	IdempotencyKey    string
	MovementID        string
	CounterMovementID string
	Kind              string
	SkuID             string
	LocationID        string
	BatchID           string
	CustodyKind       string
	ToLocationID      string
	ToBatchID         string
	ToCustodyKind     string
	Quantity          string
	UnitID            string
	UnitRevision      int64
	Reason            string
}

// HandoverResult is the stock movement the port recorded. MovementID is the outbound movement.
type HandoverResult struct {
	MovementID string
	Replayed   bool
}

// Handovers is the port to STK. Enabled is false when the company has not enabled stock. Record
// runs in STK's own transaction, before MFG's.
type Handovers interface {
	Enabled(ctx context.Context) (bool, error)
	Record(ctx context.Context, req HandoverRequest) (HandoverResult, error)
}
