package inspection

import (
	"slices"
	"strconv"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The apparel part of an inspection (WBS S7-03, apparel plugin design 5.4, APP-D02, APP-T10): what
// the inspection recorded of each dye lot of the inspected goods, and the style cell it was judged
// against as CAT showed it then. The rules that judge the values are the apparel plugin's
// (inspection.validate.v1), applied when a quality release is granted; this package keeps the
// record and what "not measured" means: a nil value, never zero and never a pass.

// ApparelCheck is what an inspection recorded of one dye lot. Grade is the colour fastness grade
// ("" not measured), Warp and Weft the washed shrinkage in percent (nil not measured), Pass whether
// the measurements are within the tolerance (nil not judged).
type ApparelCheck struct {
	DyeLotNo string
	Grade    string
	Warp     *kernel.Decimal
	Weft     *kernel.Decimal
	Pass     *bool
	Evidence []string
}

// ApparelItem is a style cell: the CAT style at its confirmed revision, the colour and size of one
// SKU specification in it, the style's dye lot policy, its warp and weft shrinkage specification in
// percent and the lowest colour fastness grade it accepts ("" when it asks for none).
type ApparelItem struct {
	ItemID       string
	Revision     int64
	ColorCode    string
	SizeCode     string
	DyeLotPolicy string
	SpecWarp     kernel.Decimal
	SpecWeft     kernel.Decimal
	SpecGradeMin string
}

// Apparel is the apparel part of an inspection: the style cell it binds and its checks, in the
// order they were stated.
type Apparel struct {
	Item   ApparelItem
	Checks []ApparelCheck
}

// ApparelItemFact is what CAT says of the style a recording names, for the subject's SKU
// specification: Found false when the recorder reads no such style; otherwise whether the style is
// an apparel style with a confirmed revision (Confirmed) and whether that revision holds the SKU
// specification (Holds), and then the cell.
type ApparelItemFact struct {
	Found     bool
	Apparel   bool
	Confirmed bool
	Holds     bool
	Item      ApparelItem
}

// bindApparel returns the apparel part of a recording of req, or nil when it states no apparel
// check. It refuses a style the recorder does not read, that is not a confirmed apparel style or
// that does not hold the subject's SKU specification (REFERENCE_INVALID at /args/apparel_item_id),
// and evidence of a check the recorder does not read (REFERENCE_INVALID). That the subject serves an
// apparel order and that a validator is registered is the application's to decide before.
func bindApparel(req Request, in Inputs) (*Apparel, error) {
	if len(req.ApparelChecks) == 0 {
		return nil, nil
	}
	const at = "/args/apparel_item_id"
	f := in.ApparelItem
	switch {
	case f == nil || !f.Found || f.Item.ItemID != req.ApparelItemID:
		return nil, fail(kernel.CodeReferenceInvalid, at, "No style the actor reads")
	case !f.Apparel:
		return nil, fail(kernel.CodeReferenceInvalid, at, "The style is not an apparel style")
	case !f.Confirmed:
		return nil, fail(kernel.CodeReferenceInvalid, at, "The style has no confirmed revision")
	case !f.Holds:
		return nil, fail(kernel.CodeReferenceInvalid, at, "The style's confirmed revision does not hold the subject's SKU specification")
	}
	a := &Apparel{Item: f.Item}
	for n, c := range req.ApparelChecks {
		if err := Readable(c.Evidence, in.Sources, "/args/apparel_checks/"+strconv.Itoa(n)+"/evidence_ids"); err != nil {
			return nil, err
		}
		c.Evidence = slices.Clone(c.Evidence)
		a.Checks = append(a.Checks, c)
	}
	return a, nil
}

// Sources returns every EVD source the checks of a cite, in the order stated.
func (a *Apparel) Sources() []string {
	if a == nil {
		return nil
	}
	var out []string
	for _, c := range a.Checks {
		for _, id := range c.Evidence {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}
