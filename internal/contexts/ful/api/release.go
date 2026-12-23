package api

import (
	"context"
	"regexp"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The commercial release (S5 unit C1, WBS S5-07; tactical model FUL-AGG-CommercialRelease,
// SM-FUL-RELEASE, FUL-INV-002; WF-07, ES-10, SC-08, BT13; S5 decision D-11). One release root per
// shipment and scope — shipment (the actual shipment) or documents (the original bill of lading or
// the telex release) — records the decision of every evaluation, the payment-condition exceptions
// and its consumption.
//
//	commercial_release.evaluate       human or AI (documentation; S5R-D29: no system actor — B0 has no
//	                                  system re-evaluation): in FUL's transaction, with
//	                                  the shipment, the order's fulfilment root and the release locked,
//	                                  runs every guard in context code order — CNX TradeComplianceGuard
//	                                  on the order revision the shipment binds and, when its conclusion
//	                                  says a licence is required, ExportLicenseGuard on the shipment's
//	                                  lines; PTY PartyScreeningGuard on the order's parties; PUR
//	                                  SupplierDeliveryGuard; QLT QualityReleaseGuard; STL
//	                                  PaymentConditionGuard for the scope and the shipment; TRD
//	                                  OrderGuard; then FUL's
//	                                  own quantity rules — and records granted, binding what each guard
//	                                  answered, or blocked with the first unmet guard, its code and why.
//	                                  Both are committed outcomes, and both say how every guard answered
//	                                  (EvaluationView.Gates). A consumed release is INVALID_STATE.
//	commercial_release.grant_exception human only (credit manager, exclusive): grants a blocked release
//	                                  whose only unmet guard is the payment condition, in this
//	                                  transaction, for one unpaid stage: bound to the order revision,
//	                                  the shipment, the scope, the stage, the currency and the shortfall
//	                                  in minor units STL states now, until valid_until. S8-01: so is a
//	                                  stage no letter of credit covers at the shipment (missing, not
//	                                  accepted, late or insufficient), as money that is short; a
//	                                  presentation that is missing, late or refused, or has a
//	                                  discrepancy open, never. Quality,
//	                                  screening, trade compliance, licence, delivery and order guards are
//	                                  never excepted: their own code refuses the exception. S5R-D28: the
//	                                  credit manager is independent of the release's evaluators
//	                                  (INDEPENDENT_REVIEW_REQUIRED); S5R-D09: valid_until is at most the
//	                                  decision_validity_days of the POL credit_policy revision the
//	                                  exception names (credit_policy, in force now; FUL's 90 days stay
//	                                  the hard cap when the policy allows more).
//	document_release.record           human only (documentation): records the release of the original
//	                                  bill of lading or a telex release of a confirmed shipment, with
//	                                  evidence. It needs a granted documents release and re-runs every
//	                                  guard in its own transaction; it consumes the release. Since S5-08
//	                                  it is recorded on the issued bill of lading record of the
//	                                  shipment's document set (SHIPMENT_DOCUMENTS_UNRECONCILED without
//	                                  one), which the consumption names (ConsumptionView.BillOfLading).
//	                                  S8-01: where a letter of credit or documents against payment pay
//	                                  for the documents, they are released to the bank unpaid; a telex
//	                                  release, which hands over the goods without them, waits for the
//	                                  payment (COMMERCIAL_RELEASE_BLOCKED at /args/release_kind). A
//	                                  bill of lading issued again after it was presented waits until
//	                                  that version is presented (at /args/shipment_id).
//
// shipment.confirm needs a granted shipment release, re-runs every guard and consumes it. A refused
// confirmation or document release leaves the release as it was.
//
// The documents release of a confirmed shipment (owner decision 2026-11-12, S5 unit C1b): evaluate,
// grant_exception and document_release.record judge money on the order's current revision and the
// goods as confirmed. They ask STL's PaymentConditionGuard (documents scope) on the revision and hash
// TRD shows now, do not ask PUR or QLT again nor FUL-INV-001 but reuse what the shipment release the
// confirmation consumed bound (ReleaseBindings.Confirmation names it; the guard evidence entry
// ful.shipment_confirmation pins the confirming transaction's evidence), and ask TRD's OrderGuard on
// the current binding: an active order or one ended by order.close or order.close_remainder serves;
// a cancelled one is ORDER_NOT_ACTIVE (not reachable: an order with a confirmed shipment cannot be
// cancelled); REFERENCE_STALE means TRD moved on during the transaction (evaluate again). An
// exception of such a release binds the current revision (ExceptionView.Order). The bindings' order
// and payment_condition, the guard evidence and the events' payment_order_revision say which
// revision the payment condition was judged on.
//
// A block that appears after the confirmation still stops it (owner decision 2026-11-12 ~23:05, S5
// unit C1c): before STL, CNX's TradeComplianceGuard is asked again on the order revision the goods
// left under and, when the order moved on, on its current revision — TRADE_COMPLIANCE_NOT_CLEAR only
// when compliance concluded the revision blocked (reopened and decided blocked, or the amended
// revision decided blocked); an expired conclusion, a newer programme list version or a check
// reopened but not concluded is no block, the confirmation's clear conclusion stands — and PTY's
// PartyScreeningGuard on every party the shipment screened: anything but clear is
// PARTY_SCREENING_NOT_CLEAR, as at the confirmation. Neither is ever excepted. The answers are
// ReleaseBindings.Rechecked; the guard evidence names them (GuardTradeCompliance for the revision the
// goods left under, GuardTradeComplianceCurrent for the current one, "screening:<party>").
//
// Request members in snake_case: commercial_release.evaluate {shipment_id, scope};
// commercial_release.grant_exception {shipment_id, scope, expected_version, stage_id, currency,
// shortfall_minor, valid_until, reason, evidence_ids, credit_policy {kind: "credit_policy", id,
// revision}} (credit_policy since S5R-D09); document_release.record {shipment_id, expected_version,
// release_kind, evidence_ids}.

// Commands, reads, scopes, states and events of the commercial release.
const (
	CommandEvaluateRelease        = "commercial_release.evaluate"
	CommandGrantReleaseException  = "commercial_release.grant_exception"
	CommandRecordDocumentRelease  = "document_release.record"
	CommandGetRelease             = "commercial_release.get"
	CommandListShipmentReleases   = "commercial_release.list"
	EventCommercialReleaseGranted = "idp-brant.ful.commercial_release_granted.v1"
	EventDocumentsReleased        = "idp-brant.ful.documents_released.v1"

	// Scopes of a release (ReleaseScope).
	ScopeShipment  = "shipment"
	ScopeDocuments = "documents"

	// States of a release (SM-FUL-RELEASE).
	ReleaseBlocked  = "blocked"
	ReleaseGranted  = "granted"
	ReleaseConsumed = "consumed"

	// Verdicts of a release gate (ReleaseGate).
	GatePassed   = "passed"
	GateRefused  = "refused"
	GateNotAsked = "not_asked"

	// How the documents were released.
	ReleaseOriginalBL   = "original_bl"
	ReleaseTelexRelease = "telex_release"

	// GuardFulfilment names FUL's own quantity rules among a release's guards (FUL-INV-001,
	// FUL-INV-003 and the release consumption).
	GuardFulfilment = "ful.fulfilment"

	// MaxExceptionDays bounds an exception's validity whatever the credit policy says: the hard cap
	// S5R-D09 keeps for a policy whose decision_validity_days is out of the ordinary.
	MaxExceptionDays = 90

	// KindCreditPolicy is the POL kind an exception's validity is bounded by (S5R-D09, R49).
	KindCreditPolicy = "credit_policy"
)

var minorPattern = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

// EvaluateRelease evaluates the release of shipment ShipmentID for Scope. Human or AI (S5R-D29).
type EvaluateRelease struct {
	IdempotencyKey string
	ShipmentID     string
	Scope          string
}

// GrantReleaseException grants the blocked release of shipment ShipmentID for Scope at
// ExpectedVersion by an exception for payment stage StageID, short ShortfallMinor (integer minor
// units of Currency, as STL's PaymentConditionGuard states them), until ValidUntil (a UTC timestamp,
// at most the decision_validity_days of CreditPolicy ahead and never more than MaxExceptionDays), for
// Reason, citing EvidenceIDs. CreditPolicy names the POL credit_policy revision in force for the
// company whose decision validity bounds the exception (S5R-D09; required — JSON omitempty only so
// that the request hash of an exception granted before S5R stays what it was). Human only.
type GrantReleaseException struct {
	IdempotencyKey  string
	ShipmentID      string
	Scope           string
	ExpectedVersion int64
	StageID         string
	Currency        string
	ShortfallMinor  string
	ValidUntil      string
	Reason          string
	EvidenceIDs     []string
	CreditPolicy    *ConfigRef `json:",omitempty"`
}

// RecordDocumentRelease records the release of the documents of confirmed shipment ShipmentID by
// ReleaseKind (original_bl or telex_release) on its documents release at ExpectedVersion, citing
// EvidenceIDs (1 to MaxEvidence EVD sources: the B/L release or the telex release message). Human
// only.
type RecordDocumentRelease struct {
	IdempotencyKey  string
	ShipmentID      string
	ExpectedVersion int64
	ReleaseKind     string
	EvidenceIDs     []string
}

func (EvaluateRelease) fulCommand()       {}
func (GrantReleaseException) fulCommand() {}
func (RecordDocumentRelease) fulCommand() {}

func releaseScope(s string) error {
	if s != ScopeShipment && s != ScopeDocuments {
		return schema("/args/scope")
	}
	return nil
}

// Validate checks the closed contract.
func (c EvaluateRelease) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	return releaseScope(c.Scope)
}

// Validate checks the closed contract: a known scope, a stage, a currency code, a positive integer
// shortfall in minor units, a UTC timestamp, a reason and the evidence.
func (c GrantReleaseException) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	if err := releaseScope(c.Scope); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case !kernel.ValidIdentifier(c.StageID):
		return schema("/args/stage_id")
	case !currencyPattern.MatchString(c.Currency):
		return schema("/args/currency")
	case !minorPattern.MatchString(c.ShortfallMinor):
		return schema("/args/shortfall_minor")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	if _, err := kernel.ParseTimestamp(c.ValidUntil); err != nil {
		return schema("/args/valid_until")
	}
	if err := evidence(c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return err
	}
	if c.CreditPolicy == nil {
		return schema("/args/credit_policy")
	}
	return c.CreditPolicy.validate(KindCreditPolicy, "/args/credit_policy")
}

