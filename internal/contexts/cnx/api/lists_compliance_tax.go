package api

import (
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of the workbench's pages 贸易合规, 出口许可 and 退税与进项发票 (owner 2026-12-21: "做缺读取接口的那几个页面"):
// trade compliance checks across orders, export licences, purchase invoices, tax refund cases and opening refund
// material, each a page of kernel.ListCursor under cnx.read. Until then the last four answered every object of the
// company at once, and checks were read one order at a time.
//
// Who sees what is what the reads by ID decide. A check is its opener's (the owner): the list keeps the checks the
// caller's data scope sees, as trade_compliance.get does. Licences, purchase invoices, tax refund cases and opening
// items are company-wide: every holder of cnx.read in the company reads each of them by ID, whatever its data scope,
// so their pages are narrowed by the company alone.
//
// A page is ordered by the time the object's row last changed, most recent first: a check changes with every
// evaluation, decision and reopening, a licence with every allocation and release, an invoice with its decision and
// its reversal, a case with every allocation, result and rebinding. An opening item never changes: its list is
// ordered by the time it was recorded. An entry states what the stored rows hold. What an entry derives is said
// where it does: a check's State now (as order_checks gives it), a licence's State and Usage now (as the list gave
// them before), an opening item's lines and case now (the opening list's entry is the read by ID's view, as before).

// CommandChecks is the list of trade compliance checks across orders (cnx.read).
const CommandChecks = "trade_compliance.list"

// The values a closed filter of these list queries may name, each the set its Validate accepts; the transport states
// them as the enums of the contract.
var (
	CheckStatuses   = []string{StatusPending, StatusClear, StatusBlocked}
	CheckOutcomes   = []string{OutcomeNoMatch, OutcomeMatch, OutcomeIncomplete}
	LicenseStates   = []string{LicenseValid, LicenseExpired, LicenseNotYetValid}
	InvoiceStatuses = []string{InvoiceImported, InvoiceVerified, InvoiceRejected, InvoiceReversed}
	InvoiceKinds    = []string{InvoiceSpecialVAT, InvoiceOrdinaryVAT, InvoiceDigitalSpecial, InvoiceDigitalOrdinary}
	InvoiceColours  = []string{ColourBlue, ColourRed}
	TaxCaseStatuses = []string{TaxExpected, TaxPlanned, TaxSubmitted, TaxApproved, TaxReceived, TaxRejected, TaxConvertedToExemption,
		TaxUnknown, TaxNotReceived}
	OpeningKinds = []string{OpeningInvoiceBalance, OpeningRefundCase}
)

// CountryPattern is the form of a country filter: an ISO 3166-1 alpha-2 code, upper case (Validate also refuses one
// that is not officially assigned); the transport states it as the parameter's pattern.
const CountryPattern = `^[A-Z]{2}$`

// TaxPeriodPattern is the form of a tax period (申报所属期), YYYY-MM; the transport states it as the tax_period
// filter's pattern.
const TaxPeriodPattern = `^[0-9]{4}-(0[1-9]|1[0-2])$`

// datePeriod checks a period from (included) to until (excluded) of calendar dates YYYY-MM-DD; one that holds no day
// is refused at /until.
func datePeriod(from, until string) error {
	switch {
	case from != "" && !Date(from):
		return schema("/from")
	case until != "" && !Date(until):
		return schema("/until")
	case from != "" && until != "" && from >= until:
		return schema("/until")
	}
	return nil
}

// CheckListQuery asks for a page of trade compliance checks the caller sees. Status is a check's stored state
// (pending, clear, blocked); Outcome the outcome of its latest evaluation (no_match, match, incomplete); OrderID
// narrows to the checks of one sales order's revisions; RegulationID to the checks whose latest evaluation applied
// that screening_regulation, ListCode to those whose latest evaluation used that country programme list. From
// (included) and Until (excluded) bound when the check was opened (UTC timestamps). Search keeps those whose ID or
// order ID contains the text, whatever its case. After and Limit page as on every list.
type CheckListQuery struct {
	Status       string
	Outcome      string
	OrderID      string
	RegulationID string
	ListCode     string
	From         string
	Until        string
	Search       string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q CheckListQuery) Validate() error {
	return checkList(q.After, q.Limit, q.From, q.Until, listFilter{q.Status, "/status", oneOf(CheckStatuses)},
		listFilter{q.Outcome, "/outcome", oneOf(CheckOutcomes)}, listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier},
		listFilter{q.RegulationID, "/regulation_id", func(s string) bool { return len(s) <= MaxRegulationIDLen && kernel.ValidIdentifier(s) }},
		listFilter{q.ListCode, "/list_code", func(s string) bool { return len(s) <= MaxListCodeLength && kernel.ValidIdentifier(s) }},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q CheckListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// CheckEntryEvaluation is a check's latest evaluation as its row stores it: the regulation revision it applied, its
// outcome, who made it and when, until when it may be relied on, and the country programme list versions it used.
type CheckEntryEvaluation struct {
	EvaluationID       string
	Seq                int
	Outcome            string `enum:"no_match,match,incomplete"`
	RegulationID       string
	RegulationRevision int64
	ProgrammeLists     []ProgrammeView
	EvaluatedBy        kernel.ActorRef
	EvaluatedAt        time.Time
	ValidUntil         time.Time
}

// CheckEntryDecision is a check's latest decision as its row stores it: the evaluation it concluded, the conclusion,
// whether a licence is required, until when a clear conclusion holds, who decided and when.
type CheckEntryDecision struct {
	DecisionID      string
	EvaluationID    string
	Conclusion      string `enum:"clear,blocked"`
	LicenseRequired bool
	ValidUntil      time.Time
	DecidedBy       kernel.ActorRef
	DecidedAt       time.Time
}

// CheckEntryReopening is a check's latest reopening: its cause, who reopened the check and when.
type CheckEntryReopening struct {
	ReopeningID string
	Cause       string `enum:"regulation_revised,programme_updated,expired,order_amended"`
	ReopenedBy  kernel.ActorRef
	ReopenedAt  time.Time
}

// CheckEntry is one check of a CheckListQuery: the order revision it binds, its stored Status and, as of CheckedAt,
// its State and Reason as TradeComplianceGuard v1 decides them (the read by ID's and order_checks'); its current
// evaluation and decision IDs (absent while it is pending without them, as after a reopening); its latest evaluation
// and decision, which are the current ones unless the check was evaluated again or reopened since; how many times it
// was reopened and the latest reopening; the check of the order's previous revision; who opened it and when, and
// when its row last changed.
type CheckEntry struct {
	CheckID             string
	OrderID             string
	OrderRevision       int64
	OrderHash           string
	Status              string `enum:"pending,clear,blocked"`
	State               string `enum:"pending,clear,blocked,expired"`
	Reason              string `enum:"not_checked,order_revised,order_changed,not_evaluated,awaiting_decision,list_updated,blocked,blocked_under_review,expired,cleared"`
	RowVersion          int64
	CurrentEvaluationID string
	CurrentDecisionID   string
	PreviousCheckID     string
	Evaluation          *CheckEntryEvaluation
	Decision            *CheckEntryDecision
	Reopenings          int
	LastReopening       *CheckEntryReopening
	OpenedBy            kernel.ActorRef
	OpenedAt            time.Time
	UpdatedAt           time.Time
	CheckedAt           time.Time
}

// CheckPage is a page of a CheckListQuery. Next is the After of the following page, empty on the last.
type CheckPage struct {
	Checks []CheckEntry
	Next   string
}

// LicenseListQuery asks for a page of the company's export licences. State is a licence's state at the read (valid,
// expired, not_yet_valid: what its validity says of the instant the page is read, as the entry's State); Number keeps
// the licences with this licence number, exact — a number is unique for its issuer only, so licences of two issuers
// may share it; Destination the country it licenses to; ShipmentID narrows to the licences with an allocation to that
// FUL shipment or to an export lot of it. From (included) and Until (excluded) are UTC timestamps:
// a licence is kept when its validity overlaps the period. Search keeps those whose ID, licence number, issuer or
// holder contains the text. After and Limit page as on every list.
type LicenseListQuery struct {
	State       string
	Number      string
	Destination string
	ShipmentID  string
	From        string
	Until       string
	Search      string
	After       string
	Limit       int
}

// Validate checks the closed contract.
func (q LicenseListQuery) Validate() error {
	return checkList(q.After, q.Limit, q.From, q.Until, listFilter{q.State, "/state", oneOf(LicenseStates)},
		listFilter{q.Number, "/number", func(s string) bool { return Text(s, MaxLicenseNumber) }}, listFilter{q.Destination, "/destination", Country},
		listFilter{q.ShipmentID, "/shipment_id", kernel.ValidIdentifier}, listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q LicenseListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// LicenseEntry is one licence of a LicenseListQuery: what it licenses (number, issuer, holder, the goods it covers,
// destination and end user, validity, usage mode, customs office), the currency of its value as export_license.get
// states it (the POL revision, its code and minor units: the digits of Usage's *_value_minor), its stored Status
// (registered) and, as of CheckedAt, its State and Usage — the licensed, outstanding allocated and available quantity
// and value its allocations and releases leave, as export_license.get derives them; how many allocations it has; who
// registered it and when, and when its row last changed.
type LicenseEntry struct {
	LicenseID     string
	LicenseNumber string
	Issuer        string
	Holder        string
	Goods         LicensedGoods
	Destination   string
	EndUserID     string
	EndUserName   string
	ValidFrom     time.Time
	ValidUntil    time.Time
	UsageMode     string `enum:"single_use,multi_use"`
	CustomsOffice string
	Currency      LicenseCurrencyView
	Status        string `enum:"registered"`
	State         string `enum:"valid,expired,not_yet_valid"`
	RowVersion    int64
	Usage         Usage
	Allocations   int
	RegisteredBy  kernel.ActorRef
	RegisteredAt  time.Time
	UpdatedAt     time.Time
	CheckedAt     time.Time
}

// LicensePage is a page of a LicenseListQuery. Next is the After of the following page, empty on the last.
type LicensePage struct {
	Licenses []LicenseEntry
	Next     string
}

// InvoiceListQuery asks for a page of the company's purchase invoices. Status is an invoice's (imported, verified,
// rejected, reversed); Kind and Colour, SupplierID (the PTY party of the supplier) and From (included) and Until
// (excluded), calendar dates YYYY-MM-DD that bound the issue date, are what its facts state — the verified facts
// once it is verified, the candidate before; Number is the invoice number, exact; CommitmentID narrows to the
// invoices with a match to a line of that purchase commitment. Search keeps those whose ID, invoice number or
// supplier name contains the text. After and Limit page as on every list.
type InvoiceListQuery struct {
	Status       string
	Kind         string
	Colour       string
	SupplierID   string
	Number       string
	CommitmentID string
	From         string
	Until        string
	Search       string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q InvoiceListQuery) Validate() error {
	return checkDates(q.After, q.Limit, q.From, q.Until, listFilter{q.Status, "/status", oneOf(InvoiceStatuses)},
		listFilter{q.Kind, "/kind", oneOf(InvoiceKinds)}, listFilter{q.Colour, "/colour", oneOf(InvoiceColours)},
		listFilter{q.SupplierID, "/supplier_id", kernel.ValidIdentifier}, listFilter{q.Number, "/number", invoiceNumber.MatchString},
		listFilter{q.CommitmentID, "/commitment_id", kernel.ValidIdentifier}, listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// checkDates is checkList for a list whose period is of calendar dates.
func checkDates(after string, limit int, from, until string, filters ...listFilter) error {
	if err := checkList(after, limit, "", "", filters...); err != nil {
		return err
	}
	return datePeriod(from, until)
}

// InvoiceEntry is one purchase invoice of an InvoiceListQuery: its state; what its facts state (the verified facts
// once verified, the candidate before; Verified says which) — kind, colour, number, issue date, supplier, the
// currency's code and minor units and the net, tax and gross totals as the invoice states them, decimal text in that
// currency, and how many lines; the purchase commitments its matches name; for a red invoice the blue one it reverses,
// for a reversed blue one the red invoice that reversed what remained; who imported it and when, who decided it and
// when, and when its row last changed.
type InvoiceEntry struct {
	PurchaseInvoiceID string
	Status            string `enum:"imported,verified,rejected,reversed"`
	Verified          bool
	Kind              string `enum:"special_vat,ordinary_vat,digital_special,digital_ordinary"`
	Colour            string `enum:"blue,red"`
	Number            string
	IssuedOn          string
	Supplier          InvoiceParty
	CurrencyCode      string
	MinorUnits        int
	NetTotal          string
	TaxTotal          string
	GrossTotal        string
	Lines             int
	CommitmentIDs     []string
	ReversesInvoiceID string
	ReversedByID      string
	RowVersion        int64
	ImportedBy        kernel.ActorRef
	ImportedAt        time.Time
	Decision          string `enum:"verify,reject"`
	DecidedBy         kernel.ActorRef
	DecidedAt         time.Time
	UpdatedAt         time.Time
}

// InvoicePage is a page of an InvoiceListQuery. Next is the After of the following page, empty on the last.
type InvoicePage struct {
	PurchaseInvoices []InvoiceEntry
	Next             string
}

// TaxCaseListQuery asks for a page of the company's tax refund cases. Status is a case's (SM-CNX-TAXCASE);
// ExportLotID and OrderID narrow to the cases of one export lot (an opening case's export reference) or sales order;
// TaxPeriod (YYYY-MM) to the cases with a planned stage of that tax period. From (included) and Until (excluded)
// bound the export date (UTC timestamps). Search keeps those whose ID, export lot or order ID contains the text.
// After and Limit page as on every list.
type TaxCaseListQuery struct {
	Status      string
	ExportLotID string
	OrderID     string
	TaxPeriod   string
	From        string
	Until       string
	Search      string
	After       string
	Limit       int
}

// Validate checks the closed contract.
func (q TaxCaseListQuery) Validate() error {
	return checkList(q.After, q.Limit, q.From, q.Until, listFilter{q.Status, "/status", oneOf(TaxCaseStatuses)},
		listFilter{q.ExportLotID, "/export_lot_id", kernel.ValidIdentifier}, listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier},
		listFilter{q.TaxPeriod, "/tax_period", taxPeriod.MatchString}, listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q TaxCaseListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// TaxCaseStageAmounts are the amounts a case's results state, each the latest result of its stage, in minor units
// of CurrencyCode, which has MinorUnits digits (both absent while no stage stated an amount; "" where no stage stated
// one): the expected (估算), planned (申报),
// approved with its offset, and received amounts. Nothing is computed: the differences are the read by ID's.
type TaxCaseStageAmounts struct {
	CurrencyCode  string
	MinorUnits    *int
	ExpectedMinor string
	PlannedMinor  string
	ApprovedMinor string
	OffsetMinor   string
	ReceivedMinor string
}

// TaxCaseEntry is one tax refund case of a TaxCaseListQuery: its export lot and attempt, sales order and export date,
// whether it was opened from opening material, the export tax policy revision it binds with the refund method, its
// state, the tax period of its latest planned stage, the amounts its results state, how many evidence allocations it
// has, who opened it and when, and when its row last changed.
type TaxCaseEntry struct {
	CaseID         string
	ExportLotID    string
	Attempt        int
	OrderID        string
	ExportedAt     time.Time
	Opening        bool
	PolicyID       string
	PolicyRevision int64
	RefundMethod   string `enum:"exempt_credit_refund,exempt_refund,exempt,taxable,not_applicable"`
	Status         string `enum:"expected,planned,submitted,approved,received,rejected,converted_to_exemption,unknown,not_received"`
	RowVersion     int64
	TaxPeriod      string
	Amounts        TaxCaseStageAmounts
	Allocations    int
	OpenedBy       kernel.ActorRef
	OpenedAt       time.Time
	UpdatedAt      time.Time
}

// TaxCasePage is a page of a TaxCaseListQuery. Next is the After of the following page, empty on the last.
type TaxCasePage struct {
	TaxRefundCases []TaxCaseEntry
	Next           string
}

// TaxOpeningListQuery asks for a page of the company's opening refund material. Kind is invoice_balance or
// refund_case; CutoffAt the cutoff instant, exact (a UTC timestamp); PurchaseInvoiceID and CaseID narrow to the item of
// one invoice or one opening case; SourceDocument to the item of that source document, exact. Search keeps those whose
// ID, source document or export reference contains the text. After and Limit page as on every list.
type TaxOpeningListQuery struct {
	Kind              string
	CutoffAt          string
	PurchaseInvoiceID string
	CaseID            string
	SourceDocument    string
	Search            string
	After             string
	Limit             int
}

// Validate checks the closed contract.
func (q TaxOpeningListQuery) Validate() error {
	return checkList(q.After, q.Limit, "", "", listFilter{q.Kind, "/kind", oneOf(OpeningKinds)}, listFilter{q.CutoffAt, "/cutoff_at", timestamp},
		listFilter{q.PurchaseInvoiceID, "/purchase_invoice_id", kernel.ValidIdentifier}, listFilter{q.CaseID, "/case_id", kernel.ValidIdentifier},
		listFilter{q.SourceDocument, "/source_document", openingReference.MatchString}, listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Cutoff returns CutoffAt as an instant, nil when not set. Validate has accepted it.
func (q TaxOpeningListQuery) Cutoff() *time.Time {
	if q.CutoffAt == "" {
		return nil
	}
	t, _ := kernel.ParseTimestamp(q.CutoffAt)
	at := kernel.Instant(t)
	return &at
}

// TaxOpeningPage is a page of a TaxOpeningListQuery: each entry is the opening item as tax_opening.get shows it now.
// Next is the After of the following page, empty on the last.
type TaxOpeningPage struct {
	TaxOpenings []TaxOpeningView
	Next        string
}
