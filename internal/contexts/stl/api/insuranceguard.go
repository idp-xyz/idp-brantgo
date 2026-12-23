package api

import (
	"fmt"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// CreditInsuranceGuard v1 (WBS S8-01; Context Map R45 STL→FUL, Customer/Supplier with guardLock; STL-INV-025) lets FUL
// check, inside its own transaction, that what a shipment leaves on credit is within the limit the export credit insurer
// approved for the buyer, and keeps it so until that transaction ends. STL publishes it as a SECURITY DEFINER function in
// its schema with a fixed search_path (migrations/stl/000018_stl_credit_insurance.sql):
//
//	brant_stl.guard_credit_insurance_v1(p_order_id text, p_order_revision bigint, p_shipment_id text,
//	        p_before_minor numeric, p_amount_minor numeric, p_confirm boolean, p_at timestamptz)
//	    RETURNS TABLE (status text, insured_limit_id text, limit_version bigint, policy_id text, policy_version bigint,
//	                   state text, stage_id text, stage_days integer, max_term_days integer, currency text,
//	                   minor_units smallint, on_credit_minor numeric, limit_currency text, limit_minor_units smallint,
//	                   approved_minor numeric, open_minor numeric, share_minor numeric, code text)
//
// It always returns one row in the caller's scope. An order is insured when the reservation that holds its credit was made
// under a credit limit that names an insured buyer limit; it is judged by the limit the customer's credit limit in force
// names now. Its status is
//
//	not_insured          the order rests on no insured limit: satisfied, and nothing else is read
//	own_risk             the customer's credit limit in force now rests on no insurer: satisfied
//	nothing_on_credit    what leaves is paid, or due before it leaves or against its documents: satisfied
//	within_limit         satisfied
//	amounts_required     the order is insured and the caller did not state what the goods are worth
//	no_account           the order has no account at this revision: STL has no stages to judge by
//	policy_not_in_force  State says where the policy stands
//	limit_not_in_force   State says where the buyer limit stands
//	term_too_long        stage StageID gives StageDays days, the insurer approved MaxTermDays
//	no_rate              the buyer limit is in a currency the order's credit was not reserved in: reserve it again
//	limit_used_up        OpenMinor is open under the limit and this shipment adds ShareMinor, of ApprovedMinor
//
// Code is empty for satisfied and COMMERCIAL_RELEASE_BLOCKED (409) otherwise.
//
// What the shipment leaves on credit (OnCreditMinor, in the order's currency) is derived as settlement.confirm schedules
// the same goods: the value of what left fills the order's payment stages in plan order, what exceeds the plan falling due
// with the last one. The part of the shipment's value on stages due after shipment or invoice, less what is paid on them
// already, is what it leaves on credit; ShareMinor is that at the credit rate the order was reserved at. It is exact, not an
// estimate, because the caller states the shipment's value and that of the order's other confirmed shipments from the same
// line amounts (FUL's ShipmentLineRef v1) that settlement then takes unchanged. Open are, at the same rate, the shipments
// that left under the limit less the payments since, the earliest goods of an order first, settled or not.
//
// p_confirm says that the goods leave now: what they leave on credit is then written (insured_shipment), under the buyer
// limit's row lock, so that two shipments never take the same last part of a limit. The guard locks the policy's row FOR
// SHARE and the limit's FOR NO KEY UPDATE, in this order; an end recorded meanwhile comes before the verdict or after the caller's
// transaction.
//
// FUL calls it at commercial_release.evaluate for a shipment and at shipment.confirm, right after PaymentConditionGuard v2:
// first without amounts, then, only when the answer is amounts_required, with them. Nothing but a new or higher buyer
// limit, a payment, or another credit limit lifts it: no exception of FUL's covers what the insurer does not.
//
// CreditInsuranceGuard v2 (migrations/stl/000021_stl_credit_insurance_guard_v2.sql) stands next to v1, which stays as it is,
// with the same parameters. FUL calls it instead of v1:
//
//	brant_stl.guard_credit_insurance_v2(the parameters of v1)
//	    RETURNS TABLE (the columns of v1, stage_mode text, credit_modes text[], approved_modes text[])
//
// It answers what v1 answers, but where v1 answers within_limit it also compares how the customer pays with the payment
// modes the insurer approved the buyer for: of each of the order's stages on credit that is not paid in full, whichever of
// them the shipment fills, open_account for a stage without an instrument or documents_against_acceptance. credit_modes are
// those it compared, approved_modes the buyer limit's, and one that is not among them is
//
//	mode_not_approved    stage StageID is paid on StageMode, which the insurer did not approve
//
// with COMMERCIAL_RELEASE_BLOCKED, and nothing is written. A stage paid by letter of credit or by documents against payment
// is not compared: its documents hold it, which PaymentConditionGuard v2 judges. Where the order's reservation did not take
// it for secured by them, its amount and its term count here all the same, as in v1.
//
// NOT VERIFIED: no insurer and no policy wording has confirmed these rules.
const (
	CreditInsuranceGuardFunction = "brant_stl.guard_credit_insurance_v1"
	CreditInsuranceGuardSQL      = `SELECT status, insured_limit_id, limit_version, policy_id, policy_version, state, stage_id, stage_days,
		max_term_days, currency, minor_units, on_credit_minor::text, limit_currency, limit_minor_units, approved_minor::text, open_minor::text,
		share_minor::text, code
		FROM brant_stl.guard_credit_insurance_v1($1, $2, $3, $4::text::numeric, $5::text::numeric, $6, $7)`

	CreditInsuranceGuardFunctionV2 = "brant_stl.guard_credit_insurance_v2"
	CreditInsuranceGuardSQLV2      = `SELECT status, insured_limit_id, limit_version, policy_id, policy_version, state, stage_id, stage_days,
		max_term_days, currency, minor_units, on_credit_minor::text, limit_currency, limit_minor_units, approved_minor::text, open_minor::text,
		share_minor::text, code, stage_mode, credit_modes, approved_modes
		FROM brant_stl.guard_credit_insurance_v2($1, $2, $3, $4::text::numeric, $5::text::numeric, $6, $7)`

	CreditNotInsured          = "not_insured"
	CreditOwnRisk             = "own_risk"
	CreditNothingOnCredit     = "nothing_on_credit"
	CreditWithinInsuredLimit  = "within_limit"
	InsuranceAmountsRequired  = "amounts_required"
	InsuranceNoAccount        = "no_account"
	InsurancePolicyNotInForce = "policy_not_in_force"
	InsuranceLimitNotInForce  = "limit_not_in_force"
	InsuranceTermTooLong      = "term_too_long"
	InsuranceNoRate           = "no_rate"
	InsuranceLimitUsedUp      = "limit_used_up"
	InsuranceModeNotApproved  = "mode_not_approved" // v2 only
)

// CreditInsuranceQuery asks whether shipment ShipmentID of order OrderID's revision OrderRevision may leave at At as far as
// the insurer's limit for the buyer goes. BeforeMinor is what the order's other confirmed shipments are worth and
// AmountMinor what this one is, in minor units of the order's currency; both are "" while the caller does not state them.
// Confirm: the goods leave now.
type CreditInsuranceQuery struct {
	OrderID       string
	OrderRevision int64
	ShipmentID    string
	BeforeMinor   string
	AmountMinor   string
	Confirm       bool
	At            time.Time
}

// CreditInsuranceArgs returns the arguments of CreditInsuranceGuardSQL, and of its v2, for q.
func CreditInsuranceArgs(q CreditInsuranceQuery) []any {
	var before, amount *string
	if q.AmountMinor != "" {
		before, amount = &q.BeforeMinor, &q.AmountMinor
	}
	return []any{q.OrderID, q.OrderRevision, q.ShipmentID, before, amount, q.Confirm, kernel.Instant(q.At)}
}

// CreditInsuranceVerdict is the guard's answer for Query (see CreditInsuranceGuardSQL). OnCredit is in the order's
// currency; Approved, Open and Share are in the limit's; those the guard did not come to are the zero Money. StageMode,
// CreditModes and ApprovedModes are v2's.
type CreditInsuranceVerdict struct {
	Query          CreditInsuranceQuery
	Status         string
	InsuredLimitID string
	LimitVersion   int64
	PolicyID       string
	PolicyVersion  int64
	State          string
	StageID        string
	StageDays      int
	MaxTermDays    int
	OnCredit       kernel.Money
	Approved       kernel.Money
	Open           kernel.Money
	Share          kernel.Money
	Code           string
	StageMode      string
	CreditModes    []string
	ApprovedModes  []string
}

// ScanCreditInsurance reads the row of CreditInsuranceGuardSQL for q through scan.
func ScanCreditInsurance(q CreditInsuranceQuery, scan func(dest ...any) error) (CreditInsuranceVerdict, error) {
	v := CreditInsuranceVerdict{Query: q}
	var limit, policy, state, stage, currency, onCredit, limitCurrency, approved, open, share, code *string
	var limitVersion, policyVersion *int64
	var stageDays, maxDays *int
	var units, limitUnits *int
	if err := scan(&v.Status, &limit, &limitVersion, &policy, &policyVersion, &state, &stage, &stageDays, &maxDays, &currency, &units, &onCredit,
		&limitCurrency, &limitUnits, &approved, &open, &share, &code); err != nil {
		return CreditInsuranceVerdict{}, err
	}
	for _, f := range []struct{ from, to *string }{{limit, &v.InsuredLimitID}, {policy, &v.PolicyID}, {state, &v.State}, {stage, &v.StageID},
		{code, &v.Code}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	for _, f := range []struct{ from, to *int64 }{{limitVersion, &v.LimitVersion}, {policyVersion, &v.PolicyVersion}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	for _, f := range []struct{ from, to *int }{{stageDays, &v.StageDays}, {maxDays, &v.MaxTermDays}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	for _, f := range []struct {
		currency *string
		units    *int
		minor    *string
		to       *kernel.Money
	}{{currency, units, onCredit, &v.OnCredit}, {limitCurrency, limitUnits, approved, &v.Approved}, {limitCurrency, limitUnits, open, &v.Open},
		{limitCurrency, limitUnits, share, &v.Share}} {
		if f.minor == nil {
			continue
		}
		c, err := kernel.NewCurrency(*f.currency, *f.units)
		if err != nil {
			return CreditInsuranceVerdict{}, err
		}
		if *f.to, err = kernel.ParseMinor(c, *f.minor); err != nil {
			return CreditInsuranceVerdict{}, err
		}
	}
	return v, nil
}

// ScanCreditInsuranceV2 reads the row of CreditInsuranceGuardSQLV2 for q through scan.
func ScanCreditInsuranceV2(q CreditInsuranceQuery, scan func(dest ...any) error) (CreditInsuranceVerdict, error) {
	var mode *string
	var onCredit, approved []string
	v, err := ScanCreditInsurance(q, func(dest ...any) error { return scan(append(dest, &mode, &onCredit, &approved)...) })
	if err != nil {
		return v, err
	}
	if mode != nil {
		v.StageMode = *mode
	}
	v.CreditModes, v.ApprovedModes = onCredit, approved
	return v, nil
}

// Insured reports whether the order rests on an insured buyer limit; a verdict on one that does not has nothing to record.
func (v CreditInsuranceVerdict) Insured() bool { return v.Status != CreditNotInsured }

// Satisfied reports whether the shipment may leave.
func (v CreditInsuranceVerdict) Satisfied() bool {
	switch v.Status {
	case CreditNotInsured, CreditOwnRisk, CreditNothingOnCredit, CreditWithinInsuredLimit:
		return v.Code == ""
	}
	return false
}

// Evidence is the value a release or a confirmation records for the guard.
func (v CreditInsuranceVerdict) Evidence() string {
	s := v.Status + "/" + v.InsuredLimitID
	switch v.Status {
	case CreditWithinInsuredLimit, InsuranceLimitUsedUp:
		modes := ""
		if len(v.CreditModes) > 0 {
			modes = "modes=" + strings.Join(v.CreditModes, ",") + "/"
		}
		return fmt.Sprintf("%s@%d/%s@%d/%sopen=%s/share=%s/approved=%s/%s", s, v.LimitVersion, v.PolicyID, v.PolicyVersion, modes, v.Open.MinorString(),
			v.Share.MinorString(), v.Approved.MinorString(), v.Approved.Currency().Code())
	case InsuranceModeNotApproved:
		return fmt.Sprintf("%s@%d/%s/mode=%s/approved=%s", s, v.LimitVersion, v.StageID, v.StageMode, strings.Join(v.ApprovedModes, ","))
	case InsurancePolicyNotInForce, InsuranceLimitNotInForce:
		return s + "/" + v.State
	case InsuranceTermTooLong:
		return fmt.Sprintf("%s@%d/%s/days=%d/approved=%d", s, v.LimitVersion, v.StageID, v.StageDays, v.MaxTermDays)
	}
	return s
}

// Reason says why the shipment may not leave and what lifts it.
func (v CreditInsuranceVerdict) Reason() string {
	limit := "Insured buyer limit " + v.InsuredLimitID
	switch v.Status {
	case InsuranceAmountsRequired:
		return "The shipment is on insured credit and a line of the order has no price in FUL to judge it by"
	case InsuranceNoAccount:
		return fmt.Sprintf("Order %s has no order account in STL at revision %d", v.Query.OrderID, v.Query.OrderRevision)
	case InsurancePolicyNotInForce:
		return fmt.Sprintf("Credit insurance policy %s is %s: record its new terms, or another credit limit for the customer", v.PolicyID, v.State)
	case InsuranceLimitNotInForce:
		return fmt.Sprintf("%s is %s: record its new terms, or another credit limit for the customer", limit, v.State)
	case InsuranceTermTooLong:
		return fmt.Sprintf("Payment stage %s gives %d days; %s covers terms up to %d", v.StageID, v.StageDays, limit, v.MaxTermDays)
	case InsuranceModeNotApproved:
		return fmt.Sprintf("Payment stage %s is on %s; %s covers %s: record its new terms, or another credit limit for the customer", v.StageID,
			strings.ReplaceAll(v.StageMode, "_", " "), limit, strings.ReplaceAll(strings.Join(v.ApprovedModes, ", "), "_", " "))
	case InsuranceNoRate:
		return limit + " is in another currency than the order's credit was reserved in: reserve it again"
	case InsuranceLimitUsedUp:
		return fmt.Sprintf("%s covers %s: %s is open under it and this shipment leaves %s more on credit", limit, v.Approved, v.Open, v.Share)
	}
	return limit + " is " + v.Status
}
