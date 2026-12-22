// Package settlement compares what two companies of one group have on one internal order (内部结算单; S8-02,
// ICO-AGG-InternalSettlement, SM-ICO-SETTLEMENT, ICO-INV-007) and derives what the group earned on it (ICO-INV-008).
// Each company states its own figures once and seals them; nothing here changes a figure of either company.
package settlement

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Kinds of the messages about a settlement. Its object is the internal order.
const (
	KindStated             = "internal_settlement.stated"              // Statement
	KindDifferenceAccepted = "internal_settlement.difference_accepted" // Acceptance
)

// Kinds are all of them.
var Kinds = []string{KindStated, KindDifferenceAccepted}

// States of a settlement (SM-ICO-SETTLEMENT).
const (
	Awaiting  = "awaiting"  // one company has not stated its figures yet
	Matched   = "matched"   // both say the same of every document, to the cent
	Differing = "differing" // they do not, by the differences
)

// Statement is what a company's settlement has on an internal order at AsOf: for the seller what it has receivable,
// for the buyer what it has payable. Seller or Buyer are its figures for the group's margin.
type Statement struct {
	Number    int64          `json:"number"` // of this company's statements on the order, from 1
	AsOf      time.Time      `json:"as_of"`
	Currency  seal.Currency  `json:"currency"`
	Entries   []Entry        `json:"entries,omitempty"`
	Documents []Document     `json:"documents,omitempty"`
	Seller    *SellerFigures `json:"seller,omitempty"`
	Buyer     *BuyerFigures  `json:"buyer,omitempty"`
}

// Entry is what the company's standing statements have of one line of the internal order in one document: the
// seller's shipment, which the buyer's delivery names as the supplier's document.
type Entry struct {
	Document      string `json:"document"`
	LineID        string `json:"line_id"`
	Quantity      string `json:"quantity"`
	AmountMinor   string `json:"amount_minor"`
	CreditedMinor string `json:"credited_minor"`
}

// Document is what was paid on a document. ShipmentID is the seller's own identifier of it, by which the buyer may
// have named it as well as by its number.
type Document struct {
	Document   string `json:"document"`
	ShipmentID string `json:"shipment_id,omitempty"`
	PaidMinor  string `json:"paid_minor"`
}

// Row is a line of a standing statement of STL as Collect sums it.
type Row struct {
	Document   string
	ShipmentID string
	LineID     string
	Quantity   kernel.Decimal
	Amount     kernel.Money
	Credited   kernel.Money
	Paid       kernel.Money
}

// Collect sums rows by document and line, and what was paid by document.
func Collect(rows []Row) ([]Entry, []Document, error) {
	type key struct{ document, line string }
	entries, paid, ids := map[key]*Row{}, map[string]*kernel.Money{}, map[string]string{}
	var err error
	for _, r := range rows {
		k := key{r.Document, r.LineID}
		if e := entries[k]; e == nil {
			one := r
			entries[k] = &one
		} else {
			e.Quantity = e.Quantity.Add(r.Quantity)
			if e.Amount, err = e.Amount.Add(r.Amount); err != nil {
				return nil, nil, err
			}
			if e.Credited, err = e.Credited.Add(r.Credited); err != nil {
				return nil, nil, err
			}
		}
		if p := paid[r.Document]; p == nil {
			one := r.Paid
			paid[r.Document] = &one
		} else if *p, err = p.Add(r.Paid); err != nil {
			return nil, nil, err
		}
		ids[r.Document] = r.ShipmentID
	}
	var es []Entry
	for k, e := range entries {
		es = append(es, Entry{Document: k.document, LineID: k.line, Quantity: e.Quantity.String(), AmountMinor: e.Amount.MinorString(), CreditedMinor: e.Credited.MinorString()})
	}
	slices.SortFunc(es, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.Document, b.Document), cmp.Compare(a.LineID, b.LineID))
	})
	var ds []Document
	for d, p := range paid {
		ds = append(ds, Document{Document: d, ShipmentID: ids[d], PaidMinor: p.MinorString()})
	}
	slices.SortFunc(ds, func(a, b Document) int { return cmp.Compare(a.Document, b.Document) })
	return es, ds, nil
}

