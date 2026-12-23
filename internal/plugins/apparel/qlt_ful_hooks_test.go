package apparel

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ---- packing.validate.v1 (FUL) ----

func dec(s string) kernel.Decimal { return kernel.MustDecimal(s) }

func decp(s string) *kernel.Decimal {
	if s == "" {
		return nil
	}
	d := dec(s)
	return &d
}

// packLine is "line colour size quantity".
func packLines(specs ...string) []plugin.PackingLine {
	var out []plugin.PackingLine
	for _, s := range specs {
		f := strings.Fields(s)
		out = append(out, plugin.PackingLine{LineID: f[0], ColorCode: f[1], SizeCode: f[2], Quantity: dec(f[3])})
	}
	return out
}

// pack is a package of cartons cartons holding contents "line=quantity[@lot]", space separated.
func pack(cartons int64, contents string) plugin.PackingPackage {
	p := plugin.PackingPackage{Cartons: cartons}
	for _, c := range strings.Fields(contents) {
		line, q, _ := strings.Cut(c, "=")
		q, lot, _ := strings.Cut(q, "@")
		p.Contents = append(p.Contents, plugin.PackingContent{LineID: line, QuantityPerCarton: dec(q), DyeLotNo: lot})
	}
	return p
}

func remainder(contents string) plugin.PackingPackage {
	p := pack(1, contents)
	p.Remainder = true
	return p
}

func measured(p plugin.PackingPackage, gross, net, volume string) plugin.PackingPackage {
	p.GrossWeightKg, p.NetWeightKg, p.VolumeCbm = decp(gross), decp(net), decp(volume)
	return p
}

// ratio is the assortment "S=6 M=12 L=6".
func ratio(spec string, allowRemainder bool) *plugin.PackingAssortment {
	a := &plugin.PackingAssortment{Mode: plugin.AssortmentRatio, AllowRemainderCarton: allowRemainder}
	for _, s := range strings.Fields(spec) {
		size, units, _ := strings.Cut(s, "=")
		a.Sizes = append(a.Sizes, plugin.PackingSizeUnits{SizeCode: size, UnitsPerCarton: dec(units)})
	}
	return a
}

// findings renders the findings as "RULE CODE path" lines.
func findings(t *testing.T, in plugin.PackingValidationInput) []string {
	t.Helper()
	if in.Kind == "" {
		in.Kind = plugin.PackingActual
	}
	got, err := NewPackingValidator().ValidatePacking(in)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	out := []string{}
	for _, f := range got {
		if f.Verdict != plugin.VerdictReject || f.Message == "" || f.Waivable {
			t.Errorf("a packing finding is a rejection with a message, never waivable: %+v", f)
		}
		out = append(out, f.RuleID+" "+f.Code+" "+f.Path)
	}
	return out
}

func wantFindings(t *testing.T, name string, in plugin.PackingValidationInput, want ...string) {
	t.Helper()
	got := findings(t, in)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got %q\nwant %q", name, got, want)
	}
}

// The validator is the apparel plugin's packing.validate.v1 (design 2.2).
func TestPackingValidatorIdentity(t *testing.T) {
	v := NewPackingValidator()
	if v.PluginID() != plugin.ApparelPluginID || v.DocumentProfile() != plugin.ProfileApparel {
		t.Fatalf("%s %s", v.PluginID(), v.DocumentProfile())
	}
}

// Design 5.4 check 1 and APP-T10 (packing half): a size ratio S:M:L = 1:2:1 at 24 pieces per carton
// is 6, 12 and 6. Cartons that follow it and account for every piece pass; a carton that breaks the
// ratio and cartons that do not add up to the pieces shipped are PACKING_RATIO_MISMATCH.
func TestPackingRatioAndPieceConservation(t *testing.T) {
	red := packLines("S1 RED S 30", "S2 RED M 60", "S3 RED L 30")
	rule := ratio("S=6 M=12 L=6", false)
	wantFindings(t, "five full cartons", plugin.PackingValidationInput{Lines: red, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(5, "S1=6 S2=12 S3=6")}})
	wantFindings(t, "two packages of full cartons", plugin.PackingValidationInput{Kind: plugin.PackingPlan, Lines: red, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(2, "S1=6 S2=12 S3=6"), pack(3, "S3=6 S1=6 S2=12")}})
	// Two colours in one order: each carton holds one colour's set, or the two colours share the
	// units of every size. A carton holds the 24 pieces the rule states whatever its colours: a set
	// of each colour in one carton is 48, twice the rule, and is refused size by size.
	both := packLines("S1 RED S 12", "S2 RED M 24", "S3 RED L 12", "S4 BLUE S 12", "S5 BLUE M 24", "S6 BLUE L 12")
	wantFindings(t, "a carton per colour", plugin.PackingValidationInput{Lines: both, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(2, "S1=6 S2=12 S3=6"), pack(2, "S4=6 S5=12 S6=6")}})
	wantFindings(t, "two colours sharing a carton", plugin.PackingValidationInput{Lines: both, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(4, "S1=3 S2=6 S3=3 S4=3 S5=6 S6=3")}})
	wantFindings(t, "a set of each colour in one carton", plugin.PackingValidationInput{Lines: both, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(2, "S1=6 S2=12 S3=6 S4=6 S5=12 S6=6")}},
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents", "APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents",
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents")

	// The pieces add up, the ratio is broken: 7 S and 5 L in a carton.
	wantFindings(t, "a carton that breaks the ratio", plugin.PackingValidationInput{Lines: packLines("S1 RED S 35", "S2 RED M 60", "S3 RED L 25"),
		Assortment: rule, Packages: []plugin.PackingPackage{pack(5, "S1=7 S2=12 S3=5")}},
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents", "APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents")
	// A carton without one of the sizes, and a size the ratio does not name.
	wantFindings(t, "a missing size", plugin.PackingValidationInput{Lines: packLines("S1 RED S 30", "S2 RED M 60"),
		Assortment: rule, Packages: []plugin.PackingPackage{pack(5, "S1=6 S2=12")}},
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents")
	wantFindings(t, "a size outside the ratio", plugin.PackingValidationInput{
		Lines: packLines("S1 RED S 30", "S2 RED M 60", "S3 RED L 30", "S4 RED XL 5"), Assortment: rule,
		Packages: []plugin.PackingPackage{pack(5, "S1=6 S2=12 S3=6 S4=1")}},
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents")
	// The ratio holds, the pieces do not add up: four cartons for 120 pieces.
	wantFindings(t, "pieces not conserved", plugin.PackingValidationInput{Lines: red, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(4, "S1=6 S2=12 S3=6")}},
		"APP-PACK-01 PACKING_RATIO_MISMATCH /args/packages", "APP-PACK-01 PACKING_RATIO_MISMATCH /args/packages",
		"APP-PACK-01 PACKING_RATIO_MISMATCH /args/packages")
	// Without an assortment only the pieces are counted.
	wantFindings(t, "no assortment", plugin.PackingValidationInput{Lines: packLines("S1 - - 50"),
		Packages: []plugin.PackingPackage{pack(5, "S1=10")}})
	wantFindings(t, "no assortment, short", plugin.PackingValidationInput{Lines: packLines("S1 - - 50"),
		Packages: []plugin.PackingPackage{pack(4, "S1=12")}}, "APP-PACK-01 PACKING_RATIO_MISMATCH /args/packages")
	// A line the style's matrix does not hold has no colour or size: nothing can be judged.
	orphan := packLines("S1 RED S 6", "S2 RED M 12", "S3 RED L 6")
	orphan[2].ColorCode, orphan[2].SizeCode = "", ""
	wantFindings(t, "a line outside the style", plugin.PackingValidationInput{Lines: orphan, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(1, "S1=6 S2=12 S3=6")}}, "APP-PACK-02 PACKING_RATIO_MISMATCH /args/assortment/item_id")
}

