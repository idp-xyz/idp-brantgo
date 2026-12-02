package orderrev

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Status is the state of a sales order (SM-TRD-ORDER; package order holds the aggregate).
type Status string

const (
	Draft             Status = "draft"
	Active            Status = "active"
	Cancelled         Status = "cancelled"
	ClosedUnfulfilled Status = "closed_unfulfilled"
	Closed            Status = "closed"
)

// Commands of SM-TRD-ORDER.
const (
	CommandActivate         = "order.activate"
	CommandCancel           = "order.cancel"
	CommandCloseUnfulfilled = "order.close_unfulfilled"
	CommandApplyAmendment   = "order.amendment.apply"
	CommandCloseRemainder   = "order.close_remainder"
	CommandClose            = "order.close"
)

// Transition returns the state SM-TRD-ORDER moves an order in state from to by command:
//
//	draft  → active              order.activate
//	draft  → cancelled           order.cancel
//	draft  → closed_unfulfilled  order.close_unfulfilled
//	active → active              order.amendment.apply (a new order revision)
//	active → cancelled           order.cancel
//	active → closed              order.close_remainder, order.close
//
// Every other pair is refused: ORDER_NOT_DRAFT for activate and close_unfulfilled, ORDER_NOT_ACTIVE
// for the amendment, close_remainder and close, INVALID_STATE for cancel of an ended order and for a
// command the machine does not know. The guards of each transition are the commands' own (package
// order for draft, end.go and package amendment for active).
func Transition(from Status, command string) (Status, error) {
	at := "/args/order_id"
	switch command {
	case CommandActivate, CommandCloseUnfulfilled:
		if from != Draft {
			return "", fail(CodeOrderNotDraft, at, "The order is "+string(from))
		}
		if command == CommandActivate {
			return Active, nil
		}
		return ClosedUnfulfilled, nil
	case CommandCancel:
		if from != Draft && from != Active {
			return "", kernel.Reject(kernel.CodeInvalidState, at, "The order is "+string(from))
		}
		return Cancelled, nil
	case CommandApplyAmendment, CommandCloseRemainder, CommandClose:
		if from != Active {
			return "", fail(CodeOrderNotActive, at, "The order is "+string(from))
		}
		if command == CommandApplyAmendment {
			return Active, nil
		}
		return Closed, nil
	}
	return "", kernel.Reject(kernel.CodeInvalidState, "/command", "SM-TRD-ORDER has no command "+command)
}

// NotWired is the Source of an answer a caller could not ask for because it was assembled without
// the owner's contract (a TRD built for a unit test). The rules judge such an answer as given and
// the caller's commit evidence names it, so it is never mistaken for a checked one.
const NotWired = "not_wired"

// NotRequired is the Source of an answer a rule does not ask for (order.close reads no downstream
// commitments: its guard names only the shipments).
const NotRequired = "not_required"

// Fulfilment is what FUL confirmed of an order (ShipmentFacts v1, Context Map R70): the shipped
// quantity of each order line in the line's unit, cumulated over the order's revisions, and the
// contract that answered (Source). A line that is absent shipped nothing.
type Fulfilment struct {
	Source  string
	Shipped map[string]kernel.Decimal
}

// Shipped is one answer of ShipmentFacts v1: what the confirmed shipments of an order line shipped,
// in the unit named (QuantityFormat), from how many confirmed shipments.
type Shipped struct {
	LineID    string
	Unit      string
	Quantity  string
	Shipments int64
}

