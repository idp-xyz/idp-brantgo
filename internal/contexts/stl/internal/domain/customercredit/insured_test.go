package customercredit

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// STL-INV-024 (S8-01): the insured buyer limit a credit limit request names for its Sinosure amount goes with the
// published version, to the reservation made under it, with the credit rate when the order is in another currency, and to
// the reservation that carries it over. A limit, a version and a reservation that name none stay without.
func TestTheInsuredBuyerLimitGoesWithTheCreditLimitAndItsReservations(t *testing.T) {
	p := e2()
	p.LimitSources = []string{SourceInternalAssessment, SourceSinosureBuyerLimit}
	publish := func(insured string) LimitVersion {
		t.Helper()
		r, err := NewLimitRequest(LimitInput{ID: "l", PartyID: "customer.1", Currency: usd, ValidFrom: t0, ValidUntil: t0.Add(365 * 24 * time.Hour),
			Sources: map[string]SourceAmount{SourceInternalAssessment: {Amount: m("4000")},
				SourceSinosureBuyerLimit: {Amount: m("9000"), InsuredLimitID: insured}}, By: by("sales.1", kernel.ActorHuman, t0)}, p)
		if err != nil || r.InsuredLimitID() != insured {
			t.Fatalf("requested: %+v %v", r, err)
		}
		v, _, err := r.Publish(p, manager1, by("manager.1", kernel.ActorHuman, t0), 1)
		if err != nil {
			t.Fatal(err)
		}
		return *v
	}
	insured := publish("ins.1")
	if insured.InsuredLimitID != "ins.1" || insured.Source != SourceLowerOfBoth || insured.Amount.Amount() != "4000.00" {
		t.Fatalf("the lower of both rests on the insurer's limit too: %+v", insured)
	}
	reserve := func(v LimitVersion, mod func(*ReserveInput)) *Reservation {
		t.Helper()
		in := ReserveInput{ID: "r.1", PartyID: "customer.1", Binding: binding("o.1", 1), OrderCurrency: usd, Stages: afterShipment("700"), Policy: p,
			Versions: []LimitVersion{v}, Receivables: Receivables{Open: m("0")}, By: by("sales.1", kernel.ActorHuman, t0), NewDecisionID: "cdec-1"}
		mod(&in)
		out, err := Reserve(in)
		if err != nil || out.Reservation == nil {
			t.Fatalf("reserve: %+v %v", out, err)
		}
		return out.Reservation
	}
	rate := kernel.MustDecimal("0.140449")
	foreign := func(in *ReserveInput) {
		in.OrderCurrency, in.Stages = cny, []Stage{{StageID: "P", Trigger: TriggerAfterShipment, Amount: mc(cny, "100")}}
		in.FX, in.CreditRate = &ConfigUse{ID: "fx", Revision: 1, Hash: "h"}, rate
		in.Convert = func(x kernel.Money) (kernel.Money, error) { return kernel.RoundMoney(usd, x.Decimal().Mul(rate)) }
	}
	same := func(in *ReserveInput) { in.FX, in.CreditRate = &ConfigUse{ID: "fx", Revision: 1, Hash: "h"}, rate }
	if r := reserve(insured, same); r.InsuredLimitID != "ins.1" || r.InsuredRate.Sign() != 0 {
		t.Fatalf("an order in the limit's currency holds no rate: %+v", r)
	}
	r := reserve(insured, foreign)
	if r.InsuredLimitID != "ins.1" || !r.InsuredRate.Equal(rate) {
		t.Fatalf("an order in another currency holds its rate: %+v", r)
	}
	if plain := reserve(publish(""), foreign); plain.InsuredLimitID != "" || plain.InsuredRate.Sign() != 0 {
		t.Fatalf("a credit limit that names none: %+v", plain)
	}
	secured := reserve(insured, func(in *ReserveInput) {
		in.Stages = []Stage{{StageID: "D", Trigger: TriggerAfterShipment, ReleaseControl: ReleaseDocuments, Amount: m("900")}}
	})
	if secured.InsuredLimitID != "" {
		t.Fatalf("documents-secured stages hold no credit and rest on no insured limit: %+v", secured)
	}
	carried, err := CarryOver(Carry{ID: "carried.1", From: r, Binding: binding("o.1", 2), Portion: mc(cny, "90"), Secured: mc(cny, "0"),
		Exposure: m("12.64"), AppliedAt: t0, By: Act{By: system, Epoch: 3, At: t0}})
	if err != nil || carried.InsuredLimitID != "ins.1" || !carried.InsuredRate.Equal(rate) {
		t.Fatalf("carried over: %+v %v", carried, err)
	}
}
