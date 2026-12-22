package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderresult"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ResolveOrderFigures answers OrderFigures v1 (S8-02, R101): the figures order_result.get derives, with the statement
// lines they rest on.
func (s Service) ResolveOrderFigures(ctx context.Context, orderID string) (api.OrderFigures, bool, error) {
	var v api.OrderFigures
	if !kernel.ValidIdentifier(orderID) {
		return v, false, kernel.Reject(kernel.CodeSchemaInvalid, "/order_id", "")
	}
	facts, err := s.resultFacts(ctx, orderID)
	if err != nil || facts.order == nil || facts.order.Status == OrderDraft {
		return v, false, err
	}
	if facts.currencies != nil {
		return v, false, facts.currencies
	}
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		in, err := s.input(ctx, exec, facts)
		if err != nil {
			return err
		}
		f, _ := orderresult.Compute(in)
		v = orderFigures(in, f)
		return nil
	})
	return v, err == nil, err
}

func orderFigures(in orderresult.Input, f orderresult.Figures) api.OrderFigures {
	c := f.Confirmed
	costOfSales, _ := c.PurchaseCost.Sub(c.WriteOffCost) // both in the result currency
	v := api.OrderFigures{OrderID: in.Order.ID, OrderRevision: in.Order.Revision, OrderStatus: in.Order.Status, AsOf: f.AsOf,
		Currency: f.Currency.Code(), MinorUnits: f.Currency.MinorUnits(), NetSalesMinor: c.NetSales.MinorString(), CreditsMinor: c.Credits.MinorString(),
		CostOfSalesMinor: costOfSales.MinorString(), WriteOffsMinor: c.WriteOffCost.MinorString(), DirectChargesMinor: c.DirectCharges.MinorString(),
		ResultMinor: c.Result.MinorString(), Gaps: c.Gaps, FXGaps: f.FX.Gaps}
	if len(f.FX.Gaps) == 0 {
		v.FXDifferenceMinor = f.FX.Difference.MinorString()
	}
	for _, l := range c.Lines {
		v.Lines = append(v.Lines, api.OrderFigureLine{OrderLineID: l.OrderLineID, SoldQuantity: l.Sold.String(), CostOfSalesMinor: l.CostOfSales.MinorString()})
	}
	for _, e := range in.SalesEntries() {
		v.Sales = append(v.Sales, statementEntry(e))
	}
	for _, e := range in.PurchaseEntries() {
		v.Purchases = append(v.Purchases, statementEntry(e))
	}
	return v
}

func statementEntry(e orderresult.Entry) api.StatementEntry {
	st, l := e.Statement, e.Line
	out := api.StatementEntry{StatementID: st.ID, StatementNumber: st.Number, Seq: l.Seq, CounterpartyID: st.CounterpartyID, SourceID: l.Source.ID,
		SourceLineID: l.Source.LineID, OrderLineID: l.OrderLineID, CommitmentID: l.CommitmentID, Quantity: l.Quantity.String(),
		Currency: st.Currency().Code(), MinorUnits: st.Currency().MinorUnits(), NetMinor: l.Net.MinorString(), AmountMinor: l.Amount.MinorString(),
		CreditedMinor: e.Credited.MinorString(), PaidMinor: e.Paid.MinorString()}
	if e.Cost != nil {
		out.CostMinor = e.Cost.MinorString()
	}
	return out
}
