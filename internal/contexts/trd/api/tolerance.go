package api

import (
	"math/big"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// ToleranceRatios are the four ratios of a DeliveryTolerance as exact decimals (ADR-BR-EXT-007).
// The zero value allows neither a short nor an over shipment.
type ToleranceRatios struct {
	Short     kernel.Decimal
	Over      kernel.Decimal
	LineShort kernel.Decimal
	LineOver  kernel.Decimal
}

// IsZero reports whether r allows nothing.
func (r ToleranceRatios) IsZero() bool {
	return r.Short.IsZero() && r.Over.IsZero() && r.LineShort.IsZero() && r.LineOver.IsZero()
}

// Ratios parses t as OrderGuard v1 and the order facts state it: each ratio a decimal from 0 to
// MaxDeliveryTolerance with at most 8 places, an empty one 0. ok is false for anything else; the
// caller then treats the order as not intact rather than as an order without a tolerance.
func (t DeliveryTolerance) Ratios() (r ToleranceRatios, ok bool) {
	max, _ := kernel.ParseDecimal(MaxDeliveryTolerance, kernel.PriceFormat)
	for _, f := range []struct {
		from string
		to   *kernel.Decimal
	}{{t.ShortPct, &r.Short}, {t.OverPct, &r.Over}, {t.PerLineShortPct, &r.LineShort}, {t.PerLineOverPct, &r.LineOver}} {
		if f.from == "" {
			continue
		}
		d, err := kernel.ParseDecimal(f.from, kernel.PriceFormat)
		if err != nil || d.Sign() < 0 || d.Cmp(max) > 0 {
			return ToleranceRatios{}, false
		}
		*f.to = d
	}
	return r, true
}

// IsZero reports whether t states no tolerance (every ratio empty or 0). A tolerance that cannot be
// read is not zero.
func (t DeliveryTolerance) IsZero() bool {
	r, ok := t.Ratios()
	return ok && r.IsZero()
}

// OverCap is the most that may ship of a quantity ordered under the over ratio pct (design 5.3):
// floor(ordered × (1 + pct)), and never less than ordered, so a quantity that is not a whole number
// still ships in full under a tolerance of 0. 100 at 0.05 is 105; 33 at 0.05 is 34.
func OverCap(ordered, pct kernel.Decimal) kernel.Decimal {
	limit := kernel.DecimalFromBigInt(ordered.Mul(kernel.DecimalFromInt(1).Add(pct)).Floor())
	if limit.Cmp(ordered) < 0 {
		return ordered
	}
	return limit
}

// ShortFloor is the least that completes a quantity ordered under the short ratio pct (design 5.3):
// ceil(ordered × (1 − pct)), and never more than ordered. 120 at 0.03 is 117; 40 at 0.03 is 39.
func ShortFloor(ordered, pct kernel.Decimal) kernel.Decimal {
	v := ordered.Mul(kernel.DecimalFromInt(1).Sub(pct))
	n := v.Floor()
	if !v.IsInteger() {
		n.Add(n, big.NewInt(1))
	}
	least := kernel.DecimalFromBigInt(n)
	if least.Cmp(ordered) > 0 {
		return ordered
	}
	return least
}
