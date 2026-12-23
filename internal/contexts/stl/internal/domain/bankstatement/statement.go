package bankstatement

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// States of a statement (SM-STL-BANK-STATEMENT): a discarded one was read with the wrong account or layout, or is replaced
// by a better file; it counts for nothing and stays to be read.
const (
	StatusImported  = "imported"
	StatusDiscarded = "discarded"
)

// Statement is the root of STL-AGG-BankStatement. Opening and Closing are nil when the file states no balances. From and
// Until are the first and the last day of the statement: of the two balances, or of a table's booking dates.
type Statement struct {
	ID               string
	Status           string
	Version          int64 // 1 imported, 2 discarded
	AccountID        string
	AccountRevision  int64
	Currency         kernel.Currency
	Zone             *time.Location // the company's when it was imported: what day the value date of a fund record is
	FileID           string
	FileSHA256       string
	Format           string
	LayoutID         string // of a table
	LayoutRevision   int64
	AccountStated    bool // the file names the account, and it is this one
	Number           string
	From, Until      time.Time
	Opening, Closing *kernel.Money
	LineCount        int
	Lines            []Line
	Imported         fr.Act
	Discarded        *fr.Act
}

// Line is one movement of a statement, Amount above zero. No is its place in the file, counted from 1. What the file says
// never changes; State and Version move with each decision on the line.
type Line struct {
	No               int
	Booked, Value    time.Time
	Direction        string
	Amount           kernel.Money
	Balance          *kernel.Money
	BankReference    string
	OwnerReference   string
	CounterpartyName string
	CounterpartyEnd  string // the last four characters of the other party's account
	Text             string
	Key              string
	State            string
	Version          int64
}

// Import is a request to keep Stated, a statement a file holds, as statement ID of Account.
type Import struct {
	ID         string
	Stated     Stated
	Account    BankAccount
	Zone       *time.Location
	FileID     string
	FileSHA256 string
	Format     string
	Layout     *Layout
	By         fr.Act
}

// New applies the rules of an import (STL-INV-028): the file is of the account, in its currency; every amount has the
// currency's digits; the balances follow from the lines to the last digit; no line stands twice. An entry of zero moves
// nothing and is no line.
func New(in Import) (*Statement, error) {
	st, c := in.Stated, in.Account.Currency
	switch {
	case st.Account != "" && !in.Account.is(st.Account):
		return nil, Reject(CodeAccountMismatch, pathAccount, "The file is of account "+Masked(st.Account)+", the bank account's number ends in "+
			Masked(in.Account.Number)+": the configuration writes the number as the bank does")
	case st.Currency != "" && st.Currency != c.Code():
		if !currencyCode.MatchString(st.Currency) {
			st.Currency = "another currency"
		}
		return nil, Reject(CodeAccountMismatch, pathAccount, "The file is in "+st.Currency+", the bank account in "+c.Code())
	}
	s := &Statement{ID: in.ID, Status: StatusImported, Version: 1, AccountID: in.Account.ID, AccountRevision: in.Account.Revision, Currency: c,
		Zone: in.Zone, FileID: in.FileID, FileSHA256: in.FileSHA256, Format: in.Format, AccountStated: st.Account != "",
		Number: st.Number, From: st.From, Until: st.Until, Imported: in.By}
	if in.Layout != nil {
		s.LayoutID, s.LayoutRevision = in.Layout.ID, in.Layout.Revision
	}
	if s.Until.Before(s.From) {
		return nil, unreadable("The statement ends before it begins")
	}
	money := func(d *kernel.Decimal, what string) (*kernel.Money, error) {
		if d == nil {
			return nil, nil
		}
		m, ok := exact(c, *d)
		if !ok {
			return nil, unreadable(what + " has more digits than " + c.Code() + " takes")
		}
		return &m, nil
	}
	var err error
	if s.Opening, err = money(st.Opening, "The opening balance"); err != nil {
		return nil, err
	}
	if s.Closing, err = money(st.Closing, "The closing balance"); err != nil {
		return nil, err
	}
	for _, e := range st.Entries {
		if e.Amount.IsZero() {
			continue
		}
		l := Line{No: len(s.Lines) + 1, Booked: e.Booked, Value: e.Value, Direction: e.Direction, BankReference: e.BankReference,
			OwnerReference: e.OwnerReference, CounterpartyName: line(e.CounterpartyName, maxName), Text: text(e.Text, MaxText), State: LineOpen,
			Version: 1}
		if n := alphanumerics(e.CounterpartyAccount); n != "" {
			l.CounterpartyEnd = strings.TrimPrefix(Masked(n), "****")
		}
		amount, err := money(&e.Amount, "The amount of line "+strconv.Itoa(l.No))
		if err != nil {
			return nil, err
		}
		if l.Balance, err = money(e.Balance, "The balance of line "+strconv.Itoa(l.No)); err != nil {
			return nil, err
		}
		l.Amount = *amount
		s.Lines = append(s.Lines, l)
	}
	if s.LineCount = len(s.Lines); s.LineCount == 0 && s.Closing == nil {
		return nil, unreadable("The table holds no line with an amount")
	}
	if err = s.prove(); err != nil {
		return nil, err
	}
	return s, s.single()
}

