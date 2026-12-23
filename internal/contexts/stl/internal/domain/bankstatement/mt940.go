package bankstatement

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	mtTag     = regexp.MustCompile(`^:(\d{2}[A-Z]?):`)
	mtBalance = regexp.MustCompile(`^([CD])(\d{2})(\d{2})(\d{2})([A-Z]{3})(\d{1,15}),(\d{0,8})$`)
	// value date, entry date, mark, third letter of the currency, amount, type and identification code, references
	mtLine = regexp.MustCompile(`^(\d{2})(\d{2})(\d{2})(\d{4})?(RC|RD|C|D)[A-Z]?(\d{1,15}),(\d{0,8})[A-Z][A-Z0-9]{3}(.*)$`)
)

type mtAmount struct {
	stated   bool
	final    bool // the first opening or the last closing of a statement (F), not one between its pages (M)
	day      time.Time
	currency string
	value    kernel.Decimal
}

// mtPage is one MT940 message: a statement, or a page of one.
type mtPage struct {
	row              int
	account          string
	number, sequence string
	opening, closing mtAmount
	entries          []Entry
}

// ReadMT940 reads the statements of an MT940 file: :25: account, :28C: number, :60F: and :62F: balances, and a line for
// each :61: with its :86: as text. Pages of one number (:60M:, :62M:) are put together; a page without its first or last
// one keeps its page number. What :86: holds is each bank's own and is not taken apart, so a line states no counterparty.
// The other fields, and what stands around the messages, are not read: the balances prove that no line was missed. An
// entry date without a year is of the year nearest to the value date; without one the line is booked on its value date.
func ReadMT940(content []byte) ([]Stated, error) {
	if !utf8.Valid(content) {
		return nil, unreadable("An MT940 file is read as UTF-8, this one is in another encoding")
	}
	var pages []*mtPage
	var p *mtPage
	tag := ""
	for i, row := range strings.Split(string(content), "\n") {
		row = strings.TrimRight(row, "\r")
		n := i + 1
		m := mtTag.FindStringSubmatch(row)
		switch {
		case m == nil && (row == "-" || strings.HasPrefix(row, "-}") || strings.HasPrefix(row, "{1:") || strings.HasPrefix(row, "{5:")):
			p, tag = nil, ""
			continue
		case m == nil && p == nil:
			continue // the envelope around a message
		case m == nil:
			p.more(tag, row)
			continue
		case m[1] == "20":
			if len(pages) == maxStatements {
				return nil, unreadable("The file holds more than " + strconv.Itoa(maxStatements) + " messages")
			}
			p = &mtPage{row: n}
			pages = append(pages, p)
		case p == nil:
			return nil, atRow(n, "a field stands outside a message, which begins with :20:")
		}
		if err := p.field(tag, m[1], strings.TrimPrefix(row, m[0]), n); err != nil {
			return nil, err
		}
		if m[1] != "86" { // :86: keeps saying what it is about: a line, or the statement
			tag = m[1]
		}
	}
	if len(pages) == 0 {
		return nil, unreadable("The file holds no MT940 message: none of its rows begins with :20:")
	}
	return mtStatements(pages)
}

// more takes a further row of the field tag. Only a line has rows this reader keeps.
func (p *mtPage) more(tag, row string) {
	if tag == "61" && len(p.entries) > 0 {
		if e := &p.entries[len(p.entries)-1]; len(e.Text) < 4*MaxText {
			e.Text += "\n" + row
		}
	}
}

func (p *mtPage) field(before, tag, value string, row int) error {
	switch tag {
	case "25", "25P":
		p.account = strings.TrimSpace(value)
	case "28", "28C":
		number, sequence, _ := strings.Cut(strings.TrimSpace(value), "/")
		if number == "" || len(number) > MaxNumber-6 || len(sequence) > 5 {
			return atRow(row, "the statement's number (:28C:) is not of the form number/page")
		}
		p.number, p.sequence = number, sequence
	case "60F", "60M", "62F", "62M":
		b := mtBalance.FindStringSubmatch(strings.TrimSpace(value))
		if b == nil {
			return atRow(row, "the balance (:"+tag+":) is not of the form C or D, YYMMDD, currency, amount with a comma")
		}
		at, ok := day("20"+b[2], b[3], b[4])
		d, valid := decimal(b[6], b[7])
		if !ok || !valid {
			return atRow(row, "the balance (:"+tag+":) states no date or no amount")
		}
		if b[1] == "D" {
			d = d.Neg()
		}
		a := mtAmount{stated: true, final: tag[2] == 'F', day: at, currency: b[5], value: d}
		if tag[:2] == "60" {
			p.opening = a
		} else {
			p.closing = a
		}
	case "61":
		e, err := mtEntry(value, row)
		if err != nil {
			return err
		}
		if len(p.entries) == MaxLines {
			return tooLong()
		}
		p.entries = append(p.entries, e)
	case "86":
		if before == "61" {
			p.more(before, value)
		}
	}
	return nil
}

