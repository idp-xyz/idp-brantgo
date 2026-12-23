package paper

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Line is one line of goods as a paper prints it: the item's code and name, the quantity and unit, the unit
// price with its price basis quantity ("" for one unit) and discount ratio, and the line's amounts in minor
// units. ID is what a Charge names it by and what gives a line its place; it is not printed.
type Line struct {
	ID         string
	Code       string
	Name       string
	Quantity   string
	Unit       string
	UnitPrice  string
	PriceBasis string
	Discount   string
	Sums       Sums
}

// Charge is a charge as a paper prints it: its name, the line whose price includes it (Included, with
// LineID) and its amounts in minor units.
type Charge struct {
	Name     string
	Included bool
	LineID   string
	Sums     Sums
}

// Sums are the net, tax and payable amounts of a line, a charge or a document in minor units.
type Sums struct {
	Net, Tax, Payable string
}

func (s Sums) taxed() bool { return strings.Trim(s.Tax, "0") != "" }

type goodsWords struct {
	goods, charges, closing                                                            string
	number, item, description, quantity, price, discount, amount, net, tax, total, per string
	charge, basis, separate, inLine, inPrice                                           string
	netTotal, taxTotal, totalTotal                                                     string
}

var goodsLayouts = map[string]goodsWords{
	En: {goods: "Goods (amounts in ", charges: "Charges (amounts in ", closing: "):", number: "No.", item: "Item", description: "Description",
		quantity: "Quantity", price: "Unit price", discount: "Discount", amount: "Amount", net: "Net", tax: "Tax", total: "Total", per: " per ",
		charge: "Charge", basis: "Basis", separate: "charged separately", inLine: "included in line ", inPrice: "included in the price",
		netTotal: "Net: ", taxTotal: "Tax: ", totalTotal: "Total: "},
	ZhCN: {goods: "货物（金额币种 ", charges: "费用（金额币种 ", closing: "）：", number: "序号", item: "货号", description: "品名", quantity: "数量",
		price: "单价", discount: "折扣", amount: "金额", net: "净额", tax: "税额", total: "合计", per: " 每 ", charge: "费用", basis: "计收方式",
		separate: "另行计收", inLine: "已含在第 ", inPrice: "已含在价格中", netTotal: "净额：", taxTotal: "税额：", totalTotal: "合计："},
}

func goodsLayout(language string) goodsWords {
	if language == ZhCN {
		return goodsLayouts[ZhCN]
	}
	return goodsLayouts[En]
}

// byID orders lines by their IDs as countIDs does.
func byID(a, b Line) int { return countIDs(a.ID, b.ID) }

// countIDs orders IDs as a person counts: L2 before L10. Of two IDs that count the same (L01, L1) the text decides.
func countIDs(a, b string) int {
	x, y := a, b
	for x != "" && y != "" {
		n, m := digits(x), digits(y)
		if n > 0 && m > 0 {
			p, q := strings.TrimLeft(x[:n], "0"), strings.TrimLeft(y[:m], "0")
			if c := cmp.Or(cmp.Compare(len(p), len(q)), strings.Compare(p, q)); c != 0 {
				return c
			}
			x, y = x[n:], y[m:]
			continue
		}
		if x[0] != y[0] {
			return cmp.Compare(x[0], y[0])
		}
		x, y = x[1:], y[1:]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(a, b))
}

// digits is the length of the run of digits s begins with.
func digits(s string) int {
	return len(s) - len(strings.TrimLeft(s, "0123456789"))
}

