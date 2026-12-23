package api

import (
	"strings"
	"testing"
)

// The closed form of a bank statement layout (WBS S8-03): the booking date is named, a heading is 1–64 characters as a
// cell shows it, and the encoding, date format, marks and sign are of closed sets.
func TestBankStatementLayoutContract(t *testing.T) {
	for _, c := range []struct {
		edit func(*BankStatementLayout)
		want string
	}{
		{func(*BankStatementLayout) {}, "OK"},
		{func(l *BankStatementLayout) { l.SkipRows, l.SkipLastRows = 0, 0 }, "OK"},
		{func(l *BankStatementLayout) { l.Name = " " }, "SCHEMA_INVALID /args/data/name"},
		{func(l *BankStatementLayout) { l.Encoding = "latin1" }, "SCHEMA_INVALID /args/data/encoding"},
		{func(l *BankStatementLayout) { l.SkipRows = 101 }, "SCHEMA_INVALID /args/data/skip_rows"},
		{func(l *BankStatementLayout) { l.SkipLastRows = -1 }, "SCHEMA_INVALID /args/data/skip_last_rows"},
		{func(l *BankStatementLayout) { l.Columns.BookingDate = "" }, "SCHEMA_INVALID /args/data/columns/booking_date"},
		{func(l *BankStatementLayout) { l.Columns.Balance = " 余额" }, "SCHEMA_INVALID /args/data/columns/balance"},
		{func(l *BankStatementLayout) { l.Columns.Text = strings.Repeat("摘", 65) }, "SCHEMA_INVALID /args/data/columns/text"},
		{func(l *BankStatementLayout) { l.Columns.Account = "a\tb" }, "SCHEMA_INVALID /args/data/columns/account"},
		{func(l *BankStatementLayout) { l.DateFormat = "YY-MM-DD" }, "SCHEMA_INVALID /args/data/date_format"},
		{func(l *BankStatementLayout) { l.ThousandsMark = "" }, "SCHEMA_INVALID /args/data/thousands_mark"},
		{func(l *BankStatementLayout) { l.DecimalMark = MarkSpace }, "SCHEMA_INVALID /args/data/decimal_mark"},
		{func(l *BankStatementLayout) { l.Sign = "plus" }, "SCHEMA_INVALID /args/data/sign"},
	} {
		d := valid()[KindBankStatementLayout]
		c.edit(d.BankStatementLayout)
		if got := code(save(KindBankStatementLayout, d).Validate()); got != c.want {
			t.Errorf("%+v: %s, want %s", *d.BankStatementLayout, got, c.want)
		}
	}
}
