package application

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	bs "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/bankstatement"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// Bank statements (WBS S8-03; api/bankstatements.go; the readers and the rules are domain package bankstatement's). What an
// import names of POL (R33: the bank account, the layout, the company's time zone) and EVD (R75: the file) it reads before
// STL's transaction, and reads the file there. A command on a line locks the fund records it names in the order of their
// IDs, then the statement: the order fund.record and fund.reverse lock in.

// Workbooks reads XLSX workbooks (Upstream.Workbooks; optional: without it a workbook is refused).
type Workbooks interface {
	// FirstSheet returns the rows of the first sheet of a workbook that hold a value, at most rows with at most columns
	// cells: ErrSheetTooLarge for more, ErrNoResult for a formula the workbook holds no result of, and another error for
	// a file it does not read.
	FirstSheet(workbook []byte, rows, columns int) ([]SheetRow, error)
}

// What FirstSheet says of a workbook it reads and STL does not take.
var (
	ErrSheetTooLarge = errors.New("stl: a sheet of the workbook is too large")
	ErrNoResult      = errors.New("stl: a formula of the workbook holds no result")
)

// SheetRow is a row of a sheet: its number, counted from 1, and its cells from the first column on. SheetCell is one of
// them, "" when it is empty: a number with a decimal point whatever its format shows, a date as YYYY-MM-DD with Date set.
type (
	SheetRow  = bs.Row
	SheetCell = bs.Cell
)

const (
	pathStatementID = "/args/statement_id"
	pathBankAccount = "/args/bank_account"
	pathLayout      = "/args/layout"
	pathFileID      = "/args/file_id"
)

// wholeCompany says why a command on bank statements is refused in another data scope.
const wholeCompany = "A bank statement is the whole company's: it takes company data scope"

// companyAccount is the bank account of the company that revision rc is, refused at path when it is none.
func companyAccount(rc polapi.ResolvedConfig, path string, sc kernel.Scope) (*polapi.BankAccount, error) {
	if err := rc.Check(path); err != nil {
		return nil, err
	}
	switch b := rc.Data.BankAccount; {
	case b == nil:
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "Not a bank account")
	case b.OwnerKind != fr.OwnerCompany || b.OwnerID != string(sc.Company):
		return nil, api.Reject(api.CodePartyEntityMismatch, path, "The bank account belongs to "+b.OwnerKind+" "+b.OwnerID+
			", not to this company")
	default:
		return b, nil
	}
}

// layoutMarks are the characters POL's words for a layout's marks stand for.
var layoutMarks = map[string]string{polapi.MarkNone: "", polapi.MarkComma: ",", polapi.MarkPoint: ".", polapi.MarkSpace: " ", polapi.MarkApostrophe: "'"}

func layoutOf(ref api.ConfigRef, b *polapi.BankStatementLayout) *bs.Layout {
	c := b.Columns
	return &bs.Layout{ID: ref.ConfigID, Revision: ref.Revision, SkipRows: b.SkipRows, SkipLastRows: b.SkipLastRows, Columns: bs.Columns{
		BookingDate: c.BookingDate, ValueDate: c.ValueDate, Amount: c.Amount, Debit: c.Debit, Credit: c.Credit, Balance: c.Balance,
		Reference: c.Reference, CounterpartyName: c.CounterpartyName, CounterpartyAccount: c.CounterpartyAccount, Text: c.Text, Account: c.Account,
		Currency: c.Currency}, DateFormat: b.DateFormat, Thousands: layoutMarks[b.ThousandsMark], Decimal: layoutMarks[b.DecimalMark], Sign: b.Sign}
}

// decoded is the text of a file in a layout's encoding.
func decoded(content []byte, encoding string) (string, error) {
	if encoding == polapi.EncodingGB18030 {
		// The decoder puts U+FFFD where the bytes are no character.
		text, err := simplifiedchinese.GB18030.NewDecoder().String(string(content))
		if err != nil || strings.ContainsRune(text, utf8.RuneError) {
			return "", bs.Reject(bs.CodeUnreadable, pathFileID, "The file is not in GB18030, the encoding its layout states")
		}
		return text, nil
	}
	if !utf8.Valid(content) {
		return "", bs.Reject(bs.CodeUnreadable, pathFileID, "The file is not in UTF-8, the encoding its layout states")
	}
	return string(content), nil
}