// FulfilmentOf is what source answered of revision r's order: the shipped quantity of each line,
// summed over the answers of that line. An answer for a line r does not have, in another unit than
// the line's (a line keeps its unit), unreadable or negative is REFERENCE_INVALID at
// /fulfilment/shipped/<line>: TRD cannot compare it with the line.
func FulfilmentOf(source string, r *Revision, answers []Shipped) (Fulfilment, error) {
	f := Fulfilment{Source: source, Shipped: map[string]kernel.Decimal{}}
	for _, a := range answers {
		at := "/fulfilment/shipped/" + a.LineID
		l := r.Line(a.LineID)
		if l == nil {
			return Fulfilment{}, kernel.Reject(kernel.CodeReferenceInvalid, at, "Line "+a.LineID+" is not a line of revision "+strconv.FormatInt(r.Number, 10))
		}
		if a.Unit != l.Unit.ID {
			return Fulfilment{}, kernel.Reject(kernel.CodeReferenceInvalid, at, "Line "+a.LineID+" shipped in "+a.Unit+", not in its unit "+l.Unit.ID)
		}
		q, err := kernel.ParseDecimal(a.Quantity, kernel.QuantityFormat)
		if err != nil || q.Sign() < 0 {
			return Fulfilment{}, kernel.Reject(kernel.CodeReferenceInvalid, at, "Line "+a.LineID+" has no readable shipped quantity")
		}
		f.Shipped[a.LineID] = f.Shipped[a.LineID].Add(q)
	}
	return f, nil
}

// check refuses shipments of a line r never had or a negative quantity (REFERENCE_INVALID at
// /fulfilment/shipped/<line>).
func (f Fulfilment) check(r *Revision) error {
	for _, id := range slices.Sorted(maps.Keys(f.Shipped)) {
		if r.Line(id) == nil || f.Shipped[id].Sign() < 0 {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/fulfilment/shipped/"+id, "Shipments are of the order's lines and not negative")
		}
	}
	return nil
}

// Any reports whether any line shipped anything.
func (f Fulfilment) Any() bool {
	for _, q := range f.Shipped {
		if q.Sign() > 0 {
			return true
		}
	}
	return false
}

// The kinds of PUR's objects DownstreamCommitments v1 (Context Map R71) lists against an order, and
// the state of a commitment every line of which was verified delivered in full. Since S5R-D05 PUR
// also lists every approved disposition of delivered goods (KindCommitmentDisposition, with its
// disposition: return_to_supplier, write_off or hold_for_reuse) and states each allocation net of
// the approved dispositions of its line: TRD counts a row with a disposition as settled and never
// subtracts a disposition from an allocation itself (R4 report: PUR nets it once).
const (
	KindPurchaseCommitment    = "purchase_commitment"
	KindPurchaseDraft         = "purchase_draft"
	KindDemandAllocation      = "demand_allocation"
	KindCommitmentDisposition = "commitment_disposition"
	StateFulfilled            = "fulfilled"
)

// Commitment is a downstream object made against the order that its end would leave without a
// cause, as its owner lists it (R71: PUR's prepared drafts, commitments and demand allocations): its
// context, kind, ID, state, the order line and quantity of an allocation (in the line's unit), and
// the approved disposition that settles it ("" when none).
type Commitment struct {
	Context     string
	Kind        string
	ID          string
	State       string
	LineID      string
	Quantity    string
	Disposition string
}

// Downstream is what the downstream contexts list against the order, and the contract that
// answered (Source).
type Downstream struct {
	Source string
	Open   []Commitment
}

// unsettled refuses the commitments that are still open against the order after the shipments f,
// naming each (DOWNSTREAM_COMMITMENT_OPEN; TRD-INV-019 下游采购承诺与占用已解除或已有获批处置). Not open are: one with an
// approved disposition; a purchase commitment that is fulfilled (the supplier delivered every line
// in full and owes nothing more; what it delivered is the allocation's); a demand allocation that
// does not exceed what the order line shipped (the goods it holds left with the order). Everything
// else the owner lists is open: a draft not voided, a commitment requested, approved, issued or
// confirmed, goods allocated to the order and not shipped by it.
func (d Downstream) unsettled(f Fulfilment) error {
	var open []string
	for _, c := range d.Open {
		if ok, why := c.open(f); ok {
			open = append(open, c.Context+" "+c.Kind+" "+c.ID+" "+why)
		}
	}
	if len(open) == 0 {
		return nil
	}
	return fail(CodeDownstreamCommitmentOpen, "/args/order_id", strings.Join(open, "; ")+" without an approved disposition")
}

