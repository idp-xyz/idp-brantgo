package application

import (
	"context"

	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// GetPlacement returns what an internal order can take of this company's export order now (internal_order.placement). It
// finds what internal_order.place finds, by the same rules: the export order and what was delivered are read before the
// transaction, the agreement and what is held of the order in it. What it shows of the export order is TRD's, so TRD
// decides, by its own audited read, whether the caller sees that order.
func (s Service) GetPlacement(ctx context.Context, q api.PlacementQuery) (v api.PlacementView, err error) {
	var external *exportOrder
	var before view
	var delivered goods
	f, refusal := s.Upstream.Orders.GetOrderSnapshot(ctx, q.OrderID)
	if refusal == nil {
		external, refusal = s.exportOrderOf(ctx, f, "/id")
	}
	if refusal == nil && q.InternalOrderID != "" {
		if before, refusal = s.view(ctx, q.InternalOrderID); refusal == nil {
			delivered, refusal = s.moved(ctx, before.order)
		}
	}
	if err = passed(refusal); err != nil {
		return v, err
	}
	err = s.get(ctx, api.CommandGetPlacement, q.OrderID, func(ctx context.Context, w *work) (bool, error) {
		if external == nil {
			return false, refusal
		}
		v = api.PlacementView{OrderID: q.OrderID, OrderRevision: external.Binding.OrderRevision, OrderStatus: external.Status, InternalOrderID: q.InternalOrderID,
			CheckedAt: w.now}
		o, err := w.placedOn(ctx, q)
		if err == nil {
			err = refusal
		}
		if err != nil {
			return false, err
		}
		t, refused, err := w.termsFor(ctx, q, o, &v)
		if err != nil {
			return false, err
		}
		if refused == nil && o == nil && external.Status != trdapi.OrderActive { // what OrderGuard v1 answers
			refused = trdapi.OrderVerdict{Known: true, Code: trdapi.CodeOrderNotActive}.Check("/args/order_id")
		}
		v.Refusal = refusalView(refused)
		if o != nil {
			if err = before.unchanged(o); err != nil {
				return false, err
			}
		}
		v.Lines, err = w.placementLines(ctx, external, t, o, delivered.lines)
		return true, err
	})
	if err != nil {
		return api.PlacementView{}, err
	}
	return v, nil
}

// placedOn returns the internal order q asks for the next version of, nil for a new one: this company buys by it, for
// the export order asked.
func (w *work) placedOn(ctx context.Context, q api.PlacementQuery) (*orderCopy, error) {
	if q.InternalOrderID == "" {
		return nil, nil
	}
	o, err := w.order(ctx, q.InternalOrderID)
	switch {
	case err != nil:
		return nil, err
	case o == nil:
		return nil, kernel.Reject(kernel.CodeNotFound, "/internal_order_id", "")
	case o.row.Side != registration.Buys || o.row.ExternalOrderID != q.OrderID:
		return nil, kernel.Reject(kernel.CodeInvalidKnownValue, "/internal_order_id", "The internal order does not buy for this export order")
	case q.AgreementID != "" && q.AgreementID != o.row.AgreementID:
		return nil, kernel.Reject(kernel.CodeInvalidKnownValue, "/agreement_id", "The internal order is under another agreement")
	}
	return o, nil
}

// termsFor returns the terms the lines are priced by: those o is under, or for a new internal order the version in force
// of the agreement q names. It states in v whose they are. refused is why nothing can be placed under them; without an
// agreement there are none.
func (w *work) termsFor(ctx context.Context, q api.PlacementQuery, o *orderCopy, v *api.PlacementView) (t *agreement.Version, refused, err error) {
	company := ""
	switch {
	case o != nil:
		v.AgreementID, company = o.row.AgreementID, o.row.Counterpart
	case q.AgreementID != "":
		a, err := w.agreement(ctx, q.AgreementID)
		if err != nil {
			return nil, nil, err
		}
		if a == nil {
			return nil, nil, kernel.Reject(kernel.CodeNotFound, "/agreement_id", "")
		}
		v.AgreementID, v.AgreementNumber, company = a.row.ID, a.row.Number, a.row.Counterpart
	default:
		return nil, nil, nil
	}
	v.CounterpartCompanyID = company
	if w.roots[company], err = postgres.LoadCounterpart(ctx, w.exec, w.scope, company); err != nil {
		return nil, nil, err
	}
	if o != nil {
		if refused = open(w.roots[company], "/args/internal_order_id"); refused == nil {
			refused = o.is.MayPlace()
		}
		t, err = w.terms(ctx, o)
	} else if t, err = w.inForce(ctx, q.AgreementID); passed(err) == nil {
		refused, err = err, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if t != nil {
		v.AgreementNumber, v.AgreementVersion, v.Currency, v.MinorUnits = t.Number, t.Version, t.Currency.Code, t.Currency.MinorUnits
	}
	return t, refused, nil
}

// placementLines returns every line of external with what is open of it for o, or for a new internal order, at the price
// of t.
func (w *work) placementLines(ctx context.Context, external *exportOrder, t *agreement.Version, o *orderCopy, delivered map[string]kernel.Decimal) ([]api.PlacementLineView, error) {
	elsewhere, err := w.elsewhere(ctx, external.Binding.OrderID, o)
	if err != nil {
		return nil, err
	}
	var current *internalorder.Content
	if o != nil {
		current = o.is.CurrentContent()
	}
	source := external.source()
	out := make([]api.PlacementLineView, len(source.Lines))
	for i := range source.Lines {
		l := &source.Lines[i]
		var left kernel.Decimal
		if external.Status == trdapi.OrderActive {
			left, err = l.Open(elsewhere)
		} else {
			left, err = current.Quantity(l.LineID)
		}
		if err != nil {
			return nil, err
		}
		if left.Sign() < 0 {
			left = kernel.Decimal{}
		}
		x := api.PlacementLineView{LineID: l.LineID, SkuID: l.SkuID, SpecRevision: l.SpecRevision, UnitID: l.UnitID, Quantity: l.Quantity,
			HeldElsewhere: elsewhere[l.LineID].String(), Open: left.String()}
		if q, ok := delivered[l.LineID]; ok {
			x.Delivered = q.String()
		}
		if t != nil {
			if err = priceLine(&x, t.Terms, l, left); err != nil {
				return nil, err
			}
		}
		out[i] = x
	}
	return out, nil
}

// priceLine prices x, line l of the export order, by t, or states why t gives it no price.
func priceLine(x *api.PlacementLineView, t agreement.Terms, l *internalorder.SourceLine, open kernel.Decimal) error {
	if !t.Covers(l.SkuID) {
		x.Refusal = refusalView(notCovered("/args/lines", l.SkuID))
		return nil
	}
	price, how, err := t.PriceOf(agreement.Goods{SkuID: l.SkuID, UnitID: l.UnitID, External: l.Price})
	if err != nil {
		x.Refusal = refusalView(err)
		return passed(err)
	}
	cur, err := t.Currency.Kernel()
	if err != nil {
		return err
	}
	amount, err := kernel.RoundMoney(cur, open.Mul(price))
	if err != nil {
		return err
	}
	found := derivationView(how)
	x.UnitPrice, x.AmountMinor, x.Derivation = price.StringFixed(how.Digits), amount.MinorString(), &found
	return nil
}

// refusalView is what a command would refuse with err, nil when err is no refusal.
func refusalView(err error) *api.Refusal {
	r, ok := kernel.AsRejection(err)
	if !ok {
		return nil
	}
	return &api.Refusal{Code: r.Code, Path: r.Fields[0].Path, Reason: r.Fields[0].Reason}
}
