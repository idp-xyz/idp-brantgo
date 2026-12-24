package api

import (
	"context"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of STL's documents (the workbench's pages 对账结算, 收款与核销 and 费用与应付; owner 2026-12-15): a page of
// the settlement statements, the receivables, the payables, the fund records, the credit notes or the charges the
// caller sees, each audited under stl.read as <object>.list.
//
// An object is in a page exactly when its read by ID shows it to the caller: its own owner — who confirmed the
// statement, recorded the fund or the charge, requested the credit note — within the caller's data scope (own, team,
// company), applied in the query. A page is ordered by the time the object's row last changed, most recent first
// (kernel.ListCursor on (updated at, ID)): a statement changes when a credit note or a payable adjustment of it is
// requested or decided and when it is reversed, a fund record when a difference of it is resolved, its payer verified
// or it is reversed, a credit note when it is decided, a charge when it is billed, confirmed or allocated. What is
// applied to an object does not change its row.
//
// An entry states what the stored rows hold and computes nothing. STL never stores a balance (S5 plan D-3): what is
// applied, open, available or paid is derived by the read by ID from the applications, and no entry states it.
// Amounts are integer minor units of Currency as decimal text, as in every STL read; MinorUnits is how many of them
// make the currency's fraction (stored with each row).

const (
	CommandListStatements  = "settlement_statement.list"
	CommandListReceivables = "receivable.list"
	CommandListPayables    = "payable.list"
	CommandListFundRecords = "fund_record.list"
	CommandListCreditNotes = "credit_note.list"
	CommandListCharges     = "charge.list"
)

// Directions of a fund record: money that came in and money that went out.
const (
	DirectionIn  = "in"
	DirectionOut = "out"
)

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits and hyphens, not
// starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// The values a closed filter of a list query may name, each the set its Validate accepts; the transport states them as
// the enums of the contract (stl-read-followups). FundDirections are a fund record's directions.
var (
	StatementKinds     = []string{StatementSales, StatementPurchase}
	StatementStatuses  = []string{StatementConfirmed, StatementReversed}
	FundDirections     = []string{DirectionIn, DirectionOut}
	FundKinds          = []string{FundReceipt, FundNonGoods, FundPayment, FundRefund, FundReturnedRemittance, FundFXConversion}
	FundStatuses       = []string{FundRecorded, FundDifferenceResolved, FundReversed}
	CreditNoteKinds    = []string{CreditPriceAllowance, CreditReturn, CreditClaim}
	CreditNoteStatuses = []string{CreditRequested, CreditConfirmed, CreditRejected}
	ChargeStatuses     = []string{ChargeEstimated, ChargePending, ChargeConfirmed}
	ChargeSourceKinds  = []string{ChargeSourceSupplierBill, ChargeSourceLogistics, ChargeSourceInternal}
	CostComponents     = []string{ComponentPreCarriage, ComponentExportClearance, ComponentMainCarriage, ComponentInsurance,
		ComponentSuppliedMaterial, ComponentOther}
)

// listFilter is one filter of a list query: its value, the member it is refused at, and what a value must be.
type listFilter struct {
	value, path string
	ok          func(string) bool
}

func oneOf(values []string) func(string) bool {
	return func(s string) bool { return slices.Contains(values, s) }
}