// open reports whether c is still open after the shipments f, and how it stands.
func (c Commitment) open(f Fulfilment) (bool, string) {
	switch {
	case strings.TrimSpace(c.Disposition) != "":
		return false, ""
	case c.Kind == KindPurchaseCommitment && c.State == StateFulfilled:
		return false, ""
	case c.Kind == KindDemandAllocation:
		q, err := kernel.ParseDecimal(c.Quantity, wide)
		if err != nil {
			return true, "allocates an unreadable quantity of line " + c.LineID
		}
		shipped := f.Shipped[c.LineID]
		if q.Cmp(shipped) <= 0 {
			return false, ""
		}
		return true, "allocates " + q.String() + " of line " + c.LineID + ", which shipped " + shipped.String()
	}
	return true, "is " + c.State
}

// Tolerance is the approved under- and over-delivery of one order line, as ratios of its ordered
// quantity (0–1; UL-INV-21: none unless approved). A line without one ships exactly its quantity.
type Tolerance struct {
	Under kernel.Decimal
	Over  kernel.Decimal
}

// Ending is how an active order ended: the command, the state it reached, each line's ordered,
// shipped and unshipped quantity in its unit (the remainder a short closing gives up), who ended it
// and why, and where the shipments and commitments it judged came from. The conversion slot and
// every revision stay (TRD-INV-019: 三者均保留转换名额与历史).
type Ending struct {
	Command    string
	Status     Status
	Lines      []LineEnd
	Act        quote.Act
	Fulfilment string
	Downstream string
}

// LineEnd is one line at the end of an order.
type LineEnd struct {
	LineID    string
	Unit      string
	Ordered   string
	Shipped   string
	Remainder string
}

// Cancel decides order.cancel of an active order at its current revision r (SM-TRD-ORDER active →
// cancelled; TRD-INV-019, TD-AT02), by act (a human with a reason): nothing shipped
// (ORDER_HAS_SHIPMENTS: close the remainder instead) and every downstream commitment released or
// settled by an approved disposition (DOWNSTREAM_COMMITMENT_OPEN).
func Cancel(from Status, r *Revision, f Fulfilment, d Downstream, act quote.Act) (*Ending, error) {
	if from != Active {
		return nil, fail(CodeOrderNotActive, "/args/order_id", "The order is "+string(from)+"; a draft is cancelled as a draft")
	}
	if err := ended(r, f, act, true); err != nil {
		return nil, err
	}
	if f.Any() {
		return nil, fail(CodeOrderHasShipments, "/args/order_id", "The order has confirmed shipments; close the remainder instead")
	}
	if err := d.unsettled(f); err != nil {
		return nil, err
	}
	return ending(CommandCancel, Cancelled, r, f, d, act), nil
}

// CloseRemainder decides order.close_remainder of an active order at its current revision r
// (SM-TRD-ORDER active → closed; TRD-INV-019, TD-AT02, ES-09 step 6), by act (a human with the
// reason the rest is not shipped): something shipped (INVALID_STATE otherwise: cancel the order),
// something is left (INVALID_STATE otherwise: close it), and every downstream commitment of the
// remainder released or settled (DOWNSTREAM_COMMITMENT_OPEN). The remainder of each line is given up.
func CloseRemainder(from Status, r *Revision, f Fulfilment, d Downstream, act quote.Act) (*Ending, error) {
	if from != Active {
		return nil, fail(CodeOrderNotActive, "/args/order_id", "The order is "+string(from))
	}
	if err := ended(r, f, act, true); err != nil {
		return nil, err
	}
	if !f.Any() {
		return nil, kernel.Reject(kernel.CodeInvalidState, "/args/order_id", "Nothing is shipped; cancel the order instead")
	}
	e := ending(CommandCloseRemainder, Closed, r, f, d, act)
	if !slices.ContainsFunc(e.Lines, func(l LineEnd) bool { return l.Remainder != "0" }) {
		return nil, kernel.Reject(kernel.CodeInvalidState, "/args/order_id", "Everything is shipped; close the order instead")
	}
	if err := d.unsettled(f); err != nil {
		return nil, err
	}
	return e, nil
}

