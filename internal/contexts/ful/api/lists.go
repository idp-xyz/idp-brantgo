package api

import (
	"context"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list of shipments (the workbench's page 出运): a page of the shipments the caller sees,
// audited as shipment.list under ful.read. A shipment is seen as shipment.get decides it — its
// owner within the caller's data scope, and nothing else — and the data scope is applied in the
// query. The page is ordered by the shipment's preparation, most recent first (kernel.ListCursor on
// (prepared at, ID)): the shipment row stores no time of its last change, and its preparation never
// changes, so a shipment that is packed, confirmed or cancelled keeps its place. An entry states
// what the stored row holds and computes nothing.

// CommandListShipments is the audited name of the page of shipments.
const CommandListShipments = "shipment.list"

// shipmentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits
// and hyphens, not starting with a hyphen.
var shipmentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// ShipmentStatuses and ShipmentRoutes are the values a ShipmentListQuery may name.
var (
	ShipmentStatuses = []string{StatusPrepared, StatusConfirmed, StatusCancelled}
	ShipmentRoutes   = []string{RouteSupplierDirect, RouteStock}
)

// How far a shipment of a list is packed: PackingActual once an actual packing is recorded.
const (
	PackingNone    = "none"
	PackingPlanned = "planned"
)

// ShipmentListQuery asks for a page of shipments. Status is prepared, confirmed or cancelled, Route
// supplier_direct or stock. OrderID keeps the shipments of one sales order, CustomerID one
// customer's; CommitmentID, DeliveryID and QualityReleaseID those with a line that draws on that
// purchase commitment, supplier delivery or quality release; Number the one that has this formal
// number. Search keeps those whose ID or number contains the text, whatever its case. From and
// Until bound the preparation, From included and Until not (UTC timestamps). AwaitingRelease keeps
// those that wait to leave: prepared, and their shipment release not granted (never evaluated, or
// blocked). After is the Next of the previous page, empty for the first. Limit is 0
// (kernel.DefaultListPage) to kernel.MaxListPage.
type ShipmentListQuery struct {
	Status           string
	Route            string
	OrderID          string
	CustomerID       string
	CommitmentID     string
	DeliveryID       string
	QualityReleaseID string
	Number           string
	Search           string
	From             string
	Until            string
	AwaitingRelease  bool
	After            string
	Limit            int
}

// Validate checks the closed contract.
func (q ShipmentListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(ShipmentStatuses, q.Status):
		return schema("/status")
	case q.Route != "" && !slices.Contains(ShipmentRoutes, q.Route):
		return schema("/route")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.CustomerID != "" && !kernel.ValidIdentifier(q.CustomerID):
		return schema("/customer_id")
	case q.CommitmentID != "" && !kernel.ValidIdentifier(q.CommitmentID):
		return schema("/commitment_id")
	case q.DeliveryID != "" && !kernel.ValidIdentifier(q.DeliveryID):
		return schema("/delivery_id")
	case q.QualityReleaseID != "" && !kernel.ValidIdentifier(q.QualityReleaseID):
		return schema("/quality_release_id")
	case q.Number != "" && !shipmentNumber.MatchString(q.Number):
		return schema("/number")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, _, field := listPeriod(q.From, q.Until); field != "" {
		return schema("/" + field)
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q ShipmentListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// listPeriod checks the bounds of a period, From included and Until not, and returns them as
// instants, nil when not set. field is the offending member when the period is not valid: a bound
// that is no timestamp, or an empty period (until).
func listPeriod(from, until string) (f, u *time.Time, field string) {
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

// ShipmentSummary is one shipment of a list: the stored row as shipment.get shows it, without its
// lines, parties, packages and the guards of its confirmation. Number is its formal number, empty
// for a shipment prepared before shipments were numbered. OrderRevision is the order revision it
// binds. Packing says how far it is packed. ShipmentRelease and DocumentsRelease are the status of
// its commercial release for each scope, empty for one that was never evaluated. ConfirmedAt and
// CancelledAt are empty unless it was confirmed or cancelled. PreparedAt is the order of the list.
type ShipmentSummary struct {
	ShipmentID       string
	Number           string
	DocumentProfile  string `enum:"generic,apparel"`
	Status           string `enum:"prepared,confirmed,cancelled"`
	RowVersion       int64
	Route            string `enum:"supplier_direct,stock"`
	OrderID          string
	OrderRevision    int64
	CustomerID       string
	LineCount        int64
	Packing          string `enum:"none,planned,actual"`
	ShipmentRelease  string `enum:"blocked,granted,consumed"`
	DocumentsRelease string `enum:"blocked,granted,consumed"`
	OwnerActorID     string
	PreparedBy       kernel.ActorRef
	PreparedAt       time.Time
	ConfirmedAt      time.Time
	CancelledAt      time.Time
}

// ShipmentPage is a page of a ShipmentListQuery. Next is the After of the following page, empty on
// the last.
type ShipmentPage struct {
	Shipments []ShipmentSummary
	Next      string
}

// CommandListDocumentSets is the audited name of the page of shipment document sets (the page 出运单证,
// owner 2026-12-22). A set is seen by whoever sees its shipment, and by the owner of the set: the rule
// of shipment_document_set.get, shipment_document.get and insurance.get, applied in the query. The page
// is ordered by the set's creation, most recent first, which never changes.
const CommandListDocumentSets = "shipment_document_set.list"

// DocumentSetStatuses are the values a DocumentSetListQuery may name: draft while some document of the
// set has a draft version, issued when none has.
var DocumentSetStatuses = []string{DocumentDraft, DocumentIssued}

// DocumentSetListQuery asks for a page of document sets. ShipmentID keeps the set of one shipment (it
// has one at most), OrderID the sets of one sales order, CustomerID one customer's. Number keeps the
// sets with a document version of exactly this number, whatever its kind and state. Search keeps those
// whose ID, shipment, shipment number or a document's number contains the text, whatever its case. From
// and Until bound the creation, From included and Until not (UTC timestamps). AwaitingHandover keeps the
// sets whose document of title waits to be handed over: the bill of lading is issued, the shipment is not
// cancelled and no document_release.record consumed its documents release. After and Limit are as in a
// ShipmentListQuery.
type DocumentSetListQuery struct {
	Status           string
	ShipmentID       string
	OrderID          string
	CustomerID       string
	Number           string
	Search           string
	From             string
	Until            string
	AwaitingHandover bool
	After            string
	Limit            int
}

// Validate checks the closed contract.
func (q DocumentSetListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(DocumentSetStatuses, q.Status):
		return schema("/status")
	case q.ShipmentID != "" && !kernel.ValidIdentifier(q.ShipmentID):
		return schema("/shipment_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.CustomerID != "" && !kernel.ValidIdentifier(q.CustomerID):
		return schema("/customer_id")
	case q.Number != "" && !documentNumber(q.Number):
		return schema("/number")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, _, field := listPeriod(q.From, q.Until); field != "" {
		return schema("/" + field)
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q DocumentSetListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// DocumentSummary is a draft or issued version of a set's document in a list: a kind has at most one
// of each, and superseded versions are left to the read by ID. IssuedAt is empty for a draft.
type DocumentSummary struct {
	DocumentKind string `enum:"commercial_invoice,packing_list,bill_of_lading,certificate_of_origin,insurance_policy"`
	Version      int64
	Status       string `enum:"draft,issued"`
	Number       string
	PreparedAt   time.Time
	IssuedAt     time.Time
}

// DocumentSetSummary is one document set of a list, with its shipment's number, status and customer.
// Status is one of DocumentSetStatuses, IssueCount how many times documents of the set were issued.
// DocumentsRelease is the status of its shipment's documents release, empty when it was never evaluated.
// Documents are in kind order, a kind's issued version before its draft. An entry does not state the
// reconciliation: the read by ID judges it. CreatedAt is the order of the list.
type DocumentSetSummary struct {
	DocumentSetID    string
	Status           string `enum:"draft,issued"`
	RowVersion       int64
	ShipmentID       string
	ShipmentNumber   string
	ShipmentStatus   string `enum:"prepared,confirmed,cancelled"`
	OrderID          string
	OrderRevision    int64
	CustomerID       string
	Documents        []DocumentSummary
	DocumentsRelease string `enum:"blocked,granted,consumed"`
	IssueCount       int64
	OwnerActorID     string
	CreatedBy        kernel.ActorRef
	CreatedAt        time.Time
}

// DocumentSetPage is a page of a DocumentSetListQuery. Next is the After of the following page, empty
// on the last.
type DocumentSetPage struct {
	DocumentSets []DocumentSetSummary
	Next         string
}

// The page of commercial releases (the page 待我审批, owner 2026-12-22), audited as
// commercial_release.list, like the releases of one shipment. A release is seen by whoever sees its
// shipment, as commercial_release.get decides it, in the query. The page is ordered by the release's
// first evaluation, most recent first, which never changes.

// ReleaseStatuses and ReleaseScopes are the values a ReleaseListQuery may name.
var (
	ReleaseStatuses = []string{ReleaseBlocked, ReleaseGranted, ReleaseConsumed}
	ReleaseScopes   = []string{ScopeShipment, ScopeDocuments}
)

// ReleaseListQuery asks for a page of commercial releases. ShipmentID and OrderID keep those of one
// shipment or sales order. PaymentBlocked keeps the blocked releases whose latest evaluation found the
// payment condition the first unmet guard: those commercial_release.grant_exception may be about. After
// and Limit are as in a ShipmentListQuery.
type ReleaseListQuery struct {
	Status         string
	Scope          string
	ShipmentID     string
	OrderID        string
	PaymentBlocked bool
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q ReleaseListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(ReleaseStatuses, q.Status):
		return schema("/status")
	case q.Scope != "" && !slices.Contains(ReleaseScopes, q.Scope):
		return schema("/scope")
	case q.ShipmentID != "" && !kernel.ValidIdentifier(q.ShipmentID):
		return schema("/shipment_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ReleaseSummary is one commercial release of a list, with its shipment's number, status and customer
// and what its latest evaluation (EvaluatedBy, EvaluatedAt) found. Guard, Code and Reason are the first
// unmet guard of that evaluation, empty when it granted the release; Gates is as in an EvaluationView.
// PaymentBlocked is as in a ReleaseListQuery; Payment is then what STL answered at that evaluation,
// which the exception judges anew. CallerInvolved says the caller recorded an evaluation of the
// release, so commercial_release.grant_exception refuses the caller (INDEPENDENT_REVIEW_REQUIRED).
// OpenedAt is the order of the list.
type ReleaseSummary struct {
	ReleaseID      string
	ShipmentID     string
	ShipmentNumber string
	ShipmentStatus string `enum:"prepared,confirmed,cancelled"`
	Scope          string `enum:"shipment,documents"`
	Status         string `enum:"blocked,granted,consumed"`
	RowVersion     int64
	OrderID        string
	OrderRevision  int64
	CustomerID     string
	Guard          string
	Code           string
	Reason         string
	Gates          []ReleaseGate
	PaymentBlocked bool
	Payment        *ReleaseShortfall
	EvaluatedBy    kernel.ActorRef
	EvaluatedAt    time.Time
	CallerInvolved bool
	OwnerActorID   string
	OpenedAt       time.Time
}

// ReleaseShortfall is what an evaluation found of the payment condition: STL's reason, the first unpaid
// stage and what it misses in minor units of the currency.
type ReleaseShortfall struct {
	Reason         string `enum:"no_account,revision_mismatch,stage_unpaid,letter_of_credit_missing,letter_of_credit_not_accepted,letter_of_credit_late,letter_of_credit_insufficient,presentation_missing,presentation_late,presentation_refused,discrepancy_open"`
	StageID        string
	Currency       string
	ShortfallMinor string
}

// ReleasePage is a page of a ReleaseListQuery. Next is the After of the following page, empty on the
// last.
type ReleasePage struct {
	Releases []ReleaseSummary
	Next     string
}

// The page of shipment reviews (the workbench's queue 出运复核, owner 2026-12-22), audited as
// shipment_review.list, like the reviews of one order. A review is seen as shipment_review.get decides
// it, by whoever TRD shows its order to, and nothing is said of a review of another order. The page is
// ordered by the review's opening, most recent first, which never changes.

// ShipmentReviewStatuses and ShipmentReviewCauses are the values a ShipmentReviewListQuery may name. A
// review waits for shipment_review.settle while it is open.
var (
	ShipmentReviewStatuses = []string{ReviewOpen, ReviewSettled, ReviewSuperseded}
	ShipmentReviewCauses   = reviewCauses
)

// ShipmentReviewListQuery asks for a page of shipment reviews. OrderID keeps those of one sales order.
// After and Limit are as in a ShipmentListQuery.
type ShipmentReviewListQuery struct {
	Status  string
	Cause   string
	OrderID string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q ShipmentReviewListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(ShipmentReviewStatuses, q.Status):
		return schema("/status")
	case q.Cause != "" && !slices.Contains(ShipmentReviewCauses, q.Cause):
		return schema("/cause")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ShipmentReviewSummary is one review of a list: the stored row as shipment_review.get shows it, with the
// number of its items in place of the items. SettledBy and SettledAt are empty unless it was settled,
// SupersededBy and SupersededAt unless a later order change replaced it.
type ShipmentReviewSummary struct {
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

// ShipmentReviewPage is a page of a ShipmentReviewListQuery. Next is the After of the following page,
// empty on the last.
type ShipmentReviewPage struct {
	ShipmentReviews []ShipmentReviewSummary
	Next            string
}

// ListQueries are FUL's audited list reads (ful.read).
type ListQueries interface {
	// ListReviews is audited as shipment_review.list.
	ListReviews(ctx context.Context, q ShipmentReviewListQuery) (ShipmentReviewPage, error)
	// ListReleases is audited as commercial_release.list.
	ListReleases(ctx context.Context, q ReleaseListQuery) (ReleasePage, error)
	// ListDocumentSets is audited as shipment_document_set.list.
	ListDocumentSets(ctx context.Context, q DocumentSetListQuery) (DocumentSetPage, error)
	// ListShipments is audited as shipment.list.
	ListShipments(ctx context.Context, q ShipmentListQuery) (ShipmentPage, error)
}
