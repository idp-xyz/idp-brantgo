// Package insurance holds the rules of short-term export credit insurance (tactical model STL-AGG-CreditInsurancePolicy,
// STL-AGG-InsuredBuyerLimit, STL-AGG-InsuranceDeclaration, SM-STL-INSURANCE-DECLARATION; STL-INV-024, STL-INV-025; WBS
// S8-01): what a policy and the insurer's limit for a buyer under it say at an instant, when a credit limit may rest on a
// buyer limit, and until when a shipment that left under one is declared.
//
// A policy and a buyer limit are each numbered entries that are only added: the terms, or the insurer's end of them, from
// an instant on. The entry that applies at an instant is the latest one whose instant has come. New terms take effect
// neither before they are recorded nor before they are valid; the insurer may have ended terms earlier than it is
// recorded. New terms after an end put the policy or the limit back in force.
//
// Whether goods may leave is judged where they leave, in PostgreSQL (CreditInsuranceGuard v2,
// migrations/stl/000018_stl_credit_insurance.sql and 000021_stl_credit_insurance_guard_v2.sql).
//
// NOT VERIFIED: no insurer and no policy wording has confirmed these rules.
package insurance

import (
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Where a policy or a buyer limit stands at an instant.
const (
	StateNotYetValid = "not_yet_valid"
	StateInForce     = "in_force"
	StateExpired     = "expired"
	StateEnded       = "ended"
)

// Entry is one entry of a policy or a buyer limit, applying from From on: the terms T, valid until Until, or the insurer's
// end of the terms before it (Terms nil). By.Reason says why an entry after the first was made.
type Entry[T any] struct {
	Version     int64
	From        time.Time
	ValidFrom   time.Time
	Until       time.Time
	Terms       *T
	EvidenceIDs []string
	By          fundrecord.Act
}

// State returns where the policy or the limit stands at t, when e applies then.
func (e *Entry[T]) State(t time.Time) string {
	switch {
	case e == nil:
		return StateNotYetValid
	case e.Terms == nil:
		return StateEnded
	case !t.Before(e.Until):
		return StateExpired
	}
	return StateInForce
}

// Entries are a policy's or a buyer limit's entries, by version.
type Entries[T any] []Entry[T]

// At returns the entry that applies at t, nil before the first one does.
func (es Entries[T]) At(t time.Time) *Entry[T] {
	for i := range slices.Backward(es) {
		if !t.Before(es[i].From) {
			return &es[i]
		}
	}
	return nil
}

// State returns where the policy or the limit stands at t.
func (es Entries[T]) State(t time.Time) string { return es.At(t).State(t) }

// Shown returns the terms a policy or a limit is shown with at t: those that apply, those an end ended or, before any
// apply, the first.
func (es Entries[T]) Shown(t time.Time) *Entry[T] {
	for i := range slices.Backward(es) {
		if es[i].Terms != nil && !t.Before(es[i].From) {
			return &es[i]
		}
	}
	return &es[0]
}

// Version is how many entries there are: the version of their root.
func (es Entries[T]) Version() int64 { return int64(len(es)) }

// Of returns entry version: they are numbered from 1 without a gap.
func (es Entries[T]) Of(version int64) *Entry[T] { return &es[version-1] }

// Last returns the entry recorded last.
func (es Entries[T]) Last() *Entry[T] { return &es[len(es)-1] }

// Period is when new terms are valid and, unless From is zero, from when they apply. By default they apply from the later
// of their recording and the start of their validity.
type Period struct {
	ValidFrom, ValidUntil, From time.Time
}

func (es *Entries[T]) add(terms T, p Period, evidenceIDs []string, by fundrecord.Act) error {
	from := p.From
	if from.IsZero() {
		from = later(by.At, p.ValidFrom)
	}
	switch {
	case from.Before(by.At):
		return invalid("/args/effective_from", "Terms apply from when they are recorded or later: what left before stays as it was judged")
	case from.Before(p.ValidFrom):
		return invalid("/args/effective_from", "Terms do not apply before they are valid")
	case !from.Before(p.ValidUntil):
		return invalid("/args/valid_until", "The terms would have ended before they apply")
	}
	*es = append(*es, Entry[T]{Version: es.Version() + 1, From: from, ValidFrom: p.ValidFrom, Until: p.ValidUntil, Terms: &terms,
		EvidenceIDs: evidenceIDs, By: by})
	return nil
}

// end ends every terms recorded, those of a renewal that has not started included.
func (es *Entries[T]) end(path string, from time.Time, evidenceIDs []string, by fundrecord.Act) error {
	last := es.Last()
	if last.Terms == nil {
		return state(path, "The insurer ended it already, from "+kernel.FormatTimestamp(last.From)+" on")
	}
	if !slices.ContainsFunc(*es, func(e Entry[T]) bool { return e.Terms != nil && !from.Before(e.ValidFrom) && from.Before(e.Until) }) {
		return invalid("/args/ended_from", "The insurer ends terms while they are valid: the last ones are from "+
			kernel.FormatTimestamp(last.ValidFrom)+" to "+kernel.FormatTimestamp(last.Until))
	}
	*es = append(*es, Entry[T]{Version: es.Version() + 1, From: from, EvidenceIDs: evidenceIDs, By: by})
	return nil
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func invalid(path, reason string) error {
	return kernel.Reject(kernel.CodeInvalidKnownValue, path, reason)
}

func state(path, reason string) error { return kernel.Reject(kernel.CodeInvalidState, path, reason) }

// PolicyTerms are what the insurer covers under a policy: the insured percent of a loss by kind of risk, its maximum
// liability, and the days within which a shipment is declared after it left and non-payment is reported after the due date.
type PolicyTerms struct {
	Commercial       kernel.Decimal
	Political        kernel.Decimal
	MaximumLiability kernel.Money
	DeclareWithin    int
	ReportWithin     int
}

// Policy is the root of STL-AGG-CreditInsurancePolicy. Its insurer is a party or, without one, a name.
type Policy struct {
	ID               string
	Number           string
	InsurerPartyID   string
	InsurerName      string
	Currency         kernel.Currency
	CurrencyRevision int64
	Entries          Entries[PolicyTerms]
}

// Same refuses o, terms sent for policy p, when it states another number, insurer or currency: those never change.
func (p *Policy) Same(o *Policy) error {
	switch {
	case o.Number != p.Number:
		return state("/args/policy_number", "Policy "+p.ID+" is number "+p.Number+": another number is another policy")
	case o.InsurerPartyID != p.InsurerPartyID || o.InsurerName != p.InsurerName:
		return state("/args/insurer", "Policy "+p.ID+" is with "+p.InsurerPartyID+p.InsurerName+": another insurer is another policy")
	case o.Currency != p.Currency:
		return state("/args/currency", "Policy "+p.ID+" is in "+p.Currency.Code())
	}
	return nil
}

// Record adds terms to the policy.
func (p *Policy) Record(t PolicyTerms, in Period, evidenceIDs []string, by fundrecord.Act) error {
	hundred := kernel.DecimalFromInt(100)
	switch {
	case t.Commercial.Sign() < 0 || t.Commercial.Cmp(hundred) > 0:
		return invalid("/args/commercial_percent", "An insured percent is 0 to 100")
	case t.Political.Sign() < 0 || t.Political.Cmp(hundred) > 0:
		return invalid("/args/political_percent", "An insured percent is 0 to 100")
	case t.MaximumLiability.Sign() <= 0:
		return invalid("/args/maximum_liability", "The maximum liability is above zero")
	}
	return p.Entries.add(t, in, evidenceIDs, by)
}

// End adds the insurer's end of the policy.
func (p *Policy) End(from time.Time, evidenceIDs []string, by fundrecord.Act) error {
	return p.Entries.end("/args/policy_id", from, evidenceIDs, by)
}
