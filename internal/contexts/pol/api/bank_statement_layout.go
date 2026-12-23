package api

import (
	"slices"
	"strings"
	"unicode"
)

// Encodings of a table a bank exports. A workbook (XLSX) states its own.
const (
	EncodingUTF8    = "utf-8"
	EncodingGB18030 = "gb18030" // GBK and GB2312 included
)

// Marks inside an amount. MarkNone is for thousands only.
const (
	MarkNone       = "none"
	MarkComma      = "comma"
	MarkPoint      = "point"
	MarkSpace      = "space"
	MarkApostrophe = "apostrophe"
)

// What the sign of an amount means.
const (
	SignCreditPositive = "credit_positive" // a plus is money in, a minus is money out
	SignDebitPositive  = "debit_positive"  // a plus is money out, a minus is money in
	SignByColumn       = "by_column"       // the debit column is money out, the credit column money in; a minus turns it round
)

// Limits of a layout.
const (
	MaxLayoutSkipRows    = 100
	maxHeadingCharacters = 64
)

var (
	statementEncodings   = []string{EncodingUTF8, EncodingGB18030}
	statementDateFormats = []string{"YYYY-MM-DD", "YYYY/MM/DD", "YYYY.MM.DD", "YYYYMMDD", "YYYY年MM月DD日", "DD/MM/YYYY", "DD.MM.YYYY",
		"DD-MM-YYYY", "MM/DD/YYYY"}
	thousandsMarks = []string{MarkNone, MarkComma, MarkPoint, MarkSpace, MarkApostrophe}
	decimalMarks   = []string{MarkPoint, MarkComma}
	statementSigns = []string{SignCreditPositive, SignDebitPositive, SignByColumn}
)

// BankStatementLayout is the kind bank_statement_layout (对账单版式, WBS S8-03): how STL reads the table a bank exports of an
// account, a CSV or TSV file or the first sheet of an XLSX workbook (bank_statement.import with format table). MT940 and
// camt.053 need none.
//
// SkipRows rows stand above the headings, empty ones counted; SkipLastRows rows that hold something stand below the last
// line, such as a row of totals. Columns gives the heading of each column as the file writes it, spaces around it aside.
// BookingDate and the amount are needed: Amount, or Debit and Credit. Without ValueDate a line's value date is its booking
// date, without Balance the statement states no balances, so nothing proves that the file is complete. Account and Currency
// are for a table that repeats them on every row; STL compares them with the bank account's. A heading the layout names and
// the file lacks is refused when a statement is imported. What separates the fields is found from the headings.
//
// DateFormat, ThousandsMark and DecimalMark are how the bank writes a date and an amount; a time after a date is allowed and
// not kept. Sign says what a minus means: credit_positive or debit_positive for an amount column, by_column or
// credit_positive for a debit and a credit column.
//
// NOT VERIFIED against a bank's own file: none was at hand. A table that states money in and money out only in words
// (借/贷 in a column of its own) has no layout.
type BankStatementLayout struct {
	Name          string
	Encoding      string `enum:"utf-8,gb18030"`
	SkipRows      int    // 0–100
	SkipLastRows  int    // 0–100
	Columns       StatementColumns
	DateFormat    string `enum:"YYYY-MM-DD,YYYY/MM/DD,YYYY.MM.DD,YYYYMMDD,YYYY年MM月DD日,DD/MM/YYYY,DD.MM.YYYY,DD-MM-YYYY,MM/DD/YYYY"`
	ThousandsMark string `enum:"none,comma,point,space,apostrophe"`
	DecimalMark   string `enum:"point,comma"`
	Sign          string `enum:"credit_positive,debit_positive,by_column"`
}

// StatementColumns are the headings of a table's columns, 1–64 characters each.
type StatementColumns struct {
	BookingDate         string // required
	ValueDate           string
	Amount              string // or Debit and Credit
	Debit               string // money out
	Credit              string // money in
	Balance             string // the balance after the line
	Reference           string // the bank's reference of the line
	CounterpartyName    string
	CounterpartyAccount string
	Text                string
	Account             string
	Currency            string
}

func heading(s string) bool {
	return text(s, maxHeadingCharacters) && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (l *BankStatementLayout) validate() error {
	c := l.Columns
	if err := first(field{"name", name(l.Name)}, field{"encoding", slices.Contains(statementEncodings, l.Encoding)},
		field{"skip_rows", l.SkipRows >= 0 && l.SkipRows <= MaxLayoutSkipRows},
		field{"skip_last_rows", l.SkipLastRows >= 0 && l.SkipLastRows <= MaxLayoutSkipRows},
		field{"columns/booking_date", heading(c.BookingDate)}); err != nil {
		return err
	}
	for _, h := range []field{{"value_date", c.ValueDate == "" || heading(c.ValueDate)}, {"amount", c.Amount == "" || heading(c.Amount)},
		{"debit", c.Debit == "" || heading(c.Debit)}, {"credit", c.Credit == "" || heading(c.Credit)},
		{"balance", c.Balance == "" || heading(c.Balance)}, {"reference", c.Reference == "" || heading(c.Reference)},
		{"counterparty_name", c.CounterpartyName == "" || heading(c.CounterpartyName)},
		{"counterparty_account", c.CounterpartyAccount == "" || heading(c.CounterpartyAccount)},
		{"text", c.Text == "" || heading(c.Text)}, {"account", c.Account == "" || heading(c.Account)},
		{"currency", c.Currency == "" || heading(c.Currency)}} {
		if !h.ok {
			return schema("/args/data/columns/" + h.name)
		}
	}
	return first(field{"date_format", slices.Contains(statementDateFormats, l.DateFormat)},
		field{"thousands_mark", slices.Contains(thousandsMarks, l.ThousandsMark)},
		field{"decimal_mark", slices.Contains(decimalMarks, l.DecimalMark)}, field{"sign", slices.Contains(statementSigns, l.Sign)})
}