// checkList checks the filters that are set, then the paging.
func checkList(after string, limit int, filters ...listFilter) error {
	for _, f := range filters {
		if f.value != "" && !f.ok(f.value) {
			return schema(f.path)
		}
	}
	if _, field := kernel.ListPosition(after, limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// instantBound reads a bound of a period of instants: a UTC timestamp, nil when not set.
func instantBound(s, path string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := kernel.ParseTimestamp(s)
	if err != nil {
		return nil, schema(path)
	}
	at := kernel.Instant(t)
	return &at, nil
}

// dayBound reads a bound of a period of days: a date YYYY-MM-DD, nil when not set.
func dayBound(s, path string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, ok := Date(s)
	if !ok {
		return nil, schema(path)
	}
	return &t, nil
}

// period reads the bounds from (included) and until (excluded) with bound; a period that holds nothing is refused
// at untilPath.
func period(from, until, fromPath, untilPath string, bound func(string, string) (*time.Time, error)) (f, u *time.Time, err error) {
	if f, err = bound(from, fromPath); err != nil {
		return nil, nil, err
	}
	if u, err = bound(until, untilPath); err != nil {
		return nil, nil, err
	}
	if f != nil && u != nil && !f.Before(*u) {
		return nil, nil, schema(untilPath)
	}
	return f, u, nil
}

// StatementListQuery asks for a page of settlement statements. Kind is sales (客户对账单) or purchase (供应商对账单),
// Status confirmed or reversed. CounterpartyID narrows to the statements of one customer or supplier; OrderID to the
// sales statements of one order and the purchase statements with a line of it; CommitmentID to the purchase
// statements with a line of one purchase commitment — never a sales statement, though a sales line records the
// commitment its goods came from (with Kind sales the page is empty); Number to the statement that has this formal
// number. From
// (included) and Until (excluded) bound when the statement was confirmed (UTC timestamps). Search keeps those whose ID
// or number contains the text, whatever its case. After is the Next of the previous page, empty for the first. Limit
// is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type StatementListQuery struct {
	Kind           string
	Status         string
	CounterpartyID string
	OrderID        string
	CommitmentID   string
	Number         string
	From           string
	Until          string
	Search         string
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q StatementListQuery) Validate() error {
	if err := checkList(q.After, q.Limit, listFilter{q.Kind, "/kind", oneOf(StatementKinds)},
		listFilter{q.Status, "/status", oneOf(StatementStatuses)}, listFilter{q.CounterpartyID, "/counterparty_id", kernel.ValidIdentifier},
		listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier}, listFilter{q.CommitmentID, "/commitment_id", kernel.ValidIdentifier},
		listFilter{q.Number, "/number", documentNumber.MatchString}, listFilter{q.Search, "/q", kernel.ValidSearchText}); err != nil {
		return err
	}
	_, _, err := period(q.From, q.Until, "/from", "/until", instantBound)
	return err
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q StatementListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// StatementSummary is one settlement statement of a list: the statement's row as settlement_statement.get shows it,
// without its evidence, lines, installments, applications and credit notes, and without what is applied and open on
// it (derived, not stored). Number is its formal number, empty for an opening statement and one confirmed before
// statements were numbered. OrderID and OrderRevision are a sales statement's order; OrderIDs and CommitmentIDs are
// the orders and the purchase commitments of a purchase statement's lines (one statement may settle deliveries of
// several). ShippedAt is when a sales statement's first goods left. OpeningID is set (the statement's own ID) on an
// opening statement. UpdatedAt is when its row last changed — its confirmation, a credit note or payable adjustment of
// it requested or decided (each moves Version), its reversal — and the order of the list.
type StatementSummary struct {
	StatementID    string
	Number         string
	Kind           string `enum:"sales,purchase"`
	Status         string `enum:"confirmed,reversed"`
	Version        int64
	CounterpartyID string
	OrderID        string
	OrderRevision  int64
	OrderIDs       []string
	CommitmentIDs  []string
	ShippedAt      time.Time
	Currency       string
	MinorUnits     int
	NetMinor       string
	TaxMinor       string
	AmountMinor    string
	OpeningID      string
	ConfirmedBy    kernel.ActorRef
	ConfirmedAt    time.Time
	UpdatedAt      time.Time
}

// StatementPage is a page of a StatementListQuery. Next is the After of the following page, empty on the last.
type StatementPage struct {
	Statements []StatementSummary
	Next       string
}

// BalanceListQuery asks for a page of receivables (the sales statements) or of payables (the purchase statements).
// Status is the statement's: confirmed or reversed (nothing is due on a reversed one). CounterpartyID narrows to one
// customer's receivables or one supplier's payables; OrderID to the receivables of one order, or the payables with a
// line of it; CommitmentID (payables only) to the payables with a line of one purchase commitment; Number to the one
// whose statement has this formal number; Currency to those in one currency. Open keeps those on which something is
// still unpaid: the read by ID answers an open amount above zero. DueFrom (included) and DueUntil (excluded) keep those
// with an installment due in the period (UTC timestamps), whether or not it is paid. Search keeps those whose ID or
// number contains the text. After and Limit page as on every list.
type BalanceListQuery struct {
	Status         string
	Currency       string
	Open           bool
	CounterpartyID string
	OrderID        string
	CommitmentID   string
	Number         string
	DueFrom        string
	DueUntil       string
	Search         string
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q BalanceListQuery) Validate() error {
	if err := checkList(q.After, q.Limit, listFilter{q.Status, "/status", oneOf(StatementStatuses)}, listFilter{q.Currency, "/currency", isCurrencyCode},
		listFilter{q.CounterpartyID, "/counterparty_id", kernel.ValidIdentifier}, listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier},
		listFilter{q.CommitmentID, "/commitment_id", kernel.ValidIdentifier}, listFilter{q.Number, "/number", documentNumber.MatchString},
		listFilter{q.Search, "/q", kernel.ValidSearchText}); err != nil {
		return err
	}
	_, _, err := period(q.DueFrom, q.DueUntil, "/due_from", "/due_until", instantBound)
	return err
}

