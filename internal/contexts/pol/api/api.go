// Package api is the contract of the POL bounded context (policy and configuration: the company
// profile, currencies, units and their conversions, exchange rates, calendars, trade and payment
// terms, taxes, fees, pricing and credit policies, the export tax policy, bank accounts, document
// templates, legal terms and numbering) for transports, the AI layer and the contexts downstream of
// POL. It exposes no POL domain type.
//
// A configuration is identified by (tenant, company, kind, config_id). Its content lives in
// revisions with monotonic numbers: one working revision is saved whole, a human other than its
// last editor publishes it, and publishing supersedes the previously active revision atomically
// (SM-POL-REVISION). Downstream contexts adopt an exact revision as a ConfigRef v1 and ask POL
// whether it is in force at an instant: before their transaction through Queries, and inside it
// through ConfigGuard v1 (guard.go), the guard function POL publishes in its schema.
package api

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	// Contract names the request and response shapes of POL commands.
	Contract = "brant.pol/0.1.0"
	// Source identifies POL as the producer of integration events.
	Source = "idp-brant.pol"

	EventConfigPublished  = "idp-brant.pol.config_published.v1"
	EventConfigSuperseded = "idp-brant.pol.config_superseded.v1"
	EventConfigRetired    = "idp-brant.pol.config_retired.v1"
	EventSnapshotCaptured = "idp-brant.pol.foundation_snapshot_captured.v1"
	EventNumberIssued     = "idp-brant.pol.document_number_issued.v1"

	CommandSaveDraft       = "config.save_draft"
	CommandDiscardDraft    = "config.discard_draft"
	CommandPublish         = "config.publish"
	CommandRetire          = "config.retire"
	CommandCaptureSnapshot = "foundation.snapshot"
	CommandIssueNumber     = "number.issue"
)

// Capabilities of publication by kind (S5R-D30, POL-INV-001; role templates capabilities
// config.publish.<kind> and principle 5). config.publish admits the command; inside it POL requires
// the publisher to hold the capability the kind names as well, so config.publish never lets a
// holder publish a kind that is not its own (the lead's decision of 2026-11-13 on S5R-D30):
//
//   - credit_policy: config.publish.credit_policy (credit_manager, exclusively);
//   - export_tax_policy: config.publish.export_tax_policy (tax_specialist);
//   - screening_regulation: config.publish.screening_regulation (compliance, exclusively);
//   - every other kind: config.retire, the capability of the configuration administrator, who
//     publishes and retires the general configurations (role template administrator, "配置发布与退役",
//     the only template that holds it).
//
// A tenant role that merges administrator with a specialist template publishes both. A publisher
// without the capability gets PERMISSION_DENIED at /args/kind. Editing is unchanged: the last editor
// may still be an administrator or costing, and the publisher is independent of it.
const (
	PermissionPublishCreditPolicy        = "config.publish.credit_policy"
	PermissionPublishExportTaxPolicy     = "config.publish.export_tax_policy"
	PermissionPublishScreeningRegulation = "config.publish.screening_regulation"
	// PermissionAdministerConfigs is the capability of the general kinds: config.retire.
	PermissionAdministerConfigs = CommandRetire
)

// PublishCapability returns the capability a publisher of kind holds besides config.publish
// (S5R-D30); "" for a kind POL does not know.
func PublishCapability(kind string) string {
	switch kind {
	case KindCreditPolicy:
		return PermissionPublishCreditPolicy
	case KindExportTaxPolicy:
		return PermissionPublishExportTaxPolicy
	case KindScreeningRegulation:
		return PermissionPublishScreeningRegulation
	}
	if KindKnown(kind) {
		return PermissionAdministerConfigs
	}
	return ""
}

// Statuses of a configuration revision (SM-POL-REVISION), of an issued number and of a snapshot.
const (
	StatusWorking    = "working"
	StatusActive     = "active"
	StatusSuperseded = "superseded"
	StatusRetired    = "retired"
	StatusDiscarded  = "discarded"
	StatusIssued     = "issued"
	StatusCaptured   = "captured"
)

