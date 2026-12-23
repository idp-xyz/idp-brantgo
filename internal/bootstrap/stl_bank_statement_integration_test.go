//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/csv"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"go.idp.xyz/idp-brant/internal/ai/ingest/ingesttest"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Bank statements (WBS S8-03; tactical model STL-AGG-BankStatement, SM-STL-BANK-STATEMENT, SM-STL-BANK-LINE; STL-INV-028,
// STL-INV-029; Context Map R33, R75) on PostgreSQL 16. Python V0.50 has no STL.
//
// The world is the forwards' (stl_fx_forward_integration_test.go), with company.A's profile in Asia/Shanghai. The bank, its
// customers, the account numbers and the amounts are invented: no bank's own file is at hand. treasury.1 and treasury.2 import
// and match, manager.1 reverses fund records. bank is the composed platform's STL: it reads workbooks.

type bankWorld struct {
	*forwardWorld
	bank   *stl.Module
	layout polapi.ConfigRef // of the invented bank's table, which names the account in a column
}

const (
	bankNumber  = "6222000011112222" // of bank.usd and bank.cny
	payerNumber = "8888000099991234"
)

func newBankWorld(t *testing.T) *bankWorld {
	t.Helper()
	w := &bankWorld{forwardWorld: newForwardWorld(t)}
	w.bank = w.c.STL
	w.layout = w.statementLayout("layout.syn", func(*polapi.BankStatementLayout) {})
	return w
}

// The table of the invented bank: a title, the headings, a row for each movement, a row of totals.
var tableHeadings = []string{"本方账号", "交易日期", "起息日", "借方发生额", "贷方发生额", "余额", "交易流水号", "对方户名", "对方账号", "摘要"}

func (w *bankWorld) statementLayout(id string, change func(*polapi.BankStatementLayout)) polapi.ConfigRef {
	w.t.Helper()
	l := &polapi.BankStatementLayout{Name: "合成银行交易明细", Encoding: polapi.EncodingGB18030, SkipRows: 1, SkipLastRows: 1,
		Columns: polapi.StatementColumns{Account: "本方账号", BookingDate: "交易日期", ValueDate: "起息日", Debit: "借方发生额", Credit: "贷方发生额", Balance: "余额",
			Reference: "交易流水号", CounterpartyName: "对方户名", CounterpartyAccount: "对方账号", Text: "摘要"},
		DateFormat: "YYYYMMDD", ThousandsMark: polapi.MarkComma, DecimalMark: polapi.MarkPoint, Sign: polapi.SignByColumn}
	change(l)
	return w.configure(w.editor, w.reviewer, polapi.KindBankStatementLayout, id, 0, newWindow().from, time.Time{}, polapi.ConfigData{BankStatementLayout: l}, true)
}

// bankTx is a movement the bank states, booked and valued on the day n days from today; minor above zero is money in.
type bankTx struct {
	day       int
	minor     int64
	reference string
	name      string
	text      string
}

// bankFile is the bank's statement of an account, bankNumber when it names none, in USD when it names no currency.
type bankFile struct {
	account, currency, number string
	from, until               int
	opening                   int64
	txs                       []bankTx
}

func (f bankFile) of() (account, currency string) {
	if account, currency = f.account, f.currency; account == "" {
		account = bankNumber
	}
	if currency == "" {
		currency = "USD"
	}
	return account, currency
}

func (f bankFile) closing() int64 {
	total := f.opening
	for _, x := range f.txs {
		total += x.minor
	}
	return total
}

// signed returns minor without its sign, written with mark, and in for above zero, out for below.
func signed(minor int64, mark, in, out string) (string, string) {
	if minor < 0 {
		minor, in = -minor, out
	}
	return fmt.Sprintf("%d%s%02d", minor/100, mark, minor%100), in
}

func (w *bankWorld) mt940(f bankFile) string {
	account, currency := f.of()
	balance := func(n int, minor int64) string {
		amount, mark := signed(minor, ",", "C", "D")
		return mark + w.noon(n).Format("060102") + currency + amount
	}
	b := ":20:SYN\r\n:25:" + account + "\r\n:28C:" + f.number + "\r\n:60F:" + balance(f.from, f.opening) + "\r\n"
	for _, x := range f.txs {
		amount, mark := signed(x.minor, ",", "C", "D")
		b += ":61:" + w.noon(x.day).Format("0601020102") + mark + amount + "NTRFNONREF"
		if x.reference != "" {
			b += "//" + x.reference
		}
		b += "\r\n:86:" + x.name + " " + x.text + "\r\n"
	}
	return b + ":62F:" + balance(f.until, f.closing()) + "\r\n-\r\n"
}

func (w *bankWorld) camt053(f bankFile) string {
	account, currency := f.of()
	money := func(minor int64) string {
		amount, mark := signed(minor, ".", "CRDT", "DBIT")
		return `<Amt Ccy="` + currency + `">` + amount + `</Amt><CdtDbtInd>` + mark + `</CdtDbtInd>`
	}
	balance := func(kind string, n int, minor int64) string {
		return `<Bal><Tp><CdOrPrtry><Cd>` + kind + `</Cd></CdOrPrtry></Tp>` + money(minor) + `<Dt><Dt>` + w.day(n) + `</Dt></Dt></Bal>`
	}
	b := `<?xml version="1.0" encoding="UTF-8"?><Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.08"><BkToCstmrStmt><GrpHdr><MsgId>SYN</MsgId></GrpHdr>` +
		`<Stmt><Id>SYN</Id><ElctrncSeqNb>` + f.number + `</ElctrncSeqNb><Acct><Id><Othr><Id>` + account + `</Id></Othr></Id><Ccy>` + currency + `</Ccy></Acct>` +
		balance("OPBD", f.from, f.opening) + balance("CLBD", f.until, f.closing())
	for _, x := range f.txs {
		party := "Dbtr"
		if x.minor < 0 {
			party = "Cdtr"
		}
		b += `<Ntry>` + money(x.minor) + `<Sts><Cd>BOOK</Cd></Sts><BookgDt><Dt>` + w.day(x.day) + `</Dt></BookgDt><ValDt><Dt>` + w.day(x.day) + `</Dt></ValDt>`
		if x.reference != "" {
			b += `<AcctSvcrRef>` + x.reference + `</AcctSvcrRef>`
		}
		b += `<NtryDtls><TxDtls>`
		if x.name != "" {
			b += `<RltdPties><` + party + `><Pty><Nm>` + x.name + `</Nm></Pty></` + party + `><` + party + `Acct><Id><Othr><Id>` + payerNumber + `</Id></Othr></Id></` +
				party + `Acct></RltdPties>`
		}
		b += `<RmtInf><Ustrd>` + x.text + `</Ustrd></RmtInf></TxDtls></NtryDtls></Ntry>`
	}
	return b + `</Stmt></BkToCstmrStmt></Document>`
}

// table is the rows of the bank's table from the headings on, amounts with a comma between thousands.
func (w *bankWorld) table(f bankFile) [][]string {
	account, _ := f.of()
	grouped := func(minor int64) string {
		s, _ := signed(minor, ".", "", "")
		if len(s) > 6 {
			s = s[:len(s)-6] + "," + s[len(s)-6:]
		}
		return s
	}
	out, balance := [][]string{tableHeadings}, f.opening
	for _, x := range f.txs {
		balance += x.minor
		day, party, debit, credit := w.noon(x.day).Format("20060102"), "", "", grouped(x.minor)
		if x.minor < 0 {
			debit, credit = credit, debit
		}
		if x.name != "" {
			party = payerNumber
		}
		out = append(out, []string{account, day, day, debit, credit, grouped(balance), x.reference, x.name, party, x.text})
	}
	return out
}

