package api

import (
	"context"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Forward exchange contracts (远期结汇, WBS S8-01, CN-M06; tactical model STL-AGG-FxForward, SM-STL-FX-FORWARD; STL-INV-026,
// STL-INV-027; Context Map R32, R33; humanOnlyCommands; role template treasury): the company sells a bank an amount of a
// currency it expects from its orders at a rate fixed today, and delivers it inside a window.
//
//	fx_forward.record         human only (treasury): contract ForwardID as the bank confirmed it. Rate is units of the bought
//	                          currency for one of the sold, in the form of a conversion's bank_rate. The bank is a bank
//	                          account of the company (POL, PARTY_ENTITY_MISMATCH for another's) or a name; it gives a
//	                          contract number once (BUSINESS_KEY_CONFLICT). The terms never change. Orders may name the
//	                          orders it hedges, in the sold currency, together no more than it sells (FX_FORWARD_EXCEEDED).
//	fx_forward.assign_orders  human only (treasury): states anew all the orders the contract hedges, [] for none, for a
//	                          reason. It changes no figure of an order.
//	fx_forward.close_out      human only (treasury), never who recorded the contract (INDEPENDENT_REVIEW_REQUIRED): what is
//	                          left, all of it, is settled with the bank instead of delivered. GainLoss is what the bank
//	                          settled in the bought currency: above zero it paid the company, below zero ("-120.50") the
//	                          company paid. It is recorded here for people to read; money that moves for it is recorded as
//	                          any other, a loss as a charge.
//
// A conversion delivers under a contract by naming it: fund.record {kind fx_conversion, fx {…, forward_id}} (funds.go).
// Its bank rate is then the contract's to the last digit, its currencies are the contract's, the day of its value date in
// the company's time zone is in the window (each INVALID_KNOWN_VALUE, FX_SCOPE_MISMATCH for the currencies), and it takes
// what it sells from what is left (FX_FORWARD_EXCEEDED); a reversed conversion gives it back. The bank account the money
// comes in on is not compared with the contract's.
//
// A contract is pending before its window, deliverable in it, lapsed after it while something is left, delivered when
// nothing is left, or closed_out when nothing is left and a part was closed out. Days are of the company's time zone when
// the contract was recorded.
//
// Reads (stl.read), within the caller's data scope as a fund record: fx_forward.list and fx_forward.get, which says what
// the contract brought for each delivery and each order. The business exchange difference is the order result's own rule
// (S5R-D19): an order's result takes the rate its receipts were converted at, so the contract's when they were delivered
// under it.
//
// NOT VERIFIED: no bank has confirmed these rules, and nothing is sent to a bank.
//
// Request members: fx_forward.record {forward_id, contract_number, bank {bank_account {kind, id, revision} | name},
// sold_currency {kind, id, revision}, sold_amount, bought_currency {kind, id, revision}, rate, trade_date, deliver_from,
// deliver_until, orders [{order_id, amount}], evidence_ids}; .assign_orders {forward_id, expected_version, orders [{order_id,
// amount}], reason}; .close_out {forward_id, expected_version, amount, gain_loss, reason, evidence_ids}. Events (source
// idp-brant.stl, aggregate FxForward): fx_forward_recorded.v1 {forward_id, contract_number, order_ids},
// fx_forward_orders_assigned.v1 {forward_id, assignment_version, order_ids}, fx_forward_closed_out.v1 {forward_id, seq}.
const (
	CommandRecordFXForward     = "fx_forward.record"
	CommandAssignForwardOrders = "fx_forward.assign_orders"
	CommandCloseOutFXForward   = "fx_forward.close_out"

	CommandListFXForwards = "fx_forward.list"
	CommandGetFXForward   = "fx_forward.get"

	EventFXForwardRecorded       = "idp-brant.stl.fx_forward_recorded.v1"
	EventFXForwardOrdersAssigned = "idp-brant.stl.fx_forward_orders_assigned.v1"
	EventFXForwardClosedOut      = "idp-brant.stl.fx_forward_closed_out.v1"

	// States of a contract (SM-STL-FX-FORWARD), derived when read. A receipt's status is recorded, or closed_out when the
	// command closed the contract out.
	ForwardRecorded    = "recorded"
	ForwardPending     = "pending"
	ForwardDeliverable = "deliverable"
	ForwardLapsed      = "lapsed"
	ForwardDelivered   = "delivered"
	ForwardClosedOut   = "closed_out"

	// Why a contract's read states no difference for an order: TRD does not show it to the caller, or it is in another
	// currency than the contract sells or analysed in another than it buys.
	ForwardGapNotShown      = "not_shown"
	ForwardGapOtherCurrency = "other_currency"

	// CodeFXForwardExceeded: more than is left of a contract, or more hedged than it sells.
	CodeFXForwardExceeded = "FX_FORWARD_EXCEEDED" // 409

	MaxForwardOrders   = 50
	maxContractNumber  = 64
	maxForwardBankName = 200
)

// ForwardStates are the values the state filter may name.
var ForwardStates = []string{ForwardPending, ForwardDeliverable, ForwardLapsed, ForwardDelivered, ForwardClosedOut}

// ForwardBank is the bank of a contract: a revision of a bank account of the company there or, without one, its name.
type ForwardBank struct {
	BankAccount *ConfigRef
	Name        string
}

// ForwardOrder is an order a contract hedges and how much of the sold amount is for it.
type ForwardOrder struct {
	OrderID string
	Amount  string
}

// RecordFXForward records contract ForwardID with ContractNumber of Bank: SoldAmount of SoldCurrency for BoughtCurrency at
// Rate, traded on TradeDate and delivered on days from DeliverFrom to DeliverUntil, all YYYY-MM-DD; the same day twice is a
// contract for one day. Orders are the orders it hedges, 0 to MaxForwardOrders. Human only.
type RecordFXForward struct {
	IdempotencyKey string
	ForwardID      string
	ContractNumber string
	Bank           ForwardBank
	SoldCurrency   ConfigRef
	SoldAmount     string
	BoughtCurrency ConfigRef
	Rate           string
	TradeDate      string
	DeliverFrom    string
	DeliverUntil   string
	Orders         []ForwardOrder
	EvidenceIDs    []string
}

// AssignForwardOrders states all the orders contract ForwardID, at ExpectedVersion, hedges from now on, for Reason. Orders
// is required and may be empty. Human only.
type AssignForwardOrders struct {
	IdempotencyKey  string
	ForwardID       string
	ExpectedVersion int64
	Orders          []ForwardOrder
	Reason          string
}

// CloseOutFXForward closes out what is left of contract ForwardID, at ExpectedVersion: Amount is all of it, GainLoss what
// the bank settled in the bought currency. Human only, not who recorded the contract.
type CloseOutFXForward struct {
	IdempotencyKey  string
	ForwardID       string
	ExpectedVersion int64
	Amount          string
	GainLoss        string
	Reason          string
	EvidenceIDs     []string
}

func (RecordFXForward) stlCommand()     {}
func (AssignForwardOrders) stlCommand() {}
func (CloseOutFXForward) stlCommand()   {}

func forwardOrders(orders []ForwardOrder) error {
	if len(orders) > MaxForwardOrders {
		return schema("/args/orders")
	}
	seen := make(map[string]bool, len(orders))
	for i, o := range orders {
		p := "/args/orders/" + strconv.Itoa(i)
		switch {
		case !kernel.ValidIdentifier(o.OrderID) || seen[o.OrderID]:
			return schema(p + "/order_id")
		case !amount(o.Amount):
			return schema(p + "/amount")
		}
		seen[o.OrderID] = true
	}
	return nil
}

// Validate checks the closed contract.
func (c RecordFXForward) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ForwardID):
		return schema("/args/forward_id")
	case !shortLine(c.ContractNumber, maxContractNumber):
		return schema("/args/contract_number")
	case (c.Bank.BankAccount != nil) == (c.Bank.Name != ""):
		return schema("/args/bank")
	case c.Bank.Name != "" && !shortLine(c.Bank.Name, maxForwardBankName):
		return schema("/args/bank/name")
	}
	if c.Bank.BankAccount != nil {
		if err := c.Bank.BankAccount.Validate(KindBankAccount, "/args/bank/bank_account"); err != nil {
			return err
		}
	}
	if err := c.SoldCurrency.Validate(KindCurrency, "/args/sold_currency"); err != nil {
		return err
	}
	if err := c.BoughtCurrency.Validate(KindCurrency, "/args/bought_currency"); err != nil {
		return err
	}
	switch {
	case c.BoughtCurrency == c.SoldCurrency:
		return schema("/args/bought_currency")
	case !amount(c.SoldAmount):
		return schema("/args/sold_amount")
	}
	if _, err := kernel.ParseDecimal(c.Rate, RateFormat); err != nil {
		return schema("/args/rate")
	}
	for _, d := range []struct{ day, path string }{{c.TradeDate, "/args/trade_date"}, {c.DeliverFrom, "/args/deliver_from"},
		{c.DeliverUntil, "/args/deliver_until"}} {
		if _, ok := Date(d.day); !ok {
			return schema(d.path)
		}
	}
	if err := forwardOrders(c.Orders); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c AssignForwardOrders) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ForwardID):
		return schema("/args/forward_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case c.Orders == nil:
		return schema("/args/orders")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	return forwardOrders(c.Orders)
}