// Goods prints lines, numbered 1, 2, 3 in the order of their IDs (L2 before L10), and charges, which name
// the line they are included in by that number:
//
//	Goods (amounts in USD):
//	No. | Item | Description | Quantity | Unit price | Discount | Amount
//	1 | LED-12W | LED panel light 12 W | 10,000 PCS | 1.20 | 5% | 11,400.00
//
//	Charges (amounts in USD):
//	Charge | Basis | Amount
//	Ocean freight | charged separately | 500.00
//	Export packing | included in line 1 | 0.00
//
// The column Discount is there when a line has one; "per 100 PCS" follows a unit price that is not of one
// unit. When a line or a charge bears tax, the columns Net, Tax and Total stand in the place of Amount. An
// amount that is no integer of minor units is an error.
func Goods(language string, c kernel.Currency, lines []Line, charges []Charge) ([]string, error) {
	w := goodsLayout(language)
	lines = slices.SortedStableFunc(slices.Values(lines), byID)
	discounted, taxed := false, false
	number := map[string]string{}
	for i, l := range lines {
		number[l.ID] = strconv.Itoa(i + 1)
		discounted = discounted || Percent(l.Discount) != ""
		taxed = taxed || l.Sums.taxed()
	}
	for _, x := range charges {
		taxed = taxed || x.Sums.taxed()
	}
	head := []string{w.number, w.item, w.description, w.quantity, w.price}
	if discounted {
		head = append(head, w.discount)
	}
	amounts := []string{w.amount}
	if taxed {
		amounts = []string{w.net, w.tax, w.total}
	}
	out := []string{w.goods + c.Code() + w.closing, Row(append(head, amounts...)...)}
	for i, l := range lines {
		cells := []string{strconv.Itoa(i + 1), l.Code, l.Name, Quantity(l.Quantity, l.Unit), unitPrice(w, c, l)}
		if discounted {
			cells = append(cells, Percent(l.Discount))
		}
		sums, err := l.Sums.print(c, taxed)
		if err != nil {
			return nil, err
		}
		out = append(out, Row(append(cells, sums...)...))
	}
	if len(charges) == 0 {
		return out, nil
	}
	out = append(out, "", w.charges+c.Code()+w.closing, Row(append([]string{w.charge, w.basis}, amounts...)...))
	for _, x := range charges {
		basis := w.separate
		if x.Included {
			basis = w.inPrice
			if n := number[x.LineID]; n != "" {
				basis = w.inLine + n
				if language == ZhCN {
					basis += " 行"
				}
			}
		}
		sums, err := x.Sums.print(c, taxed)
		if err != nil {
			return nil, err
		}
		out = append(out, Row(append([]string{x.Name, basis}, sums...)...))
	}
	return out, nil
}

func unitPrice(w goodsWords, c kernel.Currency, l Line) string {
	price := Price(l.UnitPrice, c.MinorUnits())
	if l.PriceBasis == "" {
		return price
	}
	if b, err := kernel.ParseDecimal(l.PriceBasis, kernel.PriceFormat); err == nil && b.Equal(kernel.DecimalFromInt(1)) {
		return price
	}
	return price + w.per + Quantity(l.PriceBasis, l.Unit)
}

func (s Sums) print(c kernel.Currency, taxed bool) ([]string, error) {
	minor := []string{s.Payable}
	if taxed {
		minor = []string{s.Net, s.Tax, s.Payable}
	}
	out := make([]string, len(minor))
	for i, x := range minor {
		m, err := kernel.ParseMinor(c, x)
		if err != nil {
			return nil, err
		}
		out[i] = Amount(m)
	}
	return out, nil
}

// Totals prints the totals of a document:
//
//	Net: USD 11,900.00
//	Tax: USD 0.00
//	Total: USD 11,900.00
func Totals(language string, c kernel.Currency, s Sums) ([]string, error) {
	w := goodsLayout(language)
	var out []string
	for _, x := range []struct{ label, minor string }{{w.netTotal, s.Net}, {w.taxTotal, s.Tax}, {w.totalTotal, s.Payable}} {
		m, err := kernel.ParseMinor(c, x.minor)
		if err != nil {
			return nil, err
		}
		out = append(out, x.label+Money(m))
	}
	return out, nil
}

// Quantity prints a quantity with thousands separators and its unit: "10,000 PCS".
func Quantity(quantity, unit string) string { return Group(quantity) + " " + unit }

// Row prints cells as one row of a table, separated by " | ", each as Cell prints it and "-" when it is empty.
func Row(cells ...string) string {
	out := make([]string, len(cells))
	for i, c := range cells {
		if out[i] = Cell(c); out[i] == "" {
			out[i] = "-"
		}
	}
	return strings.Join(out, " | ")
}
