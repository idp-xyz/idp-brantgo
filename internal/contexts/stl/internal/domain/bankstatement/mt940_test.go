package bankstatement

import (
	"strings"
	"testing"
	"time"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	usd = kernel.MustCurrency("USD", 2)
	cny = kernel.MustCurrency("CNY", 2)
	kwd = kernel.MustCurrency("KWD", 3)
)

func on(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

// refusal is an error as "CODE path reason", "OK" for none.
func refusal(err error) string {
	if err == nil {
		return "OK"
	}
	r, ok := kernel.AsRejection(err)
	if !ok {
		return err.Error()
	}
	return r.Code + " " + r.Fields[0].Path + " " + r.Fields[0].Reason
}

// A month of a fictional bank: the SWIFT envelope, a line with every part, a reversed credit, one with NONREF, and texts of
// several rows.
const monthMT940 = "{1:F01SYNTCNSHAXXX0000000000}{2:O9401200261130SYNTCNSHAXXX00000000002611301200N}{4:\r\n" +
	":20:STMT261130\r\n:25:SYNTCNSH/6220000011112222\r\n:28C:00011/001\r\n:60F:C261031USD10000,00\r\n" +
	":61:2611031103CR5000,00NTRFINV-2026-0017//FT26110300017\r\nORDINARY\r\n:86:REMITTER NORTHWIND TRADING LLC\r\nPAYMENT INV-2026-0017\r\n" +
	":61:2611051105D1200,5NTRFPAY-88//FT26110500021\r\n:86:/BENM/HARBOUR TEXTILES\r\n" +
	":61:2611051104RC100,00NRTINONREF//FT26110500022\r\n" +
	":61:261230D15,NMSCNONREF\r\n:86:ACCOUNT FEE\r\n" +
	":62F:C261130USD13684,50\r\n:64:C261130USD13684,50\r\n:86:THANK YOU\r\n-}{5:{CHK:000000000000}}\r\n"

func TestMT940StatesWhatTheBankWrote(t *testing.T) {
	all, err := ReadMT940([]byte(monthMT940))
	if err != nil || len(all) != 1 {
		t.Fatalf("%v %v", all, refusal(err))
	}
	s := all[0]
	if s.Number != "00011" || s.Account != "SYNTCNSH/6220000011112222" || s.Currency != "USD" || !s.From.Equal(on("2026-10-31")) ||
		!s.Until.Equal(on("2026-11-30")) || s.Opening.String() != "10000" || s.Closing.String() != "13684.5" || len(s.Entries) != 4 {
		t.Fatalf("%+v", s)
	}
	for i, want := range []Entry{
		{Booked: on("2026-11-03"), Value: on("2026-11-03"), Direction: fr.In, Amount: kernel.MustDecimal("5000"), BankReference: "FT26110300017",
			OwnerReference: "INV-2026-0017", Text: "\nORDINARY\nREMITTER NORTHWIND TRADING LLC\nPAYMENT INV-2026-0017"},
		{Booked: on("2026-11-05"), Value: on("2026-11-05"), Direction: fr.Out, Amount: kernel.MustDecimal("1200.5"), BankReference: "FT26110500021",
			OwnerReference: "PAY-88", Text: "\n/BENM/HARBOUR TEXTILES"},
		{Booked: on("2026-11-04"), Value: on("2026-11-05"), Direction: fr.Out, Amount: kernel.MustDecimal("100"), BankReference: "FT26110500022"},
		{Booked: on("2026-12-30"), Value: on("2026-12-30"), Direction: fr.Out, Amount: kernel.MustDecimal("15"), Text: "\nACCOUNT FEE"},
	} {
		got := s.Entries[i]
		if !got.Amount.Equal(want.Amount) {
			t.Errorf("line %d: amount %s", i+1, got.Amount)
		}
		if got.Amount = want.Amount; got != want {
			t.Errorf("line %d:\n %+v, want\n %+v", i+1, got, want)
		}
	}
}

// The entry date has no year: it is of the year that brings it nearest to the value date.
func TestMT940EntryDateAtTheTurnOfTheYear(t *testing.T) {
	for _, c := range []struct{ value, entry, want string }{
		{"2027-01-02", "1231", "2026-12-31"}, {"2026-12-30", "0104", "2027-01-04"}, {"2026-06-15", "0615", "2026-06-15"},
		{"2028-03-01", "0229", "2028-02-29"},
	} {
		if got, ok := nearest(on(c.value), c.entry); !ok || !got.Equal(on(c.want)) {
			t.Errorf("%s %s: %s %v, want %s", c.value, c.entry, got, ok, c.want)
		}
	}
	if _, ok := nearest(on("2026-06-15"), "0631"); ok {
		t.Error("June has no 31st")
	}
}

func mt(number, opening, closing string, lines ...string) string {
	return ":20:X\n:25:6220000011112222USD\n:28C:" + number + "\n:60" + opening + "\n" + strings.Join(append(lines, ":62"+closing), "\n") + "\n-\n"
}

func TestMT940PagesAreOneStatement(t *testing.T) {
	first := mt("12/1", "F:C261201USD100,", "M:C261202USD150,", ":61:261202C50,NTRFA//B1")
	second := mt("12/2", "M:C261202USD150,", "F:C261203USD130,", ":61:261203D20,NTRFA//B2")
	other := mt("13/1", "F:C261203USD130,", "F:C261204USD130,")
	for name, c := range map[string]struct{ file, want string }{
		"two pages and another":    {first + second + other, "12:2 13:0"},
		"the first page alone":     {first, "12/1:1"},
		"the second page alone":    {second, "12/2:1"},
		"pages that do not follow": {first + strings.ReplaceAll(second, "150,", "151,"), "BANK_STATEMENT_UNREADABLE /args/file_id Row 8 of the file: the page does not begin with the balance the page before ends with"},
	} {
		all, err := ReadMT940([]byte(c.file))
		got := refusal(err)
		if err == nil {
			var s []string
			for _, x := range all {
				s = append(s, x.Number+":"+numbers([]int{len(x.Entries)}))
			}
			got = strings.Join(s, " ")
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestMT940RefusesWhatItDoesNotKnow(t *testing.T) {
	full := func(line string) string { return mt("1", "F:C261201USD1,", "F:C261201USD1,", line) }
	for name, c := range map[string]struct{ file, want string }{
		"another encoding":          {":20:\xc8\xd5", "An MT940 file is read as UTF-8, this one is in another encoding"},
		"no message":                {"Date;Amount\n2026-12-01;1", "The file holds no MT940 message: none of its rows begins with :20:"},
		"a field before":            {":25:1\n:20:X", "Row 1 of the file: a field stands outside a message, which begins with :20:"},
		"an interim report":         {":20:X\n:25:1\n:28C:1\n:34F:USD0,\n:61:261201C1,NTRFA\n-", "Row 1 of the file: the message is no statement: it states no opening (:60F:) or no closing balance (:62F:)"},
		"no account":                {":20:X\n:28C:1\n:60F:C261201USD1,\n:62F:C261201USD1,", "Row 1 of the file: the message states no account (:25:)"},
		"no number":                 {":20:X\n:25:1\n:60F:C261201USD1,\n:62F:C261201USD1,", "Row 1 of the file: the message states no number (:28C:)"},
		"two currencies":            {mt("1", "F:C261201USD1,", "F:C261201EUR1,"), "Row 1 of the file: the opening and the closing balance are in two currencies"},
		"a point for the comma":     {full(":61:261201C1.00NTRFA"), "Row 5 of the file: the line (:61:) is not of the form value date YYMMDD, C, D, RC or RD, amount with a comma, type, references"},
		"an expected credit":        {full(":61:261201EC1,NTRFA"), "Row 5 of the file: the line (:61:) is not of the form value date YYMMDD, C, D, RC or RD, amount with a comma, type, references"},
		"a day that is none":        {full(":61:261301C1,NTRFA"), "Row 5 of the file: the line (:61:) states no value date or no amount"},
		"an entry day that is none": {full(":61:2612011332C1,NTRFA"), "Row 5 of the file: the entry date of the line (:61:) is no day of the calendar"},
		"a balance without a mark":  {mt("1", "F:261201USD1,", "F:C261201USD1,"), "Row 4 of the file: the balance (:60F:) is not of the form C or D, YYMMDD, currency, amount with a comma"},
		"a long reference":          {full(":61:261201C1,NTRFA//" + strings.Repeat("9", 65)), "Row 5 of the file: the bank's reference is longer than 64 characters"},
	} {
		if _, err := ReadMT940([]byte(c.file)); refusal(err) != "BANK_STATEMENT_UNREADABLE /args/file_id "+c.want {
			t.Errorf("%s: %s", name, refusal(err))
		}
	}
}

func FuzzReadMT940(f *testing.F) {
	f.Add([]byte(monthMT940))
	f.Add([]byte(mt("12/1", "F:C261201USD100,", "M:C261202USD150,", ":61:261202C50,NTRFA//B1", ":86:x")))
	f.Fuzz(func(t *testing.T, content []byte) {
		all, err := ReadMT940(content)
		checkRead(t, all, err)
	})
}

// checkRead states what holds of whatever a reader returns: a refusal of one code, or statements within the bounds.
func checkRead(t *testing.T, all []Stated, err error) {
	t.Helper()
	if err != nil {
		if r, ok := kernel.AsRejection(err); !ok || r.Code != CodeUnreadable {
			t.Fatalf("not a refusal of the file: %v", err)
		}
		return
	}
	if len(all) == 0 || len(all) > maxStatements {
		t.Fatalf("%d statements", len(all))
	}
	for _, s := range all {
		if len(s.Entries) > MaxLines {
			t.Fatalf("%d lines", len(s.Entries))
		}
		for _, e := range s.Entries {
			if e.Amount.Sign() < 0 || (e.Direction != fr.In && e.Direction != fr.Out) || e.Booked.IsZero() || e.Value.IsZero() {
				t.Fatalf("%+v", e)
			}
		}
		if account, err := Choose(all, BankAccount{Number: s.Account, Currency: usd}, s.Number); err == nil {
			if st, err := New(Import{ID: "x", Stated: account, Account: BankAccount{ID: "a", Number: s.Account, Currency: usd}, Format: FormatMT940}); err == nil {
				for i := range st.Lines {
					if st.Lines[i].Amount.Sign() <= 0 || len(st.Lines[i].Key) != 64 {
						t.Fatalf("%+v", st.Lines[i])
					}
				}
			}
		}
	}
}
