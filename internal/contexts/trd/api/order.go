package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Sales orders in draft and their activation (WBS S3-07, the order half of S3-13; tactical model
// TRD-AGG-SalesOrder, SM-TRD-ORDER, SM-TRD-ORDER-REVIEW; TRD-INV-010, 013, 014, 016, 017, 021;
// ADR-BR-004, ADR-BR-013; Python t03_storage prepare_order and activate_order, t03_order_snapshot,
// t03_order_qualification and t04_order_review).
//
//	order.prepare            human or AI: converts the quote's active, unheld formal revision, at its
//	                         business hash, on a valid acceptance that formed the contract, into
//	                         order order_id, a draft. It takes the root's conversion slot full_v1 in the
//	                         same transaction (TRD-INV-010: once per root, kept for good; a second
//	                         preparation is CONVERSION_SLOT_CONFLICT, BC-AT15). The order's commercial
//	                         snapshot copies the revision's sealed commercial document whole, with the
//	                         acceptance it binds; its SHA-256 is the order hash. Nothing is
//	                         recalculated.
//	order.review.request     human or AI: opens review review_id of the draft order at its revision
//	                         and hash; one open review per order.
//	order.review.decide      human, independent of the preparer and the requester
//	                         (REVIEWER_NOT_INDEPENDENT), holding trd.read now: approve, with the
//	                         approval's expires_at (after the decision; the order approval's own
//	                         validity, unrelated to the quote's) and an acknowledgement of each
//	                         upstream risk found now (risk_acknowledgements; ORDER_RISK_UNACKNOWLEDGED
//	                         when one is missing), or reject with a reason.
//	order.approval.revoke    human: approved → revoked, with a reason. New activations on it stop; an
//	                         order it activated stays active, and ActiveOrderRef v1 reports the
//	                         revocation to PUR.
//	order.activate           human: draft → active on approved review review_id (see below).
//	order.cancel             human, draft → cancelled, with a reason and evidence; the slot stays taken.
//	order.close_unfulfilled  human, draft → closed_unfulfilled (the acceptance was invalidated, the
//	                         customer withdrew), with a reason and evidence; the slot stays taken.
//
// Every order command locks the quote root FOR UPDATE first (the conflict key of quotes,
// acceptances and orders, ADR-BR-002; tactical lockOrder) and passes its object control
// (TRD-INV-015), then locks the order FOR UPDATE; each moves the order's row version
// (expected_version, VERSION_CONFLICT), except order.prepare (new) and order.approval.revoke, which
// names the review.
//
// Contract formation decides, never the clock (TRD-INV-017, ADR-BR-013): prepare, decide and activate
// check that the acceptance is valid and arrived before the quote expired (ACCEPTANCE_NOT_VALID,
// ACCEPTANCE_LATE); none compares its own instant with the quote's expires_at, so an order is
// prepared, approved and activated after the quote expired when the contract formed in time (BC-AT13,
// SC-07).
//
// order.activate decides, in one transaction (TRD-INV-014, 016): the order is a draft at
// expected_version and its snapshot is intact (REFERENCE_INVALID); the acceptance is still valid and
// formed; the source revision is still the quote's active, unheld revision at its hash, its slot
// taken by this order, its formal document's bytes intact (FORMAL_DOCUMENT_INTEGRITY_FAILURE), its
// formalization approval not revoked and its reviewer still independent and qualified
// (APPROVAL_REVOKED, INDEPENDENT_REVIEW_REQUIRED, APPROVAL_STALE); the order review is approved,
// unrevoked, unexpired, of the order's revision and hash, by a reviewer still independent and
// qualified (ORDER_APPROVAL_REQUIRED, ORDER_APPROVAL_REVOKED, ORDER_APPROVAL_EXPIRED,
// ORDER_REVIEW_STALE, REVIEWER_NOT_INDEPENDENT); the parties the revision binds are screened clear
// (PTY PartyScreeningGuard v1: PARTY_SCREENING_NOT_CLEAR, TRD-INV-021, TD-AT09); and every upstream
// change since the contract formed — what CAT, CST, INQ, POL and PTY now say of what the revision
// binds, and the sales exchange rate's age — is a Risk the approval acknowledged
// (ORDER_RISK_UNACKNOWLEDGED; ADR-BR-004: a change of cost, configuration or exchange rate is
// acknowledged, not refused).
//
// Two more upstream guards decide the activation since S5 (unit B4; WF-08, ES-11), in context code
// order among the others and each locking its row FOR SHARE until the order commits. Neither is a
// risk: no order approval overrides a refusal.
//
//   - CNX's TradeComplianceGuard v1 (R58, TRD-INV-023), after CAT: a clear, valid trade compliance
//     conclusion covers the order at its revision and hash, else TRADE_COMPLIANCE_NOT_CLEAR. The
//     commit evidence records GuardCNXTradeCompliance (status/reason/check/decision/licence, as CNX
//     names it), the screening regulation revision the conclusion binds and its validity.
//   - STL's CreditGuard v1 (R57, TRD-INV-022), after PTY: when the order's sealed payment plan has a
//     stage due after shipment or after the invoice, a live reservation of the order revision covers
//     the plan's credit portion — the stages among them without documents control; 0 when documents
//     control them all, which STL answers documents_secured (D-5) — else
//     CREDIT_RESERVATION_REQUIRED. The commit evidence records GuardSTLCredit (covered,
//     documents_secured or GuardNotRequired for a plan paid before shipment), the portion and
//     currency asked, and the reservation: its ID, amount, secured amount, basis and, when it was
//     reserved under a credit decision, that decision.
//
// A guard that is not wired (a TRD assembled without it) is named in the commit evidence as
// NotWired and in OrderActivated's unchecked_guards, never as passed; the composed process wires
// both.
//
// Request members in snake_case: order.prepare {order_id, quote_id, business_revision,
// business_hash, acceptance_id}; order.review.request {order_id, expected_version, review_id};
// order.review.decide {order_id, expected_version, review_id, order_hash, decision ("approve" |
// "reject"), expires_at, risk_acknowledgements [{path, code, detail}], reason, evidence};
// order.activate {order_id, expected_version, review_id}; order.approval.revoke {order_id,
// review_id, reason, evidence}; order.cancel and order.close_unfulfilled {order_id,
// expected_version, reason, evidence}.
const (
	CommandPrepareOrder          = "order.prepare"
	CommandPreparePartialOrder   = "order.prepare_partial"
	CommandRequestOrderReview    = "order.review.request"
	CommandDecideOrderReview     = "order.review.decide"
	CommandActivateOrder         = "order.activate"
	CommandRevokeOrderApproval   = "order.approval.revoke"
	CommandCancelOrder           = "order.cancel"
	CommandCloseOrderUnfulfilled = "order.close_unfulfilled"

	// ObjectQuote and ObjectOrder are the object types an AI agent's approval grant names (S4
	// decision D-7, AI-INV-002): order.prepare binds the quote at its business revision,
	// order.review.request the order at its expected version. Human or AI, as the command catalog
	// says; an AI agent only through the AI layer's gateway with a grant used for exactly the call,
	// which TRD's ledger checks whatever the transport (S4 unit F1).
	ObjectQuote = "trd.quote"
	ObjectOrder = "trd.order"

	EventOrderPrepared = "idp-brant.trd.order_prepared.v1"
	// EventOrderReviewRequested is the tactical model's OrderReviewRequested; the event catalog V0.1
	// does not list it yet.
	EventOrderReviewRequested   = "idp-brant.trd.order_review_requested.v1"
	EventOrderReviewDecided     = "idp-brant.trd.order_review_decided.v1"
	EventOrderActivated         = "idp-brant.trd.order_activated.v1"
	EventOrderApprovalRevoked   = "idp-brant.trd.order_approval_revoked.v1"
	EventOrderCancelled         = "idp-brant.trd.order_cancelled.v1"
	EventOrderClosedUnfulfilled = "idp-brant.trd.order_closed_unfulfilled.v1"

	// Order states (SM-TRD-ORDER).
	OrderDraft             = "draft"
	OrderActive            = "active"
	OrderCancelled         = "cancelled"
	OrderClosedUnfulfilled = "closed_unfulfilled"
	OrderClosed            = "closed"

	// Order review states (SM-TRD-ORDER-REVIEW).
	OrderReviewOpen     = "open"
	OrderReviewApproved = "approved"
	OrderReviewRejected = "rejected"
	OrderReviewRevoked  = "revoked"

	// OrderSnapshotContract names an order's commercial snapshot.
	OrderSnapshotContract = "brant.order-commercial-snapshot/0.1.0"

	// The guards of STL and CNX in the commit evidence of order.activate and order.amendment.apply
	// (and, for a TRD assembled without one, in unchecked_guards).
	GuardSTLCredit          = "stl.credit_guard.v1"
	GuardCNXTradeCompliance = "cnx.trade_compliance_guard.v1"

	// What the commit evidence says under a guard's name when the guard was not asked, each for its
	// own reason, never as a pass of the guard:
	//
	// GuardNotRequired: the payment plan has no stage due after shipment or after the invoice, so
	// TRD-INV-022 asks for no reservation.
	// GuardNotIncreased (order.amendment.apply): the amended revision asks no more credit than the
	// revision it amends; it stands on what the order holds (D-9).
	// GuardNotCheckedAtApply (order.amendment.apply): trade compliance is not checked when an
	// amendment is applied — the new order revision has no conclusion yet, CNX opens a pending
	// check for it (PL-14) and FUL's release gate blocks shipment until it is clear (D-9).
	GuardNotRequired       = "not_required"
	GuardNotIncreased      = "not_increased"
	GuardNotCheckedAtApply = "not_checked_at_apply"

	// Commit evidence entries of the two guards beside the entry under the guard's name.
	EvidenceComplianceRegulation  = "trade_compliance_regulation"         // the screening_regulation revision the conclusion binds, "<id>@<revision>"
	EvidenceComplianceValidUntil  = "trade_compliance_valid_until"        // the conclusion's validity
	EvidenceCreditPostShipment    = "credit_post_shipment_minor"          // what the plan has due after shipment or invoice, minor units
	EvidenceCreditPortion         = "credit_portion_minor"                // the credit portion asked of the guard, minor units
	EvidenceCreditCurrency        = "credit_currency"                     // the order currency of the amounts
	EvidenceCreditReservation     = "credit_reservation_id"               // the reservation that covers the portion
	EvidenceCreditReserved        = "credit_reserved_minor"               // its amount
	EvidenceCreditSecured         = "credit_secured_minor"                // its documents-secured amount
	EvidenceCreditBasis           = "credit_basis"                        // within_limit, credit_decision or documents_secured
	EvidenceCreditDecision        = "credit_decision_id"                  // the credit decision (the exception) it was reserved under, "" for none
	EvidenceCreditPreviousPost    = "credit_previous_post_shipment_minor" // order.amendment.apply: the amended revision's
	EvidenceCreditPreviousPortion = "credit_previous_portion_minor"       // order.amendment.apply: the amended revision's

	maxRiskAcknowledgements = 200
	maxRiskText             = 500
)

// Codes of sales orders (error catalog V0.1, rows whose contexts include TRD), with their
// categories. ORDER_NOT_ACTIVE is the catalog's PUR row; TRD's OrderGuard answers it.
const (
	CodeOrderNotDraft            = "ORDER_NOT_DRAFT"             // the order is not a draft
	CodeOrderApprovalRequired    = "ORDER_APPROVAL_REQUIRED"     // no approved, independent and qualified order review
	CodeOrderApprovalRevoked     = "ORDER_APPROVAL_REVOKED"      // the order approval was revoked
	CodeOrderApprovalExpired     = "ORDER_APPROVAL_EXPIRED"      // the order approval lapsed
	CodeOrderReviewExpiryInvalid = "ORDER_REVIEW_EXPIRY_INVALID" // the approval would be valid until no later than its decision
	CodeOrderReviewMismatch      = "ORDER_REVIEW_MISMATCH"       // the decision states another order hash
	CodeOrderReviewStale         = "ORDER_REVIEW_STALE"          // 409: the review is of another order revision or hash
	CodeOrderReviewImmutable     = "ORDER_REVIEW_IMMUTABLE"      // the review ID is taken, or the review was decided or revoked
	CodeReviewerNotIndependent   = "REVIEWER_NOT_INDEPENDENT"    // the reviewer prepared the order or requested the review
	CodeOrderRiskUnacknowledged  = "ORDER_RISK_UNACKNOWLEDGED"   // 409: an upstream risk is not acknowledged by the order approval
	CodeOrderNotActive           = "ORDER_NOT_ACTIVE"            // OrderGuard: the order is not active
)

var orderCodes = map[string]kernel.Category{
	CodeOrderNotDraft:            kernel.CategoryInvalid,
	CodeOrderApprovalRequired:    kernel.CategoryInvalid,
	CodeOrderApprovalRevoked:     kernel.CategoryInvalid,
	CodeOrderApprovalExpired:     kernel.CategoryInvalid,
	CodeOrderReviewExpiryInvalid: kernel.CategoryInvalid,
	CodeOrderReviewMismatch:      kernel.CategoryInvalid,
	CodeOrderReviewStale:         kernel.CategoryConflict,
	CodeOrderReviewImmutable:     kernel.CategoryInvalid,
	CodeReviewerNotIndependent:   kernel.CategoryInvalid,
	CodeOrderRiskUnacknowledged:  kernel.CategoryConflict,
	CodeOrderNotActive:           kernel.CategoryInvalid,
	CodeOpeningOrderDuplicate:    kernel.CategoryConflict,
}

// PrepareOrder converts formal revision BusinessRevision of quote QuoteID, at BusinessHash, accepted
// by acceptance AcceptanceID, into sales order OrderID (Python order.prepare, with the order ID
// named rather than derived and the slot always full_v1). Human or AI; an AI agent with an approval
// grant (D-7, ObjectQuote at BusinessRevision).
type PrepareOrder struct {
	IdempotencyKey   string
	OrderID          string `contract:"required,id"`
	QuoteID          string `contract:"required,id"`
	BusinessRevision int64  `contract:"required"`
	BusinessHash     string `contract:"required,hash"`
	AcceptanceID     string `contract:"required,id" doc:"the verified acceptance"`
	// NotifyPartyRef is the notify party the order binds (S5R-D40; optional, JSON
	// notify_party_ref): an address of the role notify of a confirmed PTY party revision the caller
	// sees, current now (AddressRoleRef v1; REFERENCE_INVALID, REFERENCE_STALE, or
	// INVALID_KNOWN_VALUE for another role, at /args/notify_party_ref). Omitted from the request
	// hash when absent, so a command stored before S5R replays.
	NotifyPartyRef *AddressRoleRef `json:",omitempty" doc:"an address with the role notify; leave out when the party has none"`
}

// RequestOrderReview opens review ReviewID of draft order OrderID (Python order.review.request).
// Human or AI; an AI agent with an approval grant (D-7, ObjectOrder at ExpectedVersion).
type RequestOrderReview struct {
	IdempotencyKey  string
	OrderID         string `contract:"required,id"`
	ExpectedVersion int64  `contract:"required" doc:"the order's row version"`
	ReviewID        string `contract:"required,id"`
}

// RiskAcknowledgement names one upstream risk an approval acknowledges, as the order's reads show
// it: the path in the source revision's commercial document, the owner's code and the owner's
// detail ("" when none).
type RiskAcknowledgement struct {
	Path   string
	Code   string
	Detail string
}

// DecideOrderReview decides review ReviewID of order OrderID (Python order.review.decide).
// OrderHash restates the order's hash. Decision approve needs ExpiresAt (a timestamp) and lists the
// risks it acknowledges (each upstream risk found now, none else); reject needs Reason and takes
// neither. Evidence is optional. Human only.
type DecideOrderReview struct {
	IdempotencyKey       string
	OrderID              string
	ExpectedVersion      int64
	ReviewID             string
	OrderHash            string
	Decision             string
	ExpiresAt            string
	RiskAcknowledgements []RiskAcknowledgement
	Reason               string
	Evidence             []Evidence
}

// ActivateOrder activates draft order OrderID on approved review ReviewID (Python order.activate,
// with the formalization approval read from the revision's commit evidence rather than restated).
// Human only.
//
// The activation gives the order its own formal number (S7-12; POL document type order): the
// number of the sales contract, which is not the number of the quote the order converts. POL
// issues it before TRD's transaction, as the activating human (number.issue, NumberIssue v1,
// Context Map R15), for the order ID as business reference — the reference
// order.document.generate numbers the sales contract document with. One order therefore has one
// number, on the order and on its S/C alike, whichever of the two commands runs first; an
// activation tried again gets the same one; several orders converted from one quote get one each.
//
// POL is asked after the checks of TRD's own rows (who sees the order, the draft at
// expected_version, its source, the formalization approval, the order review) and before the
// upstream guards, which lock rows of other contexts and run in TRD's transaction only with the
// acknowledgement of the risks they find (S7-12 batch 2, review round): an activation refused there
// after POL answered leaves the number with the order ID, and the order's next activation takes it.
//
// The command names no sequence: the company's numbering rule in force for document type order
// numbers the order, and there is no other way (the owner's decision of 2026-12-02) — not the
// quote's number in its place, not the standard template, not a retired rule. An order that has
// its number (its S/C was generated first, or an activation was rolled back or refused by an
// upstream guard after POL answered) keeps it whatever happened to the rule since. A company with no rule in force for orders is
// refused CONFIG_NOT_ACTIVE, and one that has several from before that invariant
// BUSINESS_KEY_CONFLICT, at /args/order_id, each with a reason that says what an administrator
// does (设置 › 单据编号); the order stays a draft and nothing is taken.
type ActivateOrder struct {
	IdempotencyKey  string
	OrderID         string
	ExpectedVersion int64
	ReviewID        string
}

// RevokeOrderApproval revokes the approval of review ReviewID of order OrderID (Python
// order.approval.revoke), with a reason and optional evidence. Human only.
type RevokeOrderApproval struct {
	IdempotencyKey string
	OrderID        string
	ReviewID       string
	Reason         string
	Evidence       []Evidence
}

// CancelOrder cancels draft order OrderID with a reason and evidence. Human only.
type CancelOrder struct {
	IdempotencyKey  string
	OrderID         string
	ExpectedVersion int64
	Reason          string
	Evidence        []Evidence
}

// CloseOrderUnfulfilled closes draft order OrderID unfulfilled with a reason and evidence. Human
// only.
type CloseOrderUnfulfilled struct {
	IdempotencyKey  string
	OrderID         string
	ExpectedVersion int64
	Reason          string
	Evidence        []Evidence
}

// PartialLine is one line of order.prepare_partial and the quantity this order takes of it.
type PartialLine struct {
	LineID   string `contract:"required,id"`
	Quantity string `contract:"required,decimal=quantity,positive"`
}

// PartialCharge is a quote charge this order adds. AmountMinor is exact minor units on the sealed
// tax profile's price basis (the net when exclusive, the gross when inclusive).
type PartialCharge struct {
	ChargeID    string `contract:"required,id"`
	AmountMinor string `contract:"required" doc:"exact minor units on the tax profile's price basis"`
}

// PartialStage is one stated payment amount. Together the stages are the quote's payment plan and
// sum to this order's payable.
type PartialStage struct {
	StageID     string `contract:"required,id"`
	AmountMinor string `contract:"required" doc:"exact minor units of this order's payable"`
}

// PreparePartialOrder places part of a multi_order quote into a draft sales order (TRD-INV-024,
// F-01, BC-D06, SIM-03). Human only: it is not a Q01 capability. Lines are required. Charges and
// PaymentPlan are optional; omitted charges add nothing and an omitted plan is the quote's
// percentages. NotifyPartyRef is omitted from the request hash when absent, as on order.prepare.
type PreparePartialOrder struct {
	IdempotencyKey   string
	OrderID          string        `contract:"required,id"`
	QuoteID          string        `contract:"required,id"`
	BusinessRevision int64         `contract:"required"`
	BusinessHash     string        `contract:"required,hash"`
	AcceptanceID     string        `contract:"required,id" doc:"the verified acceptance, shared by every order of the revision"`
	Lines            []PartialLine `contract:"required,min=1"`
	Charges          []PartialCharge
	PaymentPlan      []PartialStage
	NotifyPartyRef   *AddressRoleRef `json:",omitempty" doc:"an address with the role notify; leave out when the party has none"`
}

// Validate checks the closed contract of order.prepare_partial.
func (c PreparePartialOrder) Validate() error {
	if err := (PrepareOrder{IdempotencyKey: c.IdempotencyKey, OrderID: c.OrderID, QuoteID: c.QuoteID,
		BusinessRevision: c.BusinessRevision, BusinessHash: c.BusinessHash, AcceptanceID: c.AcceptanceID,
		NotifyPartyRef: c.NotifyPartyRef}).Validate(); err != nil {
		return err
	}
	if len(c.Lines) < 1 || len(c.Lines) > MaxLines {
		return schema("/args/lines")
	}
	seen := map[string]bool{}
	for i, l := range c.Lines {
		p := index("/args/lines", i)
		switch {
		case !kernel.ValidIdentifier(l.LineID):
			return schema(p + "/line_id")
		case seen[l.LineID]:
			return kernel.Reject(kernel.CodeDuplicateLineID, p+"/line_id", "")
		case !decimal(l.Quantity, kernel.QuantityFormat, true):
			return schema(p + "/quantity")
		}
		seen[l.LineID] = true
	}
	if len(c.Charges) > MaxCharges {
		return schema("/args/charges")
	}
	seenCharge := map[string]bool{}
	for i, ch := range c.Charges {
		p := index("/args/charges", i)
		if !kernel.ValidIdentifier(ch.ChargeID) || seenCharge[ch.ChargeID] {
			return schema(p + "/charge_id")
		}
		seenCharge[ch.ChargeID] = true
		if _, err := kernel.ParseMinor(kernel.MustCurrency("USD", 2), ch.AmountMinor); err != nil || ch.AmountMinor == "0" {
			return schema(p + "/amount_minor")
		}
	}
	if len(c.PaymentPlan) > maxPaymentStages {
		return schema("/args/payment_plan")
	}
	seenStage := map[string]bool{}
	for i, s := range c.PaymentPlan {
		p := index("/args/payment_plan", i)
		if !kernel.ValidIdentifier(s.StageID) || seenStage[s.StageID] {
			return schema(p + "/stage_id")
		}
		seenStage[s.StageID] = true
		if _, err := kernel.ParseMinor(kernel.MustCurrency("USD", 2), s.AmountMinor); err != nil || s.AmountMinor == "0" {
			return schema(p + "/amount_minor")
		}
	}
	return nil
}

func (c PrepareOrder) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.OrderID):
		return schema("/args/order_id")
	case !kernel.ValidIdentifier(c.QuoteID):
		return schema("/args/quote_id")
	}
	if err := positive(c.BusinessRevision, "/args/business_revision"); err != nil {
		return err
	}
	switch {
	case !hash64.MatchString(c.BusinessHash):
		return schema("/args/business_hash")
	case !kernel.ValidIdentifier(c.AcceptanceID):
		return schema("/args/acceptance_id")
	}
	return notifyRef(c.NotifyPartyRef, "/args/notify_party_ref")
}

