package settlement

import (
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Aging is what a number of installments still owe by how many calendar days each is past due (DaysPastDue): none, 1 to
// 30, 31 to 60, 61 to 90 or more than 90, which add up to Open; and, beside it, what was received or paid and is applied
// to nothing (Unapplied) and what credit notes still give (Credit).
type Aging struct {
	Open, NotDue, To30, To60, To90, Over90 kernel.Money
	Unapplied, Credit                      kernel.Money
}

func (a *Aging) amounts() []*kernel.Money {
	return []*kernel.Money{&a.Open, &a.NotDue, &a.To30, &a.To60, &a.To90, &a.Over90, &a.Unapplied, &a.Credit}
}

// NewAging is the aging of nothing, in c.
func NewAging(c kernel.Currency) Aging {
	var a Aging
	for _, m := range a.amounts() {
		*m = must(kernel.NewMoney(c, 0))
	}
	return a
}

// AgingOf is the aging of one installment that still owes open, days past due.
func AgingOf(open kernel.Money, days int) Aging {
	a := NewAging(open.Currency())
	a.Open = open
	switch {
	case days <= 0:
		a.NotDue = open
	case days <= 30:
		a.To30 = open
	case days <= 60:
		a.To60 = open
	case days <= 90:
		a.To90 = open
	default:
		a.Over90 = open
	}
	return a
}

// Add counts b with a. They are in one currency.
func (a *Aging) Add(b Aging) error { return AddEach(a.amounts(), b.amounts()) }

// AddEach adds each of amounts to the sum at its place.
func AddEach(sums, amounts []*kernel.Money) error {
	for i, m := range amounts {
		sum, err := sums[i].Add(*m)
		if err != nil {
			return err
		}
		*sums[i] = sum
	}
	return nil
}

// DaysPastDue is by how many days of zone's calendar the day of at follows the day of due: 0 on the day it is due,
// whatever the hour, and below 0 before it.
func DaysPastDue(due, at time.Time, zone *time.Location) int {
	return calendarDay(at.In(zone)) - calendarDay(due.In(zone))
}

func calendarDay(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / (24 * 60 * 60))
}
