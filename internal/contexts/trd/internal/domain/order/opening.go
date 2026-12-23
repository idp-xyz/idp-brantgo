package order

import (
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The opening order (F11, baseline 11.2; TRD-INV-027; orderrev/opening.go): one person records what is
// still open of an order of the old system (order.opening.record), which is its draft and the request
// of its review in one, and another decides it (order.opening.decide): approved, it is active;
// rejected, it is cancelled, and the old order can be recorded again. From then on it is an order like
// any other. It converts no quote and no acceptance formed it here, so it has neither.

// OpeningSource is the order of the old system: its number there, its customer, the day it was signed
// and the cutoff it was brought in at. Its number and customer name it once among the orders that were
// not cancelled.
type OpeningSource struct {
	Number       string
	CustomerID   string
	ContractDate string // YYYY-MM-DD
	CutoffAt     time.Time
}

func (s OpeningSource) entries() []quote.Entry {
	return []quote.Entry{{Name: "origin", Value: orderrev.SlotOpening}, {Name: "opening_number", Value: s.Number},
		{Name: "opening_customer_id", Value: s.CustomerID}, {Name: "opening_contract_date", Value: s.ContractDate},
		{Name: "opening_cutoff_at", Value: kernel.FormatTimestamp(s.CutoffAt)}}
}

// OpeningRootID is the ID of the root an opening order's commands lock in the place of a quote. No
// identifier holds a '/', so it never names a quote.
func OpeningRootID(orderID string) string { return openingRoot + orderID }

// IsOpeningRoot reports whether id is an OpeningRootID.
func IsOpeningRoot(id string) bool { return strings.HasPrefix(id, openingRoot) }

const openingRoot = "opening/"

// RootID is the root the order's commands lock first: the quote it converts, or its own.
func (o *Order) RootID() string {
	if o.Slot == orderrev.SlotOpening {
		return OpeningRootID(o.ID)
	}
	return o.Source.QuoteID
}

// RecordOpening is order.opening.record by by at now: the draft order of revision r with review
// reviewID open, both at row version 1.
func RecordOpening(r *orderrev.Revision, profile, reviewID string, by kernel.ActorRef, epoch int64, now time.Time) (*Order, error) {
	cutoff, err := kernel.ParseTimestamp(r.Opening.CutoffAt)
	if err != nil {
		return nil, err
	}
	act := quote.Act{By: by, Epoch: epoch, At: kernel.Instant(now)}
	return &Order{ID: r.OrderID, Slot: orderrev.SlotOpening, OrderRevision: 1, Snapshot: r.Document, SnapshotHash: r.Hash, OrderHash: r.Hash,
		Status: Draft, RowVersion: 1, DocumentProfile: profileOrGeneric(profile), Prepared: act, Fresh: true,
		Old: &OpeningSource{Number: r.Opening.Number, CustomerID: r.Customer.PartyID, ContractDate: r.Opening.ContractDate,
			CutoffAt: kernel.Instant(cutoff)},
		Reviews: []*Review{{ID: reviewID, OrderRevision: 1, OrderHash: r.Hash, Status: ReviewOpen, Requested: act, Fresh: true}}}, nil
}

// DecideOpening decides review d.ReviewID of the opening order by by at now (order.opening.decide) by
// the rules of Decide: another person than the one who recorded it. Approved, the order is active in
// the same change (Activate) on what upstream found, every risk of it acknowledged; the approval is of
// this activation alone and good for no later one, so it expires as it was given. Rejected, the order
// is cancelled for the decision's reason. The row version moves once.
func (o *Order) DecideOpening(d Decision, by kernel.ActorRef, epoch int64, upstream func() (Activation, error), now time.Time) (*Review, *Commit, error) {
	if o.Slot != orderrev.SlotOpening {
		return nil, nil, kernel.Reject(kernel.CodeInvalidState, "/args/order_id", "The order converts a quote; decide it with order.review.decide")
	}
	from := o.RowVersion
	var a Activation
	d.ExpiresAt = kernel.Instant(now).Add(time.Microsecond)
	r, err := o.Decide(d, by, epoch, func() ([]Risk, error) {
		var err error
		a, err = upstream()
		return a.Risks, err
	}, now)
	if err != nil {
		return nil, nil, err
	}
	o.RowVersion = from
	if !d.Approve {
		_, err = o.Cancel(*r.Decided)
		return r, nil, err
	}
	a.Review = r
	c, err := o.Activate(a, by, epoch, now)
	return r, c, err
}

// ConvertsQuote refuses, on an opening order, a command of the way from a quote to an active order
// (INVALID_STATE): order.opening.decide takes its place.
func (o *Order) ConvertsQuote() error {
	if o.Slot != orderrev.SlotOpening {
		return nil
	}
	return kernel.Reject(kernel.CodeInvalidState, "/args/order_id", "The order is an open order of the old system; another person decides it with "+
		"order.opening.decide")
}

// verifyOpening is Verify of an opening order: its snapshot is the canonical document of one, of this
// order in this company, and says of the old order what the order's columns say.
func (o *Order) verifyOpening(scope kernel.Scope, bad func(string) (Snapshot, error)) (Snapshot, error) {
	r, err := orderrev.ParseOpening(o.Snapshot, o.SnapshotHash)
	if err != nil {
		return bad("is not one of an opening order")
	}
	old := o.Old
	switch {
	case r.OrderID != o.ID:
		return bad("names another order")
	case r.Scope.Tenant != string(scope.Tenant) || r.Scope.Company != string(scope.Company):
		return bad("names another company")
	case old == nil || r.Opening.Number != old.Number || r.Customer.PartyID != old.CustomerID || r.Opening.ContractDate != old.ContractDate ||
		r.Opening.CutoffAt != kernel.FormatTimestamp(old.CutoffAt):
		return bad("names another order of the old system")
	}
	s := Snapshot{Contract: r.Contract, OrderID: o.ID, Slot: o.Slot, Scope: map[string]string{"tenant": r.Scope.Tenant, "company": r.Scope.Company},
		Seal: r.Seal, Opening: r}
	s.Terms.NotifyParty = r.Terms.NotifyParty
	c := r.Parties.Customer
	s.Commercial.PartySnapshots = r.Parties
	s.Commercial.Data.Customer, s.Commercial.Data.Contact, s.Commercial.Data.Currency = r.Customer, r.Contact, r.Currency
	for _, a := range c.Addresses {
		s.Commercial.Data.Addresses = append(s.Commercial.Data.Addresses, quote.AddressRef{PartyID: c.PartyID, PartyRevision: c.PartyRevision,
			AddressID: a.AddressID})
	}
	return s, nil
}
