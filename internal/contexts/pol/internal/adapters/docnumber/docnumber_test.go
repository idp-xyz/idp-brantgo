package docnumber

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	polnumbering "go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/numbering"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-platform-go/numbering"
)

var scope = kernel.Scope{Tenant: "tenant.A", Company: "company.A"}

func code(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	if err != nil {
		return "ERROR " + err.Error()
	}
	return "OK"
}

func prefixed(prefix string, width int, zone string) *config.NumberSequence {
	return &config.NumberSequence{DocumentType: "quote", Prefix: prefix, Width: width, Reset: config.ResetAnnual, TimeZone: zone}
}

func templated(template, reset, zone string) *config.NumberSequence {
	return &config.NumberSequence{DocumentType: "invoice", Reset: reset, TimeZone: zone, Template: template}
}

// issue takes the next value of c as POL's application does and has the library form its number.
func issue(t *testing.T, n *config.NumberSequence, c *polnumbering.Counter, at time.Time) (string, error) {
	t.Helper()
	s, err := Compile(n)
	if err != nil {
		t.Fatal(n, err)
	}
	calls := 0
	number, err := s.Number(context.Background(), scope, at, func(_ context.Context, period string) (int64, error) {
		if calls++; period != c.Period || period != s.Period(at) {
			t.Fatalf("the library asks for period %q, the counter is of %q, Period says %q", period, c.Period, s.Period(at))
		}
		return c.Take(s.Capacity())
	})
	if calls != 1 {
		t.Fatalf("the library took %d values for one number", calls)
	}
	return number, err
}

// Every sequence of a prefix and a width forms, through the library, byte for byte the number the
// old code formed, and is exhausted where the old code was. The vectors are the old code's output
// (testdata/legacy_numbers.tsv; its header says where they come from): 10 prefixes, the widths 4 to
// 12, the years 2000, 2026 and 9999, the first values, the last values and one value too many.
func TestPrefixSequencesFormTheNumbersTheOldCodeFormed(t *testing.T) {
	raw, err := os.ReadFile("testdata/legacy_numbers.tsv")
	if err != nil {
		t.Fatal(err)
	}
	vectors, exhausted := 0, 0
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			t.Fatalf("vector %q", line)
		}
		width, _ := strconv.Atoi(f[1])
		year, _ := strconv.Atoi(f[2])
		last, _ := strconv.ParseInt(f[3], 10, 64)
		n := prefixed(f[0], width, "UTC")
		if got := code(Check(context.Background(), n)); got != "OK" {
			t.Fatalf("%s: a sequence that was published is refused: %s", line, got)
		}
		c := &polnumbering.Counter{DocumentType: "quote", Period: f[2], Last: last, Stored: last > 0}
		number, err := issue(t, n, c, time.Date(year, 7, 1, 12, 0, 0, 0, time.UTC))
		vectors++
		if err != nil {
			exhausted++
			if got := code(err); got != f[4] || c.Last != last {
				t.Errorf("%s: %s, counter at %d", line, got, c.Last)
			}
			continue
		}
		if number != f[4] || c.Last != last+1 {
			t.Errorf("%s: the library forms %s, counter at %d", line, number, c.Last)
		}
	}
	if vectors != 2430 || exhausted != 300 {
		t.Fatalf("%d vectors, %d exhausted", vectors, exhausted)
	}
}

