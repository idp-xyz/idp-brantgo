// Package api is STL's published contract (business settlement). S5 unit A6 (WBS S5-12a) builds its
// first aggregate, CustomerCredit: credit limits, credit reservations and credit decisions (tactical
// model STL-AGG-CustomerCredit; SM-STL-CREDIT-LIMIT, SM-STL-CREDIT-RESERVATION,
// SM-STL-CREDIT-DECISION; STL-INV-004, STL-INV-005; Context Map R57 CreditGuard v1; S5 plan D-4 to
// D-7, owner decision E-2). Settlements, funds, applications and order accounts follow (B2a, B2b).
// Python V0.50 has no STL: every rule here comes from the design, not from Python vectors.
//
//	credit_limit.request     human or AI (sales clerk): asks for a limit version of a customer in the
//	                         credit policy's currency, from one or both accepted sources (internal
//	                         assessment, Sinosure buyer limit; the lower of both when both), each
//	                         with its evidence, valid from–until. The Sinosure amount may name the
//	                         insured buyer limit it rests on (S8-01, creditinsurance.go): one of the
//	                         customer in the same currency, in force when the credit limit starts, for
//	                         no more than the insurer approved and no longer than it is valid
//	                         (REFERENCE_INVALID, FX_SCOPE_MISMATCH, INVALID_STATE, INVALID_KNOWN_VALUE).
//	credit_limit.publish     human only (credit manager): publishes or rejects a requested limit. The
//	                         approver's tier — the highest credit_policy tier whose level is one of
//	                         the approver's role templates (D-6) — covers the requested amount; above
//	                         the top tier two distinct top-tier approvers publish; the approver is not
//	                         the requester and not a sales clerk (CREDIT_DECISION_NOT_AUTHORIZED). Each
//	                         approval checks the insured buyer limit again.
//	credit.reserve           human, AI or system (sales clerk within the limit, D-7; credit officer):
//	                         reserves the credit portion of an order revision — the scheduled amounts
//	                         due after shipment or invoice, except document-controlled stages the
//	                         policy treats as secured (D-5) — when the customer's exposure (open
//	                         receivables + Σ max(0, live reservation − receivables formed for its
//	                         order), D-4) plus the portion stays within the limit in force and no
//	                         receivable is overdue beyond the policy's tolerance (STL-INV-004).
//	                         Otherwise a credit decision opens and commits (status decision_opened,
//	                         reasons CREDIT_LIMIT_EXCEEDED, CREDIT_OVERDUE_EXCEEDED), and nothing is
//	                         reserved; a released decision of the same binding lets the next
//	                         credit.reserve succeed within its validity. The order revision is TRD's
//	                         current one or, for an active order, one an amendment pending approval
//	                         or approved proposes (TRD OrderSnapshotFact.Proposed; S5 D-9), with that
//	                         revision's stages; any other binding is REFERENCE_STALE.
//	credit_exception.decide  human only (credit officer within its tier, credit manager): releases or
//	                         rejects an open decision; tiers as for limits, applied to the decision's
//	                         cover amount (STL-INV-005).
//	credit.release           human, AI or system: releases a reserved reservation before its order
//	                         is activated (or once it expired); a consumed one only by the system when
//	                         its order ends (PL-13) or a later order revision supersedes it (S5R-D08;
//	                         every release records its cause). A person's or agent's release reads TRD's order
//	                         state inside the transaction, after the reservation row is locked
//	                         (brant_trd.order_state_v1): an order active at the reservation's revision
//	                         or a later one keeps it (INVALID_STATE), also when its activation
//	                         committed while the release waited for the row.
//	credit.consume           system only: marks a reserved reservation consumed when its order was
//	                         activated (PL-12), for the order binding it was reserved for; with
//	                         carried_from it carries an earlier revision's reservation over to an
//	                         amended revision (S5R-D08, the consumer of OrderAmended).
//
// Request members in snake_case: credit_limit.request {request_id, party_id, currency {kind, id,
// revision}, sources [{source, amount, evidence_ids, insured_limit_id}], valid_from, valid_until, credit_policy
// {kind, id, revision}, reason}; credit_limit.publish {request_id, expected_version, decision ("publish" |
// "reject"), credit_policy, reason}; credit.reserve {reservation_id, order_id, order_revision,
// order_hash, credit_policy, fx_rate, exposure_fx_rates [fx_rate refs]}; credit_exception.decide
// {decision_id, expected_version, decision ("release" | "reject"), credit_policy, reason};
// credit.release {reservation_id, expected_version, reason, cause}; credit.consume {reservation_id,
// order_id, order_revision, order_hash, activated_at, carried_from}.
package api

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Source is STL's event source.
const Source = "idp-brant.stl"

