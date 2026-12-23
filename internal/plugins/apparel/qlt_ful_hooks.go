// Package apparel is the industry.apparel plugin: pure functions the contexts call through the
// ports of internal/foundation/plugin. This file holds the two validators of WBS S7-03 unit B
// (design 5.4): packing.validate.v1 for FUL and inspection.validate.v1 for QLT. Neither reads a
// database, a clock or the network; the calling context reads what they need and hands it over.
package apparel

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ---- packing.validate.v1 (FUL) ----

// The codes and rule identifiers of the packing findings (error catalog: both 422).
const (
	codePackingRatioMismatch      = "PACKING_RATIO_MISMATCH"
	codeContainerCapacityExceeded = "CONTAINER_CAPACITY_EXCEEDED"

	rulePackingPieces    = "APP-PACK-01" // cartons × pieces equal the pieces shipped
	rulePackingRatio     = "APP-PACK-02" // a full carton follows the assortment
	rulePackingRemainder = "APP-PACK-03" // a remainder carton is declared, single and less than a full carton
	rulePackingDyeLot    = "APP-PACK-04" // one dye lot per carton
	rulePackingCarton    = "APP-PACK-05" // stated volume and weights agree with the carton specification
	rulePackingContainer = "APP-PACK-06" // the load fits the container's net volume and payload
)

// Stated carton measures agree with the carton specification when they are the specification's
// value rounded HALF_UP to between packingMinScale and packingMaxScale decimals (0.001 CBM or KG at
// the coarsest; kernel.QuantityFormat's six decimals at the finest).
const (
	packingMinScale = 3
	packingMaxScale = 6
)

// NewPackingValidator returns the apparel packing validator (packing.validate.v1).
func NewPackingValidator() plugin.PackingValidator { return packingValidator{} }

type packingValidator struct{}

func (packingValidator) PluginID() string { return PluginID }

func (packingValidator) DocumentProfile() plugin.DocumentProfile { return plugin.ProfileApparel }

