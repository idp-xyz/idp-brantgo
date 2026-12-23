package bankstatement

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// States of a line (SM-STL-BANK-LINE): open, matched with fund records or set aside, and open again when that is taken
// back; discarded with its statement.
const (
	LineOpen      = "open"
	LineMatched   = "matched"
	LineSetAside  = "set_aside"
	LineDiscarded = "discarded"
)

// Decisions on a line. Reopened takes a match or a setting aside back for a reason; Released is the match that ended
// because one of its fund records was reversed.
const (
	DecisionMatched  = "matched"
	DecisionSetAside = "set_aside"
	DecisionReopened = "reopened"
	DecisionReleased = "released"
)

// Why a line is set aside: no fund record is to be made of it.
const (
	CategoryBankCharge  = "bank_charge"
	CategoryInterest    = "interest"
	CategoryOwnTransfer = "own_transfer" // between two accounts of the company
	CategoryOther       = "other"
)

// Sides of a fund record: on its own bank account, and for a conversion the account the sold currency left.
const (
	SideAccount = "account"
	SideSold    = "sold"
)

// Movement is what a fund record moved on one bank account. TakenBy is the line it is matched with already, "" for none.
type Movement struct {
	FundRecordID string
	Side         string
	AccountID    string
	Direction    string
	Amount       kernel.Money
	Reversed     bool
	TakenBy      string
}

// Movements are the movements of f on the company's bank accounts: one, or for a conversion two; source is the fund record
// a conversion sold from, nil for another kind.
func Movements(f, source *fr.FundRecord) []Movement {
	m := []Movement{{FundRecordID: f.ID, Side: SideAccount, AccountID: f.BankAccountID, Direction: f.Direction, Amount: f.Received,
		Reversed: f.Reversed()}}
	if f.FX != nil && source != nil {
		m = append(m, Movement{FundRecordID: f.ID, Side: SideSold, AccountID: source.BankAccountID, Direction: fr.Out, Amount: f.FX.Sold,
			Reversed: f.Reversed()})
	}
	return m
}

// Decision is what a person decided on a line, which it brought to Version. By.Reason is the note or the reason.
type Decision struct {
	Version      int64
	Kind         string
	Category     string
	Records      []Movement // matched
	FundRecordID string     // released: the fund record that was reversed
	By           fr.Act
}

func (l *Line) decide(state string, d Decision) Decision {
	l.State, l.Version = state, l.Version+1
	d.Version = l.Version
	return d
}

func (l *Line) open(path string) error {
	switch l.State {
	case LineOpen:
		return nil
	case LineDiscarded:
		return state(path, "The statement is discarded")
	}
	return state(path, "Line "+strconv.Itoa(l.No)+" is "+strings.ReplaceAll(l.State, "_", " ")+": open it again first")
}

// Match ends the open line of statement s in fund records, each with its movement on the statement's account: they stand,
// go the line's way, belong to no other line and add up to the line exactly.
func (l *Line) Match(s *Statement, records []Movement, by fr.Act) (Decision, error) {
	if err := l.open("/args/line"); err != nil {
		return Decision{}, err
	}
	total := l.Amount.Neg()
	for i, m := range records {
		if err := l.takes(s, m, "/args/fund_record_ids/"+strconv.Itoa(i)); err != nil {
			return Decision{}, err
		}
		total = sum(total, m.Amount)
	}
	if !total.IsZero() {
		return Decision{}, Reject(CodeLineMismatch, "/args/fund_record_ids", "The fund records add up to "+sum(total, l.Amount).String()+
			", line "+strconv.Itoa(l.No)+" is "+l.Amount.String())
	}
	return l.decide(LineMatched, Decision{Kind: DecisionMatched, Records: records, By: by}), nil
}

func (l *Line) takes(s *Statement, m Movement, path string) error {
	switch {
	case m.AccountID != s.AccountID:
		return Reject(CodeLineMismatch, path, m.FundRecordID+" moved no money on this bank account")
	case m.Reversed:
		return state(path, m.FundRecordID+" is reversed")
	case m.TakenBy != "":
		return state(path, m.FundRecordID+" is matched with "+m.TakenBy)
	case m.Direction != l.Direction:
		return Reject(CodeLineMismatch, path, m.FundRecordID+" is money "+m.Direction+", line "+strconv.Itoa(l.No)+" is money "+l.Direction)
	case m.Amount.Currency() != s.Currency:
		return Reject(CodeLineMismatch, path, m.FundRecordID+" is in "+m.Amount.Currency().Code()+", the statement in "+s.Currency.Code())
	}
	return nil
}

// On returns the movement of a fund record on the account of statement s, going the line's way if one does: a record that
// moved nothing there gives its first, which Match refuses.
func (l *Line) On(s *Statement, movements []Movement) Movement {
	best := movements[0]
	for _, m := range movements {
		if m.AccountID == s.AccountID && (best.AccountID != s.AccountID || m.Direction == l.Direction) {
			best = m
		}
	}
	return best
}