// notifyRef checks the form of an optional notify party reference (S5R-D40).
func notifyRef(a *AddressRoleRef, path string) error {
	if a == nil {
		return nil
	}
	if err := idVersion(a.PartyID, a.PartyRevision, path, "/party_id", "/party_revision"); err != nil {
		return err
	}
	if !kernel.ValidIdentifier(a.AddressID) {
		return schema(path + "/address_id")
	}
	return nil
}

func orderHead(key, id string, expected int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(id):
		return schema("/args/order_id")
	}
	return positive(expected, "/args/expected_version")
}

// Validate checks the closed contract.
func (c RequestOrderReview) Validate() error {
	if err := orderHead(c.IdempotencyKey, c.OrderID, c.ExpectedVersion); err != nil {
		return err
	}
	if !kernel.ValidIdentifier(c.ReviewID) {
		return schema("/args/review_id")
	}
	return nil
}

// Validate checks the closed contract: approve with a UTC expires_at and at most 200 distinct risk
// acknowledgements; reject with a reason and neither.
func (c DecideOrderReview) Validate() error {
	if err := orderHead(c.IdempotencyKey, c.OrderID, c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case !kernel.ValidIdentifier(c.ReviewID):
		return schema("/args/review_id")
	case !hash64.MatchString(c.OrderHash):
		return schema("/args/order_hash")
	}
	switch c.Decision {
	case DecisionApprove:
		if _, err := kernel.ParseTimestamp(c.ExpiresAt); err != nil {
			return schema("/args/expires_at")
		}
		if c.Reason != "" && !text(c.Reason, maxText) {
			return schema("/args/reason")
		}
	case DecisionReject:
		switch {
		case c.ExpiresAt != "":
			return schema("/args/expires_at")
		case len(c.RiskAcknowledgements) > 0:
			return schema("/args/risk_acknowledgements")
		case !text(c.Reason, maxText):
			return schema("/args/reason")
		}
	default:
		return schema("/args/decision")
	}
	if err := acknowledgements(c.RiskAcknowledgements); err != nil {
		return err
	}
	if len(c.Evidence) > 0 {
		return evidence(c.Evidence, "/args/evidence")
	}
	return nil
}

