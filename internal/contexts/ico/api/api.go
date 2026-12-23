// Package api is ICO's published contract: two companies of one group in one trade (WBS S8-02, 集团多主体; tactical model
// ICO-AGG-Counterpart, ICO-AGG-InternalAgreement, ICO-AGG-InternalOrder; SM-ICO-*; ICO-INV-001..009; Context Map R97–R103).
//
// One company of a tenant signs with the customer abroad and receives the money (the buyer inside the group), another
// buys from the factories, exports and claims the tax refund (the seller). Each keeps its own books and works with the
// ordinary commands of the other contexts. ICO holds what ties the two together: the agreement on the internal price,
// the internal order as a pair of copies, the proof that each company's own documents are what the pair says, the
// comparison of what one has receivable and the other payable, and what the group earned.
//
// A caller acts in one company, as everywhere. What a company says to the other is a sealed message (ICO-INV-002): it
// is written in the company's own transaction and carried by the worker (brant-worker -dispatch) as system:ico.channel
// of each company (brant-admin channel), never read across. Until it is delivered the other company does not know of
// it. Every object here is the company's: a caller without company data scope sees none and writes none.
//
//	counterpart.register        human only (administrator): company CounterpartCompanyID of the same tenant is a counterpart, for which the
//	                            confirmed party PartyID stands here — a customer when this company sells to it, a supplier when it buys from
//	                            it, both for both. The first time ExpectedVersion is 0; again it changes the party or the side for what is
//	                            bound afterwards, or opens a closed registration. Nothing crosses before BOTH companies registered each other
//	                            (ICO-INV-001): every command that says something to the other company is refused until then
//	                            (COUNTERPART_NOT_OPEN), and a company nobody registered never learns that it was named.
//	counterpart.close           human only (administrator): closes the registration for Reason. Nothing crosses in either direction until it is
//	                            opened again; what is under way stays as it is.
//	internal_agreement.propose  human only (costing): version 1 of a new agreement (no AgreementID; the server gives it) or the next version
//	                            of one this company proposed. Side is what this company does in it: sells or buys. Price finds the internal
//	                            unit price: resale_minus (the buyer's external unit price less Ratio), cost_plus (the seller's unit cost in
//	                            Items plus Ratio) or stated (the unit price in Items), rounded once, HALF_UP, to Digits decimals. SkuIDs are the
//	                            goods, none for all. ValidFrom (included) and ValidUntil (excluded) are UTC timestamps. DisclosesCost says
//	                            whether the seller's costs are in what it states for the group's margin. EvidenceIDs name the transfer-pricing
//	                            file among this company's sources. A version waits until it is signed or declined; only then the next is proposed.
//	internal_agreement.sign     human only (margin approver), for each company one person who did not propose it, two different people even when
//	                            one works for both (INDEPENDENT_REVIEW_REQUIRED): signs version Version with exactly the terms whose hash is
//	                            ContentSHA256. The version is in force once both signed it, from ValidFrom, in place of the version before.
//	                            A company never signs two agreements for the same direction, goods and time (AGREEMENT_OVERLAP).
//	internal_agreement.decline  human only (margin approver): declines a version that waits, for Reason, unless the company signed it.
//	internal_agreement.end      human only (margin approver): either company ends the agreement at EndsAt, with at least its notice days. The
//	                            earlier end of the two holds. Internal orders placed before keep their price.
//	internal_order.place        human only (purchaser), the buyer: orders Lines — lines of its own active export order OrderID and what it takes
//	                            of each — from the seller at the price of agreement AgreementID in force now. The server computes each unit
//	                            price, amount and the total and states how. Of an external order's line at most what no internal order holds is
//	                            taken (INTERNAL_QUANTITY_EXCEEDED). Without InternalOrderID it is a new order; with it the next version of that
//	                            one, under the agreement version it was first placed under: every line of the whole order is given again, no
//	                            line below what was delivered of it (QUANTITY_BELOW_SHIPPED). Once the external order has ended a version
//	                            only takes less.
//	internal_order.accept       human only (order reviewer), the seller, never who placed it (INDEPENDENT_REVIEW_REQUIRED): accepts version
//	                            Version, the latest; with a version that cancels, the cancellation. Refused below what was shipped.
//	internal_order.decline      human only (order reviewer), the seller: declines the latest version for Reason. The one in force stays.
//	internal_order.cancel       human only (purchaser; order reviewer for the seller), both companies, two different people: the buyer cancels by
//	                            a version the seller accepts; the seller asks the buyer, whose cancellation then is accepted from the start. Not
//	                            once goods were shipped or delivered: then a version takes what was.
//	internal_order.bind_order   human only (merchandiser), the seller: OrderID is its export order for the internal order, Lines name the order
//	                            line of each line. Refused unless the order is what the internal order says (INTERNAL_ORDER_MISMATCH names each
//	                            line and both figures): the customer is the counterpart's party, and SKU, unit, quantity, unit price after
//	                            discount, currency, amounts and total are the same, to the cent; no charge beside them.
//	internal_order.bind_commitments  human only (purchaser), the buyer: CommitmentIDs, all of them, are its purchase commitments for the internal
//	                            order, compared likewise; and its external order still sells what its internal orders hold, at the price they
//	                            were found from. A document belongs to one internal order; one with deliveries stays bound. When a bound document
//	                            or the external order changes, or a new version is accepted, the binding is judged again: it is deviating, with
//	                            the differences, in both companies until the document or the internal order is put right.
//	internal_settlement.state   human only (treasury): states what this company's settlement has on the internal order now — receivable by shipment
//	                            for the seller, payable by delivery for the buyer, with what was credited and paid — and its figures for the
//	                            group's margin. ResultRate is the POL fx_rate revision of purpose group_consolidation from the currency of this
//	                            company's result to the group currency; AgreementRate, the seller's, from the agreement's currency. Each is named
//	                            when the currencies differ and only then. The buyer names a shipment by the reference it recorded with the
//	                            delivery: the shipment's number, or its ID. The two latest statements are compared to the cent.
//	internal_settlement.accept_difference  human only (credit manager), one person of each company, two different people: accepts Difference
//	                            exactly as the settlement shows it, for Reason, until Until. It changes no figure, and lapses with the figures.
//	channel_message.resend      human only (administrator): offers a refused message to the other company again. A refused message holds up those
//	                            after it; the next message, and the other company's registration, offer it again too.
//
// Who may do what is the role templates' (06, tactical design). The system's own commands are channel.receive and
// channel.settle (system:ico.channel) and binding.judge (system:inbox.ico.bindings).
//
// Reads (ico.read) are lists.go's and those by ID, with internal_order.placement, which says before an internal order is
// placed what it can take of an export order and at which price; the group's margin needs ico.group_margin. Events (source
// idp-brant.ico): message_sealed.v1 and message_received.v1 {message_id, counterpart_company_id, sequence, kind,
// object_id, content_sha256} of aggregate CounterpartChannel, the counterpart company, in the company that sealed and in
// the one that received it: everything ICO records is one of these messages.
//
// NOT VERIFIED: no tax adviser or auditor confirmed a transfer price found here, a rule of the group's margin, or what
// a company abroad owes any authority. The group's margin is management information, not a statutory consolidated
// account.
package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Source is ICO's event source.
const Source = "idp-brant.ico"