// Validate checks the closed contract: a known release kind and 1 to MaxEvidence sources.
func (c RecordDocumentRelease) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case c.ReleaseKind != ReleaseOriginalBL && c.ReleaseKind != ReleaseTelexRelease:
		return schema("/args/release_kind")
	case len(c.EvidenceIDs) == 0:
		return schema("/args/evidence_ids")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids")
}

// ReleaseReceipt answers every release command: the receipt (ObjectID the release, Status its
// state), the shipment and scope, and for an evaluation that blocked it the first unmet guard, its
// code and why.
type ReleaseReceipt struct {
	Receipt
	ReleaseID  string
	ShipmentID string
	Scope      string
	Guard      string
	Code       string
	Reason     string
}

// ComplianceBinding is the trade compliance conclusion a release saw (TradeComplianceRef).
type ComplianceBinding struct {
	Status             string    `json:"status"`
	CheckID            string    `json:"check_id"`
	DecisionID         string    `json:"decision_id"`
	LicenseRequired    bool      `json:"license_required"`
	RegulationID       string    `json:"regulation_id"`
	RegulationRevision int64     `json:"regulation_revision"`
	ValidUntil         time.Time `json:"valid_until"`
}

// LicenseBinding is the export licence allocation a release saw (LicenseAllocationRef).
type LicenseBinding struct {
	Status       string `json:"status"`
	LicenseID    string `json:"license_id"`
	AllocationID string `json:"allocation_id"`
	LinesHash    string `json:"lines_hash"`
	Quantity     string `json:"quantity"`
	Unit         string `json:"unit"`
}

