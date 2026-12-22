package api

import (
	"context"
	"strconv"
	"time"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Posting vouchers for the company's external general ledger, exported in batches (WBS S7-08; tactical model
// STL-AGG-GLExportBatch, SM-STL-GL-EXPORT, STL-INV-016, STL-INV-017; Context Map R33 and the external relationship "外部 ERP／总账 →
// STL"; humanOnlyCommands; role templates treasury and credit_manager). Brant is not the statutory ledger: a batch
// holds posting instructions (过账指令) made of STL's facts, the accountant imports its file, and the ledger's own
// voucher numbers are recorded here. Which fact debits and credits what is the table of STL's domain package glexport.
//
//	gl_export.prepare        human only (treasury), with company data scope: builds batch BatchID with PostingProfile (POL
//	                         gl_posting_profile, in force): one voucher for every fact STL recorded in [From, Until)
//	                         that no standing batch holds, oldest first. Until is not in the future (INVALID_KNOWN_VALUE).
//	                         A fact is in one standing batch at most: of two batches prepared at once the later holds what
//	                         the earlier left, and a period with nothing left is refused (GL_PERIOD_EMPTY), one with more
//	                         than 2,000 vouchers too (INVALID_KNOWN_VALUE /args/until: prepare it in parts). An account
//	                         the profile does not name is never guessed: GL_ACCOUNT_UNMAPPED names each posting role, bank
//	                         account or fee category that has none. Rates name, one for each currency other than the
//	                         profile's book currency, the fx_rate of purpose gl_booking that applies at the period's last
//	                         instant (REFERENCE_STALE names the one that does; FX_SCOPE_MISMATCH for another purpose or
//	                         currency pair, and for a currency no rate states). The same batch ID with the same members
//	                         answers with the batch as it is; with others it is INVALID_STATE.
//	gl_export.discard        human only (treasury, credit manager): gives the facts of a prepared batch back, for Reason. A
//	                         released batch is never discarded; nor one a voucher of a standing batch reverses
//	                         (INVALID_STATE: discard that one first).
//	gl_export.release        human only (credit manager), never the preparer (INDEPENDENT_REVIEW_REQUIRED): makes a
//	                         prepared batch final and writes its files. A batch that reverses a voucher of a batch only
//	                         prepared waits for it (INVALID_STATE).
//	gl_export.record_posted  human only (treasury): records for vouchers of a released batch the ledger's own number and
//	                         date, each once: reported again they change nothing, another number is INVALID_STATE. The
//	                         batch is posted once each voucher has its number. An accountant who merges vouchers
//	                         reports one number for several.
//
// The states are prepared, then released, then posted; or prepared, then discarded. What a batch exported is undone
// only by what STL undoes: the reverse voucher (红字) of an unapplied application, a reversed statement or a reversed
// fund record is in the batch of the period it was undone in, and names the voucher it reverses.
//
// Reads (stl.read, for callers with company data scope; to another the list is empty and a batch NOT_FOUND):
// gl_export.list, gl_export.get and gl_export.file. The files of a released batch never change: format json and csv
// (STL's standard files) for every batch, kingdee or yonyou for a profile of that target system. Whether a ledger
// imports a layout is NOT VERIFIED: the company tries it with its own software first.
//
// Request members: gl_export.prepare {batch_id, posting_profile {kind, id, revision}, from, until, rates [{kind, id,
// revision}]}; gl_export.discard {batch_id, expected_version, reason}; gl_export.release {batch_id, expected_version};
// gl_export.record_posted {batch_id, expected_version, vouchers [{voucher_id, external_number, posted_on}]}. Events
// (source idp-brant.stl, aggregate GLExportBatch): gl_export_prepared.v1 {batch_id, target_system, from, until,
// vouchers, content_sha256}, gl_export_discarded.v1 {batch_id, reason}, gl_export_released.v1 {batch_id, target_system,
// vouchers, content_sha256}, gl_export_numbered.v1 {batch_id, status, vouchers [{voucher_id, external_number,
// posted_on}]}.
const (
	CommandPrepareGLExport = "gl_export.prepare"
	CommandDiscardGLExport = "gl_export.discard"
	CommandReleaseGLExport = "gl_export.release"
	CommandRecordGLPosted  = "gl_export.record_posted"

	CommandListGLExports   = "gl_export.list"
	CommandGetGLExport     = "gl_export.get"
	CommandGetGLExportFile = "gl_export.file"

	EventGLExportPrepared  = "idp-brant.stl.gl_export_prepared.v1"
	EventGLExportDiscarded = "idp-brant.stl.gl_export_discarded.v1"
	EventGLExportReleased  = "idp-brant.stl.gl_export_released.v1"
	EventGLExportNumbered  = "idp-brant.stl.gl_export_numbered.v1"

	// KindGLPostingProfile is the POL kind a batch posts with.
	KindGLPostingProfile = "gl_posting_profile"

	// States of a batch (SM-STL-GL-EXPORT).
	GLExportPrepared  = "prepared"
	GLExportReleased  = "released"
	GLExportPosted    = "posted"
	GLExportDiscarded = "discarded"

	// Formats of a batch's files: STL's standard ones and the voucher-import layouts of Kingdee and Yonyou.
	GLFormatJSON    = "json"
	GLFormatCSV     = "csv"
	GLFormatKingdee = "kingdee"
	GLFormatYonyou  = "yonyou"

	// CodeGLAccountUnmapped: the posting profile names no account for what a fact posts to. CodeGLPeriodEmpty: nothing
	// STL recorded in the period waits for export.
	CodeGLAccountUnmapped = "GL_ACCOUNT_UNMAPPED" // 422
	CodeGLPeriodEmpty     = "GL_PERIOD_EMPTY"     // 409

	// Limits: a batch ID leaves room for the voucher's number in its voucher IDs (<batch_id>:0001), a batch holds at
	// most MaxGLVouchers.
	MaxGLBatchID    = 59
	MaxGLVouchers   = 2000
	maxGLRates      = 20
	maxLedgerNumber = 64
)

// The values a closed filter or member of the exports may name.
var (
	GLExportStatuses = []string{GLExportPrepared, GLExportReleased, GLExportPosted, GLExportDiscarded}
	GLFormats        = []string{GLFormatJSON, GLFormatCSV, GLFormatKingdee, GLFormatYonyou}
)

// PrepareGLExport builds batch BatchID of what STL recorded from From (included) until Until (excluded; UTC
// timestamps), posted with PostingProfile and stated in its book currency at Rates. Human only.
type PrepareGLExport struct {
	IdempotencyKey string
	BatchID        string
	PostingProfile ConfigRef
	From           string
	Until          string
	Rates          []ConfigRef `json:",omitempty"`
}

// DiscardGLExport discards prepared batch BatchID at ExpectedVersion for Reason. Human only.
type DiscardGLExport struct {
	IdempotencyKey  string
	BatchID         string
	ExpectedVersion int64
	Reason          string
}

// ReleaseGLExport releases prepared batch BatchID at ExpectedVersion. Human only, not the preparer.
type ReleaseGLExport struct {
	IdempotencyKey  string
	BatchID         string
	ExpectedVersion int64
}

// GLVoucherNumber is the ledger's own voucher of VoucherID: its number, 1–64 characters as the ledger writes it (such
// as 记-0012), and its date YYYY-MM-DD.
type GLVoucherNumber struct {
	VoucherID      string
	ExternalNumber string
	PostedOn       string
}

// RecordGLPosted records the ledger's numbers of vouchers of batch BatchID at ExpectedVersion: 1 to MaxGLVouchers, each
// voucher once. Human only.
type RecordGLPosted struct {
	IdempotencyKey  string
	BatchID         string
	ExpectedVersion int64
	Vouchers        []GLVoucherNumber
}

func (PrepareGLExport) stlCommand() {}
func (DiscardGLExport) stlCommand() {}
func (ReleaseGLExport) stlCommand() {}
func (RecordGLPosted) stlCommand()  {}

func glBatchID(id string) bool { return kernel.ValidIdentifier(id) && len(id) <= MaxGLBatchID }

// Validate checks the closed contract.
func (c PrepareGLExport) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !glBatchID(c.BatchID):
		return schema("/args/batch_id")
	}
	if err := c.PostingProfile.Validate(KindGLPostingProfile, "/args/posting_profile"); err != nil {
		return err
	}
	from, until, err := period(c.From, c.Until, "/args/from", "/args/until", instantBound)
	switch {
	case err != nil:
		return err
	case from == nil:
		return schema("/args/from")
	case until == nil:
		return schema("/args/until")
	case len(c.Rates) > maxGLRates:
		return schema("/args/rates")
	}
	for i, r := range c.Rates {
		if err = r.Validate(KindFXRate, "/args/rates/"+strconv.Itoa(i)); err != nil {
			return err
		}
	}
	return nil
}

