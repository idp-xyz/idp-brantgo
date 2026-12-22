package api

import (
	"context"
	"slices"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Container consolidations (WBS S7-05, 拼柜装载单; tactical model FUL-AGG-ContainerConsolidation,
// SM-FUL-CONSOLIDATION, SM-FUL-CONSOLIDATION-REVIEW, FUL-INV-008, FUL-INV-009): several prepared
// shipments, usually of several orders, that go into one full container. A shipment keeps its order,
// packing, booking, release and documents; the consolidation says which shipments share the container,
// whether they fit it, and what was measured of each when it was loaded, which STL splits the
// container's freight by.
//
//	consolidation.plan           human or AI (merchandiser): with expected_version 0 plans a new
//	                             consolidation of 2 to 50 shipments in one container; with its row
//	                             version replaces the shipments, the container or both of a planned one.
//	                             Every shipment is prepared and one the caller sees, of one customer
//	                             (CONSOLIDATION_CUSTOMER_MISMATCH) and one document profile
//	                             (CONSOLIDATION_PROFILE_MISMATCH), and in no other standing
//	                             consolidation (SHIPMENT_ALREADY_CONSOLIDATED). The bookings of those
//	                             that have one name this container type and the same ports. The volume
//	                             and gross weight of their current packings — the actual one when it is
//	                             recorded, the plan otherwise — are within the net volume and the
//	                             payload of the POL container_spec revision named, which is in force
//	                             (ConfigGuard v1): CONTAINER_CAPACITY_EXCEEDED otherwise, with both
//	                             utilisations and by how much.
//	consolidation.record_loaded  human only: the container was loaded, with its ISO 6346 number, seal and
//	                             evidence. Every shipment has its actual packing and no review is open
//	                             (CONSOLIDATION_NOT_READY); the capacity is checked on what was measured,
//	                             which the consolidation keeps and never changes.
//	consolidation.cancel         human only: frees the shipments for another consolidation and closes the
//	                             open reviews; not once one of them was confirmed.
//	consolidation.settle_review  human only: settles every open review, as replanned — the shipments they
//	                             are about have left the consolidation — or unaffected; neither while a
//	                             shipment of it is cancelled, or stale because its order moved on, unless
//	                             another one was confirmed: that container has left, and unaffected
//	                             settles the review.
//
// While a shipment is in a standing consolidation — planned or loaded — shipment.confirm needs it loaded
// and without an open review (CONSOLIDATION_NOT_READY). A review opens in the transaction of what made
// it necessary: an order change leaves a shipment of it stale (the consumer ful.shipment_review), a
// shipment of it is cancelled, or the actual packing of one is recorded again after the loading.
//
// Request members in snake_case: consolidation.plan {consolidation_id, expected_version, container_type
// (20GP, 40GP or 40HQ), container_spec_ref {kind, id, revision}, shipment_ids, note (optional)};
// consolidation.record_loaded {consolidation_id, expected_version, container_no, seal_no, loaded_at,
// evidence_ids}; consolidation.cancel {consolidation_id, expected_version, reason};
// consolidation.settle_review {consolidation_id, expected_version, disposition, reason}.
const (
	CommandPlanConsolidation         = "consolidation.plan"
	CommandRecordConsolidationLoaded = "consolidation.record_loaded"
	CommandCancelConsolidation       = "consolidation.cancel"
	CommandSettleConsolidationReview = "consolidation.settle_review"

	// Reads: one consolidation and a page of them (ful.read).
	CommandGetConsolidation   = "container_consolidation.get"
	CommandListConsolidations = "container_consolidation.list"

	// States of a consolidation (SM-FUL-CONSOLIDATION).
	ConsolidationPlanned   = "planned"
	ConsolidationLoaded    = "loaded"
	ConsolidationCancelled = "cancelled"

	// ReviewClosed is the state of a consolidation's review that the consolidation's cancellation closed;
	// the others are ReviewOpen and ReviewSettled (SM-FUL-CONSOLIDATION-REVIEW).
	ReviewClosed = "closed"

	// What opens a review of a consolidation besides the order changes CauseOrderAmended,
	// CauseOrderCancelled and CauseOrderRemainderClosed.
	CauseShipmentCancelled    = "shipment_cancelled"
	CausePackingRecordedAgain = "packing_recorded_again"

	// Dispositions of consolidation.settle_review.
	ConsolidationReplanned  = "replanned"
	ConsolidationUnaffected = "unaffected"

	// MinConsolidated and MaxConsolidated bound the shipments of a consolidation.
	MinConsolidated = 2
	MaxConsolidated = 50
)

// ConsolidationStatuses are the values a ConsolidationListQuery may name, ConsolidationDispositions those
// of consolidation.settle_review.
var (
	ConsolidationStatuses     = []string{ConsolidationPlanned, ConsolidationLoaded, ConsolidationCancelled}
	ConsolidationDispositions = []string{ConsolidationReplanned, ConsolidationUnaffected}
)

// PlanConsolidation plans consolidation ConsolidationID of ShipmentIDs in a container of ContainerType
// with the capacity of ContainerSpecRef (ExpectedVersion 0), or replaces the shipments and the container
// of the planned one at ExpectedVersion. Human or AI.
type PlanConsolidation struct {
	IdempotencyKey   string
	ConsolidationID  string
	ExpectedVersion  int64
	ContainerType    string `enum:"20GP,40GP,40HQ"`
	ContainerSpecRef ConfigRef
	ShipmentIDs      []string
	Note             string `json:",omitempty"`
}

// RecordConsolidationLoaded records that planned consolidation ConsolidationID was loaded at LoadedAt
// into container ContainerNo under seal SealNo, on the EVD sources EvidenceIDs. Human only.
type RecordConsolidationLoaded struct {
	IdempotencyKey  string
	ConsolidationID string
	ExpectedVersion int64
	ContainerNo     string
	SealNo          string
	LoadedAt        string
	EvidenceIDs     []string
}

// CancelConsolidation cancels consolidation ConsolidationID for Reason. Human only.
type CancelConsolidation struct {
	IdempotencyKey  string
	ConsolidationID string
	ExpectedVersion int64
	Reason          string
}

// SettleConsolidationReview settles every open review of consolidation ConsolidationID with Disposition
// and Reason. Human only.
type SettleConsolidationReview struct {
	IdempotencyKey  string
	ConsolidationID string
	ExpectedVersion int64
	Disposition     string `enum:"replanned,unaffected"`
	Reason          string
}

func (PlanConsolidation) fulCommand()         {}
func (RecordConsolidationLoaded) fulCommand() {}
func (CancelConsolidation) fulCommand()       {}
func (SettleConsolidationReview) fulCommand() {}

func consolidationHead(key, consolidationID string) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(consolidationID):
		return schema("/args/consolidation_id")
	}
	return nil
}