// acknowledgements checks an approval's risk acknowledgements: at most 200, each once.
func acknowledgements(rs []RiskAcknowledgement) error {
	if len(rs) > maxRiskAcknowledgements {
		return schema("/args/risk_acknowledgements")
	}
	seen := map[RiskAcknowledgement]bool{}
	for i, r := range rs {
		p := index("/args/risk_acknowledgements", i)
		switch {
		case !text(r.Path, maxRiskText) || r.Path[0] != '/':
			return schema(p + "/path")
		case !kernel.ValidIdentifier(r.Code):
			return schema(p + "/code")
		case r.Detail != "" && !text(r.Detail, maxRiskText):
			return schema(p + "/detail")
		case seen[r]:
			return schema(p)
		}
		seen[r] = true
	}
	return nil
}

// Validate checks the closed contract.
func (c ActivateOrder) Validate() error {
	if err := orderHead(c.IdempotencyKey, c.OrderID, c.ExpectedVersion); err != nil {
		return err
	}
	if !kernel.ValidIdentifier(c.ReviewID) {
		return schema("/args/review_id")
	}
	return nil
}

// Validate checks the closed contract: a reason of 1–2000 characters, not only white space and
// without control characters, and 0–200 evidence entries.
func (c RevokeOrderApproval) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.OrderID):
		return schema("/args/order_id")
	case !kernel.ValidIdentifier(c.ReviewID):
		return schema("/args/review_id")
	case !reasonText(c.Reason, maxText):
		return schema("/args/reason")
	}
	if len(c.Evidence) > 0 {
		return evidence(c.Evidence, "/args/evidence")
	}
	return nil
}

