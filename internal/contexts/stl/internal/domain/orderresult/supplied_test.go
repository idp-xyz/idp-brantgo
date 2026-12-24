package orderresult

import (
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/charge"
)

// materials is a charge of order.1 for what the company supplied to the factory, minor USD cents: estimated at
// estimate unless that is 0, billed when bill is not, confirmed when confirm.
func materials(t *testing.T, id, component string, estimate, bill int64, confirm, recharged bool) *charge.Charge {
	t.Helper()
	in := charge.RecordInput{CostComponent: component, Recharged: recharged, ID: id, Status: charge.StatusEstimated,
		Source: charge.Source{Kind: charge.SourceSupplierBill, PartyID: "mill.1", Reference: "MILL-1"}, Amount: m(usd, estimate),
		Conversion: charge.Conversion{Kind: charge.ConversionSameCurrency}, OccurredOn: at, AnalysisOn: at, Basis: "面辅料",
		Beneficiaries: []charge.Target{{Kind: charge.TargetOrder, OrderID: "order.1"}}, By: by}
	if estimate == 0 {
		in.Status, in.Amount, in.EvidenceIDs = charge.StatusPending, m(usd, bill), []string{"bill"}
	}
	c, err := charge.Record(in)
	if err == nil && estimate != 0 && bill != 0 {
		err = c.Bill(charge.BillInput{Source: in.Source, Amount: m(usd, bill), OccurredOn: at, AnalysisOn: at, Basis: "账单", EvidenceIDs: []string{"bill"}, By: by})
	}
	if err == nil && confirm {
		err = c.Confirm(by, []string{"bill"})
	}
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// NB-07 on the figures of APP-T01's cut_make_trim order: 960.00 sold, 360.00 of making bought, 222.60 of materials
// supplied by the company as the costing says. The materials count once, expected or recorded, and nothing closes
// before a bill for them is confirmed.
func TestWhatTheCompanySuppliesEntersTheOrderResult(t *testing.T) {
	const missing = "company-supplied material, expected 222.60 USD by the costing, has no confirmed charge of cost component supplied_material"
	const own = charge.ComponentSuppliedMaterial
	for name, c := range map[string]struct {
		charges                        []*charge.Charge
		status                         string
		forecast, executing, confirmed string // the results; nothing is sold yet in the confirmed one
		recorded, billed, outstanding  string
		unmet                          bool
	}{
		"nothing recorded": {nil, "active", "377.40 USD", "377.40 USD", "0.00 USD", "0.00 USD", "0.00 USD", "222.60 USD", true},
		"an estimate below it": {[]*charge.Charge{materials(t, "c1", own, 20000, 0, false, false)}, "active",
			"377.40 USD", "377.40 USD", "0.00 USD", "200.00 USD", "0.00 USD", "22.60 USD", true},
		"an estimate above it": {[]*charge.Charge{materials(t, "c1", own, 25000, 0, false, false)}, "active",
			"350.00 USD", "350.00 USD", "0.00 USD", "250.00 USD", "0.00 USD", "0.00 USD", true},
		"the fabric billed, the labels to come": {[]*charge.Charge{materials(t, "c1", own, 0, 21060, true, false)}, "active",
			"377.40 USD", "377.40 USD", "-210.60 USD", "210.60 USD", "210.60 USD", "12.00 USD", false},
		"cheaper than expected, the order complete": {[]*charge.Charge{materials(t, "c1", own, 0, 21060, true, false)}, OrderClosed,
			"377.40 USD", "389.40 USD", "-210.60 USD", "210.60 USD", "210.60 USD", "0.00 USD", false},
		"complete with a bill still open": {[]*charge.Charge{materials(t, "c1", own, 0, 20000, true, false), materials(t, "c2", own, 0, 1000, false, false)},
			OrderClosed, "377.40 USD", "377.40 USD", "-200.00 USD", "210.00 USD", "200.00 USD", "12.60 USD", false},
		"recharged to the buyer": {[]*charge.Charge{materials(t, "c1", own, 0, 22260, true, true)}, "active",
			"377.40 USD", "600.00 USD", "0.00 USD", "222.60 USD", "222.60 USD", "0.00 USD", false},
		"a charge of another kind": {[]*charge.Charge{materials(t, "c1", charge.ComponentOther, 0, 22260, true, false)}, "active",
			"377.40 USD", "154.80 USD", "-222.60 USD", "0.00 USD", "0.00 USD", "222.60 USD", true},
	} {
		t.Run(name, func(t *testing.T) {
			f, dims := Compute(Input{At: at, Order: Order{ID: "order.1", Revision: 2, Status: c.status, Ended: EndClose, Currency: usd, Net: m(usd, 96000),
				Supplied: &Supplied{Expected: m(usd, 22260)}}, Charges: c.charges, CommitmentsShown: true, ShipmentsShown: true,
				Commitments: []CommitmentLine{{CommitmentID: "commitment.1", OrderLineID: "L1", Status: "issued", Net: m(usd, 36000)}}})
			is(t, "forecast", f.Forecast.Result, c.forecast)
			is(t, "executing", f.Executing.Result, c.executing)
			is(t, "confirmed", f.Confirmed.Result, c.confirmed)
			is(t, "recorded", f.Supplied.Recorded, c.recorded)
			is(t, "billed", f.Supplied.Confirmed, c.billed)
			is(t, "outstanding", f.Supplied.Outstanding, c.outstanding)
			for what, x := range map[string]Figure{"forecast": f.Forecast, "executing": f.Executing} {
				if sum := add(x.ChargesConfirmed, x.ChargesEstimated); !sum.Equal(x.DirectCharges) {
					t.Errorf("%s: charges %s confirmed, %s estimated, %s in all", what, x.ChargesConfirmed, x.ChargesEstimated, x.DirectCharges)
				}
			}
			direct := dims[slices.IndexFunc(dims, func(d Dimension) bool { return d.Name == DimDirectCharges })]
			if slices.Contains(f.Confirmed.Gaps, missing) != c.unmet || slices.Contains(direct.Items, missing) != c.unmet {
				t.Errorf("the missing bill: gaps %v, condition %+v", f.Confirmed.Gaps, direct)
			}
		})
	}
}

// An order that supplies nothing has no such figures; a cancelled one expects nothing more; and a line whose costing
// cost TRD does not state is named in every view.
func TestNothingSuppliedAndWhatIsNotKnown(t *testing.T) {
	of := func(status string, s *Supplied) (Figures, []Dimension) {
		return Compute(Input{At: at, Order: Order{ID: "order.1", Revision: 1, Status: status, Currency: usd, Net: m(usd, 96000), Supplied: s},
			CommitmentsShown: true, ShipmentsShown: true})
	}
	for name, f := range map[string]func() (Figures, []Dimension){
		"none":      func() (Figures, []Dimension) { return of("active", nil) },
		"zero":      func() (Figures, []Dimension) { return of("active", &Supplied{Expected: m(usd, 0)}) },
		"cancelled": func() (Figures, []Dimension) { return of(OrderCancelled, &Supplied{Expected: m(usd, 22260)}) },
	} {
		got, _ := f()
		if got.Supplied != nil || got.Executing.DirectCharges.Sign() != 0 || len(got.Executing.Gaps)+len(got.Confirmed.Gaps) != 0 {
			t.Errorf("%s: %+v, %v", name, got.Supplied, got.Executing.Gaps)
		}
	}
	f, dims := of("active", &Supplied{Expected: m(usd, 0), Unpriced: []string{"L2", "L3"}})
	for what, x := range map[string]Figure{"forecast": f.Forecast, "executing": f.Executing, "confirmed": f.Confirmed.Figure} {
		if !slices.ContainsFunc(x.Gaps, func(g string) bool { return strings.HasPrefix(g, "TRD states no costing cost of order line L2, L3") }) {
			t.Errorf("%s does not say that L2 and L3 are not known: %v", what, x.Gaps)
		}
	}
	if direct := dims[slices.IndexFunc(dims, func(d Dimension) bool { return d.Name == DimDirectCharges })]; direct.Status != Met {
		t.Errorf("what is not known does not keep the result open: %+v", direct)
	}
}