// Contract names ICO's command contract on POST /api/brant/v1/ico/commands/<command>.
const Contract = "brant.intercompany/0.1.0"

// Commands, permissions and events (Context Map ICO). A command's permission is its name.
const (
	CommandRegisterCounterpart = "counterpart.register"
	CommandCloseCounterpart    = "counterpart.close"
	CommandProposeAgreement    = "internal_agreement.propose"
	CommandSignAgreement       = "internal_agreement.sign"
	CommandDeclineAgreement    = "internal_agreement.decline"
	CommandEndAgreement        = "internal_agreement.end"
	CommandPlaceOrder          = "internal_order.place"
	CommandAcceptOrder         = "internal_order.accept"
	CommandDeclineOrder        = "internal_order.decline"
	CommandCancelOrder         = "internal_order.cancel"
	CommandBindOrder           = "internal_order.bind_order"
	CommandBindCommitments     = "internal_order.bind_commitments"
	CommandStateSettlement     = "internal_settlement.state"
	CommandAcceptDifference    = "internal_settlement.accept_difference"
	CommandResendMessage       = "channel_message.resend"

	// The system's own.
	CommandReceiveMessage = "channel.receive"
	CommandSettleMessage  = "channel.settle"
	CommandJudgeBinding   = "binding.judge"

	CommandListCounterparts    = "counterpart.list"
	CommandGetCounterpart      = "counterpart.get"
	CommandListAgreements      = "internal_agreement.list"
	CommandGetAgreement        = "internal_agreement.get"
	CommandListOrders          = "internal_order.list"
	CommandGetOrder            = "internal_order.get"
	CommandGetPlacement        = "internal_order.placement"
	CommandListSettlements     = "internal_settlement.list"
	CommandGetSettlement       = "internal_settlement.get"
	CommandListMessages        = "channel_message.list"
	CommandGetMessage          = "channel_message.get"
	CommandListGroupMargins    = "group_margin.list"
	CommandGetGroupMargin      = "group_margin.get"
	CommandGetOrderGroupMargin = "group_margin.order"
	CommandAudit               = "ico.audit"

	PermissionRead        = "ico.read"
	PermissionGroupMargin = "ico.group_margin"
	PermissionAudit       = "ico.audit"

	EventMessageSealed   = "idp-brant.ico.message_sealed.v1"
	EventMessageReceived = "idp-brant.ico.message_received.v1"

	// ChannelActorID is the system actor that carries messages, system:ico.channel, in each company.
	ChannelActorID = "ico.channel"
)