// Validate checks the closed contract.
func (c CancelOrder) Validate() error {
	return orderEnd(c.IdempotencyKey, c.OrderID, c.ExpectedVersion, c.Reason, c.Evidence)
}

// Validate checks the closed contract.
func (c CloseOrderUnfulfilled) Validate() error {
	return orderEnd(c.IdempotencyKey, c.OrderID, c.ExpectedVersion, c.Reason, c.Evidence)
}

func orderEnd(key, id string, expected int64, reason string, proofs []Evidence) error {
	if err := orderHead(key, id, expected); err != nil {
		return err
	}
	if !reasonText(reason, maxText) {
		return schema("/args/reason")
	}
	return evidence(proofs, "/args/evidence")
}

func (PrepareOrder) trdCommand()          {}
func (PreparePartialOrder) trdCommand()   {}
func (RequestOrderReview) trdCommand()    {}
func (DecideOrderReview) trdCommand()     {}
func (ActivateOrder) trdCommand()         {}
func (RevokeOrderApproval) trdCommand()   {}
func (CancelOrder) trdCommand()           {}
func (CloseOrderUnfulfilled) trdCommand() {}

// OrderReceipt is the answer of every order command: the receipt (ObjectID the order ID, RowVersion
// the order's row version, Status the order's state — or, for order.review.request,
// order.review.decide and order.approval.revoke, the review's) and what the order binds: the quote
// revision and business hash, the acceptance, the order revision and hash, the order's state, and
// the review the command acted on (review commands and activation) with its state. A replay
// rebuilds it from the stored order.
type OrderReceipt struct {
	Receipt
	QuoteID          string
	BusinessRevision int64
	BusinessHash     string
	AcceptanceID     string
	OrderRevision    int64
	OrderHash        string
	OrderStatus      string
	ReviewID         string
	ReviewStatus     string
}

