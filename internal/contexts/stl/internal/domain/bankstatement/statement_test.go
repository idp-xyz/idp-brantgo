package bankstatement

import (
	"strings"
	"testing"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var account = BankAccount{ID: "bank.usd", Revision: 1, Number: "6220 0000 1111 2222", Currency: usd}

func dec(s string) *kernel.Decimal {
	d := kernel.MustDecimal(s)
	return &d
}

// moved is a line of the third of November: an amount below zero left the account.
func moved(amount, reference string) Entry {
	d := kernel.MustDecimal(amount)
	e := Entry{Booked: on("2026-11-03"), Value: on("2026-11-03"), Direction: fr.In, Amount: d, BankReference: reference}
	if d.Sign() < 0 {
		e.Direction, e.Amount = fr.Out, d.Neg()
	}
	return e
}

func stated(opening, closing string, entries ...Entry) Stated {
	s := Stated{Number: "11", Account: "6220000011112222", Currency: "USD", From: on("2026-11-01"), Until: on("2026-11-30"), Entries: entries}
	if opening != "" {
		s.Opening, s.Closing = dec(opening), dec(closing)
	}
	return s
}

func after(balance string, e Entry) Entry { e.Balance = dec(balance); return e }

func TestAnImportIsProvedByTheFile(t *testing.T) {
	for name, c := range map[string]struct {
		s    Stated
		want string
	}{
		"opening and lines make closing": {stated("-100", "850.5", moved("1000", "A"), moved("-49.5", "B")), "OK"},
		"nothing moved":                  {stated("100", "100"), "OK"},
		"an entry of zero is no line":    {stated("100", "101", moved("0", "A"), moved("1", "A")), "OK"},
		"another account": {func() Stated { s := stated("0", "0"); s.Account = "6220000011113333"; return s }(),
			"BANK_STATEMENT_ACCOUNT_MISMATCH /args/bank_account The file is of account ****3333, the bank account's number ends in ****2222: the configuration writes the number as the bank does"},
		"another currency": {func() Stated { s := stated("0", "0"); s.Currency = "EUR"; return s }(),
			"BANK_STATEMENT_ACCOUNT_MISMATCH /args/bank_account The file is in EUR, the bank account in USD"},
		"a cent short": {stated("0", "10.01", moved("4", "A"), moved("6", "B")),
			"BANK_STATEMENT_NOT_BALANCED /args/file_id The opening balance 0.00 USD and the 2 lines make 10.00 USD, the closing balance is 10.01 USD"},
		"half a cent": {stated("0", "1", moved("0.505", "A")), "BANK_STATEMENT_UNREADABLE /args/file_id The amount of line 1 has more digits than USD takes"},
		"a line twice": {stated("0", "2", moved("1", "A"), moved("0", ""), moved("1", "A")),
			"BANK_LINE_DUPLICATE /args/file_id The same line twice, by booking date, amount, direction and bank reference: lines 1 and 2"},
		"the same fee twice, proved by the balances": {stated("10", "8", moved("-1", ""), moved("-1", "")), "OK"},
		"the same fee twice, proved by nothing": {stated("", "", moved("-1", ""), moved("-1", "")),
			"BANK_LINE_DUPLICATE /args/file_id The same line twice, by booking date, amount, direction and bank reference: lines 1 and 2"},
		"running, the oldest first": {stated("", "", after("11", moved("1", "A")), after("9", moved("-2", "B"))), "OK"},
		"running, the newest first": {stated("", "", after("9", moved("-2", "B")), after("11", moved("1", "A"))), "OK"},
		"running, one that does not follow": {stated("", "", after("11", moved("1", "A")), after("9", moved("-2", "B")), after("9.5", moved("1", "C"))),
			"BANK_STATEMENT_NOT_BALANCED /args/file_id The balance of line 3 is 9.50 USD; from line 2 and the amount it is 10.00 USD"},
		"ends before it begins": {func() Stated { s := stated("0", "0"); s.Until = on("2026-10-01"); return s }(),
			"BANK_STATEMENT_UNREADABLE /args/file_id The statement ends before it begins"},
	} {
		_, err := New(Import{ID: "s.1", Stated: c.s, Account: account, Format: FormatMT940})
		if got := refusal(err); got != c.want {
			t.Errorf("%s:\n %s, want\n %s", name, got, c.want)
		}
	}
	s, err := New(Import{ID: "s.1", Stated: stated("", "", after("9", moved("-2", "B")), after("11", moved("1", "A"))), Account: account})
	if err != nil || s.Opening.String() != "10.00 USD" || s.Closing.String() != "9.00 USD" || s.LineCount != 2 || !s.AccountStated {
		t.Fatalf("%+v %v", s, err)
	}
	e := moved("1", "")
	e.CounterpartyAccount, e.CounterpartyName, e.Text = "6230 0000 9999 8888", " Northwind\tTrading ", strings.Repeat("款", 1200)
	if s, err = New(Import{ID: "s.1", Stated: stated("0", "1", e), Account: account}); err != nil {
		t.Fatal(refusal(err))
	}
	if l := s.Lines[0]; l.CounterpartyEnd != "8888" || l.CounterpartyName != "Northwind Trading" || len([]rune(l.Text)) != MaxText || !strings.HasSuffix(l.Text, "款…") {
		t.Fatalf("%+v", l)
	}
}

// A file of several statements: those of the account count, and one is named when there is more than one.
func TestChoose(t *testing.T) {
	of := func(number, of string) Stated { return Stated{Number: number, Account: of} }
	const ours = "DEUT/6220000011112222USD"
	for name, c := range map[string]struct {
		all    []Stated
		number string
		want   string
	}{
		"the only one":           {[]Stated{of("1", ours), of("1", "99990001")}, "", "1"},
		"the one that is named":  {[]Stated{of("1", ours), of("2", ours)}, "2", "2"},
		"a table":                {[]Stated{of("", "")}, "", ""},
		"two and none is named":  {[]Stated{of("1", ours), of("2", ours)}, "", "INVALID_KNOWN_VALUE /args/statement_number The file holds 2 statements of the account, name one: 1, 2"},
		"one that is not there":  {[]Stated{of("1", ours), of("7", "99990001")}, "7", "INVALID_KNOWN_VALUE /args/statement_number The file holds of the account: 1"},
		"one number twice":       {[]Stated{of("1", ours), of("1", ours)}, "1", "BANK_STATEMENT_UNREADABLE /args/file_id The file holds the statement of this number more than once"},
		"only another account's": {[]Stated{of("1", "99990001")}, "", "BANK_STATEMENT_ACCOUNT_MISMATCH /args/bank_account The file is of account ****0001, the bank account's number ends in ****2222: the configuration writes the number as the bank does"},
		"the account number in the number": {[]Stated{of("6220000011112222-1", "6220000011112222"), of("6220000011112222-2", "6220000011112222")}, "",
			"INVALID_KNOWN_VALUE /args/statement_number The file holds 2 statements of the account, name one: ****2222-1, ****2222-2"},
		"named without the account number": {[]Stated{of("6220000011112222-1", "6220000011112222"), of("6220000011112222-2", "6220000011112222")}, "****2222-2", "****2222-2"},
	} {
		s, err := Choose(c.all, account, c.number)
		got := refusal(err)
		if err == nil {
			got = s.Number
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
	for written, want := range map[string]bool{"6220000011112222": true, "6220-0000-1111-2222": true, "BANK/6220000011112222": true, "6220000011112222USD": true,
		"6220000011112222EUR": false, "DE006220000011112222": false, "0000111122": false, "": false} {
		if account.is(written) != want {
			t.Errorf("%q is the account: %v", written, !want)
		}
	}
}

// Two statements of an account share a line only when it says the same: then the later one is refused with its lines.
func TestOverlapAndKeys(t *testing.T) {
	keys := func(s Stated) []string {
		x, err := New(Import{ID: "s", Stated: s, Account: account})
		if err != nil {
			t.Fatal(refusal(err))
		}
		var out []string
		for _, l := range x.Lines {
			out = append(out, l.Key)
		}
		return out
	}
	a := keys(stated("0", "0", moved("1", "A"), moved("-1", "")))
	later := moved("1", "A")
	later.Text, later.Value = "another text, another value date", on("2026-11-04")
	if b := keys(stated("5", "5", later, moved("-1", ""))); b[0] != a[0] || b[1] != a[1] {
		t.Error("the same movements have other keys in another statement")
	}
	fee := moved("-1", "")
	fee.Text = "ANOTHER FEE"
	if b := keys(stated("5", "4", moved("1", "B"), moved("-1", ""), fee)); b[0] == a[0] || b[2] == a[1] {
		t.Error("two movements have one key")
	}
	if err := Overlap(nil); err != nil {
		t.Error(err)
	}
	if got := refusal(Overlap([]Standing{{No: 2, StatementID: "s.10"}, {No: 3, StatementID: "s.10"}})); got !=
		"BANK_LINE_DUPLICATE /args/file_id Imported before, by booking date, amount, direction and bank reference: lines 2, 3, in statement s.10" {
		t.Error(got)
	}
}

func TestDiscardAndGap(t *testing.T) {
	s, err := New(Import{ID: "s.1", Stated: stated("10", "11", moved("1", "A")), Account: account})
	if err != nil {
		t.Fatal(refusal(err))
	}
	nine, ten := usdOf(900), usdOf(1000)
	for _, c := range []struct {
		before *Before
		want   string
	}{{nil, ""}, {&Before{StatementID: "s.0"}, ""}, {&Before{StatementID: "s.0", Closing: &ten}, "0.00 USD"}, {&Before{StatementID: "s.0", Closing: &nine}, "1.00 USD"}} {
		got := ""
		if g := s.Gap(c.before); g != nil {
			got = g.String()
		}
		if got != c.want {
			t.Errorf("after %+v: a gap of %q, want %q", c.before, got, c.want)
		}
	}
	by := fr.Act{Reason: "wrong account"}
	if got := refusal(s.Discard(2, by)); got != "INVALID_STATE /args/statement_id 2 lines are matched or set aside: open them again first" {
		t.Error(got)
	}
	if err = s.Discard(0, by); err != nil || s.Status != StatusDiscarded || s.Version != 2 || s.Discarded.Reason != "wrong account" {
		t.Fatalf("%+v %v", s, err)
	}
	if got := refusal(s.Discard(0, by)); got != "INVALID_STATE /args/statement_id The statement is discarded already" {
		t.Error(got)
	}
}

func usdOf(minor int64) kernel.Money {
	m, err := kernel.NewMoney(usd, minor)
	if err != nil {
		panic(err)
	}
	return m
}
