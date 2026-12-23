// Package bankstatement holds STL's BankStatement rules (tactical model STL-AGG-BankStatement, SM-STL-BANK-STATEMENT,
// SM-STL-BANK-LINE; WBS S8-03): a file a bank wrote of one account — MT940, camt.053.001 or a table with a layout — is read
// without a guess (Stated), proved by the account, the currency and the balances it states (New), and each of its lines is
// matched with the fund records that recorded it, set aside with a reason, or open, by a person (line.go). What was read
// never changes; the file stays the evidence.
//
// NOT VERIFIED: no bank's own file was at hand. The readers follow the published formats and refuse what they do not know;
// the first file of each bank is compared with its paper statement by a person.
package bankstatement

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Formats a statement is read in.
const (
	FormatMT940   = "mt940"
	FormatCamt053 = "camt053"
	FormatTable   = "table"
)

// Bounds of a statement. A file is at most EVD's 10 MiB.
const (
	MaxLines      = 2000 // lines of one statement; a longer period is imported in parts
	maxStatements = 200  // statements of one file
	MaxReference  = 64
	MaxNumber     = 35
	maxName       = 200
	MaxText       = 1000 // characters of a line's text; more is cut, with an ellipsis
)

// Paths of an import's refusals.
const (
	pathFile    = "/args/file_id"
	pathAccount = "/args/bank_account"
	pathNumber  = "/args/statement_number"
	pathLayout  = "/args/layout"
)

// Codes of the rules, with their categories (error catalogue, 结算与资金).
const (
	CodeUnreadable      = "BANK_STATEMENT_UNREADABLE"       // the file is not what the format or the layout says
	CodeAccountMismatch = "BANK_STATEMENT_ACCOUNT_MISMATCH" // the file is of another account or currency
	CodeNotBalanced     = "BANK_STATEMENT_NOT_BALANCED"     // the balances do not follow from the lines
	CodeLineDuplicate   = "BANK_LINE_DUPLICATE"             // a line twice in the file, or in a statement imported before
	CodeLineMismatch    = "BANK_LINE_MISMATCH"              // a fund record is not what the line says
)

// Codes maps each code to its category.
var Codes = map[string]kernel.Category{
	CodeUnreadable:      kernel.CategoryInvalid,
	CodeAccountMismatch: kernel.CategoryInvalid,
	CodeNotBalanced:     kernel.CategoryInvalid,
	CodeLineDuplicate:   kernel.CategoryConflict,
	CodeLineMismatch:    kernel.CategoryInvalid,
}

// Reject returns a rejection with one of Codes at path.
func Reject(code, path, reason string) *kernel.Rejection {
	return kernel.RejectAs(code, Codes[code], path, reason)
}

func unreadable(reason string) error { return Reject(CodeUnreadable, pathFile, reason) }

// atRow refuses what stands in a row of the file. The row's content is never repeated: it may hold an account number.
func atRow(row int, reason string) error {
	return Reject(CodeUnreadable, pathFile, "Row "+strconv.Itoa(row)+" of the file: "+reason)
}

// Entry is one booked movement as a file states it, Amount above zero. Balance is the balance after it, nil when the file
// does not say.
type Entry struct {
	Booked              time.Time
	Value               time.Time
	Direction           string
	Amount              kernel.Decimal
	Balance             *kernel.Decimal
	BankReference       string // the bank's own reference
	OwnerReference      string // the reference the payer or the account's owner gave
	CounterpartyName    string
	CounterpartyAccount string
	Text                string
}

// Stated is one statement as a file states it: the account and currency as written, "" when the file does not say, the
// first and last day, and the balances, below zero for an overdraft.
type Stated struct {
	Number      string
	Account     string
	Currency    string
	From, Until time.Time
	Opening     *kernel.Decimal
	Closing     *kernel.Decimal
	Entries     []Entry
}

// BankAccount is the company's bank account a statement is imported for. Number is the whole number: no refusal shows it.
type BankAccount struct {
	ID       string
	Revision int64
	Number   string
	Currency kernel.Currency
}

func alphanumerics(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, s)
}

// Masked shows an account number by its last four characters.
func Masked(number string) string {
	r := []rune(alphanumerics(number))
	return "****" + string(r[max(0, len(r)-4):])
}

