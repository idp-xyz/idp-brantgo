package config

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Kind is a configuration kind. The domain knows the kinds it has rules for.
type Kind string

const (
	KindCompanyProfile        Kind = "company_profile"
	KindCurrency              Kind = "currency"
	KindUnit                  Kind = "unit"
	KindUnitConversion        Kind = "unit_conversion"
	KindFXRate                Kind = "fx_rate"
	KindCalendar              Kind = "calendar"
	KindTradeTerms            Kind = "trade_terms"
	KindPaymentTerms          Kind = "payment_terms"
	KindTaxProfile            Kind = "tax_profile"
	KindTaxApplication        Kind = "tax_application"
	KindFeeCategory           Kind = "fee_category"
	KindPricingPolicy         Kind = "pricing_policy"
	KindBankAccount           Kind = "bank_account"
	KindNumberSequence        Kind = "number_sequence"
	KindDocumentTemplate      Kind = "document_template"
	KindQuoteDocumentTemplate Kind = "quote_document_template"
	KindCreditPolicy          Kind = "credit_policy"
	KindScreeningRegulation   Kind = "screening_regulation"
	KindLegalTerms            Kind = "legal_terms"
	KindOrderDocumentTemplate Kind = "order_document_template"
	// S5 (owner decision 2026-11-12): the layout of commercial invoices and packing lists (WBS S5-08,
	// D-12) and the export tax refund method (CN-AT12).
	KindShipmentDocumentTemplate Kind = "shipment_document_template"
	KindExportTaxPolicy          Kind = "export_tax_policy"
	// One price of the sales price list (owner decision 2026-11-18).
	KindSalesPrice Kind = "sales_price"
	// The usable volume and payload of one container type (apparel design 5.4, APP-D06).
	KindContainerSpec Kind = "container_spec"
	// The accounts of the company's external general ledger (科目映射, WBS S7-08).
	KindGLPostingProfile Kind = "gl_posting_profile"
	// How the table a bank exports of an account is read (对账单版式, WBS S8-03).
	KindBankStatementLayout Kind = "bank_statement_layout"
	// KindPurchaseOrderDocumentTemplate is the layout of the purchase order a supplier is sent (S8 round 2).
	KindPurchaseOrderDocumentTemplate Kind = "purchase_order_document_template"
)

// Closed values the rules below compare.
const (
	PriceBasisNotApplicable = "not_applicable"
	RecoveryUnknown         = "unknown"
	SubjectFeeCategory      = "fee_category"
	OwnerCompany            = "company"
	OwnerParty              = "party"
	AccountPayment          = "payment"
	DayBasisWorking         = "working"

	// JurisdictionForeign is the jurisdiction of a screening list a tenant enables only with its
	// legal confirmation (ADR-BR-017, SR-19).
	JurisdictionForeign = "foreign"

	// Legal terms (WBS S3-17): the CISG applies, an acceptance takes effect on arrival, PRC law.
	CISGApplies      = "applies"
	FormationArrival = "arrival"
	GoverningLawCN   = "CN"

	// A payment stage paid against the shipping documents (S5 D-5) is due after shipment.
	ReleaseControlDocuments = "documents"
	TriggerAfterShipment    = "after_shipment"

	// InstrumentDocumentsAgainstAcceptance is the one payment instrument whose documents leave
	// without a payment (WBS S8-01): against the customer's signed draft.
	InstrumentDocumentsAgainstAcceptance = "documents_against_acceptance"

	// RefundNotApplicable is the refund method of S5 that a new export_tax_policy revision may not
	// state (S5R-D14): exempt and taxable say which of the two it meant.
	RefundNotApplicable = "not_applicable"
)

// MinInsurancePercent is the lowest contract insurance percentage trade terms may state: 110 % of
// the invoice value (Incoterms 2020 A5, UCP 600 Art. 28; S5R-D06, POL-INV-006).
var MinInsurancePercent = kernel.DecimalFromInt(110)

// CreditApprovalLevels are the levels a credit_policy's approval tiers may name: the role templates
// that decide credit (credit_exception.decide), whose holders STL gives the tier of their template
// (S5 D-6; S5R-D30, POL-INV-001).
var CreditApprovalLevels = []string{"credit_officer", "credit_manager"}

// Ref is a ConfigRef v1 inside configuration data: the exact revision of another configuration.
// Its fields match package api's ConfigRef.
type Ref struct {
	Kind     string `json:"kind"`
	ConfigID string `json:"id"`
	Revision int64  `json:"revision"`
}

// CompanyProfile is the company of the scope; its config_id is the company's ID. DefaultLegalTerms,
// the legal terms a quote of the company seals when it names none, is omitted when not configured,
// so a profile without it keeps the content hash it had before the member existed.
type CompanyProfile struct {
	LegalName         string `json:"legal_name"`
	RegistrationNo    string `json:"registration_no"`
	Country           string `json:"country"`
	Address           string `json:"address"`
	BaseCurrency      string `json:"base_currency"`
	TimeZone          string `json:"time_zone"`
	PolicyScope       string `json:"policy_scope"`
	DefaultLegalTerms *Ref   `json:"default_legal_terms,omitempty"`
}

// Currency is an ISO 4217 currency; code, minor units and rounding are its meaning.
type Currency struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	MinorUnits int    `json:"minor_units"`
	Rounding   string `json:"rounding"`
}

// Unit is a unit of measure; code, dimension and precision are its meaning.
type Unit struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	Dimension string `json:"dimension"`
	Precision int    `json:"precision"`
}

// UnitConversion is how many ToUnit make one FromUnit for one SKU at one specification revision.
// The SKU is CAT's; POL stores its ID as given.
type UnitConversion struct {
	SkuID        string `json:"sku_id"`
	SpecRevision int64  `json:"spec_revision"`
	FromUnit     string `json:"from_unit"`
	ToUnit       string `json:"to_unit"`
	Factor       string `json:"factor"`
	Basis        string `json:"basis"`
}

// FXRate is one unit of FromCurrency in ToCurrency, for one purpose. ObservedAt is a canonical
// timestamp (kernel.FormatTimestamp).
type FXRate struct {
	FromCurrency string `json:"from_currency"`
	ToCurrency   string `json:"to_currency"`
	Rate         string `json:"rate"`
	Purpose      string `json:"purpose"`
	SourceName   string `json:"source_name"`
	ObservedAt   string `json:"observed_at"`
}