func (w *bankWorld) csvFile(f bankFile) string {
	w.t.Helper()
	var b strings.Builder
	b.WriteString("合成银行交易明细\r\n")
	c := csv.NewWriter(&b)
	w.must(c.WriteAll(append(w.table(f), []string{"合计", "", "", "", "", "", strconv.Itoa(len(f.txs)) + " 笔", "", "", ""})))
	s, err := simplifiedchinese.GB18030.NewEncoder().String(b.String())
	w.must(err)
	return s
}

// workbook is the table with dates and amounts as Excel keeps them: serial numbers in a date format, and numbers.
func (w *bankWorld) workbook(f bankFile) string {
	cells := []ingesttest.Cell{{Ref: "A1", Text: "合成银行交易明细"}}
	for i, r := range w.table(f) {
		for k, v := range r {
			c := ingesttest.Cell{Ref: string(rune('A'+k)) + strconv.Itoa(i+2), Text: v}
			switch day, err := time.Parse("20060102", v); {
			case v == "":
				continue
			case i > 0 && (k == 1 || k == 2) && err == nil:
				c = ingesttest.Cell{Ref: c.Ref, Number: strconv.Itoa(int(day.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours()) / 24), Style: ingesttest.Date}
			case i > 0 && k >= 3 && k <= 5:
				c = ingesttest.Cell{Ref: c.Ref, Number: strings.ReplaceAll(v, ",", ""), Style: ingesttest.Fixed2}
			}
			cells = append(cells, c)
		}
	}
	cells = append(cells, ingesttest.Cell{Ref: "A" + strconv.Itoa(len(f.txs)+3), Text: "合计"})
	return string(ingesttest.Workbook{Sheets: []ingesttest.Sheet{{Name: "交易明细", Cells: cells}, {Name: "说明", Cells: []ingesttest.Cell{{Ref: "A1", Text: "合成"}}}}}.Bytes())
}

// uploaded registers content as file id with EVD, by what its name ends in.
func (w *bankWorld) uploaded(id, name, content string) string {
	w.t.Helper()
	mime := map[string]string{"sta": evdapi.MimeText, "xml": evdapi.MimeXML, "csv": evdapi.MimeCSV, "xlsx": evdapi.MimeXLSX, "pdf": evdapi.MimePDF}[name[strings.LastIndex(name, ".")+1:]]
	_, err := w.file(w.treasury, id, name, mime, content, "")
	w.must(err)
	return id
}

// importCmd imports file as statement id of the account of currency.
func (w *bankWorld) importCmd(id, currency, file, format string) stlapi.ImportBankStatement {
	account := w.bankUSD
	if currency == "CNY" {
		account = w.bankCNY
	}
	cmd := stlapi.ImportBankStatement{IdempotencyKey: w.key(), StatementID: id, BankAccount: stlRef(account), FileID: file, Format: format}
	if format == stlapi.BankFormatTable {
		l := stlRef(w.layout)
		cmd.Layout = &l
	}
	return cmd
}

// imported imports f as statement id, from an MT940 file.
func (w *bankWorld) imported(id string, f bankFile) {
	w.t.Helper()
	_, currency := f.of()
	w.must2(w.bank.ImportBankStatement(w.treasury, w.importCmd(id, currency, w.uploaded("file."+id, id+".sta", w.mt940(f)), stlapi.BankFormatMT940)))
}

func (w *bankWorld) statement(id string) stlapi.BankStatementView {
	w.t.Helper()
	v, err := w.bank.GetBankStatement(w.treasury, id)
	w.must(err)
	return v
}

func (w *bankWorld) line(id string, no int) stlapi.BankLineView {
	w.t.Helper()
	return w.statement(id).Lines[no-1]
}

func (w *bankWorld) discard(id string) error {
	_, err := w.bank.DiscardBankStatement(w.treasury2, stlapi.DiscardBankStatement{IdempotencyKey: w.key(), StatementID: id, ExpectedVersion: 1,
		Reason: "版式选错，重新导入（合成）"})
	return err
}

// recorded makes fund record id of kind: amount on the account of currency, valued at noon of the day n days from today.
func (w *bankWorld) recorded(id, kind, currency, amount string, n int, reference string) {
	w.t.Helper()
	cmd := w.receiptCmd(id, amount)
	cmd.FundKind, cmd.ValueDate, cmd.BankReference = kind, kernel.FormatTimestamp(w.noon(n)), reference
	if currency == "CNY" {
		cmd.Currency, cmd.BankAccount = stlRef(w.cny), stlRef(w.bankCNY)
	}
	w.must2(w.bank.RecordFund(w.treasury, cmd))
}

func (w *bankWorld) matchCmd(id string, no int, version int64, records ...string) stlapi.MatchBankLine {
	return stlapi.MatchBankLine{IdempotencyKey: w.key(), StatementID: id, Line: no, ExpectedVersion: version, FundRecordIDs: records}
}

func (w *bankWorld) match(id string, no int, version int64, records ...string) error {
	_, err := w.bank.MatchBankLine(w.treasury, w.matchCmd(id, no, version, records...))
	return err
}

func (w *bankWorld) setAside(id string, no int, version int64, category string) error {
	_, err := w.bank.SetAsideBankLine(w.treasury, stlapi.SetAsideBankLine{IdempotencyKey: w.key(), StatementID: id, Line: no, ExpectedVersion: version,
		Category: category, Note: "合成说明"})
	return err
}

func (w *bankWorld) reopen(id string, no int, version int64) error {
	_, err := w.bank.ReopenBankLine(w.treasury2, stlapi.ReopenBankLine{IdempotencyKey: w.key(), StatementID: id, Line: no, ExpectedVersion: version,
		Reason: "核对有误，重新核对（合成）"})
	return err
}

// wantReason fails unless err is refused with code at path for reason, a part of the whole, and shows no account number.
func wantReason(t *testing.T, what string, err error, wantCode, wantPath, wantReason string) {
	t.Helper()
	wantRefused(t, what, err, wantCode, wantPath)
	if r := reasonOf(err); !strings.Contains(r, wantReason) {
		t.Errorf("%s: refused for %q, want %q", what, r, wantReason)
	}
	for _, number := range []string{bankNumber, payerNumber, "6222000033334444"} {
		if strings.Contains(fmt.Sprint(err)+reasonOf(err), number) {
			t.Errorf("%s: the refusal shows an account number", what)
		}
	}
}

// aMonth has a movement of each kind: money in and out with a reference, a charge without one.
func aMonth() bankFile {
	return bankFile{number: "11", from: -20, until: -1, opening: 1000000, txs: []bankTx{
		{-18, 500000, "FT0018001", "Northwind Trading LLC", "合成发票 INV-17"},
		{-15, -120050, "FT0015001", "合成纺织厂", "加工费"},
		{-15, -1500, "", "", "手续费"},
		{-2, 67000, "FT0002001", "Northwind Trading LLC", "尾款"}}}
}

