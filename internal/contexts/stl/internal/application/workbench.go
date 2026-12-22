package application

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	oa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderaccount"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderresult"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads the web workbench still lacked in STL (api/workbench.go).

// stageViews are the stages of account a with what of applied stands on each and what is open.
func stageViews(a *oa.Account, applied map[string]kernel.Money) []api.StageView {
	out := []api.StageView{}
	for _, st := range a.Stages {
		out = append(out, api.StageView{StageID: st.StageID, Seq: st.Seq, Trigger: st.Trigger, Days: st.Days, Percent: st.Percent,
			AmountMinor: st.Amount.MinorString(), ReleaseControl: st.ReleaseControl, Instrument: st.Instrument,
			AppliedMinor: applied[st.StageID].MinorString(), OpenMinor: oa.OpenOf(st, applied[st.StageID]).MinorString()})
	}
	return out
}

// ListOrderAccounts returns a page of the order accounts the caller sees (order_account.list).
func (s Service) ListOrderAccounts(ctx context.Context, q api.OrderAccountListQuery) (api.OrderAccountPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListOrderAccounts, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.OrderAccountSummary, error) {
			rows, err := postgres.ListAccounts(ctx, exec, scope(ctx), q, sight)
			if err != nil || len(rows) == 0 {
				return nil, err
			}
			accounts := make([]*oa.Account, len(rows))
			for i, r := range rows {
				accounts[i] = &r.Account
			}
			applied, err := postgres.StagesApplied(ctx, exec, scope(ctx), accounts...)
			if err != nil {
				return nil, err
			}
			out := make([]api.OrderAccountSummary, len(rows))
			for i, a := range accounts {
				amount, paid, open := a.Totals(applied[a.OrderID])
				out[i] = api.OrderAccountSummary{OrderID: a.OrderID, OrderRevision: a.OrderRevision, PartyID: a.PartyID, Currency: a.Currency().Code(),
					MinorUnits: a.Currency().MinorUnits(), Status: a.Status, Version: a.Version, AmountMinor: amount.MinorString(),
					AppliedMinor: paid.MinorString(), OpenMinor: open.MinorString(), Stages: stageViews(a, applied[a.OrderID]), OpenedAt: a.Opened.At,
					UpdatedAt: rows[i].UpdatedAt}
			}
			return out, nil
		}, func(a api.OrderAccountSummary) kernel.ListCursor {
			return kernel.ListCursor{At: a.UpdatedAt, ID: a.OrderID}
		})
	return api.OrderAccountPage{OrderAccounts: rows, Next: next}, err
}

// PagePaymentPlanReviews returns a page of the payment plan reviews of the order accounts the caller sees
// (payment_plan_review.list).
func (s Service) PagePaymentPlanReviews(ctx context.Context, q api.PaymentPlanReviewListQuery) (api.PaymentPlanReviewPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListReviews, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.PlanReviewRow, error) {
			return postgres.ListPlanReviews(ctx, exec, scope(ctx), q, sight)
		}, func(r postgres.PlanReviewRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.OpenedAt, ID: r.Digest}
		})
	out := api.PaymentPlanReviewPage{Next: next}
	for _, r := range rows {
		out.PaymentPlanReviews = append(out.PaymentPlanReviews, r.PaymentPlanReviewSummary)
	}
	return out, err
}

// may reports whether the caller holds the permission of the audited read command. What a read asks other contexts
// before its transaction is asked for such a caller only; the read itself refuses the others and records it.
func (s Service) may(ctx context.Context, command string) (bool, error) {
	err := s.Ledger.Lookup(ctx, command, func(context.Context, bentopg.Executor, authorization.Decision) error { return nil })
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
		return false, nil
	}
	return err == nil, err
}

// calendar is the time zone the days and months of the caller's company are counted in: that of its company profile
// (POL's configuration of the company's own ID, ConfigAt v1, R33) in force now, whatever instant is asked about.
func (s Service) calendar(ctx context.Context) (*time.Location, error) {
	p, err := identity.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Upstream.Configs.ConfigAt(ctx, polapi.ConfigAtQuery{Kind: polapi.KindCompanyProfile, ConfigID: string(p.Scope.Company), At: s.Clock.Now()})
	if err != nil {
		return nil, err
	}
	if r.Code != "" || r.Data.CompanyProfile == nil {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/", "The company has no company profile in force, and its time zone decides the days: publish one")
	}
	return time.LoadLocation(r.Data.CompanyProfile.TimeZone)
}

// ReceivableAging returns how old the open receivables the caller sees are (receivable.aging).
func (s Service) ReceivableAging(ctx context.Context, q api.AgingQuery) (api.AgingView, error) {
	return s.aging(ctx, api.CommandReceivableAging, settlement.KindSales, fr.KindReceipt, q)
}

