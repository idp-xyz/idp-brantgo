package application

import (
	"context"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fxforward"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderresult"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of forward exchange contracts (api/forwards.go). What a contract brought an order is orderresult.Realised, the
// order result's own rule (STL-INV-027).

func forwardSummary(x *fxforward.Contract, now time.Time) api.FXForwardSummary {
	v := api.FXForwardSummary{ForwardID: x.ID, RowVersion: x.Version, ContractNumber: x.Number, BankName: x.Bank.Name,
		SoldCurrency: x.Sold.Currency().Code(), SoldMinorUnits: x.Sold.Currency().MinorUnits(), SoldMinor: x.Sold.MinorString(),
		BoughtCurrency: x.Bought.Code(), BoughtMinorUnits: x.Bought.MinorUnits(), Rate: x.Rate.String(), TradeDate: api.FormatDate(x.Traded),
		DeliverFrom: api.FormatDate(x.From), DeliverUntil: api.FormatDate(x.Until), State: x.State(now), LeftMinor: x.Left().MinorString(),
		RecordedBy: x.Recorded.By, RecordedAt: x.Recorded.At, UpdatedAt: x.Changed()}
	if b := x.Bank; b.AccountID != "" {
		v.BankAccount = &api.ConfigRef{Kind: api.KindBankAccount, ConfigID: b.AccountID, Revision: b.AccountRevision}
	}
	return v
}

// ListFXForwards returns a page of the contracts the caller sees (fx_forward.list).
func (s Service) ListFXForwards(ctx context.Context, q api.FXForwardListQuery) (api.FXForwardPage, error) {
	now := kernel.Instant(s.Clock.Now())
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListFXForwards, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.FXForwardSummary, error) {
			list, err := postgres.ListForwards(ctx, exec, scope(ctx), q, now, sight)
			out := make([]api.FXForwardSummary, len(list))
			for i := range list {
				out[i] = forwardSummary(&list[i], now)
			}
			return out, err
		}, func(x api.FXForwardSummary) kernel.ListCursor {
			return kernel.ListCursor{At: x.UpdatedAt, ID: x.ForwardID}
		})
	return api.FXForwardPage{Forwards: rows, CheckedAt: now, Next: next}, err
}

// orderForwards are the contracts d sees that hedge order orderID now, nil when none does.
func orderForwards(ctx context.Context, exec bentopg.Executor, orderID string, d authorization.Decision, now time.Time) ([]api.OrderForwardView, error) {
	list, err := postgres.OrderForwards(ctx, exec, scope(ctx), orderID, listquery.SightOf(d, nil, 0))
	var out []api.OrderForwardView
	for i := range list {
		x := &list[i]
		orders := x.Orders()
		hedged := orders[slices.IndexFunc(orders, func(o fxforward.Hedge) bool { return o.OrderID == orderID })].Amount
		out = append(out, api.OrderForwardView{ForwardID: x.ID, ContractNumber: x.Number, SoldCurrency: x.Sold.Currency().Code(),
			SoldMinorUnits: x.Sold.Currency().MinorUnits(), HedgedMinor: hedged.MinorString(), BoughtCurrency: x.Bought.Code(), Rate: x.Rate.String(),
			DeliverFrom: api.FormatDate(x.From), DeliverUntil: api.FormatDate(x.Until), State: x.State(now)})
	}
	return out, err
}

// forwardUse is what stands delivered under a contract: its conversions, the receipts they sold of with those conversions
// alone, and the orders to state a result for, the ones it hedges and the ones those receipts are applied to.
type forwardUse struct {
	deliveries []*fr.FundRecord
	funds      map[string]orderresult.FundBasis
	orders     []string
}

func useOf(ctx context.Context, exec bentopg.Executor, x *fxforward.Contract) (forwardUse, error) {
	sc := scope(ctx)
	u := forwardUse{funds: map[string]orderresult.FundBasis{}, orders: hedgedIDs(x.Orders())}
	var err error
	if u.deliveries, err = postgres.ForwardDeliveries(ctx, exec, sc, x.ID); err != nil {
		return u, err
	}
	for _, f := range u.deliveries {
		if f.Status == fr.StatusReversed {
			continue
		}
		b, ok := u.funds[f.SourceID]
		if !ok {
			source, err := postgres.LoadFund(ctx, exec, sc, f.SourceID, false)
			if err != nil {
				return u, err
			}
			b.Received = source.Received
			applied, err := postgres.Applications(ctx, exec, sc, f.SourceID, "")
			if err != nil {
				return u, err
			}
			for i := range applied {
				if a := &applied[i]; a.Stands() && a.OrderID != "" && !slices.Contains(u.orders, a.OrderID) {
					u.orders = append(u.orders, a.OrderID)
				}
			}
		}
		b.Conversions = append(b.Conversions, orderresult.FundConversion{ID: f.ID, Sold: f.FX.Sold, Rate: f.FX.Rate, Currency: f.Currency()})
		u.funds[f.SourceID] = b
	}
	slices.Sort(u.orders)
	return u, nil
}

