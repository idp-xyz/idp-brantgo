package api

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Bank statements (银行流水导入与核对, WBS S8-03; tactical model STL-AGG-BankStatement, SM-STL-BANK-STATEMENT,
// SM-STL-BANK-LINE; STL-INV-028, STL-INV-029; Context Map R33, R75; humanOnlyCommands; role template treasury): what the
// bank says moved on an account comes in as a file, and each of its lines ends in the fund records that recorded it or is
// set aside without one, by a person. So it shows whether everything on the account was recorded and everything recorded
// is on the account.
//
//	bank_statement.import          human only (treasury): the statement in uploaded file FileID (EVD) of BankAccount, a bank
//	                               account of the company (POL, PARTY_ENTITY_MISMATCH for another's). Format is mt940,
//	                               camt053 or table: a CSV or TSV file or the first sheet of an XLSX workbook, read with
//	                               Layout, a POL bank_statement_layout. The file stays the evidence; what was read never
//	                               changes. A file that cannot be read is BANK_STATEMENT_UNREADABLE, one of another account
//	                               or currency BANK_STATEMENT_ACCOUNT_MISMATCH, one whose balances do not follow from its
//	                               lines to the last digit BANK_STATEMENT_NOT_BALANCED, and a line that stands twice or in a
//	                               statement imported before BANK_LINE_DUPLICATE, with the line numbers; the same statement
//	                               again is BUSINESS_KEY_CONFLICT. An opening balance that is not the closing balance of the
//	                               statement before is imported and shown as a gap. StatementNumber names one of several
//	                               statements of the account in a file.
//	bank_statement.match_line      human only (treasury): fund records recorded the line: on this account, its way, in its
//	                               currency, together its amount exactly (BANK_LINE_MISMATCH). A fund record belongs to one
//	                               line; a conversion to one on each of its two accounts.
//	bank_statement.set_aside_line  human only (treasury): no fund record is made of the line: a bank charge, interest, a
//	                               transfer between accounts of the company, or other, with a note.
//	bank_statement.reopen_line     human only (treasury): takes either back, for a reason.
//	bank_statement.discard         human only (treasury): the statement was read with the wrong account or layout, or is
//	                               replaced by a better file. Only while none of its lines is matched or set aside. Its
//	                               lines count for nothing then, and the file can be imported again.
//
// fund.record may be made from a line (funds.go, StatementLine): it states what the line says, the statement's file is
// evidence of it, and the line is matched with it at once. fund.reverse opens the lines of the record again. Nothing is
// matched without a person: the reads propose fund records, those with the line's bank reference first, then those of its
// amount valued within five days.
//
// Every command and read takes company data scope: a statement is the whole company's. An import also takes evd.read and
// pol.read_sensitive, to compare the account's number, of which no answer and no reason says more than the last four
// characters. A table without a column of the account cannot be compared: AccountStated is false. Settlement never waits for
// an open line.
//
// NOT VERIFIED: no bank's own file was at hand and no connection to a bank is built; the readers follow the published
// formats.
//
// Request members: bank_statement.import {statement_id, bank_account {kind, id, revision}, file_id, format, layout {kind,
// id, revision}, statement_number}; .match_line {statement_id, line, expected_version, fund_record_ids}; .set_aside_line
// {statement_id, line, expected_version, category, note}; .reopen_line {statement_id, line, expected_version, reason};
// .discard {statement_id, expected_version, reason}. A receipt's object is the statement (imported, version 1; discarded,
// version 2) or the line: its ID is "<statement_id>:<line, four digits>", its version and status the line's. Events: none.
const (
	CommandImportBankStatement  = "bank_statement.import"
	CommandMatchBankLine        = "bank_statement.match_line"
	CommandSetAsideBankLine     = "bank_statement.set_aside_line"
	CommandReopenBankLine       = "bank_statement.reopen_line"
	CommandDiscardBankStatement = "bank_statement.discard"

	CommandListBankStatements    = "bank_statement.list"
	CommandGetBankStatement      = "bank_statement.get"
	CommandListBankLines         = "bank_statement_line.list"
	CommandGetBankReconciliation = "bank_reconciliation.get"

	// KindBankStatementLayout is the POL configuration kind a table is read with.
	KindBankStatementLayout = "bank_statement_layout"

	BankFormatMT940   = "mt940"
	BankFormatCamt053 = "camt053"
	BankFormatTable   = "table"

	// States of a statement when read, and the status of its receipts imported and discarded: open while a line of it is
	// open, done when none is, or discarded.
	BankStatementImported  = "imported"
	BankStatementOpen      = "open"
	BankStatementDone      = "done"
	BankStatementDiscarded = "discarded"

	// States of a line (SM-STL-BANK-LINE).
	BankLineOpen      = "open"
	BankLineMatched   = "matched"
	BankLineSetAside  = "set_aside"
	BankLineDiscarded = "discarded"

	// Why a line is set aside.
	BankCategoryCharge      = "bank_charge"
	BankCategoryInterest    = "interest"
	BankCategoryOwnTransfer = "own_transfer"
	BankCategoryOther       = "other"

	// BankGapFound keeps the statements that do not begin where the one before ends.
	BankGapFound = "found"

	CodeBankStatementUnreadable      = "BANK_STATEMENT_UNREADABLE"       // 422: the file is not a statement of this form
	CodeBankStatementAccountMismatch = "BANK_STATEMENT_ACCOUNT_MISMATCH" // 422: the file is of another account or currency
	CodeBankStatementNotBalanced     = "BANK_STATEMENT_NOT_BALANCED"     // 422: the balances do not follow from the lines
	CodeBankLineDuplicate            = "BANK_LINE_DUPLICATE"             // 409: a line stands twice, or in a statement before
	CodeBankLineMismatch             = "BANK_LINE_MISMATCH"              // 422: a fund record is not what the line says

	// MaxBankStatementID is the most characters of a statement's ID: a line's ID adds its number.
	MaxBankStatementID = 59
	// MaxBankStatementLines is the most lines of one statement; a longer period comes in several files.
	MaxBankStatementLines = 2000
	// MaxBankLineRecords is the most fund records of one line.
	MaxBankLineRecords = 50
	// MaxReconciliationRows is the most lines and the most fund records a reconciliation lists; its totals cover all.
	MaxReconciliationRows = 500
	// MaxReconciliationDays is the longest period of a reconciliation.
	MaxReconciliationDays = 366

	maxBankStatementNumber = 35
)

// The closed sets of the reads' filters and of the commands' members.
var (
	BankStatementFormats = []string{BankFormatMT940, BankFormatCamt053, BankFormatTable}
	BankStatementStates  = []string{BankStatementOpen, BankStatementDone, BankStatementDiscarded}
	BankLineStates       = []string{BankLineOpen, BankLineMatched, BankLineSetAside, BankLineDiscarded}
	BankLineCategories   = []string{BankCategoryCharge, BankCategoryInterest, BankCategoryOwnTransfer, BankCategoryOther}
)

// ImportBankStatement keeps the statement of BankAccount in file FileID as StatementID. Layout is required for a table and
// for nothing else; StatementNumber, for the other formats, may name one statement of a file that holds several. Human
// only.
type ImportBankStatement struct {
	IdempotencyKey  string
	StatementID     string
	BankAccount     ConfigRef
	FileID          string
	Format          string `enum:"mt940,camt053,table"`
	Layout          *ConfigRef
	StatementNumber string
}

// MatchBankLine ends line Line of statement StatementID, at the line's ExpectedVersion, in the fund records FundRecordIDs,
// 1 to MaxBankLineRecords. Human only.
type MatchBankLine struct {
	IdempotencyKey  string
	StatementID     string
	Line            int
	ExpectedVersion int64
	FundRecordIDs   []string
}

// SetAsideBankLine ends line Line, at the line's ExpectedVersion, without a fund record: Category says what it is, Note
// what a reader has to know. Human only.
type SetAsideBankLine struct {
	IdempotencyKey  string
	StatementID     string
	Line            int
	ExpectedVersion int64
	Category        string `enum:"bank_charge,interest,own_transfer,other"`
	Note            string
}

// ReopenBankLine takes back what ended line Line, at the line's ExpectedVersion, for Reason. Human only.
type ReopenBankLine struct {
	IdempotencyKey  string
	StatementID     string
	Line            int
	ExpectedVersion int64
	Reason          string
}

// DiscardBankStatement takes statement StatementID, at ExpectedVersion, out of its account's statements for Reason. Human
// only.
type DiscardBankStatement struct {
	IdempotencyKey  string
	StatementID     string
	ExpectedVersion int64
	Reason          string
}

func (ImportBankStatement) stlCommand()  {}
func (MatchBankLine) stlCommand()        {}
func (SetAsideBankLine) stlCommand()     {}
func (ReopenBankLine) stlCommand()       {}
func (DiscardBankStatement) stlCommand() {}

// BankLineID is the ID of line line of statement statementID in receipts and in the audit trail.
func BankLineID(statementID string, line int) string {
	return fmt.Sprintf("%s:%04d", statementID, line)
}

func validStatementID(s string) bool {
	return kernel.ValidIdentifier(s) && len(s) <= MaxBankStatementID
}

// bankLine checks what every command on a line names.
func bankLine(key, statementID string, line int, version int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !validStatementID(statementID):
		return schema("/args/statement_id")
	case line < 1 || line > MaxBankStatementLines:
		return schema("/args/line")
	case !versionOK(version):
		return schema("/args/expected_version")
	}
	return nil
}

