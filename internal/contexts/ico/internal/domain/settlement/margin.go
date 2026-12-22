package settlement

import (
	"cmp"
	"slices"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Why there is no group margin.
const (
	OpenSellerNotStated = "seller_not_stated"           // the seller has not stated its figures
	OpenBuyerNotStated  = "buyer_not_stated"            // the buyer has not
	OpenNotDisclosed    = "seller_cost_not_disclosed"   // the agreement keeps the seller's cost from the reader's company
	OpenInternalDiffers = "internal_amounts_differ"     // the internal sale and purchase do not cancel exactly
	OpenSoldMore        = "sold_outside_exceeds"        // the buyer sold more of a line outside than it was sold inside
	OpenSellerGaps      = "seller_result_incomplete"    // the seller's confirmed result leaves points open
	OpenBuyerGaps       = "buyer_result_incomplete"     // the buyer's does
	OpenOtherOrderState = "statements_of_other_figures" // the buyer's statements on one external order are of different states of it
	OpenCurrencies      = "several_group_currencies"    // the internal orders of one external order have several
)

// Group is what the group earned on an internal order, or on an external order with all its internal orders, in the
// group's currency (合并经营毛利, ICO-INV-008):
//
//	Margin = Revenue − BuyerCosts − SellerCosts + Held − Unrealised
//
// Revenue is what the buyer sold outside less credits. BuyerCosts and SellerCosts are what each company paid outside
// the group: the seller's cost of the goods it sold to the buyer, whether the buyer sold them on or not. The internal
// sale and the internal purchase, in the agreement's currency, are the same amount and cancel. Held is the internal
// price of the goods the seller has sold inside and the buyer not yet outside — on a standing sales statement of the
// seller, on none of the buyer — and Unrealised the profit in it, the internal price less the seller's cost of those
// goods: what is left of Held after it, their cost, is still the group's stock and not a cost of its sales. Each
// company's amounts are converted once and Unrealised is rounded once, HALF_UP. A member that is nil is not known, and
// Open says why; it is never zero for that. Exchange differences are listed beside the margin, as each result has them,
// and one that is not known does not keep the margin open.
//
// NOT VERIFIED: no auditor confirmed this elimination. It is management information, not a statutory consolidated
// account, and posts nothing.
type Group struct {
	Currency         kernel.Currency
	Revenue          *kernel.Money
	BuyerCosts       *kernel.Money
	SellerCosts      *kernel.Money
	InternalSale     *kernel.Money
	InternalPurchase *kernel.Money
	Held             *kernel.Money
	Unrealised       *kernel.Money
	Margin           *kernel.Money
	BuyerFX          *kernel.Money
	SellerFX         *kernel.Money
	Lines            []GroupLine
	Open             []string
}

// GroupLine is a line of the internal order: what the seller has sold inside and the buyer outside.
type GroupLine struct {
	LineID     string
	SoldInside string
	SoldOut    string
	Held       string
}

// factor returns what r multiplies by, 1 without a rate.
func (r *Rate) factor() (kernel.Decimal, error) {
	if r == nil {
		return kernel.DecimalFromInt(1), nil
	}
	return kernel.ParseDecimal(r.Value, kernel.FactorFormat)
}

// figures collects the first error of reading and adding stated amounts.
type figures struct{ err error }

func (x *figures) minor(c seal.Currency, minors ...string) kernel.Decimal {
	var sum kernel.Decimal
	cur, err := c.Kernel()
	for _, s := range minors {
		var m kernel.Money
		if err == nil {
			m, err = kernel.ParseMinor(cur, s)
		}
		sum = sum.Add(m.Decimal())
	}
	x.keep(err)
	return sum
}

func (x *figures) factor(r *Rate) kernel.Decimal {
	f, err := r.factor()
	x.keep(err)
	return f
}

func (x *figures) round(c kernel.Currency, d kernel.Decimal) *kernel.Money {
	m, err := kernel.RoundMoney(c, d)
	x.keep(err)
	return &m
}

// difference is the exchange difference minor of currency c at rate in currency to, nil while it is not known.
func (x *figures) difference(to kernel.Currency, c seal.Currency, minor string, rate kernel.Decimal) *kernel.Money {
	if minor == "" {
		return nil
	}
	return x.round(to, x.minor(c, minor).Mul(rate))
}

func (x *figures) keep(err error) {
	if x.err == nil {
		x.err = err
	}
}

// inside is what one company has of the internal order: by line, and in total.
type inside struct {
	quantity, amount map[string]kernel.Decimal
	total            kernel.Decimal
}

func (x *figures) inside(s *Statement) inside {
	in := inside{quantity: map[string]kernel.Decimal{}, amount: map[string]kernel.Decimal{}}
	for _, e := range s.Entries {
		q, err := kernel.ParseDecimal(e.Quantity, kernel.QuantityFormat)
		x.keep(err)
		a := x.minor(s.Currency, e.AmountMinor).Sub(x.minor(s.Currency, e.CreditedMinor))
		in.quantity[e.LineID], in.amount[e.LineID] = in.quantity[e.LineID].Add(q), in.amount[e.LineID].Add(a)
		in.total = in.total.Add(a)
	}
	return in
}

// GroupOf derives the group's margin on the internal order of s in the group currency. result is the seller's figures as
// the reader's company knows them, nil when it does not.
func GroupOf(s Settlement, group seal.Currency, result *SellerResult) (Group, error) {
	var x figures
	cur, err := group.Kernel()
	g := Group{Currency: cur}
	x.keep(err)
	var sold, bought inside
	if s.Seller == nil {
		g.Open = append(g.Open, OpenSellerNotStated)
	} else {
		sold = x.inside(&s.Seller.Statement)
		c, err := s.Seller.Currency.Kernel()
		x.keep(err)
		g.InternalSale = x.round(c, sold.total)
		if s.Seller.Seller.Gaps > 0 {
			g.Open = append(g.Open, OpenSellerGaps)
		}
		if result == nil {
			g.Open = append(g.Open, OpenNotDisclosed)
		} else {
			f := x.factor(result.Rate)
			g.SellerCosts = x.round(cur, x.minor(result.Currency, result.CostOfSalesMinor, result.WriteOffsMinor, result.ChargesMinor).Mul(f))
			g.SellerFX = x.difference(cur, result.Currency, result.FXDifferenceMinor, f)
		}
	}
	if s.Buyer == nil {
		g.Open = append(g.Open, OpenBuyerNotStated)
	} else {
		bought = x.inside(&s.Buyer.Statement)
		c, err := s.Buyer.Currency.Kernel()
		x.keep(err)
		g.InternalPurchase = x.round(c, bought.total)
		x.buyer(&g, s.Buyer.Buyer, s.Buyer.Buyer.Pair, "0")
	}
	if s.Seller != nil && s.Buyer != nil {
		x.held(&g, s, sold, bought, result)
	}
	return g.close(&x)
}

// buyer fills what the buyer sold outside and what that cost it outside, otherCost in its result's currency included.
func (x *figures) buyer(g *Group, f *BuyerFigures, r BuyerResult, otherCost string) {
	rate := x.factor(f.Rate)
	g.Revenue = x.round(g.Currency, x.minor(f.Currency, r.SalesMinor).Sub(x.minor(f.Currency, r.CreditsMinor)).Mul(rate))
	g.BuyerCosts = x.round(g.Currency, x.minor(f.Currency, r.ChargesMinor, r.WriteOffsMinor, otherCost).Mul(rate))
	g.BuyerFX = x.difference(g.Currency, f.Currency, r.FXDifferenceMinor, rate)
	if f.Gaps > 0 {
		g.Open = append(g.Open, OpenBuyerGaps)
	}
}

// held fills what the buyer holds of the goods sold to it, and the profit in it.
func (x *figures) held(g *Group, s Settlement, sold, bought inside, result *SellerResult) {
	outside := map[string]kernel.Decimal{}
	for _, l := range s.Buyer.Buyer.Sold {
		q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
		x.keep(err)
		outside[l.LineID] = q
	}
	cost := map[string]kernel.Decimal{}
	rate := x.factor(s.Seller.Seller.AgreementRate)
	costRate := kernel.DecimalFromInt(1)
	if result != nil {
		costRate = x.factor(result.Rate)
		for _, l := range result.Lines {
			cost[l.LineID] = x.minor(result.Currency, l.CostMinor)
		}
	}
	lines := map[string]bool{}
	for _, m := range []map[string]kernel.Decimal{sold.quantity, bought.quantity, outside} {
		for l := range m {
			lines[l] = true
		}
	}
	same := g.InternalSale.Equal(*g.InternalPurchase)
	more := false
	var held, unrealised kernel.Decimal
	for l := range lines {
		q, out := sold.quantity[l], outside[l]
		same = same && q.Equal(bought.quantity[l])
		rest := q.Sub(out)
		g.Lines = append(g.Lines, GroupLine{LineID: l, SoldInside: q.String(), SoldOut: out.String(), Held: rest.String()})
		if rest.Sign() < 0 {
			more = true
		}
		if rest.Sign() <= 0 {
			continue
		}
		part, err := rest.Quo(q)
		x.keep(err)
		price := sold.amount[l].Mul(rate)
		held = held.Add(price.Mul(part))
		unrealised = unrealised.Add(price.Sub(cost[l].Mul(costRate)).Mul(part))
	}
	slices.SortFunc(g.Lines, func(a, b GroupLine) int { return cmp.Compare(a.LineID, b.LineID) })
	if more {
		g.Open = append(g.Open, OpenSoldMore)
	}
	if !same {
		g.Open = append(g.Open, OpenInternalDiffers)
	}
	g.Held = x.round(g.Currency, held)
	if result != nil {
		g.Unrealised = x.round(g.Currency, unrealised)
	}
}

// OrderPart is one internal order of an external order as GroupOfOrder adds it.
type OrderPart struct {
	InternalOrderID string
	Settlement      Settlement
	GroupCurrency   seal.Currency
	Result          *SellerResult // as in GroupOf
}

// GroupOfOrder derives the group's margin on the buyer's whole external order, whose internal orders are parts: what the
// order as a whole sold and cost outside, the goods bought outside the group among it, and of each internal order the
// seller's costs and the goods held. The buyer's statements on all of them are of one state of the order, or there is
// no margin.
func GroupOfOrder(parts []OrderPart) (Group, error) {
	var x figures
	cur, err := parts[0].GroupCurrency.Kernel()
	x.keep(err)
	g := Group{Currency: cur}
	open := func(why string) {
		if !slices.Contains(g.Open, why) {
			g.Open = append(g.Open, why)
		}
	}
	var latest *Stated
	ids := make([]string, len(parts))
	for i, p := range parts {
		ids[i] = p.InternalOrderID
		if p.GroupCurrency != parts[0].GroupCurrency {
			return Group{Currency: cur, Open: []string{OpenCurrencies}}, x.err
		}
		if b := p.Settlement.Buyer; b != nil && (latest == nil || latest.AsOf.Before(b.AsOf)) {
			latest = b
		}
	}
	slices.Sort(ids)
	zero := func() *kernel.Money { return x.round(cur, kernel.Decimal{}) }
	g.SellerCosts, g.SellerFX, g.Held, g.Unrealised = zero(), zero(), zero(), zero()
	add := func(sum **kernel.Money, m *kernel.Money) {
		if *sum == nil || m == nil {
			*sum = nil
			return
		}
		*sum = x.round(cur, (*sum).Decimal().Add(m.Decimal()))
	}
	for _, p := range parts {
		one, err := GroupOf(p.Settlement, p.GroupCurrency, p.Result)
		x.keep(err)
		for _, why := range one.Open {
			open(why)
		}
		add(&g.SellerCosts, one.SellerCosts)
		add(&g.SellerFX, one.SellerFX)
		add(&g.Held, one.Held)
		add(&g.Unrealised, one.Unrealised)
		if b := p.Settlement.Buyer; b != nil && !sameOrder(b.Buyer, latest.Buyer) {
			open(OpenOtherOrderState)
		}
	}
	if latest != nil {
		if !slices.Equal(latest.Buyer.Order.InternalOrders, ids) {
			open(OpenOtherOrderState)
		}
		order := *latest.Buyer
		order.Gaps = 0 // named by its part
		x.buyer(&g, &order, order.Order.BuyerResult, order.Order.OtherCostMinor)
	}
	return g.close(&x)
}

// sameOrder reports whether two of the buyer's statements are of one state of its external order.
func sameOrder(a, b *BuyerFigures) bool {
	ha, errA := seal.HashOf([]any{a.Order, a.Currency, a.Rate})
	hb, errB := seal.HashOf([]any{b.Order, b.Currency, b.Rate})
	return errA == nil && errB == nil && ha == hb
}

// close gives g its margin unless something is open.
func (g Group) close(x *figures) (Group, error) {
	if len(g.Open) == 0 && x.err == nil {
		m := g.Revenue.Decimal().Sub(g.BuyerCosts.Decimal()).Sub(g.SellerCosts.Decimal()).Add(g.Held.Decimal()).Sub(g.Unrealised.Decimal())
		g.Margin = x.round(g.Currency, m)
	}
	return g, x.err
}