// Kinds of configuration: the closed enumeration of the tactical model (POL-AGG-ConfigurationRoot),
// with legal_terms, the clause template the simulated G0 walkthrough's decision F-02 adds (WBS
// S3-17, the condition of ADR-BR-013), and the two kinds of S5 (owner decision 2026-11-12). Only
// the kinds KindImplemented reports are accepted.
const (
	KindCompanyProfile        = "company_profile"
	KindCurrency              = "currency"
	KindUnit                  = "unit"
	KindUnitConversion        = "unit_conversion"
	KindFXRate                = "fx_rate"
	KindCalendar              = "calendar"
	KindTradeTerms            = "trade_terms"
	KindPaymentTerms          = "payment_terms"
	KindTaxProfile            = "tax_profile"
	KindTaxApplication        = "tax_application"
	KindFeeCategory           = "fee_category"
	KindPricingPolicy         = "pricing_policy"
	KindBankAccount           = "bank_account"
	KindNumberSequence        = "number_sequence"
	KindDocumentTemplate      = "document_template"
	KindQuoteDocumentTemplate = "quote_document_template"
	KindScreeningRegulation   = "screening_regulation"
	KindCreditPolicy          = "credit_policy"
	KindLegalTerms            = "legal_terms"
	// KindOrderDocumentTemplate is the layout of an export sales contract or proforma invoice (TRD
	// order-text renderer; WBS S3-15, TRD-INV-020).
	KindOrderDocumentTemplate = "order_document_template"
	// KindShipmentDocumentTemplate is the layout of a commercial invoice or packing list for FUL's
	// shipment-text renderer (WBS S5-08, S5 D-12; Context Map R49).
	KindShipmentDocumentTemplate = "shipment_document_template"
	// KindExportTaxPolicy is the export tax refund method that applies to the company's exports, as
	// its professional review verified it (CN-F01, CN-D02, CN-R08; CN-AT12; Context Map R50).
	KindExportTaxPolicy = "export_tax_policy"
	// KindSalesPrice is one price of the sales price list: the price of one SKU in one currency,
	// for every customer or for one (owner decision 2026-11-18; sales_price.go).
	KindSalesPrice = "sales_price"
	// KindContainerSpec is the usable volume and payload of one container type as the company plans
	// loads with it (apparel design 5.4, APP-D06; container_spec.go). FUL's packing check reads it.
	KindContainerSpec = "container_spec"
	// KindGLPostingProfile maps STL's facts to the accounts of the company's external general ledger
	// (科目映射, WBS S7-08; gl_posting_profile.go). STL's posting vouchers read it.
	KindGLPostingProfile = "gl_posting_profile"
	// KindBankStatementLayout is how the table a bank exports of an account is read (对账单版式, WBS S8-03;
	// bank_statement_layout.go). STL's bank_statement.import reads it.
	KindBankStatementLayout = "bank_statement_layout"
	// KindPurchaseOrderDocumentTemplate is the layout of the purchase order a supplier is sent (采购订单单证模板, S8
	// round 2; purchase_order_document_template.go). PUR's purchase.commitment.document.generate reads it.
	KindPurchaseOrderDocumentTemplate = "purchase_order_document_template"
)

// Closed values of configuration data.
const (
	RoundingHalfUp = "HALF_UP"

	// Resets of a number sequence: the period its counter belongs to. A sequence of a prefix and a
	// width resets annually; a template resets as its date tokens say.
	ResetAnnual    = "annual"
	ResetQuarterly = "quarterly"
	ResetMonthly   = "monthly"
	ResetDaily     = "daily"
	ResetNever     = "never"

	// Check digit algorithms of a number sequence template's {check} token.
	CheckMod10 = "mod10"
	CheckLuhn  = "luhn"
	CheckMod11 = "mod11"

	// Purposes of an exchange rate (POL-INV-003). A FoundationSnapshot is captured for a calculation,
	// so only cost_estimate and quotation are snapshot purposes; credit converts an amount into a
	// credit limit's currency (STL-INV-004), settlement applies a receipt in one currency to a
	// receivable in another (STL-INV-007) and gl_booking states a posting voucher in the book currency
	// of the external general ledger (STL-INV-016), all read by STL (Context Map R33).
	// group_consolidation brings a company's figures to the group currency of an intercompany agreement
	// for the group's margin view (ICO-INV-008, S8-02), read by ICO (R102).
	PurposeCostEstimate       = "cost_estimate"
	PurposeQuotation          = "quotation"
	PurposeCredit             = "credit"
	PurposeSettlement         = "settlement"
	PurposeGLBooking          = "gl_booking"
	PurposeGroupConsolidation = "group_consolidation"

	// ReleaseControlDocuments marks a payment stage due after shipment whose shipping documents (the
	// original bill of lading, or the telex release) FUL holds until it is paid (S5 D-5, G0 F-04;
	// TRD-INV-022, STL-INV-003). A stage without it carries no release control.
	ReleaseControlDocuments = "documents"

	// The instruments a payment stage due after shipment may be paid by (WBS S8-01); a stage without
	// one is paid by remittance (T/T). Under a letter of credit (信用证) the bank pays against the
	// documents, under documents against payment (付款交单, D/P) the collecting bank hands them over
	// for the payment, and under documents against acceptance (承兑交单, D/A) for the customer's
	// accepted draft, which leaves the claim on open account.
	InstrumentLetterOfCredit             = "letter_of_credit"
	InstrumentDocumentsAgainstPayment    = "documents_against_payment"
	InstrumentDocumentsAgainstAcceptance = "documents_against_acceptance"

	DimensionCount  = "count"
	DimensionMass   = "mass"
	DimensionLength = "length"
	DimensionVolume = "volume"

	TriggerOrderConfirmed = "order_confirmed"
	TriggerBeforeShipment = "before_shipment"
	TriggerAfterShipment  = "after_shipment"
	TriggerAfterInvoice   = "after_invoice"

	DocumentTypeRfq           = "rfq"
	DocumentTypeQuote         = "quote"
	DocumentTypeOrder         = "order"
	DocumentTypePurchaseOrder = "purchase_order"
	DocumentTypeInvoice       = "invoice"
	// DocumentTypeProformaInvoice numbers proforma invoices apart from commercial invoices (UL
	// TRD-SalesContractDocument: a PI is not a commercial invoice); an S/C is numbered as an order.
	DocumentTypeProformaInvoice = "proforma_invoice"
	// DocumentTypePackingList numbers packing lists apart from commercial invoices, which are
	// numbered as invoices (WBS S5-08, S5 D-12).
	DocumentTypePackingList = "packing_list"

	// The document types the numbering design registers for the documents that take no number yet
	// (S7-11; DocumentTypes says which command is to take each and that none does today). A company
	// may publish their number sequences now; the contexts take the numbers with S7-12.
	DocumentTypeSupplierRfq         = "supplier_rfq"
	DocumentTypeOrderAmendment      = "order_amendment"
	DocumentTypePurchaseOrderChange = "purchase_order_change"
	DocumentTypeSupplierDelivery    = "supplier_delivery"
	DocumentTypeInspection          = "inspection"
	DocumentTypeSalesStatement      = "sales_statement"
	DocumentTypePurchaseStatement   = "purchase_statement"
	DocumentTypeCreditNote          = "credit_note"
	DocumentTypeFundReceipt         = "fund_receipt"
	DocumentTypeFundPayment         = "fund_payment"
	DocumentTypeCharge              = "charge"
	DocumentTypePayableAdjustment   = "payable_adjustment"
	DocumentTypeExportDeclaration   = "export_declaration"
	DocumentTypeShipment            = "shipment"
	DocumentTypeStockReceipt        = "stock_receipt"
	DocumentTypeStockIssue          = "stock_issue"
	DocumentTypeStockAdjustment     = "stock_adjustment"
	DocumentTypeSubcontractOrder    = "subcontract_order"
	DocumentTypeClaim               = "claim"

	// Jurisdictions of a screening list a screening_regulation enables (ADR-BR-017).
	JurisdictionCN      = "CN"
	JurisdictionUN      = "UN"
	JurisdictionForeign = "foreign"
)