// Validate checks the closed contract.
func (c ImportBankStatement) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !validStatementID(c.StatementID):
		return schema("/args/statement_id")
	case !kernel.ValidIdentifier(c.FileID):
		return schema("/args/file_id")
	case indexOf(BankStatementFormats, c.Format) < 0:
		return schema("/args/format")
	case (c.Layout != nil) != (c.Format == BankFormatTable):
		return schema("/args/layout")
	case c.StatementNumber != "" && (c.Format == BankFormatTable || !shortLine(c.StatementNumber, maxBankStatementNumber)):
		return schema("/args/statement_number")
	}
	if c.Layout != nil {
		if err := c.Layout.Validate(KindBankStatementLayout, "/args/layout"); err != nil {
			return err
		}
	}
	return c.BankAccount.Validate(KindBankAccount, "/args/bank_account")
}

// Validate checks the closed contract.
func (c MatchBankLine) Validate() error {
	if err := bankLine(c.IdempotencyKey, c.StatementID, c.Line, c.ExpectedVersion); err != nil {
		return err
	}
	if len(c.FundRecordIDs) < 1 || len(c.FundRecordIDs) > MaxBankLineRecords {
		return schema("/args/fund_record_ids")
	}
	for i, id := range c.FundRecordIDs {
		if !kernel.ValidIdentifier(id) || indexOf(c.FundRecordIDs, id) != i {
			return schema("/args/fund_record_ids/" + strconv.Itoa(i))
		}
	}
	return nil
}

