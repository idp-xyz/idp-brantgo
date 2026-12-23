package api

import (
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// ActView is who did something when, in which of the two companies.
type ActView struct {
	CompanyID string
	Actor     kernel.ActorRef
	At        time.Time
}

// CounterpartView is a registration as counterpart.get shows it, with its history.
type CounterpartView struct {
	CounterpartSummary
	History []RegistrationView
}

// RegistrationView is one change of a registration: opened (or changed) or closed for Reason.
type RegistrationView struct {
	Version     int64
	State       string `enum:"open,closed"`
	PartyID     string
	Side        string `enum:"sells,buys,both"`
	EvidenceIDs []string
	Reason      string
	By          kernel.ActorRef
	At          time.Time
}

// AgreementView is an agreement as internal_agreement.get shows it. Side is what this company does in it. State is
// signed once a version was signed by both, ended once a company gave notice; InForceVersion is the version in force now,
// 0 when none is, and WaitingVersion the latest while it waits for a signature (0: none), ToSign whether for this
// company's. EndsAt is the earlier of the ends given notice of.
type AgreementView struct {
	AgreementID          string
	Number               string
	State                string `enum:"proposed,signed,declined,ended"`
	RowVersion           int64
	CounterpartCompanyID string
	Side                 string `enum:"sells,buys"`
	SellerCompanyID      string
	BuyerCompanyID       string
	ProposedByCompanyID  string
	InForceVersion       int64
	WaitingVersion       int64
	ToSign               bool
	EndsAt               time.Time
	UpdatedAt            time.Time
	Versions             []AgreementVersionView
	Ends                 []AgreementEndView
}

// AgreementVersionView is a version with its terms, who signed and who declined it. ContentSHA256 is what is signed.
type AgreementVersionView struct {
	Version         int64
	ContentSHA256   string
	Number          string
	Currency        string
	MinorUnits      int
	GroupCurrency   string
	GroupMinorUnits int
	Price           PriceRule
	SkuIDs          []string
	TradeTerms      string
	PaymentDays     int
	NoticeDays      int
	ValidFrom       time.Time
	ValidUntil      time.Time
	DisclosesCost   bool
	Evidence        []EvidenceView
	Agreed          bool // both signed it
	Proposed        ActView
	Signatures      []ActView
	Declined        *ActView
	DeclineReason   string
}

// EvidenceView is a source of the company that proposed the version.
type EvidenceView struct {
	SourceID      string
	ContentSHA256 string
}

// AgreementEndView is a company's notice.
type AgreementEndView struct {
	EndsAt time.Time
	Reason string
	By     ActView
}

// InternalOrderView is an internal order as internal_order.get shows it, the same in both companies. CurrentVersion is
// the version in force (0: none yet), WaitingVersion the latest when it waits for the seller's answer (0: none does).
// CancelRequested is the seller's request to cancel that waits for the buyer. SellerBinding and BuyerBinding are what
// each company said last of its own documents; a cancelled order has none. Deviating is whether either deviates.
// SettlementState is of its settlement, which it has while it is accepted.
type InternalOrderView struct {
	InternalOrderID      string
	State                string `enum:"placed,accepted,declined,cancelled"`
	RowVersion           int64
	CounterpartCompanyID string
	Side                 string `enum:"sells,buys"`
	SellerCompanyID      string
	BuyerCompanyID       string
	AgreementID          string
	AgreementVersion     int64
	AgreementNumber      string
	ExternalOrderID      string
	Currency             string
	MinorUnits           int
	CurrentVersion       int64
	WaitingVersion       int64
	Deviating            bool
	SettlementState      string `enum:"awaiting,matched,differing"`
	UpdatedAt            time.Time
	Versions             []InternalOrderVersionView
	CancelRequested      *CancelRequestView
	SellerBinding        *BindingView
	BuyerBinding         *BindingView
}

// PlacementQuery asks what an internal order can take of this company's export order OrderID now. With AgreementID its
// lines are priced by the version of that agreement in force; with InternalOrderID it is asked for the next version of that
// internal order, under the agreement version it was placed under.
type PlacementQuery struct {
	OrderID         string
	AgreementID     string
	InternalOrderID string
}

// PlacementView is what internal_order.place would find of export order OrderID at CheckedAt, for the person who decides
// what to place. Refusal is why nothing can be placed now; the lines then still say what is open. Without an agreement no
// line has a price. Currency is that of the internal prices, the agreement's. It reserves nothing: the command reads all of
// it again and decides.
type PlacementView struct {
	OrderID              string
	OrderRevision        int64
	OrderStatus          string `enum:"draft,active,cancelled,closed_unfulfilled,closed"`
	InternalOrderID      string
	CounterpartCompanyID string
	AgreementID          string
	AgreementNumber      string
	AgreementVersion     int64
	Currency             string
	MinorUnits           int
	Refusal              *Refusal
	Lines                []PlacementLineView
	CheckedAt            time.Time
}

// PlacementLineView is a line of the export order: Quantity is what it sells and HeldElsewhere what other internal orders
// hold of it. Open is what the internal order can take of it, never below zero: the rest, or of an export order that has
// ended what the internal order has of it. Delivered is what was delivered of it for the internal order. UnitPrice is the
// internal price of one unit and how it was found, AmountMinor that of Open. Refusal is why the agreement gives the line no
// price.
type PlacementLineView struct {
	LineID        string
	SkuID         string
	SpecRevision  int64
	UnitID        string
	Quantity      string
	HeldElsewhere string
	Open          string
	Delivered     string
	UnitPrice     string
	AmountMinor   string
	Derivation    *PriceDerivationView
	Refusal       *Refusal
}

// Refusal is what a command would refuse, as a read states it: the code, the member of the command at Path, and why.
type Refusal struct {
	Code   string
	Path   string
	Reason string
}

// InternalOrderVersionView is a version: its lines and total, or with Cancels that it cancels the order for Reason.
type InternalOrderVersionView struct {
	Version               int64
	Cancels               bool
	Reason                string
	ContentSHA256         string
	ExternalOrderRevision int64
	Lines                 []InternalOrderLineView
	TotalMinor            string
	Placed                ActView
	Answer                *AnswerView
}

// AnswerView is the seller's answer to a version.
type AnswerView struct {
	Accepted bool
	Reason   string
	By       ActView
}

// CancelRequestView is the seller's request to cancel.
type CancelRequestView struct {
	Reason string
	By     ActView
}

// InternalOrderLineView is a line with how its unit price was found. LineID is the external order's line; SpecRevision
// is of the buyer's catalog.
type InternalOrderLineView struct {
	LineID       string
	SkuID        string
	SpecRevision int64
	UnitID       string
	Quantity     string
	UnitPrice    string
	AmountMinor  string
	Derivation   PriceDerivationView
}

// PriceDerivationView is how a unit price was found: resale_minus from the external price of ExternalPriceBasisQuantity
// units less ExternalDiscountRatio, less Ratio; cost_plus from Amount, the seller's unit cost, plus Ratio; stated from
// Amount. The result is rounded once, HALF_UP, to Digits decimals.
type PriceDerivationView struct {
	Rule                       string `enum:"resale_minus,cost_plus,stated"`
	ExternalUnitPrice          string
	ExternalPriceBasisQuantity string
	ExternalDiscountRatio      string
	Amount                     string
	Ratio                      string
	Digits                     int
}

// BindingView is what a company says of its own documents: the version of the internal order they were judged against,
// and each point in which they are not what it says.
type BindingView struct {
	State       string `enum:"bound,deviating"`
	Version     int64
	Documents   []BoundDocumentView
	Differences []BindingDifferenceView
	Judged      ActView
}

// BoundDocumentView is a bound document: an export order of the seller or a purchase commitment of the buyer.
type BoundDocumentView struct {
	Kind       string `enum:"order,commitment"`
	DocumentID string
}

// BindingDifferenceView is a point in which the documents are not what the internal order says: What of line LineID
// (empty: of the document) and both figures, empty for what one side does not have. The external_ points compare the
// internal order with the buyer's external order.
type BindingDifferenceView struct {
	What          string `enum:"counterparty,state,currency,line,sku,unit,quantity,unit_price,amount_minor,total_minor,external_state,external_quantity,external_price"`
	LineID        string
	InternalOrder string
	Document      string
}

// SettlementView is the settlement of an internal order as internal_settlement.get shows it. Differences are those of
// the two latest statements, as of CheckedAt for what is accepted. RowVersion is the internal order's. The two companies
// are named, whether they stated anything or not.
type SettlementView struct {
	InternalOrderID      string
	State                string `enum:"awaiting,matched,differing"`
	RowVersion           int64
	CounterpartCompanyID string
	Side                 string `enum:"sells,buys"`
	SellerCompanyID      string
	BuyerCompanyID       string
	Currency             string
	MinorUnits           int
	Seller               *StatementView
	Buyer                *StatementView
	Differences          []SettlementDifferenceView
	CheckedAt            time.Time
}

// StatementView is a company's latest statement: Number counts them. AmountMinor less CreditedMinor and PaidMinor is
// OpenMinor, what the seller has still to receive or the buyer to pay.
type StatementView struct {
	Number        int64
	AsOf          time.Time
	Entries       []StatementEntryView
	Payments      []StatementPaymentView
	AmountMinor   string
	CreditedMinor string
	PaidMinor     string
	OpenMinor     string
	Stated        ActView
}

// StatementEntryView is what a statement has of a line of the internal order in one shipment.
type StatementEntryView struct {
	Document      string
	LineID        string
	Quantity      string
	AmountMinor   string
	CreditedMinor string
}

// StatementPaymentView is what was paid on one shipment.
type StatementPaymentView struct {
	Document   string
	ShipmentID string
	PaidMinor  string
}

// SettlementDifferenceView is a difference with what each company accepted of it. AcceptedUntil is until when both did.
type SettlementDifferenceView struct {
	Difference
	SellerAcceptance *AcceptanceView
	BuyerAcceptance  *AcceptanceView
	AcceptedUntil    time.Time
}

// AcceptanceView is a company's acceptance of a difference that holds.
type AcceptanceView struct {
	Reason string
	Until  time.Time
	By     ActView
}

// MessageView is a message of the channel as channel_message.get and the list show it: what one company said to the
// other, without its content. An outgoing message is sealed until it is delivered or refused; RefusalCode and
// RefusalReason are why the other company did not take it the last of Attempts times. An incoming one is received.
type MessageView struct {
	MessageID            string
	Direction            string `enum:"out,in"`
	State                string `enum:"sealed,delivered,refused,received"`
	RowVersion           int64
	CounterpartCompanyID string
	Sequence             int64
	Kind                 string `enum:"counterpart.registered,counterpart.closed,internal_agreement.proposed,internal_agreement.signed,internal_agreement.declined,internal_agreement.ended,internal_order.placed,internal_order.cancel_placed,internal_order.cancel_requested,internal_order.answered,internal_order.bound,internal_settlement.stated,internal_settlement.difference_accepted"`
	ObjectID             string
	ContentSHA256        string
	Sealed               ActView
	Attempts             int64
	RefusalCode          string
	RefusalReason        string
	UpdatedAt            time.Time // when it was sealed, delivered, refused or received last
}

// GroupMarginView is what the group earned on an internal order (group_margin.get) or on the buyer's external order with
// all its internal orders (group_margin.order), in the group's currency:
//
//	margin = revenue − buyer costs − seller costs + held − unrealised profit
//
// Revenue is what the buyer sold outside less credits; each company's costs are what it paid outside the group. The
// internal sale and the internal purchase, in InternalCurrency, are one amount and cancel. Held is the internal price of
// the goods sold inside and not yet outside: on a sales statement of the seller, on none of the buyer to its customer.
// UnrealisedProfitMinor is the internal price less the seller's cost of those goods. Side is what this company does in the
// internal order, CounterpartCompanyID the other company and ExternalOrderID the buyer's external order; of
// group_margin.order they are absent where its internal orders are with several companies. A figure that is not known is
// absent, never zero, and Open names each reason why there is no margin. Exchange differences are listed beside it as
// each company's result has them, absent while they are not known; no result counts export tax refunds. It rests on each
// company's latest statement.
//
// NOT VERIFIED by an auditor: management information, not a statutory consolidated account.
type GroupMarginView struct {
	InternalOrderID         string // of group_margin.get
	OrderID                 string // of group_margin.order
	CounterpartCompanyID    string
	Side                    string `enum:"sells,buys"`
	ExternalOrderID         string
	Currency                string
	MinorUnits              int
	RevenueMinor            string
	BuyerCostsMinor         string
	SellerCostsMinor        string
	InternalCurrency        string
	InternalMinorUnits      int
	InternalSaleMinor       string
	InternalPurchaseMinor   string
	HeldMinor               string
	UnrealisedProfitMinor   string
	MarginMinor             string
	BuyerFXDifferenceMinor  string
	SellerFXDifferenceMinor string
	Open                    []string `enum:"seller_not_stated,buyer_not_stated,seller_cost_not_disclosed,internal_amounts_differ,sold_outside_exceeds,seller_result_incomplete,buyer_result_incomplete,statements_of_other_figures,several_group_currencies"`
	Gaps                    []string // what this company's own result and its exchange difference leave open
	Lines                   []GroupLineView
	Statements              []GroupStatementView
}

// GroupLineView is a line of the internal order: what the seller sold inside, what the buyer sold of it outside, and
// what it holds.
type GroupLineView struct {
	LineID     string
	SoldInside string
	SoldOut    string
	Held       string
}

// GroupStatementView is a statement the margin rests on, with the POL revisions its figures were converted with; no
// rate where the currencies are the same.
type GroupStatementView struct {
	InternalOrderID string
	CompanyID       string
	AsOf            time.Time
	ResultCurrency  string // absent when it is not disclosed
	ResultRate      *GroupRateView
	AgreementRate   *GroupRateView
}

// GroupRateView is a rate: one unit of FromCurrency is Rate units of ToCurrency.
type GroupRateView struct {
	FXRate       ConfigRef
	FXRateHash   string
	FromCurrency string
	ToCurrency   string
	Rate         string
}
