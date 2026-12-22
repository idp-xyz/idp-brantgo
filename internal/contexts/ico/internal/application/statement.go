package application

import (
	"cmp"
	"context"
	"slices"

	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/settlement"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// basis is what a company's statement is made of, as the owners read it before the transaction: STL's figures of its own
// export order (R101), the shipments their sales lines are of (R100), for the buyer the deliveries its purchases are of
// (R99), and the rates to the group currency (R102).
type basis struct {
	view
	figures       stlapi.OrderFigures
	shipments     map[fulapi.ShipmentLineKey]fulapi.ShipmentLineRef
	commitments   []purapi.CommitmentRef
	resultRate    *settlement.Rate
	agreementRate *settlement.Rate
}

// readBasis reads what StateSettlement cmd states. The basis has no figures while the company bound no document.
func (s Service) readBasis(ctx context.Context, cmd api.StateSettlement) (b basis, err error) {
	if b.view, err = s.view(ctx, cmd.InternalOrderID); err != nil || b.order == nil || b.order.own == nil {
		return b, err
	}
	const path = "/args/internal_order_id"
	id := b.order.row.OrderID
	figures, ok, err := s.Upstream.Figures.ResolveOrderFigures(ctx, id)
	if err != nil {
		return b, err
	}
	if !ok {
		return b, kernel.Reject(kernel.CodeReferenceInvalid, path, "The settlement has no figures of export order "+id)
	}
	b.figures = figures
	lines, err := s.Upstream.Shipments.ResolveOrderShipmentLines(ctx, []string{id})
	if err != nil {
		return b, err
	}
	b.shipments = map[fulapi.ShipmentLineKey]fulapi.ShipmentLineRef{}
	for _, l := range lines[id] {
		b.shipments[l.Key] = l
	}
	agreed, group := b.terms.Currency.Code, b.terms.GroupCurrency.Code
	if b.resultRate, err = s.rate(ctx, cmd.ResultRate, figures.Currency, group, "/args/result_rate"); err != nil {
		return b, err
	}
	if b.order.row.Side == registration.Sells {
		b.agreementRate, err = s.rate(ctx, cmd.AgreementRate, agreed, group, "/args/agreement_rate")
		return b, err
	}
	if cmd.AgreementRate != nil {
		return b, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/agreement_rate", "The selling company states the rate of the agreement's currency")
	}
	b.commitments, err = s.commitments(ctx, b.order.documents())
	return b, err
}

// rate reads POL's fx_rate revision ref, named at path, from currency from to currency to for the group's consolidation.
// It is named when the two differ and only then: none is ever assumed.
func (s Service) rate(ctx context.Context, ref *api.ConfigRef, from, to, path string) (*settlement.Rate, error) {
	switch {
	case from == to && ref == nil:
		return nil, nil
	case from == to:
		return nil, kernel.Reject(kernel.CodeInvalidKnownValue, path, "The figures are in "+to+", the group's currency: no rate applies")
	case ref == nil:
		return nil, api.Reject(api.CodeFXScopeMismatch, path, "Name the fx_rate revision of purpose "+polapi.PurposeGroupConsolidation+" from "+from+" to "+to)
	}
	x, err := s.Upstream.Rates.LookupFX(ctx, polapi.FXQuery{FromCurrency: from, ToCurrency: to, Purpose: polapi.PurposeGroupConsolidation, At: s.Clock.Now(),
		Rate: &polapi.ConfigRef{Kind: ref.Kind, ConfigID: ref.ConfigID, Revision: ref.Revision}})
	if rej, refused := kernel.AsRejection(err); refused {
		return nil, kernel.RejectAs(rej.Code, rej.Category, path, "Not a rate in force of purpose "+polapi.PurposeGroupConsolidation+" from "+from+" to "+to)
	}
	if err != nil {
		return nil, err
	}
	return &settlement.Rate{ConfigID: x.Rate.ConfigID, Revision: x.Rate.Revision, ContentSHA256: x.ContentHash, From: from, To: to, Value: x.Value.Rate().String()}, nil
}

// lineOf returns the internal order's line of the export order's line id: the seller bound it, the buyer's is its own.
// A line bound to none keeps its own name, which the other company does not have.
func (o *orderCopy) lineOf(id string) string {
	i := slices.IndexFunc(o.own.facts.Lines, func(l internalorder.DocumentLine) bool { return l.DocLineID == id && l.LineID != "" })
	if o.row.Side == registration.Buys || i < 0 {
		return id
	}
	return o.own.facts.Lines[i].LineID
}

// delivery names the supplier's document of delivery id: its reference, or without one the delivery itself.
func (b *basis) delivery(id string) string {
	for _, c := range b.commitments {
		for _, d := range c.Deliveries {
			if d.DeliveryID == id {
				return cmp.Or(d.SupplierReference, d.Number, d.DeliveryID)
			}
		}
	}
	return id
}

// reader reads stated quantities, and amounts in currency, and keeps the first error.
type reader struct {
	currency kernel.Currency
	err      error
}

func (r *reader) money(minor string) kernel.Money {
	m, err := kernel.ParseMinor(r.currency, minor)
	r.err = cmp.Or(r.err, err)
	return m
}

func (r *reader) quantity(s string) kernel.Decimal {
	q, err := kernel.ParseDecimal(s, kernel.QuantityFormat)
	r.err = cmp.Or(r.err, err)
	return q
}

// rows are the lines of the standing statements that settle o: of the seller's sales, by shipment, or of the buyer's
// purchases on its bound commitments, by delivery.
func (b *basis) rows(o *orderCopy) ([]settlement.Row, error) {
	cur, err := o.is.First().Currency.Kernel()
	if err != nil {
		return nil, err
	}
	entries := b.figures.Sales
	if o.row.Side == registration.Buys {
		entries = nil
		for _, e := range b.figures.Purchases {
			if slices.Contains(o.documents(), e.CommitmentID) {
				entries = append(entries, e)
			}
		}
	}
	x := reader{currency: cur}
	rows := make([]settlement.Row, len(entries))
	for i, e := range entries {
		if e.Currency != cur.Code() {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/internal_order_id", "Statement "+e.StatementNumber+" is in "+e.Currency+
				", the internal order in "+cur.Code())
		}
		r := settlement.Row{Document: b.delivery(e.SourceID), LineID: o.lineOf(e.OrderLineID), Quantity: x.quantity(e.Quantity), Amount: x.money(e.AmountMinor),
			Credited: x.money(e.CreditedMinor), Paid: x.money(e.PaidMinor)}
		if o.row.Side == registration.Sells {
			r.Document, r.ShipmentID = cmp.Or(b.shipmentLine(e).ShipmentNumber, e.SourceID), e.SourceID
		}
		rows[i] = r
	}
	return rows, x.err
}