// Validate checks the closed contract.
func (c SetAsideBankLine) Validate() error {
	if err := bankLine(c.IdempotencyKey, c.StatementID, c.Line, c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case indexOf(BankLineCategories, c.Category) < 0:
		return schema("/args/category")
	case !Reason(c.Note):
		return schema("/args/note")
	}
	return nil
}

// Validate checks the closed contract.
func (c ReopenBankLine) Validate() error {
	if err := bankLine(c.IdempotencyKey, c.StatementID, c.Line, c.ExpectedVersion); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c DiscardBankStatement) Validate() error {
	if err := bankLine(c.IdempotencyKey, c.StatementID, 1, c.ExpectedVersion); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// StatementLineRef names line Line of bank statement StatementID.
type StatementLineRef struct {
	StatementID string
	Line        int
}

func (r StatementLineRef) validate(path string) error {
	switch {
	case !validStatementID(r.StatementID):
		return schema(path + "/statement_id")
	case r.Line < 1 || r.Line > MaxBankStatementLines:
		return schema(path + "/line")
	}
	return nil
}

// BankStatementListQuery asks for a page of the company's statements, the last changed first: a decision on a line changes
// its statement. BankAccountID narrows to one account, State to one state, Gap (found) to those that do not begin where the
// one before ends; From and Until (YYYY-MM-DD) keep those with a day in that period, both days included. Search keeps those
// whose ID or number contains the text. After and Limit page as on every list.
type BankStatementListQuery struct {
	BankAccountID string
	State         string
	Gap           string
	From          string
	Until         string
	Search        string
	After         string
	Limit         int
}

// Validate checks the closed contract.
func (q BankStatementListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.BankAccountID, "/bank_account_id", kernel.ValidIdentifier),
		kernel.Filter(q.State, "/state", kernel.OneOf(BankStatementStates...)), kernel.Filter(q.Gap, "/gap", kernel.OneOf(BankGapFound)),
		kernel.Filter(q.From, "/from", validDay), kernel.Filter(q.Until, "/until", validDay), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// BankLineListQuery asks for a page of the lines of the company's statements, the last changed first; State open is the
// worklist. BankAccountID and StatementID narrow to one account and one statement, Direction to the money that came in or
// went out; From and Until (YYYY-MM-DD) keep the lines valued in that period, both days included. Search keeps those whose
// statement ID, references, counterparty or text contains the text. After and Limit page as on every list.
type BankLineListQuery struct {
	BankAccountID string
	StatementID   string
	State         string
	Direction     string
	From          string
	Until         string
	Search        string
	After         string
	Limit         int
}

// Validate checks the closed contract.
func (q BankLineListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.BankAccountID, "/bank_account_id", kernel.ValidIdentifier),
		kernel.Filter(q.StatementID, "/statement_id", kernel.ValidIdentifier), kernel.Filter(q.State, "/state", kernel.OneOf(BankLineStates...)),
		kernel.Filter(q.Direction, "/direction", kernel.OneOf(FundDirections...)), kernel.Filter(q.From, "/from", validDay),
		kernel.Filter(q.Until, "/until", validDay), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// BankReconciliationQuery asks what of BankAccountID agrees between From and Until (YYYY-MM-DD, both days included, at most
// MaxReconciliationDays): each side by its value date.
type BankReconciliationQuery struct {
	BankAccountID string
	From          string
	Until         string
}

// Validate checks the closed contract.
func (q BankReconciliationQuery) Validate() error {
	if err := kernel.CheckList("", 0, kernel.Filter(q.BankAccountID, "/bank_account_id", kernel.ValidIdentifier),
		kernel.Filter(q.From, "/from", validDay), kernel.Filter(q.Until, "/until", validDay)); err != nil {
		return err
	}
	from, given := Date(q.From)
	until, _ := Date(q.Until)
	switch {
	case q.BankAccountID == "":
		return schema("/bank_account_id")
	case !given:
		return schema("/from")
	case until.Before(from) || !until.Before(from.AddDate(0, 0, MaxReconciliationDays)):
		return schema("/until")
	}
	return nil
}

// BankStatementSummary is a statement in a list: its account, file and number (absent for a table), its first and last day
// (YYYY-MM-DD), its balances, absent when the file states none, and how many of its lines are open. PreviousStatementID is
// the statement of the account before it; GapMinor its opening balance less the closing balance of that one, "0" when it
// begins where that one ends, absent when there is none before or one of the two states no balance.
type BankStatementSummary struct {
	StatementID         string
	RowVersion          int64
	State               string `enum:"open,done,discarded"`
	BankAccount         ConfigRef
	Currency            string
	MinorUnits          int
	Format              string `enum:"mt940,camt053,table"`
	FileID              string
	Number              string
	From                string
	Until               string
	OpeningMinor        string
	ClosingMinor        string
	LineCount           int
	OpenLineCount       int
	PreviousStatementID string
	GapMinor            string
	ImportedBy          kernel.ActorRef
	ImportedAt          time.Time
	UpdatedAt           time.Time
}

// BankStatementPage is a page of a BankStatementListQuery.
type BankStatementPage struct {
	Statements []BankStatementSummary
	CheckedAt  time.Time
	Next       string
}

// BankRecordView is what a standing fund record moved on a bank account and no line is matched with: Side account is its
// own account, sold the account a conversion sold from. ValueDate is the day (YYYY-MM-DD) of its value date in the
// company's time zone.
type BankRecordView struct {
	FundRecordID   string
	Number         string
	Kind           string `enum:"receipt,non_goods,payment,refund,returned_remittance,fx_conversion"`
	Side           string `enum:"account,sold"`
	Direction      string `enum:"in,out"`
	Currency       string
	MinorUnits     int
	AmountMinor    string
	ValueDate      string
	BankReference  string
	CounterpartyID string
}

// BankProposalView is a fund record that may have recorded an open line, and why it is proposed: it has the line's bank
// reference, or its amount and a value date within five days.
type BankProposalView struct {
	BankRecordView
	Basis string `enum:"bank_reference,amount"`
}

// BankLineRecordView is a fund record a line is matched with, by the side that moved money on the statement's account.
type BankLineRecordView struct {
	FundRecordID string
	Side         string `enum:"account,sold"`
	AmountMinor  string
}

// BankLineSummary is a line of a statement: what the bank says, and where it stands. LineID is the object of its receipts,
// RowVersion the version a command on it expects. RecordReference is the bank reference a fund record made from the line
// has to state, absent when the person states one; CounterpartyAccountEnd the last characters of the other party's account.
// Records are the fund records it is matched with; Category and Note say why it is set aside; Proposals, of an open line,
// what may have recorded it, the likeliest first.
type BankLineSummary struct {
	StatementID            string
	Line                   int
	LineID                 string
	RowVersion             int64
	State                  string `enum:"open,matched,set_aside,discarded"`
	BankAccountID          string
	Currency               string
	MinorUnits             int
	BookingDate            string
	ValueDate              string
	Direction              string `enum:"in,out"`
	AmountMinor            string
	BalanceMinor           string
	BankReference          string
	OwnerReference         string
	RecordReference        string
	Counterparty           string
	CounterpartyAccountEnd string
	Text                   string
	Records                []BankLineRecordView
	Category               string `enum:"bank_charge,interest,own_transfer,other"`
	Note                   string
	Proposals              []BankProposalView
	UpdatedAt              time.Time
}

// BankLinePage is a page of a BankLineListQuery.
type BankLinePage struct {
	Lines     []BankLineSummary
	CheckedAt time.Time
	Next      string
}

// BankLineDecisionView is a decision on a line, which it brought to Version. Note is the note of a line set aside or the
// reason why a decision was taken back; released says that ReversedFundRecordID, one of its fund records, was reversed.
type BankLineDecisionView struct {
	Version              int64
	Decision             string `enum:"matched,set_aside,reopened,released"`
	Category             string `enum:"bank_charge,interest,own_transfer,other"`
	Note                 string
	Records              []BankLineRecordView
	ReversedFundRecordID string
	DecidedBy            kernel.ActorRef
	DecidedAt            time.Time
}

// BankLineView is a line with every decision on it.
type BankLineView struct {
	BankLineSummary
	Decisions []BankLineDecisionView
}

// BankStatementDiscardView is who discarded a statement, when and why.
type BankStatementDiscardView struct {
	Reason      string
	DiscardedBy kernel.ActorRef
	DiscardedAt time.Time
}

// BankStatementView is a statement with its lines in the order of the file, as of CheckedAt. AccountStated says that the
// file names its account and it is this one; a table without a column for it does not. TimeZone is the company's when it
// was imported, which says what day a fund record is valued.
type BankStatementView struct {
	BankStatementSummary
	Layout               *ConfigRef
	AccountStated        bool
	FileSHA256           string
	TimeZone             string
	PreviousClosingMinor string
	Lines                []BankLineView
	Discarded            *BankStatementDiscardView
	CheckedAt            time.Time
}

// BankTotalView is one way of the money of an account in a period, in one currency: the lines of its statements with what
// of them is matched, set aside and open, and the standing fund records with what of them no line is matched with.
type BankTotalView struct {
	Direction        string `enum:"in,out"`
	Currency         string
	MinorUnits       int
	LineCount        int
	LinesMinor       string
	MatchedMinor     string
	SetAsideMinor    string
	OpenLineCount    int
	OpenLinesMinor   string
	RecordCount      int
	RecordsMinor     string
	OpenRecordCount  int
	OpenRecordsMinor string
}

// BankReconciliationView is what of an account agrees in a period: OpenLines are on the account and not recorded,
// OpenRecords recorded and on no line, each by value date, at most MaxReconciliationRows of either (LinesCut, RecordsCut:
// there are more); Totals count all of them. A line that is set aside is not open.
type BankReconciliationView struct {
	BankAccountID string
	From          string
	Until         string
	TimeZone      string
	Totals        []BankTotalView
	OpenLines     []BankLineSummary
	LinesCut      bool
	OpenRecords   []BankRecordView
	RecordsCut    bool
	CheckedAt     time.Time
}

// FundStatementLineView is a line of a bank statement in a fund record: Side is the account of the record it is on.
type FundStatementLineView struct {
	StatementID string
	Line        int
	FileID      string
	Side        string `enum:"account,sold"`
}

// BankCommands is STL's command entry point for bank statements; errors as for Commands.
type BankCommands interface {
	ImportBankStatement(ctx context.Context, cmd ImportBankStatement) (Receipt, error)
	MatchBankLine(ctx context.Context, cmd MatchBankLine) (Receipt, error)
	SetAsideBankLine(ctx context.Context, cmd SetAsideBankLine) (Receipt, error)
	ReopenBankLine(ctx context.Context, cmd ReopenBankLine) (Receipt, error)
	DiscardBankStatement(ctx context.Context, cmd DiscardBankStatement) (Receipt, error)
}

// BankQueries are the audited reads of the bank statements (stl.read, company data scope).
type BankQueries interface {
	ListBankStatements(ctx context.Context, q BankStatementListQuery) (BankStatementPage, error)
	GetBankStatement(ctx context.Context, statementID string) (BankStatementView, error)
	ListBankLines(ctx context.Context, q BankLineListQuery) (BankLinePage, error)
	GetBankReconciliation(ctx context.Context, q BankReconciliationQuery) (BankReconciliationView, error)
}