// Risk is an upstream change found when an order is checked, reviewed or activated (ADR-BR-004):
// where in the source revision's commercial document the changed fact is bound (Path), the owner's
// verdict (Code) and the owner's own pointer (Detail, such as CST's /sources/<id>; "" when none). An
// approval acknowledges a risk by all three (RiskAcknowledgement).
type Risk struct {
	Path   string
	Code   string
	Detail string
}

// OrderView is a sales order as the reads show it: what it binds, its snapshot (revision 1, the exact
// bytes SnapshotHash covers), its current revision and order hash (CurrentRevision holds the
// document of a revision after the first, "" at revision 1), its state and row version, who
// prepared it, its reviews, the commit evidence of its activation, its closure as a draft, and, once
// active (WBS S3-15), its later revisions, amendments, their commit evidence and how it ended.
// DocumentProfile is the document profile the order took from its quote when it was prepared
// (generic or apparel; ADR-BR-EXT-003), which never changes.
//
// An order shows two numbers (S7-12):
//
//   - OrderNumber is the order's own formal number, the number of the sales contract (POL document
//     type order). The order takes it when it is activated, or earlier when its sales contract
//     document is generated first; every S/C among Documents carries the same one. It is empty for
//     a draft that has neither been activated nor had its S/C generated, and for an order that was
//     activated before orders were numbered and has no S/C: such an order keeps none.
//   - QuoteNumber is the number of the formal quote document the order converts, bound when the
//     order is prepared, with BusinessRevision, BusinessHash and DocumentSHA256. Several orders
//     converted from one quote share it. Number is the same value under the name it had before the
//     order had a number of its own; it stays for the readers that have it, and a new reader takes
//     QuoteNumber.
//
// An opening order (opening.go) has Origin OriginOpening and says in Opening what it is the remainder of;
// it converts no quote, so QuoteID and every member of the quote and the acceptance are absent. Any other
// order has neither.
type OrderView struct {
	OrderID           string
	OrderNumber       string
	Origin            string `enum:"opening"`
	Opening           *OpeningView
	DocumentProfile   string `enum:"generic,apparel"`
	QuoteID           string
	BusinessRevision  int64 `json:",omitzero"`
	BusinessHash      string
	QuoteNumber       string
	Number            string
	DocumentSHA256    string
	AcceptanceID      string
	AcceptanceVersion int64 `json:",omitzero"`
	ArrivalAt         time.Time
	ArrivalBasis      string `enum:"channel_server,import_record,verification"`
	QuoteExpiresAt    time.Time
	Slot              string
	OrderRevision     int64
	OrderHash         string
	Snapshot          string
	SnapshotHash      string
	CurrentRevision   string
	Status            string `enum:"draft,active,cancelled,closed_unfulfilled,closed"`
	RowVersion        int64
	PreparedBy        kernel.ActorRef
	PreparedAt        time.Time
	ActivatedReviewID string
	Reviews           []OrderReviewView
	Commits           []OrderCommitView
	Closure           *OrderClosureView
	Revisions         []OrderRevisionView
	Amendments        []OrderAmendmentView
	AmendmentCommits  []OrderCommitView
	End               *OrderEndView
	Documents         []OrderDocumentView   // the S/C and PI of its revisions (orderdoc.go)
	RiskRecords       []OrderRiskRecordView // what denied cost sources left on the active order (WF-03, D-9)
}