// Calendar is a working calendar: ISO weekdays (1 Monday … 7 Sunday), holidays and the weekend days that are worked, each
// ascending. WorkingDates is omitted when there are none, so a calendar published before they existed keeps its content hash.
type Calendar struct {
	TimeZone        string   `json:"time_zone"`
	WorkingWeekdays []int    `json:"working_weekdays"`
	Holidays        []string `json:"holidays"`
	WorkingDates    []string `json:"working_dates,omitempty"`
}

// TradeTerms are an Incoterms rule with its named place and how delivery is dated. InsurancePercent,
// the contract insurance percentage (S5R-D06), is omitted when the terms state none (110 % then), so
// terms published before it existed keep their content hash.
type TradeTerms struct {
	Incoterm           string   `json:"incoterm"`
	Edition            string   `json:"edition"`
	NamedPlace         string   `json:"named_place"`
	ResponsibilityNote string   `json:"responsibility_note"`
	Delivery           Delivery `json:"delivery"`
	InsurancePercent   string   `json:"insurance_percent,omitempty"`
}

// Delivery is a fixed date, or a lead time of Days after an anchor event, counted on a day basis
// in a calendar revision.
type Delivery struct {
	Kind        string `json:"kind"`
	Date        string `json:"date,omitempty"`
	AnchorEvent string `json:"anchor_event,omitempty"`
	Days        int    `json:"days,omitempty"`
	DayBasis    string `json:"day_basis,omitempty"`
	Calendar    *Ref   `json:"calendar,omitempty"`
}

// PaymentTerms are payment stages whose days count on DayBasis, in Calendar when one is declared.
// Payment terms without a day basis count calendar days, as published before the basis existed.
type PaymentTerms struct {
	Name     string         `json:"name"`
	Stages   []PaymentStage `json:"stages"`
	DayBasis string         `json:"day_basis,omitempty"`
	Calendar *Ref           `json:"calendar,omitempty"`
}

// PaymentStage is one stage of PaymentTerms. ReleaseControl documents (S5 D-5) marks an
// after-shipment stage paid against the shipping documents, and Instrument (WBS S8-01) what the
// customer pays an after-shipment stage by when it is not a remittance; both are omitted when empty,
// so payment terms published before they existed keep their content hash.
type PaymentStage struct {
	StageID        string `json:"stage_id"`
	Percent        string `json:"percent"`
	Trigger        string `json:"trigger"`
	Days           int    `json:"days"`
	ReleaseControl string `json:"release_control,omitempty"`
	Instrument     string `json:"instrument,omitempty"`
}

// TaxProfile is a tax rate with its price basis and whether the tax is recoverable.
type TaxProfile struct {
	Name              string `json:"name"`
	Rate              string `json:"rate"`
	PriceBasis        string `json:"price_basis"`
	RecoveryTreatment string `json:"recovery_treatment"`
	PolicyBasis       string `json:"policy_basis"`
}

// TaxApplication is the verified basis on which a tax profile applies to one side of trade and one
// subject: a SKU (CAT's, stored as given) or a fee category, optionally for one party (PTY's, stored
// as given).
type TaxApplication struct {
	Name         string `json:"name"`
	Side         string `json:"side"`
	SubjectKind  string `json:"subject_kind"`
	SubjectID    string `json:"subject_id"`
	PartyID      string `json:"party_id,omitempty"`
	TaxProfile   Ref    `json:"tax_profile"`
	Jurisdiction string `json:"jurisdiction"`
	BasisNote    string `json:"basis_note"`
}

// FeeCategory classifies a fee: its category, which side bears it, whether it is part of a line
// price and how it is allocated.
type FeeCategory struct {
	Name            string `json:"name"`
	Category        string `json:"category"`
	Side            string `json:"side"`
	Inclusion       string `json:"inclusion"`
	AllocationBasis string `json:"allocation_basis"`
	PolicyBasis     string `json:"policy_basis"`
}

// PricingPolicy is the basis of cost estimates and quotations: the calculation currency, the
// minimum margin, how long a quotation is valid, how old an exchange rate may be and the tax
// profile revision. TargetMargin, the margin a price is proposed for when no sales price is in
// force (owner decision 2026-11-18), is omitted when the policy states none, so a policy published
// before it existed keeps its content hash.
type PricingPolicy struct {
	Name                string `json:"name"`
	CalculationCurrency string `json:"calculation_currency"`
	MinimumMargin       string `json:"minimum_margin"`
	QuoteValidDays      int    `json:"quote_valid_days"`
	MaxFXAgeSeconds     int64  `json:"max_fx_age_seconds"`
	TaxProfile          Ref    `json:"tax_profile"`
	TargetMargin        string `json:"target_margin,omitempty"`
	// Apparel is the company's apparel policy (WBS S7-03, APP-D01 and APP-D03), omitted when the
	// policy states none.
	Apparel *ApparelPolicy `json:"apparel,omitempty"`
}

// ApparelPolicy is the sample stage an apparel quote needs approved, and whether a missing
// approval and an unmeasured cost BOM parameter block or need approval.
type ApparelPolicy struct {
	RequiredSampleStage string `json:"required_sample_stage"`
	SampleMissing       string `json:"sample_missing"`
	Unmeasured          string `json:"unmeasured"`
}

// SalesPrice is one price of the sales price list (owner decision 2026-11-18): UnitPrice of
// Currency for PriceBasisQuantity of Unit of one SKU (CAT's, stored as given), for every customer or,
// with PartyID, for one (PTY's, stored as given). SkuID, PartyID and Currency are its subject, which
// its first publication fixes.
type SalesPrice struct {
	SkuID              string `json:"sku_id"`
	PartyID            string `json:"party_id,omitempty"`
	Currency           string `json:"currency"`
	Unit               string `json:"unit"`
	UnitPrice          string `json:"unit_price"`
	PriceBasisQuantity string `json:"price_basis_quantity"`
}

// Subject returns what the price is the price of: its SKU, its customer ("" for every customer)
// and its currency.
func (p SalesPrice) Subject() (sku, party, currency string) { return p.SkuID, p.PartyID, p.Currency }

