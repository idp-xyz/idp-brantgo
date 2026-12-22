package orderresult

import (
	"slices"

	fa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/application"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Realised returns what the conversions of funds brought for the order's receipts, against its analysis rate: the
// conversion items of its FX difference (S5R-D19), by the same rule. A forward exchange contract is judged with it
// (STL-INV-027): with the funds' conversions narrowed to the contract's deliveries, and against a reference rate with that
// rate in place of the order's analysis rate. When a receipt was converted under the contract alone, its items are the
// order result's own; when it was converted in several ways, each part is rounded for itself.
func Realised(o Order, applications []fa.Application, funds map[string]FundBasis) []FXItem {
	in := Input{Order: o, Applications: applications, Funds: funds}
	fx, _ := in.fx(basisOf(o))
	return slices.DeleteFunc(fx.Items, func(x FXItem) bool { return x.Basis != FXConversion })
}

// ByConversion splits the item's difference over the conversions of its fund that realised it, by what each sold.
func (x FXItem) ByConversion(f FundBasis) map[string]kernel.Money {
	var ids []string
	var sold []kernel.Decimal
	for _, c := range f.Conversions {
		if slices.Contains(x.ConversionIDs, c.ID) {
			ids, sold = append(ids, c.ID), append(sold, c.Sold.Decimal())
		}
	}
	out := map[string]kernel.Money{}
	for i, part := range split(x.Difference, ids, sold) {
		out[ids[i]] = part
	}
	return out
}