// OrderRiskRecordView is a risk recorded on an active order after it became active: CST denied a
// source of the cost snapshot its activation names (cause cost_source_denied, code
// COST_SOURCE_DENIED). The contract formed, so the record blocks nothing (S4 decision D-9,
// ADR-BR-013); OrderRevision and OrderRowVersion are the order as the record found it.
type OrderRiskRecordView struct {
	RiskID          string
	Cause           string `enum:"cost_source_denied"`
	Code            string
	OrderRevision   int64
	OrderRowVersion int64
	CostSnapshotID  string
	CostSourceID    string
	AttestationID   string
	EventID         string
	RegisteredBy    kernel.ActorRef
	RegisteredAt    time.Time
}

// OrderReviewView is an order review. DecisionState is its state as of the read: pending (open),
// approved, expired (approved, at or after ExpiresAt), rejected or revoked (Python A42).
type OrderReviewView struct {
	ReviewID      string
	OrderRevision int64
	OrderHash     string
	Status        string `enum:"open,approved,rejected,revoked"`
	DecisionState string `enum:"pending,approved,expired,rejected,revoked"`
	RequestedBy   kernel.ActorRef
	RequestedAt   time.Time
	DecidedBy     kernel.ActorRef
	DecidedAt     time.Time
	ExpiresAt     time.Time
	Reason        string
	Evidence      []Evidence
	Acknowledged  []Risk
	RevokedBy     kernel.ActorRef
	RevokedAt     time.Time
	RevokeReason  string
	Activated     bool // the review activated the order
}

