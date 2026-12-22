package api

import (
	"context"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list of subcontract orders (S7-12 follow-up, ADR-BR-NUM-007): a page of the subcontracts the
// caller sees, audited as subcontract_order.list under mfg.read. A subcontract is seen as
// subcontract_order.get decides it — its owner within the caller's data scope — and the data scope
// is applied in the query. The page is ordered by the subcontract's issue, most recent first
// (kernel.ListCursor on (issued at, ID)): the subcontract row stores no time of a later change, and
// its issue time never changes, so a subcontract that moves on keeps its place. An entry states
// what the stored row holds and computes nothing.

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits
// and hyphens, not starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// SubcontractStatuses are the statuses a SubcontractListQuery may name (SM-MFG-SUBCONTRACT).
var SubcontractStatuses = []string{StatusIssued, StatusInProgress, StatusCompleted, StatusCancelled}

// SubcontractListQuery asks for a page of subcontract orders. PlanID narrows to the subcontracts of
// one collaboration plan, FactoryID to one factory's, OrderID to those that serve one sales order,
// CommitmentID to those that cite one purchase commitment (a subcontract issued without one never
// matches), Number to the one that has this formal number. Search keeps those whose ID or number
// contains the text, whatever its case. After is the Next of the previous page, empty for the
// first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type SubcontractListQuery struct {
	Status       string
	PlanID       string
	FactoryID    string
	OrderID      string
	CommitmentID string
	Number       string
	Search       string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q SubcontractListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(SubcontractStatuses, q.Status):
		return schema("/status")
	case q.PlanID != "" && !kernel.ValidIdentifier(q.PlanID):
		return schema("/plan_id")
	case q.FactoryID != "" && !kernel.ValidIdentifier(q.FactoryID):
		return schema("/factory_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.CommitmentID != "" && !kernel.ValidIdentifier(q.CommitmentID):
		return schema("/commitment_id")
	case q.Number != "" && !documentNumber.MatchString(q.Number):
		return schema("/number")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// SubcontractSummary is one subcontract order of a list: the stored row as subcontract_order.get
// shows it, without its progress claims. Number is its formal number, empty for a subcontract issued
// before subcontract orders were numbered. CommitmentID is empty when the issue cited none.
// IssuedAt is when it was issued, the order of the list.
type SubcontractSummary struct {
	SubcontractID      string
	Number             string
	Status             string `enum:"issued,in_progress,completed,cancelled"`
	RowVersion         int64
	PlanID             string
	OperationID        string
	FactoryPartyID     string
	SkuID              string
	SpecRevision       int64
	Quantity           string
	UnitID             string
	UnitRevision       int64
	Currency           string
	MinorUnits         int
	ProcessingFeeMinor string
	CommitmentID       string
	OrderID            string
	OrderLineID        string
	OwnerActorID       string
	IssuedAt           time.Time
}

// SubcontractPage is a page of a SubcontractListQuery. Next is the After of the following page,
// empty on the last.
type SubcontractPage struct {
	Subcontracts []SubcontractSummary
	Next         string
}

// CommandListPlans is the audited list of collaboration plans (mfg.read).
const CommandListPlans = "collaboration_plan.list"

// PlanStatuses are the statuses a PlanListQuery may name (SM-MFG-PLAN).
var PlanStatuses = []string{StatusDraft, StatusPublished, StatusInProgress, StatusPaused, StatusCompleted, StatusCancelled}

// PlanListQuery asks for a page of the collaboration plans the caller sees (S7-06; owner 2026-12-22), as
// collaboration_plan.get decides it, the most recently opened first: a plan stores no time of a later change, so one
// that moves on keeps its place. A plan names no order; OrderID keeps the plans under which a subcontract the caller
// sees serves it. FactoryID keeps one factory's; Search those whose ID or note contains the text. After is the Next of
// the previous page, empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type PlanListQuery struct {
	Status    string
	OrderID   string
	FactoryID string
	Search    string
	After     string
	Limit     int
}

// Validate checks the closed contract.
func (q PlanListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Status, "/status", kernel.OneOf(PlanStatuses...)),
		kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier), kernel.Filter(q.FactoryID, "/factory_id", kernel.ValidIdentifier),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// PlanSummary is one plan of a list: how many operations and material responsibilities it holds, and the orders the
// subcontracts issued under it serve, of the subcontracts the caller sees. The rest is in collaboration_plan.get.
type PlanSummary struct {
	PlanID         string
	Status         string `enum:"draft,published,in_progress,paused,completed,cancelled"`
	RowVersion     int64
	FactoryPartyID string
	Operations     int
	Materials      int
	OrderIDs       []string
	OwnerActorID   string
	OpenedBy       kernel.ActorRef
	OpenedAt       time.Time
}

// PlanPage is a page of a PlanListQuery. Next is the After of the following page, empty on the last.
type PlanPage struct {
	Plans []PlanSummary
	Next  string
}

// ListQueries are MFG's audited list reads (mfg.read).
type ListQueries interface {
	// ListPlans is audited as collaboration_plan.list.
	ListPlans(ctx context.Context, q PlanListQuery) (PlanPage, error)
	// ListSubcontracts is audited as subcontract_order.list.
	ListSubcontracts(ctx context.Context, q SubcontractListQuery) (SubcontractPage, error)
}