// STL-INV-028: a month comes in as MT940, as camt.053, as a table in GB18030 and as a workbook, and says the same each time:
// its lines, and balances that follow from them. A table has no number and covers its booking dates. The receipt is replayed,
// the statement read with the wrong layout is discarded, and its file can be imported again.
func TestABankStatementIsReadInEachFormat(t *testing.T) {
	w := newBankWorld(t)
	f := aMonth()
	unnamed := w.statementLayout("layout.unnamed", func(l *polapi.BankStatementLayout) { l.Columns.Account = "" })
	for _, c := range []struct {
		id, format, name, content string
		layout                    *polapi.ConfigRef
	}{
		{"bs.mt940", stlapi.BankFormatMT940, "statement.sta", w.mt940(f), nil},
		{"bs.camt", stlapi.BankFormatCamt053, "statement.xml", w.camt053(f), nil},
		{"bs.csv", stlapi.BankFormatTable, "statement.csv", w.csvFile(f), &w.layout},
		{"bs.xlsx", stlapi.BankFormatTable, "statement.xlsx", w.workbook(f), &unnamed},
	} {
		cmd := w.importCmd(c.id, "USD", w.uploaded("file."+c.id, c.name, c.content), c.format)
		table := c.layout != nil
		if table {
			l := stlRef(*c.layout)
			cmd.Layout = &l
		}
		r, err := w.bank.ImportBankStatement(w.treasury, cmd)
		if err != nil {
			t.Fatalf("%s: %v", c.id, err)
		}
		if again, err := w.bank.ImportBankStatement(w.treasury, cmd); err != nil || !again.Replayed || again.ActionID != r.ActionID || r.ObjectID != c.id ||
			r.RowVersion != 1 || r.Status != stlapi.BankStatementImported {
			t.Errorf("%s: received %+v, again %+v %v", c.id, r, again, err)
		}
		v := w.statement(c.id)
		from, until, number := w.day(-20), w.day(-1), "11"
		if table {
			from, until, number = w.day(-18), w.day(-2), ""
		}
		if v.State != stlapi.BankStatementOpen || v.RowVersion != 1 || v.BankAccount != stlRef(w.bankUSD) || v.Currency != "USD" || v.MinorUnits != 2 ||
			v.Format != c.format || v.FileID != cmd.FileID || v.Number != number || v.From != from || v.Until != until || v.OpeningMinor != "1000000" ||
			v.ClosingMinor != "1445450" || v.LineCount != 4 || v.OpenLineCount != 4 || v.PreviousStatementID != "" || v.GapMinor != "" ||
			v.AccountStated != (c.id != "bs.xlsx") || v.TimeZone != "Asia/Shanghai" || len(v.FileSHA256) != 64 || v.ImportedBy.ID != "treasury.1" ||
			(v.Layout != nil) != table || table && *v.Layout != *cmd.Layout {
			t.Errorf("%s: %+v", c.id, v.BankStatementSummary)
		}
		var lines []string
		for _, l := range v.Lines {
			lines = append(lines, fmt.Sprint(l.Line, l.BookingDate, l.ValueDate, l.Direction, l.AmountMinor, l.BankReference, l.State, l.RowVersion))
			if named := l.Line != 3 && c.format != stlapi.BankFormatMT940; (l.CounterpartyAccountEnd == "1234") != named || (l.Counterparty != "") != named ||
				!strings.Contains(l.Text, f.txs[l.Line-1].text) || (l.BalanceMinor != "") != table || l.RecordReference != l.BankReference {
				t.Errorf("%s: line %+v", c.id, l.BankLineSummary)
			}
		}
		if want := []string{fmt.Sprint(1, w.day(-18), w.day(-18), "in", "500000", "FT0018001", "open", 1), fmt.Sprint(2, w.day(-15), w.day(-15), "out", "120050",
			"FT0015001", "open", 1), fmt.Sprint(3, w.day(-15), w.day(-15), "out", "1500", "", "open", 1), fmt.Sprint(4, w.day(-2), w.day(-2), "in", "67000",
			"FT0002001", "open", 1)}; !slices.Equal(lines, want) {
			t.Errorf("%s: lines %q, want %q", c.id, lines, want)
		}
		w.must(w.discard(c.id))
		if v = w.statement(c.id); v.State != stlapi.BankStatementDiscarded || v.RowVersion != 2 || v.Discarded == nil || v.Discarded.DiscardedBy.ID != "treasury.2" ||
			v.OpenLineCount != 0 || v.Lines[0].State != stlapi.BankLineDiscarded || v.Lines[0].RowVersion != 1 {
			t.Errorf("%s: discarded %+v, line %+v", c.id, v, v.Lines[0])
		}
		wantReason(t, "discarded twice", w.discard(c.id), kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	again := w.importCmd("bs.again", "USD", "file.bs.mt940", stlapi.BankFormatMT940)
	w.must2(w.bank.ImportBankStatement(w.treasury, again))
}

// STL-INV-028, each refusal for its own reason, at its member, and never with more of an account number than its last four
// characters: who may not import, a file that cannot be read, one of another account or currency, balances that do not
// follow, a line twice, several statements in a file, the same statement again and lines imported before.
func TestAnImportIsRefusedForItsReason(t *testing.T) {
	w := newBankWorld(t)
	permissions := []string{stlapi.CommandImportBankStatement, stlapi.PermissionRead, "evd.read", "pol.read"}
	grant := func(kind, id, company, scope string, more ...string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: actorRef(kind, id), Permissions: append(slices.Clone(permissions), more...), DataScope: authorizationScope(scope)})
	}
	masked, own, agent := grant("human", "clerk.masked", "company.A", "company"), grant("human", "clerk.own", "company.A", "own", "pol.read_sensitive", evdapi.CommandRegisterFile),
		grant("ai", "agent.treasury", "company.A", "company", "pol.read_sensitive")
	f := aMonth()
	file := func(id, name, content string) string { return w.uploaded(id, name, content) }
	edited := func(change func(*bankFile)) bankFile {
		x := aMonth()
		change(&x)
		return x
	}
	good := file("f.good", "good.sta", w.mt940(f))
	other := w.configure(w.editor, w.reviewer, polapi.KindBankAccount, "bank.other", 0, newWindow().from, time.Time{}, polapi.ConfigData{BankAccount: &polapi.BankAccount{
		OwnerKind: polapi.OwnerCompany, OwnerID: "company.A", BankName: "synthetic bank", AccountNumber: "6222000033334444", Currency: "USD", Purpose: polapi.AccountBoth}}, true)
	utf8Layout := w.statementLayout("layout.utf8", func(l *polapi.BankStatementLayout) { l.Encoding = polapi.EncodingUTF8 })
	wrongHeading := w.statementLayout("layout.heading", func(l *polapi.BankStatementLayout) { l.Columns.Reference = "流水号" })
	noSkip := w.statementLayout("layout.noskip", func(l *polapi.BankStatementLayout) { l.SkipRows = 0 })
	allRows := w.statementLayout("layout.allrows", func(l *polapi.BankStatementLayout) { l.SkipLastRows = 0 })
	table := file("f.table", "table.csv", w.csvFile(f))
	workbook := file("f.workbook", "table.xlsx", w.workbook(f))
	two := edited(func(f *bankFile) { f.number, f.txs = "12", nil })
	as := func(file, format string, change ...func(*stlapi.ImportBankStatement)) stlapi.ImportBankStatement {
		cmd := w.importCmd("bs.1", "USD", file, format)
		for _, c := range change {
			c(&cmd)
		}
		return cmd
	}
	with := func(l polapi.ConfigRef) func(*stlapi.ImportBankStatement) {
		r := stlRef(l)
		return func(c *stlapi.ImportBankStatement) { c.Layout = &r }
	}
	of := func(a polapi.ConfigRef) func(*stlapi.ImportBankStatement) {
		return func(c *stlapi.ImportBankStatement) { c.BankAccount = stlRef(a) }
	}
	const mt940, camt053, tabular = stlapi.BankFormatMT940, stlapi.BankFormatCamt053, stlapi.BankFormatTable
	const unreadable, mismatch, unbalanced, duplicate = stlapi.CodeBankStatementUnreadable, stlapi.CodeBankStatementAccountMismatch, stlapi.CodeBankStatementNotBalanced,
		stlapi.CodeBankLineDuplicate
	refused := func(what string, ctx context.Context, cmd stlapi.ImportBankStatement, code, path, reason string) {
		t.Helper()
		_, err := w.bank.ImportBankStatement(ctx, cmd)
		wantReason(t, what, err, code, path, reason)
	}
	refused("a credit officer", w.officer, as(good, mt940), kernel.CodePermissionDenied, "/", "")
	refused("an AI agent", agent, as(good, mt940), kernel.CodePermissionDenied, "/", "")
	_, err := w.file(own, "f.own", "own.sta", evdapi.MimeText, w.mt940(f), "")
	w.must(err)
	refused("who sees only what is theirs", own, as("f.own", mt940), kernel.CodePermissionDenied, "/", "A bank statement is the whole company's: it takes company data scope")
	refused("who sees account numbers masked", masked, as(good, mt940), kernel.CodePermissionDenied, "/args/bank_account", "that takes pol.read_sensitive")
	refused("another party's account", w.treasury, as(good, mt940, of(w.bankOfAgent)), stlapi.CodePartyEntityMismatch, "/args/bank_account", "belongs to party agent.9")
	refused("no such file", w.treasury, as("f.none", mt940), kernel.CodeReferenceInvalid, "/args/file_id", "EVD shows no such file")
	refused("a layout for MT940", w.treasury, as(good, mt940, with(w.layout)), kernel.CodeSchemaInvalid, "/args/layout", "")
	refused("a table without a layout", w.treasury, as(table, tabular, func(c *stlapi.ImportBankStatement) { c.Layout = nil }), kernel.CodeSchemaInvalid, "/args/layout", "")

	refused("a table as MT940", w.treasury, as(table, mt940), unreadable, "/args/file_id", "An MT940 file is read as UTF-8, this one is in another encoding")
	refused("camt.053 as MT940", w.treasury, as(file("f.camt", "month.xml", w.camt053(f)), mt940), unreadable, "/args/file_id", "The file holds no MT940 message")
	refused("MT940 as camt.053", w.treasury, as(good, camt053), unreadable, "/args/file_id", "The file is no well-formed XML document")
	refused("a workbook as camt.053", w.treasury, as(workbook, camt053), unreadable, "/args/file_id", "The file is a workbook: its format is table, read with a layout")
	refused("a PDF", w.treasury, as(file("f.pdf", "month.pdf", string(ingesttest.PDF{Pages: []ingesttest.PDFPage{{Texts: []ingesttest.PDFText{{Font: "F1", Size: 12, X: 72, Y: 700, Text: "statement"}}}}}.Bytes())), mt940), unreadable, "/args/file_id", "A PDF is not read")
	refused("another encoding than the layout's", w.treasury, as(table, tabular, with(utf8Layout)), unreadable, "/args/file_id", "The file is not in UTF-8, the encoding its layout states")
	refused("a heading the table has not", w.treasury, as(table, tabular, with(wrongHeading)), unreadable, "/args/layout", "Row 2 of the file has no column 流水号")
	refused("the headings elsewhere", w.treasury, as(table, tabular, with(noSkip)), unreadable, "/args/layout", "Row 1 of the file does not hold the headings")
	refused("the row of totals taken for a line", w.treasury, as(table, tabular, with(allRows)), unreadable, "/args/file_id", "Row 7 of the file: the booking date is not of the form YYYYMMDD")

	refused("a file of another account", w.treasury, as(good, mt940, of(other)), mismatch, "/args/bank_account", "The file is of account ****2222, the bank account's number ends in ****4444")
	refused("a table of another account", w.treasury, as(workbook, tabular, of(other)), mismatch, "/args/bank_account", "The file is of account ****2222")
	refused("another currency", w.treasury, as(good, mt940, of(w.bankCNY)), mismatch, "/args/bank_account", "The file is in USD, the bank account in CNY")
	refused("a line left out", w.treasury, as(file("f.short", "short.sta", strings.Replace(w.mt940(f), w.mt940(f)[strings.Index(w.mt940(f), ":61:"):strings.LastIndex(w.mt940(f), ":61:")], "", 1)), mt940),
		unbalanced, "/args/file_id", "The opening balance 10000.00 USD and the 1 lines make 10670.00 USD, the closing balance is 14454.50 USD")
	refused("a balance that does not follow", w.treasury, as(file("f.gap", "gap.csv", strings.Replace(w.csvFile(f), "13,799.50", "13,799.60", 1)), tabular), unbalanced, "/args/file_id",
		"The balance of line 2 is 13799.60 USD; from line 1 and the amount it is 13799.50 USD")
	refused("a line twice", w.treasury, as(file("f.twice", "twice.sta", w.mt940(edited(func(f *bankFile) { f.txs = append(f.txs, f.txs[1]) }))), mt940), duplicate,
		"/args/file_id", "lines 2 and 5")

	several := file("f.several", "several.sta", w.mt940(f)+w.mt940(two))
	refused("several statements", w.treasury, as(several, mt940), kernel.CodeInvalidKnownValue, "/args/statement_number", "11, 12")
	refused("a number the file has not", w.treasury, as(several, mt940, func(c *stlapi.ImportBankStatement) { c.StatementNumber = "13" }), kernel.CodeInvalidKnownValue, "/args/statement_number", "11, 12")
	first := as(several, mt940, func(c *stlapi.ImportBankStatement) { c.StatementNumber = "11" })
	w.must2(w.bank.ImportBankStatement(w.treasury, first))
	second := as(several, mt940, func(c *stlapi.ImportBankStatement) { c.StatementID, c.StatementNumber = "bs.2", "12" })
	w.must2(w.bank.ImportBankStatement(w.treasury, second))
	if v := w.statement("bs.2"); v.State != stlapi.BankStatementDone || v.LineCount != 0 || v.Number != "12" {
		t.Errorf("a statement without a line %+v", v)
	}

	refused("the ID taken", w.treasury, as(good, mt940), kernel.CodeInvalidState, "/args/statement_id", "The statement ID is taken")
	next := func(file, format string) stlapi.ImportBankStatement {
		return as(file, format, func(c *stlapi.ImportBankStatement) { c.StatementID = "bs.3" })
	}
	same := next(several, mt940)
	same.StatementNumber = "11"
	refused("the same file again", w.treasury, same, stlapi.CodeBusinessKeyConflict, "/args/file_id", "Imported before as bs.1")
	refused("the number and period again, from another file", w.treasury, next(good, mt940), stlapi.CodeBusinessKeyConflict, "/args/file_id", "Imported before as bs.1")
	refused("lines imported before", w.treasury, next(table, tabular), duplicate, "/args/file_id", "lines 1, 2, 4, in statement bs.1")
	stranger := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "treasury.b"), Permissions: append(permissions, "pol.read_sensitive"), DataScope: "company"})
	refused("another company, which has no such account", stranger, next(good, mt940), kernel.CodeReferenceInvalid, "/args/bank_account", "")
	if p, err := w.bank.ListBankStatements(w.treasury, stlapi.BankStatementListQuery{}); err != nil || len(p.Statements) != 2 {
		t.Errorf("after the refusals %+v %v", p, err)
	}
}

