// Package internalorder is what one company of a group orders from another at the price of their agreement (内部订单;
// S8-02, ICO-AGG-InternalOrder, SM-ICO-INTERNAL-ORDER, ICO-INV-005 and ICO-INV-006): a pair of copies with one ID and
// one content, and each company's ordinary documents bound to it. Both copies are derived from the same sealed
// messages, whatever order the two companies' messages met in.
package internalorder

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Kinds of the messages about an internal order.
const (
	KindPlaced          = "internal_order.placed"           // Content
	KindCancelPlaced    = "internal_order.cancel_placed"    // CancelVersion
	KindCancelRequested = "internal_order.cancel_requested" // CancelRequest
	KindAnswered        = "internal_order.answered"         // Answer
	KindBound           = "internal_order.bound"            // Binding
)

// Kinds are all of them.
var Kinds = []string{KindPlaced, KindCancelPlaced, KindCancelRequested, KindAnswered, KindBound}

// States of an internal order (SM-ICO-INTERNAL-ORDER).
const (
	Placed    = "placed"    // the seller accepted no version yet; the latest waits for its answer
	Accepted  = "accepted"  // a version is accepted; a later one may wait
	Declined  = "declined"  // no version is accepted and the latest was declined
	Cancelled = "cancelled" // both companies cancelled it
)

// Content is one version of the internal order: what both companies hold, by its hash. The lines are lines of the
// buyer's external order External at the internal price of the agreement's version.
type Content struct {
	InternalOrderID  string        `json:"internal_order_id"`
	Version          int64         `json:"version"`
	AgreementID      string        `json:"agreement_id"`
	AgreementVersion int64         `json:"agreement_version"`
	TermsSHA256      string        `json:"terms_sha256"`
	Seller           string        `json:"seller_company_id"`
	Buyer            string        `json:"buyer_company_id"`
	External         ExternalOrder `json:"external_order"`
	Currency         seal.Currency `json:"currency"`
	Lines            []Line        `json:"lines"`
	TotalMinor       string        `json:"total_minor"`
}

// ExternalOrder is the buyer's own export order as the version read it.
type ExternalOrder struct {
	OrderID  string `json:"order_id"`
	Revision int64  `json:"order_revision"`
	Hash     string `json:"order_hash"`
}

// Line is a line of the internal order. LineID is the external order's line. SpecRevision is the specification in the
// buyer's catalog; the seller's catalog numbers its own.
type Line struct {
	LineID       string               `json:"line_id"`
	SkuID        string               `json:"sku_id"`
	SpecRevision int64                `json:"spec_revision"`
	UnitID       string               `json:"unit_id"`
	Quantity     string               `json:"quantity"`
	UnitPrice    string               `json:"unit_price"`
	AmountMinor  string               `json:"amount_minor"`
	Derivation   agreement.Derivation `json:"derivation"`
}

// CancelVersion is a version by which the buyer cancels the internal order.
type CancelVersion struct {
	Version int64  `json:"version"`
	Reason  string `json:"reason"`
}

// CancelRequest is the seller's request to cancel the internal order as it is at Version, the latest.
type CancelRequest struct {
	Version int64  `json:"version"`
	Reason  string `json:"reason"`
}

