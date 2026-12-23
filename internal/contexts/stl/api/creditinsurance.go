package api

import (
	"context"
	"time"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Short-term export credit insurance (短期出口信用保险, WBS S8-01, CN-M06; tactical model STL-AGG-CreditInsurancePolicy,
// STL-AGG-InsuredBuyerLimit, STL-AGG-InsuranceDeclaration, SM-STL-INSURANCE-DECLARATION; STL-INV-024, STL-INV-025; Context
// Map R30, R45; humanOnlyCommands; role templates credit_officer and credit_manager): the company's policy with an
// insurer, the limit the insurer approved for a buyer under it, and whether what left under that limit was declared. A
// credit limit rests on a buyer limit when credit_limit.request names it (api.go), and CreditInsuranceGuard v2
// (insuranceguard.go) judges each shipment that leaves on such credit. The insurance of the cargo is FUL's, not this.
//
//	credit_insurance.record_policy       human only (credit officer): the terms of policy PolicyID. At expected_version 0
//	                                     a new policy; at its version new terms, for a reason, such as a renewal. Terms
//	                                     apply from effective_from, by default from when they are recorded or, if later,
//	                                     from valid_from; never earlier (INVALID_KNOWN_VALUE): what left before stays
//	                                     as it was judged. The policy number, the insurer and the currency never change
//	                                     (INVALID_STATE); a number belongs to one policy (BUSINESS_KEY_CONFLICT).
//	credit_insurance.end_policy          human only (credit manager): the insurer ended the policy from ended_from on,
//	                                     which may be earlier than now, on a day terms of it are valid (INVALID_KNOWN_VALUE).
//	                                     A renewal recorded ahead ends with it. New terms put it back in force.
//	credit_insurance.record_buyer_limit  human only (credit officer): the terms of buyer limit InsuredLimitID, as for a
//	                                     policy, for one customer under a policy that is neither ended nor expired
//	                                     (INVALID_STATE). The policy, the customer and the currency never change. One
//	                                     limit of a customer, policy and currency is for a payment mode
//	                                     (BUSINESS_KEY_CONFLICT names it). A lower amount changes no credit limit:
//	                                     CreditInsuranceGuard v2 judges by it when goods leave.
//	credit_insurance.end_buyer_limit     human only (credit manager): the insurer revoked the limit, or reduced it to
//	                                     nothing, from ended_from on, with its notice as evidence.
//	insurance_declaration.open           system only (the consumer of FUL's ShipmentConfirmed): the shipment left on
//	                                     credit under a buyer limit and is to be declared.
//	insurance_declaration.record         human only (credit officer): the shipment was declared, late or not: on a day from
//	                                     its shipment to today, under the insurer's number, for an amount in the order's
//	                                     currency. The amount is not compared with what the shipment left on credit; the
//	                                     read shows both.
//	insurance_declaration.correct        human only (credit officer): states it anew, for a reason.
//	insurance_declaration.dismiss        human only (credit manager), never who recorded the terms of the buyer limit it
//	                                     left under (INDEPENDENT_REVIEW_REQUIRED): an open one is not to be declared, for a
//	                                     reason; final.
//
// A policy and a buyer limit are, at an instant, not yet valid, in force, ended (by the insurer) or expired, by the terms
// or the end that applies then. A declaration is open, overdue from the day after its last day on, declared or dismissed.
// Days are of the company's time zone when the shipment confirmation came in.
//
// Reads (stl.read): credit_insurance_policy.list and .get, insured_buyer_limit.list and .get, for every reader of the
// company as customer_credit.get shows its limits; insurance_declaration.list and .get within the caller's data scope: a
// declaration belongs to whom its buyer limit belongs, who recorded that first.
//
// The premium is a charge (charge.record). Reporting that a buyer did not pay (报损) and claiming (索赔) are not part of
// this: a declaration only shows by when non-payment is reported. When goods leave, the periods of the policy and the
// limit, the longest term, the payment modes and the amount are judged (CreditInsuranceGuard v2); the conditions and the
// maximum liability are for people to read, and nothing is judged by them. NOT VERIFIED: no insurer and no policy wording
// has confirmed these rules, and nothing is sent to an insurer.
//
// Request members: credit_insurance.record_policy {policy_id, expected_version, policy_number, insurer {party_id | name},
// currency {kind, id, revision}, valid_from, valid_until, commercial_percent, political_percent, maximum_liability,
// declare_within_days, report_within_days, effective_from, reason, evidence_ids}; .end_policy {policy_id,
// expected_version, ended_from, reason, evidence_ids}; .record_buyer_limit {insured_limit_id, expected_version, policy_id,
// party_id, currency, approved_amount, max_term_days, payment_modes, valid_from, valid_until, approval_number, conditions,
// effective_from, reason, evidence_ids}; .end_buyer_limit {insured_limit_id, expected_version, ended_from, reason,
// evidence_ids}; insurance_declaration.open {shipment_id}; .record {shipment_id, expected_version, declared_on,
// declaration_number, amount, evidence_ids}; .correct {the same, reason}; .dismiss {shipment_id, expected_version, reason,
// evidence_ids}. Events (source idp-brant.stl): aggregate CreditInsurancePolicy: credit_insurance_policy_recorded.v1
// {policy_id, policy_version, effective_from}, credit_insurance_policy_ended.v1 {policy_id, policy_version, ended_from};
// aggregate InsuredBuyerLimit: insured_buyer_limit_recorded.v1 {insured_limit_id, limit_version, policy_id, party_id,
// effective_from}, insured_buyer_limit_ended.v1 {insured_limit_id, limit_version, policy_id, party_id, ended_from};
// aggregate InsuranceDeclaration: insurance_declaration_opened.v1 {shipment_id, order_id, insured_limit_id, policy_id,
// declare_by}, insurance_declaration_recorded.v1 and _corrected.v1 {shipment_id, order_id, declaration_number,
// declared_on}, insurance_declaration_dismissed.v1 {shipment_id, order_id}.
const (
	CommandRecordInsurancePolicy = "credit_insurance.record_policy"
	CommandEndInsurancePolicy    = "credit_insurance.end_policy"
	CommandRecordBuyerLimit      = "credit_insurance.record_buyer_limit"
	CommandEndBuyerLimit         = "credit_insurance.end_buyer_limit"
	CommandOpenDeclaration       = "insurance_declaration.open"
	CommandRecordDeclaration     = "insurance_declaration.record"
	CommandCorrectDeclaration    = "insurance_declaration.correct"
	CommandDismissDeclaration    = "insurance_declaration.dismiss"

	CommandListInsurancePolicies = "credit_insurance_policy.list"
	CommandGetInsurancePolicy    = "credit_insurance_policy.get"
	CommandListBuyerLimits       = "insured_buyer_limit.list"
	CommandGetBuyerLimit         = "insured_buyer_limit.get"
	CommandListDeclarations      = "insurance_declaration.list"
	CommandGetDeclaration        = "insurance_declaration.get"

	EventInsurancePolicyRecorded = "idp-brant.stl.credit_insurance_policy_recorded.v1"
	EventInsurancePolicyEnded    = "idp-brant.stl.credit_insurance_policy_ended.v1"
	EventBuyerLimitRecorded      = "idp-brant.stl.insured_buyer_limit_recorded.v1"
	EventBuyerLimitEnded         = "idp-brant.stl.insured_buyer_limit_ended.v1"
	EventDeclarationOpened       = "idp-brant.stl.insurance_declaration_opened.v1"
	EventDeclarationRecorded     = "idp-brant.stl.insurance_declaration_recorded.v1"
	EventDeclarationCorrected    = "idp-brant.stl.insurance_declaration_corrected.v1"
	EventDeclarationDismissed    = "idp-brant.stl.insurance_declaration_dismissed.v1"

	// States of a policy and of a buyer limit at an instant. A receipt's status is recorded or ended, for what it wrote.
	InsuranceNotYetValid = "not_yet_valid"
	InsuranceInForce     = "in_force"
	InsuranceExpired     = "expired"
	InsuranceEnded       = "ended"
	InsuranceRecorded    = "recorded"

	// States of a declaration (SM-STL-INSURANCE-DECLARATION); overdue is derived when read.
	DeclarationOpen      = "open"
	DeclarationOverdue   = "overdue"
	DeclarationDeclared  = "declared"
	DeclarationDismissed = "dismissed"

	// Payment modes the insurer approves a buyer for.
	ModeOpenAccount                = "open_account"
	ModeDocumentsAgainstAcceptance = "documents_against_acceptance"
	ModeDocumentsAgainstPayment    = "documents_against_payment"
	ModeLetterOfCredit             = "letter_of_credit"

	maxInsuranceNumber = 64
	maxInsurerName     = 200
	maxInsuranceDays   = 3650
)

// The values a closed filter or member of the insurance may name.
var (
	InsuranceStates   = []string{InsuranceNotYetValid, InsuranceInForce, InsuranceExpired, InsuranceEnded}
	DeclarationStates = []string{DeclarationOpen, DeclarationOverdue, DeclarationDeclared, DeclarationDismissed}
	PaymentModes      = []string{ModeOpenAccount, ModeDocumentsAgainstAcceptance, ModeDocumentsAgainstPayment, ModeLetterOfCredit}
)

// PercentFormat is the decimal form of an insured percent, 0 to 100.
var PercentFormat = kernel.DecimalFormat{IntDigits: 3, Scale: 6}

// Insurer is who insures: a party of PTY or, without one, a name. Exactly one of them is set.
type Insurer struct {
	PartyID string
	Name    string
}

// RecordInsurancePolicy records terms of policy PolicyID at ExpectedVersion, 0 for a new policy: valid from ValidFrom until
// ValidUntil, applying from EffectiveFrom ("" as soon as they can), all UTC timestamps. CommercialPercent and
// PoliticalPercent are the insured percent of a loss by kind of risk, MaximumLiability is in Currency. A shipment is
// declared within DeclareWithinDays after the day it left, non-payment reported within ReportWithinDays after the due date.
// Reason is required for the terms of a policy that exists. Human only.
type RecordInsurancePolicy struct {
	IdempotencyKey    string
	PolicyID          string
	ExpectedVersion   int64
	PolicyNumber      string
	Insurer           Insurer
	Currency          ConfigRef
	ValidFrom         string
	ValidUntil        string
	CommercialPercent string
	PoliticalPercent  string
	MaximumLiability  string
	DeclareWithinDays *int
	ReportWithinDays  *int
	EffectiveFrom     string
	Reason            string
	EvidenceIDs       []string
}

// EndInsurancePolicy records that the insurer ended policy PolicyID, at ExpectedVersion, from EndedFrom on (a UTC
// timestamp), for Reason. Human only.
type EndInsurancePolicy struct {
	IdempotencyKey  string
	PolicyID        string
	ExpectedVersion int64
	EndedFrom       string
	Reason          string
	EvidenceIDs     []string
}

// RecordBuyerLimit records terms of buyer limit InsuredLimitID at ExpectedVersion, 0 for a new one: the insurer approved
// ApprovedAmount in Currency at any time for customer PartyID under policy PolicyID, with ApprovalNumber, for payment terms
// of up to MaxTermDays in PaymentModes, on Conditions. The times and Reason are as for a policy. Human only.
type RecordBuyerLimit struct {
	IdempotencyKey  string
	InsuredLimitID  string
	ExpectedVersion int64
	PolicyID        string
	PartyID         string
	Currency        ConfigRef
	ApprovedAmount  string
	MaxTermDays     *int
	PaymentModes    []string `enum:"open_account,documents_against_acceptance,documents_against_payment,letter_of_credit"`
	ValidFrom       string
	ValidUntil      string
	ApprovalNumber  string
	Conditions      string
	EffectiveFrom   string
	Reason          string
	EvidenceIDs     []string
}

// EndBuyerLimit records that the insurer revoked buyer limit InsuredLimitID, or reduced it to nothing, at ExpectedVersion,
// from EndedFrom on (a UTC timestamp), for Reason; EvidenceIDs hold its notice. Human only.
type EndBuyerLimit struct {
	IdempotencyKey  string
	InsuredLimitID  string
	ExpectedVersion int64
	EndedFrom       string
	Reason          string
	EvidenceIDs     []string
}

// OpenDeclaration opens the declaration of insured shipment ShipmentID. System only.
type OpenDeclaration struct {
	IdempotencyKey string
	ShipmentID     string
}

// RecordDeclaration records that shipment ShipmentID, its declaration at ExpectedVersion, was declared to the insurer on
// DeclaredOn (YYYY-MM-DD) under DeclarationNumber for Amount in the order's currency. Human only.
type RecordDeclaration struct {
	IdempotencyKey    string
	ShipmentID        string
	ExpectedVersion   int64
	DeclaredOn        string
	DeclarationNumber string
	Amount            string
	EvidenceIDs       []string
}

// CorrectDeclaration states what was declared of shipment ShipmentID anew, for Reason. Human only.
type CorrectDeclaration struct {
	IdempotencyKey    string
	ShipmentID        string
	ExpectedVersion   int64
	DeclaredOn        string
	DeclarationNumber string
	Amount            string
	Reason            string
	EvidenceIDs       []string
}

// DismissDeclaration states that shipment ShipmentID, its declaration open at ExpectedVersion, is not to be declared, for
// Reason. Human only, not who recorded the buyer limit's terms.
type DismissDeclaration struct {
	IdempotencyKey  string
	ShipmentID      string
	ExpectedVersion int64
	Reason          string
	EvidenceIDs     []string
}

func (RecordInsurancePolicy) stlCommand() {}
func (EndInsurancePolicy) stlCommand()    {}
func (RecordBuyerLimit) stlCommand()      {}
func (EndBuyerLimit) stlCommand()         {}
func (OpenDeclaration) stlCommand()       {}
func (RecordDeclaration) stlCommand()     {}
func (CorrectDeclaration) stlCommand()    {}
func (DismissDeclaration) stlCommand()    {}

// shortLine reports whether s is a reason of at most max characters.
func shortLine(s string, max int) bool { return Reason(s) && utf8.RuneCountInString(s) <= max }

func days(n *int) bool { return n != nil && *n >= 0 && *n <= maxInsuranceDays }

func validInstant(s string) bool {
	_, err := kernel.ParseTimestamp(s)
	return err == nil
}

func validDay(s string) bool {
	_, ok := Date(s)
	return ok
}

func percent(s string) bool {
	_, err := kernel.ParseDecimal(s, PercentFormat)
	return err == nil
}

// validTerms checks when terms are valid and apply, and what new terms of what exists (version above 0) are recorded for.
func validTerms(from, until, effective, reason string, version int64) error {
	f, u, err := period(from, until, "/args/valid_from", "/args/valid_until", instantBound)
	switch {
	case err != nil:
		return err
	case f == nil:
		return schema("/args/valid_from")
	case u == nil:
		return schema("/args/valid_until")
	}
	if _, err = instantBound(effective, "/args/effective_from"); err != nil {
		return err
	}
	if (version > 0 || reason != "") && !Reason(reason) {
		return schema("/args/reason")
	}
	return nil
}

func validEnd(from, reason string, evidenceIDs []string) error {
	if at, err := instantBound(from, "/args/ended_from"); err != nil || at == nil {
		return schema("/args/ended_from")
	}
	if !Reason(reason) {
		return schema("/args/reason")
	}
	return evidence(evidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c RecordInsurancePolicy) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.PolicyID):
		return schema("/args/policy_id")
	case !versionOrNew(c.ExpectedVersion):
		return schema("/args/expected_version")
	case !shortLine(c.PolicyNumber, maxInsuranceNumber):
		return schema("/args/policy_number")
	case (c.Insurer.PartyID != "") == (c.Insurer.Name != ""):
		return schema("/args/insurer")
	case c.Insurer.PartyID != "" && !kernel.ValidIdentifier(c.Insurer.PartyID):
		return schema("/args/insurer/party_id")
	case c.Insurer.Name != "" && !shortLine(c.Insurer.Name, maxInsurerName):
		return schema("/args/insurer/name")
	}
	if err := c.Currency.Validate(KindCurrency, "/args/currency"); err != nil {
		return err
	}
	if err := validTerms(c.ValidFrom, c.ValidUntil, c.EffectiveFrom, c.Reason, c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case !percent(c.CommercialPercent):
		return schema("/args/commercial_percent")
	case !percent(c.PoliticalPercent):
		return schema("/args/political_percent")
	case !amount(c.MaximumLiability):
		return schema("/args/maximum_liability")
	case !days(c.DeclareWithinDays):
		return schema("/args/declare_within_days")
	case !days(c.ReportWithinDays):
		return schema("/args/report_within_days")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c EndInsurancePolicy) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.PolicyID):
		return schema("/args/policy_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	}
	return validEnd(c.EndedFrom, c.Reason, c.EvidenceIDs)
}

