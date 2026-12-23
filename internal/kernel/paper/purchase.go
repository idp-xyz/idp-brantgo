package paper

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// How a unit price of a purchase stands to its tax. Any other text says that no tax applies.
const (
	TaxInclusive = "inclusive"
	TaxExclusive = "exclusive"
)

// PurchaseLine is one line of goods as a purchase order prints it for its supplier: our code of the item and the
// supplier's own, the name, the quantity and unit, the unit price with its price basis quantity ("" for one
// unit), how the price stands to the tax and the tax's rate, the line's amounts in minor units and the day it is
// delivered. UnitPrice is "" for a line one of the PurchasePrices prices. ID is what PurchasePrices names the
// line by and what gives it its place; it is not printed.
type PurchaseLine struct {
	ID           string
	Code         string
	SupplierCode string
	Name         string
	Quantity     string
	Unit         string
	UnitPrice    string
	PriceBasis   string
	TaxBasis     string
	TaxRate      string
	Sums         Sums
	Day          string
}

// PurchasePrices are the unit prices of the lines LineIDs, which are priced together: each step's quantity at
// its own price. Quantity is that of the lines together.
type PurchasePrices struct {
	LineIDs    []string
	Quantity   string
	Unit       string
	PriceBasis string
	Steps      []PriceStep
}

// PriceStep is a quantity and its unit price.
type PriceStep struct {
	Quantity  string
	UnitPrice string
}

type purchaseWords struct {
	supplierItem, rate, day, after            string
	inclusive, exclusive                      string
	inclusiveCell, exclusiveCell, steps       string
	stepsHead, together, stepsClose, stepsEnd string
}

var purchaseLayouts = map[string]purchaseWords{
	En: {supplierItem: "Your item", rate: "Tax rate", day: "Delivery", after: ", unit prices ", inclusive: "including tax", exclusive: "excluding tax",
		inclusiveCell: " (incl. tax)", exclusiveCell: " (excl. tax)", steps: "by quantity, below", stepsHead: "Unit price by quantity, ",
		together: " together", stepsClose: " (", stepsEnd: "):"},
	ZhCN: {supplierItem: "贵方货号", rate: "税率", day: "交货日期", after: "，单价", inclusive: "含税", exclusive: "不含税",
		inclusiveCell: "（含税）", exclusiveCell: "（不含税）", steps: "分段计价，见下", stepsHead: "分段单价，", together: "合计", stepsClose: "（",
		stepsEnd: "）："},
}

// LineNumbers returns the number each of ids has on a paper: 1, 2, 3 in the order Goods and Purchase print them.
func LineNumbers(ids []string) map[string]int {
	out := map[string]int{}
	for i, id := range slices.SortedFunc(slices.Values(ids), countIDs) {
		out[id] = i + 1
	}
	return out
}

// NumberedLines names lines by their numbers: "line 2", "lines 1, 2 and 4", "第 1、2、4 行".
func NumberedLines(language string, numbers ...int) string {
	sorted := slices.Sorted(slices.Values(numbers))
	text := make([]string, len(sorted))
	for i, n := range sorted {
		text[i] = strconv.Itoa(n)
	}
	switch {
	case language == ZhCN:
		return "第 " + strings.Join(text, "、") + " 行"
	case len(text) == 1:
		return "line " + text[0]
	}
	last := len(text) - 1
	return "lines " + strings.Join(text[:last], ", ") + " and " + text[last]
}