// Contract names STL's command contract, the envelope's contract member on the command routes
// POST /api/brant/v1/stl/commands/<command>.
const Contract = "brant.settlement/0.1.0"

// Commands, reads, permissions and events (command catalog V0.1 STL rows, event catalog V0.1).
const (
	CommandRequestLimit    = "credit_limit.request"
	CommandPublishLimit    = "credit_limit.publish"
	CommandReserve         = "credit.reserve"
	CommandDecideException = "credit_exception.decide"
	CommandRelease         = "credit.release"
	CommandConsume         = "credit.consume"

	// Reads: a customer's credit, a reservation, a decision, and the audit trail.
	CommandGetCredit      = "customer_credit.get"
	CommandGetReservation = "credit_reservation.get"
	CommandGetDecision    = "credit_decision.get"
	CommandAudit          = "stl.audit"
	PermissionRead        = "stl.read"
	PermissionAudit       = "stl.audit"

	EventCreditLimitRequested      = "idp-brant.stl.credit_limit_requested.v1"
	EventCreditLimitPublished      = "idp-brant.stl.credit_limit_published.v1"
	EventCreditReserved            = "idp-brant.stl.credit_reserved.v1"
	EventCreditDecisionOpened      = "idp-brant.stl.credit_decision_opened.v1"
	EventCreditExceptionDecided    = "idp-brant.stl.credit_exception_decided.v1"
	EventCreditReservationReleased = "idp-brant.stl.credit_reservation_released.v1"
	EventCreditReservationConsumed = "idp-brant.stl.credit_reservation_consumed.v1"

	// Sources of a credit limit (POL credit_policy limit_sources, ADR-BR-016); a version from both
	// takes the lower amount and records SourceLowerOfBoth.
	SourceInternalAssessment = "internal_assessment"
	SourceSinosureBuyerLimit = "sinosure_buyer_limit"
	SourceLowerOfBoth        = "lower_of_both"

	// Decisions of credit_limit.publish and credit_exception.decide.
	DecisionPublish = "publish"
	DecisionRelease = "release"
	DecisionReject  = "reject"

	// States of a limit request (SM-STL-CREDIT-LIMIT).
	RequestRequested = "requested"
	RequestPublished = "published"
	RequestRejected  = "rejected"

	// States of a reservation (SM-STL-CREDIT-RESERVATION). StateExpired is derived when read: a
	// reserved reservation at or after its expiry.
	ReservationReserved = "reserved"
	ReservationConsumed = "consumed"
	ReservationReleased = "released"
	StateExpired        = "expired"

	// States of a decision (SM-STL-CREDIT-DECISION); expired is derived (StateExpired).
	DecisionOpen     = "open"
	DecisionReleased = "released"
	DecisionRejected = "rejected"

	// StatusDecisionOpened is credit.reserve's status when it opened (or found open) a decision
	// instead of reserving.
	StatusDecisionOpened = "decision_opened"

	// Bases of a reservation. BasisCarriedOver: the system carried an earlier order revision's
	// reservation over to an amended revision at its credit portion, no larger (S5R-D08).
	BasisWithinLimit      = "within_limit"
	BasisCreditDecision   = "credit_decision"
	BasisDocumentsSecured = "documents_secured"
	BasisCarriedOver      = "carried_over"

	// Why a reservation was released (S5R-D08): a person or agent abandoned it before its order was
	// activated, or it had expired; the system released it at its order's end (PL-13) or because a
	// later order revision superseded it. Releases before S5R-D08 show none.
	CauseAbandoned  = "abandoned"
	CauseExpired    = "expired"
	CauseOrderEnded = "order_ended"
	CauseSuperseded = "superseded"

	// POL configuration kinds STL names.
	KindCreditPolicy = "credit_policy"
	KindCurrency     = "currency"
	KindFXRate       = "fx_rate"

	MaxEvidence = 20
	MaxReason   = 1000
	maxVersion  = 2147483647

	// MaxExposureRates bounds credit.reserve's exposure_fx_rates (S5R-D22): one per currency.
	MaxExposureRates = 10
)

