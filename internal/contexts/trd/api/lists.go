package api

import (
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list queries (S7-06 read models): a page of the quotes or the orders the caller sees, most
// recently changed first (kernel.ListCursor), audited under trd.read like every other read. A
// quote is seen through its root's owner and an order through the quote it converts, exactly as
// quote.get and order.get decide it; the data scope is applied in the query, so a page never
// spends its limit on rows the caller does not see.
const (
	QueryQuoteList     = "quote.list"
	QueryOrderList     = "order.list"
	QueryAmendmentList = "order.amendment.list"
	QueryResponseList  = "quote.response.list"
	QueryRfqCoverage   = "quote.rfq_coverage"
)

// QuoteStatuses are the revision statuses a QuoteListQuery may name.
var QuoteStatuses = []string{"working", "frozen", "pending_approval", "active", "superseded", "withdrawn", "cancelled", "discarded"}

// OrderStatuses are the order statuses an OrderListQuery may name.
var OrderStatuses = []string{"draft", "active", "cancelled", "closed_unfulfilled", "closed"}

// QuoteListQuery asks for a page of quotes. Status is the status of the quote's latest revision;
// CustomerID and RfqID are the customer and the RFQ that revision cites. After is the Next of the
// previous page, empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
//
// AwaitingResponse narrows to the quotes whose active revision no customer response answers yet,
// whatever the status of a later revision. ActiveExpired narrows to the quotes whose active revision
// is past its validity at the page's CheckedAt, those whose entry says ActiveExpired; each page is
// judged at its own instant. AwaitingDecision narrows to the quotes whose entry has an AwaitingDecision.
// QuoteNumber narrows to the quote a revision of which was issued under this number, also when a
// later revision has another.
type QuoteListQuery struct {
	Status           string
	CustomerID       string
	RfqID            string
	QuoteNumber      string
	AwaitingResponse bool
	ActiveExpired    bool
	AwaitingDecision bool
	After            string
	Limit            int
}

// Validate checks the closed contract.
func (q QuoteListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(QuoteStatuses, q.Status):
		return schema("/status")
	case q.CustomerID != "" && !kernel.ValidIdentifier(q.CustomerID):
		return schema("/customer_id")
	case q.RfqID != "" && !kernel.ValidIdentifier(q.RfqID):
		return schema("/rfq_id")
	case q.QuoteNumber != "" && !documentNumber.MatchString(q.QuoteNumber):
		return schema("/quote_number")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// QuoteSummary is one quote of a list: what a worklist shows before the quote is opened. Status,
// CustomerID and RfqID are those of the latest revision (LastRevision); ActiveRevision is the
// revision in force, 0 when none is; OpenReviewID is the review waiting for a decision, empty when
// none is. AwaitingResponse says the active revision has no customer response yet. ActiveExpiresAt
// is the validity end of the active revision, zero when none is in force, and ActiveExpired says
// that end had come at the page's CheckedAt (CheckedAt >= ActiveExpiresAt), as quote.ready judges it
// (QUOTE_EXPIRED); neither says anything of a later revision that is not in force. AwaitingDecision is
// the review quote.review.decide can still take a decision on, nil when there is none.
//
// Currency, PayableMinor and MinorUnits are what the quote is about: the payable total of revision
// AmountRevision, the latest one with a calculation (a revision has one once it is frozen), in the
// minor units of its currency, MinorUnits of them after the decimal point. The four are absent while
// no revision has one.
//
// QuoteNumber is the formal number of revision QuoteNumberRevision: of the active revision, or of the
// one that was active last. Both are absent while none ever was.
type QuoteSummary struct {
	QuoteID             string
	QuoteNumber         string
	QuoteNumberRevision *int64
	RootVersion         int64
	LastRevision        int64
	Status              string `enum:"working,frozen,pending_approval,active,superseded,withdrawn,cancelled,discarded"`
	ActiveRevision      int64
	OpenReviewID        string
	ActiveExpiresAt     time.Time
	ActiveExpired       bool
	AwaitingResponse    bool
	CustomerID          string
	RfqID               string
	Currency            string
	PayableMinor        string
	MinorUnits          *int
	AmountRevision      *int64
	DocumentProfile     string `enum:"generic,apparel"`
	ControlState        string `enum:"unbound,bound,stopping,manual"`
	OwnerActorID        string
	UpdatedAt           time.Time
	AwaitingDecision    *QuoteDecisionDue
}

// QuoteDecisionDue is a quote review that waits for a decision: who submitted it and when, and
// whether the revision's margin needs an exception (quote.margin_exception.approve). ExceptionOnly
// says the review is approved and only that exception is missing, its approval valid and unexpired at
// the page's CheckedAt. CallerInvolved says the caller contributed to, froze or submitted the
// revision, so quote.review.decide refuses the caller's decision (INDEPENDENT_REVIEW_REQUIRED).
type QuoteDecisionDue struct {
	ReviewID                string
	RequestedBy             kernel.ActorRef
	RequestedAt             time.Time
	MarginExceptionRequired bool
	ExceptionOnly           bool
	CallerInvolved          bool
}

// QuotePage is a page of a QuoteListQuery. Next is the After of the following page, empty on the
// last. CheckedAt is the instant the validity of the active revisions was judged at.
type QuotePage struct {
	Quotes    []QuoteSummary
	Next      string
	CheckedAt time.Time
}

// OrderListQuery asks for a page of orders. QuoteID narrows the list to the orders one quote was
// converted into, CustomerID to one customer's, and OrderNumber to the order that has this number of
// its own. OldNumber narrows it to the opening orders that had this number in the old system, its case
// aside. After and Limit are QuoteListQuery's.
//
// OpenReview narrows to the orders that have a review waiting for a decision.
type OrderListQuery struct {
	Status      string
	QuoteID     string
	CustomerID  string
	OrderNumber string
	OldNumber   string
	OpenReview  bool
	After       string
	Limit       int
}

// Validate checks the closed contract.
func (q OrderListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(OrderStatuses, q.Status):
		return schema("/status")
	case q.QuoteID != "" && !kernel.ValidIdentifier(q.QuoteID):
		return schema("/quote_id")
	case q.CustomerID != "" && !kernel.ValidIdentifier(q.CustomerID):
		return schema("/customer_id")
	case q.OrderNumber != "" && !documentNumber.MatchString(q.OrderNumber):
		return schema("/order_number")
	case q.OldNumber != "" && !OldNumber(q.OldNumber):
		return schema("/old_number")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// documentNumber is the form of a document number POL issues.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// OrderSummary is one order of a list. OpenReviewID is the review waiting for a decision, empty
// when none is. OrderNumber is the order's own formal number, empty until the order has one;
// QuoteNumber is the number of the quote it converts, and Number that same value under its earlier
// name (OrderView says which is which). CustomerID is the customer of the quote revision it converts.
// AwaitingDecision is review OpenReviewID, nil when none waits.
//
// Currency, PayableMinor and MinorUnits are the payable total of revision OrderRevision in the minor
// units of the order's currency, MinorUnits of them after the decimal point. ActivatedAt is when the
// order became active, zero for one that never was.
//
// An opening order (opening.go) has Origin OriginOpening, the number of the old system (OldNumber) and
// the cutoff it was brought in at (CutoffAt), and no quote; its CustomerID is the old order's customer.
type OrderSummary struct {
	OrderID          string
	OrderNumber      string
	Origin           string `enum:"opening"`
	OldNumber        string
	CutoffAt         time.Time
	QuoteID          string
	QuoteNumber      string
	CustomerID       string
	Status           string `enum:"draft,active,cancelled,closed_unfulfilled,closed"`
	RowVersion       int64
	OrderRevision    int64
	Number           string
	Currency         string
	PayableMinor     string
	MinorUnits       *int
	OpenReviewID     string
	DocumentProfile  string `enum:"generic,apparel"`
	ActivatedAt      time.Time
	UpdatedAt        time.Time
	AwaitingDecision *OrderDecisionDue
}

// OrderDecisionDue is an order review that waits for a decision: who asked for it and when.
// CallerInvolved says the caller prepared the order or asked for the review, so order.review.decide
// refuses the caller's decision (REVIEWER_NOT_INDEPENDENT).
type OrderDecisionDue struct {
	ReviewID       string
	RequestedBy    kernel.ActorRef
	RequestedAt    time.Time
	CallerInvolved bool
}

// OrderPage is a page of an OrderListQuery. Next is the After of the following page, empty on the last.
type OrderPage struct {
	Orders []OrderSummary
	Next   string
}

// AmendmentStatuses are the statuses an AmendmentListQuery may name.
var AmendmentStatuses = []string{"draft", "pending_approval", "approved", "applied", "rejected", "withdrawn"}

// AmendmentListQuery asks for a page of order amendments, most recently created first: an
// amendment's creation never changes, so one that is submitted, decided or applied keeps its place.
// pending_approval is the status of the amendments order.amendment.decide takes. OrderID keeps those
// of one order, Number the one that has this formal number. After and Limit are QuoteListQuery's.
type AmendmentListQuery struct {
	Status  string
	OrderID string
	Number  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q AmendmentListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(AmendmentStatuses, q.Status):
		return schema("/status")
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

// AmendmentSummary is one order amendment of a list, as order.get shows it without its content,
// impact assessment and reasons. An amendment is seen by whoever sees its order. AmendmentID is
// unique within its order only. OrderRevision is the order's current revision and BaseRevision the
// one the amendment binds; Stale says an open amendment binds one the order has moved past. Number is
// empty until the amendment is applied. SubmittedBy and DecidedBy are nil before. CallerInvolved says
// the caller prepared or submitted it, so order.amendment.decide refuses the caller's decision.
type AmendmentSummary struct {
	OrderID        string
	AmendmentID    string
	OrderNumber    string
	OrderStatus    string `enum:"draft,active,cancelled,closed_unfulfilled,closed"`
	OrderRevision  int64
	Number         string
	Version        int64
	Status         string `enum:"draft,pending_approval,approved,applied,rejected,withdrawn"`
	BaseRevision   int64
	Stale          bool
	SubmittedBy    *kernel.ActorRef
	SubmittedAt    time.Time
	DecidedBy      *kernel.ActorRef
	DecidedAt      time.Time
	AppliedAt      time.Time
	CallerInvolved bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// AmendmentPage is a page of an AmendmentListQuery. Next is the After of the following page, empty on
// the last.
type AmendmentPage struct {
	Amendments []AmendmentSummary
	Next       string
}

// ResponseClassifications are the classifications a ResponseListQuery may name.
var ResponseClassifications = []string{"full_unconditional", "conditional", "partial", "reject", "ambiguous"}

// ResponseListQuery asks for a page of recorded customer responses, most recently recorded first.
// A response never changes, so its position in the list does not either. QuoteID and
// Classification narrow; Unverified narrows to the responses quote.response.verify can still
// take: full_unconditional, answering the revision that is active now, with no acceptance made
// from them, and whose revision has no valid or disputed acceptance from another reply. After and
// Limit are QuoteListQuery's.
type ResponseListQuery struct {
	QuoteID        string
	Classification string
	Unverified     bool
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q ResponseListQuery) Validate() error {
	switch {
	case q.QuoteID != "" && !kernel.ValidIdentifier(q.QuoteID):
		return schema("/quote_id")
	case q.Classification != "" && !slices.Contains(ResponseClassifications, q.Classification):
		return schema("/classification")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ResponseSummary is one customer response of a list. It identifies the response and says how it
// was classified; what the customer wrote and where it was found stay in customer_response.get,
// which re-checks the reader's access to the sources. Verified says an acceptance was made from it.
// QuoteNumber is the formal number of the revision it answers, empty when that has none.
type ResponseSummary struct {
	ResponseID       string
	QuoteID          string
	QuoteNumber      string
	BusinessRevision int64
	Classification   string `enum:"full_unconditional,conditional,partial,reject,ambiguous"`
	Verified         bool
	RecordedByID     string
	ReceivedAt       time.Time
	RecordedAt       time.Time
}

// ResponsePage is a page of a ResponseListQuery. Next is the After of the following page, empty on the last.
type ResponsePage struct {
	Responses []ResponseSummary
	Next      string
}

// MaxCoverageRfqs is the most RFQs one RfqCoverageQuery names.
const MaxCoverageRfqs = 50

// RfqCoverageQuery asks which of up to MaxCoverageRfqs RFQs already have a live quote the caller
// sees: a quote whose latest revision cites the RFQ and is working, frozen, pending approval or
// active. A worklist of RFQs to price uses it to leave out the ones already being quoted.
type RfqCoverageQuery struct {
	RfqIDs []string
}

// Validate checks the closed contract.
func (q RfqCoverageQuery) Validate() error {
	return kernel.CheckAsked(q.RfqIDs, MaxCoverageRfqs, "/rfq_id")
}

// RfqCoverage lists the asked RFQs that have a live quote the caller sees; an RFQ that has none
// is absent. Quotes is how many, LatestQuoteID the one changed last.
type RfqCoverage struct {
	Covered []CoveredRfq
}

// CoveredRfq is one RFQ with live quotes.
type CoveredRfq struct {
	RfqID         string
	Quotes        int
	LatestQuoteID string
}
