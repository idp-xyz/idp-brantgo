package paper

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Tax has its columns when a line or a charge bears any, and a discount its own when a line has one; a name
// that holds a separator or a line break stays in its cell.
func TestGoods(t *testing.T) {
	usd := kernel.MustCurrency("USD", 2)
	lines := []Line{
		{ID: "a", Code: "A-1", Name: "Panel | square\n60 x 60", Quantity: "10000", Unit: "PCS", UnitPrice: "1.2", PriceBasis: "1", Discount: "0",
			Sums: Sums{Net: "1200000", Tax: "0", Payable: "1200000"}},
		{ID: "b", Code: "B-1", Name: "Driver", Quantity: "1500.5", Unit: "KGM", UnitPrice: "12.345", PriceBasis: "1000", Discount: "0.05",
			Sums: Sums{Net: "1760", Tax: "229", Payable: "1989"}}}
	charges := []Charge{{Name: "Export packing", Included: true, LineID: "b", Sums: Sums{Net: "0", Tax: "0", Payable: "0"}},
		{Name: "Ocean freight", Sums: Sums{Net: "50000", Tax: "0", Payable: "50000"}},
		{Name: "Label", Included: true, Sums: Sums{Net: "0", Tax: "0", Payable: "0"}}}
	for language, want := range map[string]string{
		En: `Goods (amounts in USD):
No. | Item | Description | Quantity | Unit price | Discount | Net | Tax | Total
1 | A-1 | Panel / square 60 x 60 | 10,000 PCS | 1.20 | - | 12,000.00 | 0.00 | 12,000.00
2 | B-1 | Driver | 1,500.5 KGM | 12.345 per 1,000 KGM | 5% | 17.60 | 2.29 | 19.89

Charges (amounts in USD):
Charge | Basis | Net | Tax | Total
Export packing | included in line 2 | 0.00 | 0.00 | 0.00
Ocean freight | charged separately | 500.00 | 0.00 | 500.00
Label | included in the price | 0.00 | 0.00 | 0.00`,
		ZhCN: `货物（金额币种 USD）：
序号 | 货号 | 品名 | 数量 | 单价 | 折扣 | 净额 | 税额 | 合计
1 | A-1 | Panel / square 60 x 60 | 10,000 PCS | 1.20 | - | 12,000.00 | 0.00 | 12,000.00
2 | B-1 | Driver | 1,500.5 KGM | 12.345 每 1,000 KGM | 5% | 17.60 | 2.29 | 19.89

费用（金额币种 USD）：
费用 | 计收方式 | 净额 | 税额 | 合计
Export packing | 已含在第 2 行 | 0.00 | 0.00 | 0.00
Ocean freight | 另行计收 | 500.00 | 0.00 | 500.00
Label | 已含在价格中 | 0.00 | 0.00 | 0.00`,
	} {
		got, err := Goods(language, usd, lines, charges)
		if err != nil || strings.Join(got, "\n") != want {
			t.Errorf("%s: %v\n%s", language, err, strings.Join(got, "\n"))
		}
	}
	// Without a discount and without tax the table has neither column.
	plain, err := Goods(En, kernel.MustCurrency("JPY", 0), []Line{{Code: "A-1", Name: "Panel", Quantity: "10", Unit: "PCS", UnitPrice: "1200", Sums: Sums{Net: "12000", Tax: "0", Payable: "12000"}}}, nil)
	if err != nil || strings.Join(plain, "\n") != "Goods (amounts in JPY):\nNo. | Item | Description | Quantity | Unit price | Amount\n1 | A-1 | Panel | 10 PCS | 1,200 | 12,000" {
		t.Errorf("%v\n%s", err, strings.Join(plain, "\n"))
	}
	lines[0].Sums.Payable = "1.5"
	if _, err := Goods(En, usd, lines, charges); err == nil {
		t.Error("half a minor unit is printed")
	}
	charges[0].Sums.Net = "x"
	if _, err := Goods(En, usd, lines[1:], charges); err == nil {
		t.Error("a charge of x is printed")
	}
}

// A line has its place by its ID, counted as a person counts, whatever order the lines are given in; what is
// given stays as it was.
func TestGoodsInTheOrderOfTheirLines(t *testing.T) {
	given := []string{"L10", "L2", "L1", "L01", "M", "L2.b", "L2.a", "", "L99999999999999999999999", "L3"}
	lines := make([]Line, len(given))
	for i, id := range given {
		lines[i] = Line{ID: id, Code: "<" + id + ">", Quantity: "1", UnitPrice: "1", Sums: Sums{Net: "1", Tax: "0", Payable: "1"}}
	}
	got, err := Goods(En, kernel.MustCurrency("USD", 2), lines, []Charge{{Name: "Packing", Included: true, LineID: "L10", Sums: Sums{Net: "0", Tax: "0", Payable: "0"}}})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, row := range got[2 : 2+len(given)] {
		order = append(order, strings.Split(row, " | ")[1])
	}
	if s := strings.Join(order, ""); s != "<><L01><L1><L2><L2.a><L2.b><L3><L10><L99999999999999999999999><M>" {
		t.Error(s)
	}
	if last := got[len(got)-1]; last != "Packing | included in line 8 | 0.00" {
		t.Error(last)
	}
	if lines[0].ID != "L10" || lines[9].ID != "L3" {
		t.Error("the lines that were given are put in another order")
	}
}

func TestTotals(t *testing.T) {
	s := Sums{Net: "9780000", Tax: "0", Payable: "9780000"}
	en, err := Totals(En, kernel.MustCurrency("KWD", 3), s)
	zh, err2 := Totals(ZhCN, kernel.MustCurrency("KWD", 3), s)
	if err != nil || err2 != nil || strings.Join(en, "\n") != "Net: KWD 9,780.000\nTax: KWD 0.000\nTotal: KWD 9,780.000" ||
		strings.Join(zh, "\n") != "净额：KWD 9,780.000\n税额：KWD 0.000\n合计：KWD 9,780.000" {
		t.Error(err, err2, en, zh)
	}
	if _, err = Totals(En, kernel.MustCurrency("KWD", 3), Sums{}); err == nil {
		t.Error("no amounts are printed")
	}
}
