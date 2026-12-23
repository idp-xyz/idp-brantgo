package internalorder

import (
	"slices"
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Kinds of a company's own documents bound to an internal order.
const (
	DocumentOrder      = "order"      // the seller's export order (TRD)
	DocumentCommitment = "commitment" // the buyer's purchase commitment (PUR)
)

// States of a binding (SM-ICO-BINDING).
const (
	StateBound     = "bound"     // the documents are what the internal order says
	StateDeviating = "deviating" // they are not, by the differences
)

// What a difference is about.
const (
	WhatCounterparty   = "counterparty"
	WhatState          = "state"
	WhatCurrency       = "currency"
	WhatLine           = "line" // a line the other side of the comparison does not have
	WhatSku            = "sku"
	WhatUnit           = "unit"
	WhatQuantity       = "quantity"
	WhatUnitPrice      = "unit_price"
	WhatAmount         = "amount_minor"
	WhatTotal          = "total_minor"
	WhatSourceState    = "external_state"    // the buyer's external order no longer stands
	WhatSourceQuantity = "external_quantity" // it sells less than its internal orders hold
	WhatSourcePrice    = "external_price"    // its price gives another internal price
)

// Binding is what a company says of its own documents: which they are, the version of the internal order they were
// judged against and every difference. It names nothing else of them.
type Binding struct {
	Version     int64         `json:"version"`
	Documents   []DocumentRef `json:"documents"`
	State       string        `json:"state"`
	Differences []Difference  `json:"differences,omitempty"`
}

// DocumentRef is a bound document.
type DocumentRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Difference is one point in which a document is not what the internal order says: what both say. LineID is the
// internal order's line, "" for the document as a whole.
type Difference struct {
	What     string `json:"what"`
	LineID   string `json:"line_id,omitempty"`
	Internal string `json:"internal_order,omitempty"`
	Document string `json:"document,omitempty"`
}

// Text names the line and both figures, amounts in units of currency c.
func (d Difference) Text(c seal.Currency) string {
	what, line := d.What, ""
	of := func(s string) string {
		if s == "" {
			return "none"
		}
		if what != d.What {
			return inUnits(c, s)
		}
		return s
	}
	if d.What == WhatAmount || d.What == WhatTotal {
		what = strings.TrimSuffix(d.What, "_minor")
	}
	if d.LineID != "" {
		line = "line " + d.LineID + ", "
	}
	return line + what + ": the internal order says " + of(d.Internal) + ", the document " + of(d.Document)
}

// inUnits is the amount minor of c as a person reads it ("164.23 USD").
func inUnits(c seal.Currency, minor string) string {
	cur, err := c.Kernel()
	if err != nil {
		return minor
	}
	m, err := kernel.ParseMinor(cur, minor)
	if err != nil {
		return minor
	}
	return m.String()
}

// Facts are a company's own documents as the owning contexts read them, and for the buyer its external order. They are
// kept with the binding, so a new version of the internal order is judged without reading them again.
type Facts struct {
	Documents    []DocumentFact `json:"documents"`
	Counterparty string         `json:"counterparty"` // the party the document deals with; "" when the documents name several
	Currency     string         `json:"currency"`     // "" when the documents are in several
	Lines        []DocumentLine `json:"lines"`
	TotalMinor   string         `json:"total_minor,omitempty"` // "" for a document closed short, whose own amounts are of more than it delivered
	Source       *Source        `json:"source,omitempty"`
}

// DocumentFact is a document at the row version it was read at and its state; Stands is false once it no longer binds
// the company.
type DocumentFact struct {
	DocumentRef
	Version int64  `json:"version"`
	State   string `json:"state"`
	Stands  bool   `json:"stands"`
}

// DocumentLine is a line of a document. LineID is the internal order's line it is bound to, "" for a line that is bound
// to none. UnitPrice is the exact price of one unit after its discount, "" when several prices apply. AmountMinor is the
// amount payable, "" for a line of a document closed short.
type DocumentLine struct {
	DocumentID  string `json:"document_id"`
	DocLineID   string `json:"document_line_id"`
	LineID      string `json:"line_id,omitempty"`
	SkuID       string `json:"sku_id"`
	UnitID      string `json:"unit_id"`
	Quantity    string `json:"quantity"`
	UnitPrice   string `json:"unit_price,omitempty"`
	AmountMinor string `json:"amount_minor,omitempty"`
}

// Source is the buyer's external order at the row version it was read at: its state and what each of its lines sells at
// which price.
type Source struct {
	OrderID  string       `json:"order_id"`
	Version  int64        `json:"version"`
	Revision int64        `json:"order_revision"`
	State    string       `json:"state"`
	Stands   bool         `json:"stands"`
	Lines    []SourceLine `json:"lines"`
}

// SourceLine is a line of the external order. Quantity is what it sells, of an order closed short what it delivered.
type SourceLine struct {
	LineID       string             `json:"line_id"`
	SkuID        string             `json:"sku_id"`
	SpecRevision int64              `json:"spec_revision"`
	UnitID       string             `json:"unit_id"`
	Quantity     string             `json:"quantity"`
	NetMinor     string             `json:"net_minor"`
	Price        agreement.External `json:"price"`
}

// Line returns the line id of the external order, nil when it has none.
func (s *Source) Line(id string) *SourceLine {
	i := slices.IndexFunc(s.Lines, func(l SourceLine) bool { return l.LineID == id })
	if i < 0 {
		return nil
	}
	return &s.Lines[i]
}

// Refs returns the documents as a binding names them.
func (f *Facts) Refs() []DocumentRef {
	out := make([]DocumentRef, len(f.Documents))
	for i, d := range f.Documents {
		out[i] = d.DocumentRef
	}
	return out
}

// Older reports whether f was read before g: a document both name, or the external order, was changed in between.
func (f *Facts) Older(g *Facts) bool {
	for _, d := range f.Documents {
		if slices.ContainsFunc(g.Documents, func(o DocumentFact) bool { return o.DocumentRef == d.DocumentRef && o.Version > d.Version }) {
			return true
		}
	}
	return f.Source != nil && g.Source != nil && f.Source.Version < g.Source.Version
}

// sum is what the documents say of one line of the internal order.
type sum struct {
	quantity kernel.Decimal
	amount   kernel.Money
	noAmount bool
}

// Judge compares f with version c of the internal order, line by line to the cent (ICO-INV-006): the counterparty is the
// registered party, and SKU, unit, quantity, unit price, currency and amounts are the same. Of a document with several
// lines for one line of the order the quantities and amounts are summed and each has the unit price. elsewhere is what
// other internal orders hold of each line of the buyer's external order.
func Judge(c *Content, t agreement.Terms, party string, f *Facts, elsewhere map[string]kernel.Decimal) ([]Difference, error) {
	cur, err := c.Currency.Kernel()
	if err != nil {
		return nil, err
	}
	zero, err := kernel.NewMoney(cur, 0)
	if err != nil {
		return nil, err
	}
	var out []Difference
	differ := func(what, line, internal, document string) {
		out = append(out, Difference{What: what, LineID: line, Internal: internal, Document: document})
	}
	for _, d := range f.Documents {
		if !d.Stands {
			differ(WhatState, "", "", d.ID+" "+d.State)
		}
	}
	if f.Counterparty != party {
		differ(WhatCounterparty, "", party, f.Counterparty)
	}
	if f.Currency != c.Currency.Code {
		differ(WhatCurrency, "", c.Currency.Code, f.Currency)
	}
	for _, l := range f.Lines {
		if l.LineID == "" || c.Line(l.LineID) == nil {
			differ(WhatLine, l.LineID, "", l.DocumentID+" "+l.DocLineID+" "+l.SkuID+" "+l.Quantity)
		}
	}
	for i := range c.Lines {
		l := &c.Lines[i]
		s := sum{amount: zero}
		found := false
		for _, d := range f.Lines {
			if d.LineID != l.LineID {
				continue
			}
			found = true
			if d.SkuID != l.SkuID {
				differ(WhatSku, l.LineID, l.SkuID, d.SkuID)
			}
			if d.UnitID != l.UnitID {
				differ(WhatUnit, l.LineID, l.UnitID, d.UnitID)
			}
			if same, err := sameNumber(l.UnitPrice, d.UnitPrice); err != nil {
				return nil, err
			} else if !same {
				differ(WhatUnitPrice, l.LineID, l.UnitPrice, d.UnitPrice)
			}
			q, err := kernel.ParseDecimal(d.Quantity, kernel.QuantityFormat)
			if err != nil {
				return nil, err
			}
			s.quantity = s.quantity.Add(q)
			if d.AmountMinor == "" {
				s.noAmount = true
				continue
			}
			a, err := kernel.ParseMinor(cur, d.AmountMinor)
			if err != nil {
				return nil, err
			}
			if s.amount, err = s.amount.Add(a); err != nil {
				return nil, err
			}
		}
		if !found {
			differ(WhatLine, l.LineID, l.SkuID+" "+l.Quantity, "")
			continue
		}
		q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
		if err != nil {
			return nil, err
		}
		if !s.quantity.Equal(q) {
			differ(WhatQuantity, l.LineID, l.Quantity, s.quantity.String())
		}
		if !s.noAmount && s.amount.MinorString() != l.AmountMinor {
			differ(WhatAmount, l.LineID, l.AmountMinor, s.amount.MinorString())
		}
	}
	if f.TotalMinor != "" && f.TotalMinor != c.TotalMinor {
		differ(WhatTotal, "", c.TotalMinor, f.TotalMinor)
	}
	if f.Source != nil {
		source, err := judgeSource(c, t, f.Source, elsewhere)
		if err != nil {
			return nil, err
		}
		out = append(out, source...)
	}
	return out, nil
}

// judgeSource compares the internal order with the buyer's external order: it stands, it sells at least what its
// internal orders hold of each line, and its prices still give the internal prices of a resale-minus agreement.
func judgeSource(c *Content, t agreement.Terms, s *Source, elsewhere map[string]kernel.Decimal) ([]Difference, error) {
	if !s.Stands {
		return []Difference{{What: WhatSourceState, Document: s.OrderID + " " + s.State}}, nil
	}
	var out []Difference
	for i := range c.Lines {
		l := &c.Lines[i]
		e := s.Line(l.LineID)
		if e == nil {
			out = append(out, Difference{What: WhatSourceQuantity, LineID: l.LineID, Internal: l.Quantity})
			continue
		}
		open, err := e.Open(elsewhere)
		if err != nil {
			return nil, err
		}
		if q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat); err != nil {
			return nil, err
		} else if q.Cmp(open) > 0 {
			out = append(out, Difference{What: WhatSourceQuantity, LineID: l.LineID, Internal: l.Quantity, Document: open.String()})
		}
		if t.Price.Rule != agreement.ResaleMinus {
			continue
		}
		price, how, err := t.PriceOf(agreement.Goods{SkuID: e.SkuID, UnitID: e.UnitID, External: e.Price})
		text := price.StringFixed(how.Digits)
		if _, refused := kernel.AsRejection(err); err != nil && !refused {
			return nil, err
		} else if refused {
			text = e.Price.Currency + " " + e.Price.UnitPrice
		}
		if text != l.UnitPrice {
			out = append(out, Difference{What: WhatSourcePrice, LineID: l.LineID, Internal: l.UnitPrice, Document: text})
		}
	}
	return out, nil
}

// Open returns what l sells and no other internal order holds.
func (l *SourceLine) Open(elsewhere map[string]kernel.Decimal) (kernel.Decimal, error) {
	q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
	if err != nil {
		return q, err
	}
	return q.Sub(elsewhere[l.LineID]), nil
}

// sameNumber compares an internal unit price with a document's, which may be a ratio of two numbers ("1/3").
func sameNumber(internal, document string) (bool, error) {
	if document == "" {
		return false, nil
	}
	a, err := kernel.ParseDecimal(internal, kernel.PriceFormat)
	if err != nil {
		return false, err
	}
	return a.String() == document, nil
}

// StateOf returns the state of a binding with differences.
func StateOf(differences []Difference) string {
	if len(differences) == 0 {
		return StateBound
	}
	return StateDeviating
}

// Same reports whether two bindings say the same of the same documents and version.
func (b *Binding) Same(o *Binding) bool {
	return b.Version == o.Version && b.State == o.State && slices.Equal(b.Differences, o.Differences) && slices.Equal(b.Documents, o.Documents)
}