// OrderCommitView is the commit evidence of an activation: a summary and the SHA-256 of its entries,
// which are shown whole.
type OrderCommitView struct {
	IdempotencyKey string
	OrderRevision  int64
	OrderHash      string
	ReviewID       string
	ApprovalID     string
	CostSnapshotID string
	AuthorityEpoch int64
	ControlEpoch   int64
	RowVersion     int64
	CommittedBy    kernel.ActorRef
	CommittedAt    time.Time
	Entries        map[string]string
	EntriesSHA256  string
}

// OrderClosureView is how a draft order ended.
type OrderClosureView struct {
	Status     string `enum:"cancelled,closed_unfulfilled"`
	ClosedBy   kernel.ActorRef
	ClosedAt   time.Time
	Reason     string
	Evidence   []Evidence
	RowVersion int64
}

// OrderCheck says what order.activate would decide now on review ReviewID ("" for no review),
// without changing anything: the upstream risks found now (what an approval acknowledges, one by
// one), the risks the review's approval does not acknowledge, and Code and Path, the first refusal
// activation would give ("" when it would activate), with Reason when the refusal states one.
// CheckedAt is the instant.
//
// The refusals are the command's, from the functions the command decides with, in its order: what
// TRD's transaction judges, and then the order's number (S7-12) — POL is asked what number.issue
// would answer for the order now (NumberIssue v1's check; nothing is issued), so an order whose
// company has no numbering rule in force for orders, several, or a rule that is exhausted is not
// Activatable, with POL's code and reason at /args/order_id. What it does not say is whether the
// caller may run order.activate or issue numbers: those are the command's authorizations.
type OrderCheck struct {
	OrderID        string
	Status         string `enum:"draft,active,cancelled,closed_unfulfilled,closed"`
	RowVersion     int64
	OrderHash      string
	ReviewID       string
	Risks          []Risk
	Unacknowledged []Risk
	Unchecked      []string // guards this TRD was assembled without (GuardSTLCredit, GuardCNXTradeCompliance); none in the composed process
	Activatable    bool
	Code           string
	Path           string
	Reason         string
	CheckedAt      time.Time
}

