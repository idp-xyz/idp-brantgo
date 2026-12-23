package insurance

import (
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Payment modes the insurer approves a buyer for.
const (
	ModeOpenAccount                = "open_account"
	ModeDocumentsAgainstAcceptance = "documents_against_acceptance"
	ModeDocumentsAgainstPayment    = "documents_against_payment"
	ModeLetterOfCredit             = "letter_of_credit"
)

// LimitTerms are what the insurer approved for a buyer: the amount it covers at any time, the longest payment term in
// days, the payment modes, its approval number and its conditions as text. The amount, the term and the modes decide
// whether goods may leave; the conditions are recorded for people to read.
type LimitTerms struct {
	Approved       kernel.Money
	MaxTermDays    int
	PaymentModes   []string
	ApprovalNumber string
	Conditions     string
}

// BuyerLimit is the root of STL-AGG-InsuredBuyerLimit: the insurer's limit for one customer under a policy. Its owner owns
// the declarations of what leaves under it.
type BuyerLimit struct {
	ID               string
	PolicyID         string
	PartyID          string
	Currency         kernel.Currency
	CurrencyRevision int64
	OwnerActor       string
	OwnerTeam        string
	Entries          Entries[LimitTerms]
}

// Same refuses o, terms sent for buyer limit l, when it states another policy, customer or currency: those never change.
func (l *BuyerLimit) Same(o *BuyerLimit) error {
	switch {
	case o.PolicyID != l.PolicyID:
		return state("/args/policy_id", "Buyer limit "+l.ID+" is under policy "+l.PolicyID)
	case o.PartyID != l.PartyID:
		return state("/args/party_id", "Buyer limit "+l.ID+" is for customer "+l.PartyID)
	case o.Currency != l.Currency:
		return state("/args/currency", "Buyer limit "+l.ID+" is in "+l.Currency.Code())
	}
	return nil
}

// Record adds terms to the buyer limit, which is under policy p. others are the customer's other limits under it in the
// same currency: one limit approves a payment mode, so that what left on it is counted in one place.
func (l *BuyerLimit) Record(p *Policy, others []BuyerLimit, t LimitTerms, in Period, evidenceIDs []string, by fundrecord.Act) error {
	switch s := p.Entries.State(by.At); {
	case s == StateEnded || s == StateExpired:
		return state("/args/policy_id", "Policy "+p.ID+" is "+s+": record its new terms first")
	case t.Approved.Sign() <= 0:
		return invalid("/args/approved_amount", "The approved amount is above zero: a limit the insurer reduces to nothing is ended")
	}
	for _, o := range others {
		for _, m := range t.PaymentModes {
			if slices.Contains(o.modes(), m) {
				return fundrecord.Reject(fundrecord.CodeBusinessKeyConflict, "/args/payment_modes", "Buyer limit "+o.ID+
					" is the insurer's for "+m+": record the new terms there")
			}
		}
	}
	return l.Entries.add(t, in, evidenceIDs, by)
}

// modes are the payment modes of the terms recorded last.
func (l *BuyerLimit) modes() []string {
	for i := range slices.Backward(l.Entries) {
		if t := l.Entries[i].Terms; t != nil {
			return t.PaymentModes
		}
	}
	return nil
}

// End adds the insurer's end of the buyer limit.
func (l *BuyerLimit) End(from time.Time, evidenceIDs []string, by fundrecord.Act) error {
	return l.Entries.end("/args/insured_limit_id", from, evidenceIDs, by)
}

// CreditLimit is a credit limit as far as it rests on a buyer limit: the Sinosure amount it states for a customer, from
// ValidFrom until ValidUntil.
type CreditLimit struct {
	PartyID               string
	Amount                kernel.Money
	ValidFrom, ValidUntil time.Time
}

// Paths are where the command judged states the buyer limit, the amount and the end of the credit limit.
type Paths struct{ Limit, Amount, Until string }

// Rests checks at now that credit limit c may rest on buyer limit l under policy p: they are of one customer and one
// currency, policy and limit are in force when c starts, and c asks for no more and lasts no longer than the insurer
// approves in any terms recorded that apply while c is valid. Terms recorded later are the guard's, when goods leave.
func Rests(p *Policy, l *BuyerLimit, c CreditLimit, now time.Time, at Paths) error {
	start := later(now, c.ValidFrom)
	switch {
	case l.PartyID != c.PartyID:
		return kernel.Reject(kernel.CodeReferenceInvalid, at.Limit, "Buyer limit "+l.ID+" is for customer "+l.PartyID)
	case l.Currency != c.Amount.Currency():
		return fundrecord.Reject(fundrecord.CodeFXScopeMismatch, at.Limit, "Buyer limit "+l.ID+" is in "+l.Currency.Code())
	case p.Entries.State(start) != StateInForce:
		return state(at.Limit, "Policy "+p.ID+" is "+p.Entries.State(start)+" when the credit limit starts")
	case l.Entries.State(start) != StateInForce:
		return state(at.Limit, "Buyer limit "+l.ID+" is "+l.Entries.State(start)+" when the credit limit starts")
	}
	for i := range l.Entries {
		e := &l.Entries[i]
		from := later(start, e.From)
		if !from.Before(c.ValidUntil) || l.Entries.At(from) != e {
			continue
		}
		if e.Terms == nil {
			return invalid(at.Until, "The insurer ends buyer limit "+l.ID+" on "+kernel.FormatTimestamp(e.From)+": the credit limit lasts no longer")
		}
		if x, _ := c.Amount.Cmp(e.Terms.Approved); x > 0 {
			return invalid(at.Amount, "The insurer approved "+e.Terms.Approved.String()+" under buyer limit "+l.ID)
		}
		if c.ValidUntil.After(e.Until) {
			return invalid(at.Until, "Buyer limit "+l.ID+" is valid until "+kernel.FormatTimestamp(e.Until)+": the credit limit lasts no longer")
		}
	}
	return nil
}