// shipmentLine is the shipment line sales line e settles.
func (b *basis) shipmentLine(e stlapi.StatementEntry) fulapi.ShipmentLineRef {
	return b.shipments[fulapi.ShipmentLineKey{ShipmentID: e.SourceID, LineID: e.SourceLineID}]
}

// seller are the seller's figures for the group's margin, and what it keeps to itself of them: its result where the
// agreement does not disclose it, and what its result leaves open, of which the other company learns the number.
func (b *basis) seller(o *orderCopy) (*settlement.SellerFigures, kept) {
	f := b.figures
	result := &settlement.SellerResult{Currency: seal.Currency{Code: f.Currency, MinorUnits: f.MinorUnits}, Rate: b.resultRate,
		CostOfSalesMinor: f.CostOfSalesMinor, WriteOffsMinor: f.WriteOffsMinor, ChargesMinor: f.DirectChargesMinor, FXDifferenceMinor: f.FXDifferenceMinor}
	for _, l := range f.Lines {
		result.Lines = append(result.Lines, settlement.LineCost{LineID: o.lineOf(l.OrderLineID), CostMinor: l.CostOfSalesMinor})
	}
	out := &settlement.SellerFigures{AgreementRate: b.agreementRate, Gaps: len(f.Gaps)}
	k := kept{Gaps: append(slices.Clone(f.Gaps), f.FXGaps...)}
	if b.terms.DisclosesCost {
		out.Result = result
	} else {
		k.Result = result
	}
	return out, k
}