// BankAccount is an account of the company or of a party (PTY's, stored as given). The account
// number is sensitive. What a payer abroad needs besides (the holder's name on) is omitted when
// empty, so a revision published before keeps its content hash.
type BankAccount struct {
	OwnerKind            string `json:"owner_kind"`
	OwnerID              string `json:"owner_id"`
	BankName             string `json:"bank_name"`
	AccountNumber        string `json:"account_number"`
	Currency             string `json:"currency"`
	Purpose              string `json:"purpose"`
	HolderName           string `json:"holder_name,omitempty"`
	BankAddress          string `json:"bank_address,omitempty"`
	BIC                  string `json:"bic,omitempty"`
	IntermediaryBankName string `json:"intermediary_bank_name,omitempty"`
	IntermediaryBIC      string `json:"intermediary_bic,omitempty"`
}

// NumberSequence is how document numbers of one document type are formed, in one of two shapes: a
// prefix and a width with the annual reset, or a template in the platform library's numbering DSL
// with the reset the template implies (number_sequence.go). Template and CheckAlgorithm are omitted
// when empty, and a prefix and a width are never empty in the first shape, so a revision published
// before templates existed keeps its stored data and its content hash.
type NumberSequence struct {
	DocumentType   string `json:"document_type"`
	Prefix         string `json:"prefix,omitempty"`
	Width          int    `json:"width,omitempty"`
	Reset          string `json:"reset"`
	TimeZone       string `json:"time_zone"`
	Template       string `json:"template,omitempty"`
	CheckAlgorithm string `json:"check_algorithm,omitempty"`
}

// DocumentTemplate is a plain-text template of one document type whose placeholders name fixed
// fields only.
type DocumentTemplate struct {
	Name         string   `json:"name"`
	DocumentType string   `json:"document_type"`
	TemplateText string   `json:"template_text"`
	FieldNames   []string `json:"field_names"`
}

// QuoteDocumentTemplate is the layout of a formal quotation for the fixed quote-text renderer: its
// language, title, the order of its ten sections and a footer note.
type QuoteDocumentTemplate struct {
	Name            string   `json:"name"`
	Language        string   `json:"language"`
	RendererVersion string   `json:"renderer_version"`
	Title           string   `json:"title"`
	Sections        []string `json:"sections"`
	FooterNote      string   `json:"footer_note"`
}

// OrderDocumentTemplate is the layout of an export sales contract or a proforma invoice for the fixed
// order-text renderer: its kind, language, title, the order of its sections, its clauses, a footer
// note and, from order-text/0.2.0, the company's receiving accounts it prints, one per currency
// (receiving_account.go; omitted when none, so earlier templates keep their content hash).
type OrderDocumentTemplate struct {
	Name            string   `json:"name"`
	DocumentKind    string   `json:"document_kind"`
	Language        string   `json:"language"`
	RendererVersion string   `json:"renderer_version"`
	Title           string   `json:"title"`
	Sections        []string `json:"sections"`
	Clauses         []string `json:"clauses"`
	FooterNote      string   `json:"footer_note"`
	BankAccounts    []string `json:"bank_accounts,omitempty"`
}

// ShipmentDocumentTemplate is the layout of a commercial invoice or a packing list for the fixed
// shipment-text renderer (WBS S5-08, D-12): its kind, language, title, the order of its sections,
// its clauses, a footer note and, from shipment-text/0.2.0, the receiving accounts of a commercial
// invoice, as an OrderDocumentTemplate has them.
type ShipmentDocumentTemplate struct {
	Name            string   `json:"name"`
	DocumentKind    string   `json:"document_kind"`
	Language        string   `json:"language"`
	RendererVersion string   `json:"renderer_version"`
	Title           string   `json:"title"`
	Sections        []string `json:"sections"`
	Clauses         []string `json:"clauses"`
	FooterNote      string   `json:"footer_note"`
	BankAccounts    []string `json:"bank_accounts,omitempty"`
}

// PurchaseOrderDocumentTemplate is the layout of the purchase order a supplier is sent, for the fixed
// purchase-text renderer (S8 round 2): its language, title, the order of its sections, its clauses and a
// footer note.
type PurchaseOrderDocumentTemplate struct {
	Name            string   `json:"name"`
	Language        string   `json:"language"`
	RendererVersion string   `json:"renderer_version"`
	Title           string   `json:"title"`
	Sections        []string `json:"sections"`
	Clauses         []string `json:"clauses"`
	FooterNote      string   `json:"footer_note"`
}

// CreditPolicy is how customer credit is limited: the default limit of a new customer, the
// accepted sources of a limit, the approval levels by the largest excess each may approve, how
// many days a payment may be overdue and, since S5, whether document-controlled payments are
// secured, how long reservations and decisions stay valid and whether two top-tier approvers
// release an excess above the highest tier. Amounts are in Currency. The S5 members are omitted
// when false or 0, so a policy published before they existed keeps its content hash.
type CreditPolicy struct {
	Name                    string               `json:"name"`
	Currency                string               `json:"currency"`
	DefaultLimit            string               `json:"default_limit"`
	LimitSources            []string             `json:"limit_sources"`
	ApprovalTiers           []CreditApprovalTier `json:"approval_tiers"`
	OverdueToleranceDays    int                  `json:"overdue_tolerance_days"`
	DocumentsSecured        bool                 `json:"documents_secured,omitempty"`
	ReservationValidityDays int                  `json:"reservation_validity_days,omitempty"`
	DecisionValidityDays    int                  `json:"decision_validity_days,omitempty"`
	TwoApproversAboveTop    bool                 `json:"two_approvers_above_top,omitempty"`
}

// CreditApprovalTier is one approval level and the largest credit excess it may approve.
type CreditApprovalTier struct {
	Level     string `json:"level"`
	MaxAmount string `json:"max_amount"`
}

// TemplateFields are the fields a plain-text document template may name (Python FIELDS).
var TemplateFields = []string{"company.name", "customer.name", "document.number", "document.date", "lines.summary",
	"quote.total", "quote.currency"}

// zone reports whether tz is an IANA time zone; "Local" depends on the host and is not one.
func zone(tz string) bool {
	if tz == "Local" {
		return false
	}
	_, err := time.LoadLocation(tz)
	return err == nil
}

// ratio parses a FactorFormat value and reports whether it lies in [0, 1].
func ratio(s string) bool {
	d, err := kernel.ParseDecimal(s, kernel.FactorFormat)
	return err == nil && d.Sign() >= 0 && d.Cmp(kernel.DecimalFromInt(1)) <= 0
}

