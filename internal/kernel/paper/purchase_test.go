package paper

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// A purchase order's lines have the supplier's code, the tax rate and the day of each delivery, in the order
// people count; prices by steps stand under the table, named by the numbers of their lines.
func TestPurchase(t *testing.T) {
	cny := kernel.MustCurrency("CNY", 2)
	lines := []PurchaseLine{
		{ID: "L10", Code: "LED-18W", Name: "LED panel | 18 W", Quantity: "1200", Unit: "PCS", TaxBasis: TaxInclusive, TaxRate: "0.13",
			Sums: Sums{Net: "1212389", Tax: "157611", Payable: "1370000"}, Day: "2027-02-20"},
		{ID: "L2", Code: "LED-12W", SupplierCode: "A-120", Name: "LED panel 12 W", Quantity: "10000", Unit: "PCS", UnitPrice: "860", PriceBasis: "100",
			TaxBasis: TaxInclusive, TaxRate: "0.13", Sums: Sums{Net: "7610619", Tax: "989381", Payable: "8600000"}, Day: "2027-02-10"}}
	prices := []PurchasePrices{{LineIDs: []string{"L10"}, Quantity: "1200", Unit: "PCS", PriceBasis: "1",
		Steps: []PriceStep{{"500", "12"}, {"700", "11"}}}}
	for language, want := range map[string]string{
		En: `Goods (amounts in CNY, unit prices including tax):
No. | Item | Your item | Description | Quantity | Unit price | Tax rate | Net | Tax | Total | Delivery
1 | LED-12W | A-120 | LED panel 12 W | 10,000 PCS | 860.00 per 100 PCS | 13% | 76,106.19 | 9,893.81 | 86,000.00 | 2027-02-10
2 | LED-18W | - | LED panel / 18 W | 1,200 PCS | by quantity, below | 13% | 12,123.89 | 1,576.11 | 13,700.00 | 2027-02-20

Unit price by quantity, line 2 (1,200 PCS):
Quantity | Unit price
500 PCS | 12.00
700 PCS | 11.00`,
		ZhCN: `货物（金额币种 CNY，单价含税）：
序号 | 货号 | 贵方货号 | 品名 | 数量 | 单价 | 税率 | 净额 | 税额 | 合计 | 交货日期
1 | LED-12W | A-120 | LED panel 12 W | 10,000 PCS | 860.00 每 100 PCS | 13% | 76,106.19 | 9,893.81 | 86,000.00 | 2027-02-10
2 | LED-18W | - | LED panel / 18 W | 1,200 PCS | 分段计价，见下 | 13% | 12,123.89 | 1,576.11 | 13,700.00 | 2027-02-20

分段单价，第 2 行（1,200 PCS）：
数量 | 单价
500 PCS | 12.00
700 PCS | 11.00`,
	} {
		out, err := Purchase(language, cny, lines, prices)
		if got := strings.Join(out, "\n"); err != nil || got != want {
			t.Errorf("%s: %v\n%s\nwant\n%s", language, err, got, want)
		}
	}

	// Lines priced together, prices that stand differently to the tax, a rate of zero and no tax at all.
	jpy := kernel.MustCurrency("JPY", 0)
	mixed := []PurchaseLine{
		{ID: "a", Code: "A", Name: "a", Quantity: "10", Unit: "PCS", TaxBasis: TaxExclusive, TaxRate: "0.1", Sums: Sums{"1000", "100", "1100"}, Day: "2027-01-01"},
		{ID: "b", Code: "B", Name: "b", Quantity: "20", Unit: "PCS", TaxBasis: TaxExclusive, TaxRate: "0", Sums: Sums{"2000", "0", "2000"}, Day: "2027-01-02"},
		{ID: "c", Code: "C", Name: "c", Quantity: "5", Unit: "PCS", UnitPrice: "1000", PriceBasis: "1", TaxBasis: "not_applicable", TaxRate: "0",
			Sums: Sums{"5000", "0", "5000"}, Day: "2027-01-03"}}
	out, err := Purchase(En, jpy, mixed, []PurchasePrices{{LineIDs: []string{"b", "a"}, Quantity: "30", Unit: "PCS", PriceBasis: "1",
		Steps: []PriceStep{{"30", "100"}}}})
	if got, want := strings.Join(out, "\n"), `Goods (amounts in JPY):
No. | Item | Description | Quantity | Unit price | Tax rate | Net | Tax | Total | Delivery
1 | A | a | 10 PCS | by quantity, below (excl. tax) | 10% | 1,000 | 100 | 1,100 | 2027-01-01
2 | B | b | 20 PCS | by quantity, below (excl. tax) | 0% | 2,000 | 0 | 2,000 | 2027-01-02
3 | C | c | 5 PCS | 1,000 | - | 5,000 | 0 | 5,000 | 2027-01-03

Unit price by quantity, lines 1 and 2 together (30 PCS):
Quantity | Unit price
30 PCS | 100`; err != nil || got != want {
		t.Errorf("%v\n%s\nwant\n%s", err, got, want)
	}
	out, err = Purchase(ZhCN, kernel.MustCurrency("KWD", 3), mixed[2:], nil)
	if got, want := strings.Join(out, "\n"), "货物（金额币种 KWD）：\n序号 | 货号 | 品名 | 数量 | 单价 | 金额 | 交货日期\n1 | C | c | 5 PCS | 1,000.000 | 5.000 | 2027-01-03"; err != nil ||
		got != want {
		t.Errorf("%v\n%s", err, got)
	}
}

