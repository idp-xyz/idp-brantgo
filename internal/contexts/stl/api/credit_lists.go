package api

import (
	"context"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of the workbench's pages 客户信用 and 订单损益 (owner 2026-12-21: "做缺读取接口的那几个页面"): a page of the
// customers' credit, of the limit requests, of the credit reservations, of the credit decisions and of the order
// results the caller sees, and a limit request by its ID, each audited under stl.read.
//
// An object is in a page exactly when its read by ID shows it to the caller:
//
//   - a customer's credit (customer_credit.get) to every holder of stl.read in the company, once a command made it
//     (its row version is above 0); what it says of the limit requests counts those the caller sees;
//   - a limit request, a reservation and a decision when its owner — who requested it, reserved it, or whose
//     credit.reserve opened it — is within the caller's data scope (own, team, company), as customer_credit.get
//     lists them and credit_reservation.get and credit_decision.get answer them;
//   - an order's result when TRD shows the caller the order (order_result.get): not STL's data scope but TRD's sight
//     of the order — every order the caller reads is asked of TRD before the list's query (TRD
//     OrderSightSetLookups) and the query holds the results of those orders only; no other result is read, counted
//     or named in a cursor.
//
// A page is ordered by an instant every reader of the read by ID sees, most recent first, then by ID
// (kernel.ListCursor): a customer's credit by the publication of its latest limit version (the versions are shown to
// every reader; a customer without one comes after those with one), an order result by its last review, closing or
// reopening (a result never reviewed after those reviewed), a limit request by its decision, else its request, a
// decision by its decision, else its opening, a reservation by its release, else its consumption, else its
// reservation — each within the caller's sight of the object. An approval that does not yet decide a limit request or
// a decision (the first of two above the top tier) moves its version and its approvals, not its place in the list.
// Neither a customer's credit nor an order result is ordered by its row's updated_at: a customer's root moves with
// every command on its credit, whoever owns what it changed, and a result's row is made by a charge of its order —
// instants their readers need not see (review of ui-reads-d).
//
// An entry states what the stored rows hold. A limit request, a reservation and a decision are listed as their reads
// by ID show them, with the same views: state (a reservation reserved, or a decision open or released and unused, at
// or after its expiry is expired) is judged at CheckedAt, as the read by ID judges it. A customer's entry says which
// limit version is in force at the page's CheckedAt, as customer_credit.get does, and nothing of the exposure: STL
// stores none (S5 plan D-3); customer_credit.get derives it from every live reservation and open receivable of the
// customer. An order result's entry holds its last review and the figures of its last closing as the closing
// snapshot stores them; the figures of an order whose result is not closed are derived when order_result.get is
// asked, from TRD, FUL, PUR and STL, and no entry states them.

const (
	CommandListCustomerCredits = "customer_credit.list"
	CommandListLimitRequests   = "credit_limit_request.list"
	CommandGetLimitRequest     = "credit_limit_request.get"
	CommandListReservations    = "credit_reservation.list"
	CommandListDecisions       = "credit_decision.list"
	CommandListOrderResults    = "order_result.list"
)

// The values of a customer's limit_status filter: a limit version is in force now, or none is (the credit policy's
// default limit applies, ADR-BR-016).
const (
	LimitStatusInForce = "in_force"
	LimitStatusNone    = "none"
)

// The values a closed filter of a credit or order result list may name, each the set its Validate accepts; the
// transport states them as the enums of the contract.
var (
	LimitStatuses        = []string{LimitStatusInForce, LimitStatusNone}
	LimitRequestStatuses = []string{RequestRequested, RequestPublished, RequestRejected}
	ReservationStatuses  = []string{ReservationReserved, ReservationConsumed, ReservationReleased}
	DecisionStatuses     = []string{DecisionOpen, DecisionReleased, DecisionRejected}
	OrderResultStatuses  = []string{ResultOpen, ResultReviewed, ResultSettled}
)

// CustomerCreditListQuery asks for a page of the customers' credit. PartyID narrows to one customer; LimitStatus to
// the customers with a limit version in force now (in_force) or with none (none); RequestPending to those with a
// limit request awaiting its decision among those the caller sees. Search keeps those whose customer ID contains the
// text, whatever its case. After is the Next of the previous page, empty for the first. Limit is 0
// (kernel.DefaultListPage) to kernel.MaxListPage.
type CustomerCreditListQuery struct {
	PartyID        string
	LimitStatus    string
	RequestPending bool
	Search         string
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q CustomerCreditListQuery) Validate() error {
	return checkList(q.After, q.Limit, listFilter{q.PartyID, "/party_id", kernel.ValidIdentifier},
		listFilter{q.LimitStatus, "/limit_status", oneOf(LimitStatuses)}, listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// CustomerCreditSummary is one customer's credit in a list: its root as customer_credit.get shows it — row version,
// how many limit versions were published (LimitVersions), when the latest of them was (LatestPublishedAt, absent when
// none was; the order of the list) and the version in force at the page's CheckedAt (absent when none is: the policy's
// default limit applies) — and whether a limit request the caller sees awaits its decision. It holds neither the
// versions, requests, reservations and decisions nor the exposure (derived by the read by ID, never stored), nor when
// the root was made or last changed (the read by ID shows neither: the root changes with commands on objects the
// caller may not see).
type CustomerCreditSummary struct {
	PartyID             string
	RowVersion          int64
	LimitVersions       int64
	LatestPublishedAt   time.Time
	LimitInForce        *LimitVersionView
	LimitRequestPending bool
}

// CustomerCreditPage is a page of a CustomerCreditListQuery: CheckedAt is the instant the limits in force were judged
// at. Next is the After of the following page, empty on the last.
type CustomerCreditPage struct {
	CustomerCredits []CustomerCreditSummary
	CheckedAt       time.Time
	Next            string
}

// checkCreditList checks the filters that are set, the paging, and the period from (included) – until (excluded) of
// UTC timestamps that the lists of limit requests, reservations, decisions and order results take; a period that
// holds nothing is refused at /until.
func checkCreditList(after string, limit int, from, until string, filters ...listFilter) error {
	if err := checkList(after, limit, filters...); err != nil {
		return err
	}
	_, _, err := period(from, until, "/from", "/until", instantBound)
	return err
}

// LimitRequestListQuery asks for a page of limit requests. PartyID narrows to one customer's; Status is requested,
// published or rejected. From (included) and Until (excluded) bound when it was requested (UTC timestamps). Search
// keeps those whose ID contains the text. After and Limit page as on every list.
type LimitRequestListQuery struct {
	PartyID string
	Status  string
	From    string
	Until   string
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q LimitRequestListQuery) Validate() error {
	return checkCreditList(q.After, q.Limit, q.From, q.Until, listFilter{q.PartyID, "/party_id", kernel.ValidIdentifier},
		listFilter{q.Status, "/status", oneOf(LimitRequestStatuses)}, listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q LimitRequestListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// LimitRequestDetail is a limit request by its ID (credit_limit_request.get) and an entry of a list of them: the
// request as customer_credit.get shows it among the customer's requests, with the customer it is for.
type LimitRequestDetail struct {
	PartyID string
	LimitRequestView
}

// LimitRequestPage is a page of a LimitRequestListQuery. Next is the After of the following page, empty on the last.
type LimitRequestPage struct {
	LimitRequests []LimitRequestDetail
	Next          string
}

// ReservationListQuery asks for a page of credit reservations. PartyID narrows to one customer's, OrderID to one
// order's (every revision); Status is the stored one, reserved, consumed or released (a reserved reservation past its
// expiry is reserved here and expired in its state). From (included) and Until (excluded) bound when it was reserved
// (UTC timestamps). Search keeps those whose ID contains the text. After and Limit page as on every list.
type ReservationListQuery struct {
	PartyID string
	OrderID string
	Status  string
	From    string
	Until   string
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q ReservationListQuery) Validate() error {
	return checkCreditList(q.After, q.Limit, q.From, q.Until, listFilter{q.PartyID, "/party_id", kernel.ValidIdentifier},
		listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier}, listFilter{q.Status, "/status", oneOf(ReservationStatuses)},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q ReservationListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// ReservationPage is a page of a ReservationListQuery: each entry as credit_reservation.get shows it. Next is the
// After of the following page, empty on the last.
type ReservationPage struct {
	Reservations []ReservationView
	Next         string
}

// DecisionListQuery asks for a page of credit decisions (the credit exceptions). PartyID narrows to one customer's,
// OrderID to one order's (every revision); Status is the stored one, open, released or rejected (an open or released
// decision past its expiry that no reservation used is that status here and expired in its state). From (included)
// and Until (excluded) bound when it was opened (UTC timestamps). Search keeps those whose ID contains the text.
// After and Limit page as on every list.
type DecisionListQuery struct {
	PartyID string
	OrderID string
	Status  string
	From    string
	Until   string
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q DecisionListQuery) Validate() error {
	return checkCreditList(q.After, q.Limit, q.From, q.Until, listFilter{q.PartyID, "/party_id", kernel.ValidIdentifier},
		listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier}, listFilter{q.Status, "/status", oneOf(DecisionStatuses)},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q DecisionListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// DecisionPage is a page of a DecisionListQuery: each entry as credit_decision.get shows it, with its approvals.
// Next is the After of the following page, empty on the last.
type DecisionPage struct {
	Decisions []DecisionView
	Next      string
}

// OrderResultListQuery asks for a page of order results. OrderID narrows to one order's, CustomerID to those of the
// orders whose order account names this customer, as in MarginSummaryQuery; Status is the stored one, open, reviewed or
// settled (a reopened result is open, with a last closing that is reopened). From (included) and Until (excluded) bound
// when it was last closed (UTC timestamps): a result never closed has no such instant and is not in a page with a period.
// Search keeps those whose order ID contains the text. Figures asks for the live figures of each result of the page
// (LiveFigures), and then for at most MaxFiguresPage of them. After and Limit page as on every list.
type OrderResultListQuery struct {
	OrderID    string
	CustomerID string
	Status     string
	From       string
	Until      string
	Search     string
	Figures    bool
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q OrderResultListQuery) Validate() error {
	if q.Figures && q.Limit > MaxFiguresPage {
		return kernel.Reject(kernel.CodeSchemaInvalid, "/limit", "At most "+strconv.Itoa(MaxFiguresPage)+" with figures")
	}
	return checkCreditList(q.After, q.Limit, q.From, q.Until, listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier},
		listFilter{q.CustomerID, "/customer_id", kernel.ValidIdentifier}, listFilter{q.Status, "/status", oneOf(OrderResultStatuses)},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q OrderResultListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// ClosingSummary is an order result's last closing as its snapshot stores it and order_result.get shows it among the
// snapshots: its number, the order revision it closed, the confirmed figures in the result currency (Currency,
// MinorUnits: the order's analysis currency) — net sales, credits, purchase cost (the cost of the goods sold),
// direct charges, result and margin in percent ("" when nothing was sold) — whether it closed a cancelled order's
// result, the reason, who closed it and when, and whether a reopening followed.
type ClosingSummary struct {
	Seq                int
	OrderRevision      int64
	Currency           string
	MinorUnits         int
	NetSalesMinor      string
	CreditsMinor       string
	PurchaseCostMinor  string
	DirectChargesMinor string
	ResultMinor        string
	Margin             string
	Cancelled          bool
	Reason             string
	ClosedBy           kernel.ActorRef
	ClosedAt           time.Time
	Reopened           bool
}

// OrderResultSummary is one order result of a list: its row as order_result.get shows it — status (open, reviewed,
// settled) and version — its last review and its last closing as stored (absent when there is none), and UpdatedAt:
// when it was last reviewed, closed or reopened (the instant its reviews, snapshots or reopenings show; the order of
// the list), absent for a result never reviewed (version 0, made by a charge of its order). CustomerID is the customer
// the order's account names, absent for an order without an account. The live close conditions are derived by
// order_result.get, and so are the live figures: Figures states them when the query asks, or FiguresRefused the code
// order_result.get refuses with now.
type OrderResultSummary struct {
	OrderID     string
	CustomerID  string
	Status      string `enum:"open,reviewed,settled"`
	Version     int64
	LastReview  *ReviewView
	LastClosing *ClosingSummary
	UpdatedAt   time.Time
	Figures     *LiveFigures
	// FiguresRefused is set in place of Figures.
	FiguresRefused string
}

// OrderResultPage is a page of an OrderResultListQuery. Next is the After of the following page, empty on the last.
type OrderResultPage struct {
	OrderResults []OrderResultSummary
	Next         string
}

// CreditListQueries are STL's audited reads of the page 客户信用 (stl.read). A query that fails validation is
// SCHEMA_INVALID at the member it names, and audited.
type CreditListQueries interface {
	// ListCustomerCredits is audited as customer_credit.list.
	ListCustomerCredits(ctx context.Context, q CustomerCreditListQuery) (CustomerCreditPage, error)
	// ListLimitRequests is audited as credit_limit_request.list.
	ListLimitRequests(ctx context.Context, q LimitRequestListQuery) (LimitRequestPage, error)
	// GetLimitRequest returns a limit request the caller sees, audited as credit_limit_request.get: NOT_FOUND when it
	// does not exist or its owner is outside the caller's data scope.
	GetLimitRequest(ctx context.Context, requestID string) (LimitRequestDetail, error)
	// ListReservations is audited as credit_reservation.list.
	ListReservations(ctx context.Context, q ReservationListQuery) (ReservationPage, error)
	// ListDecisions is audited as credit_decision.list.
	ListDecisions(ctx context.Context, q DecisionListQuery) (DecisionPage, error)
}

// ResultListQueries are STL's audited reads of the page 订单损益 (stl.read).
type ResultListQueries interface {
	// ListOrderResults is audited as order_result.list. A query that fails validation is SCHEMA_INVALID at the member
	// it names, and audited.
	ListOrderResults(ctx context.Context, q OrderResultListQuery) (OrderResultPage, error)
}