// ConfigRef is a POL configuration revision (ConfigRef v1): {kind, id, revision}.
type ConfigRef struct {
	Kind     string
	ConfigID string
	Revision int64
}

// LimitSource is one source of a requested limit: Source (internal_assessment or
// sinosure_buyer_limit), Amount in the limit currency (a decimal with at most its minor units, as
// kernel.ParseAmount reads it) and the EVD sources it rests on. InsuredLimitID names the insured buyer
// limit a sinosure_buyer_limit rests on (S8-01), "" for none; left out of the request hash while empty, so
// earlier requests replay unchanged.
type LimitSource struct {
	Source         string
	Amount         string
	EvidenceIDs    []string
	InsuredLimitID string `json:",omitempty"`
}

// RequestCreditLimit asks for limit request RequestID of customer PartyID: an amount in Currency (a
// POL currency revision, which must be the credit policy's currency) from Sources, valid from
// ValidFrom until ValidUntil (contract timestamps), under CreditPolicy, for Reason.
type RequestCreditLimit struct {
	IdempotencyKey string
	RequestID      string
	PartyID        string
	Currency       ConfigRef
	Sources        []LimitSource
	ValidFrom      string
	ValidUntil     string
	CreditPolicy   ConfigRef
	Reason         string
}

// PublishCreditLimit publishes (Decision "publish") or rejects ("reject") limit request RequestID at
// ExpectedVersion under CreditPolicy, for Reason. Human only.
type PublishCreditLimit struct {
	IdempotencyKey  string
	RequestID       string
	ExpectedVersion int64
	Decision        string
	CreditPolicy    ConfigRef
	Reason          string
}

// ReserveCredit reserves credit for order OrderID at OrderRevision and OrderHash (TRD's current
// revision, draft or active) as reservation ReservationID under CreditPolicy. FXRate names the POL
// fx_rate revision of purpose credit that converts the order currency into the policy's currency;
// it is required when the two differ (FX_SCOPE_MISMATCH otherwise). ExposureFXRates name, one per
// currency, the fx_rate revisions of purpose credit that convert the customer's receivables in other
// currencies than the policy's — an opening receivable's, another order's — into it for the exposure
// (S5R-D22; FXRate converts those in the order currency); a receivable in a currency none converts
// is FX_SCOPE_MISMATCH at /args/exposure_fx_rates. Left out of the request hash while empty, so
// earlier requests replay unchanged.
type ReserveCredit struct {
	IdempotencyKey  string
	ReservationID   string
	OrderID         string
	OrderRevision   int64
	OrderHash       string
	CreditPolicy    ConfigRef
	FXRate          *ConfigRef
	ExposureFXRates []ConfigRef `json:",omitempty"`
}

// DecideCreditException releases (Decision "release") or rejects ("reject") credit decision
// DecisionID at ExpectedVersion under CreditPolicy, for Reason. Human only.
type DecideCreditException struct {
	IdempotencyKey  string
	DecisionID      string
	ExpectedVersion int64
	Decision        string
	CreditPolicy    ConfigRef
	Reason          string
}

// ReleaseCredit releases reservation ReservationID at ExpectedVersion for Reason. Cause says why
// (S5R-D08): STL's consumers state order_ended or superseded; empty, a person's or agent's release is
// abandoned, or expired when the reservation had expired, and the system's order_ended. Left out of
// the request hash while empty, so earlier requests replay unchanged.
type ReleaseCredit struct {
	IdempotencyKey  string
	ReservationID   string
	ExpectedVersion int64
	Reason          string
	Cause           string `json:",omitempty"`
}

