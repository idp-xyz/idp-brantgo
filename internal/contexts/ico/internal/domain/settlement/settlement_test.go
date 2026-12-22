package settlement

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	hk = "company.hk"
	cn = "company.cn"
)

var (
	usd = kernelCurrency("USD")
	cny = kernelCurrency("CNY")
	t0  = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
)

func kernelCurrency(code string) kernel.Currency {
	c, err := kernel.NewCurrency(code, 2)
	if err != nil {
		panic(err)
	}
	return c
}

func m(c kernel.Currency, minor int64) kernel.Money {
	v, err := kernel.NewMoney(c, minor)
	if err != nil {
		panic(err)
	}
	return v
}

func dec(s string) kernel.Decimal { return kernel.MustDecimal(s) }

func row(document, shipment, line, quantity string, amount, credited, paid int64) Row {
	return Row{Document: document, ShipmentID: shipment, LineID: line, Quantity: dec(quantity), Amount: m(usd, amount), Credited: m(usd, credited), Paid: m(usd, paid)}
}

func statement(t *testing.T, number int64, rows ...Row) Statement {
	t.Helper()
	s := Statement{Number: number, AsOf: t0, Currency: seal.CurrencyOf(usd)}
	var err error
	if s.Entries, s.Documents, err = Collect(rows); err != nil {
		t.Fatal(err)
	}
	return s
}

func say(t *testing.T, s *Settlement, company, actor, kind string, body any) error {
	t.Helper()
	msg, _, _, err := seal.New(seal.Message{ID: "m", From: company, Kind: kind, By: seal.Actor{Kind: "human", ID: actor}, At: t0}, body)
	if err != nil {
		t.Fatal(err)
	}
	return s.Apply(msg, cn, hk)
}

func stated(t *testing.T, seller, buyer Statement) *Settlement {
	t.Helper()
	s := &Settlement{}
	seller.Seller, buyer.Buyer = &SellerFigures{}, &BuyerFigures{}
	if err := say(t, s, cn, "treasurer.cn", KindStated, seller); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.State(); st != Awaiting {
		t.Fatal(st)
	}
	if err := say(t, s, hk, "treasurer.hk", KindStated, buyer); err != nil {
		t.Fatal(err)
	}
	return s
}

func differences(t *testing.T, s *Settlement) []string {
	t.Helper()
	d, err := s.Differences()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range d {
		out = append(out, fmt.Sprintf("%s %s%s %s/%s %s/%s", x.What, x.Document, x.LineID, x.SellerQuantity, x.BuyerQuantity, x.SellerMinor, x.BuyerMinor))
	}
	return out
}

func refused(t *testing.T, err error, code, path string) {
	t.Helper()
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != code || rej.Fields[0].Path != path {
		t.Fatalf("got %v, want %s at %s", err, code, path)
	}
}

