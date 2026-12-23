package application

import (
	"context"
	"slices"
	"strconv"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ordersOn returns this company's copies of the internal orders it placed on its external order id, with one this work
// places.
func (w *work) ordersOn(ctx context.Context, id string) ([]*orderCopy, error) {
	ids, err := postgres.OrdersOn(ctx, w.exec, w.scope, id)
	if err != nil {
		return nil, err
	}
	for _, o := range w.orders {
		if o.row.Side == registration.Buys && o.row.ExternalOrderID == id && !slices.Contains(ids, o.row.ID) {
			ids = append(ids, o.row.ID)
		}
	}
	slices.Sort(ids)
	out := make([]*orderCopy, len(ids))
	for i, one := range ids {
		if out[i], err = w.order(ctx, one); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// elsewhere returns what the internal orders on external order id other than except hold of each of its lines.
func (w *work) elsewhere(ctx context.Context, id string, except *orderCopy) (map[string]kernel.Decimal, error) {
	all, err := w.ordersOn(ctx, id)
	if err != nil {
		return nil, err
	}
	sum := map[string]kernel.Decimal{}
	for _, o := range all {
		if o == except {
			continue
		}
		held, err := o.is.Held()
		if err != nil {
			return nil, err
		}
		for line, q := range held {
			sum[line] = sum[line].Add(q)
		}
	}
	return sum, nil
}

// judge compares this company's documents of o, as it read them last, with the version in force, and tells the other
// company when that says anything new (ICO-INV-006). A cancelled order gives its documents back.
func (w *work) judge(ctx context.Context, o *orderCopy) error {
	if o.own == nil {
		return nil
	}
	if o.row.State == internalorder.Cancelled {
		o.own.changed = o.own.changed || o.changed
		return nil
	}
	terms, err := w.terms(ctx, o)
	if err != nil {
		return err
	}
	var elsewhere map[string]kernel.Decimal
	last := o.is.Sold
	if o.row.Side == registration.Buys {
		last = o.is.Bought
		if elsewhere, err = w.elsewhere(ctx, o.row.ExternalOrderID, o); err != nil {
			return err
		}
	}
	current := o.is.Current()
	differences, err := internalorder.Judge(current.Content, terms.Terms, o.own.row.PartyID, &o.own.facts, elsewhere)
	if err != nil {
		return err
	}
	b := internalorder.Binding{Version: current.Number, Documents: o.own.facts.Refs(), State: internalorder.StateOf(differences), Differences: differences}
	if last != nil && last.Same(&b) {
		return nil
	}
	return w.say(ctx, o.row.Counterpart, internalorder.KindBound, o.row.ID, b, nil)
}

// mismatch refuses documents, named at path, that are not what the internal order says: a field for each difference,
// with the line and both figures.
func mismatch(path string, currency seal.Currency, differences []internalorder.Difference) error {
	if len(differences) == 0 {
		return nil
	}
	r := api.Reject(api.CodeInternalOrderMismatch, path, differences[0].Text(currency))
	for _, d := range differences[1:] {
		r.Fields = append(r.Fields, kernel.FieldError{Path: path, Reason: d.Text(currency)})
	}
	return r
}

// bind binds documents f, named at path, to o when they are what its version in force says. Those of moved have shipped or
// received goods of it and stay bound.
func (w *work) bind(ctx context.Context, o *orderCopy, f internalorder.Facts, path string, moved []string) (object, error) {
	terms, err := w.terms(ctx, o)
	if err != nil {
		return nil, err
	}
	for _, id := range moved {
		if !slices.ContainsFunc(f.Documents, func(d internalorder.DocumentFact) bool { return d.ID == id }) {
			return nil, refuse(path, "Goods of the internal order were shipped or received on "+id+": it stays bound")
		}
	}
	for _, d := range f.Documents {
		other, err := postgres.BoundTo(ctx, w.exec, w.scope, d.Kind, d.ID)
		if err != nil {
			return nil, err
		}
		if other != "" && other != o.row.ID {
			return nil, api.Reject(api.CodeBusinessKeyConflict, path, d.ID+" is bound to internal order "+other)
		}
	}
	var elsewhere map[string]kernel.Decimal
	if f.Source != nil {
		if elsewhere, err = w.elsewhere(ctx, o.row.ExternalOrderID, o); err != nil {
			return nil, err
		}
	}
	party := w.roots[o.row.Counterpart].PartyID
	current := o.is.CurrentContent()
	differences, err := internalorder.Judge(current, terms.Terms, party, &f, elsewhere)
	if err == nil {
		err = mismatch(path, current.Currency, differences)
	}
	if err != nil {
		return nil, err
	}
	own := &ownDocuments{row: postgres.Binding{InternalOrderID: o.row.ID, PartyID: party}, facts: f, changed: true}
	if o.own != nil {
		own.row.RowVersion = o.own.row.RowVersion
	}
	o.own = own
	return o, w.judge(ctx, o)
}

// openAccepted is openOrder for a command that needs a version with lines in force.
func (w *work) openAccepted(ctx context.Context, id string, expected int64, side string) (*orderCopy, error) {
	o, err := w.openOrder(ctx, id, expected, side)
	if err == nil && o.is.State() != internalorder.Accepted {
		return nil, refuse("/args/internal_order_id", "The internal order is "+o.is.State()+", not accepted")
	}
	return o, err
}

// BindOrder runs internal_order.bind_order (ICO-INV-006).
func (s Service) BindOrder(ctx context.Context, cmd api.BindOrder) (api.Receipt, error) {
	var order *exportOrder
	var before view
	var shipped goods
	var refusal error
	return s.run(ctx, cmd, cmd.InternalOrderID, "", cmd.Validate(), &act{of: "internal_order_id",
		prepare: func(ctx context.Context) error {
			if order, refusal = s.exportOrder(ctx, cmd.OrderID, "/args/order_id"); refusal == nil {
				if before, refusal = s.view(ctx, cmd.InternalOrderID); refusal == nil {
					shipped, refusal = s.moved(ctx, before.order)
				}
			}
			return passed(refusal)
		},
		lock: func(ctx context.Context, w *work) error { return w.lockOrder(ctx, cmd.InternalOrderID) },
		do: func(ctx context.Context, w *work) (object, error) {
			o, err := w.openAccepted(ctx, cmd.InternalOrderID, cmd.ExpectedVersion, registration.Sells)
			if err == nil {
				err = refusal
			}
			if err == nil {
				err = before.unchanged(o)
			}
			if err == nil {
				err = w.guardOrder(ctx, order, "/args/order_id")
			}
			if err != nil {
				return nil, err
			}
			lineOf := map[string]string{}
			for i, l := range cmd.Lines {
				path := "/args/lines/" + strconv.Itoa(i)
				if o.is.CurrentContent().Line(l.LineID) == nil {
					return nil, kernel.Reject(kernel.CodeReferenceInvalid, path+"/line_id", "The internal order has no line "+l.LineID)
				}
				if !slices.ContainsFunc(order.Lines, func(x trdapi.OrderLine) bool { return x.LineID == l.OrderLineID }) {
					return nil, kernel.Reject(kernel.CodeReferenceInvalid, path+"/order_line_id", "The export order has no line "+l.OrderLineID)
				}
				lineOf[l.OrderLineID] = l.LineID
			}
			f, err := order.sold(lineOf)
			if err != nil {
				return nil, err
			}
			return w.bind(ctx, o, f, "/args/order_id", shipped.documents)
		},
	})
}

// BindCommitments runs internal_order.bind_commitments (ICO-INV-006).
func (s Service) BindCommitments(ctx context.Context, cmd api.BindCommitments) (api.Receipt, error) {
	var commitments []purapi.CommitmentRef
	var external *exportOrder
	var before view
	var received goods
	var refusal error
	return s.run(ctx, cmd, cmd.InternalOrderID, "", cmd.Validate(), &act{of: "internal_order_id",
		prepare: func(ctx context.Context) error {
			if before, refusal = s.view(ctx, cmd.InternalOrderID); refusal != nil || before.order == nil {
				return passed(refusal)
			}
			if external, refusal = s.exportOrder(ctx, before.order.row.ExternalOrderID, "/args/internal_order_id"); refusal == nil {
				if commitments, refusal = s.commitments(ctx, cmd.CommitmentIDs); refusal == nil {
					received, refusal = s.moved(ctx, before.order)
				}
			}
			return passed(refusal)
		},
		lock: func(ctx context.Context, w *work) error { return w.lockOrder(ctx, cmd.InternalOrderID) },
		do: func(ctx context.Context, w *work) (object, error) {
			o, err := w.openAccepted(ctx, cmd.InternalOrderID, cmd.ExpectedVersion, registration.Buys)
			if err == nil {
				err = refusal
			}
			if err == nil {
				err = before.unchanged(o)
			}
			if err == nil {
				err = w.guardCommitments(ctx, commitments, "/args/commitment_ids")
			}
			if err == nil && external.Status == trdapi.OrderActive {
				err = w.guardOrder(ctx, external, "/args/internal_order_id")
			}
			if err != nil {
				return nil, err
			}
			f, err := bought(commitments, external)
			if err != nil {
				return nil, err
			}
			return w.bind(ctx, o, f, "/args/commitment_ids", received.documents)
		},
	})
}

// Judgement is what the documents of one internal order are now, for binding.judge.
type Judgement struct {
	InternalOrderID string
	facts           internalorder.Facts
}

// DocumentChanged reads, for an event about document id of kind (internalorder.DocumentOrder or DocumentCommitment),
// the documents of every internal order it is bound to, or whose external order it is, as they are now.
func (s Service) DocumentChanged(ctx context.Context, kind, id string) ([]Judgement, error) {
	var bound []*orderCopy
	err := s.Ledger.Lookup(ctx, api.CommandJudgeBinding, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		w, err := s.begin(ctx, exec)
		if err != nil {
			return err
		}
		var ids []string
		if kind == internalorder.DocumentOrder {
			if ids, err = postgres.OrdersOn(ctx, exec, w.scope, id); err != nil {
				return err
			}
		}
		if one, err := postgres.BoundTo(ctx, exec, w.scope, kind, id); err != nil {
			return err
		} else if one != "" {
			ids = append(ids, one)
		}
		for _, i := range ids {
			o, err := w.order(ctx, i)
			if err != nil {
				return err
			}
			if o.own != nil && o.row.State != internalorder.Cancelled {
				bound = append(bound, o)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]Judgement, len(bound))
	for i, o := range bound {
		f, err := s.reread(ctx, o)
		if err != nil {
			return nil, err
		}
		out[i] = Judgement{InternalOrderID: o.row.ID, facts: f}
	}
	return out, nil
}

// reread reads this company's documents of o again.
func (s Service) reread(ctx context.Context, o *orderCopy) (internalorder.Facts, error) {
	if o.row.Side == registration.Sells {
		order, err := s.exportOrder(ctx, o.documents()[0], "/")
		if err != nil {
			return internalorder.Facts{}, err
		}
		lineOf := map[string]string{}
		for _, l := range o.own.facts.Lines {
			lineOf[l.DocLineID] = l.LineID
		}
		return order.sold(lineOf)
	}
	external, err := s.exportOrder(ctx, o.row.ExternalOrderID, "/")
	if err != nil {
		return internalorder.Facts{}, err
	}
	commitments, err := s.commitments(ctx, o.documents())
	if err != nil {
		return internalorder.Facts{}, err
	}
	return bought(commitments, external)
}

// Judge runs binding.judge for event eventID: the binding of j's internal order is judged on what j read, unless a later
// reading was judged already. It is called in the consumer's transaction, which it joins.
func (s Service) Judge(ctx context.Context, eventID string, j Judgement) error {
	h := &act{Service: s, of: "internal_order_id",
		lock: func(ctx context.Context, w *work) error { return w.lockOrder(ctx, j.InternalOrderID) },
		do: func(ctx context.Context, w *work) (object, error) {
			o, err := w.order(ctx, j.InternalOrderID)
			if err != nil {
				return nil, err
			}
			if o == nil {
				return nil, notFound("internal_order_id")
			}
			if o.own == nil || o.row.State == internalorder.Cancelled || !slices.Equal(j.facts.Refs(), o.own.facts.Refs()) || j.facts.Older(&o.own.facts) {
				return o, nil
			}
			o.own.facts, o.own.changed = j.facts, true
			return o, w.judge(ctx, o)
		},
	}
	key, err := action.RequestHash([]string{eventID, j.InternalOrderID})
	if err != nil {
		return err
	}
	_, err = s.Ledger.Execute(ctx, action.Command{Name: api.CommandJudgeBinding, IdempotencyKey: key, RequestHash: key, ObjectID: j.InternalOrderID}, h)
	return err
}
