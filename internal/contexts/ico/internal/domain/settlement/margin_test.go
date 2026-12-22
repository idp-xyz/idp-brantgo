package settlement

import (
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The trade of these tests: the seller sells 100 of L1 and 33 of L2 inside at 3.5525 USD (355.25 and 117.23 USD). They
// cost it 1,800.00 and 600.00 CNY and 150.00 CNY of charges; one CNY is 0.140845 USD. The buyer sells them outside at
// 4.0833… USD (100 for 408.33, 33 for 134.75 USD) and paid 20.00 USD of charges. The group counts in USD.
func trade(t *testing.T) (*Settlement, *SellerResult) {
	t.Helper()
	result := &SellerResult{Currency: seal.CurrencyOf(cny), Rate: &Rate{ConfigID: "fx.cny", Revision: 2, From: "CNY", To: "USD", Value: "0.140845"},
		CostOfSalesMinor: "240000", WriteOffsMinor: "0", ChargesMinor: "15000", FXDifferenceMinor: "-1000",
		Lines: []LineCost{{LineID: "L1", CostMinor: "180000"}, {LineID: "L2", CostMinor: "60000"}}}
	seller := statement(t, 1, row("SH-1", "ship.1", "L1", "100", 35525, 0, 0), row("SH-1", "ship.1", "L2", "33", 11723, 0, 0))
	buyer := statement(t, 1, row("SH-1", "", "L1", "100", 35525, 0, 0), row("SH-1", "", "L2", "33", 11723, 0, 0))
	s := stated(t, seller, buyer)
	s.Seller.Seller = &SellerFigures{Result: result}
	s.Buyer.Buyer = outside("0", "0", "2000")
	return s, result
}

func outside(sales, credits, charges string, sold ...string) *BuyerFigures {
	f := &BuyerFigures{Currency: seal.CurrencyOf(usd), Pair: BuyerResult{SalesMinor: sales, CreditsMinor: credits, ChargesMinor: charges, WriteOffsMinor: "0", FXDifferenceMinor: "0"}}
	for i, q := range sold {
		f.Sold = append(f.Sold, LineQuantity{LineID: []string{"L1", "L2"}[i], Quantity: q})
	}
	f.Order = OrderResult{BuyerResult: f.Pair, OrderID: "order.hk", InternalOrders: []string{"io"}, OtherCostMinor: "0"}
	return f
}

func amount(m *kernel.Money) string {
	if m == nil {
		return "-"
	}
	return m.Amount()
}

func check(t *testing.T, name string, g Group, revenue, buyerCosts, sellerCosts, held, unrealised, margin string, open ...string) {
	t.Helper()
	got := []string{amount(g.Revenue), amount(g.BuyerCosts), amount(g.SellerCosts), amount(g.Held), amount(g.Unrealised), amount(g.Margin)}
	if !slices.Equal(got, []string{revenue, buyerCosts, sellerCosts, held, unrealised, margin}) || !slices.Equal(g.Open, open) {
		t.Errorf("%s: revenue, costs, held, unrealised, margin %q, open %q", name, got, g.Open)
	}
}

func TestTheGroupEarnsWhenTheGoodsAreSoldOutside(t *testing.T) {
	s, result := trade(t)
	group := func() Group {
		t.Helper()
		g, err := GroupOf(*s, seal.CurrencyOf(usd), result)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	// Nothing is sold outside. The seller's costs are 2,550.00 CNY × 0.140845 = 359.15 (359.15475). All 472.48 USD of
	// goods are held and the profit in them is 472.48 − 2,400.00 × 0.140845 = 472.48 − 338.028 = 134.45 (134.452).
	// What is left is the charges: 0 − 20.00 − 359.15 + 472.48 − 134.45 = −41.12.
	check(t, "before", group(), "0.00", "20.00", "359.15", "472.48", "134.45", "-41.12")
	if g := group(); amount(g.InternalSale) != "472.48" || !g.InternalSale.Equal(*g.InternalPurchase) || amount(g.SellerFX) != "-1.41" {
		t.Errorf("internal %s %s, exchange difference %s", amount(g.InternalSale), amount(g.InternalPurchase), amount(g.SellerFX))
	}
	// 60 of L1 are sold outside for 245.00: held are 355.25 × 40 ⁄ 100 + 117.23 = 259.33, their cost is (1,800.00 × 40 ⁄ 100
	// + 600.00) × 0.140845 = 185.9154, the profit in them 73.41 (73.4146): 245.00 − 20.00 − 359.15 + 259.33 − 73.41 = 51.77.
	s.Buyer.Buyer = outside("24500", "0", "2000", "60")
	check(t, "on the way", group(), "245.00", "20.00", "359.15", "259.33", "73.41", "51.77")
	if l := group().Lines; len(l) != 2 || l[0] != (GroupLine{LineID: "L1", SoldInside: "100", SoldOut: "60", Held: "40"}) || l[1].Held != "33" {
		t.Errorf("lines %+v", l)
	}
	// Everything is sold outside for 543.08, of which 3.08 were credited: 540.00 − 20.00 − 359.15 = 160.85.
	s.Buyer.Buyer = outside("54308", "308", "2000", "100", "33")
	check(t, "after", group(), "540.00", "20.00", "359.15", "0.00", "0.00", "160.85")
}

func TestThereIsNoMarginWhereAFigureIsMissing(t *testing.T) {
	group := func(s *Settlement, r *SellerResult) Group {
		t.Helper()
		g, err := GroupOf(*s, seal.CurrencyOf(usd), r)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	s, result := trade(t)
	s.Buyer.Buyer = outside("54308", "0", "2000", "100", "33")
	check(t, "not disclosed", group(s, nil), "543.08", "20.00", "-", "0.00", "-", "-", OpenNotDisclosed)
	s.Buyer.Entries[0].AmountMinor = "35526"
	check(t, "one cent", group(s, result), "543.08", "20.00", "359.15", "0.00", "0.00", "-", OpenInternalDiffers)
	s.Buyer.Entries[0].AmountMinor, s.Buyer.Entries[0].Quantity = "35525", "101"
	check(t, "one piece", group(s, result), "543.08", "20.00", "359.15", "0.00", "0.00", "-", OpenInternalDiffers)
	s.Buyer.Entries[0].Quantity = "100"
	s.Buyer.Buyer.Sold[0].Quantity = "101"
	check(t, "more sold outside than inside", group(s, result), "543.08", "20.00", "359.15", "0.00", "0.00", "-", OpenSoldMore)
	s.Buyer.Buyer.Sold[0].Quantity = "100"
	s.Buyer.Buyer.Gaps, s.Seller.Seller.Gaps = 1, 2
	check(t, "open points", group(s, result), "543.08", "20.00", "359.15", "0.00", "0.00", "-", OpenSellerGaps, OpenBuyerGaps)
	s, result = trade(t)
	s.Buyer = nil
	check(t, "the buyer said nothing", group(s, result), "-", "-", "359.15", "-", "-", "-", OpenBuyerNotStated)
	s, _ = trade(t)
	s.Seller = nil
	check(t, "the seller said nothing", group(s, nil), "0.00", "20.00", "-", "-", "-", "-", OpenSellerNotStated)
}

// The margin does not rest on the exchange differences: one that is not known is absent, and the margin is what it was.
func TestAnExchangeDifferenceThatIsNotKnownIsAbsent(t *testing.T) {
	s, result := trade(t)
	result.FXDifferenceMinor = ""
	g, err := GroupOf(*s, seal.CurrencyOf(usd), result)
	if err != nil || g.SellerFX != nil || amount(g.BuyerFX) != "0.00" {
		t.Fatalf("%+v %v", g, err)
	}
	check(t, "the seller's is not known", g, "0.00", "20.00", "359.15", "472.48", "134.45", "-41.12")
	f := external()
	f.FXDifference = nil
	b, gaps, err := Buyer(f, "io.1")
	if err != nil || len(gaps) != 0 || b.Pair.FXDifferenceMinor != "" || b.Order.FXDifferenceMinor != "" || b.Pair.ChargesMinor != "2000" {
		t.Fatalf("%+v %v %v", b, gaps, err)
	}
	s.Buyer.Buyer = &b
	if g, err = GroupOf(*s, seal.CurrencyOf(usd), result); err != nil || g.BuyerFX != nil || g.Margin == nil {
		t.Fatalf("%+v %v", g, err)
	}
}

// The agreement is in USD and the group counts in CNY: internal prices come by the agreement's rate, the buyer's figures
// by its own.
func TestThreeCurrencies(t *testing.T) {
	s, result := trade(t)
	result.Rate = nil
	s.Seller.Seller.AgreementRate = &Rate{From: "USD", To: "CNY", Value: "7.1"}
	s.Buyer.Buyer = outside("24500", "0", "2000", "60")
	s.Buyer.Buyer.Rate = &Rate{From: "USD", To: "CNY", Value: "7.2"}
	g, err := GroupOf(*s, seal.CurrencyOf(cny), result)
	if err != nil {
		t.Fatal(err)
	}
	// 245.00 × 7.2 = 1,764.00; 20.00 × 7.2 = 144.00; 2,550.00; held 259.33 × 7.1 = 1,841.243; the profit in it
	// 1,841.243 − 1,320.00 = 521.243: 1,764.00 − 144.00 − 2,550.00 + 1,841.24 − 521.24 = 390.00.
	check(t, "in CNY", g, "1764.00", "144.00", "2550.00", "1841.24", "521.24", "390.00")
}

// external is an order of 100 of L1 for 408.33 and 50 of L2 for 204.17 USD. The internal order io.1 has 60 of L1, io.2 40 of
// L1; L2 is bought from a factory by c.9. Sold are 60 and 20 of L1 from io.1 and io.2 and 30 of L2.
func external() ExternalFacts {
	cost := func(minor int64) *kernel.Money { v := m(usd, minor); return &v }
	return ExternalFacts{OrderID: "order.hk", Currency: usd, Sales: m(usd, 44917), Credits: m(usd, 1000), Charges: m(usd, 5001), WriteOffs: m(usd, 0), FXDifference: cost(-101),
		CostOfSales: map[string]kernel.Money{"L1": m(usd, 28420), "L2": m(usd, 6000)},
		Lines:       []OrderedLine{{LineID: "L1", Quantity: dec("100"), Net: m(usd, 40833).Decimal()}, {LineID: "L2", Quantity: dec("50"), Net: m(usd, 20417).Decimal()}},
		Sold: []SoldLine{{LineID: "L1", CommitmentID: "c.1", Quantity: dec("60"), Net: m(usd, 24500).Decimal(), Credited: m(usd, 1000).Decimal()},
			{LineID: "L1", CommitmentID: "c.2", Quantity: dec("20"), Net: m(usd, 8167).Decimal(), Credited: m(usd, 0).Decimal()},
			{LineID: "L2", CommitmentID: "c.9", Quantity: dec("30"), Net: m(usd, 12250).Decimal(), Credited: m(usd, 0).Decimal()}},
		Purchased: []PurchasedLine{{LineID: "L1", CommitmentID: "c.1", Quantity: dec("60"), Cost: cost(21315)}, {LineID: "L1", CommitmentID: "c.2", Quantity: dec("40"), Cost: cost(14210)},
			{LineID: "L2", CommitmentID: "c.9", Quantity: dec("50"), Cost: cost(10000)}},
		Pairs: []Pair{{InternalOrderID: "io.1", Commitments: []string{"c.1"}, Lines: map[string]kernel.Decimal{"L1": dec("60")}},
			{InternalOrderID: "io.2", Commitments: []string{"c.2"}, Lines: map[string]kernel.Decimal{"L1": dec("40")}}}}
}

func TestTheBuyersFiguresOfAnInternalOrder(t *testing.T) {
	one, gaps, err := Buyer(external(), "io.1")
	if err != nil || len(gaps) != 0 {
		t.Fatal(gaps, err)
	}
	two, _, err := Buyer(external(), "io.2")
	if err != nil {
		t.Fatal(err)
	}
	// The value ordered is 244.998, 163.332 and 204.17 of 612.50: of 50.01 charges 20.0038…, 13.3360… and 16.6702…; the
	// cent that is left goes to the largest remainder, the first internal order's.
	if one.Pair != (BuyerResult{SalesMinor: "24500", CreditsMinor: "1000", ChargesMinor: "2000", WriteOffsMinor: "0", FXDifferenceMinor: "-40"}) {
		t.Errorf("io.1 %+v", one.Pair)
	}
	if two.Pair != (BuyerResult{SalesMinor: "8167", CreditsMinor: "0", ChargesMinor: "1334", WriteOffsMinor: "0", FXDifferenceMinor: "-27"}) {
		t.Errorf("io.2 %+v", two.Pair)
	}
	if len(one.Sold) != 1 || one.Sold[0] != (LineQuantity{LineID: "L1", Quantity: "60"}) || two.Sold[0].Quantity != "20" {
		t.Errorf("sold %+v %+v", one.Sold, two.Sold)
	}
	// The other goods cost 60.00: L2 has no internal order, so its cost of sales is the result's.
	if o := one.Order; o.OtherCostMinor != "6000" || o.SalesMinor != "44917" || !slices.Equal(o.InternalOrders, []string{"io.1", "io.2"}) || !sameOrder(&one, &two) {
		t.Errorf("order %+v", o)
	}
	// A factory sells 30 of L1 beside the internal orders for 90.00, of which 10 are sold: 30.00 more.
	f := external()
	nine := m(usd, 9000)
	f.Purchased = append(f.Purchased, PurchasedLine{LineID: "L1", CommitmentID: "c.8", Quantity: dec("30"), Cost: &nine})
	f.Sold = append(f.Sold, SoldLine{LineID: "L1", CommitmentID: "c.8", Quantity: dec("10"), Net: m(usd, 4083).Decimal(), Credited: m(usd, 0).Decimal()})
	if b, gaps, err := Buyer(f, "io.1"); err != nil || len(gaps) != 0 || b.Order.OtherCostMinor != "9000" {
		t.Errorf("%+v %v %v", b.Order, gaps, err)
	}
	// Goods from stock beside them have no cost of their own here: the figures say so.
	f = external()
	f.Sold = append(f.Sold, SoldLine{LineID: "L1", Quantity: dec("10"), Net: m(usd, 4083).Decimal(), Credited: m(usd, 0).Decimal()})
	if _, gaps, err := Buyer(f, "io.1"); err != nil || len(gaps) != 1 {
		t.Errorf("%v %v", gaps, err)
	}
}

func TestTheGroupsMarginOfAnExternalOrder(t *testing.T) {
	part := func(id string, document string, quantity string, inside, cost int64) OrderPart {
		t.Helper()
		result := &SellerResult{Currency: seal.CurrencyOf(usd), CostOfSalesMinor: m(usd, cost).MinorString(), WriteOffsMinor: "0", ChargesMinor: "0", FXDifferenceMinor: "0",
			Lines: []LineCost{{LineID: "L1", CostMinor: m(usd, cost).MinorString()}}}
		s := stated(t, statement(t, 1, row(document, document, "L1", quantity, inside, 0, 0)), statement(t, 1, row(document, "", "L1", quantity, inside, 0, 0)))
		b, _, err := Buyer(external(), id)
		if err != nil {
			t.Fatal(err)
		}
		s.Seller.Seller, s.Buyer.Buyer = &SellerFigures{Result: result}, &b
		return OrderPart{InternalOrderID: id, Settlement: *s, GroupCurrency: seal.CurrencyOf(usd), Result: result}
	}
	parts := []OrderPart{part("io.1", "SH-1", "60", 21315, 15000), part("io.2", "SH-2", "40", 14210, 10000)}
	g, err := GroupOfOrder(parts)
	if err != nil {
		t.Fatal(err)
	}
	// 449.17 − 10.00 = 439.17 outside; charges 50.01 and other goods 60.00; the sellers' goods cost 250.00. Of io.2 20 of 40
	// are held: 71.05, with 71.05 − 50.00 = 21.05 profit in it. 439.17 − 110.01 − 250.00 + 71.05 − 21.05 = 129.16.
	check(t, "the order", g, "439.17", "110.01", "250.00", "71.05", "21.05", "129.16")
	// A statement of another state of the order, or an internal order that was placed since, gives no margin.
	parts[0].Settlement.Buyer.Buyer.Order.ChargesMinor = "5002"
	if g, err = GroupOfOrder(parts); err != nil || g.Margin != nil || !slices.Equal(g.Open, []string{OpenOtherOrderState}) {
		t.Fatalf("%+v %v", g, err)
	}
	parts[0].Settlement.Buyer.Buyer.Order.ChargesMinor = "5001"
	if g, err = GroupOfOrder(parts[:1]); err != nil || g.Margin != nil || !slices.Equal(g.Open, []string{OpenOtherOrderState}) {
		t.Fatalf("%+v %v", g, err)
	}
	parts[1].GroupCurrency = seal.CurrencyOf(cny)
	if g, err = GroupOfOrder(parts); err != nil || g.Margin != nil || g.Revenue != nil || !slices.Equal(g.Open, []string{OpenCurrencies}) {
		t.Fatalf("%+v %v", g, err)
	}
}