// LegalTerms are the governing law, whether the CISG applies, the contract-formation rule and the
// dispute resolution of a quotation and its contract (WBS S3-17, G0 F-02).
type LegalTerms struct {
	Name              string            `json:"name"`
	GoverningLaw      string            `json:"governing_law"`
	CISG              string            `json:"cisg"`
	FormationRule     string            `json:"formation_rule"`
	DisputeResolution DisputeResolution `json:"dispute_resolution"`
}

// DisputeResolution is arbitration (institution, seat, language) or litigation (court).
type DisputeResolution struct {
	Method      string `json:"method"`
	Institution string `json:"institution,omitempty"`
	Seat        string `json:"seat,omitempty"`
	Language    string `json:"language,omitempty"`
	Court       string `json:"court,omitempty"`
}

// ScreeningRegulation is the screening lists a company enables, its re-screening interval and the
// country programme lists it enables (S5R-D38), which are omitted when there are none, so a
// regulation published before they existed keeps its content hash.
type ScreeningRegulation struct {
	Lists                []ScreeningList `json:"lists"`
	RescreenIntervalDays int             `json:"rescreen_interval_days"`
	Programmes           []ScreeningList `json:"programmes,omitempty"`
}

// ScreeningList is one enabled list; a foreign list carries the EVD source of the tenant's legal
// confirmation.
type ScreeningList struct {
	ListCode                    string `json:"list_code"`
	Jurisdiction                string `json:"jurisdiction"`
	LegalConfirmationEvidenceID string `json:"legal_confirmation_evidence_id,omitempty"`
}

// ExportTaxPolicy is the export tax refund method that applies to the company's exports, the
// policy documents it rests on and the EVD source of the professional review that verified it
// (CN-D02, CN-R08; CN-AT12).
type ExportTaxPolicy struct {
	Name                         string `json:"name"`
	RefundMethod                 string `json:"refund_method"`
	PolicyBasis                  string `json:"policy_basis"`
	ProfessionalReviewEvidenceID string `json:"professional_review_evidence_id"`
}

// Validate judges content the contract admitted (Python foundation.validate): a validity that ends
// after it starts; a currency or unit whose config_id is its code; an exchange rate between two
// currencies with a positive rate observed no later than it becomes valid; a conversion between
// two units with a positive factor; payment stages with distinct IDs and positive percentages
// summing to 100, held against the shipping documents only when due after shipment; time zones that
// exist; tax rates and margins in [0, 1], no rate where tax does not apply; a target margin below 1
// and not below the minimum margin; a positive sales price for a positive basis quantity; a
// template whose placeholders are exactly its fixed fields; credit tiers ascending, at known levels.
//
// It judges the content of a revision being saved or published, never a stored revision that is
// read: since S5R (POL-INV-006) a new revision states officially assigned country codes (S5R-D15),
// a contract insurance percentage of at least 110 (S5R-D06) and one of the four statutory refund
// methods (S5R-D14), and its foreign programme lists carry their legal confirmation (S5R-D38);
// credit tiers name the role templates that decide credit (S5R-D30). A revision published before
// stays readable as it is.
func Validate(id string, c Content) error {
	if c.Data() == nil {
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/data", "")
	}
	if !c.Validity().Valid() {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/valid_until", "")
	}
	invalid := func(path string) error { return kernel.Reject(kernel.CodeInvalidKnownValue, path, "") }
	switch c.Kind {
	case KindCompanyProfile:
		if !kernel.ValidCountryCode(c.CompanyProfile.Country) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/country", "Not an officially assigned ISO 3166-1 code")
		}
		if !zone(c.CompanyProfile.TimeZone) {
			return invalid("/args/data/time_zone")
		}
	case KindCurrency:
		if id != c.Currency.Code {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/id", "Currency id must equal its code")
		}
	case KindUnit:
		if id != c.Unit.Code {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/id", "Unit id must equal its code")
		}
	case KindUnitConversion:
		u := c.UnitConversion
		if u.FromUnit == u.ToUnit {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/to_unit", "A unit converts into another unit")
		}
		if f, err := kernel.ParseDecimal(u.Factor, kernel.FactorFormat); err != nil || f.Sign() <= 0 {
			return invalid("/args/data/factor")
		}
	case KindFXRate:
		x := c.FXRate
		if x.FromCurrency == x.ToCurrency {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/to_currency", "Same currency is an explicit 1, not a rate")
		}
		if rate, err := kernel.ParseDecimal(x.Rate, kernel.FactorFormat); err != nil || rate.Sign() <= 0 {
			return invalid("/args/data/rate")
		}
		if c.ValidUntil.IsZero() {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/valid_until", "An exchange rate expires")
		}
		observed, err := kernel.ParseTimestamp(x.ObservedAt)
		if err != nil || observed.After(c.ValidFrom) {
			return invalid("/args/data/observed_at")
		}
	case KindCalendar:
		if !zone(c.Calendar.TimeZone) {
			return invalid("/args/data/time_zone")
		}
	case KindTradeTerms:
		return checkInsurance(c.TradeTerms)
	case KindPaymentTerms:
		if err := checkStages(c.PaymentTerms.Stages); err != nil {
			return err
		}
		if err := checkReleaseControl(c.PaymentTerms.Stages); err != nil {
			return err
		}
		return checkInstruments(c.PaymentTerms.Stages)
	case KindTaxProfile:
		t := c.TaxProfile
		if !ratio(t.Rate) {
			return invalid("/args/data/rate")
		}
		if t.PriceBasis == PriceBasisNotApplicable && !kernel.MustDecimal(t.Rate).IsZero() {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/rate", "No rate where tax does not apply")
		}
	case KindPricingPolicy:
		if !ratio(c.PricingPolicy.MinimumMargin) {
			return invalid("/args/data/minimum_margin")
		}
		return checkTargetMargin(c.PricingPolicy)
	case KindSalesPrice:
		return checkSalesPrice(c.SalesPrice)
	case KindContainerSpec:
		return checkContainerSpec(c.ContainerSpec)
	case KindGLPostingProfile:
		return checkPostingProfile(c.GLPostingProfile)
	case KindBankStatementLayout:
		return checkStatementLayout(c.BankStatementLayout)
	case KindNumberSequence:
		if !zone(c.NumberSequence.TimeZone) {
			return invalid("/args/data/time_zone")
		}
		return checkNumberTemplate(c.NumberSequence)
	case KindDocumentTemplate:
		return checkTemplate(c.DocumentTemplate)
	case KindCreditPolicy:
		return checkCredit(c.CreditPolicy)
	case KindScreeningRegulation:
		r := c.ScreeningRegulation
		if err := checkConfirmations(r.Lists, "/args/data/lists"); err != nil {
			return err
		}
		return checkConfirmations(r.Programmes, "/args/data/programmes")
	case KindLegalTerms:
		law, _, _ := strings.Cut(c.LegalTerms.GoverningLaw, "-")
		if !kernel.ValidCountryCode(law) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/governing_law", "Not an officially assigned ISO 3166-1 code")
		}
		return checkFormation(c.LegalTerms)
	case KindExportTaxPolicy:
		if c.ExportTaxPolicy.RefundMethod == RefundNotApplicable {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/refund_method",
				"State exempt or taxable: not_applicable is kept for revisions published before S5R only")
		}
	}
	return nil
}

