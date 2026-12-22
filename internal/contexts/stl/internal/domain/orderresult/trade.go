package orderresult

import (
	"fmt"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What the group's other company compares and the group's margin view counts of an order (OrderFigures v1, S8-02):
// the confirmed result by order line, and the standing statements line by line with what of each line was credited
// and paid.

// LineResult is what of an order line stands on sales statements and its cost of sales in the result currency.
type LineResult struct {
	OrderLineID string
	Sold        kernel.Decimal
	CostOfSales kernel.Money
}

// line returns the result of order line id, added when it is not there yet.
func (c *Confirmed) line(id string, b basis) *LineResult {
	for i := range c.Lines {
		if c.Lines[i].OrderLineID == id {
			return &c.Lines[i]
		}
	}
	c.Lines = append(c.Lines, LineResult{OrderLineID: id, CostOfSales: zero(b.result)})
	return &c.Lines[len(c.Lines)-1]
}

// Entry is a line of a standing statement. Credited (effective credit notes, or payable adjustments) and Paid (money
// applied to the statement) are the line's part of the statement's by the lines' amounts, by the largest remainder.
// Cost is a purchase line's cost in the result currency as the confirmed result counts it, nil when it does not
// convert.
type Entry struct {
	Statement *settlement.Statement
	Line      settlement.Line
	Credited  kernel.Money
	Paid      kernel.Money
	Cost      *kernel.Money
}

// SalesEntries returns the lines of the order's standing sales statements.
func (in Input) SalesEntries() []Entry {
	var out []Entry
	for _, st := range in.Sales {
		if !standing(st) {
			continue
		}
		credited, paid := zero(st.Currency()), zero(st.Currency())
		for _, n := range in.CreditNotes[st.ID] {
			if n.Effective(st) && n.Amount.Currency() == st.Currency() {
				credited = add(credited, n.Amount)
			}
		}
		for i := range in.Applications {
			x := &in.Applications[i]
			if x.StatementID == st.ID && x.Stands() && x.FundRecordID != "" && x.Amount.Currency() == st.Currency() {
				paid = add(paid, x.Amount)
			}
		}
		out = append(out, entries(st, credited, paid)...)
	}
	return out
}

// PurchaseEntries returns the order's lines of the standing purchase statements.
func (in Input) PurchaseEntries() []Entry {
	b := basisOf(in.Order)
	var out []Entry
	for _, st := range in.Purchases {
		if !standing(st) {
			continue
		}
		credited, paid := zero(st.Currency()), zero(st.Currency())
		for i := range in.PayableAdjustments[st.ID] {
			if a := &in.PayableAdjustments[st.ID][i]; a.Effective(st) {
				credited = add(credited, a.Amount)
			}
		}
		for i := range in.PayableApplications[st.ID] {
			x := &in.PayableApplications[st.ID][i]
			if x.Stands() && x.FundRecordID != "" && x.Amount.Currency() == st.Currency() {
				paid = add(paid, x.Amount)
			}
		}
		net, _ := in.adjustments(st)
		for _, e := range entries(st, credited, paid) {
			if e.Line.OrderID != in.Order.ID {
				continue
			}
			cost := e.Line.Net
			if c, ok := net[e.Line.Seq]; ok {
				cost = sub(cost, c)
			}
			if m, ok := b.of(cost); ok {
				e.Cost = &m
			}
			out = append(out, e)
		}
	}
	return out
}

func entries(st *settlement.Statement, credited, paid kernel.Money) []Entry {
	ids, weights := make([]string, len(st.Lines)), make([]kernel.Decimal, len(st.Lines))
	for i, l := range st.Lines {
		ids[i], weights[i] = fmt.Sprintf("%06d", l.Seq), l.Amount.Decimal()
	}
	credits, payments := split(credited, ids, weights), split(paid, ids, weights)
	out := make([]Entry, len(st.Lines))
	for i, l := range st.Lines {
		out[i] = Entry{Statement: st, Line: l, Credited: credits[i], Paid: payments[i]}
	}
	return out
}