// importStatement runs bank_statement.import. The preparation reads the bank account and the layout, the company's time
// zone, the file and what the file says; the transaction guards both revisions and keeps the statement, unless it or a
// line of it stands.
type importStatement struct {
	s        Service
	cmd      api.ImportBankStatement
	configs  map[string]polapi.ResolvedConfig
	in       bs.Import
	existing *postgres.BankStatement
}

func (h *importStatement) Prepare(ctx context.Context) error {
	c := h.cmd
	p, err := identity.FromContext(ctx)
	if err != nil {
		return err
	}
	refs := map[string]polapi.ConfigRef{pathBankAccount: polRef(c.BankAccount)}
	if c.Layout != nil {
		refs[pathLayout] = polRef(*c.Layout)
	}
	if h.configs, err = h.s.resolveConfigs(ctx, h.s.Clock.Now(), refs); err != nil {
		return err
	}
	b, err := companyAccount(h.configs[pathBankAccount], pathBankAccount, p.Scope)
	if err != nil {
		return err
	}
	if strings.HasPrefix(b.AccountNumber, "*") {
		return kernel.Reject(kernel.CodePermissionDenied, pathBankAccount, "The file is compared with the account's number: that takes pol.read_sensitive")
	}
	h.in = bs.Import{ID: c.StatementID, Account: bs.BankAccount{ID: c.BankAccount.ConfigID, Revision: c.BankAccount.Revision, Number: b.AccountNumber},
		Format: c.Format}
	if h.in.Account.Currency, err = h.s.currencyOf(ctx, b.Currency, pathBankAccount); err != nil {
		return err
	}
	if h.in.Zone, err = h.s.companyZone(ctx, pathBankAccount); err != nil {
		return err
	}
	encoding := ""
	if c.Layout != nil {
		if err = h.configs[pathLayout].Check(pathLayout); err != nil {
			return err
		}
		l := h.configs[pathLayout].Data.BankStatementLayout
		if l == nil {
			return kernel.Reject(kernel.CodeReferenceInvalid, pathLayout, "Not a layout of bank statements")
		}
		h.in.Layout, encoding = layoutOf(*c.Layout, l), l.Encoding
	}
	f, err := h.s.Upstream.Sources.GetFile(ctx, c.FileID)
	if rej, refused := kernel.AsRejection(err); refused && rej.Code == kernel.CodeNotFound {
		return kernel.Reject(kernel.CodeReferenceInvalid, pathFileID, "EVD shows no such file")
	}
	if err != nil {
		return err
	}
	h.in.FileID, h.in.FileSHA256 = f.FileID, f.ContentSHA256
	h.in.Stated, err = h.stated(f, encoding)
	return err
}

// stated reads the statement the file holds.
func (h *importStatement) stated(f evdapi.FileView, encoding string) (bs.Stated, error) {
	workbook := f.MimeType == evdapi.MimeXLSX
	switch {
	case f.MimeType == evdapi.MimePDF:
		return bs.Stated{}, bs.Reject(bs.CodeUnreadable, pathFileID, "A PDF is not read: ask the bank for the statement as MT940, camt.053 or a table")
	case workbook && h.cmd.Format != api.BankFormatTable:
		return bs.Stated{}, bs.Reject(bs.CodeUnreadable, pathFileID, "The file is a workbook: its format is table, read with a layout")
	}
	var all []bs.Stated
	var err error
	switch h.cmd.Format {
	case api.BankFormatMT940:
		all, err = bs.ReadMT940(f.Content)
	case api.BankFormatCamt053:
		all, err = bs.ReadCamt053(f.Content)
	default:
		var rows []bs.Row
		if workbook {
			rows, err = h.sheet(f.Content)
		} else {
			var text string
			if text, err = decoded(f.Content, encoding); err == nil {
				rows, err = bs.SplitRows(text, *h.in.Layout)
			}
		}
		if err != nil {
			return bs.Stated{}, err
		}
		return bs.ReadTable(rows, *h.in.Layout, h.in.Account.Currency, workbook)
	}
	if err != nil {
		return bs.Stated{}, err
	}
	return bs.Choose(all, h.in.Account, h.cmd.StatementNumber)
}