// checkTargetMargin requires a target margin, when the policy states one, from 0 up to but excluding
// 1 and not below the minimum margin (owner decision 2026-11-18): a price is the cost divided by one
// minus the target margin, which a margin of 1 does not define, and a target under the floor would
// propose prices that need the margin exception.
func checkTargetMargin(p *PricingPolicy) error {
	if p.TargetMargin == "" {
		return nil
	}
	target, err := kernel.ParseDecimal(p.TargetMargin, kernel.FactorFormat)
	if err != nil || target.Cmp(kernel.DecimalFromInt(1)) >= 0 {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/target_margin", "A target margin is at least 0 and below 1")
	}
	if minimum, err := kernel.ParseDecimal(p.MinimumMargin, kernel.FactorFormat); err != nil || target.Cmp(minimum) < 0 {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/target_margin", "A target margin is not below the minimum margin")
	}
	return nil
}

// checkSalesPrice requires a positive unit price and a positive price basis quantity (owner decision
// 2026-11-18): a price of zero is no price, and a price is for some quantity.
func checkSalesPrice(p *SalesPrice) error {
	if price, err := kernel.ParseDecimal(p.UnitPrice, kernel.PriceFormat); err != nil || price.Sign() <= 0 {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/unit_price", "A sales price is positive")
	}
	if basis, err := kernel.ParseDecimal(p.PriceBasisQuantity, kernel.QuantityFormat); err != nil || basis.Sign() <= 0 {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/price_basis_quantity", "A price basis quantity is positive")
	}
	return nil
}

// ContainerSpec is what the company plans a full container load with (apparel design 5.4, APP-D06):
// the net volume a container of ContainerType takes in CBM and the payload it carries in KG. The
// numbers are the company's, by carrier or customer; the design's example is 40HQ at 68 CBM and
// 26,000 KG. ContainerType is fixed by the first publication.
type ContainerSpec struct {
	Name          string `json:"name"`
	ContainerType string `json:"container_type"`
	NetVolumeCbm  string `json:"net_volume_cbm"`
	PayloadKg     string `json:"payload_kg"`
}

// checkContainerSpec requires a positive net volume and a positive payload: a container that takes
// nothing is not a specification.
func checkContainerSpec(p *ContainerSpec) error {
	if v, err := kernel.ParseDecimal(p.NetVolumeCbm, kernel.QuantityFormat); err != nil || v.Sign() <= 0 {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/net_volume_cbm", "A container's net volume is positive")
	}
	if v, err := kernel.ParseDecimal(p.PayloadKg, kernel.QuantityFormat); err != nil || v.Sign() <= 0 {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/payload_kg", "A container's payload is positive")
	}
	return nil
}

// GLPostingProfile maps STL's facts to the accounts of the company's external general ledger (WBS
// S7-08): the account of each posting role, the expense accounts of fee categories and the ledger's
// accounts of the company's bank accounts. TargetSystem and BookCurrency are fixed by the first
// publication.
type GLPostingProfile struct {
	Name           string                 `json:"name"`
	TargetSystem   string                 `json:"target_system"`
	BookCurrency   string                 `json:"book_currency"`
	TimeZone       string                 `json:"time_zone"`
	VoucherWord    string                 `json:"voucher_word"`
	Accounts       []PostingAccount       `json:"accounts"`
	ChargeExpenses []ChargeExpenseAccount `json:"charge_expenses,omitempty"`
	BankAccounts   []LedgerBankAccount    `json:"bank_accounts,omitempty"`
}

// PostingAccount is the account of one posting role and the auxiliary dimensions it takes.
type PostingAccount struct {
	Role       string   `json:"role"`
	Code       string   `json:"code"`
	Dimensions []string `json:"dimensions,omitempty"`
}

// ChargeExpenseAccount is the expense account of the charges of one fee category.
type ChargeExpenseAccount struct {
	FeeCategoryID string   `json:"fee_category_id"`
	Code          string   `json:"code"`
	Dimensions    []string `json:"dimensions,omitempty"`
}

// LedgerBankAccount is the ledger's account of one of the company's bank accounts.
type LedgerBankAccount struct {
	BankAccountID string `json:"bank_account_id"`
	Code          string `json:"code"`
}

// checkPostingProfile requires a time zone that exists and one set of dimensions for each account
// code: the dimensions belong to the ledger's account, so a code named for two roles takes the same
// ones in both.
func checkPostingProfile(p *GLPostingProfile) error {
	if !zone(p.TimeZone) {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/time_zone", "Not an IANA time zone")
	}
	taken := map[string][]string{}
	same := func(path, code string, dimensions []string) error {
		d := slices.Sorted(slices.Values(dimensions))
		if other, ok := taken[code]; ok && !slices.Equal(other, d) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, path, "Account "+code+" takes other dimensions where the profile names it before")
		}
		taken[code] = d
		return nil
	}
	for i, a := range p.Accounts {
		if err := same("/args/data/accounts/"+strconv.Itoa(i)+"/dimensions", a.Code, a.Dimensions); err != nil {
			return err
		}
	}
	for i, a := range p.ChargeExpenses {
		if err := same("/args/data/charge_expenses/"+strconv.Itoa(i)+"/dimensions", a.Code, a.Dimensions); err != nil {
			return err
		}
	}
	for i, a := range p.BankAccounts {
		if err := same("/args/data/bank_accounts/"+strconv.Itoa(i)+"/code", a.Code, nil); err != nil {
			return err
		}
	}
	return nil
}