// Limits of the contract.
const (
	// MaxConfigIDLength keeps ObjectID(kind, config_id) a 64-character identifier.
	MaxConfigIDLength = 40
	MaxRefs           = 200
	MaxEvidence       = 200
	MaxPaymentStages  = 20
	MaxScreeningLists = 100

	maxVersion            = 2147483647
	maxNameCharacters     = 500
	maxTimeZoneCharacters = 64
	maxPaymentDays        = 3650
	maxCurrencyMinorUnits = 4
	maxUnitPrecision      = 6
	minSequenceWidth      = 4
	maxSequenceWidth      = 12
	maxSequencePrefix     = 16
	maxSequenceTemplate   = 64
	maxListCodeLength     = 32
	maxRescreenDays       = 3650
)

var (
	kinds = []string{KindCompanyProfile, KindCurrency, KindUnit, KindUnitConversion, KindFXRate, KindCalendar, KindTradeTerms,
		KindPaymentTerms, KindTaxProfile, KindTaxApplication, KindFeeCategory, KindPricingPolicy, KindBankAccount,
		KindNumberSequence, KindDocumentTemplate, KindQuoteDocumentTemplate, KindScreeningRegulation, KindCreditPolicy, KindLegalTerms,
		KindOrderDocumentTemplate, KindShipmentDocumentTemplate, KindExportTaxPolicy, KindSalesPrice, KindContainerSpec,
		KindGLPostingProfile, KindBankStatementLayout, KindPurchaseOrderDocumentTemplate}
	implemented = slices.Clone(kinds)
	purposes    = []string{PurposeCostEstimate, PurposeQuotation, PurposeCredit, PurposeSettlement, PurposeGLBooking,
		PurposeGroupConsolidation}
	snapshotPurposes = []string{PurposeCostEstimate, PurposeQuotation}
	releaseControls  = []string{"", ReleaseControlDocuments}
	instruments      = []string{"", InstrumentLetterOfCredit, InstrumentDocumentsAgainstPayment, InstrumentDocumentsAgainstAcceptance}
	dimensions       = []string{DimensionCount, DimensionMass, DimensionLength, DimensionVolume}
	triggers         = []string{TriggerOrderConfirmed, TriggerBeforeShipment, TriggerAfterShipment, TriggerAfterInvoice}
	documentTypes    = []string{DocumentTypeRfq, DocumentTypeQuote, DocumentTypeOrder, DocumentTypePurchaseOrder, DocumentTypeInvoice,
		DocumentTypeProformaInvoice, DocumentTypePackingList, DocumentTypeSupplierRfq, DocumentTypeOrderAmendment,
		DocumentTypePurchaseOrderChange, DocumentTypeSupplierDelivery, DocumentTypeInspection, DocumentTypeSalesStatement,
		DocumentTypePurchaseStatement, DocumentTypeCreditNote, DocumentTypeFundReceipt, DocumentTypeFundPayment, DocumentTypeCharge,
		DocumentTypePayableAdjustment, DocumentTypeExportDeclaration, DocumentTypeShipment, DocumentTypeStockReceipt,
		DocumentTypeStockIssue, DocumentTypeStockAdjustment, DocumentTypeSubcontractOrder, DocumentTypeClaim}
	jurisdictions = []string{JurisdictionCN, JurisdictionUN, JurisdictionForeign}
	resets        = []string{ResetAnnual, ResetQuarterly, ResetMonthly, ResetDaily, ResetNever}
	checks        = []string{CheckMod10, CheckLuhn, CheckMod11}
)