// Close decides order.close of an active order at its current revision r (SM-TRD-ORDER active →
// closed; TRD-INV-019): every line shipped its quantity, within the line's approved tolerance
// (ORDER_NOT_FULFILLED below it, INVALID_STATE above it: amend the order to what was shipped). One
// line's excess never makes up another's shortfall; without tolerances (S5 D-19: none) a line ships
// exactly its quantity. act needs no reason. The guard names no downstream commitment: the ending
// records the downstream answer as NotRequired.
func Close(from Status, r *Revision, f Fulfilment, tolerances map[string]Tolerance, act quote.Act) (*Ending, error) {
	if from != Active {
		return nil, fail(CodeOrderNotActive, "/args/order_id", "The order is "+string(from))
	}
	if err := ended(r, f, act, false); err != nil {
		return nil, err
	}
	one := kernel.DecimalFromInt(1)
	for _, l := range r.Lines {
		ordered, err := kernel.ParseDecimal(l.Quantity, wide)
		if err != nil {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/revision/lines", "Line "+l.LineID+" has no readable quantity")
		}
		t := tolerances[l.LineID]
		if t.Under.Sign() < 0 || t.Under.Cmp(one) > 0 || t.Over.Sign() < 0 || t.Over.Cmp(one) > 0 {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/tolerances/"+l.LineID, "A tolerance is a ratio from 0 to 1")
		}
		shipped := f.Shipped[l.LineID]
		switch {
		case shipped.Cmp(ordered.Mul(one.Sub(t.Under))) < 0:
			return nil, fail(CodeOrderNotFulfilled, "/args/order_id", "Line "+l.LineID+" shipped "+shipped.String()+" of "+l.Quantity+" "+l.Unit.ID)
		case shipped.Cmp(ordered.Mul(one.Add(t.Over))) > 0:
			return nil, kernel.Reject(kernel.CodeInvalidState, "/args/order_id", "Line "+l.LineID+" shipped "+shipped.String()+
				" beyond its "+l.Quantity+" "+l.Unit.ID+" and approved tolerance; amend the order first")
		}
	}
	return ending(CommandClose, Closed, r, f, Downstream{Source: NotRequired}, act), nil
}

// ended checks what every end needs: shipments of the order's lines, and a human act at an instant
// with a reason when one is needed (SCHEMA_INVALID at /args/reason).
func ended(r *Revision, f Fulfilment, act quote.Act, reason bool) error {
	if err := f.check(r); err != nil {
		return err
	}
	if reason && strings.TrimSpace(act.Reason) == "" {
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/reason", "An order is ended for a reason")
	}
	if act.By.Kind != kernel.ActorHuman || act.At.IsZero() {
		return kernel.Reject(kernel.CodePermissionDenied, "/", "A human ends an order")
	}
	return nil
}

func ending(command string, to Status, r *Revision, f Fulfilment, d Downstream, act quote.Act) *Ending {
	act.At, act.Evidence = kernel.Instant(act.At), slices.Clone(act.Evidence)
	e := &Ending{Command: command, Status: to, Act: act, Fulfilment: source(f.Source), Downstream: source(d.Source)}
	for _, l := range r.Lines {
		ordered, _ := kernel.ParseDecimal(l.Quantity, wide)
		shipped := f.Shipped[l.LineID]
		rest := ordered.Sub(shipped)
		if rest.Sign() < 0 {
			rest = kernel.Decimal{}
		}
		e.Lines = append(e.Lines, LineEnd{LineID: l.LineID, Unit: l.Unit.ID, Ordered: l.Quantity, Shipped: shipped.String(), Remainder: rest.String()})
	}
	return e
}

func source(s string) string {
	if strings.TrimSpace(s) == "" {
		return NotWired
	}
	return s
}