// The statements of an account follow each other. One that does not open where the one before closes is imported and shown
// with the gap, which closes when the missing statement comes in later and opens again when that is discarded; a statement of
// another account does not count. Lines that stand in an earlier statement are refused by their numbers.
func TestAGapBetweenStatementsIsShownNotRefused(t *testing.T) {
	w := newBankWorld(t)
	one := bankFile{number: "1", from: -30, until: -21, opening: 0, txs: []bankTx{{-25, 100000, "FT1", "Northwind Trading LLC", "x"}}}
	two := bankFile{number: "2", from: -20, until: -11, opening: 100000, txs: []bankTx{{-12, -30000, "FT2", "合成纺织厂", "x"}}}
	three := bankFile{number: "3", from: -10, until: -1, opening: 70000, txs: []bankTx{{-10, 50000, "FT3", "Northwind Trading LLC", "x"}, {-1, -100, "", "", "手续费"}}}
	w.imported("bs.1", one)
	w.imported("bs.cny", bankFile{currency: "CNY", number: "1", from: -15, until: -11, opening: 999})
	w.imported("bs.3", three)
	stands := func(id, previous, closing, gap string) {
		t.Helper()
		if v := w.statement(id); v.PreviousStatementID != previous || v.PreviousClosingMinor != closing || v.GapMinor != gap {
			t.Errorf("%s follows %q, which closed at %q, with the gap %q; want %q %q %q", id, v.PreviousStatementID, v.PreviousClosingMinor, v.GapMinor, previous, closing, gap)
		}
	}
	gaps := func(want ...string) {
		t.Helper()
		p, err := w.bank.ListBankStatements(w.treasury, stlapi.BankStatementListQuery{Gap: stlapi.BankGapFound})
		w.must(err)
		var got []string
		for _, s := range p.Statements {
			got = append(got, s.StatementID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("a gap before %v, want %v", got, want)
		}
	}
	stands("bs.1", "", "", "")
	stands("bs.3", "bs.1", "100000", "-30000")
	gaps("bs.3")
	w.imported("bs.2", two)
	stands("bs.2", "bs.1", "100000", "0")
	stands("bs.3", "bs.2", "70000", "0")
	gaps()

	late := bankFile{number: "4", from: -10, until: -1, opening: 70000, txs: []bankTx{{-2, 1, "FT4", "x", "x"}, three.txs[0], {-1, -100, "", "", "手续费 二"}}}
	_, err := w.bank.ImportBankStatement(w.treasury, w.importCmd("bs.4", "USD", w.uploaded("file.bs.4", "late.sta", w.mt940(late)), stlapi.BankFormatMT940))
	wantReason(t, "a line of an earlier statement", err, stlapi.CodeBankLineDuplicate, "/args/file_id",
		"Imported before, by booking date, amount, direction and bank reference: lines 2, in statement bs.3")

	w.must(w.discard("bs.2"))
	stands("bs.2", "", "", "")
	stands("bs.3", "bs.1", "100000", "-30000")
	gaps("bs.3")
	w.must2(w.bank.ImportBankStatement(w.treasury, w.importCmd("bs.2b", "USD", "file.bs.2", stlapi.BankFormatMT940)))
	stands("bs.3", "bs.2b", "70000", "0")
}

// STL-INV-029: a person ends each line in the fund records that recorded it, on its account, going its way, together its
// amount to the cent, each record for one line only; or sets it aside for a category with a note; either is taken back for a
// reason. The reads propose for an open line the records with its bank reference first, then those of its amount valued
// within five days, and nothing is matched by itself.
func TestALineEndsInFundRecordsOrIsSetAside(t *testing.T) {
	w := newBankWorld(t)
	w.imported("bs.1", bankFile{number: "1", from: -20, until: -1, opening: 0, txs: []bankTx{
		{-18, 500000, "FT1", "Northwind Trading LLC", "x"}, {-15, 100000, "", "", "合并汇款"}, {-15, -120050, "FT3", "合成纺织厂", "x"},
		{-10, -1500, "", "", "手续费"}, {-8, 67000, "FT5", "Northwind Trading LLC", "x"}}})
	w.recorded("fund.reference", stlapi.FundReceipt, "USD", "4999.00", -3, "FT1") // the reference tells it, not the amount
	w.recorded("fund.1", stlapi.FundReceipt, "USD", "5000.00", -17, "other.1")
	w.recorded("fund.2a", stlapi.FundReceipt, "USD", "600.00", -15, "part.a")
	w.recorded("fund.2b", stlapi.FundNonGoods, "USD", "400.00", -14, "part.b")
	w.recorded("fund.3", stlapi.FundPayment, "USD", "1200.50", -15, "FT3")
	w.recorded("fund.cny", stlapi.FundReceipt, "CNY", "5000.00", -18, "FT1")
	w.recorded("fund.5near", stlapi.FundReceipt, "USD", "670.00", -3, "near")
	w.recorded("fund.5nearer", stlapi.FundReceipt, "USD", "670.00", -9, "nearer")
	w.recorded("fund.5far", stlapi.FundReceipt, "USD", "670.00", -2, "far")
	w.recorded("fund.reversed", stlapi.FundReceipt, "USD", "670.00", -8, "gone")
	w.reverseFund("fund.reversed")

	proposed := func(no int) (out []string) {
		for _, p := range w.line("bs.1", no).Proposals {
			out = append(out, p.FundRecordID+" "+p.Basis+" "+p.AmountMinor+" "+p.ValueDate)
		}
		return out
	}
	for no, want := range map[int][]string{
		1: {"fund.reference bank_reference 499900 " + w.day(-3), "fund.1 amount 500000 " + w.day(-17)},
		2: nil,
		3: {"fund.3 bank_reference 120050 " + w.day(-15)},
		4: nil,
		5: {"fund.5nearer amount 67000 " + w.day(-9), "fund.5near amount 67000 " + w.day(-3)},
	} {
		if got := proposed(no); !slices.Equal(got, want) {
			t.Errorf("line %d: proposed %q, want %q", no, got, want)
		}
	}

	permissions := []string{stlapi.CommandMatchBankLine, stlapi.CommandSetAsideBankLine, stlapi.CommandReopenBankLine, stlapi.CommandDiscardBankStatement, stlapi.PermissionRead}
	grant := func(kind, id, company, scope string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: actorRef(kind, id), Permissions: permissions, DataScope: authorizationScope(scope)})
	}
	for _, c := range []struct {
		what                    string
		ctx                     context.Context
		cmd                     stlapi.MatchBankLine
		code, path, wantsReason string
	}{
		{"a credit officer", w.officer, w.matchCmd("bs.1", 1, 1, "fund.1"), kernel.CodePermissionDenied, "/", ""},
		{"an AI agent", grant("ai", "agent.treasury", "company.A", "company"), w.matchCmd("bs.1", 1, 1, "fund.1"), kernel.CodePermissionDenied, "/", ""},
		{"who sees only what is theirs", grant("human", "clerk.own", "company.A", "own"), w.matchCmd("bs.1", 1, 1, "fund.1"), kernel.CodeNotFound, "/args/statement_id", ""},
		{"another company", grant("human", "treasury.b", "company.B", "company"), w.matchCmd("bs.1", 1, 1, "fund.1"), kernel.CodeNotFound, "/args/statement_id", ""},
		{"no such statement", w.treasury, w.matchCmd("bs.none", 1, 1, "fund.1"), kernel.CodeNotFound, "/args/statement_id", ""},
		{"no such line", w.treasury, w.matchCmd("bs.1", 6, 1, "fund.1"), kernel.CodeNotFound, "/args/line", "The statement has 5 lines"},
		{"another version", w.treasury, w.matchCmd("bs.1", 1, 2, "fund.1"), kernel.CodeVersionConflict, "/args/expected_version", ""},
		{"no such record", w.treasury, w.matchCmd("bs.1", 2, 1, "fund.2a", "fund.none"), kernel.CodeReferenceInvalid, "/args/fund_record_ids/1", "STL has no such fund record"},
		{"a record twice", w.treasury, w.matchCmd("bs.1", 2, 1, "fund.2a", "fund.2a"), kernel.CodeSchemaInvalid, "/args/fund_record_ids/1", ""},
		{"no record", w.treasury, w.matchCmd("bs.1", 2, 1), kernel.CodeSchemaInvalid, "/args/fund_record_ids", ""},
		{"a record on another account", w.treasury, w.matchCmd("bs.1", 1, 1, "fund.cny"), stlapi.CodeBankLineMismatch, "/args/fund_record_ids/0", "fund.cny moved no money on this bank account"},
		{"a record of the other way", w.treasury, w.matchCmd("bs.1", 1, 1, "fund.3"), stlapi.CodeBankLineMismatch, "/args/fund_record_ids/0", "fund.3 is money out, line 1 is money in"},
		{"a record reversed", w.treasury, w.matchCmd("bs.1", 5, 1, "fund.reversed"), kernel.CodeInvalidState, "/args/fund_record_ids/0", "fund.reversed is reversed"},
		{"records that do not add up", w.treasury, w.matchCmd("bs.1", 2, 1, "fund.2a"), stlapi.CodeBankLineMismatch, "/args/fund_record_ids",
			"The fund records add up to 600.00 USD, line 2 is 1000.00 USD"},
		{"what the reference proposes and the amount refuses", w.treasury, w.matchCmd("bs.1", 1, 1, "fund.reference"), stlapi.CodeBankLineMismatch, "/args/fund_record_ids",
			"The fund records add up to 4999.00 USD, line 1 is 5000.00 USD"},
	} {
		_, err := w.bank.MatchBankLine(c.ctx, c.cmd)
		wantReason(t, c.what, err, c.code, c.path, c.wantsReason)
	}

	cmd := w.matchCmd("bs.1", 1, 1, "fund.1")
	r, err := w.bank.MatchBankLine(w.treasury, cmd)
	w.must(err)
	if again, err := w.bank.MatchBankLine(w.treasury, cmd); err != nil || !again.Replayed || again.ActionID != r.ActionID || r.ObjectID != "bs.1:0001" || r.RowVersion != 2 ||
		r.Status != stlapi.BankLineMatched {
		t.Fatalf("matched %+v, again %+v %v", r, again, err)
	}
	w.must(w.match("bs.1", 2, 1, "fund.2b", "fund.2a"))
	wantReason(t, "a record another line has", w.match("bs.1", 5, 1, "fund.1"), kernel.CodeInvalidState, "/args/fund_record_ids/0", "fund.1 is matched with line 1 of bs.1")
	wantReason(t, "a matched line matched", w.match("bs.1", 1, 2, "fund.reference"), kernel.CodeInvalidState, "/args/line", "Line 1 is matched")
	wantReason(t, "a matched line set aside", w.setAside("bs.1", 1, 2, stlapi.BankCategoryOther), kernel.CodeInvalidState, "/args/line", "Line 1 is matched")
	w.must(w.match("bs.1", 3, 1, "fund.3"))
	w.must(w.setAside("bs.1", 4, 1, stlapi.BankCategoryCharge))
	if v := w.statement("bs.1"); v.State != stlapi.BankStatementOpen || v.OpenLineCount != 1 || v.RowVersion != 1 {
		t.Fatalf("with a line open %+v", v.BankStatementSummary)
	}
	wantReason(t, "an open line opened", w.reopen("bs.1", 5, 1), kernel.CodeInvalidState, "/args/line", "Line 5 is open")
	w.must(w.match("bs.1", 5, 1, "fund.5near"))

	v := w.statement("bs.1")
	if v.State != stlapi.BankStatementDone || v.OpenLineCount != 0 {
		t.Fatalf("with no line open %+v", v.BankStatementSummary)
	}
	if l := v.Lines[1]; l.State != stlapi.BankLineMatched || !slices.Equal(l.Records, []stlapi.BankLineRecordView{{FundRecordID: "fund.2a", Side: "account", AmountMinor: "60000"},
		{FundRecordID: "fund.2b", Side: "account", AmountMinor: "40000"}}) || len(l.Decisions) != 1 || l.Decisions[0].DecidedBy.ID != "treasury.1" || l.Proposals != nil {
		t.Errorf("a line of two records %+v", l)
	}
	if l := v.Lines[3]; l.State != stlapi.BankLineSetAside || l.Category != stlapi.BankCategoryCharge || l.Note != "合成说明" || l.RowVersion != 2 {
		t.Errorf("a line set aside %+v", l)
	}
	if f, err := w.bank.GetFundRecord(w.treasury, "fund.2a"); err != nil || f.StatementLine != nil || !slices.Equal(f.StatementLines, []stlapi.FundStatementLineView{
		{StatementID: "bs.1", Line: 2, FileID: "file.bs.1", Side: "account"}}) {
		t.Errorf("the fund record names %+v %+v, %v", f.StatementLine, f.StatementLines, err)
	}
	wantReason(t, "discarded with what was decided", w.discard("bs.1"), kernel.CodeInvalidState, "/args/statement_id", "5 lines are matched or set aside: open them again first")

	// Both are taken back: the records are free, and the line keeps what became of it.
	w.must(w.reopen("bs.1", 2, 2))
	w.must(w.reopen("bs.1", 4, 2))
	wantReason(t, "an old version", w.reopen("bs.1", 4, 2), kernel.CodeVersionConflict, "/args/expected_version", "")
	w.must(w.setAside("bs.1", 2, 3, stlapi.BankCategoryOther))
	l := w.line("bs.1", 2)
	var became []string
	for _, d := range l.Decisions {
		became = append(became, fmt.Sprint(d.Version, " ", d.Decision, " ", d.Category, len(d.Records), " ", d.DecidedBy.ID))
	}
	if want := []string{"2 matched 2 treasury.1", "3 reopened 0 treasury.2", "4 set_aside other0 treasury.1"}; !slices.Equal(became, want) || l.RowVersion != 4 || len(l.Records) != 0 {
		t.Errorf("line 2 became %q, want %q; now %+v", became, want, l.BankLineSummary)
	}
	if f, err := w.bank.GetFundRecord(w.treasury, "fund.2a"); err != nil || len(f.StatementLines) != 0 {
		t.Errorf("a record let go names %+v, %v", f.StatementLines, err)
	}
	for no, version := range map[int]int64{1: 2, 2: 4, 3: 2, 5: 2} {
		w.must(w.reopen("bs.1", no, version))
	}
	w.must(w.discard("bs.1"))
	wantReason(t, "a line of a discarded statement", w.match("bs.1", 1, 3, "fund.1"), kernel.CodeInvalidState, "/args/line", "The statement is discarded")
	wantReason(t, "a line of a discarded statement opened", w.reopen("bs.1", 1, 3), kernel.CodeInvalidState, "/args/line", "The statement is discarded")
}

