// Package fxforward holds the rules of a forward exchange contract (tactical model STL-AGG-FxForward, SM-STL-FX-FORWARD;
// STL-INV-026, STL-INV-027; WBS S8-01): the company sells an amount of one currency to a bank for another at a rate fixed
// when they trade, and delivers it, in one part or several, on days of a window.
//
// The terms of a contract never change. A delivery is a fund record of kind fx_conversion that names the contract: at the
// contract's rate, to the last digit, between its currencies and valued on a day of its window. What is left is the
// amount less the deliveries that stand and what was closed out with the bank instead, so a reversed conversion gives its
// amount back. Which orders a contract hedges is a list stated whole, version by version; it changes no figure of the
// orders: an order's result takes the rate its receipts were converted at.
//
// NOT VERIFIED: no bank has confirmed these rules.
package fxforward

import (
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CodeExceeded (409): more than is left of a contract, or more hedged than it sells (error catalog).
const CodeExceeded = "FX_FORWARD_EXCEEDED"

// Codes maps the code to its category.
var Codes = map[string]kernel.Category{CodeExceeded: kernel.CategoryConflict}

// States of a contract on a day, derived (SM-STL-FX-FORWARD): its window has not begun, it can be delivered, its window is
// over with something left, or nothing is left: all delivered, or a part closed out.
const (
	StatePending     = "pending"
	StateDeliverable = "deliverable"
	StateLapsed      = "lapsed"
	StateDelivered   = "delivered"
	StateClosedOut   = "closed_out"
)

// Bank is who bought: the revision of a bank account of the company held there or, without one, the bank's name.
type Bank struct {
	AccountID       string
	AccountRevision int64
	Name            string
}

// Hedge is an order a contract hedges and how much of the sold amount is for it.
type Hedge struct {
	OrderID string
	Amount  kernel.Money
}

// Assignment is one list of the orders a contract hedges: all of them from By.At on. The first comes with the contract.
type Assignment struct {
	Version int
	Orders  []Hedge
	By      fundrecord.Act
}

// CloseOut is what was closed out with the bank instead of being delivered. GainLoss is what the bank settled in the
// bought currency: above zero it paid the company, below zero the company paid.
type CloseOut struct {
	Seq         int
	Amount      kernel.Money
	GainLoss    kernel.Money
	EvidenceIDs []string
	By          fundrecord.Act
}

// Contract is the root of STL-AGG-FxForward. Traded, From and Until are calendar days of Zone. Delivered is what the
// conversions under it that stand sold.
type Contract struct {
	ID             string
	Number         string
	Bank           Bank
	Sold           kernel.Money
	SoldRevision   int64
	Bought         kernel.Currency
	BoughtRevision int64
	Rate           kernel.Decimal // units of Bought for one unit of the sold currency
	Traded         time.Time
	From           time.Time
	Until          time.Time
	Zone           *time.Location
	EvidenceIDs    []string
	Version        int64
	OwnerTeam      string
	Recorded       fundrecord.Act // its actor owns the contract
	Assignments    []Assignment
	CloseOuts      []CloseOut
	Delivered      kernel.Money
}

func reject(code, path, reason string) error { return kernel.RejectAs(code, Codes[code], path, reason) }

func invalid(path, reason string) error {
	return kernel.Reject(kernel.CodeInvalidKnownValue, path, reason)
}

func must(m kernel.Money, err error) kernel.Money {
	if err != nil {
		panic("stl: amounts of a forward exchange contract in one currency: " + err.Error())
	}
	return m
}

// New checks contract c, not recorded yet, and returns it at version 1 with the orders it hedges, if any.
func New(c Contract, orders []Hedge) (*Contract, error) {
	switch {
	case c.Sold.Sign() <= 0:
		return nil, invalid("/args/sold_amount", "The sold amount is above zero")
	case c.Bought == c.Sold.Currency():
		return nil, fundrecord.Reject(fundrecord.CodeFXScopeMismatch, "/args/bought_currency", "A contract sells one currency for another")
	case c.Rate.Sign() <= 0:
		return nil, invalid("/args/rate", "The rate is above zero")
	case c.Traded.After(fundrecord.Day(c.Recorded.At, c.Zone)):
		return nil, invalid("/args/trade_date", "A contract is recorded on the day it was traded or later")
	case c.From.Before(c.Traded):
		return nil, invalid("/args/deliver_from", "A contract is delivered on the day it was traded or later")
	case c.Until.Before(c.From):
		return nil, invalid("/args/deliver_until", "The last day of delivery is not before the first")
	}
	c.Delivered = must(kernel.NewMoney(c.Sold.Currency(), 0))
	return &c, c.Assign(orders, c.Recorded)
}

// Assign states anew which orders the contract hedges, all of them together no more than it sells.
func (c *Contract) Assign(orders []Hedge, by fundrecord.Act) error {
	total := must(kernel.NewMoney(c.Sold.Currency(), 0))
	for i, o := range orders {
		if o.Amount.Sign() <= 0 {
			return invalid("/args/orders/"+strconv.Itoa(i)+"/amount", "The amount for an order is above zero")
		}
		total = must(total.Add(o.Amount))
	}
	if x, _ := total.Cmp(c.Sold); x > 0 {
		return reject(CodeExceeded, "/args/orders", "The orders take "+total.String()+" of a contract for "+c.Sold.String())
	}
	c.Assignments = append(c.Assignments, Assignment{Version: len(c.Assignments) + 1, Orders: orders, By: by})
	c.Version++
	return nil
}

// Changed returns when a list of orders or a close-out last moved the contract.
func (c *Contract) Changed() time.Time {
	at := c.Assignments[len(c.Assignments)-1].By.At
	if n := len(c.CloseOuts); n > 0 && c.CloseOuts[n-1].By.At.After(at) {
		at = c.CloseOuts[n-1].By.At
	}
	return at
}

// Orders are the orders the contract hedges now.
func (c *Contract) Orders() []Hedge { return c.Assignments[len(c.Assignments)-1].Orders }

// ClosedOut is what was closed out with the bank.
func (c *Contract) ClosedOut() kernel.Money {
	total := must(kernel.NewMoney(c.Sold.Currency(), 0))
	for _, o := range c.CloseOuts {
		total = must(total.Add(o.Amount))
	}
	return total
}

// Left is what can still be delivered or closed out.
func (c *Contract) Left() kernel.Money { return must(must(c.Sold.Sub(c.Delivered)).Sub(c.ClosedOut())) }

// Against returns what the contract's rate brings for sold more than rate would: both amounts in the bought currency,
// each rounded HALF_UP once.
func (c *Contract) Against(sold kernel.Money, rate kernel.Decimal) kernel.Money {
	at := func(r kernel.Decimal) kernel.Money { return must(kernel.RoundMoney(c.Bought, sold.Decimal().Mul(r))) }
	return must(at(c.Rate).Sub(at(rate)))
}

// State returns the contract's state at t.
func (c *Contract) State(t time.Time) string {
	day := fundrecord.Day(t, c.Zone)
	switch {
	case c.Left().IsZero() && len(c.CloseOuts) > 0:
		return StateClosedOut
	case c.Left().IsZero():
		return StateDelivered
	case day.Before(c.From):
		return StatePending
	case day.After(c.Until):
		return StateLapsed
	}
	return StateDeliverable
}

// CloseOut closes out amount, everything that is left of the contract, by another person than the one who recorded it.
func (c *Contract) CloseOut(amount, gainLoss kernel.Money, evidenceIDs []string, by fundrecord.Act) error {
	left := c.Left()
	switch {
	case by.By.ID == c.Recorded.By.ID:
		return fundrecord.Reject(fundrecord.CodeIndependentReviewRequired, "/args/forward_id",
			"Who recorded the contract does not close it out")
	case left.IsZero():
		return kernel.Reject(kernel.CodeInvalidState, "/args/forward_id", "Nothing is left of the contract")
	case !amount.Equal(left):
		return invalid("/args/amount", "What is left of the contract is "+left.String()+": all of it is closed out at once")
	}
	c.CloseOuts = append(c.CloseOuts, CloseOut{Seq: len(c.CloseOuts) + 1, Amount: amount, GainLoss: gainLoss, EvidenceIDs: evidenceIDs, By: by})
	c.Version++
	return nil
}

// Deliver checks that a conversion that sells sold for currency into at rate, valued at valued, delivers under the
// contract (STL-INV-026), and counts it. The members of the refusals are those of fund.record.
func (c *Contract) Deliver(sold kernel.Money, into kernel.Currency, rate kernel.Decimal, valued time.Time) error {
	day := fundrecord.Day(valued, c.Zone)
	switch {
	case sold.Currency() != c.Sold.Currency() || into != c.Bought:
		return fundrecord.Reject(fundrecord.CodeFXScopeMismatch, "/args/fx/forward_id", "Contract "+c.ID+" sells "+c.Sold.Currency().Code()+
			" for "+c.Bought.Code())
	case !rate.Equal(c.Rate):
		return invalid("/args/fx/bank_rate", "The rate of contract "+c.ID+" is "+c.Rate.String())
	case day.Before(c.From) || day.After(c.Until):
		return invalid("/args/value_date", "Contract "+c.ID+" is delivered from "+c.From.Format(time.DateOnly)+" to "+
			c.Until.Format(time.DateOnly)+"; the money is valued on "+day.Format(time.DateOnly))
	}
	if x, _ := sold.Cmp(c.Left()); x > 0 {
		return reject(CodeExceeded, "/args/fx/sold_amount", c.Left().String()+" is left of contract "+c.ID)
	}
	c.Delivered = must(c.Delivered.Add(sold))
	return nil
}
