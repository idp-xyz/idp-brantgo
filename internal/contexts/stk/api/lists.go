package api

import (
	"context"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The HTTP reads of stock movements (S7-12 follow-up, ADR-BR-NUM-007): a goods receipt, goods issue
// or stock adjustment is a movement with its formal number, and the workbench reads it by ID
// (stock.movement.get) and finds it in a page (stock.movement.list, the rule of the movements of a
// balance), both under stk.read.
//
// A movement is seen by a caller who sees its owner — whoever recorded it, within the caller's data
// scope (own, team, company), as every other document is (the owner's decision of 2026-12-10). Seeing
// a balance does not show its movements: the read by ID, the page and the movements of a balance
// (ListMovements) all decide by the movement's owner, as the reconciliation of the command that
// recorded it does; the page applies the data scope in the query. A movement never changes, so the
// page is ordered by its time (At: the time the command stated, or when it was recorded), most recent
// first. An entry states what the stored row holds and computes nothing.

// Kinds of a movement. AdjustIn, AdjustOut and the Handover kinds are declared with the commands.
const (
	MovementReceive       = "receive"
	MovementIssue         = "issue"
	MovementShipmentIssue = "shipment_issue"
)

// MovementKinds are the kinds a movement has (stock_movement.kind).
var MovementKinds = []string{MovementReceive, MovementIssue, AdjustIn, AdjustOut, HandoverTransfer, HandoverConsume, HandoverReturn,
	HandoverScrap, MovementShipmentIssue}

// MovementDocuments are the POL document types of the movements that are documents with a formal
// number (S7-12), and the kinds of each: a goods receipt, a goods issue, a stock adjustment either way.
var MovementDocuments = map[string][]string{
	"stock_receipt":    {MovementReceive},
	"stock_issue":      {MovementIssue},
	"stock_adjustment": {AdjustIn, AdjustOut},
}

// CustodyKinds are the kinds of custody a balance is in (stock_balance.custody_kind).
var CustodyKinds = []string{CustodyOwnWarehouse, CustodyExternalFactoryMaterial, CustodyExternalFactoryWIP, CustodyInTransit}

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits
// and hyphens, not starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// MovementListQuery asks for a page of stock movements. Kind narrows to one kind, DocumentType to the
// kinds of one document type (stock_receipt, stock_issue, stock_adjustment), Number to the movement
// that has this formal number. SkuID, LocationID, BatchID and CustodyKind narrow to the balances they
// name, each on its own or together. SourceKind and SourceID narrow to the movements that cite a
// source: a shipment (ful_shipment_line and the shipment ID), a purchase commitment, a supplier
// delivery, the outbound movement of a handover (mfg_handover). From and Until bound the movement's
// time, From included and Until not (UTC timestamps). Search keeps those whose ID or number contains
// the text, whatever its case. After is the Next of the previous page, empty for the first. Limit is
// 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type MovementListQuery struct {
	Kind         string
	DocumentType string
	Number       string
	SkuID        string
	LocationID   string
	BatchID      string
	CustodyKind  string
	SourceKind   string
	SourceID     string
	From         string
	Until        string
	Search       string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q MovementListQuery) Validate() error {
	_, documented := MovementDocuments[q.DocumentType]
	switch {
	case q.Kind != "" && !slices.Contains(MovementKinds, q.Kind):
		return schema("/kind")
	case q.DocumentType != "" && !documented:
		return schema("/document_type")
	case q.Number != "" && !documentNumber.MatchString(q.Number):
		return schema("/number")
	case q.SkuID != "" && !kernel.ValidIdentifier(q.SkuID):
		return schema("/sku_id")
	case q.LocationID != "" && !kernel.ValidIdentifier(q.LocationID):
		return schema("/location_id")
	case q.BatchID != "" && !kernel.ValidIdentifier(q.BatchID):
		return schema("/batch_id")
	case q.CustodyKind != "" && !slices.Contains(CustodyKinds, q.CustodyKind):
		return schema("/custody_kind")
	case q.SourceKind != "" && !kernel.ValidIdentifier(q.SourceKind):
		return schema("/source_kind")
	case q.SourceID != "" && !kernel.ValidIdentifier(q.SourceID):
		return schema("/source_id")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	from, err := bound(q.From, "/from")
	if err != nil {
		return err
	}
	until, err := bound(q.Until, "/until")
	if err != nil {
		return err
	}
	if from != nil && until != nil && !from.Before(*until) {
		return schema("/until") // the period is empty
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set: any instant a timestamp names bounds
// the period, the zero instant 0001-01-01T00:00:00Z included. Validate has accepted them.
func (q MovementListQuery) Period() (from, until *time.Time) {
	from, _ = bound(q.From, "")
	until, _ = bound(q.Until, "")
	return from, until
}

func bound(s, path string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := kernel.ParseTimestamp(s)
	if err != nil {
		return nil, schema(path)
	}
	at := kernel.Instant(t)
	return &at, nil
}

// MovementSummary is one stock movement of a list: the stored row as stock.movement.get shows it,
// without its cost. Number is the formal number of a goods receipt, goods issue or stock adjustment
// (empty for a movement recorded before stock documents were numbered, and always for a shipment
// issue or a handover: MovementView). RecordedBy is the actor of the command that recorded it,
// OwnerActorID its owner; At is the movement's time, the order of the list.
type MovementSummary struct {
	MovementID   string
	Number       string
	Kind         string `enum:"receive,issue,adjust_in,adjust_out,handover_transfer,handover_consume,handover_return,handover_scrap,shipment_issue"`
	SkuID        string
	LocationID   string
	BatchID      string
	CustodyKind  string `enum:"own_warehouse,external_factory_material,external_factory_wip,in_transit"`
	Quantity     string
	UnitID       string
	UnitRevision int64
	SourceKind   string
	SourceID     string
	SourceLineID string
	Reason       string
	RecordedBy   kernel.ActorRef
	OwnerActorID string
	At           time.Time
}

// MovementPage is a page of a MovementListQuery. Next is the After of the following page, empty on
// the last.
type MovementPage struct {
	Movements []MovementSummary
	Next      string
}

// MovementDetail is one stock movement as stock.movement.get shows it: the members of
// MovementSummary and its cost as STK stored it. CostLayer is the FIFO cost layer an inbound movement
// opened (a receipt, an adjustment in, the arrival of a handover transfer or return) — the movement's
// own layer — with what of it remains now (the remaining quantity falls as later issues take from it;
// who took it is not stated). Allocations are what an outbound movement took, oldest layer first,
// each amount rounded once HALF_UP when it was posted, and TotalCostMinor their sum, as CostLayerRef
// v1 states it for a shipment line: the outbound movement's own facts. Of the layer an allocation took
// from, the allocation names only the layer and, when the caller sees it, the inbound movement that
// opened it; nothing else of that layer (its unit cost, what remains, when it was received). A
// movement has the one or the other; neither is set for none.
type MovementDetail struct {
	MovementID     string
	Number         string
	Kind           string `enum:"receive,issue,adjust_in,adjust_out,handover_transfer,handover_consume,handover_return,handover_scrap,shipment_issue"`
	SkuID          string
	LocationID     string
	BatchID        string
	CustodyKind    string `enum:"own_warehouse,external_factory_material,external_factory_wip,in_transit"`
	Quantity       string
	UnitID         string
	UnitRevision   int64
	SourceKind     string
	SourceID       string
	SourceLineID   string
	Reason         string
	RecordedBy     kernel.ActorRef
	OwnerActorID   string
	At             time.Time
	CostLayer      *MovementCostLayer
	Allocations    []MovementAllocation
	TotalCostMinor *int64
}

// MovementAllocation is the part of one cost layer an outbound movement took: Quantity of layer
// LayerID for AmountMinor in Currency, which has MinorUnits. LayerMovementID is the inbound movement
// that opened the layer, a reference stated only when the caller sees that movement (its owner within
// the caller's data scope); empty otherwise.
type MovementAllocation struct {
	LayerID         string
	LayerMovementID string
	Quantity        string
	AmountMinor     int64
	Currency        string
	MinorUnits      int
}

// MovementCostLayer is the cost layer an inbound movement opened: UnitCostMinor per
// PriceBasisQuantity in Currency, the quantity it opened with and what remains of it now.
type MovementCostLayer struct {
	LayerID            string
	Currency           string
	MinorUnits         int
	UnitCostMinor      int64
	PriceBasisQuantity string
	OriginalQuantity   string
	RemainingQuantity  string
	ReceivedAt         time.Time
}

// MovementQueries are STK's audited reads of movements over HTTP (stk.read).
type MovementQueries interface {
	// GetMovement is audited as stock.movement.get.
	GetMovement(ctx context.Context, movementID string) (MovementDetail, error)
	// ListMovementPage is audited as stock.movement.list, like ListMovements: both list the
	// movements the caller sees.
	ListMovementPage(ctx context.Context, q MovementListQuery) (MovementPage, error)
}

// The lists of stock balances and of reservations (S7-06; owner 2026-12-22): a page of those the caller sees — their
// owner within the caller's data scope, as stock.balance.get and reservation.get decide it — most recently changed
// first (kernel.ListCursor), audited under stk.read. A balance has no ID of its own, only its key.
const (
	CommandListBalances     = "stock.balance.list"
	CommandListReservations = "reservation.list"
)

// ReservationStatuses are the statuses of a reservation.
var ReservationStatuses = []string{StatusActive, StatusConsumed, StatusReleased}

// BalanceListQuery asks for a page of stock balances. SkuID, LocationID, BatchID and CustodyKind keep the balances whose
// key names them; Available keeps those with something available, on hand less reserved; Search those whose SKU, location
// or batch ID contains the text. After is the Next of the previous page, empty for the first. Limit is 0
// (kernel.DefaultListPage) to kernel.MaxListPage.
type BalanceListQuery struct {
	SkuID       string
	LocationID  string
	BatchID     string
	CustodyKind string
	Available   bool
	Search      string
	After       string
	Limit       int
}

// Validate checks the closed contract.
func (q BalanceListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.SkuID, "/sku_id", kernel.ValidIdentifier),
		kernel.Filter(q.LocationID, "/location_id", kernel.ValidIdentifier), kernel.Filter(q.BatchID, "/batch_id", kernel.ValidIdentifier),
		kernel.Filter(q.CustodyKind, "/custody_kind", kernel.OneOf(CustodyKinds...)), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// BalanceSummary is one balance of a list, as stock.balance.get shows it. UpdatedAt is when its quantities last changed.
type BalanceSummary struct {
	BalanceView
	OwnerActorID string
	UpdatedAt    time.Time
}

// BalancePage is a page of a BalanceListQuery. Next is the After of the following page, empty on the last.
type BalancePage struct {
	Balances []BalanceSummary
	Next     string
}

// ReservationListQuery asks for a page of reservations. SkuID and OrderID keep those of a SKU and those that hold stock
// for a sales order; Search those whose ID contains the text.
type ReservationListQuery struct {
	Status  string
	SkuID   string
	OrderID string
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q ReservationListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Status, "/status", kernel.OneOf(ReservationStatuses...)),
		kernel.Filter(q.SkuID, "/sku_id", kernel.ValidIdentifier), kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// ReservationSummary is one reservation of a list, as reservation.get shows it. UpdatedAt is when it was placed or last
// taken from or released.
type ReservationSummary struct {
	ReservationView
	OwnerActorID string
	UpdatedAt    time.Time
}

// ReservationPage is a page of a ReservationListQuery. Next is the After of the following page, empty on the last.
type ReservationPage struct {
	Reservations []ReservationSummary
	Next         string
}

// ListQueries are the lists of balances and reservations.
type ListQueries interface {
	ListBalances(ctx context.Context, q BalanceListQuery) (BalancePage, error)
	ListReservations(ctx context.Context, q ReservationListQuery) (ReservationPage, error)
}
