package settlement

import (
	"cmp"
	"fmt"
	"slices"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Rate is the POL fx_rate revision of purpose group_consolidation a company brings its figures to the group currency
// with: one unit of From is Value units of To.
type Rate struct {
	ConfigID      string `json:"config_id"`
	Revision      int64  `json:"revision"`
	ContentSHA256 string `json:"content_sha256"`
	From          string `json:"from"`
	To            string `json:"to"`
	Value         string `json:"value"`
}

// SellerFigures are the seller's figures for the group's margin. Result is nil when the agreement does not disclose
// them. AgreementRate brings internal prices to the group currency; nil when they are in it. Gaps is how many points
// its confirmed result leaves open.
type SellerFigures struct {
	AgreementRate *Rate         `json:"agreement_rate,omitempty"`
	Result        *SellerResult `json:"result,omitempty"`
	Gaps          int           `json:"gaps,omitempty"`
}

// SellerResult is what the seller's confirmed result has on its own order: what its goods cost outside the group. The
// result counts no export tax refund (STL OrderFigures v1).
type SellerResult struct {
	Currency          seal.Currency `json:"currency"`
	Rate              *Rate         `json:"rate,omitempty"` // to the group currency; nil when it is the same
	CostOfSalesMinor  string        `json:"cost_of_sales_minor"`
	WriteOffsMinor    string        `json:"write_offs_minor"`
	ChargesMinor      string        `json:"charges_minor"`
	FXDifferenceMinor string        `json:"fx_difference_minor,omitempty"` // "" while it is not known
	Lines             []LineCost    `json:"lines,omitempty"`
}

// LineCost is the cost of sales of one line of the internal order.
type LineCost struct {
	LineID    string `json:"line_id"`
	CostMinor string `json:"cost_minor"`
}

// BuyerFigures are the buyer's figures for the group's margin: of the internal order's goods, of its external order as
// a whole, and what of each line it has sold outside, that is what stands on its sales statements to the customer.
type BuyerFigures struct {
	Currency seal.Currency  `json:"currency"`
	Rate     *Rate          `json:"rate,omitempty"` // to the group currency; nil when it is the same
	Pair     BuyerResult    `json:"pair"`
	Order    OrderResult    `json:"order"`
	Sold     []LineQuantity `json:"sold,omitempty"`
	Gaps     int            `json:"gaps,omitempty"`
}

// BuyerResult is what the buyer sold outside and what that cost it outside the group. The internal purchase is not in
// it.
type BuyerResult struct {
	SalesMinor        string `json:"sales_minor"`
	CreditsMinor      string `json:"credits_minor"`
	ChargesMinor      string `json:"charges_minor"`
	WriteOffsMinor    string `json:"write_offs_minor"`
	FXDifferenceMinor string `json:"fx_difference_minor,omitempty"` // "" while it is not known
}

// OrderResult is the whole external order. InternalOrders are all that stand on it. OtherCostMinor is what the goods
// cost that it bought outside the group and sold.
type OrderResult struct {
	BuyerResult
	OrderID        string   `json:"order_id"`
	InternalOrders []string `json:"internal_orders"`
	OtherCostMinor string   `json:"other_cost_minor"`
}

// LineQuantity is a quantity of one line of the internal order.
type LineQuantity struct {
	LineID   string `json:"line_id"`
	Quantity string `json:"quantity"`
}

// ExternalFacts are the buyer's external order as its owners read it: the amounts of its confirmed result in Currency
// (FXDifference nil while it is not known), the lines of its standing statements, and what the order sells by line.
type ExternalFacts struct {
	OrderID      string
	Currency     kernel.Currency
	Sales        kernel.Money
	Credits      kernel.Money
	Charges      kernel.Money
	WriteOffs    kernel.Money
	FXDifference *kernel.Money
	CostOfSales  map[string]kernel.Money // by order line, of the goods sold
	Lines        []OrderedLine
	Sold         []SoldLine
	Purchased    []PurchasedLine
	Pairs        []Pair // every internal order that stands on it
}

// OrderedLine is what the external order sells on a line and its net value in the order's currency, by which what the
// order bears as a whole is split.
type OrderedLine struct {
	LineID   string
	Quantity kernel.Decimal
	Net      kernel.Decimal
}

// SoldLine is a line of a standing sales statement. CommitmentID is the purchase its goods came from, "" for goods from
// stock. Net and Credited, in the statement's currency, are what sales and credits are split by.
type SoldLine struct {
	LineID       string
	CommitmentID string
	Quantity     kernel.Decimal
	Net          kernel.Decimal
	Credited     kernel.Decimal
}

// PurchasedLine is a line of a standing purchase statement with its cost in the result's currency, nil when that is not
// known.
type PurchasedLine struct {
	LineID       string
	CommitmentID string
	Quantity     kernel.Decimal
	Cost         *kernel.Money
}

// Pair is an internal order on the external order: the commitments bound to it and what it orders of each line.
type Pair struct {
	InternalOrderID string
	Commitments     []string
	Lines           map[string]kernel.Decimal
}

// others is the part of an external order that no internal order has. It sorts after every identifier.
const others = "~"

// Buyer derives the buyer's figures for internal order id from its external order (ICO-INV-008). The sales and credits
// of the internal order's goods are those of the statement lines whose goods came from its commitments. What the order
// bears as a whole — charges, write-offs and exchange differences — is split over its internal orders and its other
// goods by the net value ordered, by the largest remainder. gaps names what the figures leave open.
func Buyer(f ExternalFacts, id string) (out BuyerFigures, gaps []string, err error) {
	pairOf := map[string]string{} // commitment → internal order
	parts := make([]string, 0, len(f.Pairs)+1)
	for _, p := range f.Pairs {
		parts = append(parts, p.InternalOrderID)
		for _, c := range p.Commitments {
			pairOf[c] = p.InternalOrderID
		}
	}
	slices.Sort(parts)
	parts = append(parts, others)
	at := func(commitment string) int {
		if p, ok := pairOf[commitment]; ok {
			return slices.Index(parts, p)
		}
		return len(parts) - 1
	}
	sales, credits, value := make([]kernel.Decimal, len(parts)), make([]kernel.Decimal, len(parts)), make([]kernel.Decimal, len(parts))
	sold := map[string]kernel.Decimal{}
	for _, l := range f.Sold {
		i := at(l.CommitmentID)
		sales[i], credits[i] = sales[i].Add(l.Net), credits[i].Add(l.Credited)
		if parts[i] == id {
			sold[l.LineID] = sold[l.LineID].Add(l.Quantity)
		}
	}
	for _, l := range f.Lines {
		if l.Quantity.IsZero() { // closed short before any of it was shipped
			continue
		}
		rest := l.Net
		for _, p := range f.Pairs {
			q, ok := p.Lines[l.LineID]
			if !ok {
				continue
			}
			portion, err := l.Net.Mul(q).Quo(l.Quantity)
			if err != nil {
				return out, nil, err
			}
			i := slices.Index(parts, p.InternalOrderID)
			value[i], rest = value[i].Add(portion), rest.Sub(portion)
		}
		if rest.Sign() > 0 {
			value[len(value)-1] = value[len(value)-1].Add(rest)
		}
	}
	mine := slices.Index(parts, id)
	part := func(total kernel.Money, weights []kernel.Decimal) string {
		if err != nil {
			return ""
		}
		var m kernel.Money
		m, err = share(total, parts, weights, mine)
		return m.MinorString()
	}
	out = BuyerFigures{Currency: seal.CurrencyOf(f.Currency), Pair: BuyerResult{SalesMinor: part(f.Sales, sales), CreditsMinor: part(f.Credits, credits),
		ChargesMinor: part(f.Charges, value), WriteOffsMinor: part(f.WriteOffs, value)}}
	if f.FXDifference != nil {
		out.Pair.FXDifferenceMinor = part(*f.FXDifference, value)
	}
	if err != nil {
		return out, nil, err
	}
	for l, q := range sold {
		out.Sold = append(out.Sold, LineQuantity{LineID: l, Quantity: q.String()})
	}
	slices.SortFunc(out.Sold, func(a, b LineQuantity) int { return cmp.Compare(a.LineID, b.LineID) })
	other, gaps, err := otherCost(f, pairOf)
	out.Order = OrderResult{OrderID: f.OrderID, InternalOrders: parts[:len(parts)-1], OtherCostMinor: other.MinorString(), BuyerResult: BuyerResult{
		SalesMinor: f.Sales.MinorString(), CreditsMinor: f.Credits.MinorString(), ChargesMinor: f.Charges.MinorString(),
		WriteOffsMinor: f.WriteOffs.MinorString()}}
	if f.FXDifference != nil {
		out.Order.FXDifferenceMinor = f.FXDifference.MinorString()
	}
	return out, gaps, err
}

// otherCost is what the goods cost that the external order bought outside the group and sold: of a line without an
// internal order its cost of sales, of another line each other purchase's cost in the proportion of its goods sold,
// rounded once.
func otherCost(f ExternalFacts, pairOf map[string]string) (kernel.Money, []string, error) {
	inPair := map[string]bool{}
	for _, l := range f.Purchased {
		inPair[l.LineID] = inPair[l.LineID] || pairOf[l.CommitmentID] != ""
	}
	type key struct{ line, commitment string }
	sold := map[key]kernel.Decimal{}
	var gaps []string
	for _, l := range f.Sold {
		if !inPair[l.LineID] || pairOf[l.CommitmentID] != "" {
			continue
		}
		if l.CommitmentID == "" {
			gaps = append(gaps, fmt.Sprintf("order line %s: %s sold from stock beside an internal order, their cost is not told apart", l.LineID, l.Quantity))
			continue
		}
		k := key{l.LineID, l.CommitmentID}
		sold[k] = sold[k].Add(l.Quantity)
	}
	var total kernel.Decimal
	bought, cost := map[key]kernel.Decimal{}, map[key]kernel.Decimal{}
	for _, l := range f.Purchased {
		if !inPair[l.LineID] || pairOf[l.CommitmentID] != "" || l.Cost == nil {
			continue
		}
		k := key{l.LineID, l.CommitmentID}
		bought[k], cost[k] = bought[k].Add(l.Quantity), cost[k].Add(l.Cost.Decimal())
	}
	for k, q := range bought {
		part, err := sold[k].Quo(q)
		if err != nil {
			return kernel.Money{}, nil, err
		}
		if part.Cmp(kernel.DecimalFromInt(1)) > 0 {
			part = kernel.DecimalFromInt(1)
		}
		total = total.Add(cost[k].Mul(part))
	}
	for line, c := range f.CostOfSales {
		if !inPair[line] {
			total = total.Add(c.Decimal())
		}
	}
	m, err := kernel.RoundMoney(f.Currency, total)
	return m, gaps, err
}

// share returns part i of total split over ids by weights, by the largest remainder; of a negative total by its
// absolute value. Without a positive weight the last part has everything.
func share(total kernel.Money, ids []string, weights []kernel.Decimal, i int) (kernel.Money, error) {
	shares, positive := make([]kernel.Share, len(ids)), false
	for j, id := range ids {
		shares[j] = kernel.Share{ID: id, Weight: weights[j]}
		positive = positive || weights[j].Sign() > 0
	}
	if !positive {
		if i == len(ids)-1 {
			return total, nil
		}
		return kernel.NewMoney(total.Currency(), 0)
	}
	negative := total.Sign() < 0
	if negative {
		total = total.Neg()
	}
	parts, err := total.Allocate(shares)
	if err != nil {
		return kernel.Money{}, err
	}
	if negative {
		return parts[i].Neg(), nil
	}
	return parts[i], nil
}