// Design 5.4 and APP-D04: a remainder carton is declared and allowed by the rule, one carton at a
// time, and the remainder cartons together hold less than a full carton; undeclared, the cartons
// follow the ratio strictly.
func TestPackingRemainderCarton(t *testing.T) {
	lines := packLines("S1 RED S 33", "S2 RED M 62", "S3 RED L 31")
	full := pack(5, "S1=6 S2=12 S3=6")
	wantFindings(t, "a declared remainder", plugin.PackingValidationInput{Lines: lines, Assortment: ratio("S=6 M=12 L=6", true),
		Packages: []plugin.PackingPackage{full, remainder("S1=3 S2=2 S3=1")}})
	wantFindings(t, "a remainder the rule does not allow", plugin.PackingValidationInput{Lines: lines, Assortment: ratio("S=6 M=12 L=6", false),
		Packages: []plugin.PackingPackage{full, remainder("S1=3 S2=2 S3=1")}},
		"APP-PACK-03 PACKING_RATIO_MISMATCH /args/packages/1/remainder")
	wantFindings(t, "an undeclared remainder", plugin.PackingValidationInput{Lines: lines, Assortment: ratio("S=6 M=12 L=6", true),
		Packages: []plugin.PackingPackage{full, pack(1, "S1=3 S2=2 S3=1")}},
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/1/contents", "APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/1/contents",
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/1/contents")
	two := remainder("S1=3 S2=2 S3=1")
	two.Cartons = 2
	wantFindings(t, "two remainder cartons as one package", plugin.PackingValidationInput{
		Lines: packLines("S1 RED S 36", "S2 RED M 64", "S3 RED L 32"), Assortment: ratio("S=6 M=12 L=6", true),
		Packages: []plugin.PackingPackage{full, two}}, "APP-PACK-03 PACKING_RATIO_MISMATCH /args/packages/1/cartons")
	wantFindings(t, "a remainder that is a full carton", plugin.PackingValidationInput{
		Lines: packLines("S1 RED S 36", "S2 RED M 72", "S3 RED L 36"), Assortment: ratio("S=6 M=12 L=6", true),
		Packages: []plugin.PackingPackage{full, remainder("S1=6 S2=12 S3=6")}}, "APP-PACK-03 PACKING_RATIO_MISMATCH /args/packages")
	wantFindings(t, "two remainders that make a full carton", plugin.PackingValidationInput{
		Lines: packLines("S1 RED S 36", "S2 RED M 72", "S3 RED L 36"), Assortment: ratio("S=6 M=12 L=6", true),
		Packages: []plugin.PackingPackage{full, remainder("S1=3 S2=6 S3=3"), remainder("S1=3 S2=6 S3=3")}},
		"APP-PACK-03 PACKING_RATIO_MISMATCH /args/packages")
	// The remainders of two colours that would fill a carton between them are a full carton too.
	wantFindings(t, "remainders of two colours that make a full carton", plugin.PackingValidationInput{
		Lines:      packLines("S1 RED S 33", "S2 RED M 66", "S3 RED L 33", "S4 BLUE S 3", "S5 BLUE M 6", "S6 BLUE L 3"),
		Assortment: ratio("S=6 M=12 L=6", true),
		Packages:   []plugin.PackingPackage{full, remainder("S1=3 S2=6 S3=3"), remainder("S4=3 S5=6 S6=3")}},
		"APP-PACK-03 PACKING_RATIO_MISMATCH /args/packages")
	wantFindings(t, "remainders of two colours short of a carton", plugin.PackingValidationInput{
		Lines:      packLines("S1 RED S 33", "S2 RED M 66", "S3 RED L 33", "S4 BLUE S 2", "S5 BLUE M 6", "S6 BLUE L 3"),
		Assortment: ratio("S=6 M=12 L=6", true),
		Packages:   []plugin.PackingPackage{full, remainder("S1=3 S2=6 S3=3"), remainder("S4=2 S5=6 S6=3")}})
}

// Design 5.4: solid colour and size, one colour and size per carton at the stated units.
func TestPackingSolidCartons(t *testing.T) {
	solid := func(allow bool) *plugin.PackingAssortment {
		return &plugin.PackingAssortment{Mode: plugin.AssortmentSolid, UnitsPerCarton: dec("12"), AllowRemainderCarton: allow}
	}
	lines := packLines("S1 RED M 50", "S2 BLUE M 24")
	wantFindings(t, "solid with a remainder", plugin.PackingValidationInput{Lines: lines, Assortment: solid(true),
		Packages: []plugin.PackingPackage{pack(4, "S1=12"), remainder("S1=2"), pack(2, "S2=12")}})
	wantFindings(t, "a short carton that is not declared", plugin.PackingValidationInput{Lines: lines, Assortment: solid(true),
		Packages: []plugin.PackingPackage{pack(4, "S1=12"), pack(1, "S1=2"), pack(2, "S2=12")}},
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/1/contents")
	wantFindings(t, "two colours in a solid carton", plugin.PackingValidationInput{Lines: packLines("S1 RED M 12", "S2 BLUE M 12"),
		Assortment: solid(false), Packages: []plugin.PackingPackage{pack(2, "S1=6 S2=6")}},
		"APP-PACK-02 PACKING_RATIO_MISMATCH /args/packages/0/contents")
	wantFindings(t, "a remainder of a full carton", plugin.PackingValidationInput{Lines: packLines("S1 RED M 24"), Assortment: solid(true),
		Packages: []plugin.PackingPackage{pack(1, "S1=12"), remainder("S1=12")}}, "APP-PACK-03 PACKING_RATIO_MISMATCH /args/packages")
	// Two shipment lines of one colour and size (two deliveries of one SKU) fill a carton together.
	wantFindings(t, "two lines of one SKU", plugin.PackingValidationInput{Lines: packLines("S1 RED M 30", "S2 RED M 30"), Assortment: solid(false),
		Packages: []plugin.PackingPackage{pack(5, "S1=6 S2=6")}})
}

// Design 5.4: the optional same dye lot per carton.
func TestPackingSameDyeLotPerCarton(t *testing.T) {
	lines := packLines("S1 RED S 12", "S2 RED M 24", "S3 RED L 12")
	rule := ratio("S=6 M=12 L=6", false)
	rule.SameDyeLotPerCarton = true
	wantFindings(t, "one lot per carton", plugin.PackingValidationInput{Lines: lines, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(1, "S1=6@LOT-A S2=12@LOT-A S3=6@LOT-A"), pack(1, "S1=6@LOT-B S2=12@LOT-B S3=6@LOT-B")}})
	wantFindings(t, "two lots in a carton", plugin.PackingValidationInput{Lines: lines, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(2, "S1=6@LOT-A S2=12@LOT-B S3=6@LOT-A")}},
		"APP-PACK-04 PACKING_RATIO_MISMATCH /args/packages/0/contents")
	wantFindings(t, "a content without its lot", plugin.PackingValidationInput{Lines: lines, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(2, "S1=6@LOT-A S2=12 S3=6@LOT-A")}},
		"APP-PACK-04 PACKING_RATIO_MISMATCH /args/packages/0/contents")
	rule.SameDyeLotPerCarton = false
	wantFindings(t, "lots are not asked", plugin.PackingValidationInput{Lines: lines, Assortment: rule,
		Packages: []plugin.PackingPackage{pack(2, "S1=6@LOT-A S2=12@LOT-B S3=6")}})
}

