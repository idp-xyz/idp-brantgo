package application

import (
	"context"
	"fmt"
	"strconv"

	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// PlaceOrder runs internal_order.place. Before the transaction it reads the external order (TRD) and what was delivered
// for the internal order (PUR); in it, what every internal order holds of the external order is locked, so of two
// placements that take the same open quantity the second finds it taken (ICO-INV-005).
func (s Service) PlaceOrder(ctx context.Context, cmd api.PlaceOrder) (api.Receipt, error) {
	var external *exportOrder
	var before view
	var delivered goods
	var refusal error
	h := &act{
		prepare: func(ctx context.Context) error {
			if external, refusal = s.exportOrder(ctx, cmd.OrderID, "/args/order_id"); refusal == nil && cmd.InternalOrderID != "" {
				if before, refusal = s.view(ctx, cmd.InternalOrderID); refusal == nil {
					delivered, refusal = s.moved(ctx, before.order)
				}
			}
			return passed(refusal)
		},
		lock: func(ctx context.Context, w *work) error {
			if cmd.InternalOrderID != "" {
				return w.lockOrder(ctx, cmd.InternalOrderID)
			}
			a, err := postgres.LoadAgreement(ctx, w.exec, w.scope, cmd.AgreementID)
			if err != nil || a == nil {
				return err
			}
			return w.lock(ctx, cmd.OrderID, a.Counterpart)
		},
	}
	h.do = func(ctx context.Context, w *work) (object, error) {
		var o *orderCopy
		var v *agreement.Version
		var err error
		c := internalorder.Content{InternalOrderID: action.NewID("ior", w.now), Version: 1}
		if cmd.InternalOrderID == "" {
			if v, err = w.inForce(ctx, cmd.AgreementID); err != nil {
				return nil, err
			}
		} else {
			if o, err = w.openOrder(ctx, cmd.InternalOrderID, cmd.ExpectedVersion, registration.Buys); err != nil {
				return nil, err
			}
			if first := o.is.First(); cmd.AgreementID != first.AgreementID || cmd.OrderID != first.External.OrderID {
				return nil, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/order_id", "A version keeps the internal order's agreement and external order")
			}
			if err = o.is.MayPlace(); err != nil {
				return nil, err
			}
			if v, err = w.terms(ctx, o); err != nil {
				return nil, err
			}
			c.InternalOrderID, c.Version = o.row.ID, o.is.Latest().Number+1
		}
		if refusal != nil {
			return nil, refusal
		}
		if o == nil || external.Status == trdapi.OrderActive {
			if err = w.guardOrder(ctx, external, "/args/order_id"); err != nil {
				return nil, err
			}
		}
		c.AgreementID, c.AgreementVersion, c.TermsSHA256, c.Seller, c.Buyer, c.Currency = v.AgreementID, v.Version, v.SHA256, v.Seller, v.Buyer, v.Currency
		b := external.Binding
		c.External = internalorder.ExternalOrder{OrderID: b.OrderID, Revision: b.OrderRevision, Hash: b.OrderHash}
		if err = w.take(ctx, &c, cmd.Lines, external, v.Terms, o); err != nil {
			return nil, err
		}
		if o != nil {
			if err = before.unchanged(o); err != nil {
				return nil, err
			}
			if err = internalorder.CheckMoved(&c, o.is.CurrentContent(), delivered.lines); err != nil {
				return nil, err
			}
		}
		if err = w.say(ctx, v.Seller, internalorder.KindPlaced, c.InternalOrderID, c, nil); err != nil {
			return nil, err
		}
		return w.orders[c.InternalOrderID], nil
	}
	if cmd.InternalOrderID != "" {
		h.of = "internal_order_id"
	}
	return s.run(ctx, cmd, cmd.InternalOrderID, "", cmd.Validate(), h)
}

// inForce returns the version of agreement id in force now, under which this company buys.
func (w *work) inForce(ctx context.Context, id string) (*agreement.Version, error) {
	const path = "/args/agreement_id"
	a, err := w.agreement(ctx, id)
	switch {
	case err != nil:
		return nil, err
	case a == nil:
		return nil, notFound("agreement_id")
	case a.row.Side != registration.Buys:
		return nil, refuse(path, "The buying company places internal orders, and this company sells under the agreement")
	}
	if err = deals(w.roots[a.row.Counterpart], a.row.Side, path); err != nil {
		return nil, err
	}
	v := a.is.At(w.now)
	if v == nil {
		return nil, api.Reject(api.CodeAgreementNotInForce, path, "No version signed by both companies is in force now")
	}
	return v, nil
}

func notCovered(path, sku string) error {
	return api.Reject(api.CodeAgreementNotInForce, path, "The agreement does not cover SKU "+sku)
}

// take fills c with lines of external at the price of t. Of each line at most what no other internal order holds is
// taken; once the external order has ended, at most what o, the internal order before, orders.
func (w *work) take(ctx context.Context, c *internalorder.Content, lines []api.PlacedLine, external *exportOrder, t agreement.Terms, o *orderCopy) error {
	elsewhere, err := w.elsewhere(ctx, external.Binding.OrderID, o)
	if err != nil {
		return err
	}
	source := external.source()
	for i, l := range lines {
		path := "/args/lines/" + strconv.Itoa(i)
		e := source.Line(l.OrderLineID)
		if e == nil {
			return kernel.Reject(kernel.CodeReferenceInvalid, path+"/order_line_id", "The export order has no line "+l.OrderLineID)
		}
		if !t.Covers(e.SkuID) {
			return notCovered(path+"/order_line_id", e.SkuID)
		}
		q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
		if err != nil {
			return err
		}
		if external.Status != trdapi.OrderActive {
			before, err := o.is.CurrentContent().Quantity(l.OrderLineID)
			if err != nil {
				return err
			}
			if q.Cmp(before) > 0 {
				return refuse(path+"/quantity", fmt.Sprintf("The export order is %s: the internal order takes at most the %s it has of line %s",
					external.Status, before, l.OrderLineID))
			}
		} else if open, err := e.Open(elsewhere); err != nil {
			return err
		} else if q.Cmp(open) > 0 {
			return api.Reject(api.CodeInternalQuantity, path+"/quantity", fmt.Sprintf("Line %s sells %s, other internal orders hold %s: %s is open, not %s",
				l.OrderLineID, e.Quantity, elsewhere[l.OrderLineID], open, q))
		}
		c.Lines = append(c.Lines, internalorder.Line{LineID: e.LineID, SkuID: e.SkuID, SpecRevision: e.SpecRevision, UnitID: e.UnitID, Quantity: q.String()})
	}
	return c.Price(t, func(id string) agreement.External { return source.Line(id).Price })
}

// onOrder runs a command about internal order id by the company that does side in it, either for "", with what its
// bound documents have shipped or received; it says what do returns.
func (s Service) onOrder(ctx context.Context, cmd api.Command, id string, expected int64, side, reason string, validation error,
	do func(ctx context.Context, w *work, o *orderCopy, moved map[string]kernel.Decimal) (kind string, body any, err error)) (api.Receipt, error) {
	var before view
	var moved goods
	var refusal error
	return s.run(ctx, cmd, id, reason, validation, &act{of: "internal_order_id",
		prepare: func(ctx context.Context) error {
			if before, refusal = s.view(ctx, id); refusal == nil {
				moved, refusal = s.moved(ctx, before.order)
			}
			return passed(refusal)
		},
		lock: func(ctx context.Context, w *work) error { return w.lockOrder(ctx, id) },
		do: func(ctx context.Context, w *work) (object, error) {
			o, err := w.openOrder(ctx, id, expected, side)
			if err == nil {
				err = refusal
			}
			if err == nil {
				err = before.unchanged(o)
			}
			if err != nil {
				return nil, err
			}
			kind, body, err := do(ctx, w, o, moved.lines)
			if err != nil {
				return nil, err
			}
			return o, w.say(ctx, o.row.Counterpart, kind, id, body, nil)
		},
	})
}

// AcceptOrder runs internal_order.accept. The seller's server finds every price again from the agreement both signed. A
// first version is accepted when the agreement was in force as it was placed.
func (s Service) AcceptOrder(ctx context.Context, cmd api.AcceptOrder) (api.Receipt, error) {
	return s.onOrder(ctx, cmd, cmd.InternalOrderID, cmd.ExpectedVersion, registration.Sells, "", cmd.Validate(),
		func(ctx context.Context, w *work, o *orderCopy, shipped map[string]kernel.Decimal) (string, any, error) {
			v, err := o.is.MayAnswer(cmd.Version, w.by)
			if err != nil {
				return "", nil, err
			}
			if v.Content != nil {
				terms, err := w.terms(ctx, o)
				if err != nil {
					return "", nil, err
				}
				if err = v.Content.Check(terms.Terms); err != nil {
					return "", nil, err
				}
				if at := w.agreements[v.Content.AgreementID].is.At(v.Placed.At); o.is.Current() == nil && (at == nil || at.Version != terms.Version) {
					return "", nil, api.Reject(api.CodeAgreementNotInForce, "/args/internal_order_id",
						"The version of the agreement it names was not in force when it was placed")
				}
			}
			return internalorder.KindAnswered, internalorder.Answer{Version: v.Number, ContentSHA256: v.SHA256, Accepted: true},
				internalorder.CheckMoved(v.Content, o.is.CurrentContent(), shipped)
		})
}

// DeclineOrder runs internal_order.decline.
func (s Service) DeclineOrder(ctx context.Context, cmd api.DeclineOrder) (api.Receipt, error) {
	return s.onOrder(ctx, cmd, cmd.InternalOrderID, cmd.ExpectedVersion, registration.Sells, cmd.Reason, cmd.Validate(),
		func(_ context.Context, w *work, o *orderCopy, _ map[string]kernel.Decimal) (string, any, error) {
			v, err := o.is.MayAnswer(cmd.Version, w.by)
			if err != nil {
				return "", nil, err
			}
			return internalorder.KindAnswered, internalorder.Answer{Version: v.Number, ContentSHA256: v.SHA256, Reason: cmd.Reason}, nil
		})
}

// CancelOrder runs internal_order.cancel: the buyer's version that cancels, or the seller's request for one.
func (s Service) CancelOrder(ctx context.Context, cmd api.CancelOrder) (api.Receipt, error) {
	return s.onOrder(ctx, cmd, cmd.InternalOrderID, cmd.ExpectedVersion, "", cmd.Reason, cmd.Validate(),
		func(_ context.Context, w *work, o *orderCopy, moved map[string]kernel.Decimal) (string, any, error) {
			if err := o.is.MayCancel(w.self(), w.by); err != nil {
				return "", nil, err
			}
			latest := o.is.Latest().Number
			if o.row.Side == registration.Sells {
				return internalorder.KindCancelRequested, internalorder.CancelRequest{Version: latest, Reason: cmd.Reason},
					internalorder.CheckMoved(nil, o.is.CurrentContent(), moved)
			}
			return internalorder.KindCancelPlaced, internalorder.CancelVersion{Version: latest + 1, Reason: cmd.Reason},
				internalorder.CheckMoved(nil, o.is.CurrentContent(), moved)
		})
}
