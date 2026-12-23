package api

import (
	"context"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of purchase drafts, purchase commitments and supplier deliveries (the workbench's pages
// 采购 and 供应商交货): a page of the objects the caller sees, audited under pur.read.
//
// What a caller sees at all is what its read by ID does not answer NOT_FOUND for: the owner within
// the caller's data scope, applied in the query. The read by ID then asks TRD whether the caller
// still reads the object's order (and, for a draft, SUP whether the caller reads every supply
// condition it binds) and answers REFERENCE_INVALID when not. The list asks the same for the rows
// it scans, and what it does with a row the read by ID would refuse — or about which TRD or SUP
// answered a refusal — depends on the query:
//
//   - Without a filter the row is listed with Restricted true and nothing but what identifies it:
//     its ID, its owner and the time the list is ordered by, as a cost snapshot is
//     (cost_snapshot.list).
//   - With any filter (anything but After and Limit; Search is a filter) the row is not listed at
//     all: a row the caller may not read matches no filter, or every filter value would tell the
//     caller that value of it. The page is filled from the rows that follow, within a bound
//     (listquery.Scan): a page shorter than its limit that has a Next means that matching rows
//     were left out.
//
// The page is read again by ID in the audited read: a row that left the caller's sight or the
// filter meanwhile is not in the answer.
//
// A question that could not be asked at all (TRD or SUP failed or timed out) is not a refusal: the
// list fails, filtered or not, and the caller asks again.
//
// Commitments and deliveries are ordered by their last change, most recent first; drafts by their
// preparation (a draft row stores no time of a later change but its voiding). An entry states what
// the stored rows hold and computes nothing: no state derived from the clock (expired,
// supply_expired), and as a commitment's total the one its stored document has.

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits
// and hyphens, not starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// CommandListDrafts is the audited name of the page of purchase drafts. The page of commitments is
// audited as purchase.commitment.list and the page of deliveries as supplier_delivery.list, the
// names of the commitments of an order and of the deliveries of a commitment: each lists the
// objects the caller sees.
const CommandListDrafts = "purchase.draft.list"

// DraftStatuses, CommitmentStatuses and DeliveryStatuses are the stored statuses a list query may
// name. A delivery's status is verified while one of its versions is the verified one, otherwise
// the status of its latest claim.
var (
	DraftStatuses      = []string{StatusPrepared, StatusVoided}
	CommitmentStatuses = []string{CommitmentRequested, CommitmentApproved, CommitmentRejected, CommitmentRevoked, CommitmentIssued,
		CommitmentConfirmed, CommitmentCancelled}
	DeliveryStatuses = []string{DeliveryRecorded, DeliveryVerified, DeliveryRejected}
)

// period checks the bounds of a period, From included and Until not (UTC timestamps), and returns
// them as instants, nil when not set. field is the offending member when the period is not valid:
// a bound that is no timestamp, or an empty period (until).
func period(from, until string) (f, u *time.Time, field string) {
	bound := func(s string) (*time.Time, bool) {
		if s == "" {
			return nil, true
		}
		t, err := kernel.ParseTimestamp(s)
		if err != nil {
			return nil, false
		}
		at := kernel.Instant(t)
		return &at, true
	}
	var ok bool
	if f, ok = bound(from); !ok {
		return nil, nil, "from"
	}
	if u, ok = bound(until); !ok {
		return nil, nil, "until"
	}
	if f != nil && u != nil && !f.Before(*u) {
		return nil, nil, "until"
	}
	return f, u, ""
}

// DraftListQuery asks for a page of purchase drafts. Status is prepared or voided, SupplierID the
// supplier it buys from, OrderID the sales order it serves. Search keeps those whose ID contains
// the text, whatever its case. From and Until bound the preparation, From included and Until not.
// After is the Next of the previous page, empty for the first. Limit is 0 (kernel.DefaultListPage)
// to kernel.MaxListPage.
type DraftListQuery struct {
	Status     string
	SupplierID string
	OrderID    string
	Search     string
	From       string
	Until      string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q DraftListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(DraftStatuses, q.Status):
		return schema("/status")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, _, field := period(q.From, q.Until); field != "" {
		return schema("/" + field)
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q DraftListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until)
	return from, until
}

// DraftSummary is one purchase draft of a list: the stored row as purchase.draft.get shows it,
// without its document, lines and totals. Status is prepared or voided: whether its supply's
// validity has ended (supply_expired) is for the reader to see from SupplyValidUntil, and whether a
// commitment of it was issued is in the list of commitments (draft_id). A Restricted entry states
// only DraftID, OwnerActorID and PreparedAt.
type DraftSummary struct {
	DraftID          string
	Restricted       bool
	Status           string `enum:"prepared,voided"`
	RowVersion       *int64
	OrderID          string
	OrderRevision    *int64
	SupplierID       string
	Currency         string
	LineCount        *int64
	SupplyValidUntil time.Time
	OwnerActorID     string
	PreparedAt       time.Time
	VoidedAt         time.Time
}

// DraftPage is a page of a DraftListQuery. Next is the After of the following page, empty on the
// last.
type DraftPage struct {
	Drafts []DraftSummary
	Next   string
}

// CommitmentListQuery asks for a page of purchase commitments. Status is a stored status
// (CommitmentStatuses), SupplierID the supplier, OrderID the sales order it serves, DraftID the
// draft it commits, Number the purchase order number it has, from its issue or from the paper made
// before it. Search keeps those whose ID or purchase order number contains the text, whatever
// its case. From and Until bound the request, From included and Until not. After is the Next of the
// previous page, empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type CommitmentListQuery struct {
	Status     string
	SupplierID string
	OrderID    string
	DraftID    string
	Number     string
	Search     string
	From       string
	Until      string
	After      string
	Limit      int
}

// Validate checks the closed contract. A purchase order number is 1 to kernel.MaxSearchText
// characters without control characters: the commitment row holds numbers issued before POL formed
// every number.
func (q CommitmentListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(CommitmentStatuses, q.Status):
		return schema("/status")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.DraftID != "" && !kernel.ValidIdentifier(q.DraftID):
		return schema("/draft_id")
	case q.Number != "" && !kernel.ValidSearchText(q.Number):
		return schema("/number")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, _, field := period(q.From, q.Until); field != "" {
		return schema("/" + field)
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q CommitmentListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until)
	return from, until
}

// CommitmentSummary is one purchase commitment of a list: the stored row as purchase.commitment.get
// shows it, without its decision's reason and acknowledgements, evidence, confirmations, lines and
// revisions. Status is the stored status: whether an approval has run out (expired) is for the
// reader to see from ValidUntil. PONumber is empty until it is issued or its paper is made, whichever
// comes first (S8 round 2); IssuedAt and SentAt until it is issued,
// ValidUntil until it is approved, DecidedAt until it is decided, CancelledAt unless it was
// cancelled. Revision is its revision in force. GrossMinor is the total with tax of what it buys at
// that revision, in minor units of Currency, MinorUnits of them after the decimal point; a cancelled
// commitment keeps the total of what it bought (CommitmentRef v1 states the same). UpdatedAt is its
// last change, the order of the list. A Restricted entry states only CommitmentID, OwnerActorID and
// UpdatedAt.
// RequestedBy is who asked for the commitment, and CallerInvolved says the caller prepared its draft
// or asked for it, so purchase.commitment.decide refuses the caller's decision
// (INDEPENDENT_REVIEW_REQUIRED).
type CommitmentSummary struct {
	CommitmentID     string
	Restricted       bool
	PONumber         string
	Status           string `enum:"requested,approved,rejected,revoked,issued,confirmed,cancelled"`
	RowVersion       *int64
	Revision         *int64
	DraftID          string
	OrderID          string
	SupplierID       string
	Currency         string
	GrossMinor       string
	MinorUnits       *int
	SupplyValidUntil time.Time
	ValidUntil       time.Time
	OwnerActorID     string
	RequestedAt      time.Time
	DecidedAt        time.Time
	IssuedAt         time.Time
	SentAt           time.Time
	CancelledAt      time.Time
	UpdatedAt        time.Time
	RequestedBy      *kernel.ActorRef
	CallerInvolved   *bool
}

// CommitmentPage is a page of a CommitmentListQuery. Next is the After of the following page, empty
// on the last.
type CommitmentPage struct {
	Commitments []CommitmentSummary
	Next        string
}

// DeliveryListQuery asks for a page of supplier deliveries. Status is recorded, verified or
// rejected, as supplier_delivery.get states it; Pending keeps the deliveries with a claim that
// awaits its verification (a first claim, or a correction of a verified delivery). CommitmentID,
// SupplierID and OrderID keep the deliveries of one commitment, supplier or sales order; Number the
// one that has this formal number. Search keeps those whose ID or number contains the text,
// whatever its case. From and Until bound the hand-over the latest version states, From included
// and Until not. After is the Next of the previous page, empty for the first. Limit is 0
// (kernel.DefaultListPage) to kernel.MaxListPage.
type DeliveryListQuery struct {
	Status       string
	Pending      bool
	CommitmentID string
	SupplierID   string
	OrderID      string
	Number       string
	Search       string
	From         string
	Until        string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q DeliveryListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(DeliveryStatuses, q.Status):
		return schema("/status")
	case q.CommitmentID != "" && !kernel.ValidIdentifier(q.CommitmentID):
		return schema("/commitment_id")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.Number != "" && !documentNumber.MatchString(q.Number):
		return schema("/number")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, _, field := period(q.From, q.Until); field != "" {
		return schema("/" + field)
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q DeliveryListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until)
	return from, until
}

// DeliverySummary is one supplier delivery of a list: the stored root row as supplier_delivery.get
// shows it, with its commitment's purchase order number and what its latest version states of the
// hand-over, without its versions' lines and quantities, evidence and decisions. Number is its
// formal number, empty until a version of it is verified (and for one verified before deliveries
// were numbered). VerifiedVersion is absent while none is verified; PendingVersion is the version
// that awaits its verification, absent when none does. HandoverPlace, HandedOverAt and
// SupplierReference are those of version LatestVersion. UpdatedAt is its last change, the order of
// the list. A Restricted entry states only DeliveryID, OwnerActorID and UpdatedAt.
type DeliverySummary struct {
	DeliveryID        string
	Restricted        bool
	Number            string
	Status            string `enum:"recorded,verified,rejected"`
	RowVersion        *int64
	CommitmentID      string
	PONumber          string
	OrderID           string
	SupplierID        string
	LatestVersion     *int64
	VerifiedVersion   *int64
	PendingVersion    *int64
	HandoverPlace     string
	HandedOverAt      time.Time
	SupplierReference string
	OwnerActorID      string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// DeliveryPage is a page of a DeliveryListQuery. Next is the After of the following page, empty on
// the last.
type DeliveryPage struct {
	Deliveries []DeliverySummary
	Next       string
}

// The lists of what an order reviewer decides after a commitment is issued (the page 待我审批, owner
// 2026-12-22): commitment changes and dispositions of delivered goods. Both follow the rules above
// — an entry is seen as the read by ID of its commitment decides it — and are ordered by their
// preparation and request, which never change. The page of changes is audited as
// purchase.commitment.change.list, like the changes of one commitment.

// CommandListDispositions is the audited name of the page of dispositions.
const CommandListDispositions = "purchase.commitment.disposition.list"

// ChangeStatuses and DispositionStatuses are the statuses a list query may name. A change waits for its
// decision while it is draft, a disposition while it is requested.
var (
	ChangeStatuses      = []string{ChangeDraft, ChangeApproved, ChangeRejected, ChangeApplied}
	DispositionStatuses = []string{DispositionRequested, DispositionApproved, DispositionRejected}
)

// ChangeListQuery asks for a page of commitment changes. CommitmentID, SupplierID and OrderID keep
// those of one commitment, supplier or sales order, Number the one that has this formal number. After
// and Limit are as in a CommitmentListQuery.
type ChangeListQuery struct {
	Status       string
	CommitmentID string
	SupplierID   string
	OrderID      string
	Number       string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q ChangeListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(ChangeStatuses, q.Status):
		return schema("/status")
	case q.CommitmentID != "" && !kernel.ValidIdentifier(q.CommitmentID):
		return schema("/commitment_id")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.Number != "" && !documentNumber.MatchString(q.Number):
		return schema("/number")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ChangeSummary is one commitment change of a list: the stored row as purchase.commitment.change.get
// shows it, without its document, lines, deviations, evidence and decision's reason. Number is empty
// until the change is applied. CallerInvolved says the caller prepared the change or asked for the
// commitment, so purchase.commitment.change.decide refuses the caller's decision. A Restricted entry
// states only ChangeID, OwnerActorID (the commitment's owner) and PreparedAt.
type ChangeSummary struct {
	ChangeID       string
	Restricted     bool
	Number         string
	CommitmentID   string
	PONumber       string
	Status         string `enum:"draft,approved,rejected,applied"`
	RowVersion     *int64
	BaseRevision   *int64
	OrderID        string
	SupplierID     string
	Currency       string
	Reason         string
	PreparedBy     *kernel.ActorRef
	DecidedBy      *kernel.ActorRef
	DecidedAt      time.Time
	AppliedAt      time.Time
	CallerInvolved *bool
	OwnerActorID   string
	PreparedAt     time.Time
}

// ChangePage is a page of a ChangeListQuery. Next is the After of the following page, empty on the last.
type ChangePage struct {
	Changes []ChangeSummary
	Next    string
}

// DispositionListQuery asks for a page of dispositions of delivered goods. CommitmentID and OrderID
// keep those of one commitment or sales order. After and Limit are as in a CommitmentListQuery.
type DispositionListQuery struct {
	Status       string
	CommitmentID string
	OrderID      string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q DispositionListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(DispositionStatuses, q.Status):
		return schema("/status")
	case q.CommitmentID != "" && !kernel.ValidIdentifier(q.CommitmentID):
		return schema("/commitment_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// DispositionSummary is one disposition of a list: the commitment line's delivered goods it is about,
// what is to become of them (Disposition), how many and why, who asked for it and who decided. RowVersion is
// what purchase.commitment.disposition.decide expects. CallerInvolved says the caller asked for it, so
// the decision is someone else's. The evidence is in the read of its commitment. A Restricted entry
// states only DispositionID, OwnerActorID (the commitment's owner) and RequestedAt.
type DispositionSummary struct {
	DispositionID  string
	Restricted     bool
	CommitmentID   string
	PONumber       string
	Status         string `enum:"requested,approved,rejected"`
	RowVersion     *int64
	OrderID        string
	OrderLineID    string
	SupplierID     string
	Disposition    string `enum:"return_to_supplier,write_off,hold_for_reuse"`
	Quantity       string
	UnitID         string
	Reason         string
	RequestedBy    *kernel.ActorRef
	DecidedBy      *kernel.ActorRef
	DecidedAt      time.Time
	CallerInvolved *bool
	OwnerActorID   string
	RequestedAt    time.Time
}

// DispositionPage is a page of a DispositionListQuery. Next is the After of the following page, empty
// on the last.
type DispositionPage struct {
	Dispositions []DispositionSummary
	Next         string
}

// The reads of the page 供需分配 (owner 2026-12-22): the allocation reviews across orders, and how far
// orders are allocated. What they say rests on the sales order alone: it is shown to whoever TRD shows
// the order to, as allocation_review.get and demand_allocation.get decide it, and nothing is said of an
// order the caller does not read — no entry is Restricted. The page of reviews is audited as
// allocation_review.list, like the reviews of one order.

// CommandOrderCoverage is the audited name of OrderCoverageQuery.
const CommandOrderCoverage = "demand_allocation.coverage"

// AllocationReviewStatuses and AllocationReviewCauses are the values an AllocationReviewListQuery may
// name. A review waits for allocation_review.settle while it is open.
var (
	AllocationReviewStatuses = []string{ReviewOpen, ReviewSettled, ReviewSuperseded}
	AllocationReviewCauses   = reviewCauses
)

// AllocationReviewListQuery asks for a page of allocation reviews, most recently opened first: a
// review's opening never changes, so one that is settled or superseded keeps its place. OrderID keeps
// those of one sales order. After and Limit are as in a CommitmentListQuery.
type AllocationReviewListQuery struct {
	Status  string
	Cause   string
	OrderID string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q AllocationReviewListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(AllocationReviewStatuses, q.Status):
		return schema("/status")
	case q.Cause != "" && !slices.Contains(AllocationReviewCauses, q.Cause):
		return schema("/cause")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// AllocationReviewSummary is one review of a list: the stored row as allocation_review.get shows it,
// with the number of its items in place of the items. SettledBy and SettledAt are empty unless it was
// settled, SupersededBy and SupersededAt unless a later order change replaced it.
type AllocationReviewSummary struct {
	ReviewID        string
	OrderID         string
	OrderRevision   int64
	Cause           string `enum:"order_amended,order_cancelled,order_remainder_closed"`
	Status          string `enum:"open,settled,superseded"`
	RowVersion      int64
	ResponsibleRole string
	ItemCount       int64
	OpenedAt        time.Time
	SettledBy       *kernel.ActorRef
	SettledAt       time.Time
	SupersededBy    string
	SupersededAt    time.Time
}

// AllocationReviewPage is a page of an AllocationReviewListQuery. Next is the After of the following
// page, empty on the last.
type AllocationReviewPage struct {
	AllocationReviews []AllocationReviewSummary
	Next              string
}

// MaxCoverageOrders is the most orders one OrderCoverageQuery names.
const MaxCoverageOrders = 50

// OrderCoverageQuery asks how far up to MaxCoverageOrders sales orders are allocated to purchase
// drafts: what a page of orders needs to show which of them still have something to buy, without
// reading each.
type OrderCoverageQuery struct {
	OrderIDs []string
}

// Validate checks the closed contract: 1 to MaxCoverageOrders order IDs, each once.
func (q OrderCoverageQuery) Validate() error {
	return kernel.CheckAsked(q.OrderIDs, MaxCoverageOrders, "/order_id")
}

// OrderCoverage is the answer to an OrderCoverageQuery: the asked orders the caller reads in TRD, in
// ID order. An order that is not in it does not exist or is not shown to the caller.
type OrderCoverage struct {
	Orders []CoveredOrder
}

// CoveredOrder is how the lines of an order at its current revision stand against what is allocated of
// them now. Every one of LineCount lines is counted once: AllocatedLines are allocated in full,
// PartlyLines in part, UnallocatedLines not at all, and ExcessLines above what the order now needs (an
// amendment reduced the line; its allocation review says what holds it). RemovedLines are lines the
// revision no longer has of which something is still allocated. Quantities allocated are counted as
// demand_allocation.get counts them, the order's are TRD's, so a line of an order amended since its
// last allocation is judged on the amended quantity. Code is TRD's reason why the order takes no new
// purchase work (ORDER_NOT_ACTIVE and its like), empty when purchase.draft.prepare may allocate more.
type CoveredOrder struct {
	OrderID          string
	OrderRevision    int64
	Code             string
	LineCount        int64
	AllocatedLines   int64
	PartlyLines      int64
	UnallocatedLines int64
	ExcessLines      int64
	RemovedLines     int64
}

// ListQueries are PUR's audited list reads (pur.read).
type ListQueries interface {
	// ListAllocationReviews is audited as allocation_review.list.
	ListAllocationReviews(ctx context.Context, q AllocationReviewListQuery) (AllocationReviewPage, error)
	// OrderCoverage is audited as demand_allocation.coverage.
	OrderCoverage(ctx context.Context, q OrderCoverageQuery) (OrderCoverage, error)
	// ListDrafts is audited as purchase.draft.list.
	ListDrafts(ctx context.Context, q DraftListQuery) (DraftPage, error)
	// ListCommitments is audited as purchase.commitment.list.
	ListCommitments(ctx context.Context, q CommitmentListQuery) (CommitmentPage, error)
	// ListDeliveries is audited as supplier_delivery.list.
	ListDeliveries(ctx context.Context, q DeliveryListQuery) (DeliveryPage, error)
	// ListChanges is audited as purchase.commitment.change.list.
	ListChanges(ctx context.Context, q ChangeListQuery) (ChangePage, error)
	// ListDispositions is audited as purchase.commitment.disposition.list.
	ListDispositions(ctx context.Context, q DispositionListQuery) (DispositionPage, error)
}
