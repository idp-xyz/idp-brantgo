package customercredit

import (
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// ADR-BR-EXT-007: credit.reserve reserves, with the credit portion, what an over shipment within the
// order's delivery tolerance can add to the customer's debt, and judges the two together against
// the limit (STL-INV-004): 6,720.00 + 480.00 within 10,000.00 is one reservation of 7,200.00 with
// an allowance of 480.00; with 3,000.00 already held the same order is 200.00 over the limit and a
// decision opens for the whole 7,200.00. An order without a credit portion reserves no allowance.
func TestReserveHoldsTheOverShipmentAllowanceWithThePortion(t *testing.T) {
	limit := []LimitVersion{{Version: 1, Currency: usd, Amount: m("10000"), ValidFrom: t0.Add(-time.Hour), ValidUntil: t0.Add(365 * 24 * time.Hour)}}
	in := func(id string, b Binding, stages []Stage, allowance kernel.Money, held []Reservation) ReserveInput {
		return ReserveInput{ID: id, PartyID: "customer.1", Binding: b, OrderCurrency: usd, Stages: stages, Allowance: allowance, Policy: e2(),
			Versions: limit, Reservations: held, Receivables: Receivables{Open: m("0")}, By: by("sales.1", kernel.ActorHuman, t0), NewDecisionID: "cdec-1"}
	}
	out, err := Reserve(in("r.1", binding("o.1", 1), afterShipment("6720"), m("480"), nil))
	r := out.Reservation
	if err != nil || r == nil || r.Basis != BasisWithinLimit || r.Amount.Amount() != "7200.00" || r.Allowance.Amount() != "480.00" ||
		r.Exposure.Amount() != "7200.00" || out.Portion.Amount() != "6720.00" || out.Allowance.Amount() != "480.00" {
		t.Fatalf("portion and allowance: %+v %v", out, err)
	}
	other, err := Reserve(in("r.0", binding("o.0", 1), afterShipment("3000"), kernel.Money{}, nil))
	if err != nil || other.Reservation == nil || other.Reservation.Allowance.Sign() != 0 || other.Reservation.Amount.Amount() != "3000.00" {
		t.Fatalf("without an allowance: %+v %v", other, err)
	}
	over, err := Reserve(in("r.1", binding("o.1", 1), afterShipment("6720"), m("480"), []Reservation{*other.Reservation}))
	d := over.Decision
	if err != nil || over.Reservation != nil || d == nil || d.Portion.Amount() != "7200.00" || d.Excess.Amount() != "200.00" ||
		!slices.Equal(d.Reasons, []string{CodeCreditLimitExceeded}) {
		t.Fatalf("the allowance counts against the limit: %+v %v", over, err)
	}
	// 6,720.00 alone would have fitted: the allowance is what opened the decision.
	if fits, err := Reserve(in("r.1", binding("o.1", 1), afterShipment("6720"), kernel.Money{}, []Reservation{*other.Reservation})); err != nil ||
		fits.Reservation == nil {
		t.Fatalf("the portion alone: %+v %v", fits, err)
	}
	secured := []Stage{{StageID: "P2", Trigger: TriggerAfterShipment, ReleaseControl: ReleaseDocuments, Amount: m("6720")}}
	doc, err := Reserve(in("r.2", binding("o.2", 1), secured, m("480"), nil))
	if err != nil || doc.Reservation == nil || doc.Reservation.Basis != BasisDocumentsSecured || doc.Reservation.Allowance.Sign() != 0 ||
		doc.Reservation.Amount.Sign() != 0 {
		t.Fatalf("documents-secured stages hold no allowance: %+v %v", doc, err)
	}
	if _, err = Reserve(in("r.3", binding("o.3", 1), afterShipment("6720"), mc(kernel.MustCurrency("EUR", 2), "480"), nil)); code(err) != kernel.CodeReferenceInvalid {
		t.Fatalf("an allowance in another currency: %v", err)
	}
}

// ADR-BR-EXT-007 with S5R-D08: a carried-over reservation takes the amended revision's allowance
// with its portion, and never more than the reservation it carries holds.
func TestCarryOverKeepsTheOverShipmentAllowance(t *testing.T) {
	from := sim02() // holds 9,200.00
	from.Allowance = m("438.10")
	applied, now := t0.Add(48*time.Hour), t0.Add(48*time.Hour+time.Second)
	c := Carry{ID: "carried.1", From: from, Binding: binding("sim", 2), Portion: m("7885.71"), Allowance: m("394.29"), Secured: m("0"),
		Exposure: m("8280"), AppliedAt: applied, By: Act{By: system, Epoch: 3, At: now}}
	r, err := CarryOver(c)
	if err != nil || r.Amount.Amount() != "8280.00" || r.Allowance.Amount() != "394.29" || r.Exposure.Amount() != "8280.00" {
		t.Fatalf("carried %+v %v", r, err)
	}
	c.Allowance = m("1500")
	if _, err = CarryOver(c); code(err) != kernel.CodeInvalidState {
		t.Fatalf("a portion and an allowance above what was held: %v", err)
	}
	c.Allowance = kernel.Money{}
	if r, err = CarryOver(c); err != nil || r.Allowance.Sign() != 0 || r.Amount.Amount() != "7885.71" {
		t.Fatalf("without an allowance: %+v %v", r, err)
	}
}