// BankStatementLayout is how the table a bank exports of an account is read (WBS S8-03): its encoding, the rows around
// the lines, the headings of its columns and how it writes dates, amounts and their sign.
type BankStatementLayout struct {
	Name          string           `json:"name"`
	Encoding      string           `json:"encoding"`
	SkipRows      int              `json:"skip_rows,omitempty"`
	SkipLastRows  int              `json:"skip_last_rows,omitempty"`
	Columns       StatementColumns `json:"columns"`
	DateFormat    string           `json:"date_format"`
	ThousandsMark string           `json:"thousands_mark"`
	DecimalMark   string           `json:"decimal_mark"`
	Sign          string           `json:"sign"`
}

// StatementColumns are the headings of a table's columns, "" for one the table does not have.
type StatementColumns struct {
	BookingDate         string `json:"booking_date"`
	ValueDate           string `json:"value_date,omitempty"`
	Amount              string `json:"amount,omitempty"`
	Debit               string `json:"debit,omitempty"`
	Credit              string `json:"credit,omitempty"`
	Balance             string `json:"balance,omitempty"`
	Reference           string `json:"reference,omitempty"`
	CounterpartyName    string `json:"counterparty_name,omitempty"`
	CounterpartyAccount string `json:"counterparty_account,omitempty"`
	Text                string `json:"text,omitempty"`
	Account             string `json:"account,omitempty"`
	Currency            string `json:"currency,omitempty"`
}

// checkStatementLayout requires the amount once — in one column, or in a debit and a credit column — each heading for one
// column, marks that differ, and a sign that says of these columns which money came in.
func checkStatementLayout(l *BankStatementLayout) error {
	refuse := func(member, reason string) error {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/"+member, reason)
	}
	c := l.Columns
	split := c.Debit != "" && c.Credit != ""
	if (c.Amount != "") == split || (c.Debit != "") != (c.Credit != "") {
		return refuse("columns", "Name the column of the amount, or the debit and the credit column")
	}
	seen := map[string]bool{"": true}
	for _, h := range []struct{ member, heading string }{{"booking_date", c.BookingDate}, {"value_date", c.ValueDate}, {"amount", c.Amount},
		{"debit", c.Debit}, {"credit", c.Credit}, {"balance", c.Balance}, {"reference", c.Reference}, {"counterparty_name", c.CounterpartyName},
		{"counterparty_account", c.CounterpartyAccount}, {"text", c.Text}, {"account", c.Account}, {"currency", c.Currency}} {
		if seen[h.heading] && h.heading != "" {
			return refuse("columns/"+h.member, "The heading stands for another column already")
		}
		seen[h.heading] = true
	}
	switch {
	case l.ThousandsMark == l.DecimalMark:
		return refuse("thousands_mark", "The thousands mark is not the decimal mark")
	case !split && l.Sign == "by_column":
		return refuse("sign", "One amount column says money in and money out by its sign: credit_positive or debit_positive")
	case split && l.Sign == "debit_positive":
		return refuse("sign", "A debit and a credit column take by_column, or credit_positive when money out is written with a minus")
	}
	return nil
}

// checkConfirmations requires the tenant's legal confirmation of every foreign list at path
// (ADR-BR-017, SR-19): a foreign screening list or programme list is off without it.
func checkConfirmations(lists []ScreeningList, path string) error {
	for i, l := range lists {
		if l.Jurisdiction == JurisdictionForeign && l.LegalConfirmationEvidenceID == "" {
			return kernel.Reject(kernel.CodeInvalidKnownValue, path+"/"+strconv.Itoa(i)+"/legal_confirmation_evidence_id",
				"A foreign list needs the tenant's legal confirmation")
		}
	}
	return nil
}

// checkInsurance requires a contract insurance percentage, when the terms state one, of at least
// 110 % of the invoice value (S5R-D06).
func checkInsurance(t *TradeTerms) error {
	if t.InsurancePercent == "" {
		return nil
	}
	p, err := kernel.ParseDecimal(t.InsurancePercent, kernel.FactorFormat)
	if err != nil || p.Cmp(MinInsurancePercent) < 0 {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/insurance_percent", "The insured amount is at least 110 % of the invoice value")
	}
	return nil
}

// checkFormation requires the contract-formation rule where the legal terms fix it (WBS S3-17): when
// the CISG applies an acceptance takes effect when it reaches the offeror and the contract is
// concluded then (CISG Art. 18(2), 23), and so under PRC law (Civil Code Art. 137, 483, 484). For
// another law without the CISG the rule is the publisher's statement.
func checkFormation(l *LegalTerms) error {
	if l.FormationRule != FormationArrival && (l.CISG == CISGApplies || l.GoverningLaw == GoverningLawCN) {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/formation_rule",
			"Under the CISG and under PRC law an acceptance takes effect when it reaches the offeror")
	}
	return nil
}

// CheckCitedEvidence requires a publication to cite, among its evidence, the sources the content
// rests on, so the publisher must be able to read them like the rest of the evidence (Context Map
// R63): a screening regulation's legal confirmation of every list and programme list that has one
// (ADR-BR-017, S5R-D38), and an export tax policy's professional review (CN-D02).
func CheckCitedEvidence(c Content, evidence []string) error {
	switch c.Kind {
	case KindScreeningRegulation:
		r := c.ScreeningRegulation
		for _, l := range slices.Concat(r.Lists, r.Programmes) {
			if id := l.LegalConfirmationEvidenceID; id != "" && !slices.Contains(evidence, id) {
				return kernel.Reject(kernel.CodeReferenceInvalid, "/args/evidence_ids",
					"Cite the legal confirmation of screening list "+l.ListCode)
			}
		}
	case KindExportTaxPolicy:
		if !slices.Contains(evidence, c.ExportTaxPolicy.ProfessionalReviewEvidenceID) {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/evidence_ids", "Cite the professional review of the export tax policy")
		}
	}
	return nil
}

// checkReleaseControl allows release control documents only on a stage due after shipment: the
// shipping documents exist only once the goods have shipped, and a stage due earlier is paid before
// they do (S5 D-5, STL-INV-003 scope documents).
func checkReleaseControl(stages []PaymentStage) error {
	for i, s := range stages {
		if s.ReleaseControl == ReleaseControlDocuments && s.Trigger != TriggerAfterShipment {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/stages/"+strconv.Itoa(i)+"/release_control",
				"Only a stage due after shipment is paid against the shipping documents")
		}
	}
	return nil
}