func (h *importStatement) sheet(workbook []byte) ([]bs.Row, error) {
	if h.s.Upstream.Workbooks == nil {
		return nil, bs.Reject(bs.CodeUnreadable, pathFileID, "Workbooks are not read here: save the sheet as CSV")
	}
	// The rows above and below the lines are the layout's to skip, and one holds the headings.
	rows, err := h.s.Upstream.Workbooks.FirstSheet(workbook, bs.MaxLines+h.in.Layout.SkipRows+h.in.Layout.SkipLastRows+1, bs.MaxColumns)
	switch {
	case errors.Is(err, ErrSheetTooLarge):
		return nil, bs.Reject(bs.CodeUnreadable, pathFileID, "A sheet of the workbook is too large: import a shorter period, and leave only the statement in the workbook")
	case errors.Is(err, ErrNoResult):
		return nil, bs.Reject(bs.CodeUnreadable, pathFileID, "The workbook holds a formula without its result: open it, save it and upload it again")
	case err != nil:
		return nil, bs.Reject(bs.CodeUnreadable, pathFileID, "The file cannot be read as a workbook: save it as XLSX without macros, or as CSV")
	}
	return rows, nil
}

func (h *importStatement) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.existing, err = postgres.LoadBankStatement(ctx, exec, scope(ctx), h.cmd.StatementID, false)
	return err
}

func (h *importStatement) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, now := scope(ctx), kernel.Instant(h.s.Clock.Now())
	switch {
	case d.DataScope != authorization.DataScopeCompany:
		return action.Outcome{}, kernel.Reject(kernel.CodePermissionDenied, "/", wholeCompany)
	case h.existing != nil:
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, pathStatementID, "The statement ID is taken: what was read of a statement never changes")
	}
	for _, path := range []string{pathBankAccount, pathLayout} {
		if rc, ok := h.configs[path]; ok {
			if err := guardConfig(ctx, exec, rc.Ref, rc.ContentHash, now, path); err != nil {
				return action.Outcome{}, err
			}
		}
	}
	h.in.By = fundAct(d, now, "")
	s, err := bs.New(h.in)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = h.importedBefore(ctx, exec, s); err != nil {
		return action.Outcome{}, err
	}
	standing, err := postgres.StandingBankLines(ctx, exec, sc, s)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = bs.Overlap(standing); err != nil {
		// Another import of this file may have ended between the two reads: then the file is what is said, not its lines.
		if same := h.importedBefore(ctx, exec, s); same != nil {
			return action.Outcome{}, same
		}
		return action.Outcome{}, err
	}
	if err = postgres.InsertBankStatement(ctx, exec, sc, s); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: s.ID, RowVersion: s.Version, Status: s.Status}, nil
}

// importedBefore refuses a statement that stands already: the same file, or the same number and period.
func (h *importStatement) importedBefore(ctx context.Context, exec bentopg.Executor, s *bs.Statement) error {
	same, err := postgres.SameBankStatement(ctx, exec, scope(ctx), s)
	if err != nil || same == "" {
		return err
	}
	return api.Reject(api.CodeBusinessKeyConflict, pathFileID, "Imported before as "+same+": the same file, or the same number and period")
}

// ImportBankStatement keeps the statement in a file (bank_statement.import). Human only.
func (s Service) ImportBankStatement(ctx context.Context, cmd api.ImportBankStatement) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandImportBankStatement, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.StatementID}, cmd,
		cmd.Validate(), &importStatement{s: s, cmd: cmd})
}

