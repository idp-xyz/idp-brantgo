package quote

import (
	"fmt"
	"math/big"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// MaxDeliveryTolerance is the largest ratio a delivery tolerance may state (design 5.3: 20 %).
const MaxDeliveryTolerance = "0.2"

// DeliveryTolerance is the short and over shipment an apparel contract allows (ADR-BR-EXT-007,
// design 5.3): ratios of the whole order's quantity (ShortPct, OverPct) and of each line's
// (PerLineShortPct, PerLineOverPct), as decimals with at most 8 places without trailing zeros
// ("0.03" is 3 %). A document without one allows neither, and it is omitted from the JSON, so a
// document that states none hashes as it did before the member existed.
type DeliveryTolerance struct {
	ShortPct        string `json:"short_pct"`
	OverPct         string `json:"over_pct"`
	PerLineShortPct string `json:"per_line_short_pct"`
	PerLineOverPct  string `json:"per_line_over_pct"`
}

// Ratios are the four ratios of a delivery tolerance as exact decimals. The zero value allows
// neither a short nor an over shipment.
type Ratios struct {
	Short     kernel.Decimal
	Over      kernel.Decimal
	LineShort kernel.Decimal
	LineOver  kernel.Decimal
}

// IsZero reports whether r allows nothing.
func (r Ratios) IsZero() bool {
	return r.Short.IsZero() && r.Over.IsZero() && r.LineShort.IsZero() && r.LineOver.IsZero()
}

func ratio(s, path string) (kernel.Decimal, error) {
	if s == "" {
		return kernel.Decimal{}, nil
	}
	d, err := kernel.ParseDecimal(s, kernel.PriceFormat)
	max, _ := kernel.ParseDecimal(MaxDeliveryTolerance, kernel.PriceFormat)
	if err != nil || d.Sign() < 0 || d.Cmp(max) > 0 {
		return kernel.Decimal{}, kernel.Reject(kernel.CodeSchemaInvalid, path, "A delivery tolerance is a ratio from 0 to "+MaxDeliveryTolerance)
	}
	return d, nil
}

// Ratios parses t: each ratio is a PriceFormat decimal (8 places) from 0 to MaxDeliveryTolerance,
// an empty one is 0 (SCHEMA_INVALID at path/<member> otherwise). A nil tolerance is the zero Ratios.
func (t *DeliveryTolerance) Ratios(path string) (Ratios, error) {
	if t == nil {
		return Ratios{}, nil
	}
	var r Ratios
	var err error
	if r.Short, err = ratio(t.ShortPct, path+"/short_pct"); err != nil {
		return Ratios{}, err
	}
	if r.Over, err = ratio(t.OverPct, path+"/over_pct"); err != nil {
		return Ratios{}, err
	}
	if r.LineShort, err = ratio(t.PerLineShortPct, path+"/per_line_short_pct"); err != nil {
		return Ratios{}, err
	}
	if r.LineOver, err = ratio(t.PerLineOverPct, path+"/per_line_over_pct"); err != nil {
		return Ratios{}, err
	}
	return r, nil
}

// Tolerance returns r as a document states it: nil when r allows nothing, every ratio without
// trailing zeros otherwise.
func (r Ratios) Tolerance() *DeliveryTolerance {
	if r.IsZero() {
		return nil
	}
	return &DeliveryTolerance{ShortPct: r.Short.String(), OverPct: r.Over.String(), PerLineShortPct: r.LineShort.String(),
		PerLineOverPct: r.LineOver.String()}
}

// NormalizeTolerance returns t as a draft stores it: nil for no tolerance or one of zeros only, and
// its ratios without trailing zeros otherwise (SCHEMA_INVALID at path/<member> for a ratio that is
// not one).
func NormalizeTolerance(t *DeliveryTolerance, path string) (*DeliveryTolerance, error) {
	r, err := t.Ratios(path)
	if err != nil {
		return nil, err
	}
	return r.Tolerance(), nil
}

// OverCap is the most that may ship of a quantity ordered under over ratio pct (design 5.3):
// floor(ordered × (1 + pct)), and never less than ordered, so a quantity that is not a whole number
// still ships in full under a tolerance of 0.
func OverCap(ordered, pct kernel.Decimal) kernel.Decimal {
	limit := kernel.DecimalFromBigInt(ordered.Mul(kernel.DecimalFromInt(1).Add(pct)).Floor())
	if limit.Cmp(ordered) < 0 {
		return ordered
	}
	return limit
}

// ShortFloor is the least that completes a quantity ordered under short ratio pct (design 5.3):
// ceil(ordered × (1 − pct)), and never more than ordered.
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

// String names the tolerance in a refusal or an evidence entry.
func (r Ratios) String() string {
	return fmt.Sprintf("short=%s/over=%s/line_short=%s/line_over=%s", r.Short, r.Over, r.LineShort, r.LineOver)
}
