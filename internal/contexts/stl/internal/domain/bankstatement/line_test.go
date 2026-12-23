package bankstatement

import (
	"strings"
	"testing"
	"time"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func openLine(t *testing.T, amount, reference string) (*Statement, *Line) {
	t.Helper()
	s, err := New(Import{ID: "s.1", Stated: stated("0", amount, moved(amount, reference)), Account: account, Zone: time.FixedZone("CST", 8*3600)})
	if err != nil {
		t.Fatal(refusal(err))
	}
	return s, &s.Lines[0]
}

func record(id string, minor int64, edit ...func(*Movement)) Movement {
	m := Movement{FundRecordID: id, Side: SideAccount, AccountID: "bank.usd", Direction: fr.In, Amount: usdOf(minor)}
	for _, e := range edit {
		e(&m)
	}
	return m
}

// A line ends matched, set aside, or stays open, and each way back is a decision of its own (SM-STL-BANK-LINE).
func TestALineEndsInOneOfThreeWays(t *testing.T) {
	by := fr.Act{Reason: "why"}
	s, l := openLine(t, "10", "A")
	d, err := l.Match(s, []Movement{record("f.1", 400), record("f.2", 600)}, by)
	if err != nil || l.State != LineMatched || l.Version != 2 || d.Version != 2 || d.Kind != DecisionMatched || len(d.Records) != 2 {
		t.Fatalf("%+v %+v %v", l, d, err)
	}
	if _, err = l.SetAside(CategoryOther, by); refusal(err) != "INVALID_STATE /args/line Line 1 is matched: open it again first" {
		t.Error(refusal(err))
	}
	if d, err = l.Reopen(by); err != nil || l.State != LineOpen || d.Version != 3 || d.Kind != DecisionReopened {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err = l.Reopen(by); refusal(err) != "INVALID_STATE /args/line Line 1 is open" {
		t.Error(refusal(err))
	}
	if d, err = l.SetAside(CategoryBankCharge, by); err != nil || l.State != LineSetAside || d.Category != CategoryBankCharge || d.By.Reason != "why" {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err = l.Match(s, []Movement{record("f.1", 1000)}, by); refusal(err) != "INVALID_STATE /args/line Line 1 is set aside: open it again first" {
		t.Error(refusal(err))
	}
	if _, err = l.Reopen(by); err != nil {
		t.Fatal(refusal(err))
	}
	if _, err = l.Match(s, []Movement{record("f.1", 1000)}, by); err != nil {
		t.Fatal(refusal(err))
	}
	if d = l.Release("f.1", by); l.State != LineOpen || l.Version != 7 || d.Kind != DecisionReleased || d.FundRecordID != "f.1" {
		t.Fatalf("%+v %+v", l, d)
	}
	l.State = LineDiscarded
	for _, act := range []func() (Decision, error){func() (Decision, error) { return l.Match(s, nil, by) },
		func() (Decision, error) { return l.SetAside(CategoryOther, by) }, func() (Decision, error) { return l.Reopen(by) }} {
		if _, err = act(); refusal(err) != "INVALID_STATE /args/line The statement is discarded" {
			t.Error(refusal(err))
		}
	}
}

func TestMatchTakesWhatAddsUp(t *testing.T) {
	for name, c := range map[string]struct {
		records []Movement
		want    string
	}{
		"a cent short": {[]Movement{record("f.1", 999)}, "BANK_LINE_MISMATCH /args/fund_record_ids The fund records add up to 9.99 USD, line 1 is 10.00 USD"},
		"another account": {[]Movement{record("f.1", 1000, func(m *Movement) { m.AccountID = "bank.eur" })},
			"BANK_LINE_MISMATCH /args/fund_record_ids/0 f.1 moved no money on this bank account"},
		"reversed": {[]Movement{record("f.1", 400), record("f.2", 600, func(m *Movement) { m.Reversed = true })},
			"INVALID_STATE /args/fund_record_ids/1 f.2 is reversed"},
		"taken": {[]Movement{record("f.1", 1000, func(m *Movement) { m.TakenBy = "line 4 of statement s.0" })},
			"INVALID_STATE /args/fund_record_ids/0 f.1 is matched with line 4 of statement s.0"},
		"the other way": {[]Movement{record("f.1", 1000, func(m *Movement) { m.Direction = fr.Out })},
			"BANK_LINE_MISMATCH /args/fund_record_ids/0 f.1 is money out, line 1 is money in"},
		"another currency": {[]Movement{record("f.1", 1000, func(m *Movement) { m.Amount, _ = kernel.NewMoney(cny, 1000) })},
			"BANK_LINE_MISMATCH /args/fund_record_ids/0 f.1 is in CNY, the statement in USD"},
	} {
		s, l := openLine(t, "10", "A")
		if _, err := l.Match(s, c.records, fr.Act{}); refusal(err) != c.want || l.State != LineOpen || l.Version != 1 {
			t.Errorf("%s: %s", name, refusal(err))
		}
	}
}

// A conversion moves money on two accounts, and each side has its line: what was bought came in on the conversion's
// account, what was sold went out of the account of the receipt it sold from.
func TestAConversionHasALineForEachSide(t *testing.T) {
	cnyMoney, _ := kernel.NewMoney(cny, 550000)
	source := &fr.FundRecord{ID: "f.usd", BankAccountID: "bank.usd", Direction: fr.In, Received: usdOf(100000)}
	conversion := &fr.FundRecord{ID: "fx.1", Kind: fr.KindFXConversion, BankAccountID: "bank.cny", Direction: fr.In, Received: cnyMoney, FX: &fr.FX{Sold: usdOf(80000)}}
	moves := Movements(conversion, source)
	if len(moves) != 2 || moves[0].AccountID != "bank.cny" || moves[0].Direction != fr.In || moves[1].AccountID != "bank.usd" ||
		moves[1].Direction != fr.Out || moves[1].Side != SideSold || !moves[1].Amount.Equal(usdOf(80000)) {
		t.Fatalf("%+v", moves)
	}
	s, l := openLine(t, "-800", "A")
	if m := l.On(s, moves); m.Side != SideSold {
		t.Errorf("the line of the sold side is given %+v", m)
	}
	if _, err := l.Match(s, []Movement{l.On(s, moves)}, fr.Act{}); err != nil {
		t.Error(refusal(err))
	}
	s, l = openLine(t, "-800", "A")
	if _, err := l.Match(s, []Movement{l.On(s, Movements(source, nil))}, fr.Act{}); !strings.Contains(refusal(err), "f.usd is money in, line 1 is money out") {
		t.Error(refusal(err))
	}
}

// fund.record from a line states what the line says (rule 5 of the unit).
func TestRecordFromALine(t *testing.T) {
	const noon = "2026-11-03T12:00:00+08:00"
	for name, c := range map[string]struct {
		m         Movement
		valued    string
		reference string
		want      string
	}{
		"all the line's":     {record("f.1", 1000), noon, "FT1", "OK"},
		"the company's day":  {record("f.1", 1000), "2026-11-02T16:00:00Z", "FT1", "OK"},
		"another account":    {record("f.1", 1000, func(m *Movement) { m.AccountID = "bank.eur" }), noon, "FT1", "BANK_LINE_MISMATCH /args/bank_account Line 1 is of another bank account: bank.usd"},
		"money out":          {record("f.1", 1000, func(m *Movement) { m.Direction = fr.Out }), noon, "FT1", "BANK_LINE_MISMATCH /args/statement_line Line 1 is money in, the record is money out"},
		"another currency":   {record("f.1", 1000, func(m *Movement) { m.Amount, _ = kernel.NewMoney(cny, 1000) }), noon, "FT1", "BANK_LINE_MISMATCH /args/currency Line 1 is in USD"},
		"another amount":     {record("f.1", 990), noon, "FT1", "BANK_LINE_MISMATCH /args/received_amount Line 1 is 10.00 USD"},
		"another value date": {record("f.1", 1000), "2026-11-03T16:00:00Z", "FT1", "BANK_LINE_MISMATCH /args/value_date Line 1 has the value date 2026-11-03"},
		"another reference":  {record("f.1", 1000), noon, "FT 1", "BANK_LINE_MISMATCH /args/bank_reference Line 1 has the bank reference FT1"},
	} {
		s, l := openLine(t, "10", "FT 1")
		valued, _ := time.Parse(time.RFC3339, c.valued)
		_, err := l.Record(s, c.m, valued, c.reference, fr.Act{})
		if refusal(err) != c.want || (err == nil) != (l.State == LineMatched) {
			t.Errorf("%s: %s", name, refusal(err))
		}
	}
	for _, c := range []struct{ bank, owner, want string }{
		{"FT 1", "INV-1", "FT1"}, {"", "INV 1", "INV1"}, {"", "", ""}, {"流水1", "INV-1", ""}, {"/ACC", "", ""},
	} {
		l := Line{BankReference: c.bank, OwnerReference: c.owner}
		if got := l.RecordReference(); got != c.want {
			t.Errorf("%+v: a record's reference is %q, want %q", c, got, c.want)
		}
	}
	s, l := openLine(t, "10", "")
	if _, err := l.Record(s, record("f.1", 1000), on("2026-11-03"), "BY-HAND-1", fr.Act{}); err != nil {
		t.Error(refusal(err))
	}
}

// The bank's reference first, then the amount within five days, the nearest first; at most five.
func TestPropose(t *testing.T) {
	_, l := openLine(t, "10", "FT1")
	of := func(id, reference, day string, minor int64) Proposal {
		return Proposal{FundRecordID: id, Reference: reference, ValueDate: on(day), Amount: usdOf(minor)}
	}
	got := l.Propose([]Proposal{of("f.far", "X", "2026-11-09", 1000), of("f.near", "X", "2026-11-04", 1000), of("f.edge", "X", "2026-10-29", 1000),
		of("f.other", "X", "2026-11-03", 999), of("f.named", "FT1", "2026-08-01", 999), of("f.same", "X", "2026-11-03", 1000)})
	var s []string
	for _, p := range got {
		s = append(s, p.FundRecordID+":"+p.Basis)
	}
	if want := "f.named:bank_reference f.same:amount f.near:amount f.edge:amount"; strings.Join(s, " ") != want {
		t.Errorf("%v, want %s", s, want)
	}
	many := make([]Proposal, 9)
	for i := range many {
		many[i] = of("f."+string(rune('a'+i)), "X", "2026-11-03", 1000)
	}
	if got = l.Propose(many); len(got) != 5 || got[0].FundRecordID != "f.a" {
		t.Errorf("%+v", got)
	}
	if ProposalDays*24*time.Hour != 120*time.Hour {
		t.Error("five days")
	}
}