// fromLine is a receipt of customer.1 made from line no of statement id: what the line says at noon of its value date, with
// no evidence of its own.
func (w *bankWorld) fromLine(fund, id string, no int) stlapi.RecordFund {
	w.t.Helper()
	l := w.line(id, no)
	day, err := time.ParseInLocation(time.DateOnly, l.ValueDate, w.zone)
	w.must(err)
	amount, err := strconv.ParseInt(l.AmountMinor, 10, 64)
	w.must(err)
	text, _ := signed(amount, ".", "", "")
	cmd := w.receiptCmd(fund, text)
	cmd.ValueDate, cmd.BankReference, cmd.EvidenceIDs = kernel.FormatTimestamp(day.Add(12*time.Hour)), l.RecordReference, nil
	cmd.StatementLine = &stlapi.StatementLineRef{StatementID: id, Line: no}
	return cmd
}

// A fund record is made from a line in one step: it says what the line says, the statement's file is evidence of it, and the
// line is matched with it. When the record is reversed the line is open again, and a new record can be made from it.
func TestAFundRecordIsMadeFromALine(t *testing.T) {
	w := newBankWorld(t)
	w.imported("bs.1", bankFile{number: "1", from: -20, until: -1, opening: 0, txs: []bankTx{{-18, 500000, "FT 1", "Northwind Trading LLC", "x"},
		{-15, 100000, "", "", "合并汇款"}, {-15, -120050, "FT3", "合成纺织厂", "x"}, {-8, 67000, "合成/5", "Northwind Trading LLC", "x"}}})
	clerk := creator(w.world, "clerk.own", "")
	w.party(clerk, "customer.own", true, w.source(clerk, "evidence.own", "合成主体资料"))
	own := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "clerk.own"), DataScope: "own", Permissions: []string{
		stlapi.CommandRecordFund, stlapi.PermissionRead, "evd.read", "pol.read", "pol.read_sensitive", "pty.read"}})
	for _, c := range []struct {
		what, code, path, reason string
		ctx                      context.Context
		change                   func(*stlapi.RecordFund)
	}{
		{"no such line", kernel.CodeReferenceInvalid, "/args/statement_line", "STL has no such line of a bank statement", w.treasury, func(c *stlapi.RecordFund) { c.StatementLine.Line = 9 }},
		{"no such statement", kernel.CodeReferenceInvalid, "/args/statement_line", "STL has no such line of a bank statement", w.treasury, func(c *stlapi.RecordFund) { c.StatementLine.StatementID = "bs.none" }},
		{"who does not see statements", kernel.CodeReferenceInvalid, "/args/statement_line", "STL has no such line of a bank statement", own, func(c *stlapi.RecordFund) { c.CounterpartyID = "customer.own" }},
		{"another amount", stlapi.CodeBankLineMismatch, "/args/received_amount", "Line 1 is 5000.00 USD", w.treasury, func(c *stlapi.RecordFund) { c.ReceivedAmount = "4999.99" }},
		{"another day", stlapi.CodeBankLineMismatch, "/args/value_date", "Line 1 has the value date " + w.day(-18), w.treasury, func(c *stlapi.RecordFund) {
			c.ValueDate = kernel.FormatTimestamp(w.noon(-18).Add(-12*time.Hour - time.Microsecond))
		}},
		{"another reference", stlapi.CodeBankLineMismatch, "/args/bank_reference", "Line 1 has the bank reference FT1", w.treasury, func(c *stlapi.RecordFund) { c.BankReference = "FT2" }},
		{"another account", stlapi.CodeBankLineMismatch, "/args/bank_account", "Line 1 is of another bank account: bank.usd", w.treasury, func(c *stlapi.RecordFund) {
			c.BankAccount, c.Currency = stlRef(w.bankCNY), stlRef(w.cny)
		}},
		{"the other way", stlapi.CodeBankLineMismatch, "/args/statement_line", "Line 1 is money in, the record is money out", w.treasury, func(c *stlapi.RecordFund) { c.FundKind = stlapi.FundPayment }},
		{"no evidence and no line", kernel.CodeSchemaInvalid, "/args/evidence_ids", "", w.treasury, func(c *stlapi.RecordFund) { c.StatementLine = nil }},
	} {
		cmd := w.fromLine("fund.1", "bs.1", 1)
		c.change(&cmd)
		_, err := w.bank.RecordFund(c.ctx, cmd)
		wantReason(t, c.what, err, c.code, c.path, c.reason)
	}

	// Midnight in Shanghai begins the line's day: the day before in UTC.
	cmd := w.fromLine("fund.1", "bs.1", 1)
	cmd.ValueDate = kernel.FormatTimestamp(w.noon(-18).Add(-12 * time.Hour))
	r, err := w.bank.RecordFund(w.treasury, cmd)
	w.must(err)
	if again, err := w.bank.RecordFund(w.treasury, cmd); err != nil || !again.Replayed || again.ActionID != r.ActionID || r.ReceivedMinor != "500000" {
		t.Fatalf("recorded %+v, again %+v %v", r, again, err)
	}
	from := stlapi.FundStatementLineView{StatementID: "bs.1", Line: 1, FileID: "file.bs.1", Side: "account"}
	f, err := w.bank.GetFundRecord(w.treasury, "fund.1")
	w.must(err)
	if f.StatementLine == nil || *f.StatementLine != from || !slices.Equal(f.StatementLines, []stlapi.FundStatementLineView{from}) || len(f.EvidenceIDs) != 0 || f.BankReference != "FT1" {
		t.Fatalf("a record made from a line %+v", f)
	}
	if l := w.line("bs.1", 1); l.State != stlapi.BankLineMatched || l.RowVersion != 2 || len(l.Records) != 1 || l.Records[0].FundRecordID != "fund.1" {
		t.Fatalf("its line %+v", l.BankLineSummary)
	}
	_, err = w.bank.RecordFund(w.treasury, w.fromLine("fund.again", "bs.1", 1))
	wantReason(t, "a second record of the reference", err, stlapi.CodeBusinessKeyConflict, "/args/bank_reference", "The bank reference is recorded on the account as fund.1")

	// Line 2 has no reference and line 4 one a fund record cannot take: the person states it, and may add evidence.
	cmd = w.fromLine("fund.4", "bs.1", 4)
	if cmd.BankReference != "" {
		t.Fatalf("line 4 proposes the reference %q", cmd.BankReference)
	}
	cmd.BankReference, cmd.EvidenceIDs = "SYN-5", []string{w.advice}
	w.must2(w.bank.RecordFund(w.treasury, cmd))
	cmd.IdempotencyKey, cmd.FundRecordID, cmd.BankReference = w.key(), "fund.again", "SYN-6"
	_, err = w.bank.RecordFund(w.treasury, cmd)
	wantReason(t, "a second record of the line", err, kernel.CodeInvalidState, "/args/statement_line", "Line 4 is matched")
	payment := w.fromLine("fund.3", "bs.1", 3)
	payment.FundKind, payment.CounterpartyID = stlapi.FundPayment, "agent.9"
	w.must2(w.bank.RecordFund(w.treasury, payment))

	// The reversal opens the line and gives its reason; the record keeps what it was made from.
	w.reverseFund("fund.1")
	l := w.line("bs.1", 1)
	if d := l.Decisions[len(l.Decisions)-1]; l.State != stlapi.BankLineOpen || l.RowVersion != 3 || len(l.Records) != 0 || d.Decision != "released" || d.ReversedFundRecordID != "fund.1" ||
		d.Note != "银行退回该笔结汇（合成）" || d.DecidedBy.ID != "manager.1" {
		t.Fatalf("after the reversal %+v, %+v", l.BankLineSummary, d)
	}
	if f, err = w.bank.GetFundRecord(w.treasury, "fund.1"); err != nil || f.StatementLine == nil || len(f.StatementLines) != 0 || f.Status != stlapi.FundReversed {
		t.Fatalf("the reversed record %+v %v", f, err)
	}
	w.must2(w.bank.RecordFund(w.treasury, w.fromLine("fund.1b", "bs.1", 1)))
	if l = w.line("bs.1", 1); l.State != stlapi.BankLineMatched || l.RowVersion != 4 || l.Records[0].FundRecordID != "fund.1b" {
		t.Fatalf("recorded again %+v", l.BankLineSummary)
	}
}

