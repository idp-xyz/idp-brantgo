package application

import (
	"context"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// get runs the audited read command of object id: fn fills the view from this company's copies. An object that is not
// there, or a caller without the company's data scope, is NOT_FOUND.
func (s Service) get(ctx context.Context, command, id string, fn func(ctx context.Context, w *work) (found bool, err error)) error {
	return s.Ledger.Read(ctx, command, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		if !kernel.ValidIdentifier(id) || !companyWide(d) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		w, err := s.begin(ctx, exec)
		if err != nil {
			return err
		}
		found, err := fn(ctx, w)
		if err == nil && !found {
			err = kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		return err
	})
}

func actView(s seal.Stamp) api.ActView {
	return api.ActView{CompanyID: s.Company, Actor: s.By, At: s.At}
}

// GetCounterpart returns the registration of company id with its history.
func (s Service) GetCounterpart(ctx context.Context, id string) (v api.CounterpartView, err error) {
	err = s.get(ctx, api.CommandGetCounterpart, id, func(ctx context.Context, w *work) (bool, error) {
		c, err := postgres.CounterpartSummary(ctx, w.exec, w.scope, id)
		if err != nil || c == nil {
			return false, err
		}
		v = api.CounterpartView{CounterpartSummary: *c}
		history, err := postgres.Registrations(ctx, w.exec, w.scope, id)
		for _, r := range history {
			v.History = append(v.History, api.RegistrationView{Version: r.Version, State: r.State, PartyID: r.PartyID, Side: r.Side, EvidenceIDs: r.EvidenceIDs,
				Reason: r.Reason, By: kernel.ActorRef{Kind: kernel.ActorKind(r.ByKind), ID: r.ByID}, At: kernel.Instant(r.At)})
		}
		return true, err
	})
	return v, err
}

// GetAgreement returns an agreement with its versions, signatures and notices.
func (s Service) GetAgreement(ctx context.Context, id string) (v api.AgreementView, err error) {
	err = s.get(ctx, api.CommandGetAgreement, id, func(ctx context.Context, w *work) (bool, error) {
		a, err := w.agreement(ctx, id)
		if err != nil || a == nil {
			return false, err
		}
		v = agreementView(a)
		if now := a.is.At(w.now); now != nil {
			v.InForceVersion = now.Version
		}
		return true, nil
	})
	return v, err
}

func agreementView(a *agreementCopy) api.AgreementView {
	latest := a.is.Latest()
	v := api.AgreementView{AgreementID: a.row.ID, Number: latest.Number, State: a.is.State(), RowVersion: a.row.RowVersion, CounterpartCompanyID: a.row.Counterpart,
		Side: a.row.Side, SellerCompanyID: latest.Seller, BuyerCompanyID: latest.Buyer, ProposedByCompanyID: a.is.Proposer(), WaitingVersion: a.row.Waiting,
		ToSign: a.row.ToSign, UpdatedAt: kernel.Instant(a.row.UpdatedAt)}
	if e := a.is.Ending(); e != nil {
		v.EndsAt = e.EndsAt
	}
	for i := range a.is.Versions {
		v.Versions = append(v.Versions, versionView(&a.is.Versions[i]))
	}
	for _, e := range a.is.Ends {
		v.Ends = append(v.Ends, api.AgreementEndView{EndsAt: e.EndsAt, Reason: e.Reason, By: actView(e.Stamp)})
	}
	return v
}

func versionView(t *agreement.Version) api.AgreementVersionView {
	v := api.AgreementVersionView{Version: t.Version, ContentSHA256: t.SHA256, Number: t.Number, Currency: t.Currency.Code, MinorUnits: t.Currency.MinorUnits,
		GroupCurrency: t.GroupCurrency.Code, GroupMinorUnits: t.GroupCurrency.MinorUnits,
		Price: api.PriceRule{Rule: t.Price.Rule, Ratio: t.Price.Ratio, Digits: t.Price.Digits}, SkuIDs: t.SkuIDs, TradeTerms: t.TradeTerms,
		PaymentDays: t.PaymentDays, NoticeDays: t.NoticeDays, ValidFrom: t.ValidFrom, ValidUntil: t.ValidUntil, DisclosesCost: t.DisclosesCost, Agreed: t.Agreed(),
		Proposed: actView(t.Proposed)}
	for _, i := range t.Price.Items {
		v.Price.Items = append(v.Price.Items, api.PriceItem(i))
	}
	for _, e := range t.Evidence {
		v.Evidence = append(v.Evidence, api.EvidenceView(e))
	}
	for _, x := range t.Signatures {
		v.Signatures = append(v.Signatures, actView(x))
	}
	if t.Decline != nil {
		by := actView(t.Decline.Stamp)
		v.Declined, v.DeclineReason = &by, t.Decline.Reason
	}
	return v
}

// GetOrder returns an internal order with its versions, the answers to them and both companies' bindings.
func (s Service) GetOrder(ctx context.Context, id string) (v api.InternalOrderView, err error) {
	err = s.get(ctx, api.CommandGetOrder, id, func(ctx context.Context, w *work) (bool, error) {
		o, err := w.order(ctx, id)
		if err != nil || o == nil {
			return false, err
		}
		terms, err := w.terms(ctx, o)
		if err != nil {
			return false, err
		}
		v = orderView(o)
		v.AgreementNumber = terms.Number
		if o.is.State() == internalorder.Accepted {
			v.SettlementState, err = o.settled.State()
		}
		return true, err
	})
	return v, err
}

func orderView(o *orderCopy) api.InternalOrderView {
	r, first := o.row, o.is.First()
	v := api.InternalOrderView{InternalOrderID: r.ID, State: r.State, RowVersion: r.RowVersion, CounterpartCompanyID: r.Counterpart, Side: r.Side,
		SellerCompanyID: first.Seller, BuyerCompanyID: first.Buyer, AgreementID: first.AgreementID, AgreementVersion: first.AgreementVersion,
		ExternalOrderID: first.External.OrderID, Currency: r.Currency, MinorUnits: r.MinorUnits, CurrentVersion: r.Current, WaitingVersion: r.Waiting,
		Deviating: r.SellerBinding == internalorder.StateDeviating || r.BuyerBinding == internalorder.StateDeviating, UpdatedAt: kernel.Instant(r.UpdatedAt)}
	if r.State != internalorder.Cancelled {
		v.SellerBinding, v.BuyerBinding = bindingView(o.is.Sold), bindingView(o.is.Bought)
	}
	for i := range o.is.Versions {
		p := &o.is.Versions[i]
		x := api.InternalOrderVersionView{Version: p.Number, Cancels: p.Content == nil, Reason: p.Reason, ContentSHA256: p.SHA256, Placed: actView(p.Placed)}
		if p.Content != nil {
			x.ExternalOrderRevision, x.TotalMinor = p.Content.External.Revision, p.Content.TotalMinor
			for _, l := range p.Content.Lines {
				x.Lines = append(x.Lines, lineView(l))
			}
		}
		if a := o.is.AnswerOf(p.Number); a != nil {
			x.Answer = &api.AnswerView{Accepted: a.Accepted, Reason: a.Reason, By: actView(a.Stamp)}
		}
		v.Versions = append(v.Versions, x)
	}
	if a := o.is.Asked(); a != nil {
		v.CancelRequested = &api.CancelRequestView{Reason: a.Reason, By: actView(a.Stamp)}
	}
	return v
}

func lineView(l internalorder.Line) api.InternalOrderLineView {
	return api.InternalOrderLineView{LineID: l.LineID, SkuID: l.SkuID, SpecRevision: l.SpecRevision, UnitID: l.UnitID, Quantity: l.Quantity, UnitPrice: l.UnitPrice,
		AmountMinor: l.AmountMinor, Derivation: derivationView(l.Derivation)}
}

func derivationView(d agreement.Derivation) api.PriceDerivationView {
	v := api.PriceDerivationView{Rule: d.Rule, Amount: d.Amount, Ratio: d.Ratio, Digits: d.Digits}
	if e := d.External; e != nil {
		v.ExternalUnitPrice, v.ExternalPriceBasisQuantity, v.ExternalDiscountRatio = e.UnitPrice, e.PriceBasisQuantity, e.DiscountRatio
	}
	return v
}

func bindingView(b *internalorder.Bound) *api.BindingView {
	if b == nil {
		return nil
	}
	v := &api.BindingView{State: b.State, Version: b.Version, Judged: actView(b.Stamp)}
	for _, d := range b.Documents {
		v.Documents = append(v.Documents, api.BoundDocumentView{Kind: d.Kind, DocumentID: d.ID})
	}
	for _, d := range b.Differences {
		v.Differences = append(v.Differences, api.BindingDifferenceView{What: d.What, LineID: d.LineID, InternalOrder: d.Internal, Document: d.Document})
	}
	return v
}

// GetSettlement returns the settlement of an internal order: both statements and every difference between them.
func (s Service) GetSettlement(ctx context.Context, id string) (v api.SettlementView, err error) {
	err = s.get(ctx, api.CommandGetSettlement, id, func(ctx context.Context, w *work) (bool, error) {
		o, err := w.order(ctx, id)
		if err != nil || o == nil || o.is.State() != internalorder.Accepted {
			return false, err
		}
		v, err = settlementView(o, w)
		return true, err
	})
	return v, err
}

func settlementView(o *orderCopy, w *work) (api.SettlementView, error) {
	r, x, first := o.row, &o.settled, o.is.First()
	v := api.SettlementView{InternalOrderID: r.ID, RowVersion: r.RowVersion, CounterpartCompanyID: r.Counterpart, Side: r.Side, SellerCompanyID: first.Seller,
		BuyerCompanyID: first.Buyer, Currency: r.Currency, MinorUnits: r.MinorUnits, CheckedAt: w.now}
	var err error
	if v.State, err = x.State(); err != nil {
		return v, err
	}
	if v.Seller, err = statementView(x.Seller); err != nil {
		return v, err
	}
	if v.Buyer, err = statementView(x.Buyer); err != nil {
		return v, err
	}
	differences, err := x.Differences()
	if err != nil {
		return v, err
	}
	acceptance := func(d settlement.Difference, company string) *api.AcceptanceView {
		a := x.Acceptance(d, company, w.now)
		if a == nil {
			return nil
		}
		return &api.AcceptanceView{Reason: a.Reason, Until: kernel.Instant(a.Until), By: actView(a.Stamp)}
	}
	for _, d := range differences {
		one := api.SettlementDifferenceView{Difference: api.Difference(d), SellerAcceptance: acceptance(d, x.Seller.Company), BuyerAcceptance: acceptance(d, x.Buyer.Company)}
		if until, ok := x.AcceptedUntil(d, w.now); ok {
			one.AcceptedUntil = kernel.Instant(until)
		}
		v.Differences = append(v.Differences, one)
	}
	return v, nil
}

func statementView(s *settlement.Stated) (*api.StatementView, error) {
	if s == nil {
		return nil, nil
	}
	cur, err := s.Currency.Kernel()
	if err != nil {
		return nil, err
	}
	v := &api.StatementView{Number: s.Number, AsOf: kernel.Instant(s.AsOf), Stated: actView(s.Stamp)}
	x := reader{currency: cur}
	var amount, credited, paid []kernel.Money
	for _, e := range s.Entries {
		v.Entries = append(v.Entries, api.StatementEntryView(e))
		amount, credited = append(amount, x.money(e.AmountMinor)), append(credited, x.money(e.CreditedMinor))
	}
	for _, d := range s.Documents {
		v.Payments = append(v.Payments, api.StatementPaymentView(d))
		paid = append(paid, x.money(d.PaidMinor))
	}
	sums := make([]kernel.Money, 3)
	for i, list := range [][]kernel.Money{amount, credited, paid} {
		if x.err == nil {
			sums[i], x.err = kernel.Sum(cur, list...)
		}
	}
	if x.err != nil {
		return nil, x.err
	}
	rest, err := kernel.Sum(cur, sums[0], sums[1].Neg(), sums[2].Neg())
	v.AmountMinor, v.CreditedMinor, v.PaidMinor, v.OpenMinor = sums[0].MinorString(), sums[1].MinorString(), sums[2].MinorString(), rest.MinorString()
	return v, err
}

// GetMessage returns a message of the channel.
func (s Service) GetMessage(ctx context.Context, id string) (v api.MessageView, err error) {
	err = s.get(ctx, api.CommandGetMessage, id, func(ctx context.Context, w *work) (bool, error) {
		m, err := postgres.MessageView(ctx, w.exec, w.scope, id)
		if err != nil || m == nil {
			return false, err
		}
		v = *m
		return true, nil
	})
	return v, err
}

// GetGroupMargin returns what the group earned on an internal order (ICO-INV-008).
func (s Service) GetGroupMargin(ctx context.Context, id string) (v api.GroupMarginView, err error) {
	err = s.get(ctx, api.CommandGetGroupMargin, id, func(ctx context.Context, w *work) (bool, error) {
		o, err := w.order(ctx, id)
		if err != nil || o == nil || o.is.State() != internalorder.Accepted {
			return false, err
		}
		terms, err := w.terms(ctx, o)
		if err != nil {
			return false, err
		}
		g, err := settlement.GroupOf(o.settled, terms.GroupCurrency, o.result())
		v = groupView(g, o)
		v.InternalOrderID = id
		return true, err
	})
	return v, err
}

// GetOrderGroupMargin returns what the group earned on this company's external order id with the accepted internal
// orders on it.
func (s Service) GetOrderGroupMargin(ctx context.Context, id string) (v api.GroupMarginView, err error) {
	err = s.get(ctx, api.CommandGetOrderGroupMargin, id, func(ctx context.Context, w *work) (bool, error) {
		all, err := w.ordersOn(ctx, id)
		if err != nil {
			return false, err
		}
		var parts []settlement.OrderPart
		var on []*orderCopy
		for _, o := range all {
			if o.is.State() != internalorder.Accepted {
				continue
			}
			terms, err := w.terms(ctx, o)
			if err != nil {
				return false, err
			}
			on = append(on, o)
			parts = append(parts, settlement.OrderPart{InternalOrderID: o.row.ID, Settlement: o.settled, GroupCurrency: terms.GroupCurrency, Result: o.result()})
		}
		if len(parts) == 0 {
			return false, nil
		}
		g, err := settlement.GroupOfOrder(parts)
		v = groupView(g, on...)
		v.OrderID = id
		return true, err
	})
	return v, err
}

func groupView(g settlement.Group, on ...*orderCopy) api.GroupMarginView {
	text := func(m *kernel.Money) string {
		if m == nil {
			return ""
		}
		return m.MinorString()
	}
	v := api.GroupMarginView{Currency: g.Currency.Code(), MinorUnits: g.Currency.MinorUnits(), RevenueMinor: text(g.Revenue), BuyerCostsMinor: text(g.BuyerCosts),
		SellerCostsMinor: text(g.SellerCosts), InternalCurrency: on[0].row.Currency, InternalMinorUnits: on[0].row.MinorUnits, InternalSaleMinor: text(g.InternalSale),
		InternalPurchaseMinor: text(g.InternalPurchase), HeldMinor: text(g.Held), UnrealisedProfitMinor: text(g.Unrealised), MarginMinor: text(g.Margin),
		BuyerFXDifferenceMinor: text(g.BuyerFX), SellerFXDifferenceMinor: text(g.SellerFX), Open: g.Open}
	for _, l := range g.Lines {
		v.Lines = append(v.Lines, api.GroupLineView(l))
	}
	v.Side, v.CounterpartCompanyID, v.ExternalOrderID = on[0].row.Side, on[0].row.Counterpart, on[0].row.ExternalOrderID
	if slices.ContainsFunc(on, func(o *orderCopy) bool { return o.row.Counterpart != v.CounterpartCompanyID }) {
		v.CounterpartCompanyID = ""
	}
	for _, o := range on {
		v.Gaps = append(v.Gaps, o.kept.Gaps...)
		if x := o.settled.Seller; x != nil {
			one := api.GroupStatementView{InternalOrderID: o.row.ID, CompanyID: x.Company, AsOf: kernel.Instant(x.AsOf), AgreementRate: rateView(x.Seller.AgreementRate)}
			if r := o.result(); r != nil {
				one.ResultCurrency, one.ResultRate = r.Currency.Code, rateView(r.Rate)
			}
			v.Statements = append(v.Statements, one)
		}
		if x := o.settled.Buyer; x != nil {
			v.Statements = append(v.Statements, api.GroupStatementView{InternalOrderID: o.row.ID, CompanyID: x.Company, AsOf: kernel.Instant(x.AsOf),
				ResultCurrency: x.Buyer.Currency.Code, ResultRate: rateView(x.Buyer.Rate)})
		}
	}
	return v
}

func rateView(r *settlement.Rate) *api.GroupRateView {
	if r == nil {
		return nil
	}
	return &api.GroupRateView{FXRate: api.ConfigRef{Kind: api.KindFXRate, ConfigID: r.ConfigID, Revision: r.Revision}, FXRateHash: r.ContentSHA256,
		FromCurrency: r.From, ToCurrency: r.To, Rate: r.Value}
}