// ChannelPermissions are what system:ico.channel needs in each company that trades with another of its group
// (brant-admin channel): to receive messages and to settle its own, and ico.read, which the command ledger asks for before
// it answers a command from its stored result.
var ChannelPermissions = []string{CommandReceiveMessage, CommandSettleMessage, PermissionRead}

// The values of the closed members.
const (
	SideSells = "sells" // this company sells to the counterpart
	SideBuys  = "buys"  // this company buys from it
	SideBoth  = "both"

	RegistrationOpen   = "open"
	RegistrationClosed = "closed"

	RuleResaleMinus = "resale_minus"
	RuleCostPlus    = "cost_plus"
	RuleStated      = "stated"

	DifferenceGoods    = "goods"    // quantity or amount of a line of a document
	DifferenceCredited = "credited" // what was credited on a document
	DifferencePaid     = "paid"     // what was paid on a document

	KindFXRate = "fx_rate"
)

// Sides, the states and the other closed sets a filter or member may name.
var (
	Sides              = []string{SideSells, SideBuys, SideBoth}
	RegistrationStates = []string{RegistrationOpen, RegistrationClosed}
	PriceRules         = []string{RuleResaleMinus, RuleCostPlus, RuleStated}
	AgreementStates    = []string{"proposed", "signed", "declined", "ended"}
	OrderStates        = []string{"placed", "accepted", "declined", "cancelled"}
	SettlementStates   = []string{"awaiting", "matched", "differing"}
	DifferenceKinds    = []string{DifferenceGoods, DifferenceCredited, DifferencePaid}
	MessageDirections  = []string{"out", "in"}
	MessageStates      = []string{"sealed", "delivered", "refused", "received"}
	MessageKinds       = []string{"counterpart.registered", "counterpart.closed", "internal_agreement.proposed", "internal_agreement.signed",
		"internal_agreement.declined", "internal_agreement.ended", "internal_order.placed", "internal_order.cancel_placed",
		"internal_order.cancel_requested", "internal_order.answered", "internal_order.bound", "internal_settlement.stated",
		"internal_settlement.difference_accepted"}
)

// Limits.
const (
	MaxEvidence    = 20
	MaxReason      = 1000
	MaxNumber      = 64  // characters of an agreement's number
	MaxTradeTerms  = 200 // characters
	MaxPriceDigits = 8
	MaxPriceItems  = 200
	MaxSkus        = 200
	MaxLines       = 200
	MaxCommitments = 20
	MaxDays        = 366 // of payment and of notice
	maxVersion     = 2147483647
)

// RegisterCounterpart registers CounterpartCompanyID. See the package comment for every command.
type RegisterCounterpart struct {
	IdempotencyKey       string
	CounterpartCompanyID string
	PartyID              string
	Side                 string `enum:"sells,buys,both"`
	EvidenceIDs          []string
	ExpectedVersion      int64
}

// CloseCounterpart closes the registration of CounterpartCompanyID.
type CloseCounterpart struct {
	IdempotencyKey       string
	CounterpartCompanyID string
	Reason               string
	ExpectedVersion      int64
}

// ProposeAgreement proposes a version of an agreement. ExpectedVersion is 0 for a new one.
type ProposeAgreement struct {
	IdempotencyKey       string
	AgreementID          string `json:",omitempty"`
	CounterpartCompanyID string
	Side                 string `enum:"sells,buys"`
	Number               string
	Currency             string
	GroupCurrency        string
	Price                PriceRule
	SkuIDs               []string `json:",omitempty"`
	TradeTerms           string
	PaymentDays          int
	NoticeDays           int
	ValidFrom            string
	ValidUntil           string
	DisclosesCost        bool
	EvidenceIDs          []string
	ExpectedVersion      int64
}