// A conversion moves money on two accounts and has a line on each: the bought side on the one it is recorded on, the sold
// side on the account of the record it was sold from. Its reversal opens both, and the other records of a line are free too.
func TestAConversionHasALineOnEachOfItsAccounts(t *testing.T) {
	w := newBankWorld(t)
	w.imported("usd.1", bankFile{number: "1", from: -20, until: -1, opening: 0, txs: []bankTx{{-18, 100000, "FT1", "Northwind Trading LLC", "x"}, {-2, -90000, "FX9", "", "结汇"}}})
	w.imported("cny.1", bankFile{currency: "CNY", number: "1", from: -20, until: -1, opening: 0, txs: []bankTx{{-2, 634500, "FX9", "", "结汇"}}})
	w.must2(w.bank.RecordFund(w.treasury, w.fromLine("fund.1", "usd.1", 1)))
	convert := func(id, sold, received string) stlapi.RecordFund {
		c := w.deliveryCmd(id, "", "fund.1", sold, "7.05", received, w.noon(-2))
		c.BankReference = id
		return c
	}
	cmd := convert("fx.1", "700.00", "4935.00")
	w.must2(w.bank.RecordFund(w.treasury, cmd))
	w.must2(w.bank.RecordFund(w.treasury, convert("fx.2", "200.00", "1410.00")))
	if l := w.line("usd.1", 2); len(l.Proposals) != 0 {
		t.Errorf("proposed for a part of its amount %+v", l.Proposals)
	}
	wantReason(t, "the bought side on the account sold from", w.match("usd.1", 1, 2, "fx.1"), kernel.CodeInvalidState, "/args/line", "Line 1 is matched")
	w.must(w.match("usd.1", 2, 1, "fx.1", "fx.2"))
	w.must(w.match("cny.1", 1, 1, "fx.2", "fx.1"))
	if u, c := w.line("usd.1", 2), w.line("cny.1", 1); u.Records[0] != (stlapi.BankLineRecordView{FundRecordID: "fx.1", Side: "sold", AmountMinor: "70000"}) ||
		c.Records[0] != (stlapi.BankLineRecordView{FundRecordID: "fx.1", Side: "account", AmountMinor: "493500"}) {
		t.Fatalf("the sold side %+v, the bought side %+v", u.Records, c.Records)
	}
	f, err := w.bank.GetFundRecord(w.treasury, "fx.1")
	if want := []stlapi.FundStatementLineView{{StatementID: "cny.1", Line: 1, FileID: "file.cny.1", Side: "account"}, {StatementID: "usd.1", Line: 2, FileID: "file.usd.1", Side: "sold"}}; err != nil || !slices.Equal(f.StatementLines, want) {
		t.Fatalf("its lines %+v %v", f.StatementLines, err)
	}
	w.reverseFund("fx.1")
	for id, no := range map[string]int{"usd.1": 2, "cny.1": 1} {
		if l := w.line(id, no); l.State != stlapi.BankLineOpen || l.RowVersion != 3 {
			t.Errorf("%s after the reversal %+v", id, l.BankLineSummary)
		}
	}
	if f, err = w.bank.GetFundRecord(w.treasury, "fx.2"); err != nil || len(f.StatementLines) != 0 || f.Status == stlapi.FundReversed {
		t.Errorf("the other conversion %+v %v", f.StatementLines, err)
	}
	// One conversion for the whole of both lines, made from the line on the account it pays into: the other line finds it.
	w.reverseFund("fx.2")
	whole := w.fromLine("fx.3", "cny.1", 1)
	whole.FundKind, whole.CounterpartyID, whole.SourceFundRecordID, whole.FX = stlapi.FundFXConversion, "", "fund.1", &stlapi.FXSale{SoldAmount: "900.00", BankRate: "7.05"}
	whole.Currency, whole.BankAccount = stlRef(w.cny), stlRef(w.bankCNY)
	w.must2(w.bank.RecordFund(w.treasury, whole))
	if l := w.line("usd.1", 2); len(l.Proposals) != 1 || l.Proposals[0].FundRecordID != "fx.3" || l.Proposals[0].Side != "sold" || l.Proposals[0].Basis != "bank_reference" {
		t.Fatalf("proposed for the sold side %+v", l.Proposals)
	}
	w.must(w.match("usd.1", 2, 3, "fx.3"))
	if v := w.statement("usd.1"); v.State != stlapi.BankStatementDone {
		t.Errorf("the account sold from %+v", v.BankStatementSummary)
	}
}