func tooLong() error {
	return unreadable("A statement holds at most " + strconv.Itoa(MaxLines) + " lines: import a shorter period")
}

func mtEntry(value string, row int) (Entry, error) {
	m := mtLine.FindStringSubmatch(strings.TrimRight(value, " "))
	if m == nil {
		return Entry{}, atRow(row, "the line (:61:) is not of the form value date YYMMDD, C, D, RC or RD, amount with a comma, type, references")
	}
	at, ok := day("20"+m[1], m[2], m[3])
	d, valid := decimal(m[6], m[7])
	if !ok || !valid {
		return Entry{}, atRow(row, "the line (:61:) states no value date or no amount")
	}
	e := Entry{Value: at, Booked: at, Amount: d}
	if m[4] != "" {
		if e.Booked, ok = nearest(at, m[4]); !ok {
			return Entry{}, atRow(row, "the entry date of the line (:61:) is no day of the calendar")
		}
	}
	// RC takes back a credit, RD a debit.
	e.Direction = map[string]string{"C": fr.In, "RD": fr.In, "D": fr.Out, "RC": fr.Out}[m[5]]
	own, bank, _ := strings.Cut(m[8], "//")
	if e.BankReference = strings.TrimSpace(bank); utf8.RuneCountInString(e.BankReference) > MaxReference {
		return Entry{}, atRow(row, "the bank's reference is longer than "+strconv.Itoa(MaxReference)+" characters")
	}
	if own = strings.TrimSpace(own); own != "NONREF" {
		e.OwnerReference = line(own, MaxReference)
	}
	return e, nil
}

// nearest is the day MMDD of the year that brings it nearest to value.
func nearest(value time.Time, mmdd string) (time.Time, bool) {
	var best time.Time
	found := false
	for y := value.Year() - 1; y <= value.Year()+1; y++ {
		t, ok := day(strconv.Itoa(y), mmdd[:2], mmdd[2:])
		if ok && (!found || t.Sub(value).Abs() < best.Sub(value).Abs()) {
			best, found = t, true
		}
	}
	return best, found
}

// mtStatements puts the pages of each statement together.
func mtStatements(pages []*mtPage) ([]Stated, error) {
	var statements [][]*mtPage
	for _, p := range pages {
		switch {
		case p.account == "":
			return nil, atRow(p.row, "the message states no account (:25:)")
		case p.number == "":
			return nil, atRow(p.row, "the message states no number (:28C:)")
		case !p.opening.stated || !p.closing.stated:
			return nil, atRow(p.row, "the message is no statement: it states no opening (:60F:) or no closing balance (:62F:)")
		case p.opening.currency != p.closing.currency:
			return nil, atRow(p.row, "the opening and the closing balance are in two currencies")
		}
		if n := len(statements) - 1; n >= 0 {
			last := statements[n][len(statements[n])-1]
			if last.account == p.account && last.number == p.number && (!last.closing.final || !p.opening.final) {
				if last.closing.currency != p.opening.currency || !last.closing.value.Equal(p.opening.value) {
					return nil, atRow(p.row, "the page does not begin with the balance the page before ends with")
				}
				statements[n] = append(statements[n], p)
				continue
			}
		}
		statements = append(statements, []*mtPage{p})
	}
	out := make([]Stated, len(statements))
	for i, pages := range statements {
		first, last := pages[0], pages[len(pages)-1]
		s := Stated{Number: first.number, Account: first.account, Currency: first.opening.currency, From: first.opening.day, Until: last.closing.day,
			Opening: &first.opening.value, Closing: &last.closing.value}
		if !first.opening.final || !last.closing.final {
			s.Number += "/" + first.sequence
		}
		for _, p := range pages {
			s.Entries = append(s.Entries, p.entries...)
		}
		out[i] = s
	}
	return out, nil
}