// Period returns From and Until as instants. Validate has accepted them.
func (c PrepareGLExport) Period() (from, until time.Time) {
	f, u, _ := period(c.From, c.Until, "", "", instantBound)
	return *f, *u
}

// Validate checks the closed contract.
func (c DiscardGLExport) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !glBatchID(c.BatchID):
		return schema("/args/batch_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c ReleaseGLExport) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !glBatchID(c.BatchID):
		return schema("/args/batch_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	}
	return nil
}

// Validate checks the closed contract.
func (c RecordGLPosted) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !glBatchID(c.BatchID):
		return schema("/args/batch_id")
	case !versionOK(c.ExpectedVersion):
		return schema("/args/expected_version")
	case len(c.Vouchers) < 1 || len(c.Vouchers) > MaxGLVouchers:
		return schema("/args/vouchers")
	}
	seen := make(map[string]bool, len(c.Vouchers))
	for i, v := range c.Vouchers {
		p := "/args/vouchers/" + strconv.Itoa(i)
		_, day := Date(v.PostedOn)
		switch {
		case !kernel.ValidIdentifier(v.VoucherID) || seen[v.VoucherID]:
			return schema(p + "/voucher_id")
		case !Reason(v.ExternalNumber) || utf8.RuneCountInString(v.ExternalNumber) > maxLedgerNumber:
			return schema(p + "/external_number")
		case !day:
			return schema(p + "/posted_on")
		}
		seen[v.VoucherID] = true
	}
	return nil
}

