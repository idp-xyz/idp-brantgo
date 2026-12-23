package bankstatement

import (
	"strconv"
	"strings"
	"testing"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var split = Layout{ID: "layout.1", Revision: 1, SkipRows: 2, SkipLastRows: 1, DateFormat: "YYYYMMDD", Thousands: ",", Decimal: ".", Sign: SignByColumn,
	Columns: Columns{BookingDate: "交易日期", Debit: "借方发生额", Credit: "贷方发生额", Balance: "余额", Reference: "流水号", CounterpartyName: "对方户名",
		CounterpartyAccount: "对方账号", Text: "摘要", Account: "账号", Currency: "币种"}}

const splitTable = "合成银行账户明细\r\n\r\n账号,币种,交易日期,借方发生额,贷方发生额,余额,对方户名,对方账号,流水号,摘要\r\n" +
	"\"6220 0000 1111 2222\",CNY,20261103 10:22:31,,\"12,000.00\",\"112,000.00\",合成贸易公司,6230 0000 9999 8888\t,T0001,货款\r\n" +
	"6220000011112222,cny,20261105,\"1,200.50\",0.00,\"110,799.50\",合成物流公司,,T0002,运费\r\n" +
	"6220000011112222,CNY,20261130,-15.00,,\"110,814.50\",,,,\"冲正\n手续费\"\r\n\r\n合计,,,\"1,185.50\",\"12,000.00\",,,,,\r\n"

func TestTableStatesWhatTheBankWrote(t *testing.T) {
	rows, err := SplitRows(splitTable, split)
	if err != nil {
		t.Fatal(refusal(err))
	}
	s, err := ReadTable(rows, split, cny, false)
	if err != nil {
		t.Fatal(refusal(err))
	}
	if s.Account != "6220 0000 1111 2222" || s.Currency != "CNY" || s.Number != "" || !s.From.Equal(on("2026-11-03")) || !s.Until.Equal(on("2026-11-30")) ||
		s.Opening != nil || len(s.Entries) != 3 {
		t.Fatalf("%+v", s)
	}
	for i, want := range []struct {
		Entry
		amount, balance string
	}{
		{Entry{Booked: on("2026-11-03"), Value: on("2026-11-03"), Direction: fr.In, BankReference: "T0001", CounterpartyName: "合成贸易公司",
			CounterpartyAccount: "6230 0000 9999 8888", Text: "货款"}, "12000", "112000"},
		{Entry{Booked: on("2026-11-05"), Value: on("2026-11-05"), Direction: fr.Out, BankReference: "T0002", CounterpartyName: "合成物流公司", Text: "运费"},
			"1200.5", "110799.5"},
		{Entry{Booked: on("2026-11-30"), Value: on("2026-11-30"), Direction: fr.In, Text: "冲正\n手续费"}, "15", "110814.5"},
	} {
		got := s.Entries[i]
		if got.Amount.String() != want.amount || got.Balance.String() != want.balance {
			t.Errorf("line %d: %s %s", i+1, got.Amount, got.Balance)
		}
		got.Amount, got.Balance = kernel.Decimal{}, nil
		if got != want.Entry {
			t.Errorf("line %d:\n %+v, want\n %+v", i+1, got, want.Entry)
		}
	}
	// The same rows with another separator, and with the byte order mark a spreadsheet writes.
	for _, c := range []string{"\t", ";", "|"} {
		plain := "\ufeffa\nb\n账号X交易日期X借方发生额X贷方发生额X余额X对方户名X对方账号X流水号X摘要X币种\n1111X20261103XX12,000.00X12,000.00XnXpXrXtXCNY\nsum\n"
		rows, err := SplitRows(strings.ReplaceAll(plain, "X", c), split)
		if err == nil {
			_, err = ReadTable(rows, split, cny, false)
		}
		if err != nil {
			t.Errorf("separated by %q: %s", c, refusal(err))
		}
	}
}

func TestTableRefusals(t *testing.T) {
	one := Layout{SkipRows: 1, DateFormat: "DD.MM.YYYY", Thousands: ".", Decimal: ",", Sign: SignCreditPositive,
		Columns: Columns{BookingDate: "Datum", ValueDate: "Valuta", Amount: "Betrag", Text: "Text", Account: "Konto", Currency: "Währung"}}
	table := func(rows ...string) string {
		return "Umsätze\nDatum;Valuta;Betrag;Text;Konto;Währung\n" + strings.Join(rows, "\n")
	}
	const row = "03.11.2026;04.11.2026;1.234,50;x;12345678;EUR"
	two := func(debit, credit string) string {
		return "Umsätze\nDatum;Soll;Haben\n03.11.2026;" + debit + ";" + credit
	}
	columns := one
	columns.Columns, columns.Sign = Columns{BookingDate: "Datum", Debit: "Soll", Credit: "Haben"}, SignByColumn
	balance := one
	balance.Columns = Columns{BookingDate: "Datum", Amount: "Betrag", Balance: "Saldo"}
	for name, c := range map[string]struct {
		l          Layout
		file, want string
	}{
		"it can be read":                         {one, table(row), "OK"},
		"no rows":                                {one, "Umsätze", "/args/layout Row 2 of the file does not hold the headings: the layout skips the rows above them"},
		"other headings":                         {one, "a\nb;c\nd;e", "/args/layout Row 2 of the file does not hold the headings: the layout skips the rows above them"},
		"a title and amounts in quotation marks": {one, "Umsätze\r\n\r\nJanuar\r\n1;\"1,000.00\"", "/args/layout Row 3 of the file does not hold the headings: the layout skips the rows above them"},
		"a column missing":                       {one, strings.Replace(table(row), "Valuta", "Wert", 1), "/args/layout Row 2 of the file has no column Valuta"},
		"no line":                                {one, table(), "/args/file_id The table holds no line"},
		"an open quotation":                      {one, table(`03.11.2026;04.11.2026;1,0;"x;12345678;EUR`), "/args/file_id Row 3 of the file: a quotation mark stands where the table cannot have one"},
		"a separator in a text":                  {one, table("03.11.2026;04.11.2026;1,0;x;y;12345678;EUR"), "/args/file_id Row 3 of the file: it has more cells than there are headings: a separator stands inside a text or an amount"},
		"no booking date":                        {one, table(row, "Summe;;1.234,50;;;"), "/args/file_id Row 4 of the file: the booking date is not of the form DD.MM.YYYY; the layout's skip_last_rows leaves out rows below the last line"},
		"another form of date":                   {one, table(strings.Replace(row, "03.11.2026", "2026-11-03", 1)), "/args/file_id Row 3 of the file: the booking date is not of the form DD.MM.YYYY; the layout's skip_last_rows leaves out rows below the last line"},
		"a day that is none":                     {one, table(strings.Replace(row, "04.11.2026", "31.11.2026", 1)), "/args/file_id Row 3 of the file: the value date is not of the form DD.MM.YYYY"},
		"another decimal mark":                   {one, table(strings.Replace(row, "1.234,50", "1234.50", 1)), "/args/file_id Row 3 of the file: the amount is no amount as the layout writes one"},
		"groups that are none":                   {one, table(strings.Replace(row, "1.234,50", "12.34,50", 1)), "/args/file_id Row 3 of the file: the amount is no amount as the layout writes one"},
		"a currency in the amount":               {one, table(strings.Replace(row, "1.234,50", "EUR 1,50", 1)), "/args/file_id Row 3 of the file: the amount is no amount as the layout writes one"},
		"no account":                             {one, table("03.11.2026;04.11.2026;1,0;x;;EUR"), "/args/file_id Row 3 of the file: it states no account"},
		"two accounts":                           {one, table(row, strings.Replace(row, "12345678", "87654321", 1)), "/args/file_id Row 4 of the file: it is of account ****4321, the rows before of ****5678"},
		"two currencies":                         {one, table(row, strings.Replace(row, "EUR", "USD", 1)), "/args/file_id Row 4 of the file: it is in another currency than the rows before"},
		"debit and credit":                       {columns, two("1,00", "2,00"), "/args/file_id Row 3 of the file: it states an amount in the debit and in the credit column"},
		"neither":                                {columns, two("", ""), "/args/file_id Row 3 of the file: it states no amount"},
		"a zero beside it":                       {columns, two("0,00", "2,00"), "OK"},
		"no balance":                             {balance, "Umsätze\nDatum;Betrag;Saldo\n03.11.2026;1,00;", "/args/file_id Row 3 of the file: the balance is no amount as the layout writes one"},
	} {
		rows, err := SplitRows(c.file, c.l)
		if err == nil {
			_, err = ReadTable(rows, c.l, kernel.MustCurrency("EUR", 2), false)
		}
		if got := strings.TrimPrefix(refusal(err), "BANK_STATEMENT_UNREADABLE "); got != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}
	twice := strings.Replace(table(row), "Text;", "Text;Text;", 1)
	rows, err := SplitRows(twice, one)
	if err == nil {
		_, err = ReadTable(rows, one, kernel.MustCurrency("EUR", 2), false)
	}
	if want := "BANK_STATEMENT_UNREADABLE /args/layout The table has two columns with the heading Text"; refusal(err) != want {
		t.Errorf("a heading twice: %s", refusal(err))
	}
	long := make([]string, MaxLines+1)
	for i := range long {
		long[i] = row
	}
	if _, err = SplitRows(table(long[1:]...), one); err != nil {
		t.Error(refusal(err))
	}
	if _, err = SplitRows(table(long...), one); !strings.Contains(refusal(err), "at most "+strconv.Itoa(MaxLines)+" lines") {
		t.Errorf("too long: %s", refusal(err))
	}
}

func TestAmountsAndDatesOfALayout(t *testing.T) {
	marks := func(thousands, decimal string) reader {
		return reader{Layout: Layout{Thousands: thousands, Decimal: decimal}, currency: usd}
	}
	book := func(thousands, decimal string, c kernel.Currency) reader {
		return reader{Layout: Layout{Thousands: thousands, Decimal: decimal}, currency: c, workbook: true}
	}
	for _, c := range []struct {
		l       reader
		s, want string
	}{
		{marks(",", "."), "1,234,567.89", "1234567.89"}, {marks(",", "."), "1234567.89", "1234567.89"}, {marks(",", "."), "-1,234", "-1234"},
		{marks(",", "."), "+5.5", "5.5"}, {marks(",", "."), "0001.50", "1.5"}, {marks(",", "."), "1,23,456.00", ""}, {marks(",", "."), "1,234.", ""},
		{marks(",", "."), ".50", ""}, {marks(",", "."), "(1.00)", ""}, {marks(",", "."), "1.00-", ""}, {marks(",", "."), "1e3", ""},
		{marks(",", "."), "", ""}, {marks("", "."), "1,234.00", ""}, {marks(".", ","), "1.234,5", "1234.5"}, {marks(".", ","), "1234.5", ""},
		{marks(" ", ","), "1\u00a0234\u202f567,00", "1234567"}, {marks("'", "."), "1’234.50", "1234.5"}, {marks(",", "."), ",123.00", ""},
		// The number cells of a workbook come with a point.
		{book(".", ",", usd), "1234.5", "1234.5"}, {book(".", ",", usd), "-1234.5", "-1234.5"}, {book(".", ",", usd), "1.234,50", "1234.5"},
		{book(".", ",", usd), "1.234", "1234"}, {book(".", ",", kwd), "1.234", ""}, {book(".", ",", kwd), "1.2345", ""}, {book(",", ".", kwd), "1.234", "1.234"},
	} {
		got := ""
		if d, ok := c.l.amount(c.s); ok {
			got = d.String()
		}
		if got != c.want {
			t.Errorf("%q with %q and %q (workbook %v): %q, want %q", c.s, c.l.Thousands, c.l.Decimal, c.l.workbook, got, c.want)
		}
	}
	for _, c := range []struct {
		format string
		cell   Cell
		want   string
	}{
		{"YYYY-MM-DD", Cell{Text: "2026-11-03"}, "2026-11-03"}, {"YYYY-MM-DD", Cell{Text: "2026-11-3 08:05"}, "2026-11-03"},
		{"YYYY/MM/DD", Cell{Text: "2026/1/3"}, "2026-01-03"}, {"YYYYMMDD", Cell{Text: "20261103"}, "2026-11-03"},
		{"YYYYMMDD", Cell{Text: "20261103102231"}, "2026-11-03"}, {"YYYYMMDD", Cell{Text: "2026113"}, ""}, {"YYYYMMDD", Cell{Text: "202611031"}, ""},
		{"YYYY年MM月DD日", Cell{Text: "2026年11月3日"}, "2026-11-03"}, {"DD/MM/YYYY", Cell{Text: "03/11/2026"}, "2026-11-03"},
		{"MM/DD/YYYY", Cell{Text: "11/03/2026"}, "2026-11-03"}, {"DD/MM/YYYY", Cell{Text: "11/13/2026"}, ""}, {"DD-MM-YYYY", Cell{Text: "03-11-26"}, ""},
		{"DD.MM.YYYY", Cell{Text: "03.11.2026 noon"}, ""}, {"DD.MM.YYYY", Cell{Text: "2026-11-03T08:30:00", Date: true}, "2026-11-03"},
		{"DD.MM.YYYY", Cell{Text: "08:30:00", Date: true}, ""}, {"DD.MM.YYYY", Cell{}, ""},
	} {
		got := ""
		if d, ok := (Layout{DateFormat: c.format}).date(c.cell); ok {
			got = d.Format("2006-01-02")
		}
		if got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.format, c.cell, got, c.want)
		}
	}
}

func FuzzReadTable(f *testing.F) {
	f.Add(splitTable)
	f.Add("a\nb\n交易日期\t借方发生额\n20261103\t1.00")
	f.Fuzz(func(t *testing.T, content string) {
		rows, err := SplitRows(content, split)
		if err != nil {
			checkRead(t, nil, err)
			return
		}
		s, err := ReadTable(rows, split, cny, false)
		checkRead(t, []Stated{s}, err)
	})
}