// What of an account agrees in a period, each side by its value date: the days are the company's, so a record of midnight in
// Shanghai is of the day that begins. Reversed records and discarded statements count for nothing, and a caller who does not
// see the whole company is told of none.
func TestTheReconciliationOfAnAccountShowsBothSides(t *testing.T) {
	w := newBankWorld(t)
	w.imported("bs.1", bankFile{number: "1", from: -20, until: -1, opening: 0, txs: []bankTx{{-21, 100, "OLD", "", "x"}, {-20, 500000, "FT1", "Northwind Trading LLC", "x"},
		{-15, -1500, "", "", "手续费"}, {-10, 67000, "FT5", "Northwind Trading LLC", "x"}, {-1, -120050, "FT3", "合成纺织厂", "x"}}})
	w.imported("bs.wrong", bankFile{number: "9", from: -9, until: -9, opening: 0, txs: []bankTx{{-9, 7700, "WRONG", "", "x"}}})
	w.must(w.discard("bs.wrong"))
	w.recorded("fund.1", stlapi.FundReceipt, "USD", "5000.00", -20, "FT1")
	w.recorded("fund.unseen", stlapi.FundReceipt, "USD", "88.00", -5, "unseen")
	w.recorded("fund.reversed", stlapi.FundReceipt, "USD", "99.00", -5, "reversed")
	w.reverseFund("fund.reversed")
	edge := w.receiptCmd("fund.edge", "1.00")
	edge.ValueDate = kernel.FormatTimestamp(w.noon(0).Add(-12 * time.Hour)) // today begins: not in the period
	w.must2(w.bank.RecordFund(w.treasury, edge))
	first := w.receiptCmd("fund.first", "2.00")
	first.ValueDate = kernel.FormatTimestamp(w.noon(-20).Add(-12 * time.Hour)) // the first day begins: in it
	w.must2(w.bank.RecordFund(w.treasury, first))
	w.must(w.match("bs.1", 2, 1, "fund.1"))
	w.must(w.setAside("bs.1", 3, 1, stlapi.BankCategoryCharge))
	sold := w.deliveryCmd("fx.1", "", "fund.1", "100.00", "7.05", "705.00", w.noon(-4))
	w.must2(w.bank.RecordFund(w.treasury, sold))

	q := stlapi.BankReconciliationQuery{BankAccountID: "bank.usd", From: w.day(-20), Until: w.day(-1)}
	v, err := w.bank.GetBankReconciliation(w.treasury, q)
	w.must(err)
	want := []stlapi.BankTotalView{
		{Direction: "in", Currency: "USD", MinorUnits: 2, LineCount: 2, LinesMinor: "567000", MatchedMinor: "500000", SetAsideMinor: "0", OpenLineCount: 1, OpenLinesMinor: "67000",
			RecordCount: 3, RecordsMinor: "509000", OpenRecordCount: 2, OpenRecordsMinor: "9000"},
		{Direction: "out", Currency: "USD", MinorUnits: 2, LineCount: 2, LinesMinor: "121550", MatchedMinor: "0", SetAsideMinor: "1500", OpenLineCount: 1, OpenLinesMinor: "120050",
			RecordCount: 1, RecordsMinor: "10000", OpenRecordCount: 1, OpenRecordsMinor: "10000"},
	}
	if !slices.Equal(v.Totals, want) {
		t.Errorf("totals %+v, want %+v", v.Totals, want)
	}
	var lines, records []string
	for _, l := range v.OpenLines {
		lines = append(lines, l.LineID)
	}
	for _, r := range v.OpenRecords {
		records = append(records, r.FundRecordID+" "+r.Side+" "+r.Direction+" "+r.ValueDate)
	}
	if !slices.Equal(lines, []string{"bs.1:0004", "bs.1:0005"}) || !slices.Equal(records, []string{"fund.first account in " + w.day(-20), "fund.unseen account in " + w.day(-5),
		"fx.1 sold out " + w.day(-4)}) || v.LinesCut || v.RecordsCut || v.TimeZone != "Asia/Shanghai" || v.From != q.From || v.Until != q.Until {
		t.Errorf("open lines %v, open records %v: %+v", lines, records, v)
	}
	if v, err = w.bank.GetBankReconciliation(w.treasury, stlapi.BankReconciliationQuery{BankAccountID: "bank.cny", From: w.day(-20), Until: w.day(-1)}); err != nil ||
		len(v.OpenLines) != 0 || len(v.OpenRecords) != 1 || v.OpenRecords[0].Side != "account" || len(v.Totals) != 1 || v.Totals[0].OpenRecordsMinor != "70500" {
		t.Errorf("the account the conversion paid into %+v %v", v, err)
	}
	own := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "clerk.own"), DataScope: "own", Permissions: []string{stlapi.PermissionRead, "pol.read"}})
	_, err = w.bank.GetBankReconciliation(own, q)
	wantRefused(t, "who sees only what is theirs", err, kernel.CodeNotFound, "/bank_account_id")
}