// Design 5.4 check 2: the volume per carton is L × W × H / 1,000,000 and the stated volume and
// weights agree with the carton specification within the rounding of 3 to 6 decimals, so a
// misplaced decimal point does not reach the booking. A remainder carton is the same carton and
// weighs no more.
func TestPackingCartonVolumeAndWeights(t *testing.T) {
	lines := packLines("S1 RED M 50")
	carton := &plugin.PackingCarton{LengthCm: dec("60"), WidthCm: dec("40"), HeightCm: dec("30"), NetWeightKg: dec("11"), GrossWeightKg: dec("12.5")}
	in := func(packages ...plugin.PackingPackage) plugin.PackingValidationInput {
		return plugin.PackingValidationInput{Lines: lines, Carton: carton, Packages: packages}
	}
	wantFindings(t, "0.072 CBM", in(measured(pack(5, "S1=10"), "12.5", "11", "0.072")))
	wantFindings(t, "trailing zeros", in(measured(pack(5, "S1=10"), "12.500", "11.0", "0.072000")))
	wantFindings(t, "a plan leaves the measures out", in(pack(5, "S1=10")))
	wantFindings(t, "a decimal point too far", in(measured(pack(5, "S1=10"), "12.5", "11", "0.72")),
		"APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/0/volume_cbm")
	wantFindings(t, "two decimals are too coarse", in(measured(pack(5, "S1=10"), "12.5", "11", "0.07")),
		"APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/0/volume_cbm")
	wantFindings(t, "another gross and net weight", in(measured(pack(5, "S1=10"), "125", "10.9", "0.072")),
		"APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/0/gross_weight_kg", "APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/0/net_weight_kg")
	rem := remainder("S1=2")
	wantFindings(t, "a lighter remainder", plugin.PackingValidationInput{Lines: lines, Carton: carton,
		Packages: []plugin.PackingPackage{measured(pack(4, "S1=12"), "12.5", "11", "0.072"), measured(rem, "3.1", "1.9", "0.072")}})
	wantFindings(t, "a heavier or larger remainder", plugin.PackingValidationInput{Lines: lines, Carton: carton,
		Packages: []plugin.PackingPackage{measured(pack(4, "S1=12"), "12.5", "11", "0.072"), measured(rem, "12.6", "11.1", "0.08")}},
		"APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/1/volume_cbm", "APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/1/gross_weight_kg",
		"APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/1/net_weight_kg")

	// 58.5 × 38.5 × 31.5 cm is 0.070945875 CBM exactly: its rounding to 3, 4, 5 or 6 decimals agrees.
	carton = &plugin.PackingCarton{LengthCm: dec("58.5"), WidthCm: dec("38.5"), HeightCm: dec("31.5"), NetWeightKg: dec("10.2345"),
		GrossWeightKg: dec("11.9876")}
	for volume, ok := range map[string]bool{"0.071": true, "0.0709": true, "0.07095": true, "0.070946": true, "0.07": false, "0.0710": true,
		"0.070945": false, "0.072": false, "0.0708": false} {
		got := findings(t, plugin.PackingValidationInput{Kind: plugin.PackingActual, Lines: lines, Carton: carton,
			Packages: []plugin.PackingPackage{measured(pack(5, "S1=10"), "11.988", "10.235", volume)}})
		if (len(got) == 0) != ok {
			t.Errorf("volume %s: %q", volume, got)
		}
	}
	wantFindings(t, "weights rounded to grams", plugin.PackingValidationInput{Lines: lines, Carton: carton,
		Packages: []plugin.PackingPackage{measured(pack(5, "S1=10"), "11.9876", "10.2345", "0.070946")}})
	wantFindings(t, "weights rounded the wrong way", plugin.PackingValidationInput{Lines: lines, Carton: carton,
		Packages: []plugin.PackingPackage{measured(pack(5, "S1=10"), "11.987", "10.234", "0.070946")}},
		"APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/0/gross_weight_kg", "APP-PACK-05 PACKING_RATIO_MISMATCH /args/packages/0/net_weight_kg")
}

