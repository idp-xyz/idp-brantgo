package shipment

import (
	"math/big"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// GuardCredit names, in a confirmation's evidence, STL's answer on the credit that covers what the
// confirmation ships over the ordered quantities (ADR-BR-EXT-007; STL OverShipmentCreditGuard v1).
const GuardCredit = "stl.over_shipment_credit_guard.v1"

// Tolerance is the over shipment an apparel order's contract allows (ADR-BR-EXT-007, design 5.3):
// Over of everything the order orders together, LineOver of each line, as ratios (0.03 is 3 %). The
// zero value allows nothing over. The short ratios are TRD's: they decide when the order completes.
type Tolerance struct {
	Over     kernel.Decimal
	LineOver kernel.Decimal
}

// IsZero reports whether t allows nothing over.
func (t Tolerance) IsZero() bool { return t.Over.IsZero() && t.LineOver.IsZero() }

// String names the tolerance in an evidence entry.
func (t Tolerance) String() string {
	return "line_over=" + t.LineOver.String() + "/over=" + t.Over.String()
}

// OverCap is the most that may ship of a quantity ordered under an over ratio: floor(ordered ×
// (1 + ratio)), and never less than ordered, so a quantity that is not a whole number ships in full
// under a ratio of 0 (TRD's api.OverCap; the application's tests keep the two equal).
func OverCap(ordered, ratio kernel.Decimal) kernel.Decimal {
	limit := kernel.DecimalFromBigInt(ordered.Mul(kernel.DecimalFromInt(1).Add(ratio)).Floor())
	if limit.Cmp(ordered) < 0 {
		return ordered
	}
	return limit
}

// WithinLineTolerance refuses shipping more of order line id than its cap under the per-line over
// ratio, with what the order's confirmed shipments shipped of it: DELIVERY_TOLERANCE_EXCEEDED at
// path (ADR-BR-EXT-007).
func WithinLineTolerance(id string, before, shipping, ordered, lineOver kernel.Decimal, path string) error {
	limit := OverCap(ordered, lineOver)
	if total := before.Add(shipping); total.Cmp(limit) > 0 {
		return Reject(CodeDeliveryToleranceExceeded, path, "Order line "+id+" orders "+ordered.String()+" and may ship "+limit.String()+
			" under its delivery tolerance of "+lineOver.String()+"; "+before.String()+" shipped before and "+shipping.String()+
			" in this shipment exceed it")
	}
	return nil
}

// withinLine judges what a preparation ships of order line ol: an apparel shipment within the
// line's cap, any other within the ordered quantity (FUL-INV-001, unchanged).
func (s *Shipment) withinLine(ol OrderLine, before, shipping kernel.Decimal, path string) error {
	if s.Apparel() {
		return WithinLineTolerance(ol.LineID, before, shipping, ol.Quantity, s.Tolerance.LineOver, path)
	}
	return WithinOrderLine(ol.LineID, before, shipping, ol.Quantity, path)
}

// Quantity is what the shipment's lines ship together.
func (s *Shipment) Quantity() kernel.Decimal {
	var q kernel.Decimal
	for _, l := range s.Lines {
		q = q.Add(l.Quantity)
	}
	return q
}

// CheckOrderTolerance judges the whole-order cap of an apparel shipment that holds its order's
// total: everything the order's confirmed shipments shipped before (of every line) and this
// shipment together stay within floor(total ordered × (1 + over ratio)): DELIVERY_TOLERANCE_EXCEEDED
// at path otherwise (ADR-BR-EXT-007). The quantities are added as numbers: the lines of an apparel
// order are in pieces. A generic shipment, and one prepared before FUL kept the total, has no such
// cap.
func (s *Shipment) CheckOrderTolerance(before map[string]kernel.Decimal, path string) error {
	if !s.Apparel() || s.OrderTotal.Sign() <= 0 {
		return nil
	}
	var shipped kernel.Decimal
	for _, q := range before {
		shipped = shipped.Add(q)
	}
	shipping, limit := s.Quantity(), OverCap(s.OrderTotal, s.Tolerance.Over)
	if total := shipped.Add(shipping); total.Cmp(limit) > 0 {
		return Reject(CodeDeliveryToleranceExceeded, path, "The order orders "+s.OrderTotal.String()+" and may ship "+limit.String()+
			" under its delivery tolerance of "+s.Tolerance.Over.String()+"; "+shipped.String()+" shipped before and "+shipping.String()+
			" in this shipment exceed it")
	}
	return nil
}

// CheckDeliveryTolerance judges, at a confirmation or an evaluation, what an apparel shipment ships
// against the tolerance t TRD's OrderGuard v1 answered in the same transaction, with what the
// order's confirmed shipments shipped before: the tolerance the shipment bound is t
// (REFERENCE_INVALID otherwise: the order's tolerance never changes), every order line within its
// cap and the whole order within its cap (DELIVERY_TOLERANCE_EXCEEDED, ADR-BR-EXT-007).
func (s *Shipment) CheckDeliveryTolerance(before map[string]kernel.Decimal, t Tolerance) error {
	if !s.Tolerance.Over.Equal(t.Over) || !s.Tolerance.LineOver.Equal(t.LineOver) {
		return Reject(kernel.CodeReferenceInvalid, "/args/shipment_id", "The order's delivery tolerance is not the one the shipment bound")
	}
	for _, u := range s.OrderLines() {
		if err := WithinLineTolerance(u.OrderLineID, before[u.OrderLineID], u.Quantity, u.Ordered, t.LineOver,
			StoredLinePath(u.Line, "quantity")); err != nil {
			return err
		}
	}
	return s.CheckOrderTolerance(before, "/args/shipment_id")
}

// LineAmounts are an order line's ordered quantity and its net and tax amounts for that quantity,
// in minor units of the order currency, as a shipment of the order kept them (Price).
type LineAmounts struct {
	Ordered kernel.Decimal
	Net     *big.Int
	Tax     *big.Int
}

// OverShipped returns what the order's lines have shipped beyond their ordered quantities once this
// shipment is confirmed, in minor units of the order currency, and whether this shipment takes any
// line beyond its ordered quantity (ADR-BR-EXT-007: only then is credit asked). Each line's excess
// is its net and its tax × over ÷ ordered, each rounded HALF_UP once (Price.Of). before is what the
// order's confirmed shipments shipped of each line; prices are the order lines' amounts by order
// line ID. A line that is over and has no price is REFERENCE_INVALID: an excess is never valued 0.
func (s *Shipment) OverShipped(before map[string]kernel.Decimal, prices map[string]LineAmounts) (excess *big.Int, taken bool, err error) {
	excess = new(big.Int)
	after := map[string]kernel.Decimal{}
	for id, q := range before {
		after[id] = q
	}
	ordered := map[string]kernel.Decimal{}
	for _, u := range s.OrderLines() {
		after[u.OrderLineID] = after[u.OrderLineID].Add(u.Quantity)
		ordered[u.OrderLineID] = u.Ordered
		if after[u.OrderLineID].Cmp(u.Ordered) > 0 {
			taken = true
		}
	}
	if !taken {
		return excess, false, nil
	}
	for id, shipped := range after {
		p, ok := prices[id]
		q := p.Ordered
		if own, mine := ordered[id]; mine {
			q = own
		}
		if !ok && q.Sign() <= 0 {
			continue // a line this shipment does not ship and no shipment priced: nothing FUL can judge it over
		}
		over := shipped.Sub(q)
		if over.Sign() <= 0 {
			continue
		}
		if !ok || p.Net == nil || p.Tax == nil || q.Sign() <= 0 {
			return nil, true, Reject(kernel.CodeReferenceInvalid, "/args/shipment_id", "Order line "+id+" ships over and has no price FUL can read")
		}
		a := Price{Net: p.Net, Tax: p.Tax}.Of(over, q)
		excess.Add(excess, a.Payable)
	}
	return excess, true, nil
}
