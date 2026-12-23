package bankstatement

import (
	"encoding/csv"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What the sign of an amount means (POL bank_statement_layout).
const (
	SignCreditPositive = "credit_positive"
	SignDebitPositive  = "debit_positive"
	SignByColumn       = "by_column"
)

// MaxColumns bounds the columns of a table.
const MaxColumns = 100

// Columns are the headings of a table's columns, "" for one it does not have.
type Columns struct {
	BookingDate, ValueDate, Amount, Debit, Credit, Balance, Reference, CounterpartyName, CounterpartyAccount, Text, Account, Currency string
}

func (c Columns) named() []string {
	var out []string
	for _, h := range []string{c.BookingDate, c.ValueDate, c.Amount, c.Debit, c.Credit, c.Balance, c.Reference, c.CounterpartyName,
		c.CounterpartyAccount, c.Text, c.Account, c.Currency} {
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

// Layout is how a table is read: a revision of POL's bank_statement_layout, its marks as the characters they stand for
// (Thousands "" for none). A space or an apostrophe between thousands is taken in each form a bank writes it.
type Layout struct {
	ID           string
	Revision     int64
	SkipRows     int
	SkipLastRows int
	Columns      Columns
	DateFormat   string // of YYYY, MM and DD, such as DD.MM.YYYY
	Thousands    string
	Decimal      string
	Sign         string
}

// Cell is a cell of a table. Date says that the workbook itself states a date, as YYYY-MM-DD with or without a time.
type Cell struct {
	Text string
	Date bool
}

// Row is a row of a table with Number in the file, counted from 1.
type Row struct {
	Number int
	Cells  []Cell
}

func clean(s string) string { return strings.Trim(s, " \t\r\n\u00a0\u3000\ufeff") }

func (r Row) cell(i int) Cell {
	if i < 0 || i >= len(r.Cells) {
		return Cell{}
	}
	return Cell{Text: clean(r.Cells[i].Text), Date: r.Cells[i].Date}
}

func (r Row) empty() bool {
	for i := range r.Cells {
		if r.cell(i).Text != "" {
			return false
		}
	}
	return true
}

// Separators of the fields of a text table.
var separators = []rune{'\t', ',', ';', '|'}

// SplitRows reads the rows of a CSV or TSV text below the ones the layout skips. The separator is the one that makes the
// row of headings hold every heading the layout names.
func SplitRows(content string, l Layout) ([]Row, error) {
	content = strings.TrimPrefix(content, "\ufeff")
	for i := 0; i < l.SkipRows; i++ {
		_, rest, more := strings.Cut(content, "\n")
		if !more {
			return nil, noHeadings(l.SkipRows + 1)
		}
		content = rest
	}
	table := strings.TrimLeft(content, "\r\n")
	head, _, _ := strings.Cut(table, "\n")
	separator, most := separators[0], 0
	for _, c := range separators {
		r := csv.NewReader(strings.NewReader(head))
		r.Comma = c
		record, err := r.Read()
		if err != nil {
			continue
		}
		found := 0
		for _, h := range l.Columns.named() {
			for _, cell := range record {
				if clean(cell) == h {
					found++
					break
				}
			}
		}
		if found > most {
			separator, most = c, found
		}
	}
	if most == 0 {
		return nil, noHeadings(l.SkipRows + 1 + strings.Count(content[:len(content)-len(table)], "\n"))
	}
	r := csv.NewReader(strings.NewReader(content))
	r.Comma, r.FieldsPerRecord = separator, -1
	var rows []Row
	for {
		record, err := r.Read()
		var wrong *csv.ParseError
		switch {
		case errors.Is(err, io.EOF):
			return rows, nil
		case errors.As(err, &wrong):
			return nil, atRow(l.SkipRows+wrong.Line, "a quotation mark stands where the table cannot have one")
		case err != nil:
			return nil, unreadable("The table cannot be read")
		case len(record) > MaxColumns || len(rows) > MaxLines+l.SkipLastRows:
			return nil, tableTooLarge()
		}
		n, _ := r.FieldPos(0)
		row := Row{Number: l.SkipRows + n, Cells: make([]Cell, len(record))}
		for i, c := range record {
			row.Cells[i].Text = c
		}
		if !row.empty() {
			rows = append(rows, row)
		}
	}
}

func tableTooLarge() error {
	return unreadable("A table holds at most " + strconv.Itoa(MaxLines) + " lines and " + strconv.Itoa(MaxColumns) + " columns: import a shorter period")
}

func noHeadings(row int) error {
	return Reject(CodeUnreadable, pathLayout, "Row "+strconv.Itoa(row)+" of the file does not hold the headings: the layout skips the rows above them")
}

// columns are the places of the layout's columns in a table, -1 for one the layout does not name.
type columns struct {
	booked, value, amount, debit, credit, balance, reference, name, party, text, account, currency int
	count                                                                                          int
}

func (l Layout) find(head Row) (columns, error) {
	at := map[string]int{"": -1}
	twice := map[string]bool{}
	for i := range head.Cells {
		h := head.cell(i).Text
		if _, taken := at[h]; taken {
			twice[h] = true
			continue
		}
		at[h] = i
	}
	var missing []string
	for _, h := range l.Columns.named() {
		if _, ok := at[h]; !ok {
			missing = append(missing, h)
		} else if twice[h] {
			return columns{}, Reject(CodeUnreadable, pathLayout, "The table has two columns with the heading "+h)
		}
	}
	c := l.Columns
	if len(missing) == len(c.named()) {
		return columns{}, noHeadings(head.Number)
	}
	if len(missing) > 0 {
		return columns{}, Reject(CodeUnreadable, pathLayout, "Row "+strconv.Itoa(head.Number)+" of the file has no column "+list(missing))
	}
	return columns{booked: at[c.BookingDate], value: at[c.ValueDate], amount: at[c.Amount], debit: at[c.Debit], credit: at[c.Credit],
		balance: at[c.Balance], reference: at[c.Reference], name: at[c.CounterpartyName], party: at[c.CounterpartyAccount], text: at[c.Text],
		account: at[c.Account], currency: at[c.Currency], count: len(head.Cells)}, nil
}

// reader reads the rows of a table. In a workbook a number stands as a number, whatever the layout's marks are.
type reader struct {
	Layout
	currency kernel.Currency
	workbook bool
}

// ReadTable reads the statement a table holds: rows are those of a text from the headings on (SplitRows), or those of a
// workbook's first sheet. A row that is not empty is a line; the layout's last rows are none. The statement has no number.
// Its period is that of the booking dates, its balances are those the column of balances states.
func ReadTable(rows []Row, layout Layout, currency kernel.Currency, workbook bool) (Stated, error) {
	l := reader{layout, currency, workbook}
	var held []Row
	for _, r := range rows {
		if r.Number > l.SkipRows && !r.empty() {
			held = append(held, r)
		}
	}
	if len(held) == 0 {
		return Stated{}, noHeadings(l.SkipRows + 1)
	}
	at, err := l.find(held[0])
	if err != nil {
		return Stated{}, err
	}
	if held = held[1:]; len(held) <= l.SkipLastRows {
		return Stated{}, unreadable("The table holds no line")
	}
	held = held[:len(held)-l.SkipLastRows]
	if len(held) > MaxLines || at.count > MaxColumns {
		return Stated{}, tableTooLarge()
	}
	var s Stated
	for _, r := range held {
		for i := at.count; i < len(r.Cells); i++ {
			if r.cell(i).Text != "" {
				return Stated{}, atRow(r.Number, "it has more cells than there are headings: a separator stands inside a text or an amount")
			}
		}
		e, err := l.entry(r, at)
		if err != nil {
			return Stated{}, err
		}
		account, code := r.cell(at.account).Text, r.cell(at.currency).Text
		switch {
		case at.account >= 0 && account == "":
			return Stated{}, atRow(r.Number, "it states no account")
		case at.currency >= 0 && code == "":
			return Stated{}, atRow(r.Number, "it states no currency")
		case len(s.Entries) == 0:
			s.Account, s.Currency, s.From, s.Until = account, strings.ToUpper(code), e.Booked, e.Booked
		case alphanumerics(account) != alphanumerics(s.Account):
			return Stated{}, atRow(r.Number, "it is of account "+Masked(account)+", the rows before of "+Masked(s.Account))
		case strings.ToUpper(code) != s.Currency:
			return Stated{}, atRow(r.Number, "it is in another currency than the rows before")
		}
		if e.Booked.Before(s.From) {
			s.From = e.Booked
		}
		if e.Booked.After(s.Until) {
			s.Until = e.Booked
		}
		s.Entries = append(s.Entries, e)
	}
	return s, nil
}

func (l reader) entry(r Row, at columns) (Entry, error) {
	refuse := func(reason string) (Entry, error) { return Entry{}, atRow(r.Number, reason) }
	var e Entry
	var ok bool
	if e.Booked, ok = l.date(r.cell(at.booked)); !ok {
		return refuse("the booking date is not of the form " + l.DateFormat + "; the layout's skip_last_rows leaves out rows below the last line")
	}
	if e.Value = e.Booked; at.value >= 0 {
		if e.Value, ok = l.date(r.cell(at.value)); !ok {
			return refuse("the value date is not of the form " + l.DateFormat)
		}
	}
	d, direction, reason := l.movement(r, at)
	if reason != "" {
		return refuse(reason)
	}
	e.Amount, e.Direction = d, direction
	if at.balance >= 0 {
		b, ok := l.amount(r.cell(at.balance).Text)
		if !ok {
			return refuse("the balance is no amount as the layout writes one")
		}
		e.Balance = &b
	}
	e.BankReference = strings.Join(strings.Fields(r.cell(at.reference).Text), " ")
	if utf8.RuneCountInString(e.BankReference) > MaxReference {
		return refuse("the bank's reference is longer than " + strconv.Itoa(MaxReference) + " characters")
	}
	e.CounterpartyName, e.CounterpartyAccount, e.Text = r.cell(at.name).Text, r.cell(at.party).Text, r.cell(at.text).Text
	return e, nil
}

// movement reads the amount of a row and which way it went, from one column or from a debit and a credit column, one of
// which is empty or zero.
func (l reader) movement(r Row, at columns) (kernel.Decimal, string, string) {
	const wrong = "the amount is no amount as the layout writes one"
	var d kernel.Decimal
	plus := fr.In
	if at.amount >= 0 {
		var ok bool
		if d, ok = l.amount(r.cell(at.amount).Text); !ok {
			return d, "", wrong
		}
		if l.Sign == SignDebitPositive {
			plus = fr.Out
		}
	} else {
		stated := false
		for _, c := range []struct {
			cell      Cell
			direction string
		}{{r.cell(at.debit), fr.Out}, {r.cell(at.credit), fr.In}} {
			if c.cell.Text == "" {
				continue
			}
			v, ok := l.amount(c.cell.Text)
			switch {
			case !ok:
				return d, "", wrong
			case !v.IsZero() && !d.IsZero():
				return d, "", "it states an amount in the debit and in the credit column"
			case !v.IsZero():
				if d = v; l.Sign == SignByColumn {
					plus = c.direction
				}
			}
			stated = true
		}
		if !stated {
			return d, "", "it states no amount"
		}
	}
	if d.Sign() < 0 {
		return d.Neg(), opposite(plus), ""
	}
	return d, plus, ""
}

var (
	plainAmount = regexp.MustCompile(`^-?(\d{1,15})(?:\.(\d{1,8}))?$`)
	spaces      = strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\u2009", " ", "’", "'")
)

// amount reads an amount with an optional sign in front: thousands in groups of three or not at all, digits after the
// decimal mark or neither. The number cells of a workbook come with a point as their decimal mark. With another mark in the
// layout a cell can say one amount as a number and another as a text (1.234 with three decimals, or a thousand); a cell
// that says two amounts of the currency is refused.
func (l reader) amount(s string) (kernel.Decimal, bool) {
	written, ok := l.written(s)
	if m := plainAmount.FindStringSubmatch(s); m != nil && l.workbook && l.Decimal != "." {
		d, _ := decimal(m[1], m[2])
		if _, fits := exact(l.currency, d); fits {
			if s[0] == '-' {
				d = d.Neg()
			}
			return d, !ok || d.Equal(written)
		}
	}
	return written, ok
}

func (l Layout) written(s string) (kernel.Decimal, bool) {
	s = spaces.Replace(s)
	sign := ""
	if s != "" && (s[0] == '-' || s[0] == '+') {
		sign, s = s[:1], strings.TrimLeft(s[1:], " ")
	}
	whole, fraction, marked := strings.Cut(s, l.Decimal)
	if marked && (fraction == "" || !digits(fraction)) {
		return kernel.Decimal{}, false
	}
	if l.Thousands != "" && strings.Contains(whole, l.Thousands) {
		groups := strings.Split(whole, l.Thousands)
		for i, g := range groups {
			if !digits(g) || len(g) > 3 || i > 0 && len(g) != 3 || g == "" {
				return kernel.Decimal{}, false
			}
		}
		whole = strings.Join(groups, "")
	}
	if whole == "" || !digits(whole) {
		return kernel.Decimal{}, false
	}
	d, ok := decimal(whole, fraction)
	if sign == "-" {
		d = d.Neg()
	}
	return d, ok
}

func digits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

var clock = regexp.MustCompile(`^[ T]?\d{2}:?\d{2}(:?\d{2}(\.\d{1,6})?)?$`)

// date reads a date in the layout's form, or one the workbook states itself. With marks between them a day and a month may
// have one digit. A time of day behind the date is not kept.
func (l Layout) date(c Cell) (time.Time, bool) {
	format := l.DateFormat
	if c.Date {
		format = "YYYY-MM-DD"
	}
	s := c.Text
	parts := map[string]string{}
	marked := strings.IndexFunc(format, func(r rune) bool { return !strings.ContainsRune("YMD", r) }) >= 0
	for format != "" {
		token := ""
		for _, t := range []string{"YYYY", "MM", "DD"} {
			if strings.HasPrefix(format, t) {
				token = t
			}
		}
		if token == "" {
			_, n := utf8.DecodeRuneInString(format)
			if !strings.HasPrefix(s, format[:n]) {
				return time.Time{}, false
			}
			format, s = format[n:], s[n:]
			continue
		}
		n := 0
		for n < len(token) && n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		if n < len(token) && (n == 0 || token == "YYYY" || !marked) {
			return time.Time{}, false
		}
		parts[token] = strings.Repeat("0", len(token)-n) + s[:n]
		format, s = format[len(token):], s[n:]
	}
	if s != "" && !clock.MatchString(s) {
		return time.Time{}, false
	}
	return day(parts["YYYY"], parts["MM"], parts["DD"])
}