// Answer is the seller's answer to a version. ContentSHA256 is the content it accepts, "" for a version that cancels.
type Answer struct {
	Version       int64  `json:"version"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	Accepted      bool   `json:"accepted"`
	Reason        string `json:"reason,omitempty"`
}

// Version is one version of the order with its answer. Content is nil for a version that cancels, for Reason.
type Version struct {
	Number  int64
	Content *Content
	SHA256  string
	Reason  string
	Placed  seal.Stamp
	Answer  *Answered
}

// Answered is the seller's answer. A cancelling version the seller had asked for is accepted by that request.
type Answered struct {
	seal.Stamp
	Accepted bool
	Reason   string
}

// Request is the seller's request to cancel.
type Request struct {
	seal.Stamp
	Version int64
	Reason  string
}

// Order is an internal order as its messages say. Sold and Bought are the latest states of the seller's and the
// buyer's binding, nil while a company bound nothing.
type Order struct {
	ID       string
	Versions []Version // by number, from 1
	Requests []Request
	Sold     *Bound
	Bought   *Bound
}

// Bound is a binding with who judged it when.
type Bound struct {
	seal.Stamp
	Binding
}

func refuse(path, reason string) error { return kernel.Reject(kernel.CodeInvalidState, path, reason) }

// First returns the content of the first version, which names what never changes: the companies, the agreement and
// the external order.
func (o *Order) First() *Content { return o.Versions[0].Content }

// Apply applies message m to o. It refuses an act that no company can have sealed.
func (o *Order) Apply(m seal.Message) error {
	switch m.Kind {
	case KindPlaced:
		c, err := seal.Body[Content](m)
		if err != nil {
			return err
		}
		sha, err := seal.HashOf(c)
		if err != nil {
			return err
		}
		if c.InternalOrderID != m.ObjectID {
			return refuse("/args/internal_order_id", "The content is another internal order's")
		}
		return o.place(Version{Number: c.Version, Content: &c, SHA256: sha, Placed: m.Stamp()}, m.ObjectID)
	case KindCancelPlaced:
		c, err := seal.Body[CancelVersion](m)
		if err != nil {
			return err
		}
		if len(o.Versions) == 0 {
			return refuse("/args/internal_order_id", "The first version of an internal order has lines")
		}
		return o.place(Version{Number: c.Version, Reason: c.Reason, Placed: m.Stamp()}, m.ObjectID)
	}
	if len(o.Versions) == 0 {
		return refuse("/args/internal_order_id", "The internal order was not placed")
	}
	switch m.Kind {
	case KindCancelRequested:
		r, err := seal.Body[CancelRequest](m)
		if err != nil {
			return err
		}
		if m.From != o.First().Seller || o.version(r.Version) == nil {
			return refuse("/args/internal_order_id", "The selling company asks to cancel a version there is")
		}
		o.Requests = append(o.Requests, Request{Stamp: m.Stamp(), Version: r.Version, Reason: r.Reason})
	case KindAnswered:
		a, err := seal.Body[Answer](m)
		if err != nil {
			return err
		}
		v := o.version(a.Version)
		if v == nil || m.From != o.First().Seller || a.ContentSHA256 != v.SHA256 || v.Answer != nil {
			return refuse("/args/version", "The answer is not the selling company's to a version that waits")
		}
		v.Answer = &Answered{Stamp: m.Stamp(), Accepted: a.Accepted, Reason: a.Reason}
	case KindBound:
		b, err := seal.Body[Binding](m)
		if err != nil {
			return err
		}
		switch m.From {
		case o.First().Seller:
			o.Sold = &Bound{Stamp: m.Stamp(), Binding: b}
		case o.First().Buyer:
			o.Bought = &Bound{Stamp: m.Stamp(), Binding: b}
		default:
			return refuse("/args/internal_order_id", "The company is not a party of the internal order")
		}
	default:
		return fmt.Errorf("ico: %s is not a message about an internal order", m.Kind)
	}
	return nil
}

func (o *Order) place(v Version, id string) error {
	first := len(o.Versions) == 0
	c := v.Content
	switch {
	case v.Number != int64(len(o.Versions))+1:
		return refuse("/args/version", "The version does not follow the internal order's latest")
	case first && (c.Seller == c.Buyer || v.Placed.Company != c.Buyer),
		!first && v.Placed.Company != o.First().Buyer:
		return refuse("/args/internal_order_id", "The buying company places the versions of an internal order")
	case !first && (id != o.ID || (c != nil && (c.Seller != o.First().Seller || c.Buyer != o.First().Buyer || c.AgreementID != o.First().AgreementID ||
		c.AgreementVersion != o.First().AgreementVersion || c.External.OrderID != o.First().External.OrderID))):
		return refuse("/args/internal_order_id", "A version keeps the internal order's companies, agreement and external order")
	}
	o.ID = id
	o.Versions = append(o.Versions, v)
	return nil
}

func (o *Order) version(n int64) *Version {
	if n < 1 || n > int64(len(o.Versions)) {
		return nil
	}
	return &o.Versions[n-1]
}

// Latest returns the latest version.
func (o *Order) Latest() *Version { return o.version(int64(len(o.Versions))) }

// answer returns the answer to v: the seller's own, or the request to cancel the version before that v follows, when
// another person asked than placed v.
func (o *Order) answer(v *Version) *Answered {
	if v.Answer != nil || v.Content != nil {
		return v.Answer
	}
	for i := range o.Requests {
		if r := &o.Requests[i]; r.Version == v.Number-1 && r.By != v.Placed.By {
			return &Answered{Stamp: r.Stamp, Accepted: true, Reason: r.Reason}
		}
	}
	return nil
}

// AnswerOf returns the answer to version n, nil while it waits.
func (o *Order) AnswerOf(n int64) *Answered { return o.answer(o.version(n)) }

// Current returns the version in force: the latest accepted; nil when none is.
func (o *Order) Current() *Version {
	for i := len(o.Versions) - 1; i >= 0; i-- {
		if a := o.answer(&o.Versions[i]); a != nil && a.Accepted {
			return &o.Versions[i]
		}
	}
	return nil
}

// CurrentContent returns the content of the version in force, nil while none is.
func (o *Order) CurrentContent() *Content {
	if v := o.Current(); v != nil {
		return v.Content
	}
	return nil
}

// Waiting returns the latest version when it waits for the seller's answer, else nil.
func (o *Order) Waiting() *Version {
	if v := o.Latest(); o.answer(v) == nil && o.State() != Cancelled {
		return v
	}
	return nil
}

// Asked returns the seller's request to cancel that waits for the buyer: one on the latest version. It is nil when none
// does.
func (o *Order) Asked() *Request {
	for i := len(o.Requests) - 1; i >= 0; i-- {
		if r := &o.Requests[i]; r.Version == int64(len(o.Versions)) && o.State() != Cancelled {
			return r
		}
	}
	return nil
}

// State returns the order's state.
func (o *Order) State() string {
	accepted := false
	for i := range o.Versions {
		if a := o.answer(&o.Versions[i]); a != nil && a.Accepted {
			if o.Versions[i].Content == nil {
				return Cancelled
			}
			accepted = true
		}
	}
	switch {
	case accepted:
		return Accepted
	case o.answer(o.Latest()) == nil:
		return Placed
	}
	return Declined
}

// Held returns what the pair holds of each line of the external order: the most that the version in force or a later
// one without an answer orders of it, for the seller may still accept one that crossed a later version. A cancelled
// order holds nothing.
func (o *Order) Held() (map[string]kernel.Decimal, error) {
	held := map[string]kernel.Decimal{}
	if o.State() == Cancelled {
		return held, nil
	}
	current := o.Current()
	for i := range o.Versions {
		v := &o.Versions[i]
		if v.Content == nil || (v != current && (o.answer(v) != nil || (current != nil && v.Number < current.Number))) {
			continue
		}
		for _, l := range v.Content.Lines {
			q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
			if err != nil {
				return nil, err
			}
			if h, ok := held[l.LineID]; !ok || q.Cmp(h) > 0 {
				held[l.LineID] = q
			}
		}
	}
	return held, nil
}

// MayAnswer returns version n for the seller's answer by by, or refuses it: only the latest version waits, and who
// placed it does not answer it.
func (o *Order) MayAnswer(n int64, by kernel.ActorRef) (*Version, error) {
	v := o.version(n)
	switch {
	case v == nil:
		return nil, refuse("/args/version", "The internal order has no such version")
	case o.State() == Cancelled:
		return nil, refuse("/args/internal_order_id", "The internal order is cancelled")
	case n != o.Latest().Number:
		return nil, refuse("/args/version", "A later version was placed")
	case o.answer(v) != nil:
		return nil, refuse("/args/version", "The version was answered")
	case v.Placed.By == by:
		return nil, kernel.RejectAs(agreement.CodeIndependent, kernel.CategoryInvalid, "/", "Who placed the version does not answer it")
	}
	return v, nil
}

// MayPlace refuses a further version of a cancelled order.
func (o *Order) MayPlace() error {
	if o.State() == Cancelled {
		return refuse("/args/internal_order_id", "The internal order is cancelled")
	}
	return nil
}

// MayCancel refuses by's cancellation for company: the buyer's version that cancels while its last one does, the
// seller's request while its last one waits, and the consent of who asked in the other company.
func (o *Order) MayCancel(company string, by kernel.ActorRef) error {
	last := o.Latest()
	switch asked := o.Asked(); {
	case o.State() == Cancelled:
		return refuse("/args/internal_order_id", "The internal order is cancelled")
	case last.Content == nil && o.answer(last) == nil && company == o.First().Buyer:
		return refuse("/args/internal_order_id", "The cancellation waits for the selling company")
	case last.Content == nil && o.answer(last) == nil:
		return refuse("/args/internal_order_id", "The buying company cancels the order with its latest version: accept or decline it")
	case asked != nil && company == o.First().Seller:
		return refuse("/args/internal_order_id", "The request to cancel waits for the buying company")
	case asked != nil && asked.By == by:
		return kernel.RejectAs(agreement.CodeIndependent, kernel.CategoryInvalid, "/", "Two different people cancel an internal order")
	}
	return nil
}

// Price fills the unit price, the amount and the derivation of each line of c by t, and the total. external returns the
// external price of a line.
func (c *Content) Price(t agreement.Terms, external func(lineID string) agreement.External) error {
	cur, err := c.Currency.Kernel()
	if err != nil {
		return err
	}
	total, err := kernel.NewMoney(cur, 0)
	if err != nil {
		return err
	}
	for i := range c.Lines {
		l := &c.Lines[i]
		price, how, err := t.PriceOf(agreement.Goods{SkuID: l.SkuID, UnitID: l.UnitID, External: external(l.LineID)})
		if err != nil {
			return err
		}
		q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
		if err != nil {
			return err
		}
		m, err := kernel.RoundMoney(cur, q.Mul(price))
		if err != nil {
			return err
		}
		l.UnitPrice, l.AmountMinor, l.Derivation = price.StringFixed(how.Digits), m.MinorString(), how
		if total, err = total.Add(m); err != nil {
			return err
		}
	}
	c.TotalMinor = total.MinorString()
	return nil
}

// Check refuses a content that is not what the agreement's terms give: another price than the rule finds from the
// figures the line states, an amount or a total that is not theirs.
func (c *Content) Check(t agreement.Terms) error {
	want := *c
	want.Lines = slices.Clone(c.Lines)
	if err := want.Price(t, func(id string) agreement.External {
		if e := c.Line(id).Derivation.External; e != nil {
			return *e
		}
		return agreement.External{}
	}); err != nil {
		return err
	}
	for i, l := range c.Lines {
		if w := want.Lines[i]; l.UnitPrice != w.UnitPrice || l.AmountMinor != w.AmountMinor {
			return refuse("/args/version", fmt.Sprintf("Line %s: the agreement gives %s and %s, the version says %s and %s", l.LineID,
				w.UnitPrice, inUnits(c.Currency, w.AmountMinor), l.UnitPrice, inUnits(c.Currency, l.AmountMinor)))
		}
	}
	if want.TotalMinor != c.TotalMinor {
		return refuse("/args/version", "The lines sum to "+inUnits(c.Currency, want.TotalMinor)+", the version says "+inUnits(c.Currency, c.TotalMinor))
	}
	return nil
}

// CodeBelowShipped is QUANTITY_BELOW_SHIPPED of the error catalog.
const CodeBelowShipped = "QUANTITY_BELOW_SHIPPED"

// CheckMoved refuses a version that takes a line below what moved says was shipped or delivered of it. Where that is more
// than the version in force orders — an over shipment within the order's tolerance — the version keeps what is ordered.
// c is nil for a version that cancels, current while none is in force.
func CheckMoved(c, current *Content, moved map[string]kernel.Decimal) error {
	for _, id := range slices.Sorted(maps.Keys(moved)) {
		ordered, err := c.Quantity(id)
		if err != nil {
			return err
		}
		before, err := current.Quantity(id)
		if err != nil {
			return err
		}
		if ordered.Cmp(moved[id]) < 0 && ordered.Cmp(before) < 0 {
			return kernel.RejectAs(CodeBelowShipped, kernel.CategoryInvalid, "/args/internal_order_id",
				fmt.Sprintf("Line %s: %s was shipped or delivered, the version orders %s", id, moved[id], ordered))
		}
	}
	return nil
}

// Quantity returns what c orders of line id, zero when it does not, or when c is nil.
func (c *Content) Quantity(id string) (kernel.Decimal, error) {
	if c == nil || c.Line(id) == nil {
		return kernel.Decimal{}, nil
	}
	return kernel.ParseDecimal(c.Line(id).Quantity, kernel.QuantityFormat)
}

// Line returns the line id, nil when there is none.
func (c *Content) Line(id string) *Line {
	i := slices.IndexFunc(c.Lines, func(l Line) bool { return l.LineID == id })
	if i < 0 {
		return nil
	}
	return &c.Lines[i]
}

// AcceptedAt returns when the first version with lines was accepted, the zero time while none is.
func (o *Order) AcceptedAt() time.Time {
	for i := range o.Versions {
		if a := o.answer(&o.Versions[i]); a != nil && a.Accepted && o.Versions[i].Content != nil {
			return a.At
		}
	}
	return time.Time{}
}
