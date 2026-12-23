package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// ICO's lists. A page is ordered by the time the object's row last changed, most recent first (kernel.ListCursor on
// (updated at, ID)). After is the Next of the previous page, empty for the first; Limit is 0 (kernel.DefaultListPage) to
// kernel.MaxListPage. An entry states what the stored rows hold.

// CounterpartListQuery asks for a page of the registrations in State.
type CounterpartListQuery struct {
	State string
	After string
	Limit int
}

// Validate checks the closed contract.
func (q CounterpartListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(RegistrationStates...)))
}

// CounterpartSummary is a registration in a list. State is this company's registration, TheirState the other company's as
// its messages said (absent: it has not registered this company, as far as this company knows). Open is whether both are
// open, so that messages cross. RowVersion counts the registration's changes; a message does not move it. Sent and Received
// count the messages, Waiting those to the other company that are not delivered.
type CounterpartSummary struct {
	CounterpartCompanyID string
	State                string `enum:"open,closed"`
	RowVersion           int64
	PartyID              string
	Side                 string `enum:"sells,buys,both"`
	TheirState           string `enum:"open,closed"`
	TheirSide            string `enum:"sells,buys,both"`
	Open                 bool
	Sent                 int64
	Received             int64
	Waiting              int64
	UpdatedAt            time.Time
}

// CounterpartPage is a page of a CounterpartListQuery.
type CounterpartPage struct {
	Counterparts []CounterpartSummary
	Next         string
}

// AgreementListQuery asks for a page of the agreements in State, with CounterpartCompanyID, in which this company does
// Side. ToSign keeps those whose latest version waits for this company's signature, whether a version before it is in force
// or not. Search keeps those whose ID or number contains the text, whatever its case.
type AgreementListQuery struct {
	State                string
	CounterpartCompanyID string
	Side                 string
	ToSign               bool
	Search               string
	After                string
	Limit                int
}

// Validate checks the closed contract.
func (q AgreementListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(AgreementStates...)),
		kernel.Filter(q.CounterpartCompanyID, "/counterpart_company_id", kernel.ValidIdentifier),
		kernel.Filter(q.Side, "/side", kernel.OneOf(SideSells, SideBuys)), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// AgreementSummary is an agreement in a list with the number, currency, price rule and time of its latest version.
// WaitingVersion is that version while it waits for a signature (0: it does not), ToSign whether for this company's: State
// alone says of a signed agreement nothing about its next version. EndsAt is the end a company gave notice of.
type AgreementSummary struct {
	AgreementID          string
	Number               string
	State                string `enum:"proposed,signed,declined,ended"`
	RowVersion           int64
	CounterpartCompanyID string
	Side                 string `enum:"sells,buys"`
	Version              int64
	Currency             string
	PriceRule            string `enum:"resale_minus,cost_plus,stated"`
	ValidFrom            time.Time
	ValidUntil           time.Time
	EndsAt               time.Time
	WaitingVersion       int64
	ToSign               bool
	UpdatedAt            time.Time
}

// AgreementPage is a page of an AgreementListQuery.
type AgreementPage struct {
	Agreements []AgreementSummary
	Next       string
}

// InternalOrderListQuery asks for a page of the internal orders in State with CounterpartCompanyID, in which this company
// does Side, under AgreementID. OrderID keeps those of this company's own export order: the buyer's external order, or the
// order the seller bound. Three keep what somebody has to do something about: ToAnswer those that wait for this company's
// answer — of the seller a version nobody answered, of the buyer the seller's request to cancel; ToBind the accepted ones
// of which this company has bound no document of its own while neither a version nor a request to cancel waits; Deviating
// those with a binding that deviates, in either company. Search keeps those whose ID contains the text, whatever its case.
type InternalOrderListQuery struct {
	State                string
	CounterpartCompanyID string
	Side                 string
	AgreementID          string
	OrderID              string
	ToAnswer             bool
	ToBind               bool
	Deviating            bool
	Search               string
	After                string
	Limit                int
}

// Validate checks the closed contract.
func (q InternalOrderListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(OrderStates...)),
		kernel.Filter(q.CounterpartCompanyID, "/counterpart_company_id", kernel.ValidIdentifier),
		kernel.Filter(q.Side, "/side", kernel.OneOf(SideSells, SideBuys)), kernel.Filter(q.AgreementID, "/agreement_id", kernel.ValidIdentifier),
		kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// InternalOrderSummary is an internal order in a list; see InternalOrderView. OrderID is this company's own export order,
// empty for the seller until it bound one. TotalMinor is of the version in force, or of the latest while none is.
// CancelRequested is whether the seller asked to cancel it and the buyer has not done anything about it yet.
type InternalOrderSummary struct {
	InternalOrderID      string
	State                string `enum:"placed,accepted,declined,cancelled"`
	RowVersion           int64
	CounterpartCompanyID string
	Side                 string `enum:"sells,buys"`
	AgreementID          string
	OrderID              string
	Currency             string
	MinorUnits           int
	TotalMinor           string
	CurrentVersion       int64
	WaitingVersion       int64
	CancelRequested      bool
	SellerBound          bool
	BuyerBound           bool
	Deviating            bool
	SettlementState      string `enum:"awaiting,matched,differing"`
	UpdatedAt            time.Time
}