// Design 5.4 check 3 and APP-T13: a 40HQ takes 68 CBM and 26,000 KG (APP-D06's example, given by
// the caller from POL, never a constant here). 944 cartons of 0.072 CBM are 67.968 CBM and fit; the
// 945th makes 68.04 CBM and is CONTAINER_CAPACITY_EXCEEDED with the utilisation; so is a load within
// the volume and over the payload. LCL has no capacity to check.
func TestPackingContainerCapacity(t *testing.T) {
	carton := &plugin.PackingCarton{LengthCm: dec("60"), WidthCm: dec("40"), HeightCm: dec("30"), NetWeightKg: dec("11"), GrossWeightKg: dec("12.5")}
	hq := &plugin.PackingContainer{ContainerType: "40HQ", NetVolumeCbm: dec("68"), PayloadKg: dec("26000")}
	load := func(cartons int64, carton *plugin.PackingCarton, container *plugin.PackingContainer) plugin.PackingValidationInput {
		return plugin.PackingValidationInput{Kind: plugin.PackingPlan, Lines: packLines("S1 RED M " + dec("10").Mul(kernel.DecimalFromInt(cartons)).String()),
			Carton: carton, Container: container, Packages: []plugin.PackingPackage{pack(cartons, "S1=10")}}
	}
	wantFindings(t, "67.968 CBM", load(944, carton, hq))
	wantFindings(t, "68.04 CBM", load(945, carton, hq), "APP-PACK-06 CONTAINER_CAPACITY_EXCEEDED /args/container_type")
	got, err := NewPackingValidator().ValidatePacking(load(945, carton, hq))
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, part := range []string{"945 cartons", "68.04 CBM", "100.06 %", "68 CBM", "40HQ", "11812.5 KG", "45.43 %", "26000 KG"} {
		if !strings.Contains(got[0].Message, part) {
			t.Errorf("the finding states %q: %s", part, got[0].Message)
		}
	}
	wantFindings(t, "LCL", load(945, carton, nil))
	// Exactly full is within the capacity.
	exact := &plugin.PackingCarton{LengthCm: dec("100"), WidthCm: dec("100"), HeightCm: dec("68"), NetWeightKg: dec("20"), GrossWeightKg: dec("26")}
	wantFindings(t, "exactly 68 CBM and 26,000 KG", load(100, exact, &plugin.PackingContainer{ContainerType: "40HQ", NetVolumeCbm: dec("68"),
		PayloadKg: dec("2600")}))
	// Within the volume, over the payload: 900 cartons of 29 KG are 26,100 KG.
	heavy := &plugin.PackingCarton{LengthCm: dec("60"), WidthCm: dec("40"), HeightCm: dec("30"), NetWeightKg: dec("27"), GrossWeightKg: dec("29")}
	wantFindings(t, "over the payload", load(900, heavy, hq), "APP-PACK-06 CONTAINER_CAPACITY_EXCEEDED /args/container_type")
	// A stated gross weight of an actual package counts instead of the specification's.
	in := load(900, heavy, hq)
	in.Kind, in.Packages[0] = plugin.PackingActual, measured(in.Packages[0], "29.000", "27", "0.072")
	wantFindings(t, "over the payload as stated", in, "APP-PACK-06 CONTAINER_CAPACITY_EXCEEDED /args/container_type")
}