// ScreeningBinding is a party screening a release saw (ScreeningRef).
type ScreeningBinding struct {
	PartyID       string `json:"party_id"`
	Status        string `json:"status"`
	ScreeningID   string `json:"screening_id"`
	PartyRevision int64  `json:"party_revision"`
}

// DeliveryBinding is a supplier delivery line a release saw at the version the shipment binds.
type DeliveryBinding struct {
	DeliveryID      string `json:"delivery_id"`
	LineID          string `json:"line_id"`
	Version         int64  `json:"version"`
	Status          string `json:"status"`
	VerifiedVersion int64  `json:"verified_version"`
	Verified        string `json:"verified_quantity"`
}

// QualityBinding is a quality release a release saw (QualityReleaseRef).
type QualityBinding struct {
	ReleaseID  string    `json:"release_id"`
	Status     string    `json:"status"`
	Released   string    `json:"released_quantity"`
	ValidUntil time.Time `json:"valid_until"`
}

// PaymentBinding is the payment condition a release saw for its scope (PaymentConditionRef), Reason STL's for a blocked one:
// amounts in minor units of Currency, the first unpaid stage when blocked, and the exception that
// covered it. Where a stage is paid by letter of credit or against documents (S8-01), SecuredMinor is
// what of RequiredMinor is not applied and stands on them, and LetterOfCreditIDs and PresentationIDs
// name STL's letters of credit and presentations the answer rests on; absent otherwise.
type PaymentBinding struct {
	Scope             string   `json:"scope" enum:"shipment,documents"`
	Status            string   `json:"status" enum:"satisfied,blocked"`
	Reason            string   `json:"reason" enum:"no_account,revision_mismatch,stage_unpaid,letter_of_credit_missing,letter_of_credit_not_accepted,letter_of_credit_late,letter_of_credit_insufficient,presentation_missing,presentation_late,presentation_refused,discrepancy_open"`
	OrderRevision     int64    `json:"order_revision"`
	OrderHash         string   `json:"order_hash"`
	Currency          string   `json:"currency"`
	RequiredMinor     string   `json:"required_minor"`
	AppliedMinor      string   `json:"applied_minor"`
	StageID           string   `json:"stage_id"`
	ShortfallMinor    string   `json:"shortfall_minor"`
	ExceptionSeq      int64    `json:"exception_seq"`
	SecuredMinor      string   `json:"secured_minor,omitempty"`
	LetterOfCreditIDs []string `json:"letter_of_credit_ids,omitempty"`
	PresentationIDs   []string `json:"presentation_ids,omitempty"`
}