// ConsumeCredit marks reservation ReservationID consumed by the activation of order OrderID at
// OrderRevision and OrderHash at ActivatedAt (the OrderActivated event's instant). System only.
//
// With CarriedFrom (S5R-D08) it carries that reservation — of an earlier revision of the order — over
// to the amended revision OrderRevision at the revision's credit portion, which is no larger: it
// writes reservation ReservationID consumed at ActivatedAt (the instant the amendment took effect),
// basis carried_over, without a limit check. Left out of the request hash while empty.
type ConsumeCredit struct {
	IdempotencyKey string
	ReservationID  string
	OrderID        string
	OrderRevision  int64
	OrderHash      string
	ActivatedAt    string
	CarriedFrom    string `json:",omitempty"`
}

// Command is one of STL's commands.
type Command interface{ stlCommand() }

func (RequestCreditLimit) stlCommand()    {}
func (PublishCreditLimit) stlCommand()    {}
func (ReserveCredit) stlCommand()         {}
func (DecideCreditException) stlCommand() {}
func (ReleaseCredit) stlCommand()         {}
func (ConsumeCredit) stlCommand()         {}

func schema(path string) error { return kernel.Reject(kernel.CodeSchemaInvalid, path, "") }

// Reason reports whether s is a reason: 1 to MaxReason characters of valid UTF-8, not only white
// space, without control characters.
func Reason(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= MaxReason && utf8.ValidString(s) && strings.TrimSpace(s) != "" &&
		strings.IndexFunc(s, unicode.IsControl) < 0
}

// Validate checks the form of the reference, at path, and that it is of kind.
func (r ConfigRef) Validate(kind, path string) error {
	switch {
	case r.Kind != kind:
		return schema(path + "/kind")
	case !kernel.ValidIdentifier(r.ConfigID):
		return schema(path + "/id")
	case !versionOK(r.Revision):
		return schema(path + "/revision")
	}
	return nil
}

func versionOK(v int64) bool { return v >= 1 && v <= maxVersion }

func hash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func amount(s string) bool {
	d, err := kernel.ParseDecimal(s, kernel.DecimalFormat{IntDigits: kernel.MaxMinorDigits - 4, Scale: 4})
	return err == nil && d.Sign() >= 0
}

// Validate checks the closed contract: identifiers, one or two distinct sources, each with a
// non-negative amount and 1 to 20 distinct evidence IDs, an interval that ends after it starts, the
// references and a reason.
func (c RequestCreditLimit) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.RequestID):
		return schema("/args/request_id")
	case !kernel.ValidIdentifier(c.PartyID):
		return schema("/args/party_id")
	}
	if err := c.Currency.Validate(KindCurrency, "/args/currency"); err != nil {
		return err
	}
	if len(c.Sources) < 1 || len(c.Sources) > 2 {
		return schema("/args/sources")
	}
	for i, s := range c.Sources {
		p := "/args/sources/" + strconv.Itoa(i)
		switch {
		case s.Source != SourceInternalAssessment && s.Source != SourceSinosureBuyerLimit:
			return schema(p + "/source")
		case i == 1 && s.Source == c.Sources[0].Source:
			return schema(p + "/source")
		case !amount(s.Amount):
			return schema(p + "/amount")
		case len(s.EvidenceIDs) < 1 || len(s.EvidenceIDs) > MaxEvidence:
			return schema(p + "/evidence_ids")
		case s.InsuredLimitID != "" && (s.Source != SourceSinosureBuyerLimit || !kernel.ValidIdentifier(s.InsuredLimitID)):
			return schema(p + "/insured_limit_id")
		}
		for j, e := range s.EvidenceIDs {
			if !kernel.ValidIdentifier(e) || indexOf(s.EvidenceIDs, e) != j {
				return schema(p + "/evidence_ids/" + strconv.Itoa(j))
			}
		}
	}
	from, err := kernel.ParseTimestamp(c.ValidFrom)
	if err != nil {
		return schema("/args/valid_from")
	}
	until, err := kernel.ParseTimestamp(c.ValidUntil)
	if err != nil || !until.After(from) {
		return schema("/args/valid_until")
	}
	if err = c.CreditPolicy.Validate(KindCreditPolicy, "/args/credit_policy"); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

