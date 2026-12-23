package api

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The apparel members of packing.plan and packing.record_actual (WBS S7-03; apparel design 5.4,
// APP-D04, APP-D06; tests APP-T10 and APP-T13). They are accepted for a shipment of document profile
// apparel only — a generic shipment that states any of them is DOCUMENT_PROFILE_MISMATCH and
// otherwise packs as before — and are judged by the industry plugin's packing.validate.v1, which
// internal/bootstrap injects (no validator registered: PLUGIN_NOT_ENABLED, never accepted unchecked):
//
//	assortment          the size ratio rule. item_id names the CAT style whose confirmed matrix gives
//	                    every shipment line its colour and size (FUL reads it; the request states no
//	                    size of a line). mode ratio: sizes [{size_code, units_per_carton}] are the
//	                    units of each size a full carton holds of each colour in it (S:M:L = 1:2:1 at
//	                    24 pieces is 6, 12, 6); mode solid: every full carton holds one colour and
//	                    size, units_per_carton pieces. allow_remainder_carton admits packages marked
//	                    remainder (one carton each, together less than a full carton);
//	                    same_dye_lot_per_carton requires every content of a carton to state the same
//	                    dye_lot_no. Cartons × pieces equal the pieces shipped. Otherwise
//	                    PACKING_RATIO_MISMATCH (422).
//	carton_spec         the carton: outer length_cm, width_cm, height_cm and the net_weight_kg and
//	                    gross_weight_kg of a full carton (gross not below net). The volume a package
//	                    states per carton is L × W × H / 1,000,000 CBM and its weights the
//	                    specification's, each within rounding HALF_UP to 3 to 6 decimals; a remainder
//	                    carton has that volume and at most those weights. Otherwise
//	                    PACKING_RATIO_MISMATCH.
//	container_type      20GP, 40GP, 40HQ or LCL. A full container needs carton_spec and
//	container_spec_ref  the POL container_spec revision of that type in force (ConfigRef v1; re-checked
//	                    with ConfigGuard v1 in FUL's transaction): the cartons' total volume is within
//	                    its net volume and their total gross weight within its payload, otherwise
//	                    CONTAINER_CAPACITY_EXCEEDED (422) with both utilisations. LCL names none and has
//	                    no capacity to check.
const (
	AssortmentRatio = "ratio"
	AssortmentSolid = "solid"

	Container20GP = "20GP"
	Container40GP = "40GP"
	Container40HQ = "40HQ"
	ContainerLCL  = "LCL"

	// KindContainerSpec is the POL kind container_spec_ref names.
	KindContainerSpec = "container_spec"

	// MaxAssortmentSizes bounds the sizes of a ratio.
	MaxAssortmentSizes = 50
)

// AssortmentSize is the units of size SizeCode a full ratio carton holds of each colour in it
// (kernel.QuantityFormat, positive).
type AssortmentSize struct {
	SizeCode       string
	UnitsPerCarton string
}

// Assortment is the assortment rule of an apparel packing record.
type Assortment struct {
	ItemID               string
	Mode                 string           `enum:"ratio,solid"`
	Sizes                []AssortmentSize `json:",omitempty"`
	UnitsPerCarton       string           `json:",omitempty"`
	AllowRemainderCarton bool
	SameDyeLotPerCarton  bool
}

// CartonSpec is the carton specification: outer dimensions in centimetres and the net and gross
// weight of a full carton in kilograms (kernel.QuantityFormat, positive).
type CartonSpec struct {
	LengthCm      string
	WidthCm       string
	HeightCm      string
	NetWeightKg   string
	GrossWeightKg string
}

// ApparelPacking are the apparel members of a packing command together.
type ApparelPacking struct {
	Assortment       *Assortment
	CartonSpec       *CartonSpec
	ContainerType    string
	ContainerSpecRef *ConfigRef
}

// MaxDyeLotNo is the longest dye lot number, in characters.
const MaxDyeLotNo = 64

// DyeLotNo reports whether s is a dye lot number as a mill states it: 1 to MaxDyeLotNo characters of
// valid UTF-8, no control character, no white space at either end ("LOT 42/A" is one). QLT records
// the lots it inspected in the same format (qltapi.DyeLotNo); a test of the apparel plugin keeps the
// two rules equal, so a lot that was inspected can be packed.
func DyeLotNo(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= MaxDyeLotNo && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0 && s == strings.TrimSpace(s)
}

// FullContainer reports whether kind is a container type with a capacity to check.
func FullContainer(kind string) bool {
	return kind == Container20GP || kind == Container40GP || kind == Container40HQ
}

// Stated reports whether the command states any apparel member, a remainder carton or a dye lot.
func (a ApparelPacking) Stated(ps []Package) bool {
	if a.Assortment != nil || a.CartonSpec != nil || a.ContainerType != "" || a.ContainerSpecRef != nil {
		return true
	}
	for _, p := range ps {
		if p.Remainder {
			return true
		}
		for _, c := range p.Contents {
			if c.DyeLotNo != "" {
				return true
			}
		}
	}
	return false
}

// validate checks the form of the apparel members (SCHEMA_INVALID; INVALID_KNOWN_VALUE for a carton
// whose net weight is above its gross weight). Whether they hold is the validator's to say.
func (a ApparelPacking) validate(ps []Package) error {
	if r := a.Assortment; r != nil {
		const at = "/args/assortment"
		switch {
		case !kernel.ValidIdentifier(r.ItemID):
			return schema(at + "/item_id")
		case r.Mode != AssortmentRatio && r.Mode != AssortmentSolid:
			return schema(at + "/mode")
		}
		units, ok := Quantity(r.UnitsPerCarton)
		switch {
		case r.Mode == AssortmentSolid && (len(r.Sizes) != 0 || !ok || units.Sign() <= 0):
			if len(r.Sizes) != 0 {
				return schema(at + "/sizes")
			}
			return schema(at + "/units_per_carton")
		case r.Mode == AssortmentRatio && r.UnitsPerCarton != "":
			return schema(at + "/units_per_carton")
		case r.Mode == AssortmentRatio && (len(r.Sizes) < 1 || len(r.Sizes) > MaxAssortmentSizes):
			return schema(at + "/sizes")
		}
		seen := map[string]bool{}
		for i, s := range r.Sizes {
			sp := at + "/sizes/" + strconv.Itoa(i)
			if !kernel.ValidIdentifier(s.SizeCode) || seen[s.SizeCode] {
				return schema(sp + "/size_code")
			}
			seen[s.SizeCode] = true
			if q, ok := Quantity(s.UnitsPerCarton); !ok || q.Sign() <= 0 {
				return schema(sp + "/units_per_carton")
			}
		}
	}
	for i, p := range ps {
		at := index("/args/packages", i)
		if p.Remainder && a.Assortment == nil {
			return schema(at + "/remainder")
		}
		// A dye lot is part of the assortment (design 5.4: the assortment's same-dye-lot check): a
		// carton states one only under an assortment, as it declares a remainder only under one.
		for j, c := range p.Contents {
			if c.DyeLotNo != "" && a.Assortment == nil {
				return schema(index(at+"/contents", j) + "/dye_lot_no")
			}
		}
	}
	if c := a.CartonSpec; c != nil {
		const at = "/args/carton_spec"
		var net, gross kernel.Decimal
		for _, m := range []struct {
			name  string
			value string
			to    *kernel.Decimal
		}{{"length_cm", c.LengthCm, nil}, {"width_cm", c.WidthCm, nil}, {"height_cm", c.HeightCm, nil}, {"net_weight_kg", c.NetWeightKg, &net},
			{"gross_weight_kg", c.GrossWeightKg, &gross}} {
			q, ok := Quantity(m.value)
			if !ok || q.Sign() <= 0 {
				return schema(at + "/" + m.name)
			}
			if m.to != nil {
				*m.to = q
			}
		}
		if net.Cmp(gross) > 0 {
			return invalid(at+"/net_weight_kg", "The net weight is above the gross weight")
		}
	}
	switch {
	case a.ContainerType == "" || a.ContainerType == ContainerLCL:
		if a.ContainerSpecRef != nil {
			return schema("/args/container_spec_ref")
		}
	case !FullContainer(a.ContainerType):
		return schema("/args/container_type")
	case a.CartonSpec == nil:
		return schema("/args/carton_spec")
	case a.ContainerSpecRef == nil:
		return schema("/args/container_spec_ref")
	default:
		return a.ContainerSpecRef.validate(KindContainerSpec, "/args/container_spec_ref")
	}
	return nil
}

// LineVariant is the colour and size CAT's style matrix gave a shipment line when its packing was
// validated.
type LineVariant struct {
	LineID    string
	ColorCode string
	SizeCode  string
}

// ApparelPackingView is what an apparel packing record stated and was validated on: the plugin that
// validated it, the assortment with the style revision read and the colour and size of each line, the
// carton specification, the container type and the POL container_spec revision checked against
// (nil for LCL or none) with its content hash.
type ApparelPackingView struct {
	PluginID          string
	Assortment        *Assortment
	ItemRevision      int64
	LineVariants      []LineVariant
	CartonSpec        *CartonSpec
	ContainerType     string `enum:"20GP,40GP,40HQ,LCL"`
	ContainerSpec     *ConfigRef
	ContainerSpecHash string
}

// PackedCarton names a carton of an actual packing: its shipment, the version of the packing and the
// number of the package's first carton.
type PackedCarton struct {
	ShipmentID     string
	PackingVersion int64
	CartonFrom     int64
}

// CartonMeasurement is a package of the actual packing of a confirmed shipment as a costing measures
// a package (CST's measurement.record_verified; apparel design 5.4 point 4), so a person who costs
// the same carton takes the figures instead of typing them again: the outer dimensions in metres and
// the net and gross weight of one carton in kilograms, exact, never rounded. A full carton is the
// carton specification's; a remainder carton has its dimensions and the weights the package states.
// PackedCarton is the reference the measurement carries. UnitsPerCarton of UnitID is what one carton
// holds, absent when its contents are in different units.
//
// Only a confirmed shipment has them — until then its packing may be recorded again — and only one
// whose actual packing states a carton specification with dimensions of at most 4 decimals in
// centimetres: metres of more than the 6 decimals a measurement takes would have to be rounded.
type CartonMeasurement struct {
	PackedCarton   PackedCarton
	Cartons        int64
	Remainder      bool
	UnitsPerCarton string
	UnitID         string
	LengthM        string
	WidthM         string
	HeightM        string
	NetKG          string
	GrossKG        string
}
