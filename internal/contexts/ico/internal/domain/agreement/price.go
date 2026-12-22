package agreement

import (
	"slices"
	"strconv"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Rules by which an internal unit price is found (ICO-INV-004).
const (
	ResaleMinus = "resale_minus" // the buyer's external unit price less Ratio
	CostPlus    = "cost_plus"    // the seller's stated unit cost plus Ratio
	Stated      = "stated"       // the unit price of the list
)

// Rules are all of them.
var Rules = []string{ResaleMinus, CostPlus, Stated}

// PriceRule is how the agreement finds an internal unit price, rounded once, HALF_UP, to Digits decimals. Ratio is 0
// to 1. Items are the seller's unit costs (cost_plus) or the unit prices (stated) in the agreement's currency, by SKU
// and unit.
type PriceRule struct {
	Rule   string `json:"rule"`
	Ratio  string `json:"ratio,omitempty"`
	Digits int    `json:"digits"`
	Items  []Item `json:"items,omitempty"`
}

// Item is the amount of one unit of a SKU.
type Item struct {
	SkuID  string `json:"sku_id"`
	UnitID string `json:"unit_id"`
	Amount string `json:"amount"`
}

// Goods are what a line of the buyer's external order sells: the SKU, its unit, and the external unit price per
// PriceBasisQuantity units less DiscountRatio in Currency.
type Goods struct {
	SkuID    string
	UnitID   string
	External External
}

// External is an external unit price as the order states it.
type External struct {
	Currency           string `json:"currency"`
	UnitPrice          string `json:"unit_price"`
	PriceBasisQuantity string `json:"price_basis_quantity"`
	DiscountRatio      string `json:"discount_ratio"`
}

// Derivation is how an internal unit price was found: from External (resale_minus) or from Amount, the stated cost or
// price.
type Derivation struct {
	Rule     string    `json:"rule"`
	External *External `json:"external,omitempty"`
	Amount   string    `json:"amount,omitempty"`
	Ratio    string    `json:"ratio,omitempty"`
	Digits   int       `json:"digits"`
}

// PriceOf returns the internal price of one unit of g by t and how it was found. This is the only rounding of a unit
// price: HALF_UP to the rule's digits.
func (t Terms) PriceOf(g Goods) (kernel.Decimal, Derivation, error) {
	d := Derivation{Rule: t.Price.Rule, Ratio: t.Price.Ratio, Digits: t.Price.Digits}
	var from kernel.Decimal
	var err error
	if t.Price.Rule == ResaleMinus {
		if g.External.Currency != t.Currency.Code {
			return from, d, kernel.Reject(kernel.CodeReferenceInvalid, "/args/order_id", "The external order is in "+g.External.Currency+
				", the agreement in "+t.Currency.Code+": a price less a percentage needs one currency")
		}
		e := g.External
		d.External = &e
		if from, err = e.net(); err != nil {
			return from, d, err
		}
	} else {
		i := slices.IndexFunc(t.Price.Items, func(i Item) bool { return i.SkuID == g.SkuID && i.UnitID == g.UnitID })
		if i < 0 {
			return from, d, kernel.Reject(kernel.CodeReferenceInvalid, "/args/lines", "The agreement states no amount for SKU "+g.SkuID+" in "+g.UnitID)
		}
		d.Amount = t.Price.Items[i].Amount
		if from, err = kernel.ParseDecimal(d.Amount, kernel.PriceFormat); err != nil {
			return from, d, err
		}
	}
	if t.Price.Rule != Stated {
		r, err := kernel.ParseRatio(t.Price.Ratio)
		if err != nil {
			return from, d, err
		}
		if t.Price.Rule == ResaleMinus {
			from = from.Mul(r.Complement().Decimal())
		} else {
			from = from.Mul(kernel.DecimalFromInt(1).Add(r.Decimal()))
		}
	}
	price := from.RoundHalfUp(t.Price.Digits)
	if price.Sign() <= 0 {
		return price, d, kernel.Reject(kernel.CodeReferenceInvalid, "/args/lines", "The agreement gives SKU "+g.SkuID+" no price above zero at "+
			strconv.Itoa(t.Price.Digits)+" decimals")
	}
	return price, d, nil
}

// net returns the exact price of one unit after the discount.
func (e External) net() (kernel.Decimal, error) {
	return UnitPrice(e.UnitPrice, e.PriceBasisQuantity, e.DiscountRatio)
}

// UnitPrice returns the exact price of one unit of a document line: price per basis units less the discount ratio
// ("" for none).
func UnitPrice(price, basis, discount string) (kernel.Decimal, error) {
	p, err := kernel.ParseDecimal(price, kernel.PriceFormat)
	if err != nil {
		return p, err
	}
	b, err := kernel.ParseDecimal(basis, kernel.QuantityFormat)
	if err != nil {
		return p, err
	}
	if p, err = p.Quo(b); err != nil || discount == "" {
		return p, err
	}
	r, err := kernel.ParseRatio(discount)
	if err != nil {
		return p, err
	}
	return p.Mul(r.Complement().Decimal()), nil
}