// PercentFormat is the lexical form of a payment stage's percentage.
var PercentFormat = kernel.DecimalFormat{IntDigits: 3, Scale: 6}

// KindKnown reports whether kind is one of the configuration kinds.
func KindKnown(kind string) bool { return slices.Contains(kinds, kind) }

// DocumentTypeKnown reports whether documentType is a document type POL numbers. This list is the
// register of document types: a new type is a constant, an entry here and its row in the catalogue
// (numbering.go, DocumentTypes), which a test holds equal to this list.
func DocumentTypeKnown(documentType string) bool { return slices.Contains(documentTypes, documentType) }

// Kinds returns the configuration kinds, in the order KindKnown uses. sales_price is the twenty-third.
func Kinds() []string { return slices.Clone(kinds) }

// KindImplemented reports whether POL accepts configurations of kind yet.
func KindImplemented(kind string) bool { return slices.Contains(implemented, kind) }

// Codes POL declares, with the category the error catalog V0.1 gives them (422 invalid, 409
// conflict).
const (
	CodeIndependentReviewRequired = "INDEPENDENT_REVIEW_REQUIRED"
	CodeImmutableDefinition       = "IMMUTABLE_DEFINITION"
	CodeFXScopeMismatch           = "FX_SCOPE_MISMATCH"
	CodeFXStale                   = "FX_STALE"
	CodePaymentTotalMismatch      = "PAYMENT_TOTAL_MISMATCH"
	CodeSequenceExhausted         = "SEQUENCE_EXHAUSTED"
	CodeBusinessKeyConflict       = "BUSINESS_KEY_CONFLICT"
	CodeConfigNotActive           = "CONFIG_NOT_ACTIVE"
	CodeConfigExpired             = "CONFIG_EXPIRED"
	CodeUnitScopeMismatch         = "UNIT_SCOPE_MISMATCH"
	CodeTaxPolicyUnconfirmed      = "TAX_POLICY_UNCONFIRMED"
	CodeTemplateInvalid           = "TEMPLATE_INVALID"
)

var codes = map[string]kernel.Category{
	CodeIndependentReviewRequired: kernel.CategoryInvalid,
	CodeImmutableDefinition:       kernel.CategoryInvalid,
	CodeFXScopeMismatch:           kernel.CategoryInvalid,
	CodeFXStale:                   kernel.CategoryInvalid,
	CodePaymentTotalMismatch:      kernel.CategoryInvalid,
	CodeSequenceExhausted:         kernel.CategoryInvalid,
	CodeBusinessKeyConflict:       kernel.CategoryConflict,
	CodeConfigNotActive:           kernel.CategoryInvalid,
	CodeConfigExpired:             kernel.CategoryInvalid,
	CodeUnitScopeMismatch:         kernel.CategoryInvalid,
	CodeTaxPolicyUnconfirmed:      kernel.CategoryInvalid,
	CodeTemplateInvalid:           kernel.CategoryInvalid,
}

// Category returns the category of a code POL declares.
func Category(code string) (kernel.Category, bool) {
	c, ok := codes[code]
	return c, ok
}

// Reject returns a rejection with a code POL declares, for downstream contexts that pass a POL
// verdict on at a path of their own request. It panics on a code POL does not declare.
func Reject(code, path string) *kernel.Rejection {
	c, ok := codes[code]
	if !ok {
		panic("pol: undeclared rejection code " + code)
	}
	return kernel.RejectAs(code, c, path, "")
}

// ConfigRef is ConfigRef v1: a configuration and the exact revision a downstream fact adopted.
type ConfigRef struct {
	Kind     string
	ConfigID string
	Revision int64
}

// Validate checks the form of the reference; path is where the reference sits in the request.
func (r ConfigRef) Validate(path string) error {
	switch {
	case !KindKnown(r.Kind):
		return schema(path + "/kind")
	case !ValidConfigID(r.ConfigID):
		return schema(path + "/id")
	case r.Revision < 1 || r.Revision > maxVersion:
		return schema(path + "/revision")
	}
	return nil
}

// ValidConfigID reports whether id is an identifier of at most MaxConfigIDLength characters.
func ValidConfigID(id string) bool { return len(id) <= MaxConfigIDLength && kernel.ValidIdentifier(id) }

// ObjectID is how the audit trail, receipts and events name the configuration kind:id.
func ObjectID(kind, configID string) string { return kind + ":" + configID }

// SaveDraft creates a configuration at ExpectedVersion 0 or replaces its working revision whole at
// the current root version; without a working revision it starts one with the next revision
// number. Times are UTC timestamps ("2026-10-22T00:00:00Z"); ValidUntil empty is open-ended, which
// an exchange rate may not be. Data carries exactly the member of Kind.
type SaveDraft struct {
	IdempotencyKey  string
	Kind            string
	ConfigID        string
	ExpectedVersion int64
	ValidFrom       string
	ValidUntil      string
	Data            ConfigData
}