// PayableAging returns how old the open payables the caller sees are (payable.aging).
func (s Service) PayableAging(ctx context.Context, q api.AgingQuery) (api.AgingView, error) {
	return s.aging(ctx, api.CommandPayableAging, settlement.KindPurchase, fr.KindPayment, q)
}

// aging ages the installments of the statements of kind by currency and counterparty, beside what the fund records of
// kind fund, and for receivables the credit notes, still hold for them.
func (s Service) aging(ctx context.Context, command, kind, fund string, q api.AgingQuery) (api.AgingView, error) {
	valid := q.Validate()
	at, moment := kernel.Instant(s.Clock.Now()), postgres.Moment(nil)
	if valid == nil && q.AsOf != "" {
		asked, _ := kernel.ParseTimestamp(q.AsOf) // the validation accepted it
		at = kernel.Instant(asked)
		moment = &at
	}
	var zone *time.Location
	if valid == nil {
		permitted, err := s.may(ctx, command)
		if err != nil {
			return api.AgingView{}, err
		}
		if permitted {
			zone, valid = s.calendar(ctx)
		}
	}
	if valid != nil {
		return api.AgingView{}, listquery.Refuse(ctx, s.Ledger, command, valid)
	}
	var v api.AgingView
	err := s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc, sight := scope(ctx), listquery.SightOf(d, nil, 0)
		parties := map[kernel.Currency]map[string]settlement.Aging{}
		count := func(party string, a settlement.Aging) error {
			c := a.Open.Currency()
			if parties[c] == nil {
				parties[c] = map[string]settlement.Aging{}
			}
			sum, ok := parties[c][party]
			if !ok {
				sum = settlement.NewAging(c)
			}
			err := sum.Add(a)
			parties[c][party] = sum
			return err
		}
		open, err := postgres.OpenInstallments(ctx, exec, sc, kind, q.CounterpartyID, moment, sight)
		if err != nil {
			return err
		}
		for _, o := range open {
			if err = count(o.CounterpartyID, settlement.AgingOf(settlement.OpenOf(o.Installment, o.Applied), settlement.DaysPastDue(o.DueAt, at, zone))); err != nil {
				return err
			}
		}
		funds, err := postgres.UnappliedFunds(ctx, exec, sc, fund, q.CounterpartyID, moment, sight)
		if err != nil {
			return err
		}
		for _, f := range funds {
			a := settlement.NewAging(f.Amount.Currency())
			a.Unapplied = f.Amount
			if err = count(f.CounterpartyID, a); err != nil {
				return err
			}
		}
		if kind == settlement.KindSales {
			credits, err := postgres.UnappliedCredits(ctx, exec, sc, q.CounterpartyID, moment, sight)
			if err != nil {
				return err
			}
			for _, n := range credits {
				a := settlement.NewAging(n.Amount.Currency())
				a.Credit = n.Amount
				if err = count(n.CounterpartyID, a); err != nil {
					return err
				}
			}
		}
		v = api.AgingView{AsOf: at, AsOfDate: at.In(zone).Format(time.DateOnly), TimeZone: zone.String()}
		for _, c := range slices.SortedFunc(maps.Keys(parties), byCode) {
			total := settlement.NewAging(c)
			out := api.CurrencyAging{Currency: c.Code(), MinorUnits: c.MinorUnits()}
			for _, party := range slices.Sorted(maps.Keys(parties[c])) {
				a := parties[c][party]
				if err = total.Add(a); err != nil {
					return err
				}
				out.Counterparties = append(out.Counterparties, api.CounterpartyAging{CounterpartyID: party, AgingAmounts: agingAmounts(a, kind)})
			}
			out.AgingAmounts = agingAmounts(total, kind)
			v.Currencies = append(v.Currencies, out)
		}
		return nil
	})
	return v, err
}

func byCode(a, b kernel.Currency) int {
	return cmp.Or(cmp.Compare(a.Code(), b.Code()), cmp.Compare(a.MinorUnits(), b.MinorUnits()))
}

func agingAmounts(a settlement.Aging, kind string) api.AgingAmounts {
	out := api.AgingAmounts{OpenMinor: a.Open.MinorString(), NotDueMinor: a.NotDue.MinorString(), Days1To30Minor: a.To30.MinorString(),
		Days31To60Minor: a.To60.MinorString(), Days61To90Minor: a.To90.MinorString(), DaysOver90Minor: a.Over90.MinorString(),
		UnappliedMinor: a.Unapplied.MinorString()}
	if kind == settlement.KindSales {
		out.UnappliedCreditMinor = a.Credit.MinorString()
	}
	return out
}