// OrderBindingSeen is the order as TRD's OrderGuard answered.
type OrderBindingSeen struct {
	OrderID       string `json:"order_id"`
	OrderRevision int64  `json:"order_revision"`
	OrderHash     string `json:"order_hash"`
	Status        string `json:"status"`
}

// ConfirmationBinding names the shipment confirmation whose verdicts a documents release of a
// confirmed shipment reused (S5 C1b): the shipment release the confirmation consumed, its version,
// the evaluation whose bindings the goods' guards repeat, the SHA-256 of the confirming transaction's
// guard evidence, when it was consumed, the order revision the goods left under, the guards whose
// confirmation verdict it relies on (Reused) and, since S5 C1c, the guards it asked again
// (Rechecked: cnx.trade_compliance_guard.v1 for a block, pty.party_screening_guard.v1 for clear).
// Evaluations before C1c list pty.party_screening_guard.v1 under Reused and have no Rechecked.
type ConfirmationBinding struct {
	ReleaseID      string    `json:"release_id"`
	ReleaseVersion int64     `json:"release_version"`
	EvaluationSeq  int64     `json:"evaluation_seq"`
	GuardsSHA256   string    `json:"guards_sha256"`
	ConfirmedAt    time.Time `json:"confirmed_at"`
	OrderRevision  int64     `json:"order_revision"`
	Reused         []string  `json:"reused"`
	Rechecked      []string  `json:"rechecked,omitempty"`
}