// Validate checks the closed contract.
func (c PublishCreditLimit) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.RequestID):
		return schema("/args/request_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case c.Decision != DecisionPublish && c.Decision != DecisionReject:
		return schema("/args/decision")
	}
	if err := c.CreditPolicy.Validate(KindCreditPolicy, "/args/credit_policy"); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c ReserveCredit) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ReservationID):
		return schema("/args/reservation_id")
	case !kernel.ValidIdentifier(c.OrderID):
		return schema("/args/order_id")
	case !versionOK(c.OrderRevision):
		return schema("/args/order_revision")
	case !hash(c.OrderHash):
		return schema("/args/order_hash")
	}
	if err := c.CreditPolicy.Validate(KindCreditPolicy, "/args/credit_policy"); err != nil {
		return err
	}
	if c.FXRate != nil {
		if err := c.FXRate.Validate(KindFXRate, "/args/fx_rate"); err != nil {
			return err
		}
	}
	if len(c.ExposureFXRates) > MaxExposureRates {
		return schema("/args/exposure_fx_rates")
	}
	for i, r := range c.ExposureFXRates {
		path := "/args/exposure_fx_rates/" + strconv.Itoa(i)
		if err := r.Validate(KindFXRate, path); err != nil {
			return err
		}
		if c.FXRate != nil && c.FXRate.ConfigID == r.ConfigID {
			return schema(path + "/id")
		}
		for _, x := range c.ExposureFXRates[:i] {
			if x.ConfigID == r.ConfigID {
				return schema(path + "/id")
			}
		}
	}
	return nil
}

// Validate checks the closed contract.
func (c DecideCreditException) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.DecisionID):
		return schema("/args/decision_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case c.Decision != DecisionRelease && c.Decision != DecisionReject:
		return schema("/args/decision")
	}
	if err := c.CreditPolicy.Validate(KindCreditPolicy, "/args/credit_policy"); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c ReleaseCredit) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ReservationID):
		return schema("/args/reservation_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case !Reason(c.Reason):
		return schema("/args/reason")
	case c.Cause != "" && c.Cause != CauseAbandoned && c.Cause != CauseExpired && c.Cause != CauseOrderEnded && c.Cause != CauseSuperseded:
		return schema("/args/cause")
	}
	return nil
}

// Validate checks the closed contract.
func (c ConsumeCredit) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ReservationID):
		return schema("/args/reservation_id")
	case c.CarriedFrom != "" && (!kernel.ValidIdentifier(c.CarriedFrom) || c.CarriedFrom == c.ReservationID):
		return schema("/args/carried_from")
	case !kernel.ValidIdentifier(c.OrderID):
		return schema("/args/order_id")
	case !versionOK(c.OrderRevision):
		return schema("/args/order_revision")
	case !hash(c.OrderHash):
		return schema("/args/order_hash")
	}
	if _, err := kernel.ParseTimestamp(c.ActivatedAt); err != nil {
		return schema("/args/activated_at")
	}
	return nil
}

// Receipt is the closed success answer of a command.
type Receipt struct {
	ActionID   string
	ObjectID   string
	RowVersion int64
	Status     string
	Replayed   bool
}

// LimitReceipt is the answer of credit_limit.request and credit_limit.publish: the receipt
// (ObjectID the request ID, RowVersion its version, Status its state), the customer, the amount
// and currency, how many approvals it has and needs (0 until a publish decides), and the limit
// version a publication created.
type LimitReceipt struct {
	Receipt
	PartyID           string
	Currency          string
	AmountMinor       string
	Approvals         int
	RequiredApprovals int
	LimitVersion      int64
}

// ReservationReceipt is the answer of credit.reserve, credit.release and credit.consume. For a
// reservation, ObjectID is its ID, RowVersion its version and Status its state; when credit.reserve
// opened (or found open) a decision instead, ObjectID is the decision's ID, RowVersion its version
// and Status decision_opened, with the decision's Reasons. The amounts: the order's credit portion
// and secured amount in the order currency, and, in the limit currency, the limit in force, the
// exposure before this portion and the excess over the limit.
type ReservationReceipt struct {
	Receipt
	PartyID       string
	ReservationID string
	DecisionID    string
	OrderID       string
	OrderRevision int64
	OrderHash     string
	Currency      string
	PortionMinor  string
	SecuredMinor  string
	Basis         string
	Reasons       []string
	LimitCurrency string
	LimitMinor    string
	ExposureMinor string
	ExcessMinor   string
	ExpiresAt     time.Time
}