// checkInstruments allows a payment instrument only on a stage due after shipment, and with the
// release control it implies (WBS S8-01): a letter of credit and a collection against payment are
// paid for the documents, which therefore stay under control; under a collection against acceptance
// the documents go for a signed draft, so the stage is on open account and nothing holds them.
func checkInstruments(stages []PaymentStage) error {
	for i, s := range stages {
		if s.Instrument == "" {
			continue
		}
		at := "/args/data/stages/" + strconv.Itoa(i)
		documents := s.ReleaseControl == ReleaseControlDocuments
		switch {
		case s.Trigger != TriggerAfterShipment:
			return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/instrument",
				"A letter of credit or a collection pays a stage due after shipment: its documents exist only then")
		case s.Instrument == InstrumentDocumentsAgainstAcceptance && documents:
			return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/release_control",
				"Documents against acceptance go against a signed draft, not a payment: the stage carries no release control")
		case s.Instrument != InstrumentDocumentsAgainstAcceptance && !documents:
			return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/release_control",
				"A stage paid by letter of credit or against documents carries the release control documents")
		}
	}
	return nil
}

// checkStages enforces POL-INV-004: distinct stage IDs, every percentage above 0 and exactly 100 in
// total, compared exactly.
func checkStages(stages []PaymentStage) error {
	seen := map[string]bool{}
	for _, s := range stages {
		if seen[s.StageID] {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/stages", "Stage IDs must be distinct")
		}
		seen[s.StageID] = true
	}
	total := kernel.DecimalFromInt(0)
	for _, s := range stages {
		// The contract admitted PercentFormat; FactorFormat accepts every such string.
		p, err := kernel.ParseDecimal(s.Percent, kernel.FactorFormat)
		if err != nil || p.Sign() <= 0 {
			return reject(CodePaymentTotalMismatch, "/args/data/stages")
		}
		total = total.Add(p)
	}
	if !total.Equal(kernel.DecimalFromInt(100)) {
		return reject(CodePaymentTotalMismatch, "/args/data/stages")
	}
	return nil
}

// checkTemplate requires the placeholders of a plain-text template to be exactly its declared
// fields (Python TEMPLATE_INVALID): no format specification, conversion, attribute or index, and no
// unbalanced brace.
func checkTemplate(t *DocumentTemplate) error {
	names, ok := TemplateFieldNames(t.TemplateText)
	if !ok {
		return reject(CodeTemplateInvalid, "/args/data/template_text")
	}
	used := slices.Compact(slices.Sorted(slices.Values(names)))
	declared := slices.Compact(slices.Sorted(slices.Values(t.FieldNames)))
	if !slices.Equal(used, declared) {
		return reject(CodeTemplateInvalid, "/args/data/field_names")
	}
	return nil
}

// TemplateFieldNames parses text as a plain-text template: literal text, "{{" and "}}" for literal
// braces and "{field}" placeholders, each exactly one of TemplateFields. It returns the fields in
// order of appearance and false for anything else, which Python's string.Formatter either rejects or
// would evaluate (format specifications, conversions, attributes, indexes).
func TemplateFieldNames(text string) ([]string, bool) {
	var names []string
	for i := 0; i < len(text); {
		switch text[i] {
		case '{':
			if i+1 < len(text) && text[i+1] == '{' {
				i += 2
				continue
			}
			end := strings.IndexByte(text[i+1:], '}')
			if end < 0 {
				return nil, false
			}
			field := text[i+1 : i+1+end]
			if !slices.Contains(TemplateFields, field) {
				return nil, false
			}
			names = append(names, field)
			i += end + 2
		case '}':
			if i+1 < len(text) && text[i+1] == '}' {
				i += 2
				continue
			}
			return nil, false
		default:
			i++
		}
	}
	return names, true
}

// checkCredit requires a non-negative default limit, positive tier amounts that strictly ascend and
// distinct tier levels, each one of CreditApprovalLevels (S5R-D30: a level that matches no role
// template would give nobody its tier). The currency's minor units are checked with the references.
func checkCredit(p *CreditPolicy) error {
	if _, err := kernel.ParseDecimal(p.DefaultLimit, amountFormat); err != nil {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/default_limit", "")
	}
	levels := map[string]bool{}
	var previous kernel.Decimal
	for i, t := range p.ApprovalTiers {
		at := "/args/data/approval_tiers/" + strconv.Itoa(i)
		if levels[t.Level] {
			return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/level", "Approval levels must be distinct")
		}
		levels[t.Level] = true
		amount, err := kernel.ParseDecimal(t.MaxAmount, amountFormat)
		if err != nil || amount.Sign() <= 0 || (i > 0 && amount.Cmp(previous) <= 0) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/max_amount", "Tier amounts are positive and ascend")
		}
		previous = amount
	}
	for i, t := range p.ApprovalTiers {
		if !slices.Contains(CreditApprovalLevels, t.Level) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/approval_tiers/"+strconv.Itoa(i)+"/level",
				"An approval level is a role template that decides credit: "+strings.Join(CreditApprovalLevels, ", "))
		}
	}
	return nil
}

// amountFormat bounds an amount before its currency is known: 4 is the largest number of minor
// units a currency has, and |minor| < 10^24.
var amountFormat = kernel.DecimalFormat{IntDigits: kernel.MaxMinorDigits - 4, Scale: 4}

// Reference is one configuration a content refers to, at the path of the save request: by ID
// (Revision 0), meaning the revision in force when the content is used, or an exact revision.
type Reference struct {
	Path     string
	Kind     Kind
	ID       string
	Revision int64
}