// PriceRule is how an internal unit price is found. Ratio (0 to 1, at most 8 decimals) is given for resale_minus and
// cost_plus, Items for cost_plus (the seller's unit costs) and stated (the unit prices).
type PriceRule struct {
	Rule   string      `enum:"resale_minus,cost_plus,stated"`
	Ratio  string      `json:",omitempty"`
	Digits int         `doc:"decimals of the internal unit price, 0 to 8; the one rounding, HALF_UP"`
	Items  []PriceItem `json:",omitempty"`
}

// PriceItem is the amount of one UnitID of SkuID in the agreement's currency.
type PriceItem struct {
	SkuID  string
	UnitID string
	Amount string
}

// SignAgreement signs a version.
type SignAgreement struct {
	IdempotencyKey  string
	AgreementID     string
	Version         int64
	ContentSHA256   string
	ExpectedVersion int64
}

// DeclineAgreement declines a version.
type DeclineAgreement struct {
	IdempotencyKey  string
	AgreementID     string
	Version         int64
	Reason          string
	ExpectedVersion int64
}

// EndAgreement gives notice of an agreement's end.
type EndAgreement struct {
	IdempotencyKey  string
	AgreementID     string
	EndsAt          string
	Reason          string
	ExpectedVersion int64
}

// PlaceOrder places an internal order or its next version. ExpectedVersion is 0 for a new one.
type PlaceOrder struct {
	IdempotencyKey  string
	InternalOrderID string `json:",omitempty"`
	AgreementID     string
	OrderID         string
	Lines           []PlacedLine
	ExpectedVersion int64
}

// PlacedLine is what the internal order takes of line OrderLineID of the external order.
type PlacedLine struct {
	OrderLineID string
	Quantity    string
}

// AcceptOrder accepts a version.
type AcceptOrder struct {
	IdempotencyKey  string
	InternalOrderID string
	Version         int64
	ExpectedVersion int64
}

// DeclineOrder declines a version.
type DeclineOrder struct {
	IdempotencyKey  string
	InternalOrderID string
	Version         int64
	Reason          string
	ExpectedVersion int64
}

// CancelOrder cancels an internal order, or asks the buyer to.
type CancelOrder struct {
	IdempotencyKey  string
	InternalOrderID string
	Reason          string
	ExpectedVersion int64
}

// BindOrder binds the seller's export order.
type BindOrder struct {
	IdempotencyKey  string
	InternalOrderID string
	OrderID         string
	Lines           []BoundLine
	ExpectedVersion int64
}

// BoundLine names the export order's line OrderLineID that is line LineID of the internal order.
type BoundLine struct {
	LineID      string
	OrderLineID string
}

// BindCommitments binds the buyer's purchase commitments.
type BindCommitments struct {
	IdempotencyKey  string
	InternalOrderID string
	CommitmentIDs   []string
	ExpectedVersion int64
}

// StateSettlement states what the company has on the internal order.
type StateSettlement struct {
	IdempotencyKey  string
	InternalOrderID string
	ResultRate      *ConfigRef `json:",omitempty"`
	AgreementRate   *ConfigRef `json:",omitempty"`
	ExpectedVersion int64
}

// ConfigRef is a POL configuration revision (ConfigRef v1): {kind, id, revision}.
type ConfigRef struct {
	Kind     string
	ConfigID string
	Revision int64
}

// AcceptDifference accepts a difference of the settlement.
type AcceptDifference struct {
	IdempotencyKey  string
	InternalOrderID string
	Difference      Difference
	Reason          string
	Until           string
	ExpectedVersion int64
}

// Difference is a difference as the settlement shows it: goods of a line of a document (quantity or amount), or what
// was credited or paid on a document. Quantities are of goods only.
type Difference struct {
	What           string `enum:"goods,credited,paid"`
	Document       string
	LineID         string `json:",omitempty"`
	SellerQuantity string `json:",omitempty"`
	BuyerQuantity  string `json:",omitempty"`
	SellerMinor    string
	BuyerMinor     string
}

// ResendMessage offers a refused message again.
type ResendMessage struct {
	IdempotencyKey  string
	MessageID       string
	ExpectedVersion int64
}

// Command is one of ICO's commands.
type Command interface{ icoCommand() }