// The period and the date of a number are taken in the sequence's time zone, at the instant of the
// boundary (the old numbering.Year and its test TestYearFollowsTheSequenceTimeZone: the year of
// 2026-12-31T16:30Z is 2027 in Shanghai), for every reset.
func TestPeriodFollowsTheSequenceTimeZone(t *testing.T) {
	utc := func(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, time.UTC) }
	last := func(at time.Time) time.Time { return at.Add(-time.Microsecond) } // kernel.Instant counts microseconds
	for _, c := range []struct {
		n                    *config.NumberSequence
		at                   time.Time // the first instant of a period in the sequence's zone
		before, period       string
		numberBefore, number string
	}{
		{prefixed("QT-", 5, "Asia/Shanghai"), utc(2026, 12, 31, 16, 0), "2026", "2027", "QT-2026-00001", "QT-2027-00001"},
		{prefixed("QT-", 5, "UTC"), utc(2027, 1, 1, 0, 0), "2026", "2027", "QT-2026-00001", "QT-2027-00001"},
		{prefixed("QT-", 5, "America/Los_Angeles"), utc(2027, 1, 1, 8, 0), "2026", "2027", "QT-2026-00001", "QT-2027-00001"},
		{templated("STMT-{yyyy}{mm}-{seq:5}", config.ResetMonthly, "Asia/Shanghai"), utc(2026, 11, 30, 16, 0),
			"202611", "202612", "STMT-202611-00001", "STMT-202612-00001"},
		{templated("STMT-{yyyy}{mm}-{seq:5}", config.ResetMonthly, "America/Los_Angeles"), utc(2026, 12, 1, 8, 0),
			"202611", "202612", "STMT-202611-00001", "STMT-202612-00001"},
		{templated("Q{yy}{q}-{seq:4}", config.ResetQuarterly, "Asia/Shanghai"), utc(2026, 9, 30, 16, 0),
			"2026Q3", "2026Q4", "Q263-0001", "Q264-0001"},
		{templated("PL{yyyy}{mm}{dd}-{seq:4}", config.ResetDaily, "Asia/Shanghai"), utc(2026, 12, 2, 16, 0),
			"20261202", "20261203", "PL20261202-0001", "PL20261203-0001"},
		// Daylight saving: the day in Berlin begins at 22:00Z in summer and 23:00Z in winter.
		{templated("PL{yyyy}{mm}{dd}-{seq:4}", config.ResetDaily, "Europe/Berlin"), utc(2026, 6, 30, 22, 0),
			"20260630", "20260701", "PL20260630-0001", "PL20260701-0001"},
		{templated("PL{yyyy}{mm}{dd}-{seq:4}", config.ResetDaily, "Europe/Berlin"), utc(2026, 12, 2, 23, 0),
			"20261202", "20261203", "PL20261202-0001", "PL20261203-0001"},
		{templated("PO-{seq:8}", config.ResetNever, "Asia/Shanghai"), utc(2026, 12, 31, 16, 0), "", "", "PO-00000001", "PO-00000001"},
	} {
		s, err := Compile(c.n)
		if err != nil {
			t.Fatal(err)
		}
		if got := code(Check(context.Background(), c.n)); got != "OK" || s.Reset() != c.n.Reset {
			t.Errorf("%+v: %s, reset %s", c.n, got, s.Reset())
		}
		if a, b := s.Period(last(c.at)), s.Period(c.at); a != c.before || b != c.period {
			t.Errorf("%+v: periods %q and %q", c.n, a, b)
		}
		for at, want := range map[time.Time]string{last(c.at): c.numberBefore, c.at: c.number} {
			counter := &polnumbering.Counter{DocumentType: c.n.DocumentType, Period: s.Period(at)}
			if number, err := issue(t, c.n, counter, at); err != nil || number != want {
				t.Errorf("%+v at %s: %s, %v; want %s", c.n, at, number, err, want)
			}
		}
	}
	if _, err := Compile(prefixed("QT-", 5, "Nowhere/City")); err == nil {
		t.Fatal("an unknown time zone has no period")
	}
}

