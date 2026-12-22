package settlement

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The days past due are days of the company's calendar: what is due today is not past due, and an hour before midnight
// in Shanghai is another day than an hour after it, though both are one day in UTC.
func TestDaysPastDue(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		due, at string
		zone    *time.Location
		want    int
	}{
		{"2026-12-22T00:00:00+08:00", "2026-12-22T23:59:59+08:00", shanghai, 0},
		{"2026-12-22T23:59:59+08:00", "2026-12-22T00:00:00+08:00", shanghai, 0},
		{"2026-12-21T23:30:00+08:00", "2026-12-22T00:30:00+08:00", shanghai, 1},
		{"2026-12-21T23:30:00+08:00", "2026-12-22T00:30:00+08:00", time.UTC, 0},
		{"2026-12-23T00:00:00+08:00", "2026-12-22T23:59:59+08:00", shanghai, -1},
		{"2025-12-22T12:00:00+08:00", "2026-12-22T12:00:00+08:00", shanghai, 365},
		// A day the clocks change is one day.
		{"2026-03-07T12:00:00-05:00", "2026-03-09T00:30:00-04:00", newYork, 2},
		{"2026-10-31T12:00:00-04:00", "2026-11-02T00:30:00-05:00", newYork, 2},
	} {
		if got := DaysPastDue(at(c.due), at(c.at), c.zone); got != c.want {
			t.Errorf("due %s is %d days past due at %s in %s, want %d", c.due, got, c.at, c.zone, c.want)
		}
	}
}

func TestAgingAddsUpExactly(t *testing.T) {
	usd := kernel.MustCurrency("USD", 2)
	a := NewAging(usd)
	open := int64(1)
	for _, days := range []int{-400, 0, 1, 30, 31, 60, 61, 90, 91, 4000} {
		m, err := kernel.NewMoney(usd, open)
		if err != nil {
			t.Fatal(err)
		}
		if err = a.Add(AgingOf(m, days)); err != nil {
			t.Fatal(err)
		}
		open *= 10
	}
	want := []string{"1111111111", "11", "1100", "110000", "11000000", "1100000000", "0", "0"}
	for i, m := range a.amounts() {
		if m.MinorString() != want[i] || m.Currency() != usd {
			t.Errorf("amount %d is %s, want %s", i, m, want[i])
		}
	}
	eur, err := kernel.NewMoney(kernel.MustCurrency("EUR", 2), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Add(AgingOf(eur, 0)); err == nil {
		t.Error("euros were added to dollars")
	}
}