// Purchase prints the lines of a purchase order, numbered 1, 2, 3 in the order of their IDs (L2 before L10), and
// under them the prices of the lines that are priced by steps:
//
//	Goods (amounts in CNY, unit prices including tax):
//	No. | Item | Your item | Description | Quantity | Unit price | Tax rate | Net | Tax | Total | Delivery
//	1 | LED-12W | A-120 | LED panel light 12 W | 10,000 PCS | 8.60 | 13% | 76,106.19 | 9,893.81 | 86,000.00 | 2027-02-10
//	2 | LED-18W | - | LED panel light 18 W | 1,200 PCS | by quantity, below | 13% | ... | 2027-02-20
//
//	Unit price by quantity, line 2 (1,200 PCS):
//	Quantity | Unit price
//	500 PCS | 12.00
//	700 PCS | 11.00
//
// The column Your item is there when a line has the supplier's code, Tax rate when a tax applies to one; when no
// line bears tax, the column Amount stands in the place of Net, Tax and Total. Lines whose prices stand
// differently to the tax say it each in their own cell. An amount that is no integer of minor units is an
// error, and so is a line without a price or a price of no line.
func Purchase(language string, c kernel.Currency, lines []PurchaseLine, prices []PurchasePrices) ([]string, error) {
	g, w := goodsLayout(language), purchaseLayouts[En]
	if language == ZhCN {
		w = purchaseLayouts[ZhCN]
	}
	if len(lines) == 0 {
		return nil, errors.New("paper: a purchase order has lines")
	}
	lines = slices.SortedStableFunc(slices.Values(lines), func(a, b PurchaseLine) int { return countIDs(a.ID, b.ID) })
	number := map[string]int{}
	coded, rated, taxed, mixed := false, false, false, false
	for i, l := range lines {
		number[l.ID] = i + 1
		coded = coded || strings.TrimSpace(l.SupplierCode) != ""
		rated = rated || bearsTax(l.TaxBasis)
		taxed = taxed || l.Sums.taxed()
		mixed = mixed || l.TaxBasis != lines[0].TaxBasis
	}
	if len(number) != len(lines) {
		return nil, errors.New("paper: a line's ID is its own")
	}
	stepped := map[string]bool{}
	for _, p := range prices {
		for _, id := range p.LineIDs {
			if number[id] == 0 || stepped[id] {
				return nil, errors.New("paper: prices by steps are of lines printed, each once")
			}
			stepped[id] = true
		}
		if len(p.LineIDs) == 0 || len(p.Steps) == 0 {
			return nil, errors.New("paper: prices by steps have lines and steps")
		}
	}

	title := g.goods + c.Code()
	if words := w.basis(lines[0].TaxBasis); !mixed && words != "" {
		title += w.after + words
	}
	head := []string{g.number, g.item}
	if coded {
		head = append(head, w.supplierItem)
	}
	head = append(head, g.description, g.quantity, g.price)
	if rated {
		head = append(head, w.rate)
	}
	if taxed {
		head = append(head, g.net, g.tax, g.total)
	} else {
		head = append(head, g.amount)
	}
	out := []string{title + g.closing, Row(append(head, w.day)...)}
	for i, l := range lines {
		cells := []string{strconv.Itoa(i + 1), l.Code}
		if coded {
			cells = append(cells, l.SupplierCode)
		}
		price := w.steps
		if (l.UnitPrice == "") != stepped[l.ID] {
			return nil, errors.New("paper: a line has its unit price, or its prices by steps")
		}
		if l.UnitPrice != "" {
			price = unitPrice(g, c, Line{UnitPrice: l.UnitPrice, PriceBasis: l.PriceBasis, Unit: l.Unit})
		}
		if mixed {
			switch l.TaxBasis {
			case TaxInclusive:
				price += w.inclusiveCell
			case TaxExclusive:
				price += w.exclusiveCell
			}
		}
		cells = append(cells, l.Name, Quantity(l.Quantity, l.Unit), price)
		if rated {
			rate := ""
			if bearsTax(l.TaxBasis) {
				if rate = Percent(l.TaxRate); rate == "" {
					rate = "0%"
				}
			}
			cells = append(cells, rate)
		}
		sums, err := l.Sums.print(c, taxed)
		if err != nil {
			return nil, err
		}
		out = append(out, Row(append(append(cells, sums...), l.Day)...))
	}
	for _, p := range prices {
		numbers := make([]int, len(p.LineIDs))
		for i, id := range p.LineIDs {
			numbers[i] = number[id]
		}
		of := NumberedLines(language, numbers...)
		if len(numbers) > 1 {
			of += w.together
		}
		out = append(out, "", w.stepsHead+of+w.stepsClose+Quantity(p.Quantity, p.Unit)+w.stepsEnd, Row(g.quantity, g.price))
		for _, s := range p.Steps {
			out = append(out, Row(Quantity(s.Quantity, p.Unit), unitPrice(g, c, Line{UnitPrice: s.UnitPrice, PriceBasis: p.PriceBasis, Unit: p.Unit})))
		}
	}
	return out, nil
}

func bearsTax(basis string) bool { return basis == TaxInclusive || basis == TaxExclusive }

func (w purchaseWords) basis(basis string) string {
	switch basis {
	case TaxInclusive:
		return w.inclusive
	case TaxExclusive:
		return w.exclusive
	}
	return ""
}

// Replaces says which revision of a document this is and which one it takes the place of: "2, replaces revision
// 1 of 2026-12-20". The first revision says nothing.
func Replaces(language string, revision int64, before string) string {
	if revision < 2 {
		return ""
	}
	n, m := strconv.FormatInt(revision, 10), strconv.FormatInt(revision-1, 10)
	if language == ZhCN {
		return "第 " + n + " 版，代替 " + before + " 的第 " + m + " 版"
	}
	return n + ", replaces revision " + m + " of " + before
}
