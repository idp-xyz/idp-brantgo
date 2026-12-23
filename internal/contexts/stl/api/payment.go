package api

import (
	"fmt"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// PaymentConditionGuard v1 (Context Map R45 STL→FUL, Customer/Supplier with guardLock: 合同付款条件
// 满足状态; risk 撤销核销或退汇后仍放单; STL-INV-003, UL-INV-28, MD-37; S5 plan D-4, D-5) lets FUL re-check,
// inside its own transaction, that an order revision's payment condition is met for a release scope,
// and keeps it so until that transaction ends. STL publishes it as a SECURITY DEFINER function in its
// schema with a fixed search_path (migrations/stl/000002_stl_funds_applications.sql):
//
//	brant_stl.guard_payment_condition_v1(p_order_id text, p_order_revision bigint, p_scope text, p_at timestamptz)
//	    RETURNS TABLE (status text, reason text, order_revision bigint, order_hash text, currency text,
//	                   required_minor numeric, applied_minor numeric, stage_id text, stage_trigger text,
//	                   stage_due_minor numeric, stage_applied_minor numeric, shortfall_minor numeric,
//	                   checked_at timestamptz, code text)
//
// It always returns one row in the caller's scope (app.tenant_id and app.company_id) and locks the
// order's account row FOR SHARE in the caller's transaction. application.apply and
// application.unapply lock that row FOR UPDATE (after the fund record, in ID order), so an unapply
// either committed before the guard read the account, and the verdict says so, or waits until the
// caller's transaction ends; a guard called while an unapply holds the row waits and then judges
// what it left. The guard locks no other row.
//
// p_scope is shipment (every stage due on order confirmation or before shipment is fully applied)
// or documents (those and every after_shipment or after_invoice stage under document control, D-5).
// Applied amounts are the applications that stand on the stages; an unexplained fund difference
// never counts, because no application can use it. Its status is satisfied or blocked; reason is
// empty for satisfied, otherwise no_account (the order has no account: STL has no stages to judge
// by), revision_mismatch (the account holds another revision, order_revision says which: its payment
// plan review is pending) or stage_unpaid (the first required stage, in plan order, that is not
// fully applied: stage_id, stage_trigger, stage_due_minor, stage_applied_minor, shortfall_minor).
// required_minor and applied_minor total the scope's stages, in minor units of currency. checked_at
// echoes p_at. Code is empty for satisfied and COMMERCIAL_RELEASE_BLOCKED (409) otherwise.
//
// FUL calls it at commercial_release.evaluate, shipment.confirm and document_release.record (unit
// C1), after locking its own roots FOR UPDATE and in context code order (ADR-BR-011), with its own
// executor:
//
//	q := stlapi.PaymentQuery{OrderID: id, OrderRevision: rev, Scope: stlapi.ScopeShipment, At: now}
//	verdict, err := stlapi.ScanPaymentCondition(q, exec.QueryRow(ctx, stlapi.PaymentConditionSQL, stlapi.PaymentConditionArgs(q)...).Scan)
//	if err == nil {
//		err = verdict.Check("/args/shipment_id")
//	}
//
// and records verdict.OrderRevision, RequiredMinor and AppliedMinor in its commit evidence (or, for
// an exception, StageID and ShortfallMinor). The guard does not apply the caller's data scope.
//
// PaymentConditionGuard v2 (WBS S8-01; migrations/stl/000020_stl_letters_of_credit.sql) stands next to v1, which stays as it
// is, and judges a stage by what the customer pays it by, for one shipment. FUL calls it since S8-01:
//
//	brant_stl.guard_payment_condition_v2(p_order_id text, p_order_revision bigint, p_scope text, p_shipment_id text, p_at timestamptz)
//	    RETURNS TABLE (the columns of v1, stage_instrument text, secured_minor numeric, letter_of_credit_ids text[],
//	                   presentation_ids text[], bill_of_lading_versions bigint[])
//
// Where no stage the scope asks for names an instrument the answer is v1's and the five columns are NULL. Otherwise, besides
// what v1 asks of the other stages:
//
//   - shipment: a stage paid by letter of credit has to be covered. What the order's accepted letters of credit still give it
//     on the UTC day of p_at — their latest shipment date and their expiry not passed, what other shipments drew taken off,
//     the plus tolerance not counted — and what other shipments drew and was not paid yet, reach what of the stage is not
//     applied. Otherwise letter_of_credit_insufficient, letter_of_credit_late, letter_of_credit_not_accepted or
//     letter_of_credit_missing, with the shortfall. A stage paid by a collection asks nothing.
//   - documents: a stage paid by letter of credit or by documents against payment needs a presentation of the shipment by that
//     instrument that is neither cancelled nor refused, unless the stage is applied in full; one the bank has not got yet is
//     not past its last day to present on the UTC day of p_at, unless presenting late was accepted; and none that stands has a
//     discrepancy open, whatever is applied. Otherwise discrepancy_open, presentation_late, presentation_refused or
//     presentation_missing. The documents of a presentation then go to the bank unpaid: that is what the instrument is for. A
//     stage paid by documents against acceptance is open account and asks nothing.
//
// secured_minor is what of required_minor is not applied and stands on the instruments: a satisfied verdict's required_minor
// is applied_minor plus secured_minor. For documents it is all that is left of the stage, whatever the shipment's presentation
// draws of it: a stage is not split by shipment, and the presentation's read says when it draws less than its invoice asks.
// letter_of_credit_ids and presentation_ids name those the answer rests on, and bill_of_lading_versions the versions of the
// shipment's bill of lading they hold: while something is secured, the caller releases no other. The guard locks, FOR SHARE
// and in ID order after the order's account, the letters of credit that cover the order and, for documents, the shipment's
// presentations; every STL command that changes one of them locks it FOR UPDATE, so a discrepancy recorded at the same moment
// either comes first and blocks, or waits until the caller's transaction ends.
const (
	PaymentConditionFunction = "brant_stl.guard_payment_condition_v1"
	PaymentConditionSQL      = `SELECT status, reason, order_revision, order_hash, currency, required_minor::text, applied_minor::text,
		stage_id, stage_trigger, stage_due_minor::text, stage_applied_minor::text, shortfall_minor::text, checked_at, code
		FROM brant_stl.guard_payment_condition_v1($1, $2, $3, $4)`

	PaymentConditionFunctionV2 = "brant_stl.guard_payment_condition_v2"
	PaymentConditionSQLV2      = `SELECT status, reason, order_revision, order_hash, currency, required_minor::text, applied_minor::text,
		stage_id, stage_trigger, stage_due_minor::text, stage_applied_minor::text, shortfall_minor::text, checked_at, code,
		stage_instrument, secured_minor::text, letter_of_credit_ids, presentation_ids, bill_of_lading_versions
		FROM brant_stl.guard_payment_condition_v2($1, $2, $3, $4, $5)`

	ScopeShipment  = "shipment"
	ScopeDocuments = "documents"

	PaymentSatisfied = "satisfied"
	PaymentBlocked   = "blocked"

	PaymentNoAccount        = "no_account"
	PaymentRevisionMismatch = "revision_mismatch"
	PaymentStageUnpaid      = "stage_unpaid"

	// v2 only.
	PaymentLetterMissing       = "letter_of_credit_missing"
	PaymentLetterNotAccepted   = "letter_of_credit_not_accepted"
	PaymentLetterLate          = "letter_of_credit_late"
	PaymentLetterInsufficient  = "letter_of_credit_insufficient"
	PaymentPresentationMissing = "presentation_missing"
	PaymentPresentationLate    = "presentation_late"
	PaymentPresentationRefused = "presentation_refused"
	PaymentDiscrepancyOpen     = "discrepancy_open"
)

// PaymentReasons are the reasons a payment condition is blocked for, those of v2 included.
var PaymentReasons = []string{PaymentNoAccount, PaymentRevisionMismatch, PaymentStageUnpaid, PaymentLetterMissing, PaymentLetterNotAccepted, PaymentLetterLate,
	PaymentLetterInsufficient, PaymentPresentationMissing, PaymentPresentationLate, PaymentPresentationRefused, PaymentDiscrepancyOpen}

// PaymentQuery asks whether order OrderID's revision OrderRevision meets its payment condition for
// Scope (shipment or documents) at instant At. ShipmentID is the shipment v2 judges; v1 does not take it.
type PaymentQuery struct {
	OrderID       string
	OrderRevision int64
	Scope         string
	ShipmentID    string
	At            time.Time
}

// PaymentConditionArgs returns the arguments of PaymentConditionSQL for q.
func PaymentConditionArgs(q PaymentQuery) []any {
	return []any{q.OrderID, q.OrderRevision, q.Scope, kernel.Instant(q.At)}
}

// PaymentConditionArgsV2 returns the arguments of PaymentConditionSQLV2 for q.
func PaymentConditionArgsV2(q PaymentQuery) []any {
	return []any{q.OrderID, q.OrderRevision, q.Scope, q.ShipmentID, kernel.Instant(q.At)}
}

// PaymentVerdict is the guard's answer for Query (see PaymentConditionSQL). StageInstrument, SecuredMinor, LetterOfCreditIDs,
// PresentationIDs and BillOfLadingVersions are v2's, empty where it answers as v1.
type PaymentVerdict struct {
	Query                PaymentQuery
	Status               string
	Reason               string
	OrderRevision        int64
	OrderHash            string
	Currency             string
	RequiredMinor        string
	AppliedMinor         string
	StageID              string
	StageTrigger         string
	StageDueMinor        string
	StageAppliedMinor    string
	ShortfallMinor       string
	CheckedAt            time.Time
	Code                 string
	StageInstrument      string
	SecuredMinor         string
	LetterOfCreditIDs    []string
	PresentationIDs      []string
	BillOfLadingVersions []int64
}

// ScanPaymentCondition reads the row of PaymentConditionSQL for q through scan, such as a pgx row's
// Scan.
func ScanPaymentCondition(q PaymentQuery, scan func(dest ...any) error) (PaymentVerdict, error) {
	v := PaymentVerdict{Query: q}
	var rev *int64
	var hash, currency, required, applied, stage, trigger, due, stageApplied, shortfall, code *string
	var checked *time.Time
	if err := scan(&v.Status, &v.Reason, &rev, &hash, &currency, &required, &applied, &stage, &trigger, &due, &stageApplied, &shortfall,
		&checked, &code); err != nil {
		return PaymentVerdict{}, err
	}
	if rev != nil {
		v.OrderRevision = *rev
	}
	for _, f := range []struct {
		from *string
		to   *string
	}{{hash, &v.OrderHash}, {currency, &v.Currency}, {required, &v.RequiredMinor}, {applied, &v.AppliedMinor}, {stage, &v.StageID},
		{trigger, &v.StageTrigger}, {due, &v.StageDueMinor}, {stageApplied, &v.StageAppliedMinor}, {shortfall, &v.ShortfallMinor},
		{code, &v.Code}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if checked != nil {
		v.CheckedAt = kernel.Instant(*checked)
	}
	return v, nil
}

// ScanPaymentConditionV2 reads the row of PaymentConditionSQLV2 for q through scan.
func ScanPaymentConditionV2(q PaymentQuery, scan func(dest ...any) error) (PaymentVerdict, error) {
	var instrument, secured *string
	var letters, presentations []string
	var ladings []int64
	v, err := ScanPaymentCondition(q, func(dest ...any) error {
		return scan(append(dest, &instrument, &secured, &letters, &presentations, &ladings)...)
	})
	if err != nil {
		return v, err
	}
	if instrument != nil {
		v.StageInstrument = *instrument
	}
	if secured != nil {
		v.SecuredMinor = *secured
	}
	v.LetterOfCreditIDs, v.PresentationIDs, v.BillOfLadingVersions = letters, presentations, ladings
	return v, nil
}

// Satisfied reports whether the order revision's payment condition is met for the query's scope.
func (v PaymentVerdict) Satisfied() bool {
	return v.Status == PaymentSatisfied && v.Code == "" && v.OrderRevision == v.Query.OrderRevision
}

// Check returns nil when the verdict is satisfied and COMMERCIAL_RELEASE_BLOCKED (409) at path of the
// caller's request otherwise, saying why.
func (v PaymentVerdict) Check(path string) error {
	if v.Satisfied() {
		return nil
	}
	return Reject(CodeCommercialReleaseBlocked, path, v.Explain())
}

// Explain says why the verdict is not satisfied, naming the letters of credit and presentations it is about. Amounts are in
// minor units.
func (v PaymentVerdict) Explain() string {
	letters := "Letter of credit " + strings.Join(v.LetterOfCreditIDs, ", ")
	short := fmt.Sprintf("payment stage %s is %s %s short for shipment", v.StageID, v.ShortfallMinor, v.Currency)
	presentation := "Presentation " + strings.Join(v.PresentationIDs, ", ") + " of the shipment"
	switch v.Reason {
	case PaymentNoAccount:
		return "Order " + v.Query.OrderID + " has no order account in STL"
	case PaymentRevisionMismatch:
		return fmt.Sprintf("The order account holds revision %d, not %d: its payment plan review is pending", v.OrderRevision,
			v.Query.OrderRevision)
	case PaymentLetterMissing:
		return "No letter of credit in the order's currency covers the order: " + short
	case PaymentLetterNotAccepted:
		return letters + " is not accepted: " + short
	case PaymentLetterLate:
		return letters + " is past its latest shipment date or its expiry: " + short
	case PaymentLetterInsufficient:
		return letters + " does not give enough: " + short
	case PaymentPresentationMissing:
		return "No presentation of the shipment's documents is prepared for payment stage " + v.StageID + " (" + v.StageInstrument + ")"
	case PaymentPresentationLate:
		return presentation + " is past its last day to present: cancel it and prepare it anew (payment stage " + v.StageID + ")"
	case PaymentPresentationRefused:
		return presentation + " is refused: present the documents again, or have payment stage " + v.StageID + " paid"
	case PaymentDiscrepancyOpen:
		return presentation + " has a discrepancy that is not settled (payment stage " + v.StageID + ")"
	}
	return fmt.Sprintf("Payment stage %s (%s) has %s of %s %s applied: %s short for %s", v.StageID, v.StageTrigger, v.StageAppliedMinor,
		v.StageDueMinor, v.Currency, v.ShortfallMinor, v.Query.Scope)
}