// What a template adds: base 36 and the check digit, each formed by the library. The check digits
// are known vectors: Luhn 7992739871 -> 3; GS1 mod 10 of GTIN-13 629104150021 -> 3; mod 11 with
// weights 2 to 7 of 0006 is 6*2 = 12, 11 - 12 mod 11 = 10, written X.
func TestTemplateNumbers(t *testing.T) {
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		template, check string
		last            int64
		want            string
	}{
		{"SC-{yy}-{seq36:4}", "", 0, "SC-26-0001"},
		{"SC-{yy}-{seq36:4}", "", 35, "SC-26-0010"},
		{"SC-{yy}-{seq36:4}", "", 46654, "SC-26-0ZZZ"},
		{"SC-{yy}-{seq36:4}", "", 1679614, "SC-26-ZZZZ"},
		{"SC-{yy}-{seq36:4}", "", 1679615, "SEQUENCE_EXHAUSTED /args/sequence"},
		{"{seq:10}{check}", "luhn", 7992739870, "79927398713"},
		{"{seq:12}{check}", "mod10", 629104150020, "6291041500213"},
		{"{seq:4}{check}", "mod11", 5, "0006X"},
		// By hand over the digits 20261200042: Luhn doubles from the right, 4+4+0+0+0+2+2+6+4+0+4 = 26 -> 4;
		// GS1 weighs 3 and 1 from the right, 6+4+0+0+0+2+3+6+6+0+6 = 33 -> 7.
		{"INV-{yyyy}{mm}-{seq:5}-{check}", "luhn", 41, "INV-202612-00042-4"},
		{"INV-{yyyy}{mm}-{seq:5}-{check}", "mod10", 41, "INV-202612-00042-7"},
		{"INV-{yyyy}{mm}-{seq:5}-{check}", "mod10", 99999, "SEQUENCE_EXHAUSTED /args/sequence"},
	} {
		n := templated(c.template, "", "UTC")
		n.CheckAlgorithm = c.check
		s, err := Compile(n)
		if err != nil {
			t.Fatal(c.template, err)
		}
		n.Reset = s.Reset()
		if got := code(Check(context.Background(), n)); got != "OK" {
			t.Errorf("%s: %s", c.template, got)
		}
		counter := &polnumbering.Counter{DocumentType: n.DocumentType, Period: s.Period(at), Last: c.last}
		number, err := issue(t, n, counter, at)
		if err != nil {
			number = code(err)
		}
		if number != c.want {
			t.Errorf("%s after %d: %s, want %s", c.template, c.last, number, c.want)
		}
	}
}

// Check is the library's part of judging a sequence being saved.
func TestCheckAsksTheLibrary(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		n    *config.NumberSequence
		want string
	}{
		{templated("STMT-{yyyy}{mm}-{seq:5}", config.ResetMonthly, "UTC"), "OK"},
		// The reset is the library's reading of the template, not the sequence's wish.
		{templated("STMT-{yyyy}{mm}-{seq:5}", config.ResetAnnual, "UTC"), "INVALID_KNOWN_VALUE /args/data/reset"},
		{templated("STMT-{yyyy}-{seq:5}", config.ResetMonthly, "UTC"), "INVALID_KNOWN_VALUE /args/data/reset"},
		{templated("STMT-{seq:5}", config.ResetAnnual, "UTC"), "INVALID_KNOWN_VALUE /args/data/reset"},
		{templated("STMT-{yyyy}{mm}{dd}-{seq:5}", config.ResetDaily, "UTC"), "OK"},
		// 64 characters are a document number, 65 are not.
		{templated(strings.Repeat("A", 46)+"-{yyyy}-{seq:12}", config.ResetAnnual, "UTC"), "OK"},
		{templated(strings.Repeat("A", 47)+"-{yyyy}-{seq:12}", config.ResetAnnual, "UTC"), "TEMPLATE_INVALID /args/data/template"},
		// What the library itself refuses (domain/config refuses these earlier, by name).
		{templated("STMT-{yyyy}-{seq:5}-{nonsense}", config.ResetAnnual, "UTC"), "TEMPLATE_INVALID /args/data/template"},
		{&config.NumberSequence{DocumentType: "invoice", Reset: config.ResetAnnual, TimeZone: "UTC", Template: "{yyyy}{seq:5}{check}",
			CheckAlgorithm: "crc32"}, "TEMPLATE_INVALID /args/data/template"},
	} {
		if got := code(Check(ctx, c.n)); got != c.want {
			t.Errorf("%s: %s, want %s", c.n.Template, got, c.want)
		}
	}
}