// What a difference is about.
const (
	Goods    = "goods"    // quantity or amount of a line of a document
	Credited = "credited" // what was credited on a document
	Paid     = "paid"     // what was paid on a document
)

// Difference is one point in which the two companies' statements do not say the same: what each says, "0" for what it
// does not have.
type Difference struct {
	What           string `json:"what"`
	Document       string `json:"document"`
	LineID         string `json:"line_id,omitempty"`
	SellerQuantity string `json:"seller_quantity,omitempty"`
	BuyerQuantity  string `json:"buyer_quantity,omitempty"`
	SellerMinor    string `json:"seller_minor"`
	BuyerMinor     string `json:"buyer_minor"`
}

// Acceptance is a company's acceptance of Difference as it is, for Reason, until Until. It changes no figure, and it
// is of these figures only: once they change it is of nothing.
type Acceptance struct {
	Difference Difference `json:"difference"`
	Reason     string     `json:"reason"`
	Until      time.Time  `json:"until"`
}

// Stated is a statement with who sealed it.
type Stated struct {
	seal.Stamp
	Statement
}

// Accepted is an acceptance with who sealed it.
type Accepted struct {
	seal.Stamp
	Acceptance
}

// Settlement is the settlement of one internal order as its messages say: the latest statement of each company.
type Settlement struct {
	Seller      *Stated
	Buyer       *Stated
	Acceptances []Accepted
}

func refuse(path, reason string) error { return kernel.Reject(kernel.CodeInvalidState, path, reason) }

// Apply applies message m to s, the settlement of an internal order of seller and buyer.
func (s *Settlement) Apply(m seal.Message, seller, buyer string) error {
	if m.From != seller && m.From != buyer {
		return refuse("/args/internal_order_id", "The company is not a party of the internal order")
	}
	switch m.Kind {
	case KindStated:
		b, err := seal.Body[Statement](m)
		if err != nil {
			return err
		}
		mine := s.Of(m.From, seller)
		if (b.Seller != nil) != (m.From == seller) || (b.Buyer != nil) != (m.From == buyer) {
			return refuse("/args/internal_order_id", "A company states its own figures")
		}
		if (*mine == nil && b.Number != 1) || (*mine != nil && b.Number != (*mine).Number+1) {
			return refuse("/args/number", "The statement does not follow the company's latest")
		}
		*mine = &Stated{Stamp: m.Stamp(), Statement: b}
		return nil
	case KindDifferenceAccepted:
		b, err := seal.Body[Acceptance](m)
		if err != nil {
			return err
		}
		s.Acceptances = append(s.Acceptances, Accepted{Stamp: m.Stamp(), Acceptance: b})
		return nil
	}
	return fmt.Errorf("ico: %s is not a message about a settlement", m.Kind)
}

// Of returns where the latest statement of company is, one of the two whose seller is seller.
func (s *Settlement) Of(company, seller string) **Stated {
	if company == seller {
		return &s.Seller
	}
	return &s.Buyer
}

// State returns the settlement's state.
func (s *Settlement) State() (string, error) {
	if s.Seller == nil || s.Buyer == nil {
		return Awaiting, nil
	}
	d, err := s.Differences()
	if err == nil && len(d) == 0 {
		return Matched, nil
	}
	return Differing, err
}

// amounts are what a statement has of one document line or document.
type amounts struct {
	quantity kernel.Decimal
	minor    kernel.Money
}