// OrderCommands is the command entry point of sales orders. Errors are as Commands describes them.
type OrderCommands interface {
	PrepareOrder(ctx context.Context, cmd PrepareOrder) (OrderReceipt, error)
	PreparePartialOrder(ctx context.Context, cmd PreparePartialOrder) (OrderReceipt, error)
	RecordOpeningOrder(ctx context.Context, cmd RecordOpeningOrder) (OrderReceipt, error)
	DecideOpeningOrder(ctx context.Context, cmd DecideOpeningOrder) (OrderReceipt, error)
	RequestOrderReview(ctx context.Context, cmd RequestOrderReview) (OrderReceipt, error)
	DecideOrderReview(ctx context.Context, cmd DecideOrderReview) (OrderReceipt, error)
	ActivateOrder(ctx context.Context, cmd ActivateOrder) (OrderReceipt, error)
	RevokeOrderApproval(ctx context.Context, cmd RevokeOrderApproval) (OrderReceipt, error)
	CancelOrder(ctx context.Context, cmd CancelOrder) (OrderReceipt, error)
	CloseOrderUnfulfilled(ctx context.Context, cmd CloseOrderUnfulfilled) (OrderReceipt, error)
}

// OrderQueries is the audited read side of sales orders.
type OrderQueries interface {
	// GetOrder returns an order of a quote the caller sees, audited as order.get (trd.read):
	// NOT_FOUND otherwise; an order whose snapshot is not intact is REFERENCE_INVALID.
	GetOrder(ctx context.Context, orderID string) (OrderView, error)
	// CheckOrder runs, in a read transaction, the checks order.activate makes in its own on review
	// reviewID ("": the order's source and upstream risks only), audited as order.check
	// (trd.read). A refusal of the check is its answer, not an error.
	CheckOrder(ctx context.Context, orderID, reviewID string) (OrderCheck, error)
	OrderDocumentQueries
	OrderSnapshotQueries
}
