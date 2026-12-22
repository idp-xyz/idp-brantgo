package charge

import (
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// container is a loaded 40HQ of three orders' shipments, each with 100 PCS; its figures do not divide evenly.
func container() Consolidation {
	load := func(order, shipment, volume, gross, cartons string) Load {
		return Load{Shipment: ship(order, shipment), UnitID: "PCS", Figures: map[string]string{MeasureVolume: volume, MeasureGrossWeight: gross,
			MeasureCartons: cartons, MeasurePieces: "100"}}
	}
	return Consolidation{ID: "ccn.1", Version: 4, Container: "40HQ CSQU3054383", LoadedAt: at, Loads: []Load{
		load("order.1", "sh.1", "24", "8000.25", "10"), load("order.2", "sh.2", "22", "9000.5", "11"), load("order.3", "sh.3", "21.5", "7999.25", "12")}}
}

func orderOf(id string) Target { return Target{Kind: TargetOrder, OrderID: id} }

// The bill of a container is split over its shipments by what was measured of each (WBS S7-05 "分摊费用之和与货代账单逐分
// 守恒"; STL-INV-018): 1,234.57 USD by volume, gross weight, cartons and pieces, a credit of the forwarder of 0.10 and
// 100,001 JPY, a currency without minor units. The shares are those the largest remainder gives, computed apart
// from this code, and add up to the bill exactly. The allocation names the consolidation, its version and the
// measure; the lines are the shipments with what was measured of them.
func TestAContainersBillIsSplitByWhatWasMeasured(t *testing.T) {
	jpy, err := kernel.NewCurrency("JPY", 0)
	if err != nil {
		t.Fatal(err)
	}
	k := container()
	for _, x := range []struct {
		amount kernel.Money
		by     string
		basis  string
		want   [3]string
	}{
		{money(usd, 123457), MeasureVolume, BasisVolume, [3]string{"43896", "40238", "39323"}},
		{money(usd, 123457), MeasureGrossWeight, BasisWeight, [3]string{"39507", "44447", "39503"}},
		{money(usd, 123457), MeasureCartons, BasisQuantity, [3]string{"37411", "41152", "44894"}},
		{money(usd, 123457), MeasurePieces, BasisQuantity, [3]string{"41153", "41152", "41152"}},
		{money(usd, -10), MeasureVolume, BasisVolume, [3]string{"-4", "-3", "-3"}},
		{money(usd, -10), MeasureGrossWeight, BasisWeight, [3]string{"-3", "-4", "-3"}},
		{money(jpy, 100001), MeasureVolume, BasisVolume, [3]string{"35556", "32593", "31852"}},
		{money(jpy, -100001), MeasureGrossWeight, BasisWeight, [3]string{"-32001", "-36003", "-31997"}},
	} {
		name := x.amount.MinorString() + " " + x.amount.Currency().Code() + " by " + x.by
		c := record(t, StatusPending, x.amount, orderOf("order.1"), orderOf("order.2"), orderOf("order.3"))
		in, err := c.ByConsolidation(k, x.by)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		in.By = by
		a, err := c.Allocate(in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var sum int64
		for i, l := range a.Lines {
			if load := k.Loads[i]; l.Target != load.Shipment || l.LineID != load.Shipment.ShipmentID || l.Weight.String() != load.Figures[x.by] {
				t.Errorf("%s: line %d is %+v", name, i, l)
			}
			if l.Amount.MinorString() != x.want[i] {
				t.Errorf("%s: %s pays %s, want %s", name, l.LineID, l.Amount.MinorString(), x.want[i])
			}
			sum += l.Amount.Minor().Int64()
		}
		if sum != x.amount.Minor().Int64() || len(a.Lines) != 3 {
			t.Errorf("%s: %d shares add up to %d", name, len(a.Lines), sum)
		}
		if a.Basis != x.basis || a.Measured == nil || *a.Measured != (Measured{ConsolidationID: "ccn.1", Version: 4, Measure: x.by}) {
			t.Errorf("%s: %+v by %s", name, a.Measured, a.Basis)
		}
		if a.DataBasis != "FUL consolidation ccn.1 at version 4: "+x.by+" of each shipment as measured when 40HQ CSQU3054383 was loaded at "+
			"2026-11-12T08:00:00.000000Z" {
			t.Errorf("%s: %s", name, a.DataBasis)
		}
	}
}

// The bill is for the whole container (STL-INV-018): the charge benefits every shipment of it — by itself, through
// its order, or some one way and some the other — and nothing else. A shipment no beneficiary stands for would ride
// free, and a beneficiary that was not in the container would pay nothing: both are refused, naming it.
func TestTheContainersChargeBenefitsWhatWasInIt(t *testing.T) {
	two := container()
	two.Loads[2].Shipment = ship("order.2", "sh.3") // order.2 has two shipments in the container
	for name, x := range map[string]struct {
		k             Consolidation
		beneficiaries []Target
		names         string // "" when it is accepted
	}{
		"its shipments":                         {container(), []Target{ship("order.3", "sh.3"), ship("order.1", "sh.1"), ship("order.2", "sh.2")}, ""},
		"their orders":                          {container(), []Target{orderOf("order.1"), orderOf("order.2"), orderOf("order.3")}, ""},
		"orders and shipments":                  {container(), []Target{orderOf("order.1"), ship("order.2", "sh.2"), orderOf("order.3")}, ""},
		"an order and its own shipment":         {two, []Target{orderOf("order.1"), orderOf("order.2"), ship("order.2", "sh.2")}, ""},
		"an order that shipped twice":           {two, []Target{orderOf("order.1"), orderOf("order.2")}, ""},
		"one of the two shipments of an order":  {two, []Target{orderOf("order.1"), ship("order.2", "sh.2")}, "Shipment sh.3 of order order.2"},
		"an order left out":                     {container(), []Target{orderOf("order.1"), orderOf("order.2")}, "Shipment sh.3 of order order.3"},
		"another order besides":                 {container(), []Target{orderOf("order.1"), orderOf("order.2"), orderOf("order.3"), orderOf("order.4")}, "order order.4"},
		"another shipment of an order it holds": {container(), []Target{orderOf("order.1"), orderOf("order.2"), orderOf("order.3"), ship("order.3", "sh.9")}, "shipment sh.9"},
	} {
		c := record(t, StatusPending, money(usd, 100), x.beneficiaries...)
		in, err := c.ByConsolidation(x.k, MeasureVolume)
		if x.names == "" {
			if err != nil || len(in.Lines) != 3 {
				t.Errorf("%s: %+v %v", name, in.Lines, err)
			}
			continue
		}
		want(t, name, err, kernel.CodeInvalidKnownValue, "/args/consolidation/consolidation_id")
		if rej, _ := kernel.AsRejection(err); !strings.Contains(rej.Fields[0].Reason, x.names+" ") && !strings.Contains(rej.Fields[0].Reason, x.names+",") {
			t.Errorf("%s: %q does not name %s", name, rej.Fields[0].Reason, x.names)
		}
	}
}

// What cannot be split is not: while a review of the consolidation is open, what a shipment of it stands for is in
// question; pieces of several units — in one shipment, or in two — do not compare, though volumes, weights and
// cartons still do.
func TestWhatTheContainerDoesNotSayIsNotSplitBy(t *testing.T) {
	everyone := []Target{orderOf("order.1"), orderOf("order.2"), orderOf("order.3")}
	reviewed := container()
	reviewed.ReviewOpen = true
	_, err := record(t, StatusPending, money(usd, 100), everyone...).ByConsolidation(reviewed, MeasureVolume)
	want(t, "an open review", err, kernel.CodeInvalidState, "/args/consolidation/consolidation_id")

	mixed, sets := container(), container()
	mixed.Loads = slices.Clone(mixed.Loads)
	mixed.Loads[1].UnitID, mixed.Loads[1].Figures[MeasurePieces] = "", ""
	sets.Loads[2].UnitID = "SET"
	for name, k := range map[string]Consolidation{"a shipment in several units": mixed, "a shipment in another unit": sets} {
		for _, measure := range []string{MeasureVolume, MeasureGrossWeight, MeasureCartons} {
			if _, err := record(t, StatusPending, money(usd, 100), everyone...).ByConsolidation(k, measure); err != nil {
				t.Errorf("%s by %s: %v", name, measure, err)
			}
		}
		_, err := record(t, StatusPending, money(usd, 100), everyone...).ByConsolidation(k, MeasurePieces)
		want(t, name, err, kernel.CodeInvalidKnownValue, "/args/consolidation/measure")
	}
}
