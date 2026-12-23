package config

import "testing"

// A bank statement layout (WBS S8-03) names the amount once, each heading for one column, two marks that differ, and a sign
// that says of its columns which money came in.
func TestBankStatementLayoutContent(t *testing.T) {
	layout := func(edit func(*BankStatementLayout)) Content {
		l := &BankStatementLayout{Name: "n", Encoding: "utf-8", Columns: StatementColumns{BookingDate: "Date", Amount: "Amount", Text: "Text"},
			DateFormat: "YYYY-MM-DD", ThousandsMark: "comma", DecimalMark: "point", Sign: "credit_positive"}
		edit(l)
		return Content{Kind: KindBankStatementLayout, ValidFrom: g4aFrom, BankStatementLayout: l}
	}
	split := func(l *BankStatementLayout) {
		l.Columns.Amount, l.Columns.Debit, l.Columns.Credit, l.Sign = "", "Out", "In", "by_column"
	}
	for name, c := range map[string]struct {
		edit func(*BankStatementLayout)
		want string
	}{
		"one amount column":         {func(*BankStatementLayout) {}, "OK"},
		"a debit and a credit":      {split, "OK"},
		"debits with a minus":       {func(l *BankStatementLayout) { split(l); l.Sign = "credit_positive" }, "OK"},
		"no amount":                 {func(l *BankStatementLayout) { l.Columns.Amount = "" }, "INVALID_KNOWN_VALUE /args/data/columns"},
		"a debit without a credit":  {func(l *BankStatementLayout) { split(l); l.Columns.Credit = "" }, "INVALID_KNOWN_VALUE /args/data/columns"},
		"the amount twice":          {func(l *BankStatementLayout) { split(l); l.Columns.Amount = "Amount" }, "INVALID_KNOWN_VALUE /args/data/columns"},
		"an amount and a debit":     {func(l *BankStatementLayout) { l.Columns.Debit = "Out" }, "INVALID_KNOWN_VALUE /args/data/columns"},
		"one heading for two":       {func(l *BankStatementLayout) { l.Columns.ValueDate = "Date" }, "INVALID_KNOWN_VALUE /args/data/columns/value_date"},
		"one mark for two":          {func(l *BankStatementLayout) { l.DecimalMark = "comma" }, "INVALID_KNOWN_VALUE /args/data/thousands_mark"},
		"one column by column":      {func(l *BankStatementLayout) { l.Sign = "by_column" }, "INVALID_KNOWN_VALUE /args/data/sign"},
		"two columns, debit a plus": {func(l *BankStatementLayout) { split(l); l.Sign = "debit_positive" }, "INVALID_KNOWN_VALUE /args/data/sign"},
	} {
		if got := code(Validate("layout.1", layout(c.edit))); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
	raw, err := layout(split).DataJSON()
	if want := `{"name":"n","encoding":"utf-8","columns":{"booking_date":"Date","debit":"Out","credit":"In","text":"Text"},` +
		`"date_format":"YYYY-MM-DD","thousands_mark":"comma","decimal_mark":"point","sign":"by_column"}`; err != nil || string(raw) != want {
		t.Fatalf("stores %s %v", raw, err)
	}
	back := Content{Kind: KindBankStatementLayout}
	if err = back.DecodeData(raw); err != nil || *back.BankStatementLayout != *layout(split).BankStatementLayout {
		t.Fatalf("reads %+v %v", back.BankStatementLayout, err)
	}
}
