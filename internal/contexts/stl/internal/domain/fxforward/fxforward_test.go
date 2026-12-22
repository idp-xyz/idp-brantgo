package fxforward

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	usd = kernel.MustCurrency("USD", 2)
	cny = kernel.MustCurrency("CNY", 2)
)

func money(t *testing.T, c kernel.Currency, s string) kernel.Money {
	t.Helper()
	m, err := kernel.ParseAmount(c, s)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func day(s string) time.Time { return at(s + "T00:00:00Z") }

func by(id, when string) fundrecord.Act {
	return fundrecord.Act{By: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id}, Epoch: 1, At: at(when)}
}

func refused(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func terms(t *testing.T) Contract {
	t.Helper()
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return Contract{ID: "forward.1", Number: "FW-1", Bank: Bank{Name: "中国银行"}, Sold: money(t, usd, "100000.00"), Bought: cny,
		Rate: kernel.MustDecimal("7.0123"), Traded: day("2026-10-08"), From: day("2026-12-01"), Until: day("2026-12-31"), Zone: shanghai,
		Recorded: by("treasury.1", "2026-10-08T03:00:00Z")}
}

func contract(t *testing.T) *Contract {
	t.Helper()
	c, err := New(terms(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNew(t *testing.T) {
	c := contract(t)
	if c.Version != 1 || len(c.Orders()) != 0 || c.Left().Amount() != "100000.00" {
		t.Fatalf("%+v", c)
	}
	for name, x := range map[string]struct {
		change func(*Contract)
		want   string
	}{
		"nothing sold":              {func(c *Contract) { c.Sold = money(t, usd, "0") }, "INVALID_KNOWN_VALUE /args/sold_amount"},
		"one currency":              {func(c *Contract) { c.Bought = usd }, "FX_SCOPE_MISMATCH /args/bought_currency"},
		"no rate":                   {func(c *Contract) { c.Rate = kernel.DecimalFromInt(0) }, "INVALID_KNOWN_VALUE /args/rate"},
		"traded tomorrow":           {func(c *Contract) { c.Traded = day("2026-10-09") }, "INVALID_KNOWN_VALUE /args/trade_date"},
		"delivered before traded":   {func(c *Contract) { c.From = day("2026-10-07") }, "INVALID_KNOWN_VALUE /args/deliver_from"},
		"window ends before starts": {func(c *Contract) { c.Until = day("2026-11-30") }, "INVALID_KNOWN_VALUE /args/deliver_until"},
	} {
		c := terms(t)
		x.change(&c)
		if _, err := New(c, nil); refused(err) != x.want {
			t.Errorf("%s: %s, want %s", name, refused(err), x.want)
		}
	}
	c1 := terms(t)
	c1.From, c1.Until = day("2026-10-08"), day("2026-10-08")
	if _, err := New(c1, nil); err != nil {
		t.Errorf("a one-day window on the day it was traded: %v", err)
	}
}

// STL-INV-026: a delivery is at the contract's rate to the last digit, between its currencies, on a day of its window in
// the company's time zone, and takes no more than is left; the last part is exactly what is left.
func TestDeliver(t *testing.T) {
	c := contract(t)
	rate := c.Rate
	for name, x := range map[string]struct {
		sold   kernel.Money
		into   kernel.Currency
		rate   kernel.Decimal
		valued string
		want   string
	}{
		"the last digit of the rate":  {money(t, usd, "1"), cny, kernel.MustDecimal("7.0124"), "2026-12-10T04:00:00Z", "INVALID_KNOWN_VALUE /args/fx/bank_rate"},
		"a digit beyond the rate":     {money(t, usd, "1"), cny, kernel.MustDecimal("7.0123000001"), "2026-12-10T04:00:00Z", "INVALID_KNOWN_VALUE /args/fx/bank_rate"},
		"the day before the window":   {money(t, usd, "1"), cny, rate, "2026-11-30T15:59:59Z", "INVALID_KNOWN_VALUE /args/value_date"},
		"the day after the window":    {money(t, usd, "1"), cny, rate, "2026-12-31T16:00:00Z", "INVALID_KNOWN_VALUE /args/value_date"},
		"another sold currency":       {money(t, cny, "1"), cny, rate, "2026-12-10T04:00:00Z", "FX_SCOPE_MISMATCH /args/fx/forward_id"},
		"another bought currency":     {money(t, usd, "1"), kernel.MustCurrency("EUR", 2), rate, "2026-12-10T04:00:00Z", "FX_SCOPE_MISMATCH /args/fx/forward_id"},
		"a cent more than it is for":  {money(t, usd, "100000.01"), cny, rate, "2026-12-10T04:00:00Z", "FX_FORWARD_EXCEEDED /args/fx/sold_amount"},
		"the first instant of it all": {money(t, usd, "33333.33"), cny, kernel.MustDecimal("7.01230000"), "2026-11-30T16:00:00Z", ""},
	} {
		if got := refused(c.Deliver(x.sold, x.into, x.rate, at(x.valued))); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
	if c.Left().Amount() != "66666.67" || c.State(at("2026-12-10T00:00:00Z")) != StateDeliverable {
		t.Fatalf("left %s, %s", c.Left(), c.State(at("2026-12-10T00:00:00Z")))
	}
	if err := c.Deliver(money(t, usd, "66666.67"), cny, rate, at("2026-12-31T15:59:59Z")); err != nil {
		t.Fatal(err)
	}
	if got := refused(c.Deliver(money(t, usd, "0.01"), cny, rate, at("2026-12-20T00:00:00Z"))); got != "FX_FORWARD_EXCEEDED /args/fx/sold_amount" {
		t.Errorf("a third delivery: %s", got)
	}
	if c.State(at("2026-12-10T00:00:00Z")) != StateDelivered || c.Version != 1 {
		t.Fatalf("%s, version %d: a delivery is a fact of the fund record", c.State(at("2026-12-10T00:00:00Z")), c.Version)
	}
}

// SM-STL-FX-FORWARD: what is left when the window is over is closed out, all of it, by another person.
func TestCloseOut(t *testing.T) {
	c := contract(t)
	if err := c.Deliver(money(t, usd, "60000.00"), cny, c.Rate, at("2026-12-10T04:00:00Z")); err != nil {
		t.Fatal(err)
	}
	for when, want := range map[string]string{"2026-11-30T15:59:59Z": StatePending, "2026-11-30T16:00:00Z": StateDeliverable,
		"2026-12-31T15:59:59Z": StateDeliverable, "2026-12-31T16:00:00Z": StateLapsed} {
		if got := c.State(at(when)); got != want {
			t.Errorf("at %s: %s, want %s", when, got, want)
		}
	}
	loss := money(t, cny, "120.00").Neg()
	if got := refused(c.CloseOut(money(t, usd, "40000.00"), loss, nil, by("treasury.1", "2027-01-04T00:00:00Z"))); got != "INDEPENDENT_REVIEW_REQUIRED /args/forward_id" {
		t.Error(got)
	}
	for _, part := range []string{"39999.99", "40000.01"} {
		if got := refused(c.CloseOut(money(t, usd, part), loss, nil, by("treasury.2", "2027-01-04T00:00:00Z"))); got != "INVALID_KNOWN_VALUE /args/amount" {
			t.Errorf("%s: %s", part, got)
		}
	}
	if err := c.CloseOut(money(t, usd, "40000.00"), loss, []string{"advice"}, by("treasury.2", "2027-01-04T00:00:00Z")); err != nil {
		t.Fatal(err)
	}
	if c.State(at("2027-01-05T00:00:00Z")) != StateClosedOut || !c.Left().IsZero() || c.ClosedOut().Amount() != "40000.00" || c.Version != 2 ||
		c.CloseOuts[0].Seq != 1 || !c.Changed().Equal(at("2027-01-04T00:00:00Z")) {
		t.Fatalf("%+v", c)
	}
	if got := refused(c.CloseOut(money(t, usd, "0"), loss, nil, by("treasury.2", "2027-01-04T00:00:00Z"))); got != "INVALID_STATE /args/forward_id" {
		t.Error(got)
	}
}

// STL-INV-027: against a reference rate, each value is rounded for itself: 33333.33 at 7.0123 is 233743.30(9959), at
// 7.0000 it is 233333.31.
func TestAgainst(t *testing.T) {
	c := contract(t)
	if got := c.Against(money(t, usd, "33333.33"), kernel.MustDecimal("7.0000")); got.Amount() != "410.00" || got.Currency() != cny {
		t.Errorf("%s", got)
	}
	if got := c.Against(money(t, usd, "33333.33"), kernel.MustDecimal("7.0200")); got.Sign() >= 0 {
		t.Errorf("a better reference rate: %s", got)
	}
}

// A list of hedged orders is stated whole and takes no more than the contract sells.
func TestAssign(t *testing.T) {
	c := contract(t)
	act := by("treasury.1", "2026-10-09T00:00:00Z")
	if err := c.Assign([]Hedge{{OrderID: "order.1", Amount: money(t, usd, "60000.00")}, {OrderID: "order.2", Amount: money(t, usd, "40000.00")}}, act); err != nil {
		t.Fatal(err)
	}
	if got := refused(c.Assign([]Hedge{{OrderID: "order.1", Amount: money(t, usd, "60000.00")}, {OrderID: "order.2", Amount: money(t, usd, "40000.01")}}, act)); got != "FX_FORWARD_EXCEEDED /args/orders" {
		t.Error(got)
	}
	if got := refused(c.Assign([]Hedge{{OrderID: "order.1", Amount: money(t, usd, "1.00")}, {OrderID: "order.2", Amount: money(t, usd, "0")}}, act)); got != "INVALID_KNOWN_VALUE /args/orders/1/amount" {
		t.Error(got)
	}
	if len(c.Orders()) != 2 || c.Version != 2 || !c.Changed().Equal(act.At) {
		t.Fatalf("%+v", c)
	}
	if err := c.Assign(nil, act); err != nil || len(c.Orders()) != 0 || c.Version != 3 || c.Assignments[2].Version != 3 {
		t.Fatalf("%v %+v", err, c)
	}
}