// decideLine runs a command on line no of a statement: decide ends the line or opens it again, with the fund records
// records names, each as the movement on the statement's account.
type decideLine struct {
	s           Service
	statementID string
	no          int
	version     int64
	records     []string
	reason      string
	decide      func(s *bs.Statement, l *bs.Line, records []bs.Movement, by fr.Act) (bs.Decision, error)

	funds     map[string]*fr.FundRecord
	statement *postgres.BankStatement
	line      *postgres.BankLine
}

func (h *decideLine) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	sc := scope(ctx)
	h.funds, h.line = map[string]*fr.FundRecord{}, nil
	for _, id := range slices.Sorted(slices.Values(h.records)) {
		if h.funds[id], err = postgres.LoadFund(ctx, exec, sc, id, true); err != nil {
			return err
		}
	}
	if h.statement, err = postgres.LoadBankStatement(ctx, exec, sc, h.statementID, true); err != nil || h.statement == nil {
		return err
	}
	h.line, err = postgres.LoadBankLine(ctx, exec, sc, h.statementID, h.no)
	return err
}

func (h *decideLine) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	l := h.line
	switch {
	case h.statement == nil || d.DataScope != authorization.DataScopeCompany:
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, pathStatementID, "")
	case l == nil:
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/line", "The statement has "+strconv.Itoa(h.statement.LineCount)+" lines")
	case l.Version != h.version:
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	records := make([]bs.Movement, len(h.records))
	for i, id := range h.records {
		if h.funds[id] == nil {
			return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/fund_record_ids/"+strconv.Itoa(i), "STL has no such fund record")
		}
		moved, err := movementsOf(ctx, exec, h.funds[id])
		if err != nil {
			return action.Outcome{}, err
		}
		records[i] = l.On(&h.statement.Statement, moved)
	}
	dec, err := h.decide(&h.statement.Statement, &l.Line, records, fundAct(d, kernel.Instant(h.s.Clock.Now()), h.reason))
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SaveBankDecision(ctx, exec, scope(ctx), h.statementID, &l.Line, dec); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: l.ID, RowVersion: l.Version, Status: l.State}, nil
}

// movementsOf is what f moved on the company's bank accounts, each with the line that is matched with it.
func movementsOf(ctx context.Context, exec bentopg.Executor, f *fr.FundRecord) ([]bs.Movement, error) {
	sc := scope(ctx)
	var source *fr.FundRecord
	if f.FX != nil {
		var err error
		if source, err = postgres.LoadFund(ctx, exec, sc, f.SourceID, false); err != nil {
			return nil, err
		}
	}
	lines, err := postgres.FundLines(ctx, exec, sc, f.ID)
	if err != nil {
		return nil, err
	}
	moved := bs.Movements(f, source)
	for i := range moved {
		for _, l := range lines {
			if l.Side == moved[i].Side {
				moved[i].TakenBy = "line " + strconv.Itoa(l.No) + " of " + l.StatementID
			}
		}
	}
	return moved, nil
}

func (h *decideLine) run(ctx context.Context, name, key string, cmd api.Command, invalid error) (api.Receipt, error) {
	return h.s.run(ctx, action.Command{Name: name, IdempotencyKey: key, ObjectID: api.BankLineID(h.statementID, h.no), Reason: h.reason}, cmd, invalid, h)
}

// MatchBankLine ends a line in the fund records that recorded it (bank_statement.match_line). Human only.
func (s Service) MatchBankLine(ctx context.Context, cmd api.MatchBankLine) (api.Receipt, error) {
	h := &decideLine{s: s, statementID: cmd.StatementID, no: cmd.Line, version: cmd.ExpectedVersion, records: cmd.FundRecordIDs,
		decide: func(st *bs.Statement, l *bs.Line, records []bs.Movement, by fr.Act) (bs.Decision, error) {
			return l.Match(st, records, by)
		}}
	return h.run(ctx, api.CommandMatchBankLine, cmd.IdempotencyKey, cmd, cmd.Validate())
}

