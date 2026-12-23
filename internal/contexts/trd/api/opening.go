package api

import (
	"context"
	"strings"
	"time"
	"unicode"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Opening orders (F11 期初, baseline 11.2; WBS S8-03, S8-04; tactical model TRD-AGG-SalesOrder,
// TRD-INV-027): an order signed and partly performed in the system a company comes from is brought in
// for what was still open at the cutoff. Two people do it, and from the second one's approval on it is
// an active order like any other: PUR buys for it, FUL ships it, STL keeps its account.
//
//	order.opening.record  human: records the open order of the old system as draft order order_id and
//	                      asks for its review review_id, in one. It states what was contracted and what
//	                      was shipped before the cutoff of each line; the order is about the rest. The
//	                      old order stands once: another order with the same old_number (its case aside)
//	                      and customer that was not cancelled, nor closed unfulfilled as a draft, is
//	                      OPENING_ORDER_DUPLICATE, whatever its cutoff.
//	order.opening.decide  another human (REVIEWER_NOT_INDEPENDENT) who holds trd.read now: approve makes
//	                      the order active in the same transaction, with its number from POL
//	                      (order.activate's rules, at /args/order_id); reject cancels it for the reason
//	                      given, and the old order can be recorded again under a new order ID.
//
// What the order does not have is absent wherever it is read, never zero and never today's: no quote,
// no acceptance and no arrival, no cost estimate, no calculation. Its reads say origin OriginOpening and
// what the old order was (OpeningView). It converts no quote, so order.review.request,
// order.review.decide and order.activate refuse it (INVALID_STATE) and name order.opening.decide. Every
// other command on an active order takes it: the amendments, order.cancel, order.close_remainder,
// order.close, its documents.
//
// order.opening.record checks every reference as of now, as quote.freeze does, and refuses with all the
// problems it finds: the code of the first, and in fields the path of each, with its own code in the
// reason when it is another. OpeningOrderChecks answers the same without writing. References of a quote:
// issuer_ref, customer_ref, contact_ref and customer_address_refs (PTY), sku_ref at the current
// specification revision (CAT), and the POL revisions, each in force. An amount is of the open quantity;
// the payment plan is of the payable of the open lines and charges:
//
//   - without payment_plan by the percentages of the payment terms;
//   - with it, as stated: every stage of the payment terms once, adding up to the payable
//     (PAYMENT_TOTAL_MISMATCH). "0" is a stage that asks nothing of what is still open, as a deposit that
//     what was shipped before the cutoff took up.
//
// A deposit the customer paid before the cutoff that is still to be set off against what is open is not left
// out of the plan: its stage keeps its amount, and STL's opening_balance.record of kind
// customer_prepayment brings the money in, whose fund record (the opening ID) application.apply applies to
// the stage. So the order's account neither asks for it again nor loses it.
//
// order.opening.decide approve asks what order.activate asks of the order itself, on the revision
// recorded: trade compliance (TRADE_COMPLIANCE_NOT_CLEAR), party screening (PARTY_SCREENING_NOT_CLEAR),
// a credit reservation for the plan's credit portion (CREDIT_RESERVATION_REQUIRED) and an apparel
// order's sample approval (SAMPLE_APPROVAL_REQUIRED): it names no pricing policy, so the default apparel
// policy holds, a pre-production sample that is not waived. What lapsed upstream since the recording is a
// Risk to acknowledge (ORDER_RISK_UNACKNOWLEDGED). GET orders/{id}/check says all of it beforehand.
//
// Neither command is open to an AI actor.
const (
	CommandRecordOpeningOrder = "order.opening.record"
	CommandDecideOpeningOrder = "order.opening.decide"

	// OriginOpening is the origin of an order brought in from an old system; an order made here has none.
	OriginOpening = "opening"

	// OpeningOrderSnapshotContract names the snapshot of an opening order, its revision 1.
	OpeningOrderSnapshotContract = "brant.opening-order-snapshot/0.1.0"

	// How the payment plan of an opening order was formed (OpeningView.PaymentPlan).
	OpeningPlanTerms  = "terms"
	OpeningPlanStated = "stated"

	maxOldNumber     = 100
	maxPaymentStages = 20
)

// CodeOpeningOrderDuplicate: the order of the old system is in Brant already.
const CodeOpeningOrderDuplicate = "OPENING_ORDER_DUPLICATE" // 409

// OpeningLine is a line of the old order that is still open {line_id, sku_ref, contract_quantity,
// shipped_quantity, unit_ref (unit), conversion_ref (unit_conversion, optional), unit_price,
// price_basis_quantity, discount_ratio, tax_application_ref (tax_application, sales side)}. The order's
// quantity is contract_quantity less shipped_quantity ("0" when nothing was shipped); a line with
// nothing open is left out.
type OpeningLine struct {
	LineID             string     `contract:"required,id"`
	Sku                SkuRef     `json:"sku_ref" contract:"required"`
	ContractQuantity   string     `contract:"required,decimal=quantity,positive"`
	ShippedQuantity    string     `contract:"required,decimal=quantity" doc:"shipped before the cutoff; 0 when nothing was"`
	UnitRef            ConfigRef  `contract:"required,kind=unit"`
	ConversionRef      *ConfigRef `json:",omitempty" contract:"kind=unit_conversion"`
	UnitPrice          string     `contract:"required,decimal=price,positive"`
	PriceBasisQuantity string     `contract:"required,decimal=quantity,positive"`
	DiscountRatio      string     `contract:"required,ratio"`
	TaxApplicationRef  ConfigRef  `contract:"required,kind=tax_application"`
}

// OpeningCharge is a sales charge of the old order that was not charged before the cutoff, as a Charge
// of a quote; what it rests on is the order's evidence.
type OpeningCharge struct {
	ChargeID          string    `contract:"required,id"`
	FeeCategoryRef    ConfigRef `contract:"required,kind=fee_category"`
	ObligationKey     string    `contract:"required,id"`
	Amount            string    `contract:"required,decimal=price,positive"`
	Inclusion         string    `contract:"required,enum=separate|included_in_line"`
	IncludedLineID    string    `json:",omitempty" contract:"id,when=Inclusion:included_in_line"`
	TaxApplicationRef ConfigRef `contract:"required,kind=tax_application"`
}

// OpeningPayment is what is still to be paid of a stage of the payment terms, in minor units of the
// order currency: "0" for a stage that is settled.
type OpeningPayment struct {
	StageID     string `contract:"required,id"`
	AmountMinor string `contract:"required"`
}

// OpeningAnalysisRef is the analysis rate a person states for the order: the comparison currency
// (currency) and, when the order is in another, the POL fx_rate revision of purpose quotation from the
// order's currency into it. A rate of the contract's day is no longer in force, so its validity is not
// judged. Without it the order has no analysis rate, and STL cannot close a result that has costs in
// another currency than the order's.
type OpeningAnalysisRef struct {
	ComparisonCurrencyRef ConfigRef  `contract:"required,kind=currency"`
	FXRateRef             *ConfigRef `json:",omitempty" contract:"kind=fx_rate"`
}

// RecordOpeningOrder records the open order OldNumber of the old system as order OrderID with review
// ReviewID open. DocumentProfile is generic (or empty) or apparel. ContractDate is the day the contract
// was signed (YYYY-MM-DD), CutoffAt the instant the shipped quantities are of; it is not in the future.
// Evidence is at least one EVD source, the signed contract. Human only.
type RecordOpeningOrder struct {
	IdempotencyKey      string
	OrderID             string              `contract:"required,id"`
	ReviewID            string              `contract:"required,id"`
	DocumentProfile     string              `json:",omitempty" contract:"enum=generic|apparel"`
	OldNumber           string              `contract:"required" doc:"the order's number in the old system"`
	ContractDate        string              `contract:"required,date"`
	CutoffAt            string              `contract:"required,instant"`
	Evidence            []Evidence          `contract:"required,min=1" doc:"the signed contract"`
	IssuerRef           ConfigRef           `contract:"required,kind=company_profile"`
	CustomerRef         PartyRef            `contract:"required"`
	ContactRef          ContactRef          `contract:"required"`
	CustomerAddressRefs []AddressRoleRef    `contract:"required,min=1"`
	CurrencyRef         ConfigRef           `contract:"required,kind=currency"`
	Terms               AmendmentTerms      `contract:"required"`
	LegalTermsRef       *ConfigRef          `json:",omitempty" contract:"kind=legal_terms"`
	Lines               []OpeningLine       `contract:"required,min=1"`
	Charges             []OpeningCharge     `json:",omitempty"`
	PaymentPlan         []OpeningPayment    `json:",omitempty"`
	Analysis            *OpeningAnalysisRef `json:",omitempty"`
}

// DecideOpeningOrder decides review ReviewID of opening order OrderID. OrderHash restates the order's
// hash. Decision approve makes the order active and lists the risks it acknowledges (each upstream risk
// found now, none else); reject cancels it, with a reason. Evidence is optional. Human only.
type DecideOpeningOrder struct {
	IdempotencyKey       string
	OrderID              string                `contract:"required,id"`
	ExpectedVersion      int64                 `contract:"required"`
	ReviewID             string                `contract:"required,id"`
	OrderHash            string                `contract:"required,hash"`
	Decision             string                `contract:"required,enum=approve|reject"`
	RiskAcknowledgements []RiskAcknowledgement `json:",omitempty"`
	Reason               string                `json:",omitempty"`
	Evidence             []Evidence            `json:",omitempty"`
}

// OpeningView is what an opening order says of the order it is the remainder of: its number in the old
// system, the day it was signed, the cutoff, the evidence, what was contracted and shipped before the
// cutoff of each line, how the payment plan was formed, and the analysis rate a person stated (nil:
// none).
type OpeningView struct {
	OldNumber    string
	ContractDate string
	CutoffAt     time.Time
	Evidence     []Evidence
	Lines        []OpeningLineView
	PaymentPlan  string `enum:"terms,stated"`
	Analysis     *OpeningAnalysisView
}

// OpeningLineView is what the quantity of a line of revision 1 is the remainder of, in its unit.
type OpeningLineView struct {
	LineID           string
	ContractQuantity string
	ShippedQuantity  string
}

// OpeningAnalysisView is the analysis rate of an opening order; the order's own currency names no rate.
type OpeningAnalysisView struct {
	ComparisonCurrencyRef ConfigRef
	FXRateRef             *ConfigRef
	Rate                  string
}

// OpeningOrderChecks says what order.opening.record would answer (the move-in page's 预检), writing only
// the audit entry order.opening.record.check. It needs the command's permission and is human only.
type OpeningOrderChecks interface {
	CheckOpeningOrder(ctx context.Context, cmd RecordOpeningOrder) (OpeningOrderCheck, error)
}

// OpeningOrderCheck is that answer: Recordable, or every problem found, in the request's order. What
// can only be known in the order follows: its amounts in minor units of Currency (MinorUnits of them
// after the decimal point) and its payment plan, when nothing stands in the way of computing them. The
// request's idempotency key is not used up.
type OpeningOrderCheck struct {
	OrderID      string
	Recordable   bool
	Problems     []OpeningProblem
	Currency     string
	MinorUnits   *int
	NetMinor     string
	TaxMinor     string
	PayableMinor string
	Lines        []OpeningLineAmount
	PaymentPlan  []PaymentStage
	CheckedAt    time.Time
}

// OpeningProblem is one reason order.opening.record would refuse: the code, the member and what to do.
type OpeningProblem struct {
	Code   string
	Path   string
	Reason string
}

// OpeningLineAmount is what is open of a line and its payable in minor units.
type OpeningLineAmount struct {
	LineID       string
	OpenQuantity string
	PayableMinor string
}

// Validate checks the closed contract and names every member that breaks it.
func (c RecordOpeningOrder) Validate() error {
	var bad []kernel.FieldError
	keep := func(err error) {
		if rej, ok := kernel.AsRejection(err); ok {
			bad = append(bad, rej.Fields...)
		}
	}
	form := func(ok bool, path string) {
		if !ok {
			keep(schema(path))
		}
	}
	form(kernel.ValidIdentifier(c.IdempotencyKey), "/idempotency_key")
	form(kernel.ValidIdentifier(c.OrderID), "/args/order_id")
	form(kernel.ValidIdentifier(c.ReviewID), "/args/review_id")
	form(OldNumber(c.OldNumber), "/args/old_number")
	form(calendarDate(c.ContractDate), "/args/contract_date")
	_, err := kernel.ParseTimestamp(c.CutoffAt)
	form(err == nil, "/args/cutoff_at")
	keep(evidence(c.Evidence, "/args/evidence"))
	keep(ref(c.IssuerRef, "/args/issuer_ref"))
	keep(idVersion(c.CustomerRef.PartyID, c.CustomerRef.Revision, "/args/customer_ref", "/party_id", "/revision"))
	keep(idVersion(c.ContactRef.ContactID, c.ContactRef.RowVersion, "/args/contact_ref", "/contact_id", "/row_version"))
	form(c.CustomerAddressRefs != nil, "/args/customer_address_refs")
	keep(addresses(c.CustomerAddressRefs, "/args/customer_address_refs"))
	keep(ref(c.CurrencyRef, "/args/currency_ref"))
	keep(ref(c.Terms.TradeTermsRef, "/args/terms/trade_terms_ref"))
	keep(business(c.Terms.NamedPlaceRef, PlaceKind, "/args/terms/named_place_ref"))
	keep(ref(c.Terms.PaymentTermsRef, "/args/terms/payment_terms_ref"))
	keep(c.Terms.Delivery.validate("/args/terms/delivery"))
	keep(notifyRef(c.Terms.NotifyPartyRef, "/args/terms/notify_party_ref"))
	keep(optionalRef(c.LegalTermsRef, "/args/legal_terms_ref"))
	form(len(c.Lines) >= 1 && len(c.Lines) <= MaxLines, "/args/lines")
	for i, l := range c.Lines {
		p := index("/args/lines", i)
		form(kernel.ValidIdentifier(l.LineID), p+"/line_id")
		keep(idVersion(l.Sku.SkuID, l.Sku.SpecRevision, p+"/sku_ref", "/sku_id", "/spec_revision"))
		form(decimal(l.ContractQuantity, kernel.QuantityFormat, true), p+"/contract_quantity")
		form(decimal(l.ShippedQuantity, kernel.QuantityFormat, false), p+"/shipped_quantity")
		keep(ref(l.UnitRef, p+"/unit_ref"))
		keep(optionalRef(l.ConversionRef, p+"/conversion_ref"))
		form(decimal(l.UnitPrice, kernel.PriceFormat, true), p+"/unit_price")
		form(decimal(l.PriceBasisQuantity, kernel.PriceFormat, true), p+"/price_basis_quantity")
		form(belowOne(l.DiscountRatio), p+"/discount_ratio")
		keep(ref(l.TaxApplicationRef, p+"/tax_application_ref"))
	}
	form(len(c.Charges) <= MaxCharges, "/args/charges")
	for i, ch := range c.Charges {
		p := index("/args/charges", i)
		form(kernel.ValidIdentifier(ch.ChargeID), p+"/charge_id")
		keep(ref(ch.FeeCategoryRef, p+"/fee_category_ref"))
		form(kernel.ValidIdentifier(ch.ObligationKey), p+"/obligation_key")
		form(decimal(ch.Amount, kernel.PriceFormat, true), p+"/amount")
		included := ch.Inclusion == InclusionIncludedInLine
		form(included || ch.Inclusion == InclusionSeparate, p+"/inclusion")
		form(included == (ch.IncludedLineID != "") && (!included || kernel.ValidIdentifier(ch.IncludedLineID)), p+"/included_line_id")
		keep(ref(ch.TaxApplicationRef, p+"/tax_application_ref"))
	}
	form(len(c.PaymentPlan) <= maxPaymentStages, "/args/payment_plan")
	for i, s := range c.PaymentPlan {
		p := index("/args/payment_plan", i)
		form(kernel.ValidIdentifier(s.StageID), p+"/stage_id")
		_, err := kernel.ParseMinor(kernel.MustCurrency("USD", 2), s.AmountMinor)
		form(err == nil && !strings.HasPrefix(s.AmountMinor, "-"), p+"/amount_minor")
	}
	if a := c.Analysis; a != nil {
		keep(ref(a.ComparisonCurrencyRef, "/args/analysis/comparison_currency_ref"))
		keep(optionalRef(a.FXRateRef, "/args/analysis/fx_rate_ref"))
	}
	if len(bad) == 0 {
		return nil
	}
	return &kernel.Rejection{Code: kernel.CodeSchemaInvalid, Category: kernel.CategoryInvalid, Fields: bad}
}

// Validate checks the closed contract: approve with at most 200 distinct risk acknowledgements; reject
// with a reason and none.
func (c DecideOpeningOrder) Validate() error {
	if err := orderHead(c.IdempotencyKey, c.OrderID, c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case !kernel.ValidIdentifier(c.ReviewID):
		return schema("/args/review_id")
	case !hash64.MatchString(c.OrderHash):
		return schema("/args/order_hash")
	case c.Decision != DecisionApprove && c.Decision != DecisionReject:
		return schema("/args/decision")
	case c.Decision == DecisionReject && len(c.RiskAcknowledgements) > 0:
		return schema("/args/risk_acknowledgements")
	case c.Decision == DecisionReject && !reasonText(c.Reason, maxText), c.Reason != "" && !reasonText(c.Reason, maxText):
		return schema("/args/reason")
	}
	if err := acknowledgements(c.RiskAcknowledgements); err != nil {
		return err
	}
	if len(c.Evidence) > 0 {
		return evidence(c.Evidence, "/args/evidence")
	}
	return nil
}

// OldNumber reports whether s can be the number of an order in the old system: 1–100 characters, no
// control character and no white space around them.
func OldNumber(s string) bool {
	return text(s, maxOldNumber) && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func calendarDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func (RecordOpeningOrder) trdCommand() {}
func (DecideOpeningOrder) trdCommand() {}