// referenceRate is the POL fx_rate revision a read compares with: published once, whether it is still in force or not.
func (s Service) referenceRate(ctx context.Context, ref api.ConfigRef) (*polapi.FXRate, error) {
	const path = "/reference_rate_id"
	if ref.Validate(api.KindFXRate, path) != nil {
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, path, "")
	}
	found, err := s.resolveConfigs(ctx, s.Clock.Now(), map[string]polapi.ConfigRef{path: polRef(ref)})
	if err != nil {
		return nil, err
	}
	rc := found[path]
	if rc.Data.FXRate == nil || !slices.Contains([]string{polapi.StatusActive, polapi.StatusSuperseded, polapi.StatusRetired}, rc.Status) {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "Not an exchange rate POL has published")
	}
	return rc.Data.FXRate, nil
}

// GetFXForward returns a contract with what it brought (fx_forward.get). Before the audited read, TRD says what the orders
// are in and their analysis rates, and POL the reference rate.
func (s Service) GetFXForward(ctx context.Context, id string, reference *api.ConfigRef) (api.FXForwardView, error) {
	var v api.FXForwardView
	var orders map[string]Order
	var against *polapi.FXRate
	if kernel.ValidIdentifier(id) {
		var ids []string
		err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
			x, err := postgres.LoadForward(ctx, exec, scope(ctx), id, false)
			if err != nil || x == nil {
				return err
			}
			u, err := useOf(ctx, exec, x)
			ids = u.orders
			return err
		})
		if err != nil {
			return v, err
		}
		if len(ids) > 0 {
			if orders, err = s.Upstream.Orders.ResolveOrders(ctx, ids); err != nil {
				return v, err
			}
		}
		if reference != nil {
			if against, err = s.referenceRate(ctx, *reference); err != nil {
				return v, err
			}
		}
	}
	err := s.read(ctx, api.CommandGetFXForward, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		now := kernel.Instant(s.Clock.Now())
		x, err := postgres.LoadForward(ctx, exec, scope(ctx), id, false)
		if err != nil {
			return err
		}
		if x == nil || !d.Sees(x.Recorded.By.ID, x.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.FXForwardView{FXForwardSummary: forwardSummary(x, now), TimeZone: x.Zone.String(), EvidenceIDs: x.EvidenceIDs,
			DeliveredMinor: x.Delivered.MinorString(), ClosedOutMinor: x.ClosedOut().MinorString(), Deliveries: []api.ForwardDeliveryView{},
			CloseOuts: []api.ForwardCloseOutView{}, Orders: []api.ForwardOrderResultView{}, CheckedAt: now}
		var rate *kernel.Decimal
		if against != nil {
			if against.FromCurrency != x.Sold.Currency().Code() || against.ToCurrency != x.Bought.Code() {
				return api.Reject(api.CodeFXScopeMismatch, "/reference_rate_id", "The rate converts "+against.FromCurrency+" into "+against.ToCurrency)
			}
			r, err := kernel.ParseDecimal(against.Rate, kernel.FactorFormat)
			if err != nil {
				return err
			}
			rate, v.Reference = &r, &api.ForwardReferenceView{FXRate: *reference, Rate: r.String()}
		}
		for _, a := range x.Assignments {
			e := api.ForwardAssignmentView{Version: a.Version, Orders: []api.ForwardOrderView{}, Reason: a.By.Reason, AssignedBy: a.By.By,
				AssignedAt: a.By.At}
			for _, o := range a.Orders {
				e.Orders = append(e.Orders, api.ForwardOrderView{OrderID: o.OrderID, AmountMinor: o.Amount.MinorString()})
			}
			v.Assignments = append(v.Assignments, e)
		}
		for _, o := range x.CloseOuts {
			v.CloseOuts = append(v.CloseOuts, api.ForwardCloseOutView{Seq: o.Seq, AmountMinor: o.Amount.MinorString(),
				GainLossMinor: o.GainLoss.MinorString(), Reason: o.By.Reason, EvidenceIDs: o.EvidenceIDs, ClosedBy: o.By.By, ClosedAt: o.By.At})
		}
		u, err := useOf(ctx, exec, x)
		if err != nil {
			return err
		}
		realised := map[string]kernel.Money{} // of each delivery, over the orders
		for _, id := range u.orders {
			o, shown := orders[id]
			r, err := u.brought(ctx, exec, x, id, o, shown, rate, realised)
			if err != nil {
				return err
			}
			v.Orders = append(v.Orders, r)
		}
		for _, f := range u.deliveries {
			proceeds, err := f.Received.Add(f.FX.Fee)
			if err != nil {
				return err
			}
			e := api.ForwardDeliveryView{FundRecordID: f.ID, Number: f.Number, Status: f.Status, SourceFundRecordID: f.SourceID,
				ValueDate: api.FormatDate(fr.Day(f.ValueDate, x.Zone)), SoldMinor: f.FX.Sold.MinorString(), ProceedsMinor: proceeds.MinorString(),
				RecordedBy: f.Recorded.By, RecordedAt: f.Recorded.At}
			if m, ok := realised[f.ID]; ok {
				e.DifferenceMinor = m.MinorString()
			}
			if rate != nil && f.Status != fr.StatusReversed {
				e.ReferenceDifferenceMinor = x.Against(f.FX.Sold, *rate).MinorString()
			}
			v.Deliveries = append(v.Deliveries, e)
		}
		return nil
	})
	return v, err
}