// Validate checks the closed contract.
func (c RecordBuyerLimit) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.InsuredLimitID):
		return schema("/args/insured_limit_id")
	case !versionOrNew(c.ExpectedVersion):
		return schema("/args/expected_version")
	case !kernel.ValidIdentifier(c.PolicyID):
		return schema("/args/policy_id")
	case !kernel.ValidIdentifier(c.PartyID):
		return schema("/args/party_id")
	}
	if err := c.Currency.Validate(KindCurrency, "/args/currency"); err != nil {
		return err
	}
	if err := validTerms(c.ValidFrom, c.ValidUntil, c.EffectiveFrom, c.Reason, c.ExpectedVersion); err != nil {
		return err
	}
	if len(c.PaymentModes) == 0 {
		return schema("/args/payment_modes")
	}
	for i, m := range c.PaymentModes {
		if indexOf(PaymentModes, m) < 0 || indexOf(c.PaymentModes, m) != i {
			return schema("/args/payment_modes")
		}
	}
	switch {
	case !amount(c.ApprovedAmount):
		return schema("/args/approved_amount")
	case !days(c.MaxTermDays):
		return schema("/args/max_term_days")
	case !shortLine(c.ApprovalNumber, maxInsuranceNumber):
		return schema("/args/approval_number")
	case c.Conditions != "" && !Reason(c.Conditions):
		return schema("/args/conditions")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c EndBuyerLimit) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.InsuredLimitID):
		return schema("/args/insured_limit_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	}
	return validEnd(c.EndedFrom, c.Reason, c.EvidenceIDs)
}