func TestTheStatementsAreComparedByDocumentToTheCent(t *testing.T) {
	seller := []Row{row("SH-1", "ship.1", "L1", "60", 21315, 0, 21315), row("SH-1", "ship.1", "L1", "40", 14210, 0, 14210), row("SH-1", "ship.1", "L2", "33", 11723, 500, 11223)}
	buyer := func() []Row {
		return []Row{row("SH-1", "", "L1", "100", 35525, 0, 35525), row("SH-1", "", "L2", "33", 11723, 500, 11223)}
	}
	if s := stated(t, statement(t, 1, seller...), statement(t, 1, buyer()...)); len(differences(t, s)) != 0 {
		t.Fatal(differences(t, s))
	} else if st, err := s.State(); st != Matched || err != nil {
		t.Fatal(st, err)
	}
	for name, x := range map[string]struct {
		change func(r []Row) []Row
		want   []string
	}{
		"named by the shipment's ID":             {func(r []Row) []Row { r[0].Document, r[1].Document = "ship.1", "ship.1"; return r }, nil},
		"one named by its number, one by its ID": {func(r []Row) []Row { r[0].Document = "ship.1"; return r }, nil},
		"one cent":                               {func(r []Row) []Row { r[0].Amount = m(usd, 35524); return r }, []string{"goods SH-1L1 100/100 35525/35524"}},
		"one piece":                              {func(r []Row) []Row { r[1].Quantity = dec("32"); return r }, []string{"goods SH-1L2 33/32 11723/11723"}},
		"a credit under way":                     {func(r []Row) []Row { r[1].Credited = m(usd, 0); return r }, []string{"credited SH-1 / 500/0"}},
		"money under way":                        {func(r []Row) []Row { r[0].Paid = m(usd, 0); return r }, []string{"paid SH-1 / 46748/11223"}},
		"goods not received":                     {func([]Row) []Row { return nil }, []string{"credited SH-1 / 500/0", "goods SH-1L1 100/0 35525/0", "goods SH-1L2 33/0 11723/0", "paid SH-1 / 46748/0"}},
		"another document":                       {func(r []Row) []Row { return append(r, row("SH-9", "", "L1", "1", 355, 0, 0)) }, []string{"goods SH-9L1 0/1 0/355"}},
	} {
		s := stated(t, statement(t, 1, seller...), statement(t, 1, x.change(buyer())...))
		if got := differences(t, s); !slices.Equal(got, x.want) {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

func TestACompanyStatesItsOwnFiguresInOrder(t *testing.T) {
	s := stated(t, statement(t, 1), statement(t, 1))
	third := statement(t, 3)
	third.Seller = &SellerFigures{}
	refused(t, say(t, s, cn, "x", KindStated, third), kernel.CodeInvalidState, "/args/number")
	second := statement(t, 2)
	second.Buyer = &BuyerFigures{}
	refused(t, say(t, s, cn, "x", KindStated, second), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, say(t, s, "company.x", "x", KindStated, second), kernel.CodeInvalidState, "/args/internal_order_id")
	if err := say(t, s, hk, "x", KindStated, second); err != nil || s.Buyer.Number != 2 {
		t.Fatal(err)
	}
}

func TestADifferenceIsAcceptedByAPersonOfEachCompanyUntilItsDate(t *testing.T) {
	s := stated(t, statement(t, 1, row("SH-1", "ship.1", "L1", "100", 35525, 0, 0)), statement(t, 1))
	d, err := s.Differences()
	if err != nil || len(d) != 1 {
		t.Fatal(d, err)
	}
	human := func(id string) kernel.ActorRef { return kernel.ActorRef{Kind: kernel.ActorHuman, ID: id} }
	accept := func(company, actor string, days int) {
		t.Helper()
		if err := say(t, s, company, actor, KindDifferenceAccepted, Acceptance{Difference: d[0], Reason: "in transit", Until: t0.AddDate(0, 0, days)}); err != nil {
			t.Fatal(err)
		}
	}
	other := d[0]
	other.SellerMinor = "35524"
	refused(t, s.MayAccept(other, cn, human("a"), t0), kernel.CodeInvalidState, "/args/difference")
	if err = s.MayAccept(d[0], cn, human("a"), t0); err != nil {
		t.Fatal(err)
	}
	accept(cn, "a", 20)
	if _, ok := s.AcceptedUntil(d[0], t0); ok {
		t.Fatal("one company accepted for both")
	}
	refused(t, s.MayAccept(d[0], cn, human("b"), t0), kernel.CodeInvalidState, "/args/difference")
	refused(t, s.MayAccept(d[0], hk, human("a"), t0), agreement.CodeIndependent, "/")
	if err = s.MayAccept(d[0], hk, human("b"), t0); err != nil {
		t.Fatal(err)
	}
	accept(hk, "b", 10)
	if until, ok := s.AcceptedUntil(d[0], t0); !ok || !until.Equal(t0.AddDate(0, 0, 10)) {
		t.Fatal(until, ok)
	}
	if _, ok := s.AcceptedUntil(d[0], t0.AddDate(0, 0, 10)); ok {
		t.Fatal("the acceptance outlives its date")
	}
	if st, _ := s.State(); st != Differing {
		t.Fatal("an acceptance changed the comparison")
	}
	// Other figures are another difference.
	next := statement(t, 2, row("SH-1", "", "L1", "99", 35170, 0, 0))
	next.Buyer = &BuyerFigures{}
	if err = say(t, s, hk, "x", KindStated, next); err != nil {
		t.Fatal(err)
	}
	if d, _ = s.Differences(); len(d) != 1 {
		t.Fatal(d)
	}
	if _, ok := s.AcceptedUntil(d[0], t0); ok {
		t.Fatal("the acceptance moved to other figures")
	}
	// One person accepted for both companies at once: that is no acceptance, and another person can make it one.
	s.Acceptances = nil
	accept(cn, "a", 20)
	accept(hk, "a", 20)
	if _, ok := s.AcceptedUntil(d[0], t0); ok {
		t.Fatal("one person accepted for both")
	}
	if err = s.MayAccept(d[0], hk, human("c"), t0); err != nil {
		t.Fatal(err)
	}
}