// buyer are the buyer's figures for the group's margin, from its external order and every accepted internal order on it,
// and what they leave open.
func (w *work) buyer(ctx context.Context, b *basis, o *orderCopy) (*settlement.BuyerFigures, kept, error) {
	cur, err := kernel.NewCurrency(b.figures.Currency, b.figures.MinorUnits)
	if err != nil {
		return nil, kept{}, err
	}
	f, x := b.figures, reader{currency: cur}
	facts := settlement.ExternalFacts{OrderID: f.OrderID, Currency: cur, Sales: x.money(f.NetSalesMinor), Credits: x.money(f.CreditsMinor),
		Charges: x.money(f.DirectChargesMinor), WriteOffs: x.money(f.WriteOffsMinor), CostOfSales: map[string]kernel.Money{}}
	if f.FXDifferenceMinor != "" {
		fx := x.money(f.FXDifferenceMinor)
		facts.FXDifference = &fx
	}
	for _, l := range f.Lines {
		facts.CostOfSales[l.OrderLineID] = x.money(l.CostOfSalesMinor)
	}
	for _, l := range o.own.facts.Source.Lines {
		facts.Lines = append(facts.Lines, settlement.OrderedLine{LineID: l.LineID, Quantity: x.quantity(l.Quantity), Net: x.money(l.NetMinor).Decimal()})
	}
	for _, e := range f.Sales {
		facts.Sold = append(facts.Sold, settlement.SoldLine{LineID: e.OrderLineID, CommitmentID: b.shipmentLine(e).CommitmentID, Quantity: x.quantity(e.Quantity),
			Net: x.money(e.NetMinor).Decimal(), Credited: x.money(e.CreditedMinor).Decimal()})
	}
	for _, e := range f.Purchases {
		l := settlement.PurchasedLine{LineID: e.OrderLineID, CommitmentID: e.CommitmentID, Quantity: x.quantity(e.Quantity)}
		if e.CostMinor != "" {
			cost := x.money(e.CostMinor)
			l.Cost = &cost
		}
		facts.Purchased = append(facts.Purchased, l)
	}
	all, err := w.ordersOn(ctx, o.row.ExternalOrderID)
	if err != nil {
		return nil, kept{}, err
	}
	for _, i := range all {
		if i.is.State() != internalorder.Accepted {
			continue
		}
		p := settlement.Pair{InternalOrderID: i.row.ID, Commitments: i.documents(), Lines: map[string]kernel.Decimal{}}
		for _, l := range i.is.CurrentContent().Lines {
			p.Lines[l.LineID] = x.quantity(l.Quantity)
		}
		facts.Pairs = append(facts.Pairs, p)
	}
	if x.err != nil {
		return nil, kept{}, x.err
	}
	out, gaps, err := settlement.Buyer(facts, o.row.ID)
	gaps = append(slices.Clone(f.Gaps), gaps...)
	out.Rate, out.Gaps = b.resultRate, len(gaps)
	return &out, kept{Gaps: append(gaps, f.FXGaps...)}, err
}

// settled is an internal order as a receipt about its settlement names it.
type settled struct{ *orderCopy }

func (s settled) outcome() action.Outcome {
	out := s.orderCopy.outcome()
	out.Status = s.state
	return out
}

// StateSettlement runs internal_settlement.state: the company says what its settlement has, which the two latest
// statements are compared by (ICO-INV-007). It changes nothing in either company's settlement.
func (s Service) StateSettlement(ctx context.Context, cmd api.StateSettlement) (api.Receipt, error) {
	var b basis
	var refusal error
	return s.run(ctx, cmd, cmd.InternalOrderID, "", cmd.Validate(), &act{of: "internal_order_id",
		prepare: func(ctx context.Context) error {
			b, refusal = s.readBasis(ctx, cmd)
			return passed(refusal)
		},
		lock: func(ctx context.Context, w *work) error { return w.lockOrder(ctx, cmd.InternalOrderID) },
		do: func(ctx context.Context, w *work) (object, error) {
			o, err := w.openAccepted(ctx, cmd.InternalOrderID, cmd.ExpectedVersion, "")
			switch {
			case err != nil:
				return nil, err
			case o.own == nil:
				return nil, refuse("/args/internal_order_id", "This company has bound no document to the internal order: there is nothing to settle")
			case refusal != nil:
				return nil, refusal
			}
			if err = b.unchanged(o); err != nil {
				return nil, err
			}
			rows, err := b.rows(o)
			if err != nil {
				return nil, err
			}
			st := settlement.Statement{Number: 1, AsOf: b.figures.AsOf, Currency: o.is.First().Currency}
			if last := *o.settled.Of(w.self(), o.is.First().Seller); last != nil {
				st.Number = last.Number + 1
			}
			if st.Entries, st.Documents, err = settlement.Collect(rows); err != nil {
				return nil, err
			}
			var k kept
			if o.row.Side == registration.Sells {
				st.Seller, k = b.seller(o)
			} else if st.Buyer, k, err = w.buyer(ctx, &b, o); err != nil {
				return nil, err
			}
			return settled{o}, w.say(ctx, o.row.Counterpart, settlement.KindStated, o.row.ID, st, k)
		},
	})
}

// AcceptDifference runs internal_settlement.accept_difference.
func (s Service) AcceptDifference(ctx context.Context, cmd api.AcceptDifference) (api.Receipt, error) {
	d, until := settlement.Difference(cmd.Difference), api.Time(cmd.Until)
	return s.run(ctx, cmd, cmd.InternalOrderID, cmd.Reason, cmd.Validate(), &act{of: "internal_order_id",
		lock: func(ctx context.Context, w *work) error { return w.lockOrder(ctx, cmd.InternalOrderID) },
		do: func(ctx context.Context, w *work) (object, error) {
			o, err := w.openAccepted(ctx, cmd.InternalOrderID, cmd.ExpectedVersion, "")
			if err != nil {
				return nil, err
			}
			if !w.now.Before(until) {
				return nil, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/until", "The acceptance would end before it begins")
			}
			if err = o.settled.MayAccept(d, w.self(), w.by, w.now); err != nil {
				return nil, err
			}
			return settled{o}, w.say(ctx, o.row.Counterpart, settlement.KindDifferenceAccepted, o.row.ID,
				settlement.Acceptance{Difference: d, Reason: cmd.Reason, Until: until}, nil)
		},
	})
}
