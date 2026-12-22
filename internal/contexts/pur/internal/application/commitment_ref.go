package application

import (
	"context"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
)

// ResolveCommitments answers CommitmentRef v1 (S8-02, R99) lookups of ICO in a PUR transaction of its
// own: the commitments the caller sees, at their revision in force.
func (s Service) ResolveCommitments(ctx context.Context, ids []string) (map[string]api.CommitmentRef, error) {
	out := map[string]api.CommitmentRef{}
	if err := api.ValidateCommitmentIDs(ids); err != nil || len(ids) == 0 {
		return out, err
	}
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		f := newDeliveryFacts(ctx, exec, d)
		for _, id := range ids {
			c, err := f.commitment(ctx, id)
			if err != nil {
				return err
			}
			if c == nil {
				continue
			}
			if err = f.verified(ctx, c); err != nil {
				return err
			}
			out[id] = commitmentRef(c)
		}
		return nil
	})
	return out, err
}

func commitmentRef(c *commitmentFacts) api.CommitmentRef {
	r := api.CommitmentRef{CommitmentID: c.c.ID, Status: c.c.Status, RowVersion: c.c.RowVersion, Revision: c.c.Revision, PONumber: poNumber(c.c),
		OrderID: c.c.OrderID, SupplierID: c.c.SupplierID, Currency: c.current.Currency, MinorUnits: c.current.MinorUnits,
		GrossMinor: c.current.Totals.GrossMinor}
	for _, l := range c.current.Lines {
		line := api.CommitmentRefLine{OrderLineID: l.OrderLineID, SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, UnitID: l.UnitRef.ID,
			Quantity: l.PurchaseQuantity, NetMinor: l.NetMinor, TaxMinor: l.TaxMinor, GrossMinor: l.GrossMinor}
		g := slices.IndexFunc(c.current.PriceGroups, func(g draft.DocGroup) bool { return g.GroupID == l.PriceGroupID })
		if g >= 0 && len(c.current.PriceGroups[g].AppliedTiers) == 1 {
			line.UnitPrice, line.PriceBasisQuantity = c.current.PriceGroups[g].AppliedTiers[0].UnitPrice, c.current.PriceGroups[g].PriceBasisQuantity
		}
		r.Lines = append(r.Lines, line)
	}
	for _, x := range c.deliveries {
		v := x.Current()
		if v == nil {
			continue
		}
		d := api.CommitmentRefDelivery{DeliveryID: x.ID, Number: x.Number, Version: v.Number, SupplierReference: v.SupplierReference,
			HandedOverAt: v.HandedOverAt}
		for _, l := range v.Lines {
			d.Lines = append(d.Lines, api.CommitmentRefQuantity{OrderLineID: l.OrderLineID, Quantity: text(l.Verified)})
		}
		r.Deliveries = append(r.Deliveries, d)
	}
	return r
}