// InternalOrderPage is a page of an InternalOrderListQuery.
type InternalOrderPage struct {
	InternalOrders []InternalOrderSummary
	Next           string
}

// SettlementListQuery asks for a page of the settlements in State with CounterpartCompanyID. An internal order has one while
// it is accepted, a cancelled one no longer; it is awaiting until both companies stated their figures. Unaccepted keeps the
// differing ones whose differences the two companies did not both accept, or accepted until a time that has passed.
type SettlementListQuery struct {
	State                string
	CounterpartCompanyID string
	Unaccepted           bool
	After                string
	Limit                int
}

// Validate checks the closed contract.
func (q SettlementListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(SettlementStates...)),
		kernel.Filter(q.CounterpartCompanyID, "/counterpart_company_id", kernel.ValidIdentifier))
}

// SettlementSummary is a settlement in a list. InternalSaleMinor and InternalPurchaseMinor are what each company stated,
// less credits; absent for one that did not. Differences counts them; AcceptedUntil is until when both companies accepted
// all of them.
type SettlementSummary struct {
	InternalOrderID       string
	State                 string `enum:"awaiting,matched,differing"`
	RowVersion            int64
	CounterpartCompanyID  string
	Side                  string `enum:"sells,buys"`
	Currency              string
	MinorUnits            int
	InternalSaleMinor     string
	InternalPurchaseMinor string
	Differences           int
	AcceptedUntil         time.Time
	UpdatedAt             time.Time
}

// SettlementPage is a page of a SettlementListQuery.
type SettlementPage struct {
	Settlements []SettlementSummary
	Next        string
}

// MessageListQuery asks for a page of the messages of the channel to and from CounterpartCompanyID, in State and
// Direction, of Kind, about ObjectID.
type MessageListQuery struct {
	State                string
	Kind                 string
	Direction            string
	CounterpartCompanyID string
	ObjectID             string
	After                string
	Limit                int
}

// Validate checks the closed contract.
func (q MessageListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(MessageStates...)), kernel.Filter(q.Kind, "/kind", kernel.OneOf(MessageKinds...)),
		kernel.Filter(q.Direction, "/direction", kernel.OneOf(MessageDirections...)),
		kernel.Filter(q.CounterpartCompanyID, "/counterpart_company_id", kernel.ValidIdentifier), kernel.Filter(q.ObjectID, "/object_id", kernel.ValidIdentifier))
}

// MessagePage is a page of a MessageListQuery.
type MessagePage struct {
	Messages []MessageView
	Next     string
}

// GroupMarginListQuery asks for a page of the group's margin by accepted internal order (ico.group_margin): of those
// first accepted from From (included) until Until (excluded; UTC timestamps, each may be absent), with
// CounterpartCompanyID.
type GroupMarginListQuery struct {
	CounterpartCompanyID string
	From                 string
	Until                string
	After                string
	Limit                int
}

// Validate checks the closed contract.
func (q GroupMarginListQuery) Validate() error {
	if _, _, err := kernel.ListPeriod(q.From, q.Until); err != nil {
		return err
	}
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.CounterpartCompanyID, "/counterpart_company_id", kernel.ValidIdentifier))
}

// GroupMarginSummary is the group's margin on an internal order in a list, as of the two latest statements; see
// GroupMarginView. AcceptedAt is when the seller first accepted it.
type GroupMarginSummary struct {
	InternalOrderID       string
	CounterpartCompanyID  string
	Side                  string `enum:"sells,buys"`
	ExternalOrderID       string
	AcceptedAt            time.Time
	Currency              string
	MinorUnits            int
	RevenueMinor          string
	BuyerCostsMinor       string
	SellerCostsMinor      string
	HeldMinor             string
	UnrealisedProfitMinor string
	MarginMinor           string
	Open                  []string `enum:"seller_not_stated,buyer_not_stated,seller_cost_not_disclosed,internal_amounts_differ,sold_outside_exceeds,seller_result_incomplete,buyer_result_incomplete"`
	UpdatedAt             time.Time
}

// GroupMarginTotal is the sum, over the query's whole period, of the internal orders in one group currency that have a
// margin. WithoutMargin counts those that have none: their figures are in no sum.
type GroupMarginTotal struct {
	Currency              string
	MinorUnits            int
	InternalOrders        int
	WithoutMargin         int
	RevenueMinor          string
	BuyerCostsMinor       string
	SellerCostsMinor      string
	HeldMinor             string
	UnrealisedProfitMinor string
	MarginMinor           string
}

// GroupMarginPage is a page of a GroupMarginListQuery with the totals of the whole query.
type GroupMarginPage struct {
	Margins []GroupMarginSummary
	Totals  []GroupMarginTotal
	Next    string
}

// ListQueries are ICO's audited lists.
type ListQueries interface {
	ListCounterparts(ctx context.Context, q CounterpartListQuery) (CounterpartPage, error)
	ListAgreements(ctx context.Context, q AgreementListQuery) (AgreementPage, error)
	ListOrders(ctx context.Context, q InternalOrderListQuery) (InternalOrderPage, error)
	ListSettlements(ctx context.Context, q SettlementListQuery) (SettlementPage, error)
	ListMessages(ctx context.Context, q MessageListQuery) (MessagePage, error)
	ListGroupMargins(ctx context.Context, q GroupMarginListQuery) (GroupMarginPage, error)
}