// is reports whether the account a file writes is the bank account: the same letters and digits, alone, behind a bank code
// and a slash, or followed by the currency's code, as MT940 allows. An IBAN is not taken for the number inside it.
func (a BankAccount) is(written string) bool {
	want := alphanumerics(a.Number)
	for _, w := range []string{written, written[strings.LastIndex(written, "/")+1:]} {
		w = alphanumerics(w)
		if w == want || w == want+a.Currency.Code() {
			return true
		}
	}
	return false
}

// shown is the statement's number without the account number a bank may write into it.
func (s Stated) shown() string {
	if n := strings.TrimSpace(s.Account); len(n) > 4 {
		return strings.ReplaceAll(s.Number, n, Masked(n))
	}
	return s.Number
}

// Choose returns the statement of account the file holds: the one named by number, or the only one.
func Choose(all []Stated, account BankAccount, number string) (Stated, error) {
	var own []Stated
	var others []string
	for _, s := range all {
		if s.Number = s.shown(); s.Account == "" || account.is(s.Account) {
			own = append(own, s)
		} else if m := Masked(s.Account); !slices.Contains(others, m) {
			others = append(others, m)
		}
	}
	if len(own) == 0 {
		return Stated{}, Reject(CodeAccountMismatch, pathAccount, "The file is of account "+list(others)+", the bank account's number ends in "+
			Masked(account.Number)+": the configuration writes the number as the bank does")
	}
	var numbers []string
	var named []Stated
	for _, s := range own {
		numbers = append(numbers, s.Number)
		if s.Number == number {
			named = append(named, s)
		}
	}
	switch {
	case number == "" && len(own) == 1:
		return own[0], nil
	case number == "":
		return Stated{}, kernel.Reject(kernel.CodeInvalidKnownValue, pathNumber, "The file holds "+strconv.Itoa(len(own))+
			" statements of the account, name one: "+list(numbers))
	case len(named) == 0:
		return Stated{}, kernel.Reject(kernel.CodeInvalidKnownValue, pathNumber, "The file holds of the account: "+list(numbers))
	case len(named) > 1:
		return Stated{}, unreadable("The file holds the statement of this number more than once")
	}
	return named[0], nil
}

// list joins at most ten entries and says how many more there are.
func list(s []string) string {
	const most = 10
	if len(s) <= most {
		return strings.Join(s, ", ")
	}
	return strings.Join(s[:most], ", ") + " and " + strconv.Itoa(len(s)-most) + " more"
}

func numbers(n []int) string {
	s := make([]string, len(n))
	for i, v := range n {
		s[i] = strconv.Itoa(v)
	}
	return list(s)
}

// decimal reads an amount given as its digits before and after the decimal mark. Zeros in front are no other number.
func decimal(whole, fraction string) (kernel.Decimal, bool) {
	if whole = strings.TrimLeft(whole, "0"); whole == "" {
		whole = "0"
	}
	if fraction != "" {
		whole += "." + fraction
	}
	d, err := kernel.ParseDecimal(whole, kernel.DecimalFormat{IntDigits: 15, Scale: 8})
	return d, err == nil
}

// exact is d in c, and whether c has the digits for it.
func exact(c kernel.Currency, d kernel.Decimal) (kernel.Money, bool) {
	m, err := kernel.RoundMoney(c, d)
	return m, err == nil && m.Decimal().Equal(d)
}

func day(y, m, d string) (time.Time, bool) {
	t, err := time.Parse("20060102", y+m+d)
	return t, err == nil && t.Year() >= 1900
}

func opposite(direction string) string {
	if direction == fr.In {
		return fr.Out
	}
	return fr.In
}

func signed(direction string, d kernel.Decimal) kernel.Decimal {
	if direction == fr.Out {
		return d.Neg()
	}
	return d
}

// text keeps what the bank wrote, without control characters but line ends, and shortens it visibly to n characters.
func text(s string, n int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || r == utf8.RuneError) {
			return -1
		}
		return r
	}, s))
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
}

func line(s string, n int) string { return text(strings.Join(strings.Fields(s), " "), n) }