// Validate checks the closed contract.
func (c CloseOutFXForward) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ForwardID):
		return schema("/args/forward_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case !amount(c.Amount):
		return schema("/args/amount")
	case !signedAmount(c.GainLoss):
		return schema("/args/gain_loss")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// FXForwardListQuery asks for a page of the contracts the caller sees, the last changed first; a delivery does not change
// a contract's row. State is where a contract stands now; BankAccountID narrows to those with a bank account, SoldCurrency
// to those that sell a currency (its three letters); DeliverBefore keeps those whose last day of delivery is before it
// (YYYY-MM-DD). Search keeps those whose ID, contract number or bank name contains the text. After and Limit page as on
// every list.
type FXForwardListQuery struct {
	State         string
	BankAccountID string
	SoldCurrency  string
	DeliverBefore string
	Search        string
	After         string
	Limit         int
}

func isCurrencyCode(s string) bool {
	_, err := kernel.NewCurrency(s, 0)
	return err == nil
}

// Validate checks the closed contract.
func (q FXForwardListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(ForwardStates...)),
		kernel.Filter(q.BankAccountID, "/bank_account_id", kernel.ValidIdentifier), kernel.Filter(q.SoldCurrency, "/sold_currency", isCurrencyCode),
		kernel.Filter(q.DeliverBefore, "/deliver_before", validDay), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// Delivered returns DeliverBefore as a day, nil when not set. Validate has accepted it.
func (q FXForwardListQuery) Delivered() *time.Time {
	day, _ := dayBound(q.DeliverBefore, "")
	return day
}

// FXForwardSummary is a contract in a list: its bank, what it sells and buys at Rate, its days, its state when read and
// what is left of it then, in the sold currency.
type FXForwardSummary struct {
	ForwardID        string
	RowVersion       int64
	ContractNumber   string
	BankAccount      *ConfigRef
	BankName         string
	SoldCurrency     string
	SoldMinorUnits   int
	SoldMinor        string
	BoughtCurrency   string
	BoughtMinorUnits int
	Rate             string
	TradeDate        string
	DeliverFrom      string
	DeliverUntil     string
	State            string `enum:"pending,deliverable,lapsed,delivered,closed_out"`
	LeftMinor        string
	RecordedBy       kernel.ActorRef
	RecordedAt       time.Time
	UpdatedAt        time.Time
}

// FXForwardPage is a page of an FXForwardListQuery; the states are those at CheckedAt.
type FXForwardPage struct {
	Forwards  []FXForwardSummary
	CheckedAt time.Time
	Next      string
}

// ForwardOrderView is an order a contract hedges, AmountMinor in the sold currency.
type ForwardOrderView struct {
	OrderID     string
	AmountMinor string
}

// ForwardAssignmentView is one list of the orders a contract hedged from AssignedAt on; the last one stands.
type ForwardAssignmentView struct {
	Version    int
	Orders     []ForwardOrderView
	Reason     string
	AssignedBy kernel.ActorRef
	AssignedAt time.Time
}

// ForwardCloseOutView is what was closed out of a contract, in the sold currency, and what the bank settled for it in the
// bought one.
type ForwardCloseOutView struct {
	Seq           int
	AmountMinor   string
	GainLossMinor string
	Reason        string
	EvidenceIDs   []string
	ClosedBy      kernel.ActorRef
	ClosedAt      time.Time
}

// ForwardDeliveryView is a conversion under the contract: SoldMinor of the receipt SourceFundRecordID sold for
// ProceedsMinor (that amount at the contract's rate, HALF_UP once), valued on ValueDate (YYYY-MM-DD). DifferenceMinor is
// what the contract's rate brought against the analysis rates of the orders the receipt is applied to, the sum of its parts
// of their items (Orders), absent when there is none; ReferenceDifferenceMinor is ProceedsMinor less the same amount at the
// reference rate. A reversed one states neither.
type ForwardDeliveryView struct {
	FundRecordID             string
	Number                   string
	Status                   string `enum:"recorded,reversed"`
	SourceFundRecordID       string
	ValueDate                string
	SoldMinor                string
	ProceedsMinor            string
	DifferenceMinor          string
	ReferenceDifferenceMinor string
	RecordedBy               kernel.ActorRef
	RecordedAt               time.Time
}

// ForwardOrderResultView is what the contract brought an order: HedgedMinor of the contract is for it now (absent for an
// order that is not assigned but whose receipt was delivered under it); ConvertedMinor of its receipts was delivered, for
// RealizedMinor; DifferenceMinor is that against the order's AnalysisRate, by the rule and to the cent of the order's
// result, ReferenceDifferenceMinor against the reference rate by the same rule. Items are the receipts. Gap says why
// nothing is stated. A receipt applied in another currency than its own is not among them: its order values it at the rate
// it was applied at.
type ForwardOrderResultView struct {
	OrderID                  string
	HedgedMinor              string
	ConvertedMinor           string
	RealizedMinor            string
	AnalysisRate             string
	DifferenceMinor          string
	ReferenceDifferenceMinor string
	Items                    []FXItemView
	Gap                      string `enum:"not_shown,other_currency"`
}

// ForwardReferenceView is the reference rate a read named: units of the bought currency for one of the sold.
type ForwardReferenceView struct {
	FXRate ConfigRef
	Rate   string
}

// FXForwardView is a contract as of CheckedAt: every list of orders, its deliveries, reversed ones included, its
// close-outs, and what it brought each order. DeliveredMinor and ClosedOutMinor are in the sold currency.
type FXForwardView struct {
	FXForwardSummary
	TimeZone       string
	EvidenceIDs    []string
	DeliveredMinor string
	ClosedOutMinor string
	Assignments    []ForwardAssignmentView
	Deliveries     []ForwardDeliveryView
	CloseOuts      []ForwardCloseOutView
	Orders         []ForwardOrderResultView
	Reference      *ForwardReferenceView
	CheckedAt      time.Time
}

// OrderForwardView is a contract that hedges an order, in the order's settlement: its state, its days and rate, and
// HedgedMinor of the sold currency for the order.
type OrderForwardView struct {
	ForwardID      string
	ContractNumber string
	SoldCurrency   string
	SoldMinorUnits int
	HedgedMinor    string
	BoughtCurrency string
	Rate           string
	DeliverFrom    string
	DeliverUntil   string
	State          string `enum:"pending,deliverable,lapsed,delivered,closed_out"`
}

// ForwardCommands is STL's command entry point for forward exchange contracts; errors as for Commands.
type ForwardCommands interface {
	RecordFXForward(ctx context.Context, cmd RecordFXForward) (Receipt, error)
	AssignForwardOrders(ctx context.Context, cmd AssignForwardOrders) (Receipt, error)
	CloseOutFXForward(ctx context.Context, cmd CloseOutFXForward) (Receipt, error)
}

// ForwardQueries are the audited reads of the contracts (stl.read).
type ForwardQueries interface {
	ListFXForwards(ctx context.Context, q FXForwardListQuery) (FXForwardPage, error)
	// GetFXForward returns a contract the caller sees. reference, when not nil, is a published POL fx_rate revision from the
	// sold into the bought currency, of any purpose, to compare the contract's rate with: REFERENCE_INVALID at
	// /reference_rate_id for one POL does not have, FX_SCOPE_MISMATCH for another pair of currencies.
	GetFXForward(ctx context.Context, forwardID string, reference *ConfigRef) (FXForwardView, error)
}