// What the validator cannot judge is an error, never a pass (common rule: no silent fallback).
func TestPackingValidatorRefusesWhatItCannotJudge(t *testing.T) {
	lines := packLines("S1 RED M 10")
	one := []plugin.PackingPackage{pack(1, "S1=10")}
	carton := &plugin.PackingCarton{LengthCm: dec("60"), WidthCm: dec("40"), HeightCm: dec("30"), NetWeightKg: dec("11"), GrossWeightKg: dec("12.5")}
	for name, in := range map[string]plugin.PackingValidationInput{
		"an unknown kind":                     {Kind: "draft", Lines: lines, Packages: one},
		"no packages":                         {Kind: plugin.PackingPlan, Lines: lines},
		"a package without cartons":           {Kind: plugin.PackingPlan, Lines: lines, Packages: []plugin.PackingPackage{pack(0, "S1=10")}},
		"an unknown assortment mode":          {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Assortment: &plugin.PackingAssortment{Mode: "mixed"}},
		"a ratio without sizes":               {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Assortment: &plugin.PackingAssortment{Mode: plugin.AssortmentRatio}},
		"a ratio naming a size twice":         {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Assortment: ratio("M=5 M=5", false)},
		"a solid rule without units":          {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Assortment: &plugin.PackingAssortment{Mode: plugin.AssortmentSolid}},
		"a container without a carton":        {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Container: &plugin.PackingContainer{ContainerType: "40HQ", NetVolumeCbm: dec("68"), PayloadKg: dec("26000")}},
		"a container without a capacity":      {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Carton: carton, Container: &plugin.PackingContainer{ContainerType: "40HQ"}},
		"a carton without a dimension":        {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Carton: &plugin.PackingCarton{LengthCm: dec("60"), WidthCm: dec("40"), NetWeightKg: dec("1"), GrossWeightKg: dec("2")}},
		"a carton lighter gross than its net": {Kind: plugin.PackingPlan, Lines: lines, Packages: one, Carton: &plugin.PackingCarton{LengthCm: dec("60"), WidthCm: dec("40"), HeightCm: dec("30"), NetWeightKg: dec("12"), GrossWeightKg: dec("11")}},
	} {
		if got, err := NewPackingValidator().ValidatePacking(in); err == nil {
			t.Errorf("%s: %+v, want an error", name, got)
		}
	}
}

// One format of a dye lot number in QLT and FUL: a lot the inspection recorded can be packed, and a
// lot the packing states can have been inspected. Each api package states the rule (an api package
// imports only the kernel); this keeps the two equal on every vector.
func TestDyeLotNumberIsOneFormatInInspectionAndPacking(t *testing.T) {
	for lot, want := range map[string]bool{
		"LOT-A": true, "LOT 42/A": true, "缸号 2311-07": true, "a": true, strings.Repeat("x", 64): true, "D.23:11_b": true,
		"": false, " ": false, " LOT-A": false, "LOT-A ": false, "LOT\tA": false, "LOT\nA": false, "LOT\x00A": false,
		strings.Repeat("x", 65): false, "\u00a0LOT": false, "LOT\xff": false,
	} {
		if got := qltapi.DyeLotNo(lot); got != want {
			t.Errorf("qltapi.DyeLotNo(%q) = %v, want %v", lot, got, want)
		}
		if got := fulapi.DyeLotNo(lot); got != want {
			t.Errorf("fulapi.DyeLotNo(%q) = %v, want %v", lot, got, want)
		}
	}
	if qltapi.MaxDyeLotNo != fulapi.MaxDyeLotNo {
		t.Errorf("the longest dye lot number: QLT %d, FUL %d", qltapi.MaxDyeLotNo, fulapi.MaxDyeLotNo)
	}
}

// ---- end of packing.validate.v1 tests ----

// ---- inspection.validate.v1 tests ----

// inspection.validate.v1 on its own vectors (WBS S7-03; apparel plugin design 5.4, APP-D02, APP-T10,
// ADR-BR-EXT-004). The style: warp shrinkage at most 3 %, weft at most 2.5 %.

func pct(s string) *kernel.Decimal {
	d := kernel.MustDecimal(s)
	return &d
}

func toleranceOK(b bool) *bool { return &b }

// lot is a dye lot measured within the style's specification.
func lot(no string) plugin.ApparelCheck {
	return plugin.ApparelCheck{DyeLotNo: no, ColorFastnessGrade: "4-5", WarpShrinkagePct: pct("2.5"), WeftShrinkagePct: pct("2"),
		MeasurementTolerancePass: toleranceOK(true), EvidenceIDs: []string{"report." + no}}
}

// inspected is an own inspection of colour red, size M of style.1 on order.1 under policy.
func inspected(id, policy string, checks ...plugin.ApparelCheck) plugin.ApparelInspection {
	return plugin.ApparelInspection{InspectionID: id, Own: true, OrderID: "order.1", ItemID: "style.1", ItemRevision: 1, ColorCode: "red",
		SizeCode: "M", DyeLotPolicy: policy, SpecWarpShrinkagePct: kernel.MustDecimal("3"), SpecWeftShrinkagePct: kernel.MustDecimal("2.5"),
		Checks: checks}
}

func validateInspections(t *testing.T, inspections ...plugin.ApparelInspection) []plugin.Finding {
	t.Helper()
	got, err := NewInspectionValidator().ValidateInspection(plugin.InspectionValidationInput{Inspections: inspections})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func rules(fs []plugin.Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.RuleID+" "+f.Path)
	}
	return strings.Join(out, "\n")
}

// The validator is the apparel plugin's, bound to the apparel profile; a release that rests on
// measured values within the specification and one dye lot passes.
func TestInspectionValidatorPasses(t *testing.T) {
	v := NewInspectionValidator()
	if v.PluginID() != plugin.ApparelPluginID || v.DocumentProfile() != plugin.ProfileApparel {
		t.Fatal(v.PluginID(), v.DocumentProfile())
	}
	if got := validateInspections(t); len(got) != 0 {
		t.Fatal(rules(got))
	}
	// At the specification is within it.
	at := lot("A")
	at.WarpShrinkagePct, at.WeftShrinkagePct = pct("3"), pct("2.5")
	got := validateInspections(t, inspected("insp.1", plugin.DyeLotSameColor, at), inspected("insp.2", plugin.DyeLotSameColor, lot("A")))
	if len(got) != 0 || plugin.MergeFindings(got) != plugin.VerdictPass {
		t.Fatal(rules(got))
	}
}