// References returns what c refers to. Currencies and units are named by code: their meaning never
// changes (POL-INV-002). Tax profiles, calendars and a company's default legal terms are named by
// exact revision. A fee category a tax application applies to is named by ID, and so are the fee
// categories and bank accounts a posting profile maps and the bank accounts a document template
// prints; a SKU, a party or a company is not a configuration.
func (c Content) References() []Reference {
	var out []Reference
	byID := func(path string, kind Kind, id string) {
		out = append(out, Reference{Path: path, Kind: kind, ID: id})
	}
	exact := func(path string, r *Ref) {
		if r != nil {
			out = append(out, Reference{Path: path, Kind: Kind(r.Kind), ID: r.ConfigID, Revision: r.Revision})
		}
	}
	switch c.Kind {
	case KindCompanyProfile:
		byID("/args/data/base_currency", KindCurrency, c.CompanyProfile.BaseCurrency)
		exact("/args/data/default_legal_terms", c.CompanyProfile.DefaultLegalTerms)
	case KindUnitConversion:
		byID("/args/data/from_unit", KindUnit, c.UnitConversion.FromUnit)
		byID("/args/data/to_unit", KindUnit, c.UnitConversion.ToUnit)
	case KindFXRate:
		byID("/args/data/from_currency", KindCurrency, c.FXRate.FromCurrency)
		byID("/args/data/to_currency", KindCurrency, c.FXRate.ToCurrency)
	case KindTradeTerms:
		exact("/args/data/delivery/calendar", c.TradeTerms.Delivery.Calendar)
	case KindPaymentTerms:
		exact("/args/data/calendar", c.PaymentTerms.Calendar)
	case KindTaxApplication:
		a := c.TaxApplication
		if a.SubjectKind == SubjectFeeCategory {
			byID("/args/data/subject_id", KindFeeCategory, a.SubjectID)
		}
		exact("/args/data/tax_profile", &a.TaxProfile)
	case KindPricingPolicy:
		byID("/args/data/calculation_currency", KindCurrency, c.PricingPolicy.CalculationCurrency)
		exact("/args/data/tax_profile", &c.PricingPolicy.TaxProfile)
	case KindBankAccount:
		byID("/args/data/currency", KindCurrency, c.BankAccount.Currency)
	case KindCreditPolicy:
		byID("/args/data/currency", KindCurrency, c.CreditPolicy.Currency)
	case KindSalesPrice:
		byID("/args/data/currency", KindCurrency, c.SalesPrice.Currency)
		byID("/args/data/unit", KindUnit, c.SalesPrice.Unit)
	case KindGLPostingProfile:
		p := c.GLPostingProfile
		byID("/args/data/book_currency", KindCurrency, p.BookCurrency)
		for i, a := range p.ChargeExpenses {
			byID("/args/data/charge_expenses/"+strconv.Itoa(i)+"/fee_category_id", KindFeeCategory, a.FeeCategoryID)
		}
		for i, a := range p.BankAccounts {
			byID(ledgerBankPath(i), KindBankAccount, a.BankAccountID)
		}
	}
	for i, id := range c.ReceivingAccounts() {
		byID(receivingPath(i), KindBankAccount, id)
	}
	return out
}

// ledgerBankPath is where a posting profile names its bank account i.
func ledgerBankPath(i int) string {
	return "/args/data/bank_accounts/" + strconv.Itoa(i) + "/bank_account_id"
}

// Target names a referenced configuration: by ID when Revision is 0, otherwise exactly.
type Target struct {
	Kind     Kind
	ID       string
	Revision int64
}

// Target returns what r names.
func (r Reference) Target() Target { return Target{Kind: r.Kind, ID: r.ID, Revision: r.Revision} }

// Fact is the state of one referenced configuration at an instant: the revision in force (by ID)
// or the revision named (exact), and nil Refused when it is in force, or what InForce says against
// it. Rev is nil when no revision is published at the instant.
type Fact struct {
	Rev     *Revision
	Refused error
}

// Facts are the states of the configurations a content refers to, at the instant of a save or a
// publication, and the company of the scope. A target without an entry is not configured.
type Facts struct {
	Company string
	Configs map[Target]Fact
}

// CheckReferences judges what content c of configuration id refers to (Python: every child reference
// is active at save and publication). A company profile is the profile of the scope's company; a
// company's bank account belongs to the scope's company; every reference is configured and in force;
// the units of a conversion measure the same dimension; credit amounts fit their currency's minor
// units; a posting profile maps the company's own bank accounts; a document template prints accounts a
// customer can pay to, one per currency (checkReceiving).
func CheckReferences(id string, c Content, f Facts) error {
	switch c.Kind {
	case KindCompanyProfile:
		if id != f.Company {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/id", "Company profile must identify the current company")
		}
	case KindBankAccount:
		if b := c.BankAccount; b.OwnerKind == OwnerCompany && b.OwnerID != f.Company {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/data/owner_id", "")
		}
	}
	for _, ref := range c.References() {
		fact, known := f.Configs[ref.Target()]
		if !known {
			return kernel.Reject(kernel.CodeReferenceInvalid, ref.Path, "")
		}
		if fact.Refused != nil {
			return Repath(fact.Refused, ref.Path)
		}
	}
	switch c.Kind {
	case KindUnitConversion:
		u := c.UnitConversion
		from := f.Configs[Target{Kind: KindUnit, ID: u.FromUnit}].Rev.Content.Unit
		to := f.Configs[Target{Kind: KindUnit, ID: u.ToUnit}].Rev.Content.Unit
		if from.Dimension != to.Dimension {
			return reject(CodeUnitScopeMismatch, "/args/data/to_unit")
		}
	case KindCreditPolicy:
		p := c.CreditPolicy
		cur := f.Configs[Target{Kind: KindCurrency, ID: p.Currency}].Rev.Content.Currency
		currency, err := kernel.NewCurrency(cur.Code, cur.MinorUnits)
		if err != nil {
			return err
		}
		if _, err = kernel.ParseAmount(currency, p.DefaultLimit); err != nil {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/default_limit", "More digits than the currency's minor units")
		}
		for i, t := range p.ApprovalTiers {
			if _, err = kernel.ParseAmount(currency, t.MaxAmount); err != nil {
				return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/approval_tiers/"+strconv.Itoa(i)+"/max_amount",
					"More digits than the currency's minor units")
			}
		}
	case KindSalesPrice:
		p := c.SalesPrice
		unit := f.Configs[Target{Kind: KindUnit, ID: p.Unit}].Rev.Content.Unit
		if basis, err := kernel.ParseDecimal(p.PriceBasisQuantity, kernel.QuantityFormat); err != nil || !basis.RoundHalfUp(unit.Precision).Equal(basis) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/price_basis_quantity", "More digits than the unit's precision")
		}
	case KindGLPostingProfile:
		for i, a := range c.GLPostingProfile.BankAccounts {
			if b := f.Configs[Target{Kind: KindBankAccount, ID: a.BankAccountID}].Rev.Content.BankAccount; b.OwnerKind != OwnerCompany {
				return kernel.Reject(kernel.CodeReferenceInvalid, ledgerBankPath(i), "Not a bank account of the company")
			}
		}
	case KindOrderDocumentTemplate, KindShipmentDocumentTemplate:
		return checkReceiving(c.ReceivingAccounts(), f)
	}
	return nil
}