func (RegisterCounterpart) icoCommand() {}
func (CloseCounterpart) icoCommand()    {}
func (ProposeAgreement) icoCommand()    {}
func (SignAgreement) icoCommand()       {}
func (DeclineAgreement) icoCommand()    {}
func (EndAgreement) icoCommand()        {}
func (PlaceOrder) icoCommand()          {}
func (AcceptOrder) icoCommand()         {}
func (DeclineOrder) icoCommand()        {}
func (CancelOrder) icoCommand()         {}
func (BindOrder) icoCommand()           {}
func (BindCommitments) icoCommand()     {}
func (StateSettlement) icoCommand()     {}
func (AcceptDifference) icoCommand()    {}
func (ResendMessage) icoCommand()       {}

// Receipt is the closed success answer of a command. ObjectID is the counterpart company, the agreement, the internal
// order (of a settlement too) or the message; Status its state, of a settlement the settlement's. A command answered
// from a stored result is Replayed.
type Receipt struct {
	ActionID   string
	ObjectID   string
	RowVersion int64
	Status     string
	Replayed   bool
}

// Commands is ICO's command entry point. Errors are *kernel.Rejection for refusals.
type Commands interface {
	RegisterCounterpart(ctx context.Context, cmd RegisterCounterpart) (Receipt, error)
	CloseCounterpart(ctx context.Context, cmd CloseCounterpart) (Receipt, error)
	ProposeAgreement(ctx context.Context, cmd ProposeAgreement) (Receipt, error)
	SignAgreement(ctx context.Context, cmd SignAgreement) (Receipt, error)
	DeclineAgreement(ctx context.Context, cmd DeclineAgreement) (Receipt, error)
	EndAgreement(ctx context.Context, cmd EndAgreement) (Receipt, error)
	PlaceOrder(ctx context.Context, cmd PlaceOrder) (Receipt, error)
	AcceptOrder(ctx context.Context, cmd AcceptOrder) (Receipt, error)
	DeclineOrder(ctx context.Context, cmd DeclineOrder) (Receipt, error)
	CancelOrder(ctx context.Context, cmd CancelOrder) (Receipt, error)
	BindOrder(ctx context.Context, cmd BindOrder) (Receipt, error)
	BindCommitments(ctx context.Context, cmd BindCommitments) (Receipt, error)
	StateSettlement(ctx context.Context, cmd StateSettlement) (Receipt, error)
	AcceptDifference(ctx context.Context, cmd AcceptDifference) (Receipt, error)
	ResendMessage(ctx context.Context, cmd ResendMessage) (Receipt, error)
}

// Queries is ICO's audited read side. Without company data scope an object is NOT_FOUND and a list empty.
type Queries interface {
	GetCounterpart(ctx context.Context, counterpartCompanyID string) (CounterpartView, error)
	GetAgreement(ctx context.Context, agreementID string) (AgreementView, error)
	GetOrder(ctx context.Context, internalOrderID string) (InternalOrderView, error)
	// GetPlacement returns what an internal order can take of the buyer's export order now (internal_order.placement).
	GetPlacement(ctx context.Context, q PlacementQuery) (PlacementView, error)
	GetSettlement(ctx context.Context, internalOrderID string) (SettlementView, error)
	GetMessage(ctx context.Context, messageID string) (MessageView, error)
	// GetGroupMargin needs ico.group_margin, as GetOrderGroupMargin, which answers the buyer for its external order.
	GetGroupMargin(ctx context.Context, internalOrderID string) (GroupMarginView, error)
	GetOrderGroupMargin(ctx context.Context, orderID string) (GroupMarginView, error)
	// AuditPage returns a page of ICO's audit trail, most recently recorded first (ico.audit).
	AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error)
}

// Auditor records a request an inbound adapter refused before it became a command.
type Auditor interface {
	AuditRejected(ctx context.Context, command, objectID, code string) error
}

// Reconciliation is what became of a command whose answer the caller lost.
type Reconciliation struct {
	State    kernel.ReconcileState
	ActionID string
	ObjectID string
	Receipt  *Receipt
}

// Reconciler recovers from an unknown outcome without executing anything. Reconciling needs ico.read, not the
// command's own permission.
type Reconciler interface {
	Reconcile(ctx context.Context, cmd Command) (Reconciliation, error)
}

// timestamp reads a UTC timestamp of the contract.
func timestamp(s string) (time.Time, bool) {
	t, err := kernel.ParseTimestamp(s)
	return kernel.Instant(t), err == nil
}

// Time is a timestamp of a validated command as an instant.
func Time(s string) time.Time {
	t, _ := timestamp(s)
	return t
}
