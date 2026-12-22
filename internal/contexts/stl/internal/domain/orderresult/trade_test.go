package orderresult

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
)

// Unit tests of OrderFigures v1 (S8-02): the confirmed result by order line and the lines of the standing statements.
func TestTheConfirmedResultByOrderLineFollowsTheGoodsSold(t *testing.T) {
	in := saInput(t)
	f, _ := Compute(in)
	if l := f.Confirmed.Lines; len(l) != 1 || l[0].OrderLineID != "L1" || !l[0].Sold.Equal(dec("100")) || !l[0].CostOfSales.Equal(m(cny, 400000)) {
		t.Fatalf("lines of the whole order: %+v", l)
	}
	in.Sales[1].Status = settlement.StatusReversed
	f, _ = Compute(in)
	if l := f.Confirmed.Lines; len(l) != 1 || !l[0].Sold.Equal(dec("60")) || !l[0].CostOfSales.Equal(m(cny, 240000)) {
		t.Fatalf("lines after the second statement was reversed: %+v", l)
	}
	if got := f.Confirmed.UnsoldPurchaseCost; !got.Equal(m(cny, 160000)) {
		t.Fatalf("unsold cost %s", got)
	}
}

// A stock-route line's FIFO cost is the cost of the order line it ships.
func TestTheStockCostIsOfItsOrderLine(t *testing.T) {
	in := saInput(t)
	in.Purchases = nil
	for i := range in.Shipments {
		in.Shipments[i].Route = routeStock
	}
	in.StockCosts = []StockCost{{ShipmentID: "shipment.60", LineID: "S1", MovementID: "mv.1", Amount: m(cny, 250000)},
		{ShipmentID: "shipment.40", LineID: "S1", MovementID: "mv.2", Amount: m(cny, 170000)}}
	f, _ := Compute(in)
	if l := f.Confirmed.Lines; len(l) != 1 || !l[0].Sold.Equal(dec("100")) || !l[0].CostOfSales.Equal(m(cny, 420000)) {
		t.Fatalf("lines %+v", l)
	}
}

func TestStatementEntriesCarryWhatWasCreditedAndPaid(t *testing.T) {
	in := saInput(t)
	in.CreditNotes = map[string][]settlement.CreditNote{"statement.600": {
		{ID: "cn.1", StatementID: "statement.600", Status: settlement.CreditConfirmed, Amount: m(usd, 1001)},
		{ID: "cn.2", StatementID: "statement.600", Status: settlement.CreditRequested, Amount: m(usd, 5000)}}}
	// The first statement settles two lines, so its credit and money are split by their amounts: 30000.5 cents each way.
	st := in.Sales[0]
	half := st.Lines[0]
	half.Net, half.Amount, half.Quantity = m(usd, 30000), m(usd, 30000), dec("30")
	other := half
	other.Seq, other.Source.LineID, other.OrderLineID = 2, "S2", "L2"
	st.Lines = []settlement.Line{half, other}
	sales := in.SalesEntries()
	if len(sales) != 3 {
		t.Fatalf("%d sales entries", len(sales))
	}
	if !sales[0].Credited.Equal(m(usd, 501)) || !sales[1].Credited.Equal(m(usd, 500)) || !sales[2].Credited.IsZero() {
		t.Errorf("credited %s %s %s", sales[0].Credited, sales[1].Credited, sales[2].Credited)
	}
	if !sales[0].Paid.Equal(m(usd, 30000)) || !sales[1].Paid.Equal(m(usd, 30000)) || !sales[2].Paid.Equal(m(usd, 40000)) {
		t.Errorf("paid %s %s %s", sales[0].Paid, sales[1].Paid, sales[2].Paid)
	}
	purchases := in.PurchaseEntries()
	if len(purchases) != 1 || !purchases[0].Paid.Equal(m(cny, 400000)) || purchases[0].Cost == nil || !purchases[0].Cost.Equal(m(cny, 400000)) {
		t.Fatalf("purchases %+v", purchases)
	}
	// Another order's line of the same purchase statement takes its part of the money and is not the order's.
	foreign := in.Purchases[0].Lines[0]
	foreign.Seq, foreign.OrderID = 2, "order.other"
	in.Purchases[0].Lines = append(in.Purchases[0].Lines, foreign)
	if p := in.PurchaseEntries(); len(p) != 1 || !p[0].Paid.Equal(m(cny, 200000)) {
		t.Fatalf("shared statement %+v", p)
	}
	in.Purchases[0].Status = settlement.StatusReversed
	if p := in.PurchaseEntries(); len(p) != 0 {
		t.Fatalf("a reversed statement has entries: %+v", p)
	}
}