// GLExportListQuery asks for a page of the batches, the last prepared first. Status is a batch's state; From (included)
// and Until (excluded) keep those whose period overlaps theirs (UTC timestamps, each may be absent). Search keeps those
// whose ID contains the text, whatever its case, or with a voucher whose source ID, document number or number in the
// ledger does. After is the Next of the previous page, empty for the first. Limit is 0 (kernel.DefaultListPage) to
// kernel.MaxListPage.
type GLExportListQuery struct {
	Status string
	From   string
	Until  string
	Search string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q GLExportListQuery) Validate() error {
	return checkCreditList(q.After, q.Limit, q.From, q.Until, listFilter{q.Status, "/status", oneOf(GLExportStatuses)},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q GLExportListQuery) Period() (from, until *time.Time) {
	from, until, _ = period(q.From, q.Until, "", "", instantBound)
	return from, until
}

// GLExportSummary is a batch in a list: its state and version, the posting profile it was built with, that profile's
// target system and book currency, its period, how many vouchers it holds and how many have their number in the ledger,
// and who prepared, discarded and released it and when.
type GLExportSummary struct {
	BatchID        string
	Status         string `enum:"prepared,released,posted,discarded"`
	Version        int64
	PostingProfile ConfigRef
	TargetSystem   string `enum:"standard,kingdee,yonyou"`
	BookCurrency   string
	BookMinorUnits int
	From           time.Time
	Until          time.Time
	VoucherCount   int
	NumberedCount  int
	PreparedBy     kernel.ActorRef
	PreparedAt     time.Time
	DiscardedBy    *kernel.ActorRef
	DiscardedAt    time.Time
	ReleasedBy     *kernel.ActorRef
	ReleasedAt     time.Time
	PostedAt       time.Time // when the last voucher's number was recorded
}

// GLExportPage is a page of a GLExportListQuery. Next is the After of the following page, empty on the last.
type GLExportPage struct {
	Exports []GLExportSummary
	Next    string
}

// GLExportView is a batch as of CheckedAt. DiscardReason is why it was discarded. Rates are those it was prepared with.
// Totals are what its vouchers debit and credit in each currency, the same in the book currency: the sides are equal.
// WaitingFacts counts what STL recorded, from the first period any standing batch covers until this batch's Until, that
// no standing batch holds: above 0, an earlier period was left out, a batch discarded and not prepared again, or a fact
// was still being recorded when the batch was prepared; another batch of that period takes them.
// ContentSHA256 is of the vouchers; Files are those of a released batch.
type GLExportView struct {
	GLExportSummary
	DiscardReason string
	Rates         []GLRateView
	Totals        []GLTotalView
	WaitingFacts  int
	ContentSHA256 string
	Files         []GLFileView
	Vouchers      []GLVoucherView
	CheckedAt     time.Time
}

// GLRateView is a rate of a batch: one unit of FromCurrency is Rate units of the book currency.
type GLRateView struct {
	FXRate       ConfigRef
	FXRateHash   string
	FromCurrency string
	Rate         string
}

// GLTotalView is what vouchers debit and credit in Currency, and the same in the book currency.
type GLTotalView struct {
	Currency        string
	MinorUnits      int
	DebitMinor      string
	CreditMinor     string
	BookDebitMinor  string
	BookCreditMinor string
}

// GLFileView is a file of a released batch: its format, name, size in bytes and SHA-256.
type GLFileView struct {
	Format   string `enum:"json,csv,kingdee,yonyou"`
	FileName string
	Size     int
	SHA256   string
}

// GLVoucherView is one posting instruction. Source and SourceID name the fact it posts (SourceSeq the resolution of a
// fund record's difference), SourceNumber the document's formal number, absent when it has none; Event is recorded, or
// reversed for what undoes it. VoucherDate is the day STL recorded it in the profile's time zone, BusinessDate the date
// the document gives itself. Reverses is the voucher this one takes back, with that voucher's number and date in the
// ledger once recorded; a reversed fact without it was never exported with this profile. ExternalNumber and PostedOn
// are the ledger's own voucher, with who recorded them and when.
type GLVoucherView struct {
	VoucherID        string
	Seq              int
	Source           string `enum:"settlement_statement,credit_note,payable_adjustment,fund_record,fund_difference,application,charge"`
	SourceID         string
	SourceSeq        int
	SourceNumber     string
	Event            string `enum:"recorded,reversed"`
	VoucherDate      string
	BusinessDate     string
	Summary          string
	Reverses         string
	ReversesNumber   string
	ReversesPostedOn string
	ExternalNumber   string
	PostedOn         string
	NumberedBy       *kernel.ActorRef
	NumberedAt       time.Time
	Lines            []GLLineView
}

// GLLineView is one line of a voucher: AmountMinor in Currency and BookAmountMinor in the book currency, both below
// zero on a reverse voucher, on Side of Account for posting role Role (bank: the account of the bank account), with the
// auxiliary dimensions the account takes. Missing names those the fact does not state: the accountant adds them.
type GLLineView struct {
	Seq             int
	Side            string `enum:"debit,credit"`
	Role            string `enum:"receivable,payable,customer_advances,supplier_advances,revenue,output_tax,purchases,input_tax,sales_allowances,credit_notes,bank_charges,customer_discounts,unverified_receipts,currency_clearing,exchange_difference,charges_payable,charge_expense,recharged_charges,bank"`
	Account         string
	Currency        string
	MinorUnits      int
	AmountMinor     string
	BookAmountMinor string
	CustomerID      string
	SupplierID      string
	OrderID         string
	Missing         []string `enum:"customer,supplier,order"`
}

// GLExportFile is a file of a released batch, its bytes the same on every read.
type GLExportFile struct {
	FileName  string
	MediaType string
	SHA256    string
	Content   []byte
}

// GLExportCommands is STL's command entry point for the ledger's batches; errors as for Commands.
type GLExportCommands interface {
	PrepareGLExport(ctx context.Context, cmd PrepareGLExport) (Receipt, error)
	DiscardGLExport(ctx context.Context, cmd DiscardGLExport) (Receipt, error)
	ReleaseGLExport(ctx context.Context, cmd ReleaseGLExport) (Receipt, error)
	RecordGLPosted(ctx context.Context, cmd RecordGLPosted) (Receipt, error)
}

// GLExportQueries are the audited reads of the batches (stl.read, company data scope).
type GLExportQueries interface {
	ListGLExports(ctx context.Context, q GLExportListQuery) (GLExportPage, error)
	GetGLExport(ctx context.Context, batchID string) (GLExportView, error)
	// GetGLExportFile returns the batch's file of format; INVALID_STATE for a batch not released, INVALID_KNOWN_VALUE at
	// /format for the layout of a ledger the batch is not for.
	GetGLExportFile(ctx context.Context, batchID, format string) (GLExportFile, error)
}
