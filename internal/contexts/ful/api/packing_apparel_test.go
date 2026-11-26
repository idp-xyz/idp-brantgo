package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func apparelPlan() PlanPacking {
	return PlanPacking{IdempotencyKey: "k", ShipmentID: "shipment.1", ExpectedVersion: 1,
		Packages: []Package{
			{Cartons: 5, Contents: []PackageContent{{LineID: "S1", QuantityPerCarton: "6", DyeLotNo: "LOT-A"}, {LineID: "S2", QuantityPerCarton: "12", DyeLotNo: "LOT-A"}}},
			{Cartons: 1, Remainder: true, Contents: []PackageContent{{LineID: "S1", QuantityPerCarton: "3"}}},
		},
		Assortment: &Assortment{ItemID: "style.st01", Mode: AssortmentRatio, AllowRemainderCarton: true,
			Sizes: []AssortmentSize{{SizeCode: "S", UnitsPerCarton: "6"}, {SizeCode: "M", UnitsPerCarton: "12"}}},
		CartonSpec:       &CartonSpec{LengthCm: "60", WidthCm: "40", HeightCm: "30", NetWeightKg: "11", GrossWeightKg: "12.5"},
		ContainerType:    Container40HQ,
		ContainerSpecRef: &ConfigRef{Kind: KindContainerSpec, ID: "container.40hq", Revision: 1}}
}

// clearLots removes every dye lot the plan states.
func clearLots(c *PlanPacking) {
	for i := range c.Packages {
		for j := range c.Packages[i].Contents {
			c.Packages[i].Contents[j].DyeLotNo = ""
		}
	}
}