// Design 5.4 "校验实测值是否在规格公差内": a measured shrinkage above the style's specification and a
// failed measurement tolerance refuse the release, each at its member, with the code QLT registers.
func TestInspectionValidatorRefusesValuesOutsideTheSpecification(t *testing.T) {
	bad := lot("A")
	bad.WarpShrinkagePct, bad.MeasurementTolerancePass = pct("3.000001"), toleranceOK(false)
	weft := lot("B")
	weft.WeftShrinkagePct = pct("4")
	got := validateInspections(t, inspected("insp.1", plugin.DyeLotNone, bad, weft))
	want := "APP-INSP-SHRINKAGE /inspections/insp.1/apparel_checks/0/measured_warp_shrinkage_pct\n" +
		"APP-INSP-MEASUREMENT /inspections/insp.1/apparel_checks/0/measurement_tolerance_pass\n" +
		"APP-INSP-SHRINKAGE /inspections/insp.1/apparel_checks/1/measured_weft_shrinkage_pct"
	if rules(got) != want {
		t.Fatalf("%s", rules(got))
	}
	for _, f := range got {
		if f.Verdict != plugin.VerdictReject || f.Code != qltapi.CodeQualityReleaseExceedsConforming || f.Waivable || f.Message == "" {
			t.Fatalf("%+v", f)
		}
	}
	if !slices.Equal(got[0].EvidenceIDs, []string{"report.A"}) || !strings.Contains(got[0].Message, "3.000001") {
		t.Fatalf("%+v", got[0])
	}
	if plugin.MergeFindings(got) != plugin.VerdictReject {
		t.Fatal("merged verdict")
	}
}

// APP-T10 "未测缩水率冒充实测值": a value that was not measured is absent, never zero and never a
// pass — each one refuses the release. This style asks for no colour fastness, so an unmeasured
// grade refuses nothing.
func TestInspectionValidatorNeverReadsUnmeasuredAsMeasured(t *testing.T) {
	bare := plugin.ApparelCheck{DyeLotNo: "A", EvidenceIDs: []string{"report.A"}}
	got := validateInspections(t, inspected("insp.1", plugin.DyeLotNone, bare))
	want := "APP-INSP-SHRINKAGE /inspections/insp.1/apparel_checks/0/measured_warp_shrinkage_pct\n" +
		"APP-INSP-SHRINKAGE /inspections/insp.1/apparel_checks/0/measured_weft_shrinkage_pct\n" +
		"APP-INSP-MEASUREMENT /inspections/insp.1/apparel_checks/0/measurement_tolerance_pass"
	if rules(got) != want {
		t.Fatalf("%s", rules(got))
	}
	for _, f := range got {
		if !strings.Contains(f.Message, "not measured") && !strings.Contains(f.Message, "not judged") {
			t.Fatalf("%+v", f)
		}
	}
	// A measured zero is a measurement.
	zero := lot("A")
	zero.WarpShrinkagePct, zero.WeftShrinkagePct, zero.ColorFastnessGrade = pct("0"), pct("0"), ""
	if got = validateInspections(t, inspected("insp.1", plugin.DyeLotNone, zero)); len(got) != 0 {
		t.Fatal(rules(got))
	}
}

// NB-09: a style that states the lowest colour fastness grade it accepts has it judged like the
// shrinkage: a lot below it on the grey scale and a lot whose grade was not measured refuse the
// release, with a concession as without one. A style that states none asks for none.
func TestInspectionValidatorJudgesTheColourFastnessAStyleAsksFor(t *testing.T) {
	asks := func(least string, checks ...plugin.ApparelCheck) plugin.ApparelInspection {
		i := inspected("insp.1", plugin.DyeLotNone, checks...)
		i.SpecColorFastnessGradeMin = least
		return i
	}
	graded := func(no, grade string) plugin.ApparelCheck {
		c := lot(no)
		c.ColorFastnessGrade = grade
		return c
	}
	const refused = "APP-INSP-COLOR-FASTNESS /inspections/insp.1/apparel_checks/0/color_fastness_grade"
	grades := qltapi.ColorFastnessGrades()
	for need, least := range grades {
		for have, grade := range grades {
			want := ""
			if have < need {
				want = refused
			}
			if got := rules(validateInspections(t, asks(least, graded("A", grade)))); got != want {
				t.Errorf("the style asks for %s, the lot is %s: %q, want %q", least, grade, got, want)
			}
		}
	}
	for _, c := range []struct{ name, grade, message string }{
		{"below", "3-4", "The colour fastness of dye lot A of inspection insp.1 is grade 3-4, below the style's 4"},
		{"not measured", "", "The colour fastness of dye lot A of inspection insp.1 was not measured; the style asks for grade 4 or better"},
	} {
		for _, conceded := range []bool{false, true} {
			i := asks("4", graded("A", c.grade), graded("B", "5"))
			i.Concession = conceded
			got := validateInspections(t, i)
			if rules(got) != refused || got[0].Verdict != plugin.VerdictReject || got[0].Code != qltapi.CodeQualityReleaseExceedsConforming ||
				got[0].Waivable || got[0].Message != c.message || !slices.Equal(got[0].EvidenceIDs, []string{"report.A"}) {
				t.Errorf("%s, concession %v: %s %+v", c.name, conceded, rules(got), got)
			}
		}
	}
	// It comes after the other values of its lot, and the inspections of another subject are not judged.
	bad := graded("A", "1")
	bad.WeftShrinkagePct, bad.MeasurementTolerancePass = nil, nil
	if got := rules(validateInspections(t, asks("4", bad))); got != "APP-INSP-SHRINKAGE /inspections/insp.1/apparel_checks/0/measured_weft_shrinkage_pct\n"+
		"APP-INSP-MEASUREMENT /inspections/insp.1/apparel_checks/0/measurement_tolerance_pass\n"+refused {
		t.Errorf("order of the findings: %s", got)
	}
	other := asks("4", graded("A", "1"))
	other.Own = false
	if got := validateInspections(t, other); len(got) != 0 {
		t.Errorf("another subject: %s", rules(got))
	}
	// No requirement: the worst grade, and none, decide nothing.
	if got := validateInspections(t, asks("", graded("A", "1"), graded("B", ""))); len(got) != 0 {
		t.Errorf("no requirement: %s", rules(got))
	}
}

