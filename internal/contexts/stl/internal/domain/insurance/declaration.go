package insurance

import (
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// States of a declaration (SM-STL-INSURANCE-DECLARATION). Overdue is never stored: an open one whose last day has passed.
const (
	DeclarationOpen      = "open"
	DeclarationDeclared  = "declared"
	DeclarationDismissed = "dismissed"
	StateOverdue         = "overdue"
)

// Shipment is a shipment that left on credit under a buyer limit, as CreditInsuranceGuard v1 wrote it when the goods
// left: the limit's and the policy's terms that applied, by version, and what it left on credit.
type Shipment struct {
	ID            string
	OrderID       string
	OrderRevision int64
	PartyID       string
	LimitID       string
	LimitVersion  int64
	PolicyID      string
	PolicyVersion int64
	OnCredit      kernel.Money
	ShippedAt     time.Time
}

// Declared is what was declared to the insurer, as the person who did it states it.
type Declared struct {
	Version     int64
	On          time.Time // a calendar day
	Number      string
	Amount      kernel.Money
	EvidenceIDs []string
	By          fundrecord.Act
}

// Declaration is the root of STL-AGG-InsuranceDeclaration: whether an insured shipment was declared. ShippedOn and
// DeclareBy are calendar days of Zone, OverdueFrom the instant the day after DeclareBy begins there.
type Declaration struct {
	Shipment        Shipment
	Status          string
	Version         int64
	Zone            *time.Location
	ShippedOn       time.Time
	DeclareBy       time.Time
	OverdueFrom     time.Time
	OwnerActor      string
	OwnerTeam       string
	Opened          fundrecord.Act
	Entries         []Declared
	Dismissed       *fundrecord.Act
	DismissEvidence []string
}

// Open returns the declaration shipment s has to make: under the terms t of its policy, within DeclareWithin days after
// the day it left in zone. It belongs to whoever l, the buyer limit it left under, belongs to.
func Open(s Shipment, t PolicyTerms, l *BuyerLimit, zone *time.Location, by fundrecord.Act) *Declaration {
	shipped := fundrecord.Day(s.ShippedAt, zone)
	last := shipped.AddDate(0, 0, t.DeclareWithin)
	return &Declaration{Shipment: s, Status: DeclarationOpen, Version: 1, Zone: zone, ShippedOn: shipped, DeclareBy: last,
		OverdueFrom: kernel.Instant(time.Date(last.Year(), last.Month(), last.Day()+1, 0, 0, 0, 0, zone)), OwnerActor: l.OwnerActor,
		OwnerTeam: l.OwnerTeam, Opened: by}
}

// Changed returns when the declaration last moved.
func (d *Declaration) Changed() time.Time {
	switch {
	case d.Dismissed != nil:
		return d.Dismissed.At
	case len(d.Entries) > 0:
		return d.Entries[len(d.Entries)-1].By.At
	}
	return d.Opened.At
}

// State returns the declaration's state at t: its status, or overdue.
func (d *Declaration) State(t time.Time) string {
	if d.Status == DeclarationOpen && !t.Before(d.OverdueFrom) {
		return StateOverdue
	}
	return d.Status
}

// Record states that the shipment was declared, late or not.
func (d *Declaration) Record(in Declared) error {
	if d.Status != DeclarationOpen {
		return state("/args/shipment_id", "The declaration of this shipment is "+d.Status+": a declared one is corrected, a dismissed one stays")
	}
	return d.declare(in)
}

// Correct states what was declared anew, after a mistake or a later declaration to the insurer.
func (d *Declaration) Correct(in Declared) error {
	if d.Status != DeclarationDeclared {
		return state("/args/shipment_id", "The declaration of this shipment is "+d.Status+": only a declared one is corrected")
	}
	return d.declare(in)
}

func (d *Declaration) declare(in Declared) error {
	switch {
	case in.On.Before(d.ShippedOn):
		return invalid("/args/declared_on", "The goods left on "+d.ShippedOn.Format(time.DateOnly)+": they were declared then or later")
	case in.On.After(fundrecord.Day(in.By.At, d.Zone)):
		return invalid("/args/declared_on", "A declaration is not dated in the future")
	case in.Amount.Sign() <= 0:
		return invalid("/args/amount", "The declared amount is above zero")
	}
	in.Version = int64(len(d.Entries)) + 1
	d.Status, d.Version, d.Entries = DeclarationDeclared, d.Version+1, append(d.Entries, in)
	return nil
}

// Dismiss states that the shipment is not to be declared, which is final. approvedBy recorded the buyer limit's terms the
// goods left under: that person does not decide that they are not declared.
func (d *Declaration) Dismiss(approvedBy string, evidenceIDs []string, by fundrecord.Act) error {
	if d.Status != DeclarationOpen {
		return state("/args/shipment_id", "The declaration of this shipment is "+d.Status+": only an open one is dismissed")
	}
	if by.By.ID == approvedBy {
		return fundrecord.Reject(fundrecord.CodeIndependentReviewRequired, "/args/shipment_id",
			"Who recorded the insurer's limit does not decide that a shipment under it is not declared")
	}
	d.Status, d.Version, d.Dismissed, d.DismissEvidence = DeclarationDismissed, d.Version+1, &by, evidenceIDs
	return nil
}

// ReportBy is the last day to report to the insurer that what fell due at due is not paid: ReportWithin days after that
// day in zone.
func (t PolicyTerms) ReportBy(due time.Time, zone *time.Location) time.Time {
	return fundrecord.Day(due, zone).AddDate(0, 0, t.ReportWithin)
}