// DiscardDraft ends the working revision for a recorded reason; its number is not reused.
type DiscardDraft struct {
	IdempotencyKey  string
	Kind            string
	ConfigID        string
	ExpectedVersion int64
	Reason          string
}

// Publish makes the working revision Revision the active one. Only a human other than the
// revision's last editor publishes (POL-INV-001), citing the evidence verified and a reason; the
// revision's validity must contain the instant of publication, and the previously active revision
// is superseded in the same transaction.
type Publish struct {
	IdempotencyKey  string
	Kind            string
	ConfigID        string
	ExpectedVersion int64
	Revision        int64
	EvidenceIDs     []string
	Reason          string
}

// Retire ends the active revision for a recorded reason; every revision stays readable.
type Retire struct {
	IdempotencyKey  string
	Kind            string
	ConfigID        string
	ExpectedVersion int64
	Reason          string
}

// IssueNumber issues the next document number of the sequence's document type and period: the
// year, or the period its template resets in (POL-INV-005). The same business reference gets its
// original number back. A number is unique in the company: when the next value's number exists
// (two formats published before POL refused formats that can form the same number), the value is
// passed over and the next free number is issued; the event counts the values passed over. After
// 10000 of them the request is BUSINESS_KEY_CONFLICT at the sequence, and at the sequence's last
// value SEQUENCE_EXHAUSTED, each naming the sequence that holds those numbers.
//
// Which rule (S7-12; the owner's decision of 2026-12-02: which rule numbers a document is
// determinate, and there is no falling back). A document type has one numbering rule in a company:
// config.publish admits no second sequence of a type. A request names the sequence, the document
// type, or both:
//
//   - Sequence alone: that revision issues, as it always did; a business reference numbered from
//     another sequence is BUSINESS_KEY_CONFLICT.
//   - DocumentType alone: the business reference gets the number it has of that type — the number
//     a document took stays its number whatever happened to the rule since — and when it has none,
//     the type's rule in force issues: the sequence the catalogue of document types
//     (DocumentTypeScheme) states as in force. With no rule in force the request is
//     CONFIG_NOT_ACTIVE: nothing is issued in its place. A company that has several in force from
//     before the one-rule invariant is BUSINESS_KEY_CONFLICT with their names until all but one are
//     retired: POL does not choose. Both are at /args/document_type with a reason that says what to
//     do and where.
//   - Both: the business reference gets the number it has of the type; when it has none the
//     sequence issues, and it must number that document type (REFERENCE_INVALID at
//     /args/sequence), so a caller that numbers one kind of document cannot be handed a number of
//     another.
//
// DocumentType is left out of the request hash while empty, so a request that names a sequence
// alone is the request it was.
type IssueNumber struct {
	IdempotencyKey string
	Sequence       ConfigRef // a number_sequence revision in force; the zero value names none
	BusinessRef    string    // the downstream object the number is for, such as a quote ID
	DocumentType   string    `json:",omitempty"` // one of DocumentTypes; required when no sequence is named
}

// CaptureSnapshot records the exact configuration revisions a calculation adopts, with their
// content hashes, at the instant of capture (FoundationSnapshot, append-only).
type CaptureSnapshot struct {
	IdempotencyKey string
	SnapshotID     string
	Purpose        string // cost_estimate or quotation: the use of every exchange rate among Refs
	Refs           []ConfigRef
}

// Validate checks the closed contract.
func (c SaveDraft) Validate() error {
	if err := target(c.IdempotencyKey, c.Kind, c.ConfigID, c.ExpectedVersion, 0); err != nil {
		return err
	}
	if _, err := kernel.ParseTimestamp(c.ValidFrom); err != nil {
		return schema("/args/valid_from")
	}
	if c.ValidUntil != "" {
		if _, err := kernel.ParseTimestamp(c.ValidUntil); err != nil {
			return schema("/args/valid_until")
		}
	} else if c.Kind == KindFXRate {
		return schema("/args/valid_until")
	}
	return c.Data.validate(c.Kind)
}

func (c DiscardDraft) Validate() error {
	if err := target(c.IdempotencyKey, c.Kind, c.ConfigID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return reason(c.Reason)
}

func (c Publish) Validate() error {
	if err := target(c.IdempotencyKey, c.Kind, c.ConfigID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if c.Revision < 1 || c.Revision > maxVersion {
		return schema("/args/revision")
	}
	if err := uniqueIDs(c.EvidenceIDs, 1, MaxEvidence, "/args/evidence_ids"); err != nil {
		return err
	}
	return reason(c.Reason)
}

func (c Retire) Validate() error {
	if err := target(c.IdempotencyKey, c.Kind, c.ConfigID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return reason(c.Reason)
}

func (c IssueNumber) Validate() error {
	if !kernel.ValidIdentifier(c.IdempotencyKey) {
		return schema("/idempotency_key")
	}
	if c.Sequence != (ConfigRef{}) || c.DocumentType == "" {
		if err := c.Sequence.Validate("/args/sequence"); err != nil {
			return err
		}
		if c.Sequence.Kind != KindNumberSequence {
			return schema("/args/sequence/kind")
		}
	}
	if c.DocumentType != "" && !DocumentTypeKnown(c.DocumentType) {
		return schema("/args/document_type")
	}
	if !kernel.ValidIdentifier(c.BusinessRef) {
		return schema("/args/business_ref")
	}
	return nil
}

func (c CaptureSnapshot) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.SnapshotID):
		return schema("/args/id")
	case !slices.Contains(snapshotPurposes, c.Purpose):
		return schema("/args/purpose")
	}
	return refs(c.Refs, 1, "/args/refs")
}

