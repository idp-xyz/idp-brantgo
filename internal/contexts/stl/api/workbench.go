package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads the web workbench still lacked in STL (S7-06, second half; owner 2026-12-22): the order accounts and the
// payment plan reviews of all of them, how old the open receivables and payables are, and what the settled orders of a
// period earned. All are audited under stl.read. Every amount is an integer in minor units of its currency as decimal
// text and every sum is exact: nothing is rounded but a margin, which is a rate.
const (
	CommandListOrderAccounts = "order_account.list"
	CommandReceivableAging   = "receivable.aging"
	CommandPayableAging      = "payable.aging"
	CommandMarginSummary     = "order_result.summary"
)

// The values a filter of these reads may name. An order account has one state (it has no end).
var (
	OrderAccountStatuses      = []string{"open"}
	PaymentPlanReviewStatuses = []string{ReviewOpen, ReviewSettled, ReviewSuperseded}
)

// OrderAccountListQuery asks for a page of the order accounts the caller sees, as order_account.get decides it (whoever
// opened the account within the caller's data scope), most recently opened, moved to another order revision or reviewed
// first; what is applied to an account does not change its place. Open keeps the accounts with a stage that still has
// something open; Search those whose order ID contains the text.
type OrderAccountListQuery struct {
	PartyID string
	OrderID string
	Status  string
	Open    bool
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q OrderAccountListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.PartyID, "/party_id", kernel.ValidIdentifier),
		kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier), kernel.Filter(q.Status, "/status", kernel.OneOf(OrderAccountStatuses...)),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// OrderAccountSummary is one order account of a list: the order revision it holds, that revision's stages as
// order_account.get shows them, and their sums. A payment plan review may have left more on a stage than its due: its
// open amount, and its part of the sum, is then below zero.
type OrderAccountSummary struct {
	OrderID       string
	OrderRevision int64
	PartyID       string
	Currency      string
	MinorUnits    int
	Status        string `enum:"open"`
	Version       int64
	AmountMinor   string
	AppliedMinor  string
	OpenMinor     string
	Stages        []StageView
	OpenedAt      time.Time
	UpdatedAt     time.Time
}

// OrderAccountPage is a page of an OrderAccountListQuery. Next is the After of the following page, empty on the last.
type OrderAccountPage struct {
	OrderAccounts []OrderAccountSummary
	Next          string
}

// PaymentPlanReviewListQuery asks for a page of the payment plan reviews of the order accounts the caller sees, most
// recently opened first, audited as payment_plan_review.list like the reviews of one account.
type PaymentPlanReviewListQuery struct {
	Status  string
	OrderID string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q PaymentPlanReviewListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Status, "/status", kernel.OneOf(PaymentPlanReviewStatuses...)),
		kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier))
}

// PaymentPlanReviewSummary is one review of a list: the stored row as the read of its account's reviews shows it, with
// the number of its items in place of the items, and of its account the customer, the currency and the version
// payment_plan_review.settle expects (AccountVersion). A review is settled by its order and OrderRevision.
type PaymentPlanReviewSummary struct {
	OrderID         string
	PartyID         string
	Currency        string
	AccountVersion  int64
	OrderRevision   int64
	FromRevision    int64
	ResponsibleRole string
	Status          string `enum:"open,settled,superseded"`
	Version         int64
	ItemCount       int
	OpenedBy        kernel.ActorRef
	OpenedAt        time.Time
	SettledBy       *kernel.ActorRef
	SettledAt       time.Time
	SupersededBy    int64
	SupersededAt    time.Time
}

// PaymentPlanReviewPage is a page of a PaymentPlanReviewListQuery. Next is the After of the following page, empty on
// the last.
type PaymentPlanReviewPage struct {
	PaymentPlanReviews []PaymentPlanReviewSummary
	Next               string
}

// AgingQuery asks how old the open receivables or payables are at an instant: AsOf is a UTC timestamp, now when empty.
// CounterpartyID keeps one customer's or supplier's.
type AgingQuery struct {
	AsOf           string
	CounterpartyID string
}

// Validate checks the closed contract.
func (q AgingQuery) Validate() error {
	if q.AsOf != "" {
		if _, err := kernel.ParseTimestamp(q.AsOf); err != nil {
			return kernel.Reject(kernel.CodeSchemaInvalid, "/as_of", "UTC timestamp")
		}
	}
	return kernel.CheckList("", 0, kernel.Filter(q.CounterpartyID, "/counterparty_id", kernel.ValidIdentifier))
}

// AgingAmounts are what is open and how many calendar days of the company it is past due: due on the day of the aging
// or later (NotDue), 1 to 30 days ago, 31 to 60, 61 to 90, and more than 90. They add up to Open. Unapplied is what was
// received from the customers, or paid to the suppliers, and is applied to nothing yet; UnappliedCredit is what
// confirmed credit notes of standing statements still give the customers (receivables only). Neither is taken off what
// is open.
type AgingAmounts struct {
	OpenMinor            string `json:"open_minor"`
	NotDueMinor          string `json:"not_due_minor"`
	Days1To30Minor       string `json:"days_1_30_minor"`
	Days31To60Minor      string `json:"days_31_60_minor"`
	Days61To90Minor      string `json:"days_61_90_minor"`
	DaysOver90Minor      string `json:"days_over_90_minor"`
	UnappliedMinor       string `json:"unapplied_minor"`
	UnappliedCreditMinor string `json:"unapplied_credit_minor,omitempty"`
}