// ValidatePacking checks an apparel packing record (design 5.4) with exact decimals and returns
// every finding, in this order:
//
//  1. cartons × pieces per carton equal the quantity of every shipment line (PACKING_RATIO_MISMATCH);
//  2. with an assortment: every line has a colour and size in the style; a full carton follows the
//     rule — ratio: exactly the stated units of every size, over whatever colours it holds, so a
//     carton never holds more than the units the rule states; solid: one colour and size, the stated
//     units —; a remainder carton is allowed by the rule, a single carton, and the remainder cartons
//     together hold less than one full carton (over their colours for ratio, per colour and size for
//     solid); with same dye lot per carton, every content of a carton states the same lot
//     (PACKING_RATIO_MISMATCH);
//  3. with a carton specification: the volume a package states per carton is L × W × H / 1,000,000
//     and its weights are the specification's, each within the rounding of packingMinScale to
//     packingMaxScale decimals; a remainder carton has the carton's volume and at most its weights
//     (PACKING_RATIO_MISMATCH);
//  4. with a container: the cartons' total volume is within its net volume and their total gross
//     weight within its payload (CONTAINER_CAPACITY_EXCEEDED, with both utilisations).
//
// An input it cannot judge — an unknown assortment mode, a container without a carton
// specification, a non-positive capacity — is an error, never a pass.
func (packingValidator) ValidatePacking(in plugin.PackingValidationInput) ([]plugin.Finding, error) {
	if in.Kind != plugin.PackingPlan && in.Kind != plugin.PackingActual {
		return nil, fmt.Errorf("apparel: packing kind %q", in.Kind)
	}
	if len(in.Packages) == 0 {
		return nil, errors.New("apparel: a packing record has packages")
	}
	lines := map[string]plugin.PackingLine{}
	for _, l := range in.Lines {
		lines[l.LineID] = l
	}
	var out []plugin.Finding
	reject := func(rule, code, path, message string) {
		out = append(out, plugin.Finding{RuleID: rule, Verdict: plugin.VerdictReject, Code: code, Path: path, Message: message})
	}
	// 1. Piece conservation.
	packed := map[string]kernel.Decimal{}
	for i, p := range in.Packages {
		if p.Cartons < 1 {
			return nil, fmt.Errorf("apparel: package %d has %d cartons", i, p.Cartons)
		}
		for j, c := range p.Contents {
			if _, ok := lines[c.LineID]; !ok {
				reject(rulePackingPieces, codePackingRatioMismatch, packagePath(i)+"/contents/"+strconv.Itoa(j)+"/line_id",
					"The shipment has no line "+c.LineID)
				continue
			}
			packed[c.LineID] = packed[c.LineID].Add(kernel.DecimalFromInt(p.Cartons).Mul(c.QuantityPerCarton))
		}
	}
	for _, l := range in.Lines {
		if got := packed[l.LineID]; !got.Equal(l.Quantity) {
			reject(rulePackingPieces, codePackingRatioMismatch, "/args/packages",
				"The cartons hold "+got.String()+" of line "+l.LineID+", the shipment ships "+l.Quantity.String())
		}
	}
	if a := in.Assortment; a != nil {
		more, err := checkAssortment(*a, in.Lines, lines, in.Packages)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	var volume kernel.Decimal
	if c := in.Carton; c != nil {
		if c.LengthCm.Sign() <= 0 || c.WidthCm.Sign() <= 0 || c.HeightCm.Sign() <= 0 || c.NetWeightKg.Sign() <= 0 ||
			c.GrossWeightKg.Cmp(c.NetWeightKg) < 0 {
			return nil, errors.New("apparel: a carton specification has positive dimensions and a gross weight not below its net weight")
		}
		volume = c.LengthCm.Mul(c.WidthCm).Mul(c.HeightCm).Mul(cbmPerCubicCm)
		for i, p := range in.Packages {
			at := packagePath(i)
			if p.VolumeCbm != nil && !roundsTo(volume, *p.VolumeCbm) {
				reject(rulePackingCarton, codePackingRatioMismatch, at+"/volume_cbm", "The carton specification gives "+
					volume.String()+" CBM per carton ("+c.LengthCm.String()+" × "+c.WidthCm.String()+" × "+c.HeightCm.String()+
					" cm), the package states "+p.VolumeCbm.String())
			}
			for _, w := range []struct {
				name   string
				stated *kernel.Decimal
				spec   kernel.Decimal
			}{{"gross_weight_kg", p.GrossWeightKg, c.GrossWeightKg}, {"net_weight_kg", p.NetWeightKg, c.NetWeightKg}} {
				switch {
				case w.stated == nil:
				case p.Remainder && w.stated.Cmp(w.spec) > 0:
					reject(rulePackingCarton, codePackingRatioMismatch, at+"/"+w.name, "A remainder carton states "+w.stated.String()+
						" KG, above the "+w.spec.String()+" KG of a full carton")
				case !p.Remainder && !roundsTo(w.spec, *w.stated):
					reject(rulePackingCarton, codePackingRatioMismatch, at+"/"+w.name, "The carton specification gives "+w.spec.String()+
						" KG per carton, the package states "+w.stated.String())
				}
			}
		}
	}
	if k := in.Container; k != nil {
		c := in.Carton
		if c == nil {
			return nil, errors.New("apparel: a container check needs the carton specification")
		}
		if k.NetVolumeCbm.Sign() <= 0 || k.PayloadKg.Sign() <= 0 {
			return nil, errors.New("apparel: a container has a positive net volume and payload")
		}
		var cartons int64
		var gross kernel.Decimal
		for _, p := range in.Packages {
			cartons += p.Cartons
			each := c.GrossWeightKg
			if p.GrossWeightKg != nil {
				each = *p.GrossWeightKg
			}
			gross = gross.Add(kernel.DecimalFromInt(p.Cartons).Mul(each))
		}
		total := kernel.DecimalFromInt(cartons).Mul(volume)
		if total.Cmp(k.NetVolumeCbm) > 0 || gross.Cmp(k.PayloadKg) > 0 {
			reject(rulePackingContainer, codeContainerCapacityExceeded, "/args/container_type", k.Load(cartons, total, gross)+
				". Split the load or book a larger container")
		}
	}
	return out, nil
}

// cbmPerCubicCm is 1 / 1,000,000: cubic centimetres to cubic metres.
var cbmPerCubicCm = kernel.MustDecimal("0.000001")

func packagePath(i int) string { return "/args/packages/" + strconv.Itoa(i) }

// roundsTo reports whether stated is exact rounded HALF_UP to some scale from packingMinScale to
// packingMaxScale.
func roundsTo(exact, stated kernel.Decimal) bool {
	for scale := packingMinScale; scale <= packingMaxScale; scale++ {
		if exact.RoundHalfUp(scale).Equal(stated) {
			return true
		}
	}
	return false
}

// variant is a colour and size.
type variant struct{ color, size string }

// checkAssortment is check 2 of ValidatePacking.
func checkAssortment(a plugin.PackingAssortment, ordered []plugin.PackingLine, lines map[string]plugin.PackingLine,
	packages []plugin.PackingPackage) ([]plugin.Finding, error) {
	units := map[string]kernel.Decimal{}
	switch a.Mode {
	case plugin.AssortmentRatio:
		if len(a.Sizes) == 0 {
			return nil, errors.New("apparel: a ratio assortment states units per carton by size")
		}
		for _, s := range a.Sizes {
			if _, twice := units[s.SizeCode]; twice || s.SizeCode == "" || s.UnitsPerCarton.Sign() <= 0 {
				return nil, fmt.Errorf("apparel: a ratio assortment states each size once with positive units, not %q", s.SizeCode)
			}
			units[s.SizeCode] = s.UnitsPerCarton
		}
	case plugin.AssortmentSolid:
		if a.UnitsPerCarton.Sign() <= 0 {
			return nil, errors.New("apparel: a solid assortment states positive units per carton")
		}
	default:
		return nil, fmt.Errorf("apparel: assortment mode %q", a.Mode)
	}
	var out []plugin.Finding
	reject := func(rule, path, message string) {
		out = append(out, plugin.Finding{RuleID: rule, Verdict: plugin.VerdictReject, Code: codePackingRatioMismatch, Path: path, Message: message})
	}
	for _, l := range ordered {
		if l.ColorCode == "" || l.SizeCode == "" {
			reject(rulePackingRatio, "/args/assortment/item_id", "Line "+l.LineID+" is not a colour and size of the style")
		}
	}
	if len(out) > 0 {
		return out, nil // without every line's colour and size no carton can be judged
	}
	remainder := map[variant]kernel.Decimal{}
	for i, p := range packages {
		at := packagePath(i)
		held := map[variant]kernel.Decimal{}
		var order []variant
		lots := map[string]bool{}
		for _, c := range p.Contents {
			l, ok := lines[c.LineID]
			if !ok {
				continue // reported by the piece conservation check
			}
			v := variant{l.ColorCode, l.SizeCode}
			if _, seen := held[v]; !seen {
				order = append(order, v)
			}
			held[v] = held[v].Add(c.QuantityPerCarton)
			lots[c.DyeLotNo] = true
		}
		if a.SameDyeLotPerCarton && (lots[""] || len(lots) != 1) {
			reject(rulePackingDyeLot, at+"/contents", "Every content of a carton states the same dye lot")
		}
		if p.Remainder {
			switch {
			case !a.AllowRemainderCarton:
				reject(rulePackingRemainder, at+"/remainder", "The assortment allows no remainder carton")
			case p.Cartons != 1:
				reject(rulePackingRemainder, at+"/cartons", "A remainder carton is declared one carton at a time")
			}
			for v, q := range held {
				remainder[v] = remainder[v].Add(kernel.DecimalFromInt(p.Cartons).Mul(q))
			}
			continue
		}
		if a.Mode == plugin.AssortmentSolid {
			if len(order) != 1 {
				reject(rulePackingRatio, at+"/contents", "A solid carton holds one colour and size")
			} else if got := held[order[0]]; !got.Equal(a.UnitsPerCarton) {
				reject(rulePackingRatio, at+"/contents", "A full carton holds "+a.UnitsPerCarton.String()+" of "+order[0].color+" "+
					order[0].size+", this one "+got.String()+"; declare a remainder carton")
			}
			continue
		}
		// A ratio carton holds the stated units of every size, whatever its colours: two colours
		// share the units of a size, they do not each bring them.
		bySize := map[string]kernel.Decimal{}
		for _, v := range order {
			if _, ok := units[v.size]; !ok {
				reject(rulePackingRatio, at+"/contents", "Size "+v.size+" is not in the assortment")
			}
			bySize[v.size] = bySize[v.size].Add(held[v])
		}
		for _, s := range a.Sizes {
			if got := bySize[s.SizeCode]; !got.Equal(s.UnitsPerCarton) {
				reject(rulePackingRatio, at+"/contents", "A full carton holds "+s.UnitsPerCarton.String()+" of size "+s.SizeCode+
					", this one "+got.String())
			}
		}
	}
	// The remainder cartons together hold less than one full carton.
	if a.Mode == plugin.AssortmentSolid {
		var full []variant
		for v, q := range remainder {
			if q.Cmp(a.UnitsPerCarton) >= 0 {
				full = append(full, v)
			}
		}
		slices.SortFunc(full, func(x, y variant) int { return cmp.Or(cmp.Compare(x.color, y.color), cmp.Compare(x.size, y.size)) })
		for _, v := range full {
			reject(rulePackingRemainder, "/args/packages", "The remainder cartons hold "+remainder[v].String()+" of "+v.color+" "+v.size+
				", a full carton or more")
		}
		return out, nil
	}
	left := map[string]kernel.Decimal{}
	for v, q := range remainder {
		left[v.size] = left[v.size].Add(q)
	}
	whole := len(remainder) > 0
	for _, s := range a.Sizes {
		whole = whole && left[s.SizeCode].Cmp(s.UnitsPerCarton) >= 0
	}
	if whole {
		reject(rulePackingRemainder, "/args/packages", "The remainder cartons hold a full carton or more")
	}
	return out, nil
}

// ---- inspection.validate.v1 (QLT) ----

// The rules of inspection.validate.v1 (design 5.4, APP-D02, APP-T10). Each refuses a quality
// release with the code QLT registers for a release its inspections do not support.
const (
	// RuleInspectionShrinkage: the washed warp and weft shrinkage of every dye lot was measured and
	// is within the style's specification.
	RuleInspectionShrinkage = "APP-INSP-SHRINKAGE"
	// RuleInspectionMeasurement: the measurement tolerance of every dye lot was judged and passed.
	RuleInspectionMeasurement = "APP-INSP-MEASUREMENT"
	// RuleInspectionColorFastness: when the style states the lowest grade it accepts, the colour
	// fastness of every dye lot was measured and is not below it.
	RuleInspectionColorFastness = "APP-INSP-COLOR-FASTNESS"
	// RuleInspectionDyeLot: under a same-lot policy the goods of one colour come from one dye lot.
	RuleInspectionDyeLot = "APP-INSP-DYE-LOT"
	// RuleInspectionChecks: every inspection the release rests on states apparel checks. One that
	// states none measured nothing and names no dye lot.
	RuleInspectionChecks = "APP-INSP-CHECKS"
)

// NewInspectionValidator returns the apparel inspection validator (inspection.validate.v1).
func NewInspectionValidator() plugin.InspectionValidator { return inspectionValidator{} }

type inspectionValidator struct{}

func (inspectionValidator) PluginID() string { return PluginID }

func (inspectionValidator) DocumentProfile() plugin.DocumentProfile { return plugin.ProfileApparel }

// ValidateInspection judges the inspections a quality release of an apparel subject rests on. It
// only adds refusals: what QLT-INV-001 and QualityReleaseGuard v1 decide stays theirs.
//
// Of every inspection of the subject being released (Own), with or without a concession:
//
//   - one that states no apparel checks (Unchecked) is refused (RuleInspectionChecks): nothing was
//     measured and the dye lot is unknown. Leaving the checks out is not a way around the rules;
//   - a dye lot whose warp or weft shrinkage was not measured, or was measured above the style's
//     specification, is refused (RuleInspectionShrinkage). Not measured is never read as zero;
//   - a dye lot whose measurement tolerance was not judged, or failed, is refused
//     (RuleInspectionMeasurement);
//   - when the style states the lowest colour fastness grade it accepts, a dye lot whose grade was
//     not measured, or is below it on the grey scale, is refused (RuleInspectionColorFastness). A
//     style that states none asks for none: a grade that was recorded is evidence and decides nothing.
//
// Under the dye lot policy same_lot_per_color or same_lot_per_order, the valid inspections of one
// order, style and colour, over every size, may state one dye lot besides those an inspection with
// a concession states; a second one is mixed lots and is refused (RuleInspectionDyeLot). That is
// all a concession covers (design 5.4): the customer's consent to mixed lots waives no value that
// was not measured or is outside the specification.
//
// Every finding rejects with QUALITY_RELEASE_EXCEEDS_CONFORMING. The findings come in inspection ID
// order, then check order, then by colour. A policy or a grade the validator does not know, a
// negative specification, an inspection without an ID and an unchecked inspection that states checks
// or a style are errors, never a pass.
func (inspectionValidator) ValidateInspection(in plugin.InspectionValidationInput) ([]plugin.Finding, error) {
	grades := qltapi.ColorFastnessGrades() // worst first
	inspections := slices.Clone(in.Inspections)
	slices.SortStableFunc(inspections, func(a, b plugin.ApparelInspection) int { return strings.Compare(a.InspectionID, b.InspectionID) })
	for _, i := range inspections {
		switch {
		case i.InspectionID == "":
			return nil, errors.New("apparel: an inspection has no ID")
		case i.Unchecked && (len(i.Checks) > 0 || i.ItemID != "" || i.ColorCode != "" || i.DyeLotPolicy != "" || i.SpecColorFastnessGradeMin != ""):
			return nil, fmt.Errorf("apparel: inspection %s is unchecked and states checks or a style", i.InspectionID)
		case i.Unchecked:
		case i.DyeLotPolicy != plugin.DyeLotNone && i.DyeLotPolicy != plugin.DyeLotSameColor && i.DyeLotPolicy != plugin.DyeLotSameOrder:
			return nil, fmt.Errorf("apparel: inspection %s binds the unknown dye lot policy %q", i.InspectionID, i.DyeLotPolicy)
		case i.SpecWarpShrinkagePct.Sign() < 0 || i.SpecWeftShrinkagePct.Sign() < 0:
			return nil, fmt.Errorf("apparel: inspection %s binds a negative shrinkage specification", i.InspectionID)
		case i.SpecColorFastnessGradeMin != "" && !slices.Contains(grades, i.SpecColorFastnessGradeMin):
			return nil, fmt.Errorf("apparel: inspection %s binds the unknown colour fastness grade %q", i.InspectionID, i.SpecColorFastnessGradeMin)
		case i.SpecColorFastnessGradeMin != "" && slices.ContainsFunc(i.Checks, func(c plugin.ApparelCheck) bool {
			return c.ColorFastnessGrade != "" && !slices.Contains(grades, c.ColorFastnessGrade)
		}):
			return nil, fmt.Errorf("apparel: inspection %s states a colour fastness grade the grey scale does not have", i.InspectionID)
		}
	}
	var out []plugin.Finding
	reject := func(rule, path, message string, evidence []string) {
		out = append(out, plugin.Finding{RuleID: rule, Verdict: plugin.VerdictReject, Code: qltapi.CodeQualityReleaseExceedsConforming,
			Path: path, Message: message, EvidenceIDs: slices.Clone(evidence)})
	}
	for _, i := range inspections {
		if !i.Own {
			continue
		}
		if i.Unchecked {
			reject(RuleInspectionChecks, "/inspections/"+i.InspectionID+"/apparel_checks", "Inspection "+i.InspectionID+
				" states no apparel checks: the shrinkage and the measurement tolerance of its goods were not measured and their dye lot is unknown", nil)
			continue
		}
		for n, c := range i.Checks {
			at := "/inspections/" + i.InspectionID + "/apparel_checks/" + strconv.Itoa(n)
			lot := "dye lot " + c.DyeLotNo + " of inspection " + i.InspectionID
			shrinkage := func(member, direction string, measured *kernel.Decimal, spec kernel.Decimal) {
				switch {
				case measured == nil:
					reject(RuleInspectionShrinkage, at+"/"+member, "The "+direction+" shrinkage of "+lot+" was not measured", c.EvidenceIDs)
				case measured.Cmp(spec) > 0:
					reject(RuleInspectionShrinkage, at+"/"+member, "The "+direction+" shrinkage of "+lot+" is "+measured.String()+
						" %, above the style's "+spec.String()+" %", c.EvidenceIDs)
				}
			}
			shrinkage("measured_warp_shrinkage_pct", "warp", c.WarpShrinkagePct, i.SpecWarpShrinkagePct)
			shrinkage("measured_weft_shrinkage_pct", "weft", c.WeftShrinkagePct, i.SpecWeftShrinkagePct)
			switch {
			case c.MeasurementTolerancePass == nil:
				reject(RuleInspectionMeasurement, at+"/measurement_tolerance_pass", "The measurement tolerance of "+lot+" was not judged", c.EvidenceIDs)
			case !*c.MeasurementTolerancePass:
				reject(RuleInspectionMeasurement, at+"/measurement_tolerance_pass", "The measurements of "+lot+" are outside the tolerance", c.EvidenceIDs)
			}
			switch least := i.SpecColorFastnessGradeMin; {
			case least == "":
			case c.ColorFastnessGrade == "":
				reject(RuleInspectionColorFastness, at+"/color_fastness_grade", "The colour fastness of "+lot+" was not measured; the style asks for grade "+
					least+" or better", c.EvidenceIDs)
			case slices.Index(grades, c.ColorFastnessGrade) < slices.Index(grades, least):
				reject(RuleInspectionColorFastness, at+"/color_fastness_grade", "The colour fastness of "+lot+" is grade "+c.ColorFastnessGrade+
					", below the style's "+least, c.EvidenceIDs)
			}
		}
	}
	// One order, style and colour, over every size and subject.
	type colour struct{ order, item, color string }
	type lots struct {
		own      string // the first own inspection of the colour, where the finding points
		required bool
		open     []string // dye lots no concession covers
	}
	groups := map[colour]*lots{}
	var keys []colour
	for _, i := range inspections {
		if i.Unchecked {
			continue // it names no style, colour or lot; RuleInspectionChecks refused it above
		}
		k := colour{i.OrderID, i.ItemID, i.ColorCode}
		g, ok := groups[k]
		if !ok {
			g = &lots{}
			groups[k] = g
			keys = append(keys, k)
		}
		if i.Own {
			if g.own == "" {
				g.own = i.InspectionID
			}
			if i.DyeLotPolicy != plugin.DyeLotNone {
				g.required = true
			}
		}
		if i.Concession {
			continue
		}
		for _, c := range i.Checks {
			if !slices.Contains(g.open, c.DyeLotNo) {
				g.open = append(g.open, c.DyeLotNo)
			}
		}
	}
	slices.SortFunc(keys, func(a, b colour) int {
		if c := strings.Compare(a.order, b.order); c != 0 {
			return c
		}
		if c := strings.Compare(a.item, b.item); c != 0 {
			return c
		}
		return strings.Compare(a.color, b.color)
	})
	for _, k := range keys {
		g := groups[k]
		if g.own == "" || !g.required || len(g.open) < 2 {
			continue
		}
		slices.Sort(g.open)
		reject(RuleInspectionDyeLot, "/inspections/"+g.own+"/apparel_checks", "Colour "+k.color+" of style "+k.item+" comes from the dye lots "+
			strings.Join(g.open, ", ")+"; the style asks for one dye lot per colour, and no concession covers the others", nil)
	}
	return out, nil
}