// Auditor records a request an inbound adapter refused before it became a command, such as a body
// that is not valid JSON, in the context's audit trail. The principal in ctx is the requester.
type Auditor interface {
	AuditRejected(ctx context.Context, command, objectID, code string) error
}

// Receipt is the closed success answer of a command. For configuration commands ObjectID is
// ObjectID(kind, config_id), RowVersion the root version and Status the status of the revision the
// command changed; GetConfig shows the revision numbers. For number.issue ObjectID is the issued
// document number.
type Receipt struct {
	ActionID   string
	ObjectID   string
	RowVersion int64
	Status     string
	Replayed   bool
}

// NumberReceipt is the receipt of number.issue (ObjectID the number) with Sequence, the
// number_sequence revision that issued the number, from POL's record of the issued number: for a
// number the business reference already had, the revision that issued it then, which need not be
// the one the request names or the rule in force now. A caller that stores which sequence a number
// came from stores this.
type NumberReceipt struct {
	Receipt
	Sequence ConfigRef
}

// NumberPermissionReason is the reason of the PERMISSION_DENIED a command that takes a number by
// document type answers when POL refuses number.issue to its actor: the actor was authorized for the
// command itself, so what is missing is POL's permission (S7-12, review round).
const NumberPermissionReason = "Taking this document's number needs the permission number.issue too; ask an administrator to grant it"

// AtDocument returns POL's refusal of a number.issue that names a document type, err, at path: the
// member of the caller's command that names the document (S7-12). POL answers the refusals of such a
// request — no rule in force, several, the rule exhausted or not valid now — at /args/document_type,
// and an actor who lacks number.issue PERMISSION_DENIED at /; neither member is the command's, and
// the caller's command has no member that chooses a rule. The first keep POL's reason, which says
// what to do; the second gets NumberPermissionReason. Anything else is returned as it is.
func AtDocument(err error, path string) error {
	rej, ok := kernel.AsRejection(err)
	switch {
	case !ok:
		return err
	case rej.Code == kernel.CodePermissionDenied:
		return kernel.Reject(kernel.CodePermissionDenied, path, NumberPermissionReason)
	case len(rej.Fields) > 0 && rej.Fields[0].Path == "/args/document_type":
		out := *rej
		out.Fields = slices.Clone(rej.Fields)
		out.Fields[0].Path = path
		return &out
	}
	return err
}

// Commands is POL's command entry point. Errors are *kernel.Rejection for refusals.
type Commands interface {
	SaveDraft(ctx context.Context, cmd SaveDraft) (Receipt, error)
	DiscardDraft(ctx context.Context, cmd DiscardDraft) (Receipt, error)
	Publish(ctx context.Context, cmd Publish) (Receipt, error)
	Retire(ctx context.Context, cmd Retire) (Receipt, error)
	IssueNumber(ctx context.Context, cmd IssueNumber) (NumberReceipt, error)
	CaptureSnapshot(ctx context.Context, cmd CaptureSnapshot) (Receipt, error)
}

// Command is one of POL's commands.
type Command interface{ polCommand() }

func (SaveDraft) polCommand()       {}
func (DiscardDraft) polCommand()    {}
func (Publish) polCommand()         {}
func (Retire) polCommand()          {}
func (IssueNumber) polCommand()     {}
func (CaptureSnapshot) polCommand() {}
func (AdvanceCounter) polCommand()  {}

// Reconciliation is what became of a command whose answer the caller lost. Receipt is the closed
// receipt of the command; for number.issue its ObjectID is the number. ActionID and ObjectID are
// empty when nothing was committed, and when the key committed another request about a bank
// account, whose existence only GetConfig's read rules may tell.
type Reconciliation struct {
	State    kernel.ReconcileState
	ActionID string
	ObjectID string
	Receipt  *Receipt
}

// Reconciler recovers from an unknown outcome without executing anything (contract 06, 动作对账).
// The command is the one that was sent, idempotency key included. Reconciling needs pol.read, not
// the command's own permission.
type Reconciler interface {
	Reconcile(ctx context.Context, cmd Command) (Reconciliation, error)
}

// RevisionView is one revision of a configuration. Published revisions never change.
type RevisionView struct {
	Revision    int64
	Status      string
	ContentHash string // SHA-256 of the revision's canonical content
	ValidFrom   time.Time
	ValidUntil  time.Time // zero: open-ended
	Data        ConfigData
	SavedBy     kernel.ActorRef // the last editor
	SavedAt     time.Time
	PublishedBy kernel.ActorRef // zero before publication
	PublishedAt time.Time
	EvidenceIDs []string  // the evidence the publisher verified
	EndedAt     time.Time // when it was superseded, retired or discarded
	// PublishReason is the reason its publisher gave. EndedBy is who retired or discarded it and
	// EndReason the reason they gave; a superseded revision was ended by the publication of the
	// next one and has neither. All three come from the configuration's History and are empty when
	// the history does not account for the revision.
	PublishReason string
	EndedBy       kernel.ActorRef
	EndReason     string
}

