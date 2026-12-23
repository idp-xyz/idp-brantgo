package application

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// A company's own documents of an internal order, as their owners read them before ICO's transaction: its export order
// (TRD, R98; of one closed short what FUL shipped, R100) and its purchase commitments (PUR, R99).

// exportOrder is an export order of this company. shipped is what confirmed shipments have of each line.
type exportOrder struct {
	trdapi.OrderSnapshotFact
	shipped map[string]kernel.Decimal
}

// short reports whether the order was closed short: it is then of what was shipped, its amounts still of what was
// ordered.
func (o *exportOrder) short() bool { return o.Ended == trdapi.CommandCloseOrderRemainder }

func (o *exportOrder) stands() bool {
	return o.Status == trdapi.OrderActive || o.Status == trdapi.OrderClosed
}

// exportOrder reads export order id, named at path.
func (s Service) exportOrder(ctx context.Context, id, path string) (*exportOrder, error) {
	found, err := s.Upstream.Orders.ResolveOrderSnapshots(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	f, ok := found[id]
	if !ok {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "No such export order")
	}
	return s.exportOrderOf(ctx, f, path)
}

// exportOrderOf is the export order, named at path, that TRD says f of.
func (s Service) exportOrderOf(ctx context.Context, f trdapi.OrderSnapshotFact, path string) (*exportOrder, error) {
	if err := f.Check(path); err != nil {
		return nil, err
	}
	shipped, err := s.shipped(ctx, f.Binding.OrderID)
	return &exportOrder{OrderSnapshotFact: f, shipped: shipped}, err
}

// shipped sums what confirmed shipments have of each line of export order id.
func (s Service) shipped(ctx context.Context, id string) (map[string]kernel.Decimal, error) {
	lines, err := s.Upstream.Shipments.ResolveOrderShipmentLines(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	sum := map[string]kernel.Decimal{}
	for _, l := range lines[id] {
		if l.ShipmentStatus != fulapi.StatusConfirmed {
			continue
		}
		q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
		if err != nil {
			return nil, err
		}
		sum[l.OrderLineID] = sum[l.OrderLineID].Add(q)
	}
	return sum, nil
}

// sold is what the order says as the seller's document. lineOf names the internal order's line of each of its own.
func (o *exportOrder) sold(lineOf map[string]string) (internalorder.Facts, error) {
	id := o.Binding.OrderID
	f := internalorder.Facts{Counterparty: o.CustomerRef.PartyID, Currency: o.AnalysisFX.OrderCurrency, TotalMinor: o.PayableMinor,
		Documents: []internalorder.DocumentFact{{DocumentRef: internalorder.DocumentRef{Kind: internalorder.DocumentOrder, ID: id}, Version: o.RowVersion,
			State: o.Status, Stands: o.stands()}}}
	if o.short() {
		f.TotalMinor = ""
	}
	for _, l := range o.Lines {
		price, err := agreement.UnitPrice(l.UnitPrice, l.PriceBasisQuantity, l.DiscountRatio)
		if err != nil {
			return f, err
		}
		d := internalorder.DocumentLine{DocumentID: id, DocLineID: l.LineID, LineID: lineOf[l.LineID], SkuID: l.Sku.SkuID, UnitID: l.UnitRef.ID,
			Quantity: l.Quantity, UnitPrice: price.String(), AmountMinor: l.PayableMinor}
		if o.short() {
			d.Quantity, d.AmountMinor = o.shipped[l.LineID].String(), ""
		}
		f.Lines = append(f.Lines, d)
	}
	return f, nil
}

// source is what the order says as the buyer's external order.
func (o *exportOrder) source() *internalorder.Source {
	s := &internalorder.Source{OrderID: o.Binding.OrderID, Version: o.RowVersion, Revision: o.Binding.OrderRevision, State: o.Status, Stands: o.stands()}
	for _, l := range o.Lines {
		e := internalorder.SourceLine{LineID: l.LineID, SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, UnitID: l.UnitRef.ID, Quantity: l.Quantity,
			NetMinor: l.NetMinor, Price: agreement.External{Currency: o.AnalysisFX.OrderCurrency, UnitPrice: l.UnitPrice,
				PriceBasisQuantity: l.PriceBasisQuantity, DiscountRatio: l.DiscountRatio}}
		if o.short() {
			e.Quantity = o.shipped[l.LineID].String()
		}
		s.Lines = append(s.Lines, e)
	}
	return s
}

// guardOrder keeps active export order o, named at path, at the revision it was read at until the transaction ends
// (OrderGuard v1).
func (w *work) guardOrder(ctx context.Context, o *exportOrder, path string) error {
	b := o.Binding
	v, err := trdapi.ScanOrderGuard(b, w.exec.QueryRow(ctx, trdapi.OrderGuardSQL, trdapi.OrderGuardArgs(b)...).Scan)
	if err != nil {
		return err
	}
	return v.Check(path)
}

// commitments reads purchase commitments ids, the list at /args/commitment_ids.
func (s Service) commitments(ctx context.Context, ids []string) ([]purapi.CommitmentRef, error) {
	found, err := s.Upstream.Commitments.ResolveCommitments(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]purapi.CommitmentRef, len(ids))
	for i, id := range ids {
		c, ok := found[id]
		if !ok {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/commitment_ids/"+strconv.Itoa(i), "No such purchase commitment")
		}
		out[i] = c
	}
	return out, nil
}

