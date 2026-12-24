package orderresult

import (
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/charge"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What the company supplies to the factory itself (apparel plugin design chapter 11, NB-07; STL-INV-010, STL-INV-011).
//
// Under cut_make_trim the purchase commitment buys the making; the materials, dye lot minimums and one-off fees of the
// cost BOM are the company's own cost and no commitment line shows them. The costing the order's quote adopted says
// what they were expected to cost (TRD OrderLine.SuppliedMinor, for the quantities of the current revision), and the
// bills are charges of cost component supplied_material:
//
//   - The forecast and the executing result count what is expected and not recorded yet as estimated charges: the
//     recorded charges take its place, so the cost counts once whether they are above or below it.
//   - Once the order has ended in TRD with every such charge confirmed, nothing more is to come: what the bills left
//     of the expected cost is a variance, not a cost.
//   - The confirmed result counts bills only. Without one it says so, and the result does not close.
//   - A recharged charge covers its part of what was expected without being a cost of the result (S5R-D24).
//   - A cancelled order expects nothing; what was bought for it is sunk cost by its charges (S5R-D42).

// Supplied is what the costing says of it, in the result currency: the expected cost, and the order lines whose
// costing cost TRD does not state.
type Supplied struct {
	Expected kernel.Money
	Unpriced []string
}

// SuppliedCost is the expected cost beside what the charges of the order recorded for it (their amounts now) and
// confirmed, and Outstanding, the part of the expected cost the executing result still counts.
type SuppliedCost struct {
	Expected    kernel.Money
	Recorded    kernel.Money
	Confirmed   kernel.Money
	Outstanding kernel.Money
	Unpriced    []string

	estimates kernel.Money // the recorded charges that began as estimates, at their estimates
	billed    bool         // a charge for it is confirmed
}

// suppliedCost is nil when the company supplies nothing to the factory itself.
func (in Input) suppliedCost(b basis) *SuppliedCost {
	s := in.Order.Supplied
	if s == nil || in.Order.Status == OrderCancelled || (s.Expected.Sign() == 0 && len(s.Unpriced) == 0) {
		return nil
	}
	out := &SuppliedCost{Expected: s.Expected, Recorded: zero(b.result), Confirmed: zero(b.result), Outstanding: zero(b.result),
		estimates: zero(b.result), Unpriced: s.Unpriced}
	of := func(c *charge.Charge) bool { return c.CostComponent == charge.ComponentSuppliedMaterial }
	open := false
	recorded, _ := in.chargeShares(b, func(c *charge.Charge) kernel.Money { return c.Amount }, of)
	for _, x := range recorded {
		out.Recorded = add(out.Recorded, x.amount)
		if x.charge.Status == charge.StatusConfirmed {
			out.Confirmed, out.billed = add(out.Confirmed, x.amount), true
		} else {
			open = true
		}
	}
	estimates, _ := in.chargeShares(b, (*charge.Charge).ForecastAmount, func(c *charge.Charge) bool { return of(c) && c.Estimate != nil })
	for _, x := range estimates {
		out.estimates = add(out.estimates, x.amount)
	}
	if complete := in.Order.Status == OrderClosed && out.billed && !open; !complete {
		out.Outstanding = above(out.Expected, out.Recorded)
	}
	return out
}

// above is what a exceeds b by, or zero.
func above(a, b kernel.Money) kernel.Money {
	if d := sub(a, b); d.Sign() > 0 {
		return d
	}
	return zero(a.Currency())
}

// expectedIn adds to figure f, as an estimated charge of order o, the part rest of the expected cost.
func (s *SuppliedCost) expectedIn(f *Figure, rest kernel.Money, o Order) {
	if rest.Sign() <= 0 {
		return
	}
	f.DirectCharges, f.ChargesEstimated = add(f.DirectCharges, rest), add(f.ChargesEstimated, rest)
	f.Sources = append(f.Sources, Source{Kind: "order_costing", ID: o.ID, Version: o.Revision,
		Detail: "company-supplied material still expected " + rest.String() + " of " + s.Expected.String() + " by the costing"})
}

// forecast adds to the forecast f what its estimates do not cover of the expected cost.
func (s *SuppliedCost) forecast(f *Figure, o Order) {
	if s != nil {
		s.expectedIn(f, above(s.Expected, s.estimates), o)
	}
}

// executing adds to the executing result f what is still to come of the expected cost.
func (s *SuppliedCost) executing(f *Figure, o Order) {
	if s != nil {
		s.expectedIn(f, s.Outstanding, o)
	}
}

// unpriced adds to gaps the order lines whose costing cost is not known.
func (s *SuppliedCost) unpriced(gaps []string) []string {
	if s != nil && len(s.Unpriced) > 0 {
		gaps = append(gaps, "TRD states no costing cost of order line "+strings.Join(s.Unpriced, ", ")+": what the company supplies for it is not counted")
	}
	return gaps
}

// unconfirmed adds to items what the confirmed result and the close condition say while no bill for the expected cost
// is confirmed.
func (s *SuppliedCost) unconfirmed(items []string) []string {
	if s != nil && s.Expected.Sign() > 0 && !s.billed {
		items = append(items, "company-supplied material, expected "+s.Expected.String()+" by the costing, has no confirmed charge of cost component supplied_material")
	}
	return items
}