// DuePeriod returns DueFrom and DueUntil as instants, nil when not set. Validate has accepted them.
func (q BalanceListQuery) DuePeriod() (from, until *time.Time) {
	from, until, _ = period(q.DueFrom, q.DueUntil, "", "", instantBound)
	return from, until
}

// InstallmentSummary is an installment of a receivable as stored: the payment stage it is due for (none beyond the
// payment plan and on an opening receivable) with the stage's trigger, days, release control and what the customer pays it
// by (absent for a remittance), its amount and its due instant. What is applied and open on it is derived by receivable.get.
type InstallmentSummary struct {
	Seq            int
	StageID        string
	Trigger        string `enum:"order_confirmed,before_shipment,after_shipment,after_invoice"`
	Days           int
	ReleaseControl string `enum:"documents"`
	Instrument     string `enum:"letter_of_credit,documents_against_payment,documents_against_acceptance"`
	AmountMinor    string
	DueAt          time.Time
}

// ReceivableSummary is one receivable of a list: its sales statement's row as receivable.get shows it, with its
// installments as stored, without the applications and without what is applied and open (derived, not stored). Kind
// is receivable. Number is its statement's formal number. OrderID and OrderRevision are its order; an opening
// receivable has none and OpeningID set. UpdatedAt is when the statement's row last changed, and the order of the
// list.
type ReceivableSummary struct {
	StatementID    string
	Number         string
	Kind           string `enum:"receivable"`
	Status         string `enum:"confirmed,reversed"`
	CounterpartyID string
	OrderID        string
	OrderRevision  int64
	Currency       string
	MinorUnits     int
	AmountMinor    string
	Installments   []InstallmentSummary
	OpeningID      string
	ConfirmedAt    time.Time
	UpdatedAt      time.Time
}

// ReceivablePage is a page of receivables. Next is the After of the following page, empty on the last.
type ReceivablePage struct {
	Receivables []ReceivableSummary
	Next        string
}

// PayableInstallmentSummary is an installment of a payable as stored: its amount and its due instant (a payable is
// due for no payment stage). What is applied and open on it is derived by payable.get.
type PayableInstallmentSummary struct {
	Seq         int
	AmountMinor string
	DueAt       time.Time
}

// PayableSummary is one payable of a list: its purchase statement's row as payable.get shows it, with its
// installments as stored, without the applications, adjustments and invoices and without what is applied, adjusted
// and open (derived, not stored). Kind is payable. Number is its statement's formal number. OrderIDs and
// CommitmentIDs are the orders and purchase commitments of its statement's lines; an opening payable has none and
// OpeningID set. UpdatedAt is when the statement's row last changed, and the order of the list.
type PayableSummary struct {
	StatementID    string
	Number         string
	Kind           string `enum:"payable"`
	Status         string `enum:"confirmed,reversed"`
	CounterpartyID string
	OrderIDs       []string
	CommitmentIDs  []string
	Currency       string
	MinorUnits     int
	AmountMinor    string
	Installments   []PayableInstallmentSummary
	OpeningID      string
	ConfirmedAt    time.Time
	UpdatedAt      time.Time
}

// PayablePage is a page of payables. Next is the After of the following page, empty on the last.
type PayablePage struct {
	Payables []PayableSummary
	Next     string
}