// DecisionReceipt is the answer of credit_exception.decide: the receipt (ObjectID the decision ID,
// RowVersion its version, Status open — one of two approvals recorded — released or rejected) and
// its approvals.
type DecisionReceipt struct {
	Receipt
	PartyID           string
	Approvals         int
	RequiredApprovals int
	ExpiresAt         time.Time
}

// ApprovalView is one approval of a limit request or a decision: the approver, the policy tier it
// approved with and when.
type ApprovalView struct {
	Approver   kernel.ActorRef
	Level      string
	MaxMinor   string
	Epoch      int64
	ApprovedAt time.Time
}

// LimitSourceView is one source of a limit request; InsuredLimitID is the insured buyer limit it names (S8-01).
type LimitSourceView struct {
	Source         string `enum:"internal_assessment,sinosure_buyer_limit"`
	AmountMinor    string
	EvidenceIDs    []string
	InsuredLimitID string
}

// LimitRequestView is a limit request as the reads show it.
type LimitRequestView struct {
	RequestID      string
	Status         string `enum:"requested,published,rejected"`
	Version        int64
	Currency       string
	AmountMinor    string
	Sources        []LimitSourceView
	ValidFrom      time.Time
	ValidUntil     time.Time
	CreditPolicy   ConfigRef
	PolicyHash     string
	Reason         string
	RequestedBy    kernel.ActorRef
	RequestedAt    time.Time
	Approvals      []ApprovalView
	DecidedBy      kernel.ActorRef
	DecidedAt      time.Time
	DecisionReason string
	LimitVersion   int64
}

// LimitVersionView is a published limit version: immutable once published. InsuredLimitID is the insured buyer limit it
// rests on, if any (S8-01).
type LimitVersionView struct {
	Version        int64
	RequestID      string
	Currency       string
	AmountMinor    string
	Source         string `enum:"internal_assessment,sinosure_buyer_limit,lower_of_both"`
	InsuredLimitID string
	ValidFrom      time.Time
	ValidUntil     time.Time
	InForce        bool
	PublishedBy    kernel.ActorRef
	PublishedAt    time.Time
}

// ReservationView is a reservation as the reads show it. State is its state now: expired for a
// reserved reservation at or after its expiry, otherwise Status.
type ReservationView struct {
	ReservationID string
	PartyID       string
	OrderID       string
	OrderRevision int64
	OrderHash     string
	Status        string `enum:"reserved,consumed,released"`
	State         string `enum:"reserved,consumed,released,expired"`
	Version       int64
	Currency      string
	PortionMinor  string
	SecuredMinor  string
	LimitCurrency string
	ExposureMinor string
	FXRate        *ConfigRef
	CreditPolicy  ConfigRef
	Basis         string `enum:"within_limit,credit_decision,documents_secured,carried_over"`
	DecisionID    string
	ExpiresAt     time.Time
	ReservedBy    kernel.ActorRef
	ReservedAt    time.Time
	ConsumedBy    kernel.ActorRef
	ConsumedAt    time.Time
	ActivatedAt   time.Time
	ReleasedBy    kernel.ActorRef
	ReleasedAt    time.Time
	ReleaseReason string
	ReleaseCause  string `enum:"abandoned,expired,order_ended,superseded"` // S5R-D08; empty for releases before it
	CarriedFrom   string // basis carried_over: the earlier revision's reservation it carries over (S5R-D08)
	CheckedAt     time.Time
	// OverShipmentAllowanceMinor is the part of PortionMinor reserved for what the order may ship
	// over its ordered quantities (ADR-BR-EXT-007); empty for a reservation that holds none.
	OverShipmentAllowanceMinor string
	// InsuredLimitID is the insured buyer limit of the credit limit it was reserved under (S8-01): with one, each
	// shipment of the order is judged by CreditInsuranceGuard v1.
	InsuredLimitID string
}