// A style asks for a grade of the scale an inspection states (CAT is no downstream of QLT, so each
// states the scale), and the contracts name the same grades.
func TestAStyleAsksForAGradeAnInspectionStates(t *testing.T) {
	grades := qltapi.ColorFastnessGrades()
	if !slices.Equal(grades, catapi.ColorFastnessGrades()) {
		t.Fatalf("QLT %v, CAT %v", grades, catapi.ColorFastnessGrades())
	}
	for _, c := range []struct {
		of     reflect.Type
		member string
	}{{reflect.TypeFor[catapi.SaveItem](), "ColorFastnessGradeMin"}, {reflect.TypeFor[catapi.ItemRevisionView](), "ColorFastnessGradeMin"},
		{reflect.TypeFor[qltapi.ApparelItemBinding](), "SpecColorFastnessGradeMin"}} {
		f, ok := c.of.FieldByName(c.member)
		if got := f.Tag.Get("enum"); !ok || got != strings.Join(grades, ",") {
			t.Errorf("%s.%s states %q", c.of, c.member, got)
		}
	}
}

// APP-D02 and design 5.4 "同色出现混缸且无让步处置，拒绝放行": under same_lot_per_color two dye lots of one
// colour refuse the release — in one inspection, over two inspections of the subject, and over
// another size of the colour — unless a concession covers the other lot. Policy none asks nothing,
// and another colour, style or order is another matter.
func TestInspectionValidatorRefusesMixedDyeLots(t *testing.T) {
	const dye = "APP-INSP-DYE-LOT /inspections/insp.1/apparel_checks"
	if got := validateInspections(t, inspected("insp.1", plugin.DyeLotSameColor, lot("A"), lot("B"))); rules(got) != dye ||
		!strings.Contains(got[0].Message, "A, B") || got[0].Code != qltapi.CodeQualityReleaseExceedsConforming {
		t.Fatalf("%s", rules(got))
	}
	if got := validateInspections(t, inspected("insp.2", plugin.DyeLotSameColor, lot("B")), inspected("insp.1", plugin.DyeLotSameColor, lot("A"))); rules(got) != dye {
		t.Fatalf("two inspections: %s", rules(got))
	}
	// Another size of the colour, inspected on another subject: only its dye lots are read.
	other := inspected("insp.9", plugin.DyeLotSameColor, plugin.ApparelCheck{DyeLotNo: "B"})
	other.Own, other.SizeCode = false, "L"
	if got := validateInspections(t, inspected("insp.1", plugin.DyeLotSameColor, lot("A")), other); rules(got) != dye {
		t.Fatalf("another size: %s", rules(got))
	}
	// same_lot_per_order asks the same of the order's colour.
	if got := validateInspections(t, inspected("insp.1", plugin.DyeLotSameOrder, lot("A"), lot("B"))); rules(got) != dye {
		t.Fatalf("per order: %s", rules(got))
	}
	// No policy, one lot, another colour, another style, another order: nothing mixed.
	blue := other
	blue.ColorCode = "blue"
	style := other
	style.ItemID = "style.2"
	order := other
	order.OrderID = "order.2"
	for name, in := range map[string][]plugin.ApparelInspection{
		"policy none":   {inspected("insp.1", plugin.DyeLotNone, lot("A"), lot("B"))},
		"one lot":       {inspected("insp.1", plugin.DyeLotSameColor, lot("A")), inspected("insp.2", plugin.DyeLotSameColor, lot("A"))},
		"another color": {inspected("insp.1", plugin.DyeLotSameColor, lot("A")), blue},
		"another style": {inspected("insp.1", plugin.DyeLotSameColor, lot("A")), style},
		"another order": {inspected("insp.1", plugin.DyeLotSameColor, lot("A")), order},
		"no own":        {other, blue},
	} {
		if got := validateInspections(t, in...); len(got) != 0 {
			t.Errorf("%s: %s", name, rules(got))
		}
	}
}