// bought is what commitments say as the buyer's documents, beside external, the order they buy for. Their lines are the
// lines of that order; those of a commitment for another order are lines the internal order does not have. A cancelled
// commitment stands for what was delivered of it.
func bought(commitments []purapi.CommitmentRef, external *exportOrder) (internalorder.Facts, error) {
	f := internalorder.Facts{Source: external.source()}
	var total []kernel.Money
	var currency kernel.Currency
	for i, c := range commitments {
		cur, err := kernel.NewCurrency(c.Currency, c.MinorUnits)
		if err != nil {
			return f, err
		}
		gross, err := kernel.ParseMinor(cur, c.GrossMinor)
		if err != nil {
			return f, err
		}
		if i == 0 {
			f.Counterparty, f.Currency, currency = c.SupplierID, c.Currency, cur
		}
		if c.SupplierID != f.Counterparty {
			f.Counterparty = ""
		}
		if cur != currency {
			f.Currency = ""
		} else {
			total = append(total, gross)
		}
		delivered := false
		for _, l := range c.Lines {
			d := internalorder.DocumentLine{DocumentID: c.CommitmentID, DocLineID: l.OrderLineID, SkuID: l.SkuID, UnitID: l.UnitID, Quantity: l.Quantity,
				AmountMinor: l.GrossMinor}
			if c.OrderID == external.Binding.OrderID {
				d.LineID = l.OrderLineID
			}
			if l.UnitPrice != "" {
				price, err := agreement.UnitPrice(l.UnitPrice, l.PriceBasisQuantity, "")
				if err != nil {
					return f, err
				}
				d.UnitPrice = price.String()
			}
			q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
			if err != nil {
				return f, err
			}
			if q.IsZero() { // no longer bought
				continue
			}
			delivered = true
			f.Lines = append(f.Lines, d)
		}
		f.Documents = append(f.Documents, internalorder.DocumentFact{DocumentRef: internalorder.DocumentRef{Kind: internalorder.DocumentCommitment, ID: c.CommitmentID},
			Version: c.RowVersion, State: c.Status, Stands: c.Buys() || (c.Status == purapi.CommitmentCancelled && delivered)})
	}
	if f.Currency != "" {
		sum, err := kernel.Sum(currency, total...)
		if err != nil {
			return f, err
		}
		f.TotalMinor = sum.MinorString()
	}
	return f, nil
}

// guardCommitments keeps the commitments as they were read until the transaction ends, in the order of their IDs.
func (w *work) guardCommitments(ctx context.Context, commitments []purapi.CommitmentRef, path string) error {
	for _, c := range slices.SortedFunc(slices.Values(commitments), func(a, b purapi.CommitmentRef) int { return cmp.Compare(a.CommitmentID, b.CommitmentID) }) {
		v, err := purapi.ScanCommitmentGuard(c.RowVersion, w.exec.QueryRow(ctx, purapi.CommitmentGuardSQL, c.CommitmentID).Scan)
		if err != nil {
			return err
		}
		if err = v.Check(path); err != nil {
			return err
		}
	}
	return nil
}

// view is this company's copy of an internal order as it stood before a command's transaction, with the terms it is
// under. order is nil when there is none.
type view struct {
	order *orderCopy
	terms *agreement.Version
}

// view reads this company's copy of internal order id.
func (s Service) view(ctx context.Context, id string) (view, error) {
	var v view
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		w, err := s.begin(ctx, exec)
		if err != nil {
			return err
		}
		if v.order, err = w.order(ctx, id); err != nil || v.order == nil {
			return err
		}
		v.terms, err = w.terms(ctx, v.order)
		return err
	})
	return v, err
}

// documents returns the IDs of the documents this company bound.
func (o *orderCopy) documents() []string {
	if o == nil || o.own == nil {
		return nil
	}
	ids := make([]string, len(o.own.facts.Documents))
	for i, d := range o.own.facts.Documents {
		ids[i] = d.ID
	}
	return ids
}

// unchanged refuses o when its documents are not those v was read with.
func (v view) unchanged(o *orderCopy) error {
	if !slices.Equal(v.order.documents(), o.documents()) {
		return api.Reject(api.CodeReferenceStale, "/args/internal_order_id", "Other documents were bound while this was read")
	}
	return nil
}

// goods are what this company's bound documents shipped (the seller's) or received (the buyer's), confirmed: by line of
// the internal order, and the documents that did.
type goods struct {
	lines     map[string]kernel.Decimal
	documents []string
}

// moved reads the goods of o's documents. A shipment or delivery confirmed at the same moment is not in them: it stands
// in the pair as a deviation, or as a difference of the settlement.
func (s Service) moved(ctx context.Context, o *orderCopy) (goods, error) {
	g := goods{lines: map[string]kernel.Decimal{}}
	ids := o.documents()
	if len(ids) == 0 {
		return g, nil
	}
	if o.row.Side == registration.Sells {
		shipped, err := s.shipped(ctx, ids[0])
		if len(shipped) > 0 {
			g.documents = ids
		}
		for _, l := range o.own.facts.Lines {
			if q, ok := shipped[l.DocLineID]; ok && l.LineID != "" {
				g.lines[l.LineID] = g.lines[l.LineID].Add(q)
			}
		}
		return g, err
	}
	commitments, err := s.commitments(ctx, ids)
	if err != nil {
		return g, err
	}
	for _, c := range commitments {
		if len(c.Deliveries) > 0 {
			g.documents = append(g.documents, c.CommitmentID)
		}
		for _, d := range c.Deliveries {
			for _, l := range d.Lines {
				q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
				if err != nil {
					return g, err
				}
				g.lines[l.OrderLineID] = g.lines[l.OrderLineID].Add(q)
			}
		}
	}
	return g, nil
}