// Differences compares the two statements by document and line, to the cent, and what was credited and paid by document;
// none while one is missing.
func (s *Settlement) Differences() ([]Difference, error) {
	if s.Seller == nil || s.Buyer == nil {
		return nil, nil
	}
	number := map[string]string{} // the seller's shipment ID → what both name the document by
	for _, d := range s.Seller.Documents {
		number[d.ShipmentID] = d.Document
	}
	name := func(d string) string {
		if n, ok := number[d]; ok {
			return n
		}
		return d
	}
	type key struct{ what, document, line string }
	said := map[key]*[2]amounts{}
	cur, err := s.Seller.Currency.Kernel()
	if err != nil {
		return nil, err
	}
	zero, err := kernel.NewMoney(cur, 0)
	if err != nil {
		return nil, err
	}
	add := func(side int, k key, quantity, minor string) error {
		x := said[k]
		if x == nil {
			x = &[2]amounts{{minor: zero}, {minor: zero}}
			said[k] = x
		}
		if quantity != "" {
			q, err := kernel.ParseDecimal(quantity, kernel.QuantityFormat)
			if err != nil {
				return err
			}
			x[side].quantity = x[side].quantity.Add(q)
		}
		m, err := kernel.ParseMinor(cur, minor)
		if err == nil {
			x[side].minor, err = x[side].minor.Add(m)
		}
		return err
	}
	for side, st := range []*Stated{s.Seller, s.Buyer} {
		for _, e := range st.Entries {
			if err = add(side, key{Goods, name(e.Document), e.LineID}, e.Quantity, e.AmountMinor); err == nil {
				err = add(side, key{Credited, name(e.Document), ""}, "", e.CreditedMinor)
			}
			if err != nil {
				return nil, err
			}
		}
		for _, d := range st.Documents {
			if err = add(side, key{Paid, name(d.Document), ""}, "", d.PaidMinor); err != nil {
				return nil, err
			}
		}
	}
	var out []Difference
	for k, x := range said {
		if x[0].minor.Equal(x[1].minor) && x[0].quantity.Equal(x[1].quantity) {
			continue
		}
		d := Difference{What: k.what, Document: k.document, LineID: k.line, SellerMinor: x[0].minor.MinorString(), BuyerMinor: x[1].minor.MinorString()}
		if k.what == Goods {
			d.SellerQuantity, d.BuyerQuantity = x[0].quantity.String(), x[1].quantity.String()
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Difference) int {
		return cmp.Or(cmp.Compare(a.Document, b.Document), cmp.Compare(a.What, b.What), cmp.Compare(a.LineID, b.LineID))
	})
	return out, nil
}

// Acceptance returns company's acceptance of d that holds at now, nil without one.
func (s *Settlement) Acceptance(d Difference, company string, now time.Time) *Accepted {
	for i := len(s.Acceptances) - 1; i >= 0; i-- {
		if a := &s.Acceptances[i]; a.Company == company && a.Difference == d && now.Before(a.Until) {
			return a
		}
	}
	return nil
}

// AcceptedUntil returns until when d is accepted by a person of each company, two different ones; ok is false when it
// is not.
func (s *Settlement) AcceptedUntil(d Difference, now time.Time) (until time.Time, ok bool) {
	a, b := s.Acceptance(d, s.Seller.Company, now), s.Acceptance(d, s.Buyer.Company, now)
	if a == nil || b == nil || a.By == b.By {
		return time.Time{}, false
	}
	if b.Until.Before(a.Until) {
		return b.Until, true
	}
	return a.Until, true
}

// MayAccept refuses company's acceptance of d by by: only a difference that stands exactly so is accepted, once by each
// company, by two different people.
func (s *Settlement) MayAccept(d Difference, company string, by kernel.ActorRef, now time.Time) error {
	all, err := s.Differences()
	if err != nil {
		return err
	}
	if !slices.Contains(all, d) {
		return refuse("/args/difference", "The two companies' statements do not differ so: read the settlement again")
	}
	other := s.Seller.Company
	if other == company {
		other = s.Buyer.Company
	}
	mine, theirs := s.Acceptance(d, company, now), s.Acceptance(d, other, now)
	switch {
	case theirs != nil && theirs.By == by:
		return kernel.RejectAs(agreement.CodeIndependent, kernel.CategoryInvalid, "/", "Two different people accept a difference")
	case mine != nil && (theirs == nil || theirs.By != mine.By):
		return refuse("/args/difference", "The company accepted the difference")
	}
	return nil
}