// MarginSummary returns what the settled orders of a period earned, of the orders TRD shows the caller
// (order_result.summary).
func (s Service) MarginSummary(ctx context.Context, q api.MarginSummaryQuery) (api.MarginSummary, error) {
	valid := q.Validate()
	f := postgres.ResultFilter{Status: orderresult.StatusSettled}
	var zone *time.Location
	if valid == nil {
		f.ClosedFrom, f.ClosedUntil, _ = kernel.ListPeriod(q.From, q.Until) // the validation accepted it
		permitted, err := s.may(ctx, api.CommandMarginSummary)
		if err != nil {
			return api.MarginSummary{}, err
		}
		if permitted {
			set, err := s.readableOrderSet(ctx)
			if err != nil {
				return api.MarginSummary{}, err
			}
			f.AllOrders, f.Orders = set.All, set.OrderIDs
			zone, valid = s.calendar(ctx)
		}
	}
	if valid != nil {
		return api.MarginSummary{}, listquery.Refuse(ctx, s.Ledger, api.CommandMarginSummary, valid)
	}
	var v api.MarginSummary
	err := s.Ledger.Read(ctx, api.CommandMarginSummary, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		closed, err := postgres.ClosedResults(ctx, exec, scope(ctx), f, q.CustomerID)
		if err != nil {
			return err
		}
		months := map[kernel.Currency]map[string]orderresult.Total{}
		for _, r := range closed {
			c, month := r.Result.Currency(), r.ClosedAt.In(zone).Format("2006-01")
			if months[c] == nil {
				months[c] = map[string]orderresult.Total{}
			}
			sum, ok := months[c][month]
			if !ok {
				sum = orderresult.NewTotal(c)
			}
			if err = sum.Add(r.Total); err != nil {
				return err
			}
			months[c][month] = sum
		}
		v = api.MarginSummary{TimeZone: zone.String(), CheckedAt: kernel.Instant(s.Clock.Now())}
		for _, c := range slices.SortedFunc(maps.Keys(months), byCode) {
			total := orderresult.NewTotal(c)
			out := api.CurrencyMargin{Currency: c.Code(), MinorUnits: c.MinorUnits()}
			for _, month := range slices.Backward(slices.Sorted(maps.Keys(months[c]))) {
				m := months[c][month]
				if err = total.Add(m); err != nil {
					return err
				}
				out.Months = append(out.Months, api.MonthMargin{Month: month, MarginAmounts: marginAmounts(m)})
			}
			out.MarginAmounts = marginAmounts(total)
			v.Currencies = append(v.Currencies, out)
		}
		return nil
	})
	return v, err
}

func marginAmounts(t orderresult.Total) api.MarginAmounts {
	return api.MarginAmounts{Orders: t.Orders, NetSalesMinor: t.NetSales.MinorString(), CreditsMinor: t.Credits.MinorString(),
		PurchaseCostMinor: t.PurchaseCost.MinorString(), WriteOffCostMinor: t.WriteOffCost.MinorString(),
		DirectChargesMinor: t.DirectCharges.MinorString(), ResultMinor: t.Result.MinorString(), Margin: t.Margin()}
}

// stateFigures states of each result of a page what order_result.get derives of it now (live). What the other contexts
// say of the orders is asked for after the list's transaction and before the one the figures are derived in.
func (s Service) stateFigures(ctx context.Context, page []api.OrderResultSummary) error {
	facts := make([]resultFacts, len(page))
	for i := range page {
		var err error
		if facts[i], err = s.resultFacts(ctx, page[i].OrderID); err != nil {
			return err
		}
	}
	return s.Ledger.Lookup(ctx, api.CommandListOrderResults, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		for i := range page {
			page[i].Figures, page[i].FiguresRefused = nil, ""
			x, err := s.live(ctx, exec, facts[i])
			if rej, ok := kernel.AsRejection(err); ok {
				page[i].FiguresRefused = rej.Code
				continue
			}
			if err != nil {
				return err
			}
			f := x.content.Figures
			page[i].Figures = &api.LiveFigures{AsOf: f.AsOf, Currency: f.Currency, MinorUnits: f.MinorUnits, Cancelled: f.Cancelled,
				Forecast: liveFigure(f.Forecast), Executing: liveFigure(f.Executing), Confirmed: liveFigure(f.Confirmed.FigureView)}
		}
		return nil
	})
}

func liveFigure(f api.FigureView) api.LiveFigure {
	return api.LiveFigure{NetSalesMinor: f.NetSalesMinor, CreditsMinor: f.CreditsMinor, PurchaseCostMinor: f.PurchaseCostMinor,
		DirectChargesMinor: f.DirectChargesMinor, ResultMinor: f.ResultMinor, Margin: f.Margin, Gaps: f.Gaps}
}