// The closed contract of the apparel members of packing.plan and packing.record_actual (apparel
// design 5.4; unit file point 6): the assortment rule, the carton specification with gross not below
// net, and the container type with the POL container_spec revision of a full container.
func TestApparelPackingContract(t *testing.T) {
	for _, c := range []struct {
		edit func(*PlanPacking)
		want string
	}{
		{func(*PlanPacking) {}, "OK"},
		{func(c *PlanPacking) { c.Assortment, c.Packages[1].Remainder = nil, false; clearLots(c) }, "OK"},
		// A dye lot stands on an assortment (design 5.4), as a remainder carton does.
		{func(c *PlanPacking) { c.Assortment, c.Packages[1].Remainder = nil, false }, "SCHEMA_INVALID /args/packages/0/contents/0/dye_lot_no"},
		{func(c *PlanPacking) {
			c.Assortment, c.CartonSpec, c.ContainerType, c.ContainerSpecRef, c.Packages[1].Remainder = nil, nil, "", nil, false
		},
			"SCHEMA_INVALID /args/packages/0/contents/0/dye_lot_no"},
		{func(c *PlanPacking) { c.CartonSpec, c.ContainerType, c.ContainerSpecRef = nil, "", nil }, "OK"},
		{func(c *PlanPacking) { c.ContainerType, c.ContainerSpecRef = ContainerLCL, nil }, "OK"},
		{func(c *PlanPacking) { c.ContainerType, c.ContainerSpecRef, c.CartonSpec = ContainerLCL, nil, nil }, "OK"},
		{func(c *PlanPacking) {
			c.Assortment = &Assortment{ItemID: "style.st01", Mode: AssortmentSolid, UnitsPerCarton: "12"}
			c.Packages[1].Remainder = false
		}, "OK"},
		{func(c *PlanPacking) { c.Assortment.ItemID = "" }, "SCHEMA_INVALID /args/assortment/item_id"},
		{func(c *PlanPacking) { c.Assortment.Mode = "mixed" }, "SCHEMA_INVALID /args/assortment/mode"},
		{func(c *PlanPacking) { c.Assortment.Sizes = nil }, "SCHEMA_INVALID /args/assortment/sizes"},
		{func(c *PlanPacking) { c.Assortment.Sizes = make([]AssortmentSize, MaxAssortmentSizes+1) }, "SCHEMA_INVALID /args/assortment/sizes"},
		{func(c *PlanPacking) { c.Assortment.UnitsPerCarton = "24" }, "SCHEMA_INVALID /args/assortment/units_per_carton"},
		{func(c *PlanPacking) { c.Assortment.Sizes[1].SizeCode = "S" }, "SCHEMA_INVALID /args/assortment/sizes/1/size_code"},
		{func(c *PlanPacking) { c.Assortment.Sizes[0].SizeCode = "S M" }, "SCHEMA_INVALID /args/assortment/sizes/0/size_code"},
		{func(c *PlanPacking) { c.Assortment.Sizes[1].UnitsPerCarton = "0" }, "SCHEMA_INVALID /args/assortment/sizes/1/units_per_carton"},
		{func(c *PlanPacking) { c.Assortment.Sizes[1].UnitsPerCarton = "1.5e1" }, "SCHEMA_INVALID /args/assortment/sizes/1/units_per_carton"},
		{func(c *PlanPacking) { c.Assortment.Mode = AssortmentSolid }, "SCHEMA_INVALID /args/assortment/sizes"},
		{func(c *PlanPacking) { c.Assortment.Mode, c.Assortment.Sizes = AssortmentSolid, nil }, "SCHEMA_INVALID /args/assortment/units_per_carton"},
		{func(c *PlanPacking) { c.Assortment = nil; clearLots(c) }, "SCHEMA_INVALID /args/packages/1/remainder"},
		// One dye lot format in FUL and QLT: what a mill writes, without white space at either end.
		{func(c *PlanPacking) { c.Packages[0].Contents[1].DyeLotNo = "LOT 42/A" }, "OK"},
		{func(c *PlanPacking) { c.Packages[0].Contents[1].DyeLotNo = " lot a" }, "SCHEMA_INVALID /args/packages/0/contents/1/dye_lot_no"},
		{func(c *PlanPacking) { c.Packages[0].Contents[1].DyeLotNo = "lot\ta" }, "SCHEMA_INVALID /args/packages/0/contents/1/dye_lot_no"},
		{func(c *PlanPacking) { c.Packages[0].Contents[1].DyeLotNo = strings.Repeat("x", MaxDyeLotNo+1) },
			"SCHEMA_INVALID /args/packages/0/contents/1/dye_lot_no"},
		{func(c *PlanPacking) { c.CartonSpec.LengthCm = "" }, "SCHEMA_INVALID /args/carton_spec/length_cm"},
		{func(c *PlanPacking) { c.CartonSpec.WidthCm = "0" }, "SCHEMA_INVALID /args/carton_spec/width_cm"},
		{func(c *PlanPacking) { c.CartonSpec.HeightCm = "30.0000001" }, "SCHEMA_INVALID /args/carton_spec/height_cm"},
		{func(c *PlanPacking) { c.CartonSpec.NetWeightKg = "-1" }, "SCHEMA_INVALID /args/carton_spec/net_weight_kg"},
		{func(c *PlanPacking) { c.CartonSpec.GrossWeightKg = "12,5" }, "SCHEMA_INVALID /args/carton_spec/gross_weight_kg"},
		{func(c *PlanPacking) { c.CartonSpec.GrossWeightKg = "10.999999" }, "INVALID_KNOWN_VALUE /args/carton_spec/net_weight_kg"},
		{func(c *PlanPacking) { c.CartonSpec.GrossWeightKg = "11" }, "OK"},
		{func(c *PlanPacking) { c.ContainerType = "45HQ" }, "SCHEMA_INVALID /args/container_type"},
		{func(c *PlanPacking) { c.ContainerType = "40hq" }, "SCHEMA_INVALID /args/container_type"},
		{func(c *PlanPacking) { c.CartonSpec = nil }, "SCHEMA_INVALID /args/carton_spec"},
		{func(c *PlanPacking) { c.ContainerSpecRef = nil }, "SCHEMA_INVALID /args/container_spec_ref"},
		{func(c *PlanPacking) { c.ContainerSpecRef.Kind = "credit_policy" }, "SCHEMA_INVALID /args/container_spec_ref/kind"},
		{func(c *PlanPacking) { c.ContainerSpecRef.Revision = 0 }, "SCHEMA_INVALID /args/container_spec_ref/revision"},
		{func(c *PlanPacking) { c.ContainerType = ContainerLCL }, "SCHEMA_INVALID /args/container_spec_ref"},
		{func(c *PlanPacking) { c.ContainerType = "" }, "SCHEMA_INVALID /args/container_spec_ref"},
	} {
		cmd := apparelPlan()
		c.edit(&cmd)
		if got := outcome(cmd.Validate()); got != c.want {
			t.Errorf("%s: got %s", c.want, got)
		}
		// packing.record_actual takes the same members; its packages state numbers, weights and volume.
		rec := apparelPlan()
		c.edit(&rec)
		actual := RecordPacking(rec)
		for i := range actual.Packages {
			actual.Packages[i].CartonFrom, actual.Packages[i].GrossWeightKg, actual.Packages[i].NetWeightKg, actual.Packages[i].VolumeCbm =
				int64(1+i*10), "12.5", "11", "0.072"
		}
		if got := outcome(actual.Validate()); got != c.want {
			t.Errorf("record_actual %s: got %s", c.want, got)
		}
	}
	for kind, full := range map[string]bool{Container20GP: true, Container40GP: true, Container40HQ: true, ContainerLCL: false, "": false} {
		if FullContainer(kind) != full {
			t.Errorf("FullContainer(%q)", kind)
		}
	}
}