// FundRecordListQuery asks for a page of fund records. Direction is in (收款单) or out (付款单); Kind and Status are a
// fund record's (reversed included). CounterpartyID narrows to the records of one payer or payee (a conversion has
// none); Currency to those of accounts in one currency; Number to the record that has this formal number; ClaimID to the
// refunds that settle a remedy of one claim. From
// (included) and Until (excluded) bound the value date (UTC timestamps). Search keeps those whose ID, number or bank
// reference contains the text. After and Limit page as on every list.
type FundRecordListQuery struct {
	Direction      string
	Kind           string
	Status         string
	Currency       string
	CounterpartyID string
	Number         string
	ClaimID        string
	From           string
	Until          string
	Search         string
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q FundRecordListQuery) Validate() error {
	if err := checkList(q.After, q.Limit, listFilter{q.Direction, "/direction", oneOf(FundDirections)},
		listFilter{q.Kind, "/kind", oneOf(FundKinds)}, listFilter{q.Status, "/status", oneOf(FundStatuses)}, listFilter{q.Currency, "/currency", isCurrencyCode},
		listFilter{q.CounterpartyID, "/counterparty_id", kernel.ValidIdentifier}, listFilter{q.Number, "/number", documentNumber.MatchString},
		listFilter{q.ClaimID, "/claim_id", kernel.ValidIdentifier}, listFilter{q.Search, "/q", kernel.ValidSearchText}); err != nil {
		return err
	}
	_, _, err := period(q.From, q.Until, "/from", "/until", instantBound)
	return err
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q FundRecordListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// FundRecordSummary is one fund record of a list: the record's row as fund_record.get shows it, without its evidence,
// conversion sale, resolutions, draws, allocations, payer verifications and reversal, and without what is applied,
// drawn and available (derived, not stored). Number is its formal number (a receipt voucher's when Direction is in, a
// payment voucher's when out), empty for an opening prepayment's record and one from before fund records were
// numbered; BankReference is the bank's. ReceivedMinor is the amount on the bank account: received when Direction is
// in, paid when out; RemittedMinor and BankChargesMinor differ from it on a receipt only. UpdatedAt is when its row
// last changed, and the order of the list.
type FundRecordSummary struct {
	FundRecordID       string
	Number             string
	Kind               string `enum:"receipt,non_goods,payment,refund,returned_remittance,fx_conversion"`
	Direction          string `enum:"in,out"`
	Status             string `enum:"recorded,difference_resolved,reversed"`
	Version            int64
	CounterpartyID     string
	Currency           string
	MinorUnits         int
	ReceivedMinor      string
	RemittedMinor      string
	BankChargesMinor   string
	BankAccount        ConfigRef
	BankReference      string
	ValueDate          time.Time
	SourceFundRecordID string
	RecordedBy         kernel.ActorRef
	RecordedAt         time.Time
	UpdatedAt          time.Time
}

// FundRecordPage is a page of a FundRecordListQuery. Next is the After of the following page, empty on the last.
type FundRecordPage struct {
	FundRecords []FundRecordSummary
	Next        string
}

// CreditNoteListQuery asks for a page of credit notes. Kind is price_allowance, return or claim; Status requested,
// confirmed or rejected. StatementID narrows to the credit notes of one sales statement, OrderID to one order's,
// CounterpartyID to those on the statements of one customer; Number to the one that has this formal number; ClaimID to
// those that settle a remedy of one claim, whatever was decided of them. From
// (included) and Until (excluded) bound when it was requested (UTC timestamps). Search keeps those whose ID or number
// contains the text. After and Limit page as on every list.
type CreditNoteListQuery struct {
	Kind           string
	Status         string
	StatementID    string
	OrderID        string
	CounterpartyID string
	Number         string
	ClaimID        string
	From           string
	Until          string
	Search         string
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q CreditNoteListQuery) Validate() error {
	if err := checkList(q.After, q.Limit, listFilter{q.Kind, "/kind", oneOf(CreditNoteKinds)}, listFilter{q.Status, "/status", oneOf(CreditNoteStatuses)},
		listFilter{q.StatementID, "/statement_id", kernel.ValidIdentifier}, listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier},
		listFilter{q.CounterpartyID, "/counterparty_id", kernel.ValidIdentifier}, listFilter{q.Number, "/number", documentNumber.MatchString},
		listFilter{q.ClaimID, "/claim_id", kernel.ValidIdentifier}, listFilter{q.Search, "/q", kernel.ValidSearchText}); err != nil {
		return err
	}
	_, _, err := period(q.From, q.Until, "/from", "/until", instantBound)
	return err
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q CreditNoteListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// CreditNoteSummary is one credit note of a list: the credit note's row as credit_note.get shows it, with its
// statement's counterparty, without its evidence, sources, applications and the decision's reason, and without what
// is applied from it, its rest, its net and tax parts and whether it is effective (derived). Number is its formal
// number, empty while it is requested, when it was rejected and for one confirmed before credit notes were numbered.
// DecidedBy and DecidedAt are empty while it is requested. UpdatedAt is when its row last changed — its request, or
// its decision — and the order of the list.
type CreditNoteSummary struct {
	CreditNoteID   string
	Number         string
	CreditKind     string `json:"kind" enum:"price_allowance,return,claim"`
	Status         string `enum:"requested,confirmed,rejected"`
	Version        int64
	StatementID    string
	OrderID        string
	CounterpartyID string
	Currency       string
	MinorUnits     int
	AmountMinor    string
	Basis          string
	RequestedBy    kernel.ActorRef
	RequestedAt    time.Time
	DecidedBy      kernel.ActorRef
	DecidedAt      time.Time
	UpdatedAt      time.Time
}

// CreditNotePage is a page of a CreditNoteListQuery. Next is the After of the following page, empty on the last.
type CreditNotePage struct {
	CreditNotes []CreditNoteSummary
	Next        string
}

// ChargeListQuery asks for a page of charges. Status is estimated, pending or confirmed; SourceKind supplier_bill,
// logistics_offer or internal; SourcePartyID the party that issued the bill or the offer; OrderID keeps the charges
// that benefit the order (or a shipment of it); CostComponent is a charge's (S5R-D24); Number the charge that has
// this formal number. From (included) and Until (excluded) bound the day the charge occurred on (dates YYYY-MM-DD).
// Search keeps those whose ID, number or source reference contains the text. After and Limit page as on every list.
type ChargeListQuery struct {
	Status        string
	SourceKind    string
	SourcePartyID string
	OrderID       string
	CostComponent string
	Number        string
	From          string
	Until         string
	Search        string
	After         string
	Limit         int
}

// Validate checks the closed contract.
func (q ChargeListQuery) Validate() error {
	if err := checkList(q.After, q.Limit, listFilter{q.Status, "/status", oneOf(ChargeStatuses)},
		listFilter{q.SourceKind, "/source_kind", oneOf(ChargeSourceKinds)}, listFilter{q.SourcePartyID, "/source_party_id", kernel.ValidIdentifier},
		listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier}, listFilter{q.CostComponent, "/cost_component", oneOf(CostComponents)},
		listFilter{q.Number, "/number", documentNumber.MatchString}, listFilter{q.Search, "/q", kernel.ValidSearchText}); err != nil {
		return err
	}
	_, _, err := period(q.From, q.Until, "/from", "/until", dayBound)
	return err
}