// Every template domain/config admits is one the library accepts, and POL's capacity is exactly
// the width the library renders: the last value fits, one more would be a digit longer.
func TestCapacityIsTheWidthTheLibraryRenders(t *testing.T) {
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	for _, template := range []string{"QT-{yyyy}-{seq:4}", "QT-{yyyy}-{seq:12}", "S{yy}{mm}{dd}{seq36:4}", "S{yyyy}Q{q}-{seq36:12}",
		"PO-{seq:8}", "PO-{seq36:11}"} {
		n := templated(template, "", "UTC")
		if err := config.Validate("seq", config.Content{Kind: config.KindNumberSequence, ValidFrom: at, NumberSequence: n}); err != nil {
			t.Fatal(template, err)
		}
		s, err := Compile(n)
		if err != nil {
			t.Fatal(template, err)
		}
		render := func(value int64) string {
			number, err := s.assign(context.Background(), scope, at, func(context.Context, string) (int64, error) { return value, nil })
			if err != nil {
				t.Fatal(template, err)
			}
			return number
		}
		first, last, beyond := render(1), render(s.Capacity()), render(s.Capacity()+1)
		if len(last) != len(first) || len(beyond) != len(first)+1 {
			t.Errorf("%s: %s, %s, %s", template, first, last, beyond)
		}
	}
}

// The positions domain/config compares two formats by (which characters a number can hold where)
// are those of the numbers the library forms: every number of every admitted token, at the first
// and last value and across the calendar, is a text its sequence CanForm, and not one a sequence
// of another width or literal can.
func TestTheLibrarysNumbersAreTheTextsOfTheirFormat(t *testing.T) {
	sequences := []*config.NumberSequence{prefixed("QT-", 5, "UTC"), prefixed("ABCDEFGHIJKLMNO-", 12, "UTC")}
	for template, check := range map[string]string{
		"STMT-{yyyy}{mm}-{seq:5}": "", "Q{yy}{q}-{seq:4}": "", "PL{yyyy}{mm}{dd}-{seq:4}": "", "PO-{seq:8}": "", "SC-{yy}-{seq36:4}": "",
		"S{yyyy}Q{q}-{seq36:12}": "", "INV-{yyyy}{mm}-{seq:5}-{check}": "luhn", "{seq:10}{check}": "mod10", "{yy}{mm}{dd}{seq:4}{check}": "mod11",
	} {
		n := templated(template, "", "UTC")
		n.CheckAlgorithm = check
		sequences = append(sequences, n)
	}
	instants := []time.Time{time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 31, 23, 59, 59, 0, time.UTC),
		time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC), time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC),
		time.Date(2027, 12, 31, 23, 59, 59, 0, time.UTC), time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)}
	other := templated("QT-{yyyy}-{seq:6}", "", "UTC")
	formed, withX := 0, false
	for _, n := range sequences {
		s, err := Compile(n)
		if err != nil {
			t.Fatal(n.Template, err)
		}
		values := []int64{1, 2, 6, 9, 10, 35, 36, 99, 4242, s.Capacity() / 7, s.Capacity() - 1, s.Capacity()}
		for _, at := range instants {
			for _, value := range values {
				number, err := s.Number(context.Background(), scope, at, func(context.Context, string) (int64, error) { return value, nil })
				if err != nil {
					t.Fatal(n.Template, value, err)
				}
				formed++
				withX = withX || strings.HasSuffix(number, "X")
				if !n.CanForm(number) {
					t.Errorf("%s%s forms %s, which is not a text of its format", n.Prefix, n.Template, number)
				}
				if other.CanForm(number) {
					t.Errorf("%s is a text of %s", number, other.Template)
				}
			}
		}
	}
	if formed != 11*7*12 || !withX {
		t.Fatalf("%d numbers formed, a mod 11 X among them: %v", formed, withX)
	}
}