func sum(a, b kernel.Money) kernel.Money {
	m, err := a.Add(b)
	if err != nil {
		panic("stl: a statement's amounts in one currency: " + err.Error())
	}
	return m
}

// Day is the calendar day of an instant in the company's time zone, stated as the days of the lines are.
func (s *Statement) Day(at time.Time) time.Time {
	y, m, d := at.In(s.Zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Moved is the line's amount as it changes the balance.
func (l *Line) Moved() kernel.Money {
	if l.Direction == fr.Out {
		return l.Amount.Neg()
	}
	return l.Amount
}

// prove requires every balance to follow from the lines. A table states a balance after each line, from the oldest line
// to the newest or the other way round; its opening and closing balance follow from them. Another format states the
// opening and the closing balance. A table without a column of balances proves nothing.
func (s *Statement) prove() error {
	if n := len(s.Lines); n > 0 && s.Lines[0].Balance != nil {
		newestFirst := s.Lines[0].Booked.After(s.Lines[n-1].Booked)
		at := s.broken(newestFirst)
		if at >= 0 && s.broken(!newestFirst) < 0 {
			newestFirst, at = !newestFirst, -1
		}
		if at >= 0 {
			older, newer := s.neighbours(at, newestFirst)
			return Reject(CodeNotBalanced, pathFile, "The balance of line "+strconv.Itoa(newer.No)+" is "+newer.Balance.String()+"; from line "+
				strconv.Itoa(older.No)+" and the amount it is "+sum(*older.Balance, newer.Moved()).String())
		}
		oldest, newest := &s.Lines[0], &s.Lines[n-1]
		if newestFirst {
			oldest, newest = newest, oldest
		}
		opening := sum(*oldest.Balance, oldest.Moved().Neg())
		s.Opening, s.Closing = &opening, newest.Balance
		return nil
	}
	if s.Opening == nil {
		return nil
	}
	total := *s.Opening
	for i := range s.Lines {
		total = sum(total, s.Lines[i].Moved())
	}
	if !total.Equal(*s.Closing) {
		return Reject(CodeNotBalanced, pathFile, "The opening balance "+s.Opening.String()+" and the "+strconv.Itoa(len(s.Lines))+
			" lines make "+total.String()+", the closing balance is "+s.Closing.String())
	}
	return nil
}

// neighbours are the lines i-1 and i of the file in the order of time.
func (s *Statement) neighbours(i int, newestFirst bool) (older, newer *Line) {
	if newestFirst {
		return &s.Lines[i], &s.Lines[i-1]
	}
	return &s.Lines[i-1], &s.Lines[i]
}

// broken is the first line whose balance does not follow from its neighbour's, -1 when all do.
func (s *Statement) broken(newestFirst bool) int {
	for i := 1; i < len(s.Lines); i++ {
		older, newer := s.neighbours(i, newestFirst)
		if !sum(*older.Balance, newer.Moved()).Equal(*newer.Balance) {
			return i
		}
	}
	return -1
}

// single gives each line its key and refuses a line that stands twice. A line is known by its booking date, amount,
// direction and the bank's reference. Without a reference two lines that say the same are two where the balances prove
// both; where nothing proves it, one is taken for the other.
func (s *Statement) single() error {
	seen := map[string][]int{}
	var twice []string
	for i := range s.Lines {
		l := &s.Lines[i]
		k := l.identity()
		if before := seen[k]; len(before) > 0 && (l.BankReference != "" || s.Closing == nil) {
			twice = append(twice, strconv.Itoa(before[0])+" and "+strconv.Itoa(l.No))
		}
		seen[k] = append(seen[k], l.No)
		h := sha256.Sum256([]byte(k + "\x1f" + strconv.Itoa(len(seen[k]))))
		l.Key = hex.EncodeToString(h[:])
	}
	if len(twice) > 0 {
		return Reject(CodeLineDuplicate, pathFile, "The same line twice, by booking date, amount, direction and bank reference: lines "+list(twice))
	}
	return nil
}

func (l *Line) identity() string {
	k := []string{"1", l.Booked.Format(time.DateOnly), l.Direction, l.Amount.MinorString(), l.BankReference}
	if l.BankReference == "" {
		balance := ""
		if l.Balance != nil {
			balance = l.Balance.MinorString()
		}
		k = append(k, l.OwnerReference, l.CounterpartyName, l.CounterpartyEnd, l.Text, balance)
	}
	return strings.Join(k, "\x1f")
}

// Standing is a line that stands in a statement imported before with the key of line No of the one to import.
type Standing struct {
	No          int
	StatementID string
}

// Overlap refuses the lines of an import that stand in other statements of the account.
func Overlap(standing []Standing) error {
	if len(standing) == 0 {
		return nil
	}
	var lines []int
	var statements []string
	for _, x := range standing {
		lines = append(lines, x.No)
		if len(statements) == 0 || statements[len(statements)-1] != x.StatementID {
			statements = append(statements, x.StatementID)
		}
	}
	return Reject(CodeLineDuplicate, pathFile, "Imported before, by booking date, amount, direction and bank reference: lines "+numbers(lines)+
		", in statement "+list(statements))
}

// Discard takes the statement out of the account's statements for a reason, while no line of it is matched or set aside
// (decided: how many are).
func (s *Statement) Discard(decided int, by fr.Act) error {
	switch {
	case s.Status != StatusImported:
		return state("/args/statement_id", "The statement is discarded already")
	case decided > 0:
		return state("/args/statement_id", strconv.Itoa(decided)+" lines are matched or set aside: open them again first")
	}
	s.Status, s.Version, s.Discarded = StatusDiscarded, s.Version+1, &by
	return nil
}

func state(path, reason string) error { return kernel.Reject(kernel.CodeInvalidState, path, reason) }

// Before is the end of the statement before one: its ID and its closing balance, nil when it states none.
type Before struct {
	StatementID string
	Closing     *kernel.Money
}

// Gap is what lies between the closing balance of the statement before and the opening of s: zero when s begins where that
// one ends, nil when there is none before or one of the two states no balance. A missing statement is a fact, not an error.
func (s *Statement) Gap(before *Before) *kernel.Money {
	if before == nil || before.Closing == nil || s.Opening == nil || before.Closing.Currency() != s.Currency {
		return nil
	}
	g := sum(*s.Opening, before.Closing.Neg())
	return &g
}