// ConfigView is a configuration and all its revisions, oldest first, with its History.
type ConfigView struct {
	Kind            string
	ConfigID        string
	RootVersion     int64
	WorkingRevision int64 // 0: none
	ActiveRevision  int64 // 0: none
	Revisions       []RevisionView
	History         []ConfigEvent
}

// ConfigEvent is one command that changed a configuration, as POL's audit trail recorded it in the
// command's transaction: who ran which command when, under which authority epoch, and the reason
// they gave (config.publish, config.retire and config.discard_draft take one; config.save_draft
// takes none). Revision is the revision the command saved, published, retired or discarded. The
// trail does not name it: it is the one the commands, taken in their order, led to, and it is 0 for
// every entry when that order does not arrive at the configuration's revisions as they are (a
// configuration that was not written by these commands alone).
type ConfigEvent struct {
	Command        string
	Revision       int64
	Actor          kernel.ActorRef
	At             time.Time
	Reason         string
	AuthorityEpoch int64
}

// ResolvedConfig is what POL says about one ConfigRef at an instant. Code is empty when the
// revision is in force then: published at or before the instant, not superseded or retired by it
// (otherwise CONFIG_NOT_ACTIVE) and valid at it (otherwise CONFIG_EXPIRED).
type ResolvedConfig struct {
	Ref         ConfigRef
	Status      string
	Code        string
	ContentHash string
	ValidFrom   time.Time
	ValidUntil  time.Time
	Data        ConfigData
}

// Check returns nil when the revision is in force and the rejection POL's verdict is otherwise,
// at path of the caller's request.
func (r ResolvedConfig) Check(path string) error {
	if r.Code == "" {
		return nil
	}
	return Reject(r.Code, path)
}

// FXQuery asks for the exchange rate of one use (POL-INV-003): converting FromCurrency into
// ToCurrency for Purpose at instant At. Rate names the fx_rate revision the caller adopted; the same
// currency needs none and gets exactly 1, different currencies need one: a missing rate is never 1
// and never the reciprocal of the opposite direction. A positive MaxObservationAge also refuses a
// rate observed longer ago than that before At. Policy names the pricing_policy revision of the
// calculation (Python fx.convert): it must be in force with its tax profile, ToCurrency must be its
// calculation currency, and its max_fx_age_seconds bounds the observation age as well.
type FXQuery struct {
	FromCurrency      string
	ToCurrency        string
	Purpose           string
	At                time.Time
	Rate              *ConfigRef
	MaxObservationAge time.Duration
	Policy            *ConfigRef
}

// Validate checks the form of the query.
func (q FXQuery) Validate() error {
	switch {
	case !currencyCode(q.FromCurrency):
		return schema("/from_currency")
	case !currencyCode(q.ToCurrency):
		return schema("/to_currency")
	case !slices.Contains(purposes, q.Purpose):
		return schema("/purpose")
	case q.At.IsZero():
		return schema("/at")
	case q.MaxObservationAge < 0:
		return schema("/max_observation_age")
	}
	if q.Rate != nil {
		if err := q.Rate.Validate("/rate"); err != nil {
			return err
		}
		if q.Rate.Kind != KindFXRate {
			return schema("/rate/kind")
		}
	}
	return optionalRef(q.Policy, KindPricingPolicy, "/policy")
}

// ExchangeRate is the rate a use may apply. Rate is the fx_rate revision used, zero for the same
// currency; Value carries both currencies with the minor units of their published definitions.
type ExchangeRate struct {
	Rate        ConfigRef
	ContentHash string
	Value       kernel.ExchangeRate
	ObservedAt  time.Time
}

// SnapshotEntry is one revision a snapshot adopted, with its content hash.
type SnapshotEntry struct {
	Ref         ConfigRef
	ContentHash string
}

// SnapshotView is a FoundationSnapshot: the exact revisions adopted at CapturedAt and the hash of
// the whole snapshot.
type SnapshotView struct {
	SnapshotID  string
	Purpose     string
	CapturedAt  time.Time
	CapturedBy  kernel.ActorRef
	ContentHash string
	Entries     []SnapshotEntry
}

// MaxConfigsInForce bounds one lookup of the configurations of a kind that are in force.
const MaxConfigsInForce = 40

// ConfigInForce is one published revision in force now. The configuration body is not in it: a
// lookup by kind never returns pol.read_sensitive content, and it does not return any other kind's
// body either. DocumentType is stated for a number_sequence alone: which document the sequence
// numbers is what tells one sequence from another when a company has one per document, and a
// quote names the sequence of type quote.
type ConfigInForce struct {
	ID           string
	Revision     int64
	DocumentType string `json:",omitempty"`
}

// ConfigsInForce is the answer of a lookup by kind.
type ConfigsInForce struct {
	Kind      string
	Configs   []ConfigInForce
	Truncated bool
}

