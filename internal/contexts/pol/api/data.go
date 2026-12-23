package api

import (
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Closed values of configuration data, beyond those in api.go.
const (
	DayBasisCalendar = "calendar"
	DayBasisWorking  = "working"

	DeliveryFixedDate = "fixed_date"
	DeliveryLeadTime  = "lead_time"

	AnchorOrderConfirmed    = "order_confirmed"
	AnchorDepositReceived   = "deposit_received"
	AnchorTechnicalApproved = "technical_approved"

	IncotermsEdition2020 = "2020"

	PriceBasisInclusive     = "inclusive"
	PriceBasisExclusive     = "exclusive"
	PriceBasisNotApplicable = "not_applicable"

	RecoveryUnknown        = "unknown"
	RecoveryRecoverable    = "recoverable"
	RecoveryNonrecoverable = "nonrecoverable"

	TaxSideSales    = "sales"
	TaxSidePurchase = "purchase"

	SubjectSKU         = "sku"
	SubjectFeeCategory = "fee_category"

	FeeSidePurchaseCost     = "purchase_cost"
	FeeSideSalesCharge      = "sales_charge"
	InclusionSeparate       = "separate"
	InclusionIncludedInLine = "included_in_line"
	AllocationDocument      = "document"
	AllocationQuantity      = "quantity"
	AllocationValue         = "value"

	OwnerCompany = "company"
	OwnerParty   = "party"

	AccountReceipt = "receipt"
	AccountPayment = "payment"
	AccountBoth    = "both"

	LanguageZhCN         = "zh-CN"
	LanguageEn           = "en"
	QuoteRendererVersion = "quote-text/0.1.0"
	// QuoteRendererVersion020 is quote-text/0.1.0 with an eleventh section, legal_terms, that prints
	// the legal terms a quote seals (WBS S3-17). A quote with legal terms needs a template of it.
	QuoteRendererVersion020 = "quote-text/0.2.0"
	// QuoteRendererVersion030 and QuoteRendererVersion040 print what 0.1.0 and 0.2.0 print with the
	// amounts in the currency's units ("27360.00"), where those two print minor units ("2736000"):
	// what a customer is sent. 0.3.0 is for a quote without legal terms, 0.4.0 for one with.
	QuoteRendererVersion030 = "quote-text/0.3.0"
	QuoteRendererVersion040 = "quote-text/0.4.0"
	// QuoteRendererVersion050 and QuoteRendererVersion060 print a quote in the words a customer reads: numbered
	// lines, amounts with thousands separators, days, the validity in a named time zone and the payment plan in
	// words, and none of our IDs, revisions and hashes. 0.5.0 is for a quote without legal terms, 0.6.0 for one with.
	QuoteRendererVersion050 = "quote-text/0.5.0"
	QuoteRendererVersion060 = "quote-text/0.6.0"
	QuoteSectionLegalTerms  = "legal_terms"
	OrderRendererVersion    = "order-text/0.1.0"
	// OrderRendererVersion020 is order-text/0.1.0 with one more section, bank, that says where to pay: the
	// template's receiving account in the order's currency (BankAccounts).
	OrderRendererVersion020 = "order-text/0.2.0"
	// OrderRendererVersion030 has the sections of order-text/0.2.0, in the words a customer reads (as
	// QuoteRendererVersion050); which revision of the account it prints is in the document's record.
	OrderRendererVersion030 = "order-text/0.3.0"

	// Document kinds of an order document template.
	OrderDocumentSalesContract   = "sales_contract"
	OrderDocumentProformaInvoice = "proforma_invoice"

	// ShipmentRendererVersion is FUL's fixed renderer of commercial invoices and packing lists (WBS
	// S5-08, S5 D-12).
	ShipmentRendererVersion = "shipment-text/0.1.0"
	// ShipmentRendererVersion020 is shipment-text/0.1.0 with the section bank of OrderRendererVersion020, for
	// a commercial invoice only: a packing list asks for no money.
	ShipmentRendererVersion020 = "shipment-text/0.2.0"
	// ShipmentRendererVersion030 prints both kinds in the words a customer reads, in en and zh-CN (as
	// OrderRendererVersion030): a commercial invoice with the section bank, a packing list without.
	ShipmentRendererVersion030 = "shipment-text/0.3.0"
	// DocumentSectionBank is the section that prints where to pay: of order-text and of a commercial invoice's
	// shipment-text, from 0.2.0.
	DocumentSectionBank = "bank"
	// Document kinds of a shipment document template. A commercial invoice is numbered as an
	// invoice (DocumentTypeInvoice), a packing list as a packing list (DocumentTypePackingList).
	ShipmentDocumentCommercialInvoice = "commercial_invoice"
	ShipmentDocumentPackingList       = "packing_list"

	// Export tax refund methods of an export_tax_policy (CN-R08: 免、抵、退 are different results), the
	// four VAT treatments of exports the law defines (财税〔2012〕39号; S5R-D14, POL-INV-006):
	// exempt_credit_refund is 免抵退 (a manufacturer), exempt_refund is 免退 (a trading company, the
	// first customer's method), exempt is 免税 (exempt without refund) and taxable is 征税 (taxed as a
	// domestic sale). A refund case of CNX serves exempt_credit_refund and exempt_refund (purpose
	// export_refund) or keeps the records of an exempt export (export_exemption); a taxable export
	// opens no case. not_applicable, which S5 used for both exempt and taxable, stays readable on the
	// revisions that carry it, and a new revision may not state it. Which method applies is the
	// professional review's finding (CN-D02); Brant records it and computes no tax (CN-E01).
	RefundExemptCreditRefund = "exempt_credit_refund"
	RefundExemptRefund       = "exempt_refund"
	RefundExempt             = "exempt"
	RefundTaxable            = "taxable"
	RefundNotApplicable      = "not_applicable"

	// DefaultInsurancePercent is the contract insurance percentage of trade terms that state none,
	// and MinInsurancePercent the lowest one a revision may state: the insured amount of a CIF or CIP
	// shipment is at least 110 % of the invoice value (Incoterms 2020 A5, UCP 600 Art. 28(f)(ii);
	// S5R-D06, POL-INV-006).
	DefaultInsurancePercent = "110"
	MinInsurancePercent     = "110"

	LimitSourceInternalAssessment = "internal_assessment"
	LimitSourceSinosureBuyerLimit = "sinosure_buyer_limit"

	// Legal terms (legal_terms, WBS S3-17).
	CISGApplies        = "applies"
	CISGExcluded       = "excluded"
	FormationArrival   = "arrival"
	FormationDispatch  = "dispatch"
	DisputeArbitration = "arbitration"
	DisputeLitigation  = "litigation"
	// GoverningLawCN is the law of the People's Republic of China.
	GoverningLawCN = "CN"
)

// Limits of configuration data.
const (
	MaxHolidays        = 3660
	MaxCreditTiers     = 10
	maxDays            = 3650
	maxQuoteValidDays  = 365
	maxFXAgeSeconds    = 31536000
	maxTitleCharacters = 2000
	maxNoteCharacters  = 5000
	maxTemplateText    = 50000
	MaxClauses         = 50
	maxClauseChars     = 2000
	minAccountNumber   = 4
	maxAccountNumber   = 64
	// MaxDocumentBankAccounts bounds the receiving accounts a document template names, one per currency.
	MaxDocumentBankAccounts = 10
)

var (
	incoterms      = []string{"EXW", "FCA", "CPT", "CIP", "DAP", "DPU", "DDP", "FAS", "FOB", "CFR", "CIF"}
	anchors        = []string{AnchorOrderConfirmed, AnchorDepositReceived, AnchorTechnicalApproved}
	dayBases       = []string{DayBasisCalendar, DayBasisWorking}
	priceBases     = []string{PriceBasisInclusive, PriceBasisExclusive, PriceBasisNotApplicable}
	recoveries     = []string{RecoveryUnknown, RecoveryRecoverable, RecoveryNonrecoverable}
	taxSides       = []string{TaxSideSales, TaxSidePurchase}
	subjects       = []string{SubjectSKU, SubjectFeeCategory}
	feeCategories  = []string{"goods", "freight", "insurance", "packaging", "inspection", "commission", "bank", "other"}
	feeSides       = []string{FeeSidePurchaseCost, FeeSideSalesCharge}
	inclusions     = []string{InclusionSeparate, InclusionIncludedInLine}
	allocations    = []string{AllocationDocument, AllocationQuantity, AllocationValue}
	owners         = []string{OwnerCompany, OwnerParty}
	accountUses    = []string{AccountReceipt, AccountPayment, AccountBoth}
	languages      = []string{LanguageZhCN, LanguageEn}
	limitSources   = []string{LimitSourceInternalAssessment, LimitSourceSinosureBuyerLimit}
	templateFields = []string{"company.name", "customer.name", "document.number", "document.date", "lines.summary", "quote.total", "quote.currency"}
	quoteSections  = []string{"issuer", "recipient", "identity", "lines", "totals", "terms", "delivery", "payments", "validity", "notes"}
	cisgChoices    = []string{CISGApplies, CISGExcluded}
	formationRules = []string{FormationArrival, FormationDispatch}
	// refundMethods are the methods the contract admits; a new revision may not state not_applicable
	// (POL-INV-006), which only revisions saved before S5R carry.
	refundMethods = []string{RefundExemptCreditRefund, RefundExemptRefund, RefundExempt, RefundTaxable, RefundNotApplicable}

	// governingLaw is an ISO 3166-1 alpha-2 country, optionally with an ISO 3166-2 subdivision
	// (GB-ENG for England and Wales, US-NY for New York).
	governingLaw = regexp.MustCompile(`^[A-Z]{2}(-[A-Z0-9]{1,3})?$`)
	// languageTag is a BCP 47 language tag of a language, an optional script and an optional region.
	languageTag = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-[A-Z]{2})?$`)
	// bic is the form of a business identifier code (ISO 9362, SWIFT code): 8 characters, or 11 with the branch.
	bic           = regexp.MustCompile(`^[A-Z0-9]{8}([A-Z0-9]{3})?$`)
	orderRequired = map[string][]string{
		OrderDocumentSalesContract: {"seller", "buyer", "identity", "lines", "totals", "terms", "delivery", "payments", "clauses", "signatures",
			"notes"},
		OrderDocumentProformaInvoice: {"seller", "buyer", "identity", "lines", "totals", "terms", "delivery", "payments", "notes"},
	}
	orderOptional = map[string][]string{
		OrderDocumentSalesContract:   {"law"},
		OrderDocumentProformaInvoice: {"clauses", "law"},
	}
	// The sections of a shipment document (WBS S5-08, BT12): shipment holds the ports, vessel or
	// flight and dates; lines a commercial invoice's goods, quantities, prices and amounts; packages
	// a packing list's cartons, quantities per carton and net and gross weights and measurements;
	// marks the shipping marks; terms the trade and payment terms.
	shipmentRequired = map[string][]string{
		ShipmentDocumentCommercialInvoice: {"seller", "buyer", "identity", "shipment", "lines", "totals", "terms", "notes"},
		ShipmentDocumentPackingList:       {"seller", "buyer", "identity", "shipment", "packages", "totals", "marks", "notes"},
	}
	shipmentOptional = map[string][]string{
		ShipmentDocumentCommercialInvoice: {"consignee", "notify", "marks", "clauses", "signatures"},
		ShipmentDocumentPackingList:       {"consignee", "notify", "clauses", "signatures"},
	}
)

// AmountFormat is the lexical form of a credit amount before its currency's minor units are known:
// at most 4 fractional digits, and |minor| < 10^24.
var AmountFormat = kernel.DecimalFormat{IntDigits: kernel.MaxMinorDigits - 4, Scale: 4}

// TemplateFields returns the fields a plain-text document template may name.
func TemplateFields() []string { return slices.Clone(templateFields) }

// QuoteSections returns the ten sections of a quote document template of quote-text/0.1.0, 0.3.0 and 0.5.0.
func QuoteSections() []string { return slices.Clone(quoteSections) }

// QuoteSectionsFor returns the sections a quote document template of renderer version lists: the
// ten of quote-text/0.1.0, 0.3.0 and 0.5.0, and those and legal_terms for quote-text/0.2.0, 0.4.0 and
// 0.6.0; nil for another version.
func QuoteSectionsFor(version string) []string {
	switch version {
	case QuoteRendererVersion, QuoteRendererVersion030, QuoteRendererVersion050:
		return QuoteSections()
	case QuoteRendererVersion020, QuoteRendererVersion040, QuoteRendererVersion060:
		return append(QuoteSections(), QuoteSectionLegalTerms)
	}
	return nil
}

// OrderDocumentSections returns the sections an order document template of document kind kind lists
// once each, and those it may list at most once (nil for an unknown kind). The law section is the
// slot of governing law and dispute resolution (WBS S3-17); TRD renders it once an order revision
// binds them.
func OrderDocumentSections(kind string) (required, optional []string) {
	return OrderDocumentSectionsFor(OrderRendererVersion, kind)
}

// OrderDocumentSectionsFor returns the sections of a template of renderer version and document kind kind:
// those of OrderDocumentSections, and from order-text/0.2.0 the required section bank besides (nil for an
// unknown version or kind).
func OrderDocumentSectionsFor(version, kind string) (required, optional []string) {
	required = slices.Clone(orderRequired[kind])
	switch {
	case required == nil:
	case version == OrderRendererVersion:
		return required, slices.Clone(orderOptional[kind])
	case version == OrderRendererVersion020 || version == OrderRendererVersion030:
		return append(required, DocumentSectionBank), slices.Clone(orderOptional[kind])
	}
	return nil, nil
}

// ShipmentDocumentSections returns the sections a shipment document template of document kind kind
// lists once each, and those it may list at most once (nil for an unknown kind).
func ShipmentDocumentSections(kind string) (required, optional []string) {
	return ShipmentDocumentSectionsFor(ShipmentRendererVersion, kind)
}

// ShipmentDocumentSectionsFor returns the sections of a template of renderer version and document kind
// kind: those of ShipmentDocumentSections, and for a commercial invoice from shipment-text/0.2.0 the
// required section bank besides (nil for an unknown version or kind, and for a packing list of 0.2.0).
func ShipmentDocumentSectionsFor(version, kind string) (required, optional []string) {
	required = slices.Clone(shipmentRequired[kind])
	switch {
	case required == nil:
	case version == ShipmentRendererVersion || version == ShipmentRendererVersion030 && kind == ShipmentDocumentPackingList:
		return required, slices.Clone(shipmentOptional[kind])
	case (version == ShipmentRendererVersion020 || version == ShipmentRendererVersion030) && kind == ShipmentDocumentCommercialInvoice:
		return append(required, DocumentSectionBank), slices.Clone(shipmentOptional[kind])
	}
	return nil, nil
}

// ConfigData is the content of one configuration kind; exactly the member of the revision's kind
// is set. Decimals are strings in their contract format, never floats. POL stores every member as
// JSON whose names are the snake_case of the Go field names (MaxFXAgeSeconds is
// max_fx_age_seconds), except a ConfigRef inside data, which is {"kind", "id", "revision"} as
// everywhere in the contract; transports use the same names.
type ConfigData struct {
	CompanyProfile           *CompanyProfile
	Currency                 *Currency
	Unit                     *Unit
	UnitConversion           *UnitConversion
	FXRate                   *FXRate
	Calendar                 *Calendar
	TradeTerms               *TradeTerms
	PaymentTerms             *PaymentTerms
	TaxProfile               *TaxProfile
	TaxApplication           *TaxApplication
	FeeCategory              *FeeCategory
	PricingPolicy            *PricingPolicy
	BankAccount              *BankAccount
	NumberSequence           *NumberSequence
	DocumentTemplate         *DocumentTemplate
	QuoteDocumentTemplate    *QuoteDocumentTemplate
	CreditPolicy             *CreditPolicy
	ScreeningRegulation      *ScreeningRegulation
	LegalTerms               *LegalTerms
	OrderDocumentTemplate    *OrderDocumentTemplate
	ShipmentDocumentTemplate *ShipmentDocumentTemplate
	ExportTaxPolicy          *ExportTaxPolicy
	// SalesPrice (sales_price.go) is left out of a command's request hash when it is not the
	// member set, so the stored requests of every other kind replay with the hash they had.
	SalesPrice *SalesPrice `json:",omitempty"`
	// ContainerSpec (container_spec.go) is left out of a command's request hash when it is not the
	// member set, like SalesPrice.
	ContainerSpec *ContainerSpec `json:",omitempty"`
	// GLPostingProfile (gl_posting_profile.go) is left out of a command's request hash when it is not
	// the member set, like SalesPrice.
	GLPostingProfile *GLPostingProfile `json:",omitempty"`
	// BankStatementLayout (bank_statement_layout.go) is left out of a command's request hash when it is not the
	// member set, like SalesPrice.
	BankStatementLayout *BankStatementLayout `json:",omitempty"`
	// PurchaseOrderDocumentTemplate (purchase_order_document_template.go) is left out of a command's request hash
	// when it is not the member set, like SalesPrice.
	PurchaseOrderDocumentTemplate *PurchaseOrderDocumentTemplate `json:",omitempty"`
}

// CompanyProfile is the company of the scope; its config_id is the company's ID (at most
// MaxConfigIDLength characters), so a company has one profile. DefaultLegalTerms is the tenant's
// default legal terms (G0 walkthrough F-02: 默认 CISG 与中国法，由租户配置): a quote issued by the
// company that names no legal terms of its own seals these at its freeze. Nil: no default is
// configured, and such a quote seals none. Country is an ISO 3166-1 alpha-2 code; a new revision
// states an officially assigned one (kernel.ValidCountryCode: UK for GB is INVALID_KNOWN_VALUE),
// while a revision saved before S5R stays readable with the code it has (S5R-D15, POL-INV-006).
type CompanyProfile struct {
	LegalName         string
	RegistrationNo    string
	Country           string // ISO 3166-1 alpha-2: ^[A-Z]{2}$, officially assigned on a new revision
	Address           string
	BaseCurrency      string // currency code, configured and in force
	TimeZone          string // IANA time zone, such as Asia/Shanghai
	PolicyScope       string
	DefaultLegalTerms *ConfigRef // a legal_terms revision in force, or nil
}

// Currency is an ISO 4217 currency; its config_id is its code. Code, minor units and rounding are
// its meaning, which never changes once published (POL-INV-002).
type Currency struct {
	Code       string // ^[A-Z]{3}$
	Name       string
	MinorUnits int    // 0–4
	Rounding   string // HALF_UP
}

// Unit is a unit of measure; its config_id is its code. Code, dimension and precision are its
// meaning (POL-INV-002).
type Unit struct {
	Code      string // kernel.UnitCode: 1–32 of A–Z, 0–9 and '-'
	Name      string
	Dimension string `enum:"count,mass,length,volume"`
	Precision int    // fractional digits, 0–6
}

// UnitConversion is how many ToUnit make one FromUnit for one SKU at one specification revision; a
// packaging conversion never applies to other SKUs. The SKU is CAT's: CAT is not upstream of POL,
// so POL stores SkuID and SpecRevision as given and the consuming context checks them against CAT.
type UnitConversion struct {
	SkuID        string // identifier
	SpecRevision int64  // the CAT specification revision the factor was verified for, 1 or more
	FromUnit     string // unit code, configured and in force
	ToUnit       string // unit code of the same dimension, configured and in force
	Factor       string // kernel.FactorFormat, positive: one FromUnit is Factor ToUnit
	Basis        string // what the factor was verified against, such as the packaging specification
}

// FXRate is an exchange rate for one direction and one purpose: one unit of FromCurrency is Rate
// units of ToCurrency (POL-INV-003). Its validity interval is the revision's and must be bounded.
type FXRate struct {
	FromCurrency string // currency code
	ToCurrency   string
	Rate         string // kernel.FactorFormat, positive
	Purpose      string `enum:"cost_estimate,quotation,credit,settlement,gl_booking,group_consolidation"`
	SourceName   string
	ObservedAt   string // UTC timestamp, not after the revision's ValidFrom
}

// Calendar is a working calendar: a day is worked when its weekday is and it is no holiday, or when it is one of
// WorkingDates, the weekend days that are worked (调休). POL stores weekdays and dates in ascending order, and leaves
// WorkingDates out of the stored data and of the request hash when there are none, so a calendar saved before they
// existed keeps both.
type Calendar struct {
	TimeZone        string   // IANA time zone
	WorkingWeekdays []int    // ISO weekdays 1 (Monday) – 7 (Sunday), 1–7 distinct
	Holidays        []string // dates YYYY-MM-DD, 0–3660 distinct
	WorkingDates    []string `json:",omitempty"` // dates YYYY-MM-DD, 0–3660 distinct, none of them a holiday
}

// TradeTerms are an Incoterms 2020 rule with its named place and how delivery is dated.
//
// InsurancePercent is the contract insurance percentage (S5R-D06, POL-INV-006): the insured amount
// of a shipment under these terms is at least this percentage of the invoice value; FUL checks the
// insurance policy of a CIF or CIP shipment against it (FUL-INV-005). It is optional, a
// PercentFormat decimal not below MinInsurancePercent; empty means DefaultInsurancePercent
// (ContractInsurancePercent). POL leaves it out of the stored data and of the request hash when it
// is empty, so trade terms saved before it existed keep their content hash and their requests
// replay unchanged.
type TradeTerms struct {
	Incoterm           string `enum:"EXW,FCA,CPT,CIP,DAP,DPU,DDP,FAS,FOB,CFR,CIF"`
	Edition            string // 2020
	NamedPlace         string
	ResponsibilityNote string
	Delivery           Delivery
	InsurancePercent   string `json:",omitempty"` // "" (110) or PercentFormat, at least 110
}

// ContractInsurancePercent returns the contract insurance percentage of the terms: InsurancePercent,
// or DefaultInsurancePercent when they state none (S5R-D06).
func (t TradeTerms) ContractInsurancePercent() (kernel.Decimal, error) {
	if t.InsurancePercent == "" {
		return kernel.ParseDecimal(DefaultInsurancePercent, PercentFormat)
	}
	return kernel.ParseDecimal(t.InsurancePercent, PercentFormat)
}

// Delivery is a fixed date (Kind fixed_date with Date), or a lead time (Kind lead_time) of Days
// after AnchorEvent counted on DayBasis in the Calendar revision; the other kind's fields stay
// empty.
type Delivery struct {
	Kind        string     `enum:"fixed_date,lead_time"`
	Date        string     // fixed_date: YYYY-MM-DD
	AnchorEvent string     `enum:"order_confirmed,deposit_received,technical_approved"` // lead_time
	Days        int        // lead_time: 0–3650
	DayBasis    string     `enum:"calendar,working"` // lead_time
	Calendar    *ConfigRef // lead_time: a calendar revision in force
}

// PaymentTerms are payment stages whose percentages are positive and sum to exactly 100
// (POL-INV-004). Days count on DayBasis in the Calendar revision when one is declared: working
// days need a calendar; without a DayBasis they are calendar days and no calendar is declared.
type PaymentTerms struct {
	Name     string
	Stages   []PaymentStage
	DayBasis string     `enum:"calendar,working"` // or ""
	Calendar *ConfigRef // a calendar revision in force; required for working days
}

// PaymentStage is one stage of PaymentTerms. ReleaseControl documents (S5 D-5, G0 F-04) marks an
// after_shipment stage paid against the shipping documents, which FUL releases only once it is paid
// (PaymentConditionGuard, scope documents); STL treats it as secured, without a credit reservation,
// where the credit policy says so (CreditPolicy.DocumentsSecured). Empty is no release control; POL
// leaves it out of the stored data, so payment terms published before it existed keep their hash.
//
// Instrument (WBS S8-01) is what the customer pays the stage by: empty is a remittance (T/T), which is
// every stage published before it existed and is left out of the stored data and of the command's
// request hash. An instrument is for a stage due after shipment. A letter of credit and documents
// against payment need the documents release control: the documents leave us only for the bank's
// payment. Documents against acceptance carries none: the documents go against a signed draft, so
// the stage is on open account and needs credit. It is the sales side's: a purchase's payment terms
// are not judged by it.
type PaymentStage struct {
	StageID        string
	Percent        string // PercentFormat
	Trigger        string `enum:"order_confirmed,before_shipment,after_shipment,after_invoice"`
	Days           int    // 0–3650
	ReleaseControl string // "" or documents; documents only with trigger after_shipment
	Instrument     string `json:",omitempty" enum:"letter_of_credit,documents_against_payment,documents_against_acceptance"`
}

// TaxProfile is a tax rate, the price basis amounts are quoted on and whether the tax is
// recoverable. A calculation refuses an unknown recovery treatment (TAX_POLICY_UNCONFIRMED). Rates
// are synthetic test parameters until a human publishes a verified one.
type TaxProfile struct {
	Name              string
	Rate              string // kernel.FactorFormat, 0–1; 0 when PriceBasis is not_applicable
	PriceBasis        string `enum:"inclusive,exclusive,not_applicable"`
	RecoveryTreatment string `enum:"unknown,recoverable,nonrecoverable"`
	PolicyBasis       string
}

// TaxApplication is the verified basis on which a tax profile applies to one side of trade and one
// subject, optionally for one party. A purchase-side application never answers for a sale: the
// consuming context checks Side. A SKU (CAT) and a party (PTY) are stored as given; a fee category
// must be configured and in force.
type TaxApplication struct {
	Name         string
	Side         string    `enum:"sales,purchase"`
	SubjectKind  string    `enum:"sku,fee_category"`
	SubjectID    string    // identifier: a SKU ID or a fee_category config_id
	PartyID      string    // "" for every party, or a party ID
	TaxProfile   ConfigRef // a tax_profile revision in force
	Jurisdiction string
	BasisNote    string
}

// FeeCategory classifies a fee: its category, which side of trade it belongs to, whether it is part
// of a line price or charged separately, and how it is allocated.
type FeeCategory struct {
	Name            string
	Category        string `enum:"goods,freight,insurance,packaging,inspection,commission,bank,other"`
	Side            string `enum:"purchase_cost,sales_charge"`
	Inclusion       string `enum:"separate,included_in_line"`
	AllocationBasis string `enum:"document,quantity,value"`
	PolicyBasis     string
}

// PricingPolicy is the basis of cost estimates and quotations.
//
// MinimumMargin is the floor: a quote whose margin (net sales − cost) ÷ net sales is below it needs
// the margin exception (TRD-INV-007). TargetMargin is the margin the company prices for when no
// sales price is in force for a SKU (owner decision 2026-11-18; sales_price.go): TRD's price
// proposal divides a line's unit cost by 1 − TargetMargin, the same definition of margin as the
// floor's (a cost of 5.50 at 0.3125 is 8.00). It is optional, from 0 up to but excluding 1 and
// never below MinimumMargin; a policy without one proposes no price by formula. POL leaves it out
// of the stored data and of the request hash when it is empty, so a pricing policy saved before it
// existed keeps its content hash and its request replays unchanged.
type PricingPolicy struct {
	Name                string
	CalculationCurrency string    // currency code, configured and in force
	MinimumMargin       string    // kernel.FactorFormat, 0–1
	QuoteValidDays      int       // 1–365
	MaxFXAgeSeconds     int64     // 1–31536000: how long before use an exchange rate may be observed
	TaxProfile          ConfigRef // a tax_profile revision in force
	TargetMargin        string    `json:",omitempty"` // "" (none) or kernel.FactorFormat, at least MinimumMargin and below 1
	// Apparel is the company's policy for the apparel quotes and costings under this pricing policy
	// (WBS S7-03; design 10.2 APP-D01, APP-D03). Nil states none and the defaults apply
	// (ApparelPolicyOf). It is left out of the stored data and of the request hash when nil, so a
	// pricing policy saved before it existed keeps its content hash.
	Apparel *ApparelPolicy `json:",omitempty"`
}

// Values of an ApparelPolicy.
const (
	ApparelSampleNone       = "none" // no sample approval is required
	ApparelBlock            = "block"
	ApparelRequiresApproval = "requires_approval"
)

// ApparelPolicy is what a company decides for its apparel business, versioned with the pricing
// policy a quote and its costing bind: RequiredSampleStage is the sample stage an apparel quote
// needs approved for every line (proto, fit, pp_sample or shipment) or none (APP-D01);
// SampleMissing says whether a missing approval blocks the quote or needs a reviewer's approval;
// Unmeasured says the same of a cost BOM parameter that is an estimate (APP-D03). An approval of
// another specification revision always blocks. Every member is stated: a policy has no half.
type ApparelPolicy struct {
	RequiredSampleStage string `enum:"proto,fit,pp_sample,shipment,none"`
	SampleMissing       string `enum:"block,requires_approval"`
	Unmeasured          string `enum:"block,requires_approval"`
}

// DefaultApparelPolicy is the policy of a company that published none: a pp_sample approval is
// required, and a missing approval and an unmeasured parameter block.
func DefaultApparelPolicy() ApparelPolicy {
	return ApparelPolicy{RequiredSampleStage: "pp_sample", SampleMissing: ApparelBlock, Unmeasured: ApparelBlock}
}

// ApparelPolicyOf returns the apparel policy p states, or the default.
func (p PricingPolicy) ApparelPolicyOf() ApparelPolicy {
	if p.Apparel == nil {
		return DefaultApparelPolicy()
	}
	return *p.Apparel
}

func (a *ApparelPolicy) valid() bool {
	if a == nil {
		return true
	}
	verdict := func(s string) bool { return s == ApparelBlock || s == ApparelRequiresApproval }
	return slices.Contains([]string{"proto", "fit", "pp_sample", "shipment", ApparelSampleNone}, a.RequiredSampleStage) &&
		verdict(a.SampleMissing) && verdict(a.Unmeasured)
}

// BankAccount is an account of the company or of a party. The account number is sensitive: readers
// without pol.read_sensitive see only its last four characters, and only company-wide readers see
// the accounts of parties (POL cannot ask PTY who owns a party).
//
// The members after Purpose are what a payer abroad needs besides (telegraphic transfer): each is
// optional on an account, and an account a document prints (OrderDocumentTemplate.BankAccounts) states
// at least HolderName and BIC. They are texts of one line and no secrets. They are left out of the
// canonical request and of the stored data when empty, so requests and revisions without them hash as
// they did.
type BankAccount struct {
	OwnerKind            string `enum:"company,party"`
	OwnerID              string // the scope's company, or a party ID stored as given
	BankName             string
	AccountNumber        string // 4–64 characters
	Currency             string // currency code, configured and in force
	Purpose              string `enum:"receipt,payment,both"`
	HolderName           string `json:",omitempty"` // the account holder's name as the bank writes it: the beneficiary
	BankAddress          string `json:",omitempty"`
	BIC                  string `json:",omitempty"` // the bank's SWIFT code: 8 or 11 of A–Z and 0–9
	IntermediaryBankName string `json:",omitempty"` // the bank the payment passes through, with its BIC, or neither
	IntermediaryBIC      string `json:",omitempty"`
}

// NumberSequence is how document numbers of one document type are formed, by the numbering of the
// platform library (go.idp.xyz/idp-platform-go). A sequence states one of two shapes:
//
//   - Prefix and Width, with Reset annual: Prefix, the year in TimeZone, '-' and the yearly counter
//     zero-padded to Width digits, such as QT-2026-00001. It is the template Prefix{yyyy}-{seq:Width}.
//   - Template, in the library's template DSL, with the Reset its date tokens imply and, for a
//     {check} token, CheckAlgorithm. Literal text is upper-case letters, digits and hyphens. The
//     tokens are {yyyy} {yy} {mm} {dd} {q} (the date in TimeZone; the finest one is the reset: {dd}
//     daily, {mm} monthly, {q} quarterly, a year annual, none never), exactly one of {seq:N} and
//     {seq36:N} (the counter in N decimal or base-36 digits, N 4–12) and {check} (last, after a
//     decimal counter). A number states its whole period: {dd} with {mm}, {mm} and {q} with a year.
//     STMT-{yyyy}{mm}-{seq:5} is STMT-202612-00001. Any other token is TEMPLATE_INVALID.
//
// A counter that would need more than N digits is SEQUENCE_EXHAUSTED. Sequences of one document
// type with the same reset share the counter of a period.
//
// A document number is unique in the company, so a format is published only if its numbers cannot
// equal those of another format the company ever published (BUSINESS_KEY_CONFLICT at the template,
// or at the prefix; the reason names the other sequence): two formats can form the same text when
// their numbers are equally long and some character fits both at every position. Sequences of one
// document type with the same template and check algorithm number alike and may coexist. Another
// width or another literal character makes a format distinct.
type NumberSequence struct {
	DocumentType string // a registered document type (DocumentTypes): quote, purchase_order, invoice, ...
	Prefix       string // ^[A-Z0-9][A-Z0-9-]{0,15}$; not with Template
	Width        int    // 4–12; not with Template
	Reset        string `enum:"annual,quarterly,monthly,daily,never"` // annual; with Template, what the template implies
	TimeZone     string // IANA time zone the year and the period are counted in, such as Asia/Shanghai
	// Template and CheckAlgorithm are left out of the canonical request when empty, so a request of
	// a prefix and a width hashes as it did before they existed (a retry or an approval grant across
	// the deployment keeps matching).
	Template       string `json:",omitempty"`                         // 1–64 characters of the template DSL; instead of Prefix and Width
	CheckAlgorithm string `json:",omitempty" enum:"mod10,luhn,mod11"` // exactly when Template has {check}
}

// DocumentTemplate is a plain-text template: literal text, "{{" and "}}" for braces and
// "{field}" placeholders naming exactly the fields of FieldNames, each one of TemplateFields. Any
// other placeholder is TEMPLATE_INVALID; nothing in a template is ever evaluated.
type DocumentTemplate struct {
	Name         string
	DocumentType string   // a NumberSequence document type
	TemplateText string   // 1–50000 characters
	FieldNames   []string `enum:"company.name,customer.name,document.number,document.date,lines.summary,quote.total,quote.currency"` // 1–7 distinct TemplateFields
}

// QuoteDocumentTemplate is the layout of a formal quotation for the fixed quote-text renderer.
type QuoteDocumentTemplate struct {
	Name            string
	Language        string   `enum:"zh-CN,en"`
	RendererVersion string   `enum:"quote-text/0.1.0,quote-text/0.2.0,quote-text/0.3.0,quote-text/0.4.0,quote-text/0.5.0,quote-text/0.6.0"` // from 0.5.0 in the words a customer reads; 0.3.0 and 0.4.0 print amounts in the currency's units; 0.2.0, 0.4.0 and 0.6.0 are for quotes with legal terms
	Title           string   // 1–2000 characters
	Sections        []string `enum:"issuer,recipient,identity,lines,totals,terms,delivery,payments,validity,notes,legal_terms"` // QuoteSectionsFor(RendererVersion), each once, in rendering order
	FooterNote      string   // 0–5000 characters
}

// OrderDocumentTemplate is the layout of an order document — an export sales contract (S/C) or a
// proforma invoice (PI) — for the fixed order-text renderer: its kind and language, the title, the
// order of its sections (the kind's required ones once each, its optional ones at most once), the
// numbered clauses its clauses section prints, and a footer note.
//
// A template from order-text/0.2.0 lists the section bank besides and names in BankAccounts the company's
// receiving accounts it prints there, by ID, one per currency: a document prints the one in the order's
// currency as it is in force when the document is prepared (ReceivingAccount). Each is an account of the
// company for receipts (or both) that states its holder's name and its BIC. A template of 0.1.0 has
// neither.
type OrderDocumentTemplate struct {
	Name            string
	DocumentKind    string   `enum:"sales_contract,proforma_invoice"`
	Language        string   `enum:"zh-CN,en"`
	RendererVersion string   `enum:"order-text/0.1.0,order-text/0.2.0,order-text/0.3.0"` // from 0.2.0 it says where to pay; 0.3.0 in the words a customer reads
	Title           string   // 1–2000 characters
	Sections        []string `enum:"seller,buyer,identity,lines,totals,terms,delivery,payments,clauses,signatures,notes,law,bank"` // OrderDocumentSectionsFor the version and kind, in rendering order
	Clauses         []string // 1–50 clauses of 1–2000 characters when the template lists clauses; none otherwise
	FooterNote      string   // 0–5000 characters
	BankAccounts    []string `json:",omitempty"` // exactly with the section bank: 1–10 bank_account IDs, one per currency
}

// ShipmentDocumentTemplate is the layout of a shipment document — a commercial invoice (CI) or a
// packing list (PL) — for FUL's fixed shipment-text renderer (WBS S5-08, S5 D-12; Context Map R49):
// its kind and language, the title, the order of its sections (the kind's required ones once each,
// its optional ones at most once), the numbered clauses (declarations) its clauses section prints,
// and a footer note. It has no references of its own: the command that renders names the number
// sequence (document type invoice for a CI, packing_list for a PL). A bilingual set is one template
// per language (CN-AT17). A commercial invoice's template from shipment-text/0.2.0 lists the section bank
// and names BankAccounts as an OrderDocumentTemplate from order-text/0.2.0 does; the templates of its
// languages name the same account of a currency.
type ShipmentDocumentTemplate struct {
	Name            string
	DocumentKind    string   `enum:"commercial_invoice,packing_list"`
	Language        string   `enum:"zh-CN,en"`
	RendererVersion string   `enum:"shipment-text/0.1.0,shipment-text/0.2.0,shipment-text/0.3.0"` // a commercial invoice's says where to pay from 0.2.0, which a packing list has none of; 0.3.0 in the words a customer reads
	Title           string   // 1–2000 characters
	Sections        []string `enum:"seller,buyer,consignee,notify,identity,shipment,lines,packages,totals,terms,marks,clauses,signatures,notes,bank"` // ShipmentDocumentSectionsFor the version and kind, in rendering order
	Clauses         []string // 1–50 clauses of 1–2000 characters when the template lists clauses; none otherwise
	FooterNote      string   // 0–5000 characters
	BankAccounts    []string `json:",omitempty"` // exactly with the section bank: 1–10 bank_account IDs, one per currency
}

// CreditPolicy is how customer credit is limited (ADR-BR-016, STL-INV-004, STL-INV-005): the default
// limit of a new customer, the accepted sources of a limit, the approval levels by the largest excess
// each may approve, how many days a payment may be overdue, and (S5, owner decision 2026-11-12):
//
//   - DocumentsSecured: an after_shipment payment stage with release control documents counts as
//     secured and needs no credit reservation (S5 D-5, G0 F-04, TRD-INV-022);
//   - ReservationValidityDays and DecisionValidityDays: how long a credit reservation and a released
//     credit decision stay valid after they are made (STL derives the expiry, principle 3);
//   - TwoApproversAboveTop: an amount above the highest tier's MaxAmount (an excess, or a requested
//     limit, STL-INV-005) is approved by two distinct approvers each holding the highest tier (S5
//     D-6); without it nothing above the highest tier is approved (CREDIT_DECISION_NOT_AUTHORIZED
//     in STL).
//
// Amounts are AmountFormat strings with at most the currency's minor units. A revision saved before
// S5 has none of the four: POL leaves false and 0 out of the stored data, so it keeps its content
// hash, and reads back with both validities 0, which a consumer treats as not configured (fail
// closed); a new revision must state both validities.
type CreditPolicy struct {
	Name                    string
	Currency                string               // currency code, configured and in force
	DefaultLimit            string               // 0 or more
	LimitSources            []string             `enum:"internal_assessment,sinosure_buyer_limit"`
	ApprovalTiers           []CreditApprovalTier // 1–10, amounts strictly ascending
	OverdueToleranceDays    int                  // 0–3650
	DocumentsSecured        bool
	ReservationValidityDays int // 1–3650
	DecisionValidityDays    int // 1–3650
	TwoApproversAboveTop    bool
}

// CreditApprovalTier is one approval level and the largest credit excess it may approve. STL gives
// an approver the highest tier whose Level is one of the approver's role templates (S5 D-6).
type CreditApprovalTier struct {
	Level     string // identifier, such as credit_manager
	MaxAmount string // positive
}

// ExportTaxPolicy is the export tax refund method that applies to the company's exports, as a
// professional review verified it (CN-F01, CN-D02, CN-R08; Context Map R50): CNX binds the revision
// in force at an export's date to the refund case it opens, so a later revision, published when the
// applicable policy changes, never rewrites open historical business (CN-AT12; CN-R08 适用方法变化不
// 追溯覆盖历史). Its validity is the revision's. ProfessionalReviewEvidenceID is the EVD source of
// the professional review's conclusion, which the publication must cite among its evidence, so the
// publisher must be able to read it (R63). Brant records the method and computes no tax (CN-E01).
type ExportTaxPolicy struct {
	Name                         string
	RefundMethod                 string `enum:"exempt_credit_refund,exempt_refund,exempt,taxable,not_applicable"` // not_applicable on old revisions only
	PolicyBasis                  string // the policy documents the method rests on
	ProfessionalReviewEvidenceID string // identifier of an EVD source
}

// ScreeningRegulation is the screening lists a company enables and how often a party is screened
// again (ADR-BR-017, Context Map R60 POL->PTY). PTY screens only against the lists named here; a
// conclusion stays valid RescreenIntervalDays after the screening. Brant records the lists and the
// legal confirmations; it gives no legal opinion.
//
// Programmes are the country programme lists (internal/reference, country_programme.import) the
// company enables for CNX's trade compliance check (S5R-D38, Context Map R50, UL
// POL-ScreeningRegulationProfile): CNX reads them from the revision a check binds instead of taking
// them from the evaluation's input. Each follows the rules of Lists: a list code reference data
// imports it under, its jurisdiction, and for a foreign list the tenant's legal confirmation, which
// the publication cites (ADR-BR-017). Programmes are optional, 0 to MaxScreeningLists; POL leaves
// them out of the stored data and of the request hash when there are none, so a regulation saved
// before they existed keeps its content hash.
type ScreeningRegulation struct {
	Lists                []ScreeningList
	RescreenIntervalDays int             // 1–3650
	Programmes           []ScreeningList `json:",omitempty"`
}

// ScreeningList is one enabled list or programme list. A foreign list needs
// LegalConfirmationEvidenceID: the EVD source of the tenant's legal confirmation, which the
// publication must cite among its evidence, so the publisher must be able to read it (R63).
type ScreeningList struct {
	ListCode                    string // the list code reference data imports it under
	Jurisdiction                string `enum:"CN,UN,foreign"`
	LegalConfirmationEvidenceID string // required for a foreign list
}

// LegalTerms are the legal terms of a quotation and of the export contract it becomes (WBS S3-17;
// the simulated G0 walkthrough's decision F-02, the condition of ADR-BR-013): the law that governs
// the contract, whether the CISG applies, the contract-formation rule that law implies, and how
// disputes are resolved. TRD binds an exact revision to a quote revision (legal_terms_ref) and seals
// its content into the commercial document; the issuer's company profile may name the tenant's
// default (CompanyProfile.DefaultLegalTerms), which the design sets as the CISG with PRC law. Brant
// records the terms a tenant's legal function publishes; it gives no legal opinion.
//
// GoverningLaw's country is an officially assigned ISO 3166-1 alpha-2 code on a new revision
// (kernel.ValidCountryCode, S5R-D15); the subdivision is checked for its form only.
//
// POL checks the formation rule where the terms fix it: when the CISG applies, an acceptance takes
// effect when it reaches the offeror and the contract is concluded then (CISG Art. 18(2), 23), and
// PRC law says the same (Civil Code Art. 137, 483, 484), so both are arrival (INVALID_KNOWN_VALUE
// otherwise). For another law without the CISG the publisher states the rule; TRD refuses to freeze
// a quote under a law whose rule Brant does not implement (DEPENDENCY_NOT_SUPPORTED).
type LegalTerms struct {
	Name              string
	GoverningLaw      string // ISO 3166-1 alpha-2, optionally "-" and an ISO 3166-2 subdivision: CN, DE, GB-ENG, US-NY
	CISG              string `enum:"applies,excluded"` // CISG Art. 6
	FormationRule     string `enum:"arrival,dispatch"` // arrival: an acceptance takes effect when it reaches the offeror; dispatch: when it is sent
	DisputeResolution DisputeResolution
}

// DisputeResolution is arbitration by Institution seated at Seat and conducted in Language, or
// litigation before Court; the other method's fields stay empty.
type DisputeResolution struct {
	Method      string `enum:"arbitration,litigation"`
	Institution string // arbitration: the institution and its rules, such as CIETAC
	Seat        string // arbitration: the seat, such as Hamburg
	Language    string // arbitration: the language of the proceedings, a BCP 47 tag such as en, de or zh-CN
	Court       string // litigation: the court with jurisdiction
}

func (l *LegalTerms) validate() error {
	if err := first(field{"name", name(l.Name)}, field{"governing_law", governingLaw.MatchString(l.GoverningLaw)},
		field{"cisg", slices.Contains(cisgChoices, l.CISG)}, field{"formation_rule", slices.Contains(formationRules, l.FormationRule)}); err != nil {
		return err
	}
	d := l.DisputeResolution
	switch d.Method {
	case DisputeArbitration:
		if d.Court != "" {
			return schema("/args/data/dispute_resolution/court")
		}
		return first(field{"dispute_resolution/institution", name(d.Institution)}, field{"dispute_resolution/seat", name(d.Seat)},
			field{"dispute_resolution/language", languageTag.MatchString(d.Language)})
	case DisputeLitigation:
		if d.Institution != "" || d.Seat != "" || d.Language != "" {
			return schema("/args/data/dispute_resolution")
		}
		return first(field{"dispute_resolution/court", name(d.Court)})
	}
	return schema("/args/data/dispute_resolution/method")
}

func (r *ScreeningRegulation) validate() error {
	if len(r.Lists) < 1 || len(r.Lists) > MaxScreeningLists {
		return schema("/args/data/lists")
	}
	if err := screeningLists(r.Lists, "/args/data/lists"); err != nil {
		return err
	}
	if r.RescreenIntervalDays < 1 || r.RescreenIntervalDays > maxRescreenDays {
		return schema("/args/data/rescreen_interval_days")
	}
	if len(r.Programmes) > MaxScreeningLists {
		return schema("/args/data/programmes")
	}
	return screeningLists(r.Programmes, "/args/data/programmes")
}

// screeningLists checks enabled lists at path: distinct list codes, a known jurisdiction, and the
// legal confirmation of a foreign list (ADR-BR-017).
func screeningLists(lists []ScreeningList, path string) error {
	seen := map[string]bool{}
	for i, l := range lists {
		at := path + "/" + strconv.Itoa(i)
		switch {
		case len(l.ListCode) > maxListCodeLength || !kernel.ValidIdentifier(l.ListCode) || seen[l.ListCode]:
			return schema(at + "/list_code")
		case !slices.Contains(jurisdictions, l.Jurisdiction):
			return schema(at + "/jurisdiction")
		case l.LegalConfirmationEvidenceID != "" && !kernel.ValidIdentifier(l.LegalConfirmationEvidenceID):
			return schema(at + "/legal_confirmation_evidence_id")
		case l.Jurisdiction == JurisdictionForeign && l.LegalConfirmationEvidenceID == "":
			// A foreign list is off unless the tenant registers its legal confirmation (SR-19).
			return schema(at + "/legal_confirmation_evidence_id")
		}
		seen[l.ListCode] = true
	}
	return nil
}

func (d ConfigData) validate(kind string) error {
	members := map[string]bool{
		KindCompanyProfile: d.CompanyProfile != nil, KindCurrency: d.Currency != nil, KindUnit: d.Unit != nil,
		KindUnitConversion: d.UnitConversion != nil, KindFXRate: d.FXRate != nil, KindCalendar: d.Calendar != nil,
		KindTradeTerms: d.TradeTerms != nil, KindPaymentTerms: d.PaymentTerms != nil, KindTaxProfile: d.TaxProfile != nil,
		KindTaxApplication: d.TaxApplication != nil, KindFeeCategory: d.FeeCategory != nil, KindPricingPolicy: d.PricingPolicy != nil,
		KindBankAccount: d.BankAccount != nil, KindNumberSequence: d.NumberSequence != nil, KindDocumentTemplate: d.DocumentTemplate != nil,
		KindQuoteDocumentTemplate: d.QuoteDocumentTemplate != nil, KindCreditPolicy: d.CreditPolicy != nil,
		KindScreeningRegulation: d.ScreeningRegulation != nil, KindLegalTerms: d.LegalTerms != nil,
		KindOrderDocumentTemplate: d.OrderDocumentTemplate != nil, KindShipmentDocumentTemplate: d.ShipmentDocumentTemplate != nil,
		KindExportTaxPolicy: d.ExportTaxPolicy != nil, KindSalesPrice: d.SalesPrice != nil,
		KindContainerSpec: d.ContainerSpec != nil, KindGLPostingProfile: d.GLPostingProfile != nil,
		KindBankStatementLayout: d.BankStatementLayout != nil, KindPurchaseOrderDocumentTemplate: d.PurchaseOrderDocumentTemplate != nil,
	}
	for k, present := range members {
		if present != (k == kind) {
			return schema("/args/data")
		}
	}
	switch kind {
	case KindCompanyProfile:
		return d.CompanyProfile.validate()
	case KindCurrency:
		return d.Currency.validate()
	case KindUnit:
		return d.Unit.validate()
	case KindUnitConversion:
		return d.UnitConversion.validate()
	case KindFXRate:
		return d.FXRate.validate()
	case KindCalendar:
		return d.Calendar.validate()
	case KindTradeTerms:
		return d.TradeTerms.validate()
	case KindPaymentTerms:
		return d.PaymentTerms.validate()
	case KindTaxProfile:
		return d.TaxProfile.validate()
	case KindTaxApplication:
		return d.TaxApplication.validate()
	case KindFeeCategory:
		return d.FeeCategory.validate()
	case KindPricingPolicy:
		return d.PricingPolicy.validate()
	case KindBankAccount:
		return d.BankAccount.validate()
	case KindNumberSequence:
		return d.NumberSequence.validate()
	case KindDocumentTemplate:
		return d.DocumentTemplate.validate()
	case KindQuoteDocumentTemplate:
		return d.QuoteDocumentTemplate.validate()
	case KindCreditPolicy:
		return d.CreditPolicy.validate()
	case KindScreeningRegulation:
		return d.ScreeningRegulation.validate()
	case KindLegalTerms:
		return d.LegalTerms.validate()
	case KindOrderDocumentTemplate:
		return d.OrderDocumentTemplate.validate()
	case KindShipmentDocumentTemplate:
		return d.ShipmentDocumentTemplate.validate()
	case KindExportTaxPolicy:
		return d.ExportTaxPolicy.validate()
	case KindSalesPrice:
		return d.SalesPrice.validate()
	case KindContainerSpec:
		return d.ContainerSpec.validate()
	case KindGLPostingProfile:
		return d.GLPostingProfile.validate()
	case KindBankStatementLayout:
		return d.BankStatementLayout.validate()
	case KindPurchaseOrderDocumentTemplate:
		return d.PurchaseOrderDocumentTemplate.validate()
	}
	return schema("/args/kind")
}

// field is one check of a closed structure: ok, or SCHEMA_INVALID at /args/data/<name>.
type field struct {
	name string
	ok   bool
}

// first returns SCHEMA_INVALID at the first field that is not ok.
func first(fields ...field) error {
	for _, f := range fields {
		if !f.ok {
			return schema("/args/data/" + f.name)
		}
	}
	return nil
}

func (c *CompanyProfile) validate() error {
	if err := first(field{"legal_name", name(c.LegalName)}, field{"registration_no", name(c.RegistrationNo)},
		field{"country", country(c.Country)}, field{"address", name(c.Address)}, field{"base_currency", currencyCode(c.BaseCurrency)},
		field{"time_zone", text(c.TimeZone, maxTimeZoneCharacters)}, field{"policy_scope", name(c.PolicyScope)}); err != nil {
		return err
	}
	return optionalRef(c.DefaultLegalTerms, KindLegalTerms, "/args/data/default_legal_terms")
}

func (c *Currency) validate() error {
	return first(field{"code", currencyCode(c.Code)}, field{"name", name(c.Name)},
		field{"minor_units", c.MinorUnits >= 0 && c.MinorUnits <= maxCurrencyMinorUnits}, field{"rounding", c.Rounding == RoundingHalfUp})
}

func (u *Unit) validate() error {
	return first(field{"code", kernel.UnitCode(u.Code).Valid()}, field{"name", name(u.Name)},
		field{"dimension", slices.Contains(dimensions, u.Dimension)}, field{"precision", u.Precision >= 0 && u.Precision <= maxUnitPrecision})
}

func (u *UnitConversion) validate() error {
	return first(field{"sku_id", kernel.ValidIdentifier(u.SkuID)}, field{"spec_revision", u.SpecRevision >= 1 && u.SpecRevision <= maxVersion},
		field{"from_unit", kernel.UnitCode(u.FromUnit).Valid()}, field{"to_unit", kernel.UnitCode(u.ToUnit).Valid()},
		field{"factor", decimal(u.Factor, kernel.FactorFormat)}, field{"basis", name(u.Basis)})
}

func (x *FXRate) validate() error {
	_, err := kernel.ParseTimestamp(x.ObservedAt)
	return first(field{"from_currency", currencyCode(x.FromCurrency)}, field{"to_currency", currencyCode(x.ToCurrency)},
		field{"rate", decimal(x.Rate, kernel.FactorFormat)}, field{"purpose", slices.Contains(purposes, x.Purpose)},
		field{"source_name", name(x.SourceName)}, field{"observed_at", err == nil})
}

func (c *Calendar) validate() error {
	if !text(c.TimeZone, maxTimeZoneCharacters) {
		return schema("/args/data/time_zone")
	}
	if len(c.WorkingWeekdays) < 1 || len(c.WorkingWeekdays) > 7 {
		return schema("/args/data/working_weekdays")
	}
	for i, d := range c.WorkingWeekdays {
		if d < 1 || d > 7 || slices.Index(c.WorkingWeekdays, d) != i {
			return schema("/args/data/working_weekdays/" + strconv.Itoa(i))
		}
	}
	if err := dates(c.Holidays, "/args/data/holidays"); err != nil {
		return err
	}
	if err := dates(c.WorkingDates, "/args/data/working_dates"); err != nil {
		return err
	}
	for i, d := range c.WorkingDates {
		if slices.Contains(c.Holidays, d) {
			return kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/working_dates/"+strconv.Itoa(i), "The date is a holiday of the calendar too")
		}
	}
	return nil
}

// dates checks a calendar's list of days: at most MaxHolidays, each a date and named once.
func dates(days []string, path string) error {
	if len(days) > MaxHolidays {
		return schema(path)
	}
	for i, d := range days {
		if !date(d) || slices.Index(days, d) != i {
			return schema(path + "/" + strconv.Itoa(i))
		}
	}
	return nil
}

func (t *TradeTerms) validate() error {
	if err := first(field{"incoterm", slices.Contains(incoterms, t.Incoterm)}, field{"edition", t.Edition == IncotermsEdition2020},
		field{"named_place", name(t.NamedPlace)}, field{"responsibility_note", name(t.ResponsibilityNote)},
		field{"insurance_percent", t.InsurancePercent == "" || decimal(t.InsurancePercent, PercentFormat)}); err != nil {
		return err
	}
	d := t.Delivery
	switch d.Kind {
	case DeliveryFixedDate:
		if d.AnchorEvent != "" || d.Days != 0 || d.DayBasis != "" || d.Calendar != nil {
			return schema("/args/data/delivery")
		}
		return first(field{"delivery/date", date(d.Date)})
	case DeliveryLeadTime:
		if d.Date != "" {
			return schema("/args/data/delivery/date")
		}
		if err := first(field{"delivery/anchor_event", slices.Contains(anchors, d.AnchorEvent)},
			field{"delivery/days", d.Days >= 0 && d.Days <= maxDays}, field{"delivery/day_basis", slices.Contains(dayBases, d.DayBasis)},
			field{"delivery/calendar", d.Calendar != nil}); err != nil {
			return err
		}
		return requiredRef(d.Calendar, KindCalendar, "/args/data/delivery/calendar")
	}
	return schema("/args/data/delivery/kind")
}

func (p *PaymentTerms) validate() error {
	if !name(p.Name) {
		return schema("/args/data/name")
	}
	if len(p.Stages) < 1 || len(p.Stages) > MaxPaymentStages {
		return schema("/args/data/stages")
	}
	for i, s := range p.Stages {
		at := "stages/" + strconv.Itoa(i)
		if err := first(field{at + "/stage_id", kernel.ValidIdentifier(s.StageID)}, field{at + "/percent", decimal(s.Percent, PercentFormat)},
			field{at + "/trigger", slices.Contains(triggers, s.Trigger)}, field{at + "/days", s.Days >= 0 && s.Days <= maxPaymentDays},
			field{at + "/release_control", slices.Contains(releaseControls, s.ReleaseControl)},
			field{at + "/instrument", slices.Contains(instruments, s.Instrument)}); err != nil {
			return err
		}
	}
	switch {
	case p.DayBasis == "" && p.Calendar != nil:
		return schema("/args/data/day_basis")
	case p.DayBasis != "" && !slices.Contains(dayBases, p.DayBasis):
		return schema("/args/data/day_basis")
	case p.DayBasis == DayBasisWorking && p.Calendar == nil:
		return schema("/args/data/calendar")
	}
	return optionalRef(p.Calendar, KindCalendar, "/args/data/calendar")
}

func (t *TaxProfile) validate() error {
	return first(field{"name", name(t.Name)}, field{"rate", decimal(t.Rate, kernel.FactorFormat)},
		field{"price_basis", slices.Contains(priceBases, t.PriceBasis)}, field{"recovery_treatment", slices.Contains(recoveries, t.RecoveryTreatment)},
		field{"policy_basis", name(t.PolicyBasis)})
}

func (a *TaxApplication) validate() error {
	if err := first(field{"name", name(a.Name)}, field{"side", slices.Contains(taxSides, a.Side)},
		field{"subject_kind", slices.Contains(subjects, a.SubjectKind)}, field{"subject_id", subjectID(a.SubjectKind, a.SubjectID)},
		field{"party_id", a.PartyID == "" || kernel.ValidIdentifier(a.PartyID)}); err != nil {
		return err
	}
	if err := requiredRef(&a.TaxProfile, KindTaxProfile, "/args/data/tax_profile"); err != nil {
		return err
	}
	return first(field{"jurisdiction", name(a.Jurisdiction)}, field{"basis_note", name(a.BasisNote)})
}

// subjectID is a SKU ID or a fee_category config_id.
func subjectID(kind, id string) bool {
	if kind == SubjectFeeCategory {
		return ValidConfigID(id)
	}
	return kernel.ValidIdentifier(id)
}

func (f *FeeCategory) validate() error {
	return first(field{"name", name(f.Name)}, field{"category", slices.Contains(feeCategories, f.Category)},
		field{"side", slices.Contains(feeSides, f.Side)}, field{"inclusion", slices.Contains(inclusions, f.Inclusion)},
		field{"allocation_basis", slices.Contains(allocations, f.AllocationBasis)}, field{"policy_basis", name(f.PolicyBasis)})
}

func (p *PricingPolicy) validate() error {
	if err := first(field{"name", name(p.Name)}, field{"calculation_currency", currencyCode(p.CalculationCurrency)},
		field{"minimum_margin", decimal(p.MinimumMargin, kernel.FactorFormat)},
		field{"quote_valid_days", p.QuoteValidDays >= 1 && p.QuoteValidDays <= maxQuoteValidDays},
		field{"max_fx_age_seconds", p.MaxFXAgeSeconds >= 1 && p.MaxFXAgeSeconds <= maxFXAgeSeconds},
		field{"target_margin", p.TargetMargin == "" || decimal(p.TargetMargin, kernel.FactorFormat)},
		field{"apparel", p.Apparel.valid()}); err != nil {
		return err
	}
	return requiredRef(&p.TaxProfile, KindTaxProfile, "/args/data/tax_profile")
}

func (b *BankAccount) validate() error {
	return first(field{"owner_kind", slices.Contains(owners, b.OwnerKind)}, field{"owner_id", kernel.ValidIdentifier(b.OwnerID)},
		field{"bank_name", name(b.BankName)}, field{"account_number", accountNumber(b.AccountNumber)},
		field{"currency", currencyCode(b.Currency)}, field{"purpose", slices.Contains(accountUses, b.Purpose)},
		field{"holder_name", b.HolderName == "" || line(b.HolderName)}, field{"bank_address", b.BankAddress == "" || line(b.BankAddress)},
		field{"bic", b.BIC == "" || bic.MatchString(b.BIC)},
		field{"intermediary_bank_name", (b.IntermediaryBankName == "") == (b.IntermediaryBIC == "") && (b.IntermediaryBankName == "" || line(b.IntermediaryBankName))},
		field{"intermediary_bic", b.IntermediaryBIC == "" || bic.MatchString(b.IntermediaryBIC)})
}

// line is a name of one line: a line break would forge a line of the document that prints it.
func line(s string) bool { return name(s) && !slices.ContainsFunc([]rune(s), unicode.IsControl) }

func (n *NumberSequence) validate() error {
	if n.Template != "" {
		return first(field{"document_type", slices.Contains(documentTypes, n.DocumentType)}, field{"prefix", n.Prefix == ""},
			field{"width", n.Width == 0}, field{"reset", slices.Contains(resets, n.Reset)},
			field{"time_zone", text(n.TimeZone, maxTimeZoneCharacters)}, field{"template", text(n.Template, maxSequenceTemplate)},
			field{"check_algorithm", n.CheckAlgorithm == "" || slices.Contains(checks, n.CheckAlgorithm)})
	}
	return first(field{"document_type", slices.Contains(documentTypes, n.DocumentType)}, field{"prefix", sequencePrefix(n.Prefix)},
		field{"width", n.Width >= minSequenceWidth && n.Width <= maxSequenceWidth}, field{"reset", n.Reset == ResetAnnual},
		field{"time_zone", text(n.TimeZone, maxTimeZoneCharacters)}, field{"check_algorithm", n.CheckAlgorithm == ""})
}

func (t *DocumentTemplate) validate() error {
	if err := first(field{"name", name(t.Name)}, field{"document_type", slices.Contains(documentTypes, t.DocumentType)},
		field{"template_text", text(t.TemplateText, maxTemplateText)}); err != nil {
		return err
	}
	if len(t.FieldNames) < 1 || len(t.FieldNames) > len(templateFields) {
		return schema("/args/data/field_names")
	}
	for i, f := range t.FieldNames {
		if !slices.Contains(templateFields, f) || slices.Index(t.FieldNames, f) != i {
			return schema("/args/data/field_names/" + strconv.Itoa(i))
		}
	}
	return nil
}

func (t *QuoteDocumentTemplate) validate() error {
	sections := slices.Sorted(slices.Values(t.Sections))
	want := QuoteSectionsFor(t.RendererVersion)
	return first(field{"name", name(t.Name)}, field{"language", slices.Contains(languages, t.Language)},
		field{"renderer_version", want != nil},
		field{"title", nonBlank(t.Title, maxTitleCharacters)},
		field{"sections", slices.Equal(sections, slices.Sorted(slices.Values(want)))},
		field{"footer_note", utf8.ValidString(t.FooterNote) && utf8.RuneCountInString(t.FooterNote) <= maxNoteCharacters})
}

func (t *OrderDocumentTemplate) validate() error {
	need, may := OrderDocumentSectionsFor(t.RendererVersion, t.DocumentKind)
	if err := first(field{"name", name(t.Name)}, field{"document_kind", orderRequired[t.DocumentKind] != nil}, field{"language", slices.Contains(languages, t.Language)},
		field{"renderer_version", need != nil}, field{"title", nonBlank(t.Title, maxTitleCharacters)},
		field{"footer_note", utf8.ValidString(t.FooterNote) && utf8.RuneCountInString(t.FooterNote) <= maxNoteCharacters}); err != nil {
		return err
	}
	return layout(need, may, t.Sections, t.Clauses, t.BankAccounts)
}

func (t *ShipmentDocumentTemplate) validate() error {
	need, may := ShipmentDocumentSectionsFor(t.RendererVersion, t.DocumentKind)
	if err := first(field{"name", name(t.Name)}, field{"document_kind", shipmentRequired[t.DocumentKind] != nil}, field{"language", slices.Contains(languages, t.Language)},
		field{"renderer_version", need != nil}, field{"title", nonBlank(t.Title, maxTitleCharacters)},
		field{"footer_note", utf8.ValidString(t.FooterNote) && utf8.RuneCountInString(t.FooterNote) <= maxNoteCharacters}); err != nil {
		return err
	}
	return layout(need, may, t.Sections, t.Clauses, t.BankAccounts)
}

// layout checks a document template's sections, clauses and bank accounts: every required section
// once, an optional one at most once, nothing else; clauses exactly when the template lists the
// clauses section, at most MaxClauses of 1–2000 characters; bank accounts exactly when it lists the
// bank section, at most MaxDocumentBankAccounts, each ID once.
func layout(need, may, sections, clauses, accounts []string) error {
	seen := map[string]bool{}
	for i, s := range sections {
		if seen[s] || (!slices.Contains(need, s) && !slices.Contains(may, s)) {
			return schema("/args/data/sections/" + strconv.Itoa(i))
		}
		seen[s] = true
	}
	for _, s := range need {
		if !seen[s] {
			return schema("/args/data/sections")
		}
	}
	if seen["clauses"] != (len(clauses) > 0) || len(clauses) > MaxClauses {
		return schema("/args/data/clauses")
	}
	for i, c := range clauses {
		if !nonBlank(c, maxClauseChars) {
			return schema("/args/data/clauses/" + strconv.Itoa(i))
		}
	}
	if seen[DocumentSectionBank] != (len(accounts) > 0) || len(accounts) > MaxDocumentBankAccounts {
		return schema("/args/data/bank_accounts")
	}
	for i, id := range accounts {
		if !ValidConfigID(id) || slices.Index(accounts, id) != i {
			return schema("/args/data/bank_accounts/" + strconv.Itoa(i))
		}
	}
	return nil
}

func (p *ExportTaxPolicy) validate() error {
	return first(field{"name", name(p.Name)}, field{"refund_method", slices.Contains(refundMethods, p.RefundMethod)},
		field{"policy_basis", name(p.PolicyBasis)}, field{"professional_review_evidence_id", kernel.ValidIdentifier(p.ProfessionalReviewEvidenceID)})
}

func (p *CreditPolicy) validate() error {
	if err := first(field{"name", name(p.Name)}, field{"currency", currencyCode(p.Currency)},
		field{"default_limit", decimal(p.DefaultLimit, AmountFormat)}); err != nil {
		return err
	}
	if len(p.LimitSources) < 1 || len(p.LimitSources) > len(limitSources) {
		return schema("/args/data/limit_sources")
	}
	for i, s := range p.LimitSources {
		if !slices.Contains(limitSources, s) || slices.Index(p.LimitSources, s) != i {
			return schema("/args/data/limit_sources/" + strconv.Itoa(i))
		}
	}
	if len(p.ApprovalTiers) < 1 || len(p.ApprovalTiers) > MaxCreditTiers {
		return schema("/args/data/approval_tiers")
	}
	for i, t := range p.ApprovalTiers {
		at := "approval_tiers/" + strconv.Itoa(i)
		if err := first(field{at + "/level", kernel.ValidIdentifier(t.Level)}, field{at + "/max_amount", decimal(t.MaxAmount, AmountFormat)}); err != nil {
			return err
		}
	}
	return first(field{"overdue_tolerance_days", p.OverdueToleranceDays >= 0 && p.OverdueToleranceDays <= maxDays},
		field{"reservation_validity_days", p.ReservationValidityDays >= 1 && p.ReservationValidityDays <= maxDays},
		field{"decision_validity_days", p.DecisionValidityDays >= 1 && p.DecisionValidityDays <= maxDays})
}

// requiredRef checks a reference to a configuration of kind inside data.
func requiredRef(r *ConfigRef, kind, path string) error {
	if r == nil {
		return schema(path)
	}
	if err := r.Validate(path); err != nil {
		return err
	}
	if r.Kind != kind {
		return schema(path + "/kind")
	}
	return nil
}

// optionalRef is requiredRef for a reference that may be absent.
func optionalRef(r *ConfigRef, kind, path string) error {
	if r == nil {
		return nil
	}
	return requiredRef(r, kind, path)
}

// country is an ISO 3166-1 alpha-2 code.
func country(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

// date is a calendar date YYYY-MM-DD that exists.
func date(s string) bool {
	d, err := time.Parse(time.DateOnly, s)
	return err == nil && d.Format(time.DateOnly) == s
}

// accountNumber is 4–64 characters without control characters and not only white space.
func accountNumber(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= minAccountNumber && n <= maxAccountNumber && utf8.ValidString(s) && name(s) &&
		!slices.ContainsFunc([]rune(s), unicode.IsControl)
}
