package application

import (
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func rejected(err error) string {
	if err == nil {
		return "OK"
	}
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	return "error: " + err.Error()
}

// A generic shipment's packing is refused at the first apparel member it states (unit file point 6).
func TestProfileMismatchNamesTheFirstApparelMember(t *testing.T) {
	plain := []api.Package{{Cartons: 1, Contents: []api.PackageContent{{LineID: "S1", QuantityPerCarton: "1"}}}}
	lot := []api.Package{plain[0], {Cartons: 1, Contents: []api.PackageContent{{LineID: "S1", QuantityPerCarton: "1"}, {LineID: "S2", QuantityPerCarton: "1", DyeLotNo: "LOT-A"}}}}
	rest := []api.Package{plain[0], {Cartons: 1, Remainder: true}}
	for want, c := range map[string]struct {
		a  api.ApparelPacking
		ps []api.Package
	}{
		"/args/assortment":                       {api.ApparelPacking{Assortment: &api.Assortment{}, CartonSpec: &api.CartonSpec{}, ContainerType: api.ContainerLCL}, rest},
		"/args/carton_spec":                      {api.ApparelPacking{CartonSpec: &api.CartonSpec{}, ContainerType: api.ContainerLCL}, plain},
		"/args/container_type":                   {api.ApparelPacking{ContainerType: api.ContainerLCL, ContainerSpecRef: &api.ConfigRef{}}, plain},
		"/args/container_spec_ref":               {api.ApparelPacking{ContainerSpecRef: &api.ConfigRef{}}, plain},
		"/args/packages/1/remainder":             {api.ApparelPacking{}, rest},
		"/args/packages/1/contents/1/dye_lot_no": {api.ApparelPacking{}, lot},
	} {
		if got := rejected(profileMismatch(c.a, c.ps)); got != plugin.CodeDocumentProfileMismatch+" "+want {
			t.Errorf("%s, want DOCUMENT_PROFILE_MISMATCH %s", got, want)
		}
	}
	rej, _ := kernel.AsRejection(profileMismatch(api.ApparelPacking{ContainerType: api.ContainerLCL}, plain))
	if rej.Category != kernel.CategoryInvalid {
		t.Fatalf("DOCUMENT_PROFILE_MISMATCH is 422: %s", rej.Category)
	}
}

// The validator's findings become FUL's refusal (design 5.2 precedence: anything but a pass
// refuses; packing has no approval that waives a finding): the first one, with its code, path and
// message. A code FUL does not declare is an error, never a pass.
func TestRefusalOfPackingFindings(t *testing.T) {
	if err := refusal(nil); err != nil {
		t.Fatal(err)
	}
	pass := plugin.Finding{RuleID: "APP-PACK-00", Verdict: plugin.VerdictPass}
	ratio := plugin.Finding{RuleID: "APP-PACK-02", Verdict: plugin.VerdictReject, Code: shipment.CodePackingRatioMismatch,
		Path: "/args/packages/0/contents", Message: "A full carton holds 12 of RED M, this one 10"}
	full := plugin.Finding{RuleID: "APP-PACK-06", Verdict: plugin.VerdictReject, Code: shipment.CodeContainerCapacityExceeded,
		Path: "/args/container_type", Message: "105.88 %"}
	if err := refusal([]plugin.Finding{pass}); err != nil {
		t.Fatal(err)
	}
	err := refusal([]plugin.Finding{pass, ratio, full})
	rej, _ := kernel.AsRejection(err)
	if rejected(err) != "PACKING_RATIO_MISMATCH /args/packages/0/contents" || rej.Category != kernel.CategoryInvalid ||
		rej.Fields[0].Reason != ratio.Message {
		t.Fatalf("%v", err)
	}
	if got := rejected(refusal([]plugin.Finding{full, ratio})); got != "CONTAINER_CAPACITY_EXCEEDED /args/container_type" {
		t.Fatal(got)
	}
	approval := ratio
	approval.Verdict, approval.Waivable, approval.Path = plugin.VerdictRequiresApproval, true, ""
	if got := rejected(refusal([]plugin.Finding{approval})); got != "PACKING_RATIO_MISMATCH /args/packages" {
		t.Fatal("a finding that requires approval refuses a packing:", got)
	}
	unknown := ratio
	unknown.Code = "SURPRISE"
	if got := rejected(refusal([]plugin.Finding{unknown})); !strings.HasPrefix(got, "error: ") {
		t.Fatal("an undeclared code is an error:", got)
	}
}

// What packing.validate.v1 is given: the shipment's lines with the colour and size read from the
// style, the packages as stated, and the members the record states — nothing it would have to look
// up (ADR-BR-EXT-004).
func TestValidationInput(t *testing.T) {
	d := func(s string) kernel.Decimal { return kernel.MustDecimal(s) }
	gross := d("12.5")
	s := &shipment.Shipment{ID: "shipment.1", DocumentProfile: shipment.ProfileApparel, Lines: []shipment.Line{
		{ID: "S1", SkuID: "sku.red.s", Quantity: d("30")}, {ID: "S2", SkuID: "sku.red.m", Quantity: d("60")}}}
	packages := []shipment.Package{
		{Cartons: 5, Contents: []shipment.Content{{LineID: "S1", PerCarton: d("6"), DyeLot: "LOT-A"}, {LineID: "S2", PerCarton: d("12"), DyeLot: "LOT-A"}}, Gross: &gross},
		{Cartons: 1, Remainder: true, Contents: []shipment.Content{{LineID: "S1", PerCarton: d("0")}}},
	}
	plain := validationInput(shipment.KindPlan, s, packages, nil)
	if plain.Kind != plugin.PackingPlan || plain.Assortment != nil || plain.Carton != nil || plain.Container != nil || len(plain.Lines) != 2 ||
		plain.Lines[0].ColorCode != "" || !plain.Lines[1].Quantity.Equal(d("60")) || len(plain.Packages) != 2 || !plain.Packages[1].Remainder ||
		plain.Packages[0].Contents[1].DyeLotNo != "LOT-A" || plain.Packages[0].GrossWeightKg != &gross || plain.Packages[0].VolumeCbm != nil {
		t.Fatalf("%+v", plain)
	}
	units := d("24")
	a := &shipment.ApparelPacking{
		Assortment: &shipment.Assortment{ItemID: "style.st01", ItemRevision: 1, Mode: shipment.AssortmentRatio, AllowRemainder: true, SameDyeLot: true,
			Sizes: []shipment.SizeUnits{{SizeCode: "S", Units: d("6")}, {SizeCode: "M", Units: d("12")}}, Units: &units},
		Variants:      []shipment.LineVariant{{LineID: "S2", ColorCode: "RED", SizeCode: "M"}, {LineID: "S1", ColorCode: "RED", SizeCode: "S"}},
		Carton:        &shipment.CartonSpec{Length: d("60"), Width: d("40"), Height: d("30"), Net: d("11"), Gross: d("12.5")},
		ContainerType: "40HQ",
		Container:     &shipment.ContainerSpec{ID: "container.40hq", Revision: 1, Type: "40HQ", NetVolume: d("68"), Payload: d("26000")},
	}
	in := validationInput(shipment.KindActual, s, packages, a)
	if in.Kind != plugin.PackingActual || in.Lines[0] != (plugin.PackingLine{LineID: "S1", ColorCode: "RED", SizeCode: "S", Quantity: in.Lines[0].Quantity}) ||
		in.Lines[1].SizeCode != "M" || in.Assortment == nil || in.Assortment.Mode != plugin.AssortmentRatio || !in.Assortment.AllowRemainderCarton ||
		!in.Assortment.SameDyeLotPerCarton || len(in.Assortment.Sizes) != 2 || !in.Assortment.Sizes[1].UnitsPerCarton.Equal(d("12")) ||
		!in.Assortment.UnitsPerCarton.Equal(units) || in.Carton == nil || !in.Carton.HeightCm.Equal(d("30")) || !in.Carton.GrossWeightKg.Equal(gross) ||
		in.Container == nil || in.Container.ContainerType != "40HQ" || !in.Container.NetVolumeCbm.Equal(d("68")) || !in.Container.PayloadKg.Equal(d("26000")) {
		t.Fatalf("%+v", in)
	}
	// The modes and kinds FUL and the platform name are the same words.
	if shipment.AssortmentRatio != plugin.AssortmentRatio || shipment.AssortmentSolid != plugin.AssortmentSolid || api.AssortmentRatio != plugin.AssortmentRatio ||
		api.AssortmentSolid != plugin.AssortmentSolid || shipment.KindPlan != plugin.PackingPlan || shipment.KindActual != plugin.PackingActual ||
		shipment.ProfileApparel != string(plugin.ProfileApparel) || shipment.CodeDocumentProfileMismatch != plugin.CodeDocumentProfileMismatch ||
		api.ContainerLCL != shipment.ContainerLCL {
		t.Fatal("FUL and the plugin platform name a mode, a kind or the profile differently")
	}
}

// The cartons of a confirmed shipment as a costing measures them (apparel design 5.4 point 4): metres
// are the centimetres of the specification exactly, a full carton weighs what the specification says
// though the package was recorded with a rounded weight, a remainder carton what its package says, and
// what one carton holds is stated in the one unit of its lines. Nothing is stated before the
// confirmation, without a specification, or when a dimension would have to be rounded.
func TestCartonMeasurementsAreExact(t *testing.T) {
	d := func(s string) *kernel.Decimal { v := kernel.MustDecimal(s); return &v }
	fixture := func() *shipment.Shipment {
		return &shipment.Shipment{ID: "shipment.1", Status: shipment.StatusConfirmed, Lines: []shipment.Line{{ID: "S1", UnitID: "PCS"}, {ID: "S2", UnitID: "PCS"},
			{ID: "S3", UnitID: "SET"}}, Actual: &shipment.Packing{Seq: 2, Apparel: &shipment.ApparelPacking{Carton: &shipment.CartonSpec{Length: *d("60.5"),
			Width: *d("40"), Height: *d("30.0625"), Net: *d("11.0405"), Gross: *d("12.5")}}, Packages: []shipment.Package{
			{Cartons: 4, CartonFrom: 1, Net: d("11.041"), Gross: d("12.5"), Volume: d("0.072751"), Contents: []shipment.Content{
				{LineID: "S1", PerCarton: *d("8")}, {LineID: "S2", PerCarton: *d("4.5")}}},
			{Cartons: 1, CartonFrom: 5, Net: d("1.9"), Gross: d("3.4"), Volume: d("0.072751"), Remainder: true, Contents: []shipment.Content{
				{LineID: "S1", PerCarton: *d("2")}, {LineID: "S3", PerCarton: *d("1")}}}}}}
	}
	want := []api.CartonMeasurement{
		{PackedCarton: api.PackedCarton{ShipmentID: "shipment.1", PackingVersion: 2, CartonFrom: 1}, Cartons: 4, UnitsPerCarton: "12.5", UnitID: "PCS",
			LengthM: "0.605", WidthM: "0.4", HeightM: "0.300625", NetKG: "11.0405", GrossKG: "12.5"},
		{PackedCarton: api.PackedCarton{ShipmentID: "shipment.1", PackingVersion: 2, CartonFrom: 5}, Cartons: 1, Remainder: true,
			LengthM: "0.605", WidthM: "0.4", HeightM: "0.300625", NetKG: "1.9", GrossKG: "3.4"},
	}
	if got := cartonMeasurements(fixture()); !slices.Equal(got, want) {
		t.Fatalf("measurements\n%+v, want\n%+v", got, want)
	}
	for name, edit := range map[string]func(s *shipment.Shipment){
		"a shipment that may be packed again": func(s *shipment.Shipment) { s.Status = shipment.StatusPrepared },
		"no actual packing":                   func(s *shipment.Shipment) { s.Actual = nil },
		"a generic packing":                   func(s *shipment.Shipment) { s.Actual.Apparel = nil },
		"no carton specification":             func(s *shipment.Shipment) { s.Actual.Apparel.Carton = nil },
		"a height of 0.30062505 m":            func(s *shipment.Shipment) { s.Actual.Apparel.Carton.Height = *d("30.062505") },
	} {
		s := fixture()
		edit(s)
		if got := cartonMeasurements(s); got != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