// Validate checks the closed contract: a full container with its container_spec revision and
// MinConsolidated to MaxConsolidated distinct shipments.
func (c PlanConsolidation) Validate() error {
	if err := consolidationHead(c.IdempotencyKey, c.ConsolidationID); err != nil {
		return err
	}
	switch {
	case c.ExpectedVersion < 0 || c.ExpectedVersion > maxVersion:
		return schema("/args/expected_version")
	case !FullContainer(c.ContainerType):
		return schema("/args/container_type")
	}
	if err := c.ContainerSpecRef.validate(KindContainerSpec, "/args/container_spec_ref"); err != nil {
		return err
	}
	switch {
	case len(c.ShipmentIDs) < MinConsolidated || len(c.ShipmentIDs) > MaxConsolidated:
		return schema("/args/shipment_ids")
	case c.Note != "" && !Reason(c.Note):
		return schema("/args/note")
	}
	for i, id := range c.ShipmentIDs {
		if !kernel.ValidIdentifier(id) || slices.Contains(c.ShipmentIDs[:i], id) {
			return schema(index("/args/shipment_ids", i))
		}
	}
	return nil
}

// Validate checks the closed contract: a container number whose ISO 6346 check digit holds
// (INVALID_KNOWN_VALUE otherwise), a seal number, a UTC timestamp and 1 to MaxEvidence sources.
func (c RecordConsolidationLoaded) Validate() error {
	if err := consolidationHead(c.IdempotencyKey, c.ConsolidationID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case !ContainerNumber(c.ContainerNo):
		return schema("/args/container_no")
	case !documentNumber(c.SealNo):
		return schema("/args/seal_no")
	case len(c.EvidenceIDs) == 0:
		return schema("/args/evidence_ids")
	}
	if d := containerCheckDigit(c.ContainerNo); d != int(c.ContainerNo[10]-'0') {
		return invalid("/args/container_no", "The check digit of "+c.ContainerNo[:10]+" is "+strconv.Itoa(d)+", not "+c.ContainerNo[10:]+
			": a letter or digit was mistyped")
	}
	if _, err := kernel.ParseTimestamp(c.LoadedAt); err != nil {
		return schema("/args/loaded_at")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids")
}

// containerCheckDigit is the ISO 6346 check digit of the first ten characters of container number n:
// each stands for a value — a digit for itself, the letters A to Z for 10 to 38 without the multiples of
// 11 —, weighted by two to the power of its place; the digit is their sum modulo 11, 10 written as 0.
func containerCheckDigit(n string) int {
	sum := 0
	for i := 0; i < 10; i++ {
		v := int(n[i] - '0')
		if n[i] >= 'A' {
			v = int(n[i]-'A') + 10
			v += (v - 1) / 10 // 11, 22 and 33 are left out
		}
		sum += v << i
	}
	return sum % 11 % 10
}

// Validate checks the closed contract.
func (c CancelConsolidation) Validate() error {
	if err := consolidationHead(c.IdempotencyKey, c.ConsolidationID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c SettleConsolidationReview) Validate() error {
	if err := consolidationHead(c.IdempotencyKey, c.ConsolidationID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case !slices.Contains(ConsolidationDispositions, c.Disposition):
		return schema("/args/disposition")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	return nil
}

// LoadView is what goes into a container, of one shipment or of all: volume, gross and net weight and
// cartons, and the pieces in UnitID. Pieces and UnitID are empty for goods in several units.
type LoadView struct {
	VolumeCbm     string
	GrossWeightKg string
	NetWeightKg   string
	CartonCount   int64
	Pieces        string
	UnitID        string
}

// ConsolidationMemberView is a shipment of a consolidation: its number, state and the order revision it
// binds, its current booking (nil: none) and its load by packing record PackingVersion of PackingKind —
// what was measured when the container was loaded, and before that its current packing. Load is nil, and
// the packing empty, while that packing leaves out a weight or a volume.
type ConsolidationMemberView struct {
	ShipmentID     string
	ShipmentNumber string
	ShipmentStatus string `enum:"prepared,confirmed,cancelled"`
	Order          OrderBinding
	PackingKind    string `enum:"plan,actual"`
	PackingVersion int64
	Load           *LoadView
	Booking        *BookingView
}

// ConsolidationLoadingView is the loading of the container.
type ConsolidationLoadingView struct {
	ContainerNo    string
	SealNo         string
	LoadedAt       time.Time
	EvidenceIDs    []string
	RecordedBy     kernel.ActorRef
	RecordedAt     time.Time
	AuthorityEpoch int64
}

// ConsolidationReviewView is a review of a consolidation: shipment ShipmentID of order OrderID changed by
// Cause. OrderRevision is the order's revision after an order change, and the one the shipment binds
// otherwise. SettledBy and SettledAt are empty unless it was settled.
type ConsolidationReviewView struct {
	ReviewNo      int64
	ShipmentID    string
	OrderID       string
	OrderRevision int64
	Cause         string `enum:"order_amended,order_cancelled,order_remainder_closed,shipment_cancelled,packing_recorded_again"`
	Status        string `enum:"open,settled,closed"`
	OpenedBy      kernel.ActorRef
	OpenedAt      time.Time
	Disposition   string `enum:"replanned,unaffected"`
	Reason        string
	SettledBy     *kernel.ActorRef
	SettledAt     time.Time
}

// ConsolidationView is a consolidation as the reads show it. NetVolumeCbm and PayloadKg are the capacity
// of the container_spec revision it was planned with. Members are the shipments it holds or, once
// cancelled, held; Totals is their load, and the utilisations its volume and gross weight in percent of
// the capacity, to two decimals HALF_UP — nil and empty while the load of a member is not known. RevisedBy
// and RevisedAt say who replaced the shipments or the container last, empty when nobody did.
type ConsolidationView struct {
	ConsolidationID       string
	Status                string `enum:"planned,loaded,cancelled"`
	RowVersion            int64
	CustomerID            string
	DocumentProfile       string `enum:"generic,apparel"`
	ContainerType         string `enum:"20GP,40GP,40HQ"`
	ContainerSpecRef      ConfigRef
	NetVolumeCbm          string
	PayloadKg             string
	Members               []ConsolidationMemberView
	Totals                *LoadView
	VolumeUtilisationPct  string
	PayloadUtilisationPct string
	Note                  string
	Loading               *ConsolidationLoadingView
	Reviews               []ConsolidationReviewView
	PlannedBy             kernel.ActorRef
	PlannedAt             time.Time
	RevisedBy             *kernel.ActorRef
	RevisedAt             time.Time
	Cancellation          *CancellationView
}

// ShipmentConsolidation names the standing consolidation a shipment is in; ReviewOpen says that a review
// of it is open.
type ShipmentConsolidation struct {
	ConsolidationID string
	Status          string `enum:"planned,loaded"`
	RowVersion      int64
	ReviewOpen      bool
}

// ConsolidationListQuery asks for a page of consolidations. OrderID and ShipmentID keep those that hold
// — or, once cancelled, held — a shipment of that sales order, or that shipment; ReviewOpen those with an
// open review. Search keeps those whose ID, container or seal number contains the text, whatever its
// case. After and Limit are as in a ShipmentListQuery.
type ConsolidationListQuery struct {
	Status     string
	CustomerID string
	OrderID    string
	ShipmentID string
	ReviewOpen bool
	Search     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q ConsolidationListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(ConsolidationStatuses, q.Status):
		return schema("/status")
	case q.CustomerID != "" && !kernel.ValidIdentifier(q.CustomerID):
		return schema("/customer_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.ShipmentID != "" && !kernel.ValidIdentifier(q.ShipmentID):
		return schema("/shipment_id")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ConsolidationSummary is one consolidation of a list: the stored row, with the number of its shipments
// and their orders in place of its members. ContainerNo, SealNo and LoadedAt are empty until it was
// loaded, CancelledAt unless it was cancelled. PlannedAt, when it was first planned, is the order of the
// list.
type ConsolidationSummary struct {
	ConsolidationID string
	Status          string `enum:"planned,loaded,cancelled"`
	RowVersion      int64
	CustomerID      string
	DocumentProfile string `enum:"generic,apparel"`
	ContainerType   string `enum:"20GP,40GP,40HQ"`
	ContainerNo     string
	SealNo          string
	ShipmentCount   int64
	OrderIDs        []string
	ReviewOpen      bool
	PlannedBy       kernel.ActorRef
	PlannedAt       time.Time
	LoadedAt        time.Time
	CancelledAt     time.Time
}

// ConsolidationPage is a page of a ConsolidationListQuery. Next is the After of the following page, empty
// on the last.
type ConsolidationPage struct {
	Consolidations []ConsolidationSummary
	Next           string
}

// ConsolidationLoadRef is ConsolidationLoadRef v1 (Context Map R30 FUL→STL: 已装柜的拼柜装载单及各出运的实测
// CBM、毛重、箱数与件数; guardLock false): a loaded consolidation at its row version, and of each of its
// shipments the order it binds and what was measured of it when the container was loaded, which never
// changes. ReviewOpen says that a review of the consolidation is open: what a member stands for is then in
// question. A review stays open while a member is cancelled or stale.
type ConsolidationLoadRef struct {
	ConsolidationID string
	RowVersion      int64
	ContainerType   string
	ContainerNo     string
	LoadedAt        time.Time
	ReviewOpen      bool
	Members         []ConsolidationLoadMember
}

// ConsolidationLoadMember is a shipment of a ConsolidationLoadRef.
type ConsolidationLoadMember struct {
	ShipmentID string
	Order      OrderBinding
	Load       LoadView
}

// ConsolidationCommands is FUL's command entry point for consolidations.
type ConsolidationCommands interface {
	PlanConsolidation(ctx context.Context, cmd PlanConsolidation) (Receipt, error)
	RecordConsolidationLoaded(ctx context.Context, cmd RecordConsolidationLoaded) (Receipt, error)
	CancelConsolidation(ctx context.Context, cmd CancelConsolidation) (Receipt, error)
	SettleConsolidationReview(ctx context.Context, cmd SettleConsolidationReview) (Receipt, error)
}

// ConsolidationQueries is FUL's audited read side of consolidations (ful.read). A consolidation is seen by
// whoever sees every shipment that is or was in it as shipment.get decides it, and by nobody else: it
// never names an order to a caller the order's shipment is not shown to.
type ConsolidationQueries interface {
	// GetConsolidation is audited as container_consolidation.get: NOT_FOUND for one the caller does not
	// see.
	GetConsolidation(ctx context.Context, consolidationID string) (ConsolidationView, error)
	// ListConsolidations is audited as container_consolidation.list. The page is ordered by when the
	// consolidations were first planned, most recent first, which never changes.
	ListConsolidations(ctx context.Context, q ConsolidationListQuery) (ConsolidationPage, error)
}

// ConsolidationLoadLookups answers ConsolidationLoadRef v1 for STL (R30), under the same rules as
// ShipmentLineLookups: it needs no permission beyond an active grant, and what the caller does not see is
// absent. Ask before opening your own transaction: what was measured never changes, so no guard is
// published.
type ConsolidationLoadLookups interface {
	// ResolveConsolidationLoad answers for a loaded consolidation, nil for any other.
	ResolveConsolidationLoad(ctx context.Context, consolidationID string) (*ConsolidationLoadRef, error)
}