// InForceQueries is the audited lookup of configurations in force (pol.read).
type InForceQueries interface {
	// ConfigsInForce returns the active revisions of kind whose validity contains now, audited as
	// config.lookup. Kind bank_account is PERMISSION_DENIED. An unknown kind is SCHEMA_INVALID.
	ConfigsInForce(ctx context.Context, kind string) (ConfigsInForce, error)
}

// Queries is POL's read side.
type Queries interface {
	// GetConfig returns a configuration and its revisions, audited as config.get. Bank accounts
	// follow their read rules (BankAccount): a party's account is NOT_FOUND to a reader whose data
	// scope is narrower than the company, and account numbers are masked without pol.read_sensitive.
	GetConfig(ctx context.Context, kind, configID string) (ConfigView, error)
	// ResolveConfigs answers ConfigRef v1 lookups of downstream contexts at instant at. It needs no
	// permission beyond an active grant; references that do not exist in the caller's company, or
	// that the bank account read rules hide, are absent. Code covers the revision itself, not the
	// revisions it depends on. Ask before opening your own transaction; inside it, use ConfigGuard.
	ResolveConfigs(ctx context.Context, refs []ConfigRef, at time.Time) (map[ConfigRef]ResolvedConfig, error)
	// LookupFX applies POL-INV-003 to one use of an exchange rate. Ask before opening your own
	// transaction.
	LookupFX(ctx context.Context, q FXQuery) (ExchangeRate, error)
	// LookupTax returns the tax profile revision a calculation adopts, in force, with a confirmed
	// recovery treatment, and the currency it splits amounts in (Python foundation.tax.preview).
	LookupTax(ctx context.Context, q TaxQuery) (TaxRate, error)
	// LookupUnitConversion returns the unit_conversion revision a calculation adopts for one SKU at
	// one specification revision, in force with both its units (Python foundation.unit.convert).
	LookupUnitConversion(ctx context.Context, q UnitQuery) (QuantityConversion, error)
	// ConfigAt answers ConfigAt v1 (S5R-D23, POL-INV-007, Context Map R50): the revision of a
	// configuration in force by its validity at an instant, whenever it was published (configat.go).
	// It needs no permission beyond an active grant and takes no lock: published revisions never
	// change. Inside your own transaction, ConfigAtSQL decides the same.
	ConfigAt(ctx context.Context, q ConfigAtQuery) (RevisionAt, error)
	// ReceivingAccount answers ReceivingAccount v1 (receiving_account.go): the bank account a document of a
	// template prints in a currency, with its whole number. It needs no permission beyond an active grant.
	// Ask before opening your own transaction; inside it, use ConfigGuard.
	ReceivingAccount(ctx context.Context, q ReceivingAccountQuery) (ReceivingAccount, error)
	// GetSnapshot returns a FoundationSnapshot, audited as snapshot.get.
	GetSnapshot(ctx context.Context, snapshotID string) (SnapshotView, error)
	Audit(ctx context.Context) ([]kernel.AuditEntry, error)
	// AuditPage returns a page of that trail, most recently recorded first.
	AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error)
}

// ValidateRefs checks a list of references of a query.
func ValidateRefs(rs []ConfigRef) error { return refs(rs, 0, "/refs") }

func refs(rs []ConfigRef, min int, path string) error {
	if len(rs) < min || len(rs) > MaxRefs {
		return schema(path)
	}
	for i, r := range rs {
		if err := r.Validate(path + "/" + strconv.Itoa(i)); err != nil {
			return err
		}
		if slices.Index(rs, r) != i {
			return schema(path)
		}
	}
	return nil
}

func target(key, kind, id string, expected, minVersion int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !KindKnown(kind):
		return schema("/args/kind")
	case !KindImplemented(kind):
		return kernel.Reject(kernel.CodeUnsupportedContract, "/args/kind", "Configuration kind is not implemented yet")
	case !ValidConfigID(id):
		return schema("/args/id")
	case expected < minVersion || expected > maxVersion:
		return schema("/args/expected_version")
	}
	return nil
}

func reason(s string) error {
	if !name(s) {
		return schema("/args/reason")
	}
	return nil
}

func uniqueIDs(ids []string, min, max int, path string) error {
	if len(ids) < min || len(ids) > max {
		return schema(path)
	}
	for i, id := range ids {
		if !kernel.ValidIdentifier(id) || slices.Index(ids, id) != i {
			return schema(path)
		}
	}
	return nil
}

func schema(path string) error { return kernel.Reject(kernel.CodeSchemaInvalid, path, "") }

func currencyCode(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

func sequencePrefix(s string) bool {
	if len(s) < 1 || len(s) > maxSequencePrefix || s[0] == '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] < 'A' || s[i] > 'Z') && (s[i] < '0' || s[i] > '9') && s[i] != '-' {
			return false
		}
	}
	return true
}

func decimal(s string, f kernel.DecimalFormat) bool {
	_, err := kernel.ParseDecimal(s, f)
	return err == nil
}

// name is text of 1–500 characters with at least one that is not white space (Python \S).
func name(s string) bool { return nonBlank(s, maxNameCharacters) }

// nonBlank is text of 1–max characters with at least one that is not white space.
func nonBlank(s string, max int) bool {
	return text(s, max) && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsSpace(r) }) >= 0
}

func text(s string, max int) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= max && utf8.ValidString(s)
}
