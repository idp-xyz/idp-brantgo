package orderresult

import (
	"slices"
	"testing"

	fa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/application"
)

// STL-INV-027: what a forward's deliveries brought an order is the order result's own conversion item when the receipt was
// delivered under it alone — also with an amount that does not divide evenly —, the same rule against a reference rate,
// and split over the deliveries to the cent.
func TestRealisedUnderAForward(t *testing.T) {
	o := Order{ID: "order.sa", Currency: usd, Analysis: &Analysis{Currency: cny, Rate: dec("7")}}
	apps := []fa.Application{usdReceipt("app.1", "fund.1", "", "P1", 33333, ""), usdReceipt("app.2", "fund.1", "", "P2", 66667, ""),
		usdReceipt("app.3", "fund.spot", "", "P2", 10000, "")}
	forward := map[string]FundBasis{"fund.1": {Received: m(usd, 100000),
		Conversions: []FundConversion{conversion("delivery.1", 33333, "7.0123"), conversion("delivery.2", 66667, "7.0123")}}}
	all := map[string]FundBasis{"fund.1": forward["fund.1"],
		"fund.spot": {Received: m(usd, 10000), Conversions: []FundConversion{conversion("spot", 10000, "7.2")}}}

	items := Realised(o, apps, forward)
	if len(items) != 2 {
		t.Fatalf("items %+v", items)
	}
	// USD 333.33 at 7.0123 is CNY 2,337.41 (2337.409959), at 7 CNY 2,333.31.
	is(t, "realised of app.1", items[0].Target, "2337.41 CNY")
	is(t, "difference of app.1", items[0].Difference, "4.10 CNY")
	is(t, "difference of app.2", items[1].Difference, "8.20 CNY")
	in := saInput(t)
	in.Order.Currency, in.Order.Analysis, in.Applications, in.Funds = o.Currency, o.Analysis, apps, all
	f, _ := Compute(in)
	for _, want := range items {
		if !slices.ContainsFunc(f.FX.Items, func(x FXItem) bool {
			return x.ApplicationID == want.ApplicationID && x.Difference.Equal(want.Difference) && x.Target.Equal(want.Target)
		}) {
			t.Errorf("the order result has no item %+v", want)
		}
	}

	reference := o
	reference.Analysis = &Analysis{Currency: cny, Rate: dec("7.05")}
	is(t, "app.1 against 7.05 (2,337.41 - 2,349.98)", Realised(reference, apps, forward)[0].Difference, "-12.57 CNY")

	for i, want := range []map[string]string{{"delivery.1": "1.37", "delivery.2": "2.73"}, {"delivery.1": "2.73", "delivery.2": "5.47"}} {
		total := zero(cny)
		for id, part := range items[i].ByConversion(forward["fund.1"]) {
			if part.Amount() != want[id] {
				t.Errorf("%s of %s: %s, want %s", items[i].ApplicationID, id, part.Amount(), want[id])
			}
			total = add(total, part)
		}
		if !total.Equal(items[i].Difference) {
			t.Errorf("the deliveries of %s share %s of %s", items[i].ApplicationID, total, items[i].Difference)
		}
	}

	sameCurrency := Order{ID: o.ID, Currency: usd}
	if got := Realised(sameCurrency, apps, forward); len(got) != 0 {
		t.Errorf("an order analysed in its own currency realises %+v", got)
	}
}