// Period returns From and Until as days, nil when not set. Validate has accepted them.
func (q ChargeListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", dayBound)
	return from, until
}

// ChargeSummary is one charge of a list: the charge's row and its beneficiaries as charge.get shows them, without its
// conversion basis, basis text, evidence, allocations and payments, and without what is paid and open on it and its
// payment state (derived, not stored). Number is its formal number, empty while the charge is estimated or pending
// and for one confirmed before charges were numbered; Source.Reference is the issuer's. EstimateMinor is empty for a
// charge recorded without an estimate; AmountMinor may be negative (a credit). AllocationSeq is the allocation that
// counts, 0 when none. BilledBy, ConfirmedBy and their times are empty until the charge is billed and confirmed.
// UpdatedAt is when its row last changed, and the order of the list.
type ChargeSummary struct {
	ChargeID          string
	Number            string
	Status            string `enum:"estimated,pending,confirmed"`
	Version           int64
	Source            ChargeSource
	EstimateReference string
	FeeCategory       ConfigRef
	Currency          string
	MinorUnits        int
	EstimateMinor     string
	AmountMinor       string
	CostComponent     string `enum:"pre_carriage,export_clearance,main_carriage,insurance,supplied_material,other"`
	Recharged         bool
	OccurredOn        string
	AnalysisOn        string
	Beneficiaries     []ChargeTarget
	AllocationSeq     int
	RecordedBy        kernel.ActorRef
	RecordedAt        time.Time
	BilledBy          kernel.ActorRef
	BilledAt          time.Time
	ConfirmedBy       kernel.ActorRef
	ConfirmedAt       time.Time
	UpdatedAt         time.Time
}

// ChargePage is a page of a ChargeListQuery. Next is the After of the following page, empty on the last.
type ChargePage struct {
	Charges []ChargeSummary
	Next    string
}

// ListQueries are STL's audited list reads (stl.read). A query that fails validation is SCHEMA_INVALID at the member
// it names, and audited.
type ListQueries interface {
	// ListStatements is audited as settlement_statement.list.
	ListStatements(ctx context.Context, q StatementListQuery) (StatementPage, error)
	// ListReceivables is audited as receivable.list; CommitmentID is refused (a receivable settles no commitment).
	ListReceivables(ctx context.Context, q BalanceListQuery) (ReceivablePage, error)
	// ListPayables is audited as payable.list.
	ListPayables(ctx context.Context, q BalanceListQuery) (PayablePage, error)
	// ListFundRecords is audited as fund_record.list.
	ListFundRecords(ctx context.Context, q FundRecordListQuery) (FundRecordPage, error)
	// ListCreditNotes is audited as credit_note.list.
	ListCreditNotes(ctx context.Context, q CreditNoteListQuery) (CreditNotePage, error)
	// ListCharges is audited as charge.list.
	ListCharges(ctx context.Context, q ChargeListQuery) (ChargePage, error)
}