// What cannot be printed whole is refused: no line, a line twice, no price or two, an amount that is none.
func TestPurchaseRefuses(t *testing.T) {
	c := kernel.MustCurrency("CNY", 2)
	good := PurchaseLine{ID: "a", UnitPrice: "1", Quantity: "1", Unit: "PCS", Sums: Sums{"100", "0", "100"}}
	unpriced, wrong := good, good
	unpriced.UnitPrice, wrong.Sums.Payable = "", "1.5"
	steps := []PriceStep{{"1", "1"}}
	for name, x := range map[string]struct {
		lines  []PurchaseLine
		prices []PurchasePrices
	}{
		"no line":           {nil, nil},
		"a line twice":      {[]PurchaseLine{good, good}, nil},
		"no price":          {[]PurchaseLine{unpriced}, nil},
		"two prices":        {[]PurchaseLine{good}, []PurchasePrices{{LineIDs: []string{"a"}, Steps: steps}}},
		"steps of no line":  {[]PurchaseLine{good}, []PurchasePrices{{LineIDs: []string{"b"}, Steps: steps}}},
		"steps of two sets": {[]PurchaseLine{unpriced}, []PurchasePrices{{LineIDs: []string{"a"}, Steps: steps}, {LineIDs: []string{"a"}, Steps: steps}}},
		"no step":           {[]PurchaseLine{unpriced}, []PurchasePrices{{LineIDs: []string{"a"}}}},
		"not minor units":   {[]PurchaseLine{wrong}, nil},
	} {
		if out, err := Purchase(En, c, x.lines, x.prices); err == nil {
			t.Errorf("%s: printed %v", name, out)
		}
	}
}

func TestLineNumbers(t *testing.T) {
	if n := LineNumbers([]string{"L10", "L2", "L1"}); n["L1"] != 1 || n["L2"] != 2 || n["L10"] != 3 {
		t.Fatal(n)
	}
	if NumberedLines(En, 4, 1, 2) != "lines 1, 2 and 4" || NumberedLines(En, 3) != "line 3" || NumberedLines(ZhCN, 2, 1) != "第 1、2 行" {
		t.Fatal(NumberedLines(En, 4, 1, 2), NumberedLines(ZhCN, 2, 1))
	}
	if Replaces(En, 1, "x") != "" || Replaces(En, 2, "2026-12-20") != "2, replaces revision 1 of 2026-12-20" ||
		Replaces(ZhCN, 3, "2026-12-20") != "第 3 版，代替 2026-12-20 的第 2 版" {
		t.Fatal(Replaces(En, 2, "2026-12-20"), Replaces(ZhCN, 3, "2026-12-20"))
	}
}