// RecheckedCompliance is what CNX's TradeComplianceGuard answered for one order revision when the
// documents release of a confirmed shipment asked again (S5 C1c); Blocked is true for a blocked
// conclusion, the only answer that refuses the release.
type RecheckedCompliance struct {
	OrderRevision      int64     `json:"order_revision"`
	OrderHash          string    `json:"order_hash"`
	Status             string    `json:"status"`
	Reason             string    `json:"reason"`
	CheckID            string    `json:"check_id"`
	DecisionID         string    `json:"decision_id"`
	LicenseRequired    bool      `json:"license_required"`
	RegulationID       string    `json:"regulation_id"`
	RegulationRevision int64     `json:"regulation_revision"`
	ValidUntil         time.Time `json:"valid_until"`
	Blocked            bool      `json:"blocked"`
}

// RecheckedScreening is what PTY's PartyScreeningGuard answered for one party when the documents
// release of a confirmed shipment asked again (S5 C1c); anything but status clear refuses it.
type RecheckedScreening struct {
	PartyID       string `json:"party_id"`
	Status        string `json:"status"`
	Reason        string `json:"reason"`
	ScreeningID   string `json:"screening_id"`
	PartyRevision int64  `json:"party_revision"`
}

// RecheckBinding is what the documents release of a confirmed shipment asked again (S5 C1c): CNX for
// the revision the goods left under, then the current revision when later; PTY for every party in
// party ID order.
type RecheckBinding struct {
	TradeCompliance []RecheckedCompliance `json:"trade_compliance"`
	Screenings      []RecheckedScreening  `json:"screenings"`
}

// ReleaseBindings is what an evaluation bound of each guard it ran; a guard it did not reach is
// absent (nil or empty). With Confirmation (the documents release of a confirmed shipment, S5 C1b)
// the goods' bindings are the ones the confirmation reused, Order is the order's current binding
// the payment condition and the order were judged on, and Rechecked (S5 C1c) what CNX and PTY
// answered when asked again.
type ReleaseBindings struct {
	TradeCompliance *ComplianceBinding   `json:"trade_compliance,omitempty"`
	ExportLicense   *LicenseBinding      `json:"export_license,omitempty"`
	Screenings      []ScreeningBinding   `json:"screenings"`
	Deliveries      []DeliveryBinding    `json:"supplier_deliveries"`
	QualityReleases []QualityBinding     `json:"quality_releases"`
	Payment         *PaymentBinding      `json:"payment_condition,omitempty"`
	Order           *OrderBindingSeen    `json:"order,omitempty"`
	Confirmation    *ConfirmationBinding `json:"confirmation,omitempty"`
	Rechecked       *RecheckBinding      `json:"rechecked,omitempty"`
}

// ReleaseGate is how one guard answered an evaluation: passed, refused with the code and the reason of
// its first refusal, or not_asked, because it does not apply: the compliance conclusion asks for no
// export licence, the order rests on no insured credit, the guard is asked at the confirmation only
// (stock, the credit for what is shipped over), or the documents of a confirmed shipment keep what the
// confirmation judged of the goods. A payment condition an exception covers is passed; the evaluation's
// ExceptionSeq names the exception.
type ReleaseGate struct {
	Guard   string
	Verdict string `enum:"passed,refused,not_asked"`
	Code    string
	Reason  string
}