// brought is what contract x brought order id, which TRD says is o when it shows it, against the order's analysis rate and
// against reference, when there is one. It adds each delivery's part of the first to realised.
func (u forwardUse) brought(ctx context.Context, exec bentopg.Executor, x *fxforward.Contract, id string, o Order, shown bool,
	reference *kernel.Decimal, realised map[string]kernel.Money) (api.ForwardOrderResultView, error) {
	v := api.ForwardOrderResultView{OrderID: id, Items: []api.FXItemView{}}
	for _, h := range x.Orders() {
		if h.OrderID == id {
			v.HedgedMinor = h.Amount.MinorString()
		}
	}
	switch {
	case !shown:
		v.Gap = api.ForwardGapNotShown
		return v, nil
	case orderCurrencyOf(o) != x.Sold.Currency().Code() || resultCurrencyOf(o) != x.Bought.Code():
		v.Gap = api.ForwardGapOtherCurrency
		return v, nil
	}
	rate, err := kernel.ParseDecimal(o.Analysis.Rate, kernel.FactorFormat)
	if err != nil || rate.Sign() <= 0 {
		return v, kernel.Reject(kernel.CodeReferenceInvalid, "/id", "TRD states no analysis rate of order "+id)
	}
	applied, err := postgres.Applications(ctx, exec, scope(ctx), "", id)
	if err != nil {
		return v, err
	}
	at := func(r kernel.Decimal) []orderresult.FXItem {
		return orderresult.Realised(orderresult.Order{ID: id, Currency: x.Sold.Currency(), Analysis: &orderresult.Analysis{Currency: x.Bought, Rate: r}},
			applied, u.funds)
	}
	add := func(a, b kernel.Money) kernel.Money { a, _ = a.Add(b); return a } // one currency
	items := at(rate)
	converted, brought, difference := zeroIn(x.Sold.Currency()), zeroIn(x.Bought), zeroIn(x.Bought)
	for _, i := range items {
		converted, brought, difference = add(converted, i.Source), add(brought, i.Target), add(difference, i.Difference)
		for conversion, m := range i.ByConversion(u.funds[i.FundRecordID]) {
			if sum, ok := realised[conversion]; ok {
				m = add(m, sum)
			}
			realised[conversion] = m
		}
	}
	v.ConvertedMinor, v.RealizedMinor, v.AnalysisRate = converted.MinorString(), brought.MinorString(), rate.String()
	v.DifferenceMinor, v.Items = difference.MinorString(), fxItemViews(items)
	if reference != nil {
		difference = zeroIn(x.Bought)
		for _, i := range at(*reference) {
			difference = add(difference, i.Difference)
		}
		v.ReferenceDifferenceMinor = difference.MinorString()
	}
	return v, nil
}