// What Take answers is what Number answers: a rejection as it is, and a database error still
// recognisable, since the command ledger retries a unique violation (two first numbers of a period).
func TestTakeErrorsPassThroughTheLibrary(t *testing.T) {
	s, err := Compile(prefixed("QT-", 5, "UTC"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	rejection := kernel.RejectAs(polnumbering.CodeSequenceExhausted, kernel.CategoryInvalid, "/args/sequence", "")
	_, err = s.Number(context.Background(), scope, at, func(context.Context, string) (int64, error) { return 0, rejection })
	if err != rejection { //nolint:errorlint // the rejection itself, not a wrapper around it
		t.Fatalf("%#v", err)
	}
	_, err = s.Number(context.Background(), scope, at, func(context.Context, string) (int64, error) {
		return 0, &pgconn.PgError{Code: "23505"}
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("%v", err)
	}
	if _, err = (allocator{documentType: "quote"}).Next(context.Background(), numbering.SequenceKey{Scope: "t/c", DocType: "invoice"}); err == nil {
		t.Fatal("a value for another document type")
	}
}

// What the library (v0.1.0-rc.1) leaves to POL, pinned so that a new library version that changes
// one of these fails here and the rule POL keeps for it is looked at again.
func TestWhatTheLibraryLeavesToPOL(t *testing.T) {
	at := func(y int, m time.Month) time.Time { return time.Date(y, m, 15, 0, 0, 0, 0, time.UTC) }
	render := func(template string, in numbering.RenderInput) string {
		tmpl, err := numbering.Parse(template)
		if err != nil {
			t.Fatal(template, err)
		}
		out, err := tmpl.Render(in)
		if err != nil {
			t.Fatal(template, err)
		}
		return out
	}
	// A fiscal year from April: April 2026 and January 2027 are both FY2026, and the library keys
	// their counters by the calendar years 2026 and 2027, so both are FY2026-0001. POL refuses
	// {fy} and {fyyy} (reported to the library's owners; not worked around).
	fiscal, err := numbering.Parse("{fyyy}-{seq:4}")
	if err != nil {
		t.Fatal(err)
	}
	a := render("{fyyy}-{seq:4}", numbering.RenderInput{Seq: 1, At: at(2026, 4), FiscalYearStartMonth: 4})
	b := render("{fyyy}-{seq:4}", numbering.RenderInput{Seq: 1, At: at(2027, 1), FiscalYearStartMonth: 4})
	if a != "FY2026-0001" || b != a || fiscal.PeriodKey(at(2026, 4)) != "2026" || fiscal.PeriodKey(at(2027, 1)) != "2027" {
		t.Errorf("fiscal year: %s and %s under %s and %s", a, b, fiscal.PeriodKey(at(2026, 4)), fiscal.PeriodKey(at(2027, 1)))
	}
	// A counter beyond its token is rendered wider: POL's capacity and SEQUENCE_EXHAUSTED.
	if got := render("QT-{seq:4}", numbering.RenderInput{Seq: 10000, At: at(2026, 4)}); got != "QT-10000" {
		t.Error(got)
	}
	// Braces that are no token are literal text: POL admits only upper-case letters, digits and hyphens.
	if got := render("QT-{YYYY}-{seq:4}", numbering.RenderInput{Seq: 1, At: at(2026, 4)}); got != "QT-{YYYY}-0001" {
		t.Error(got)
	}
	// A period the template does not render: the first number of January is the same every year.
	monthly, _ := numbering.Parse("QT-{mm}-{seq:4}")
	a = render("QT-{mm}-{seq:4}", numbering.RenderInput{Seq: 1, At: at(2026, 1)})
	b = render("QT-{mm}-{seq:4}", numbering.RenderInput{Seq: 1, At: at(2027, 1)})
	if a != b || monthly.PeriodKey(at(2026, 1)) == monthly.PeriodKey(at(2027, 1)) {
		t.Errorf("month without a year: %s and %s", a, b)
	}
	// {check} without an algorithm renders nothing, and a check digit reads decimal digits only, so
	// it does not see a base-36 counter: 00A1 and 00B1 have the same check digit.
	if got := render("QT-{seq:4}-{check}", numbering.RenderInput{Seq: 1, At: at(2026, 4)}); got != "QT-0001-" {
		t.Error(got)
	}
	a = render("{seq36:4}{check}", numbering.RenderInput{Seq: 10*36 + 1, At: at(2026, 4), CheckAlgo: numbering.CheckLuhn})
	b = render("{seq36:4}{check}", numbering.RenderInput{Seq: 11*36 + 1, At: at(2026, 4), CheckAlgo: numbering.CheckLuhn})
	if a[:4] != "00A1" || b[:4] != "00B1" || a[4:] != b[4:] {
		t.Errorf("base 36 check: %s and %s", a, b)
	}
	// The library reads the date from the instant it is given and defaults to UTC: POL hands it the
	// instant in the sequence's time zone.
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	newYear := time.Date(2026, 12, 31, 16, 30, 0, 0, time.UTC)
	yearly, _ := numbering.Parse("QT-{yyyy}-{seq:4}")
	if yearly.PeriodKey(newYear) != "2026" || yearly.PeriodKey(newYear.In(shanghai)) != "2027" {
		t.Error("the period is not read in the location of the instant")
	}
}

// NextPeriod is where the library turns to another period, found by asking the library: the first
// instant, to the microsecond, whose period is not the period of the instant given. Year, quarter,
// month and day, in zones ahead of and behind UTC and across both daylight saving changes (a day of
// 23 and of 25 hours); a sequence that never resets has no next period.
func TestNextPeriodIsWhereTheLibraryTurns(t *testing.T) {
	utc := func(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, time.UTC) }
	for _, c := range []struct {
		n        *config.NumberSequence
		at, want time.Time
		period   string
	}{
		{prefixed("QT-", 5, "Asia/Shanghai"), utc(2026, 12, 2, 4, 0), utc(2026, 12, 31, 16, 0), "2027"},
		{prefixed("QT-", 5, "Asia/Shanghai"), utc(2026, 12, 31, 16, 0), utc(2027, 12, 31, 16, 0), "2028"},
		{prefixed("QT-", 5, "America/Los_Angeles"), utc(2026, 1, 1, 7, 59), utc(2026, 1, 1, 8, 0), "2026"},
		{templated("STMT-{yyyy}{mm}-{seq:5}", config.ResetMonthly, "Asia/Shanghai"), utc(2026, 12, 2, 4, 0), utc(2026, 12, 31, 16, 0), "202701"},
		{templated("STMT-{yyyy}{mm}-{seq:5}", config.ResetMonthly, "UTC"), utc(2028, 2, 10, 0, 0), utc(2028, 3, 1, 0, 0), "202803"},
		{templated("Q{yy}{q}-{seq:4}", config.ResetQuarterly, "America/Los_Angeles"), utc(2026, 7, 4, 0, 0), utc(2026, 10, 1, 7, 0), "2026Q4"},
		{templated("PL{yyyy}{mm}{dd}-{seq:4}", config.ResetDaily, "Europe/Berlin"), utc(2026, 3, 28, 23, 0), utc(2026, 3, 29, 22, 0), "20260330"},   // 23 hours
		{templated("PL{yyyy}{mm}{dd}-{seq:4}", config.ResetDaily, "Europe/Berlin"), utc(2026, 10, 24, 22, 0), utc(2026, 10, 25, 23, 0), "20261026"}, // 25 hours
		{templated("PL{yyyy}{mm}{dd}-{seq:4}", config.ResetDaily, "Asia/Shanghai"), utc(2026, 12, 2, 15, 59), utc(2026, 12, 2, 16, 0), "20261203"},
	} {
		s, err := Compile(c.n)
		if err != nil {
			t.Fatal(err)
		}
		begins, ok := s.NextPeriod(c.at.Add(123 * time.Microsecond))
		if !ok || !begins.Equal(c.want) || s.Period(begins) != c.period {
			t.Errorf("%s%s after %s: %s (%v), period %s; want %s, %s", c.n.Prefix, c.n.Template, c.at, begins, ok, s.Period(begins), c.want, c.period)
		}
		if s.Period(begins.Add(-time.Microsecond)) != s.Period(c.at) || s.Period(begins) == s.Period(c.at) {
			t.Errorf("%s%s: %s is not the first instant of another period", c.n.Prefix, c.n.Template, begins)
		}
	}
	never, err := Compile(templated("PO-{seq:8}", config.ResetNever, "Asia/Shanghai"))
	if err != nil {
		t.Fatal(err)
	}
	if begins, ok := never.NextPeriod(utc(2026, 12, 2, 4, 0)); ok {
		t.Fatalf("a sequence that never resets turns at %s", begins)
	}
}