// Design 5.4 "同色出现混缸且无让步处置": a concession covers mixed dye lots and nothing else. The dye lots
// of an inspection whose disposition accepts goods by concession are covered, and one lot besides
// them may remain. Its values are not: a shrinkage that was not measured or is above the
// specification, and a measurement tolerance that failed or was not judged, refuse the release
// with the concession as without it (ten stained pieces conceded do not waive an unmeasured
// shrinkage on the thousand).
func TestConcessionCoversMixedDyeLotsOnly(t *testing.T) {
	conceded := inspected("insp.2", plugin.DyeLotSameColor, lot("B"))
	conceded.Concession = true
	if got := validateInspections(t, inspected("insp.1", plugin.DyeLotSameColor, lot("A")), conceded); len(got) != 0 {
		t.Fatalf("a concession covers lot B: %s", rules(got))
	}
	// Both lots in the conceded inspection.
	both := inspected("insp.1", plugin.DyeLotSameColor, lot("A"), lot("B"))
	both.Concession = true
	if got := validateInspections(t, both); len(got) != 0 {
		t.Fatalf("%s", rules(got))
	}
	// Two lots no concession covers stay mixed, whatever a third inspection concedes.
	got := validateInspections(t, inspected("insp.1", plugin.DyeLotSameColor, lot("A")), inspected("insp.3", plugin.DyeLotSameColor, lot("C")), conceded)
	if rules(got) != "APP-INSP-DYE-LOT /inspections/insp.1/apparel_checks" || !strings.Contains(got[0].Message, "A, C") {
		t.Fatalf("%s", rules(got))
	}
	// The values of the conceded inspection are judged like any other's.
	over := lot("B")
	over.WarpShrinkagePct = pct("9")
	failed := lot("C")
	failed.MeasurementTolerancePass = toleranceOK(false)
	bare := plugin.ApparelCheck{DyeLotNo: "D", EvidenceIDs: []string{"report.D"}}
	values := inspected("insp.2", plugin.DyeLotSameColor, over, failed, bare)
	values.Concession = true
	got = validateInspections(t, inspected("insp.1", plugin.DyeLotSameColor, lot("A")), values)
	want := "APP-INSP-SHRINKAGE /inspections/insp.2/apparel_checks/0/measured_warp_shrinkage_pct\n" +
		"APP-INSP-MEASUREMENT /inspections/insp.2/apparel_checks/1/measurement_tolerance_pass\n" +
		"APP-INSP-SHRINKAGE /inspections/insp.2/apparel_checks/2/measured_warp_shrinkage_pct\n" +
		"APP-INSP-SHRINKAGE /inspections/insp.2/apparel_checks/2/measured_weft_shrinkage_pct\n" +
		"APP-INSP-MEASUREMENT /inspections/insp.2/apparel_checks/2/measurement_tolerance_pass"
	if rules(got) != want {
		t.Fatalf("a concession waived a value: %s", rules(got))
	}
}

// The apparel checks are optional on inspection.record and not at the release: an inspection of the
// subject that states none measured nothing and names no dye lot, and refuses the release — alone,
// beside an inspection that states checks, and with a concession. An unchecked inspection that
// states checks or a style is an input the validator cannot judge.
func TestAnInspectionWithoutApparelChecksRefusesTheRelease(t *testing.T) {
	unchecked := func(id string) plugin.ApparelInspection {
		return plugin.ApparelInspection{InspectionID: id, Own: true, OrderID: "order.1", Unchecked: true}
	}
	const refused = "APP-INSP-CHECKS /inspections/insp.1/apparel_checks"
	got := validateInspections(t, unchecked("insp.1"))
	if rules(got) != refused || got[0].Verdict != plugin.VerdictReject || got[0].Code != qltapi.CodeQualityReleaseExceedsConforming ||
		!strings.Contains(got[0].Message, "states no apparel checks") {
		t.Fatalf("%s %+v", rules(got), got)
	}
	if got = validateInspections(t, inspected("insp.2", plugin.DyeLotSameColor, lot("A")), unchecked("insp.1")); rules(got) != refused {
		t.Fatalf("beside a checked inspection: %s", rules(got))
	}
	conceded := unchecked("insp.1")
	conceded.Concession = true
	if got = validateInspections(t, conceded); rules(got) != refused {
		t.Fatalf("with a concession: %s", rules(got))
	}
	v := NewInspectionValidator()
	for name, mod := range map[string]func(*plugin.ApparelInspection){
		"with checks":   func(i *plugin.ApparelInspection) { i.Checks = []plugin.ApparelCheck{lot("A")} },
		"with a style":  func(i *plugin.ApparelInspection) { i.ItemID = "style.1" },
		"with a policy": func(i *plugin.ApparelInspection) { i.DyeLotPolicy = plugin.DyeLotNone },
		"with a grade":  func(i *plugin.ApparelInspection) { i.SpecColorFastnessGradeMin = "4" },
	} {
		in := unchecked("insp.1")
		mod(&in)
		if got, err := v.ValidateInspection(plugin.InspectionValidationInput{Inspections: []plugin.ApparelInspection{in}}); err == nil {
			t.Errorf("%s: %s", name, rules(got))
		}
	}
}

// ADR-BR-EXT-004: the validator is a function of its input — the same input in any order gives the
// same findings — and an input it cannot judge is an error, never a pass.
func TestInspectionValidatorIsDeterministicAndFailsClosed(t *testing.T) {
	bad := lot("A")
	bad.WeftShrinkagePct = nil
	a, b := inspected("insp.1", plugin.DyeLotSameColor, bad, lot("B")), inspected("insp.2", plugin.DyeLotSameColor, lot("C"))
	first, second := validateInspections(t, a, b), validateInspections(t, b, a)
	if rules(first) != rules(second) || len(first) != 2 {
		t.Fatalf("%s\n--\n%s", rules(first), rules(second))
	}
	if len(a.Checks) != 2 || a.Checks[0].DyeLotNo != "A" {
		t.Fatal("the input was changed")
	}
	v := NewInspectionValidator()
	for name, in := range map[string]plugin.ApparelInspection{
		"unknown policy": inspected("insp.1", "same_lot_per_shipment", lot("A")),
		"no policy":      inspected("insp.1", "", lot("A")),
		"no id":          inspected("", plugin.DyeLotNone, lot("A")),
		"negative spec": func() plugin.ApparelInspection {
			i := inspected("insp.1", plugin.DyeLotNone, lot("A"))
			i.SpecWarpShrinkagePct = kernel.MustDecimal("-1")
			return i
		}(),
		"unknown grade asked for": func() plugin.ApparelInspection {
			i := inspected("insp.1", plugin.DyeLotNone, lot("A"))
			i.SpecColorFastnessGradeMin = "4.5"
			return i
		}(),
		"unknown grade measured": func() plugin.ApparelInspection {
			c := lot("A")
			c.ColorFastnessGrade = "good"
			i := inspected("insp.1", plugin.DyeLotNone, c)
			i.SpecColorFastnessGradeMin = "4"
			return i
		}(),
	} {
		if got, err := v.ValidateInspection(plugin.InspectionValidationInput{Inspections: []plugin.ApparelInspection{in}}); err == nil {
			t.Errorf("%s: %s", name, rules(got))
		}
	}
}