// CloseWithin decides order.close of an active order whose contract states a delivery tolerance
// (ADR-BR-EXT-007, design 5.3; TRD-INV-019), at its current revision r: every line shipped at least
// quote.ShortFloor of its quantity under the per-line short ratio and no more than quote.OverCap
// under the per-line over ratio, and the lines together at least the short floor and no more than
// the over cap of their ordered total under the whole-order ratios. The quantities of the lines are
// added as numbers, as FUL adds them for its cap: the lines of an apparel order are in pieces.
// Below a floor the order is not fulfilled (ORDER_NOT_FULFILLED: the short close is
// order.close_remainder); above a cap FUL would have refused the shipment, and the order is amended
// first (INVALID_STATE). The order then completes as delivered within tolerance: its lines keep
// what they ordered and shipped, and STL settles what shipped. act needs no reason.
//
// A close that leaves a line with an unshipped remainder gives that remainder up, as
// order.close_remainder does, so TRD-INV-019 holds for it too: every downstream commitment d lists
// against the order is released or settled by an approved disposition (DOWNSTREAM_COMMITMENT_OPEN),
// and the ending names the contract that answered. The caller then tells the downstream contexts
// as it does for a remainder (Remainder). A close with nothing unshipped reads no commitment: its
// downstream answer is NotRequired, as for Close.
func CloseWithin(from Status, r *Revision, f Fulfilment, t quote.Ratios, d Downstream, act quote.Act) (*Ending, error) {
	if from != Active {
		return nil, fail(CodeOrderNotActive, "/args/order_id", "The order is "+string(from))
	}
	if err := ended(r, f, act, false); err != nil {
		return nil, err
	}
	var ordered, shipped kernel.Decimal
	for _, l := range r.Lines {
		q, err := kernel.ParseDecimal(l.Quantity, wide)
		if err != nil {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/revision/lines", "Line "+l.LineID+" has no readable quantity")
		}
		got := f.Shipped[l.LineID]
		switch least, most := quote.ShortFloor(q, t.LineShort), quote.OverCap(q, t.LineOver); {
		case got.Cmp(least) < 0:
			return nil, fail(CodeOrderNotFulfilled, "/args/order_id", "Line "+l.LineID+" shipped "+got.String()+" of "+l.Quantity+" "+
				l.Unit.ID+"; its delivery tolerance needs at least "+least.String())
		case got.Cmp(most) > 0:
			return nil, kernel.Reject(kernel.CodeInvalidState, "/args/order_id", "Line "+l.LineID+" shipped "+got.String()+
				" beyond its "+l.Quantity+" "+l.Unit.ID+" and delivery tolerance; amend the order first")
		}
		ordered, shipped = ordered.Add(q), shipped.Add(got)
	}
	switch least, most := quote.ShortFloor(ordered, t.Short), quote.OverCap(ordered, t.Over); {
	case shipped.Cmp(least) < 0:
		return nil, fail(CodeOrderNotFulfilled, "/args/order_id", "The order shipped "+shipped.String()+" of "+ordered.String()+
			"; its delivery tolerance needs at least "+least.String())
	case shipped.Cmp(most) > 0:
		return nil, kernel.Reject(kernel.CodeInvalidState, "/args/order_id", "The order shipped "+shipped.String()+" beyond its "+
			ordered.String()+" and delivery tolerance; amend the order first")
	}
	e := ending(CommandClose, Closed, r, f, Downstream{Source: NotRequired}, act)
	if !e.Remainder() {
		return e, nil
	}
	if err := d.unsettled(f); err != nil {
		return nil, err
	}
	e.Downstream = source(d.Source)
	return e, nil
}

// Remainder reports whether the ending gives up an unshipped remainder of any line: what
// order.close_remainder does, and order.close within a delivery tolerance when a line shipped short.
// The downstream contexts are then told of a remainder closed (TRD-INV-019).
func (e *Ending) Remainder() bool {
	return slices.ContainsFunc(e.Lines, func(l LineEnd) bool { return l.Remainder != "0" })
}
