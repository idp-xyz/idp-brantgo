package application

import (
	"context"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// result returns the seller's result as this company knows it: what the seller disclosed, or what it keeps to itself.
func (o *orderCopy) result() *settlement.SellerResult {
	if s := o.settled.Seller; s != nil && s.Seller.Result != nil {
		return s.Seller.Result
	}
	return o.kept.Result
}

// settlementRow derives the row of o's settlement, with the group's margin on it.
func (w *work) settlementRow(ctx context.Context, o *orderCopy) (postgres.Settlement, error) {
	terms, err := w.terms(ctx, o)
	if err != nil {
		return postgres.Settlement{}, err
	}
	group := terms.GroupCurrency
	s := postgres.Settlement{InternalOrderID: o.row.ID, AcceptedAt: o.is.AcceptedAt(), GroupCurrency: group.Code, GroupMinorUnits: group.MinorUnits,
		UpdatedAt: w.now}
	if s.State, err = o.settled.State(); err != nil {
		return s, err
	}
	differences, err := o.settled.Differences()
	if err != nil {
		return s, err
	}
	s.Differences = len(differences)
	for _, d := range differences { // accepted as a whole until the first acceptance runs out
		until, ok := o.settled.AcceptedUntil(d, w.now)
		if !ok {
			s.AcceptedUntil = nil
			break
		}
		if s.AcceptedUntil == nil || until.Before(*s.AcceptedUntil) {
			s.AcceptedUntil = &until
		}
	}
	g, err := settlement.GroupOf(o.settled, group, o.result())
	if err != nil {
		return s, err
	}
	s.InternalSale, s.InternalPurchase, s.Revenue, s.BuyerCosts = minor(g.InternalSale), minor(g.InternalPurchase), minor(g.Revenue), minor(g.BuyerCosts)
	s.SellerCosts, s.Held, s.Unrealised, s.Margin = minor(g.SellerCosts), minor(g.Held), minor(g.Unrealised), minor(g.Margin)
	s.Open = append([]string{}, g.Open...)
	return s, nil
}

// minor is m in minor units, nil when it is not known.
func minor(m *kernel.Money) *string {
	if m == nil {
		return nil
	}
	s := m.MinorString()
	return &s
}