// EvaluationView is one evaluation of a release. Guard, Code and Reason are the first unmet guard's;
// Gates are every guard in the order they are judged (absent for an evaluation recorded before they
// were kept), Guards the evidence of what was asked.
type EvaluationView struct {
	Seq            int64
	ReleaseVersion int64
	Outcome        string `enum:"granted,blocked"`
	Guard          string
	Code           string
	Reason         string
	ExceptionSeq   int64
	Gates          []ReleaseGate
	Guards         []GuardEvidence
	GuardsSHA256   string
	Bindings       ReleaseBindings
	EvaluatedBy    kernel.ActorRef
	EvaluatedAt    time.Time
	AuthorityEpoch int64
}

// ExceptionView is a payment-condition exception of a release; Order is the order revision it is
// bound to (the order's current revision for the documents release of a confirmed shipment).
// CreditPolicy, CreditPolicyHash and DecisionValidityDays are the POL credit_policy revision its
// validity was bounded by (S5R-D09; nil and zero for an exception granted before S5R).
type ExceptionView struct {
	Seq                  int64
	ReleaseVersion       int64
	Order                OrderBinding
	StageID              string
	Currency             string
	ShortfallMinor       string
	ValidUntil           time.Time
	CreditPolicy         *ConfigRef
	CreditPolicyHash     string
	DecisionValidityDays int
	Reason               string
	EvidenceIDs          []string
	Guards               []GuardEvidence
	GuardsSHA256         string
	GrantedBy            kernel.ActorRef
	GrantedAt            time.Time
	AuthorityEpoch       int64
}

// ConsumptionView is what consumed a release: shipment.confirm, or document_release.record with
// how the documents were released.
type ConsumptionView struct {
	Command        string
	ReleaseKind    string           `enum:"original_bl,telex_release"`
	BillOfLading   *BillOfLadingRef // the issued B/L record a documents release was recorded on (S5-08)
	EvidenceIDs    []string
	Guards         []GuardEvidence
	GuardsSHA256   string
	ConsumedBy     kernel.ActorRef
	ConsumedAt     time.Time
	AuthorityEpoch int64
}

// ReleaseView is a commercial release as the reads show it.
type ReleaseView struct {
	ReleaseID   string
	ShipmentID  string
	Scope       string `enum:"shipment,documents"`
	Status      string `enum:"blocked,granted,consumed"`
	RowVersion  int64
	Order       OrderBinding
	Evaluations []EvaluationView
	Exceptions  []ExceptionView
	Consumption *ConsumptionView
}

// ShipmentReleases is the releases of a shipment, one per scope at most.
type ShipmentReleases struct {
	ShipmentID string
	Releases   []ReleaseView
}

// ReleaseCommands is FUL's commercial release entry point (errors as for Commands).
type ReleaseCommands interface {
	EvaluateRelease(ctx context.Context, cmd EvaluateRelease) (ReleaseReceipt, error)
	GrantReleaseException(ctx context.Context, cmd GrantReleaseException) (ReleaseReceipt, error)
	RecordDocumentRelease(ctx context.Context, cmd RecordDocumentRelease) (ReleaseReceipt, error)
}

// ReleaseQueries is FUL's audited read side of the commercial release (ful.read).
type ReleaseQueries interface {
	// GetRelease returns a release of a shipment the caller sees, audited as commercial_release.get:
	// NOT_FOUND otherwise.
	GetRelease(ctx context.Context, releaseID string) (ReleaseView, error)
	// ShipmentReleases returns the releases of a shipment the caller sees, audited as
	// commercial_release.list: NOT_FOUND otherwise.
	ShipmentReleases(ctx context.Context, shipmentID string) (ShipmentReleases, error)
}