// DecisionView is a credit decision as the reads show it. State is its state now: expired for an
// open or released decision at or after its expiry that no reservation used, otherwise Status.
// CoverMinor is the amount an approver's tier must cover (the excess, or the converted portion
// when a receivable is overdue).
type DecisionView struct {
	DecisionID     string
	PartyID        string
	OrderID        string
	OrderRevision  int64
	OrderHash      string
	Status         string `enum:"open,released,rejected"`
	State          string `enum:"open,released,rejected,expired"`
	Version        int64
	Reasons        []string
	Currency       string
	PortionMinor   string
	LimitCurrency  string
	ConvertedMinor string
	LimitMinor     string
	LimitVersion   int64
	ExposureMinor  string
	ExcessMinor    string
	CoverMinor     string
	OverdueDays    int
	CreditPolicy   ConfigRef
	ExpiresAt      time.Time
	OpenedBy       kernel.ActorRef
	OpenedAt       time.Time
	Approvals      []ApprovalView
	DecidedBy      kernel.ActorRef
	DecidedAt      time.Time
	DecisionReason string
	ReservationID  string
	CheckedAt      time.Time
}

// CustomerCreditView is a customer's credit: the limit version in force now (none: the credit
// policy's default limit applies), every version, the limit requests, reservations and decisions
// the caller sees, and the exposure of the live reservations now in the limit currency (D-4; open
// receivables count from B2b). Receivables in another currency convert only at a credit rate
// (S5R-D22), which a read does not name: when there are some, ExposureMinor is empty and
// UnconvertedCurrencies says which currencies credit.reserve needs exposure_fx_rates for. InsuredLimit is
// where the insured buyer limit stands that the limit in force rests on, absent when it rests on none (S8-01).
type CustomerCreditView struct {
	PartyID               string
	RowVersion            int64
	LimitInForce          *LimitVersionView
	InsuredLimit          *BuyerLimitStandingView
	Versions              []LimitVersionView
	Requests              []LimitRequestView
	Reservations          []ReservationView
	Decisions             []DecisionView
	ExposureCurrency      string
	ExposureMinor         string
	UnconvertedCurrencies []string
	CheckedAt             time.Time
}

// Commands is STL's command entry point. Errors are *kernel.Rejection for refusals. An error that
// is application.ErrCommitUncertain from IDP-Bento-Go means the outcome is unknown: the caller sends
// the same command with the same idempotency key again, or reconciles it.
type Commands interface {
	RequestCreditLimit(ctx context.Context, cmd RequestCreditLimit) (LimitReceipt, error)
	PublishCreditLimit(ctx context.Context, cmd PublishCreditLimit) (LimitReceipt, error)
	ReserveCredit(ctx context.Context, cmd ReserveCredit) (ReservationReceipt, error)
	DecideCreditException(ctx context.Context, cmd DecideCreditException) (DecisionReceipt, error)
	ReleaseCredit(ctx context.Context, cmd ReleaseCredit) (ReservationReceipt, error)
	ConsumeCredit(ctx context.Context, cmd ConsumeCredit) (ReservationReceipt, error)
}

// Queries is STL's audited read side.
type Queries interface {
	// GetCustomerCredit returns a customer's credit, audited as customer_credit.get (stl.read):
	// NOT_FOUND for a customer STL has no credit record of. Requests, reservations and decisions
	// outside the caller's data scope are left out; the exposure counts them all.
	GetCustomerCredit(ctx context.Context, partyID string) (CustomerCreditView, error)
	// GetReservation returns a reservation the caller sees, audited as credit_reservation.get.
	GetReservation(ctx context.Context, reservationID string) (ReservationView, error)
	// GetDecision returns a decision the caller sees, audited as credit_decision.get.
	GetDecision(ctx context.Context, decisionID string) (DecisionView, error)
	// Audit returns STL's audit trail (stl.audit).
	Audit(ctx context.Context) ([]kernel.AuditEntry, error)
	// AuditPage returns a page of that trail, most recently recorded first.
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

// Reconciler recovers from an unknown outcome without executing anything (contract 06, 动作对账).
// Reconciling needs stl.read, not the command's own permission.
type Reconciler interface {
	Reconcile(ctx context.Context, cmd Command) (Reconciliation, error)
}