// Validate checks the closed contract.
func (c OpenDeclaration) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ShipmentID):
		return schema("/args/shipment_id")
	}
	return nil
}

// Validate checks the closed contract.
func (c RecordDeclaration) Validate() error {
	switch _, day := Date(c.DeclaredOn); {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ShipmentID):
		return schema("/args/shipment_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case !day:
		return schema("/args/declared_on")
	case !shortLine(c.DeclarationNumber, maxInsuranceNumber):
		return schema("/args/declaration_number")
	case !amount(c.Amount):
		return schema("/args/amount")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Declared returns what c states as declared, as RecordDeclaration states it.
func (c CorrectDeclaration) Declared() RecordDeclaration {
	return RecordDeclaration{IdempotencyKey: c.IdempotencyKey, ShipmentID: c.ShipmentID, ExpectedVersion: c.ExpectedVersion, DeclaredOn: c.DeclaredOn,
		DeclarationNumber: c.DeclarationNumber, Amount: c.Amount, EvidenceIDs: c.EvidenceIDs}
}

// Validate checks the closed contract.
func (c CorrectDeclaration) Validate() error {
	if err := c.Declared().Validate(); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c DismissDeclaration) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ShipmentID):
		return schema("/args/shipment_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// InsurancePolicyListQuery asks for a page of the policies, the last recorded or ended first. State is where a policy
// stands now; EndingBefore keeps those whose terms are valid until before it (a UTC timestamp). Search keeps those whose
// ID, number or insurer contains the text, whatever its case. After and Limit page as on every list.
type InsurancePolicyListQuery struct {
	State        string
	EndingBefore string
	Search       string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q InsurancePolicyListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(InsuranceStates...)),
		kernel.Filter(q.EndingBefore, "/ending_before", validInstant), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// Ending returns EndingBefore as an instant, nil when not set. Validate has accepted it.
func (q InsurancePolicyListQuery) Ending() *time.Time {
	at, _ := instantBound(q.EndingBefore, "")
	return at
}

// BuyerLimitListQuery asks for a page of the buyer limits, the last recorded or ended first. PolicyID and PartyID narrow
// to one policy and one customer; State and EndingBefore are as for policies. Search keeps those whose ID, customer or
// approval number contains the text.
type BuyerLimitListQuery struct {
	PolicyID     string
	PartyID      string
	State        string
	EndingBefore string
	Search       string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q BuyerLimitListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.PolicyID, "/policy_id", kernel.ValidIdentifier),
		kernel.Filter(q.PartyID, "/party_id", kernel.ValidIdentifier), kernel.Filter(q.State, "/state", kernel.OneOf(InsuranceStates...)),
		kernel.Filter(q.EndingBefore, "/ending_before", validInstant), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// Ending returns EndingBefore as an instant, nil when not set. Validate has accepted it.
func (q BuyerLimitListQuery) Ending() *time.Time {
	at, _ := instantBound(q.EndingBefore, "")
	return at
}

// DeclarationListQuery asks for a page of the declarations the caller sees, the last changed first. State is where one
// stands now, open meaning not overdue; PartyID and OrderID narrow to a customer and an order; DueBefore keeps those whose
// last day to declare is before it (YYYY-MM-DD). Search keeps those whose shipment, order or declaration number contains
// the text.
type DeclarationListQuery struct {
	State     string
	PartyID   string
	OrderID   string
	DueBefore string
	Search    string
	After     string
	Limit     int
}

// Validate checks the closed contract.
func (q DeclarationListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.State, "/state", kernel.OneOf(DeclarationStates...)),
		kernel.Filter(q.PartyID, "/party_id", kernel.ValidIdentifier), kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier),
		kernel.Filter(q.DueBefore, "/due_before", validDay), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// Due returns DueBefore as a day, nil when not set. Validate has accepted it.
func (q DeclarationListQuery) Due() *time.Time {
	day, _ := dayBound(q.DueBefore, "")
	return day
}

// InsurancePolicyTermsView are terms of a policy; MaximumLiabilityMinor is in the policy's currency.
type InsurancePolicyTermsView struct {
	ValidFrom             time.Time
	ValidUntil            time.Time
	CommercialPercent     string
	PoliticalPercent      string
	MaximumLiabilityMinor string
	DeclareWithinDays     int
	ReportWithinDays      int
}

// InsurancePolicySummary is a policy in a list: its state when read and the terms it is judged by then: those that apply,
// those an end ended (EndedFrom: from when), or those to come while none apply yet.
type InsurancePolicySummary struct {
	PolicyID       string
	RowVersion     int64
	PolicyNumber   string
	InsurerPartyID string
	InsurerName    string
	Currency       string
	MinorUnits     int
	State          string `enum:"not_yet_valid,in_force,expired,ended"`
	EndedFrom      time.Time
	Terms          InsurancePolicyTermsView
	UpdatedAt      time.Time
}

// InsurancePolicyVersionView is what one command recorded of a policy: terms, or with none the insurer's end, from
// EffectiveFrom on.
type InsurancePolicyVersionView struct {
	Version       int64
	EffectiveFrom time.Time
	Terms         *InsurancePolicyTermsView
	Reason        string
	EvidenceIDs   []string
	RecordedBy    kernel.ActorRef
	RecordedAt    time.Time
}

// InsurancePolicyView is a policy as of CheckedAt with every version and the buyer limits under it.
type InsurancePolicyView struct {
	InsurancePolicySummary
	Versions    []InsurancePolicyVersionView
	BuyerLimits []BuyerLimitSummary
	CheckedAt   time.Time
}

// InsurancePolicyPage is a page of an InsurancePolicyListQuery; the states are those at CheckedAt.
type InsurancePolicyPage struct {
	Policies  []InsurancePolicySummary
	CheckedAt time.Time
	Next      string
}

// BuyerLimitTermsView are terms of a buyer limit; ApprovedMinor is in the limit's currency.
type BuyerLimitTermsView struct {
	ValidFrom      time.Time
	ValidUntil     time.Time
	ApprovedMinor  string
	MaxTermDays    int
	PaymentModes   []string `enum:"open_account,documents_against_acceptance,documents_against_payment,letter_of_credit"`
	ApprovalNumber string
	Conditions     string
}

// BuyerLimitSummary is a buyer limit in a list, its state and terms as a policy's.
type BuyerLimitSummary struct {
	InsuredLimitID string
	RowVersion     int64
	PolicyID       string
	PolicyNumber   string
	PartyID        string
	Currency       string
	MinorUnits     int
	State          string `enum:"not_yet_valid,in_force,expired,ended"`
	EndedFrom      time.Time
	Terms          BuyerLimitTermsView
	UpdatedAt      time.Time
}

// BuyerLimitStandingView is a buyer limit with what counts when goods leave: the state of its policy, what its shipments
// left on credit that no payment has covered yet (OpenMinor), and what may still leave (RemainingMinor), absent when the
// limit or its policy is not in force. Both are in the limit's currency.
type BuyerLimitStandingView struct {
	BuyerLimitSummary
	PolicyState    string `enum:"not_yet_valid,in_force,expired,ended"`
	OpenMinor      string
	RemainingMinor string
}

// BuyerLimitVersionView is what one command recorded of a buyer limit, as InsurancePolicyVersionView.
type BuyerLimitVersionView struct {
	Version       int64
	EffectiveFrom time.Time
	Terms         *BuyerLimitTermsView
	Reason        string
	EvidenceIDs   []string
	RecordedBy    kernel.ActorRef
	RecordedAt    time.Time
}

// InsuredShipmentView is a shipment that left on credit under a buyer limit at LimitVersion: OnCreditMinor of it then, and
// OpenMinor still unpaid, in Currency; LimitOpenMinor is that in the limit's currency, at the credit rate of the order's
// reservation.
type InsuredShipmentView struct {
	ShipmentID     string
	OrderID        string
	OrderRevision  int64
	LimitVersion   int64
	ShippedAt      time.Time
	Currency       string
	MinorUnits     int
	OnCreditMinor  string
	OpenMinor      string
	LimitOpenMinor string
}

// BuyerLimitView is a buyer limit as of CheckedAt with every version, the customer's credit limits that rest on it and,
// for whom the caller's data scope shows the limit's owner, the shipments that left under it.
type BuyerLimitView struct {
	BuyerLimitStandingView
	Versions     []BuyerLimitVersionView
	CreditLimits []LimitVersionView
	Shipments    []InsuredShipmentView
	CheckedAt    time.Time
}

// BuyerLimitPage is a page of a BuyerLimitListQuery; the states are those at CheckedAt.
type BuyerLimitPage struct {
	BuyerLimits []BuyerLimitSummary
	CheckedAt   time.Time
	Next        string
}

// DeclarationSummary is a declaration in a list: the shipment, what it left on credit in the order's currency, the day it
// left and the last day to declare it, and what was declared last, if anything. Days are YYYY-MM-DD.
type DeclarationSummary struct {
	ShipmentID        string
	RowVersion        int64
	State             string `enum:"open,overdue,declared,dismissed"`
	OrderID           string
	PartyID           string
	InsuredLimitID    string
	PolicyID          string
	PolicyNumber      string
	Currency          string
	MinorUnits        int
	OnCreditMinor     string
	ShippedOn         string
	DeclareBy         string
	DeclaredOn        string
	DeclarationNumber string
	DeclaredMinor     string
	UpdatedAt         time.Time
}

// DeclarationVersionView is what one command stated as declared.
type DeclarationVersionView struct {
	Version           int64
	DeclaredOn        string
	DeclarationNumber string
	AmountMinor       string
	Reason            string
	EvidenceIDs       []string
	RecordedBy        kernel.ActorRef
	RecordedAt        time.Time
}

// OverdueInstallmentView is an installment on credit of the sales statement that settles the shipment, past its due date
// and not paid in full: DueAt, what is open of AmountMinor (of everything on the statement), and ReportBy, the last day to
// report non-payment to the insurer by the policy's terms the shipment left under.
type OverdueInstallmentView struct {
	StatementID string
	StageID     string
	DueAt       time.Time
	AmountMinor string
	OpenMinor   string
	ReportBy    string
}

// DeclarationView is a declaration as of CheckedAt: the order revision, the versions of the buyer limit and the policy the
// shipment left under and when, what was declared, who dismissed it and why, what of its amount on credit is unpaid
// (OpenMinor), and the overdue installments whose non-payment is to be reported.
type DeclarationView struct {
	DeclarationSummary
	OrderRevision      int64
	LimitVersion       int64
	PolicyVersion      int64
	ShippedAt          time.Time
	TimeZone           string
	OpenedAt           time.Time
	Versions           []DeclarationVersionView
	DismissedBy        *kernel.ActorRef
	DismissedAt        time.Time
	DismissReason      string
	DismissEvidenceIDs []string
	OpenMinor          string
	Overdue            []OverdueInstallmentView
	CheckedAt          time.Time
}

// DeclarationPage is a page of a DeclarationListQuery; the states are those at CheckedAt.
type DeclarationPage struct {
	Declarations []DeclarationSummary
	CheckedAt    time.Time
	Next         string
}

// InsuranceCommands is STL's command entry point for export credit insurance; errors as for Commands.
type InsuranceCommands interface {
	RecordInsurancePolicy(ctx context.Context, cmd RecordInsurancePolicy) (Receipt, error)
	EndInsurancePolicy(ctx context.Context, cmd EndInsurancePolicy) (Receipt, error)
	RecordBuyerLimit(ctx context.Context, cmd RecordBuyerLimit) (Receipt, error)
	EndBuyerLimit(ctx context.Context, cmd EndBuyerLimit) (Receipt, error)
	OpenDeclaration(ctx context.Context, cmd OpenDeclaration) (Receipt, error)
	RecordDeclaration(ctx context.Context, cmd RecordDeclaration) (Receipt, error)
	CorrectDeclaration(ctx context.Context, cmd CorrectDeclaration) (Receipt, error)
	DismissDeclaration(ctx context.Context, cmd DismissDeclaration) (Receipt, error)
}

// InsuranceQueries are the audited reads of export credit insurance (stl.read).
type InsuranceQueries interface {
	ListInsurancePolicies(ctx context.Context, q InsurancePolicyListQuery) (InsurancePolicyPage, error)
	GetInsurancePolicy(ctx context.Context, policyID string) (InsurancePolicyView, error)
	ListBuyerLimits(ctx context.Context, q BuyerLimitListQuery) (BuyerLimitPage, error)
	GetBuyerLimit(ctx context.Context, insuredLimitID string) (BuyerLimitView, error)
	ListDeclarations(ctx context.Context, q DeclarationListQuery) (DeclarationPage, error)
	GetDeclaration(ctx context.Context, shipmentID string) (DeclarationView, error)
}