// Record ends the open line in the fund record that fund.record makes from it: what the record states is what the line
// says. valued is the record's value date, reference its bank reference.
func (l *Line) Record(s *Statement, m Movement, valued time.Time, reference string, by fr.Act) (Decision, error) {
	const at = "/args/statement_line"
	if err := l.open(at); err != nil {
		return Decision{}, err
	}
	no := "Line " + strconv.Itoa(l.No)
	mismatch := func(path, reason string) (Decision, error) {
		return Decision{}, Reject(CodeLineMismatch, path, no+reason)
	}
	switch {
	case m.AccountID != s.AccountID:
		return mismatch("/args/bank_account", " is of another bank account: "+s.AccountID)
	case m.Direction != l.Direction:
		return mismatch(at, " is money "+l.Direction+", the record is money "+m.Direction)
	case m.Amount.Currency() != s.Currency:
		return mismatch("/args/currency", " is in "+s.Currency.Code())
	case !m.Amount.Equal(l.Amount):
		return mismatch("/args/received_amount", " is "+l.Amount.String())
	case !s.Day(valued).Equal(l.Value):
		return mismatch("/args/value_date", " has the value date "+l.Value.Format(time.DateOnly))
	}
	if want := l.RecordReference(); want != "" && want != reference {
		return mismatch("/args/bank_reference", " has the bank reference "+want)
	}
	return l.decide(LineMatched, Decision{Kind: DecisionMatched, Records: []Movement{m}, By: by}), nil
}

// Recordable is the form of a bank reference a fund record takes (package api states the same).
var Recordable = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,63}$`)

// RecordReference is the bank reference a fund record made from the line has: the bank's own, without one the owner's, its
// spaces left out; "" when the line has none or one a fund record cannot take, and the recorder states it.
func (l *Line) RecordReference() string {
	r := l.BankReference
	if r == "" {
		r = l.OwnerReference
	}
	if r = strings.Join(strings.Fields(r), ""); Recordable.MatchString(r) {
		return r
	}
	return ""
}

// SetAside ends the open line without a fund record, for the category and the note in by.Reason.
func (l *Line) SetAside(category string, by fr.Act) (Decision, error) {
	if err := l.open("/args/line"); err != nil {
		return Decision{}, err
	}
	return l.decide(LineSetAside, Decision{Kind: DecisionSetAside, Category: category, By: by}), nil
}

// Reopen takes back what ended the line, for the reason in by.Reason. The fund records it was matched with are free.
func (l *Line) Reopen(by fr.Act) (Decision, error) {
	switch l.State {
	case LineMatched, LineSetAside:
		return l.decide(LineOpen, Decision{Kind: DecisionReopened, By: by}), nil
	case LineDiscarded:
		return Decision{}, state("/args/line", "The statement is discarded")
	}
	return Decision{}, state("/args/line", "Line "+strconv.Itoa(l.No)+" is open")
}

// Release opens a matched line again because its fund record fundRecordID is reversed. The other fund records it was
// matched with no longer add up to it: they are free too.
func (l *Line) Release(fundRecordID string, by fr.Act) Decision {
	return l.decide(LineOpen, Decision{Kind: DecisionReleased, FundRecordID: fundRecordID, By: by})
}

// Why a fund record is proposed for a line.
const (
	ProposedByReference = "bank_reference"
	ProposedByAmount    = "amount"
)

const (
	// ProposalDays is how far the value date of a fund record of the same amount may be from the line's.
	ProposalDays = 5
	maxProposals = 5
)

// Proposal is a fund record that may have recorded a line. Nothing is matched without a person.
type Proposal struct {
	FundRecordID string
	Basis        string
	Amount       kernel.Money
	ValueDate    time.Time // the day in the company's time zone
	Reference    string
}

// Propose orders what may have recorded the line, at most five: the fund records with its bank reference first, then those
// of its amount valued within ProposalDays, the nearest first. candidates are standing fund records on the account that go
// the line's way and belong to no line.
func (l *Line) Propose(candidates []Proposal) []Proposal {
	var out []Proposal
	reference := l.RecordReference()
	away := func(p Proposal) time.Duration { return p.ValueDate.Sub(l.Value).Abs() }
	for _, p := range candidates {
		switch {
		case reference != "" && p.Reference == reference:
			p.Basis = ProposedByReference
		case p.Amount.Equal(l.Amount) && away(p) <= ProposalDays*24*time.Hour:
			p.Basis = ProposedByAmount
		default:
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Basis == ProposedByReference) != (b.Basis == ProposedByReference) {
			return a.Basis == ProposedByReference
		}
		if away(a) != away(b) {
			return away(a) < away(b)
		}
		return a.FundRecordID < b.FundRecordID
	})
	return out[:min(len(out), maxProposals)]
}