// "Generic documents behave exactly as before": a packing command without apparel members encodes to
// the bytes it had before the members existed, so its request hash and a stored request's replay do
// not change; a command that states them encodes them.
func TestApparelPackingMembersLeaveAGenericRequestAsItWas(t *testing.T) {
	plan := PlanPacking{ShipmentID: "shipment.1", Packages: []Package{{Cartons: 5, Contents: []PackageContent{{LineID: "S1", QuantityPerCarton: "10"}}}},
		EvidenceIDs: []string{"packing.list"}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	const before = `{"IdempotencyKey":"","ShipmentID":"shipment.1","ExpectedVersion":0,"Packages":[{"Cartons":5,"CartonFrom":0,` +
		`"Contents":[{"LineID":"S1","QuantityPerCarton":"10"}],"GrossWeightKg":"","NetWeightKg":"","VolumeCbm":""}],"EvidenceIDs":["packing.list"]}`
	if string(raw) != before {
		t.Fatalf("a generic packing.plan encodes as\n%s\nbefore S7-03 it was\n%s", raw, before)
	}
	if raw, err = json.Marshal(RecordPacking(plan)); err != nil || string(raw) != before {
		t.Fatalf("a generic packing.record_actual encodes as %s (%v)", raw, err)
	}
	if (ApparelPacking{}).Stated(plan.Packages) {
		t.Fatal("a generic command states no apparel member")
	}
	stated := apparelPlan()
	if raw, err = json.Marshal(stated); err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err = json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	for _, member := range []string{"Assortment", "CartonSpec", "ContainerType", "ContainerSpecRef"} {
		if _, ok := back[member]; !ok {
			t.Errorf("the request hash of an apparel command covers %s: %s", member, raw)
		}
	}
	for name, a := range map[string]struct {
		members ApparelPacking
		ps      []Package
	}{
		"an assortment":      {ApparelPacking{Assortment: stated.Assortment}, plan.Packages},
		"a carton":           {ApparelPacking{CartonSpec: stated.CartonSpec}, plan.Packages},
		"a container type":   {ApparelPacking{ContainerType: ContainerLCL}, plan.Packages},
		"a container spec":   {ApparelPacking{ContainerSpecRef: stated.ContainerSpecRef}, plan.Packages},
		"a remainder carton": {ApparelPacking{}, []Package{{Cartons: 1, Remainder: true}}},
		"a dye lot":          {ApparelPacking{}, []Package{{Cartons: 1, Contents: []PackageContent{{LineID: "S1", QuantityPerCarton: "1", DyeLotNo: "LOT-A"}}}}},
	} {
		if !a.members.Stated(a.ps) {
			t.Errorf("%s is an apparel member", name)
		}
	}
}