// CounterpartyAging is one customer's or supplier's part of a currency.
type CounterpartyAging struct {
	CounterpartyID string
	AgingAmounts
}

// CurrencyAging is the aging in one currency, with the counterparties that have something open or unapplied in it.
type CurrencyAging struct {
	Currency   string
	MinorUnits int
	AgingAmounts
	Counterparties []CounterpartyAging
}

// AgingView is the aging of the receivables or payables the caller sees at AsOf, by currency, as STL's records stood
// then: a statement confirmed, a receipt applied or a document reversed later counts as if it had not happened. An AsOf
// after now ages what stands now. The days are those of the calendar of TimeZone, the company profile's: AsOfDate is
// the day of AsOf, and an amount due on that day is not past due whatever the hour.
type AgingView struct {
	AsOf       time.Time
	AsOfDate   string
	TimeZone   string
	Currencies []CurrencyAging
}

// MarginSummaryQuery asks what the orders settled in a period earned: From (included) and Until (excluded) bound when
// their result was closed (UTC timestamps). CustomerID keeps the orders whose order account names this customer.
type MarginSummaryQuery struct {
	From       string
	Until      string
	CustomerID string
}

// Validate checks the closed contract.
func (q MarginSummaryQuery) Validate() error {
	if _, _, err := kernel.ListPeriod(q.From, q.Until); err != nil {
		return err
	}
	return kernel.CheckList("", 0, kernel.Filter(q.CustomerID, "/customer_id", kernel.ValidIdentifier))
}

// MarginAmounts are the confirmed figures of a number of closed orders added up, each as its closing snapshot stores it:
// net sales, credits, the purchase cost of the goods sold or written off (WriteOffCost: of it, what was written off),
// direct charges and the result, which is net sales less credits, purchase cost and direct charges. Margin is the
// result in percent of net sales less credits, HALF_UP to 2 places as one order's; empty when nothing was sold.
type MarginAmounts struct {
	Orders             int
	NetSalesMinor      string
	CreditsMinor       string
	PurchaseCostMinor  string
	WriteOffCostMinor  string
	DirectChargesMinor string
	ResultMinor        string
	Margin             string
}

// MonthMargin is the part of a currency closed in Month (YYYY-MM in the company's calendar).
type MonthMargin struct {
	Month string
	MarginAmounts
}

// CurrencyMargin is the summary in one analysis currency, by month of closing, latest first.
type CurrencyMargin struct {
	Currency   string
	MinorUnits int
	MarginAmounts
	Months []MonthMargin
}

// MarginSummary is the answer to a MarginSummaryQuery, by analysis currency. It counts every order whose result is
// settled now and was last closed in the period, once, if TRD shows the order to the caller: a result reopened since is
// not settled and not counted. The months are those of the calendar of TimeZone, the company profile's.
type MarginSummary struct {
	TimeZone   string
	Currencies []CurrencyMargin
	CheckedAt  time.Time
}

// MaxFiguresPage is the most order results of a page that states their live figures: those of each are derived from what
// TRD, FUL, PUR, POL, STK, CLM and STL say of its order when the page is asked for.
const MaxFiguresPage = 50

// LiveFigures are the figures of an order's result derived at AsOf, in the analysis currency: those order_result.get
// shows as live, without what each counts. Cancelled is a cancelled order's.
type LiveFigures struct {
	AsOf       time.Time
	Currency   string
	MinorUnits int
	Cancelled  bool
	Forecast   LiveFigure
	Executing  LiveFigure
	Confirmed  LiveFigure
}

// LiveFigure is one view of the result: revenue is net sales less credits, cost the purchase cost and the direct charges.
// Margin is the result in percent of the revenue, empty when there is none. Gaps are what the figure could not count.
type LiveFigure struct {
	NetSalesMinor      string
	CreditsMinor       string
	PurchaseCostMinor  string
	DirectChargesMinor string
	ResultMinor        string
	Margin             string
	Gaps               []string
}

// WorkbenchQueries are STL's audited reads of this file (stl.read). A query that fails validation is SCHEMA_INVALID at
// the member it names, and audited.
type WorkbenchQueries interface {
	// ListOrderAccounts is audited as order_account.list.
	ListOrderAccounts(ctx context.Context, q OrderAccountListQuery) (OrderAccountPage, error)
	// PagePaymentPlanReviews is audited as payment_plan_review.list.
	PagePaymentPlanReviews(ctx context.Context, q PaymentPlanReviewListQuery) (PaymentPlanReviewPage, error)
	// ReceivableAging is audited as receivable.aging, PayableAging as payable.aging. A company without a company profile
	// in force has no calendar to count days by: REFERENCE_INVALID.
	ReceivableAging(ctx context.Context, q AgingQuery) (AgingView, error)
	PayableAging(ctx context.Context, q AgingQuery) (AgingView, error)
	// MarginSummary is audited as order_result.summary, and needs the company profile likewise.
	MarginSummary(ctx context.Context, q MarginSummaryQuery) (MarginSummary, error)
}