// SetAsideBankLine ends a line without a fund record (bank_statement.set_aside_line). Human only.
func (s Service) SetAsideBankLine(ctx context.Context, cmd api.SetAsideBankLine) (api.Receipt, error) {
	h := &decideLine{s: s, statementID: cmd.StatementID, no: cmd.Line, version: cmd.ExpectedVersion, reason: cmd.Note,
		decide: func(_ *bs.Statement, l *bs.Line, _ []bs.Movement, by fr.Act) (bs.Decision, error) {
			return l.SetAside(cmd.Category, by)
		}}
	return h.run(ctx, api.CommandSetAsideBankLine, cmd.IdempotencyKey, cmd, cmd.Validate())
}

// ReopenBankLine takes back what ended a line (bank_statement.reopen_line). Human only.
func (s Service) ReopenBankLine(ctx context.Context, cmd api.ReopenBankLine) (api.Receipt, error) {
	h := &decideLine{s: s, statementID: cmd.StatementID, no: cmd.Line, version: cmd.ExpectedVersion, reason: cmd.Reason,
		decide: func(_ *bs.Statement, l *bs.Line, _ []bs.Movement, by fr.Act) (bs.Decision, error) {
			return l.Reopen(by)
		}}
	return h.run(ctx, api.CommandReopenBankLine, cmd.IdempotencyKey, cmd, cmd.Validate())
}

// DiscardBankStatement takes a statement out of its account's statements (bank_statement.discard). Human only.
func (s Service) DiscardBankStatement(ctx context.Context, cmd api.DiscardBankStatement) (api.Receipt, error) {
	h := &change[postgres.BankStatement]{s: s, path: pathStatementID, version: cmd.ExpectedVersion, reason: cmd.Reason,
		load: func(ctx context.Context, exec bentopg.Executor) (*postgres.BankStatement, error) {
			return postgres.LoadBankStatement(ctx, exec, scope(ctx), cmd.StatementID, true)
		},
		stands: func(d authorization.Decision, x *postgres.BankStatement) (bool, int64) {
			return d.DataScope == authorization.DataScopeCompany, x.Version
		},
		apply: func(ctx context.Context, exec bentopg.Executor, x *postgres.BankStatement, by fr.Act) (action.Outcome, error) {
			if err := x.Discard(x.LineCount-x.Open, by); err != nil {
				return action.Outcome{}, err
			}
			if err := postgres.DiscardBankStatement(ctx, exec, scope(ctx), &x.Statement); err != nil {
				return action.Outcome{}, err
			}
			return action.Outcome{ObjectID: x.ID, RowVersion: x.Version, Status: x.Status}, nil
		}}
	return s.run(ctx, action.Command{Name: api.CommandDiscardBankStatement, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.StatementID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
}

// linesOfFund are the lines fund record id, whose row the caller holds, is matched with, their statements locked: no other
// line takes the record meanwhile, but a person may have opened one of these again before its statement was locked.
func linesOfFund(ctx context.Context, exec bentopg.Executor, id string) ([]postgres.BankLine, error) {
	sc := scope(ctx)
	seen, err := postgres.FundLines(ctx, exec, sc, id)
	if err != nil || len(seen) == 0 {
		return nil, err
	}
	for _, l := range seen {
		if _, err = postgres.LoadBankStatement(ctx, exec, sc, l.StatementID, true); err != nil {
			return nil, err
		}
	}
	if seen, err = postgres.FundLines(ctx, exec, sc, id); err != nil {
		return nil, err
	}
	out := make([]postgres.BankLine, len(seen))
	for i, l := range seen {
		x, err := postgres.LoadBankLine(ctx, exec, sc, l.StatementID, l.No)
		if err != nil {
			return nil, err
		}
		if x == nil {
			return nil, errors.New("stl: a matched line is not there: " + l.LineID)
		}
		out[i] = *x
	}
	return out, nil
}
