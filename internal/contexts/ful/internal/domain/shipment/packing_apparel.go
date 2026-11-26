package shipment

import (
	"slices"
	"strconv"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The apparel members of a packing record (WBS S7-03; apparel design 5.4, APP-D04, APP-D06): the
// assortment rule, the carton specification and the container. The rules that judge them are the
// industry plugin's packing.validate.v1, a pure function the application calls with what this
// package gives it; this package says which shipments take the members and what a record keeps.

// The document profiles of a shipment, the modes of an assortment and the container types.
const (
	ProfileGeneric = "generic"
	ProfileApparel = "apparel"

	AssortmentRatio = "ratio"
	AssortmentSolid = "solid"

	ContainerLCL = "LCL"
)

// SizeUnits is the units of one size a full ratio carton holds of each colour in it.
type SizeUnits struct {
	SizeCode string
	Units    kernel.Decimal
}

// Assortment is the assortment rule: the CAT style whose matrix gives the lines their colour and
// size (ItemRevision is the confirmed revision read), Mode ratio with Sizes or Mode solid with Units
// per carton, whether a declared remainder carton is allowed and whether a carton holds one dye lot.
type Assortment struct {
	ItemID         string
	ItemRevision   int64
	Mode           string
	Sizes          []SizeUnits
	Units          *kernel.Decimal
	AllowRemainder bool
	SameDyeLot     bool
}

// CartonSpec is the carton: outer dimensions in centimetres, net and gross weight of a full carton
// in kilograms.
type CartonSpec struct {
	Length kernel.Decimal
	Width  kernel.Decimal
	Height kernel.Decimal
	Net    kernel.Decimal
	Gross  kernel.Decimal
}

// ContainerSpec is the POL container_spec revision a full container was checked against: its ID,
// revision and content hash, the container type it describes and its net volume (CBM) and payload
// (KG).
type ContainerSpec struct {
	ID        string
	Revision  int64
	Hash      string
	Type      string
	NetVolume kernel.Decimal
	Payload   kernel.Decimal
}

// LineVariant is the colour and size of a shipment line's SKU in the assortment's style.
type LineVariant struct {
	LineID    string
	ColorCode string
	SizeCode  string
}

// ApparelPacking is what an apparel packing record states — each of Assortment, Carton and
// ContainerType may be absent — with the facts it was validated on: Variants, the colour and size of
// every line (with an assortment), Container, the POL revision of a full container (nil for LCL or
// none), and PluginID, the plugin whose validator passed it.
type ApparelPacking struct {
	Assortment    *Assortment
	Carton        *CartonSpec
	ContainerType string
	Container     *ContainerSpec
	Variants      []LineVariant
	PluginID      string
}

// Apparel reports whether the shipment's document profile is apparel.
func (s *Shipment) Apparel() bool { return s.DocumentProfile == ProfileApparel }

// StyleVariant is one cell of a style's confirmed matrix: a SKU with its colour and size.
type StyleVariant struct {
	SkuID     string
	ColorCode string
	SizeCode  string
}

// StyleFact is what CAT says of a style: its document profile and the matrix of its current
// confirmed revision (Revision; 0 when it has none).
type StyleFact struct {
	ItemID          string
	DocumentProfile string
	Revision        int64
	Variants        []StyleVariant
}

// Variants returns the colour and size of every line of s in style f, in line order: a line whose
// SKU the matrix does not hold has neither, which the validator refuses. The style must be one the
// packer reads (f nil: REFERENCE_INVALID at /args/assortment/item_id), of the apparel profile
// (DOCUMENT_PROFILE_MISMATCH) and confirmed (REFERENCE_INVALID).
func (s *Shipment) Variants(f *StyleFact) ([]LineVariant, error) {
	const at = "/args/assortment/item_id"
	switch {
	case f == nil:
		return nil, Reject(kernel.CodeReferenceInvalid, at, "No style the actor reads")
	case f.DocumentProfile != ProfileApparel:
		return nil, kernel.RejectAs(CodeDocumentProfileMismatch, kernel.CategoryInvalid, at, "The style is not an apparel style")
	case f.Revision < 1:
		return nil, Reject(kernel.CodeReferenceInvalid, at, "The style has no confirmed revision")
	}
	out := make([]LineVariant, 0, len(s.Lines))
	for _, l := range s.Lines {
		v := LineVariant{LineID: l.ID}
		if i := slices.IndexFunc(f.Variants, func(x StyleVariant) bool { return x.SkuID == l.SkuID }); i >= 0 {
			v.ColorCode, v.SizeCode = f.Variants[i].ColorCode, f.Variants[i].SizeCode
		}
		out = append(out, v)
	}
	return out, nil
}

// CodeDocumentProfileMismatch (422) is the platform's code for a member or a reference of another
// document profile than the shipment's (plugin.CodeDocumentProfileMismatch).
const CodeDocumentProfileMismatch = "DOCUMENT_PROFILE_MISMATCH"

// CheckContainer judges the POL container_spec revision a full container names: one the packer reads
// and in force (POL's refusal otherwise, given as refused), a container_spec of the container type
// stated (REFERENCE_INVALID at /args/container_spec_ref).
func CheckContainer(containerType string, spec *ContainerSpec, refused error) (*ContainerSpec, error) {
	const at = "/args/container_spec_ref"
	switch {
	case refused != nil:
		return nil, refused
	case spec == nil:
		return nil, Reject(kernel.CodeReferenceInvalid, at, "No container specification the actor reads")
	case spec.Type != containerType:
		return nil, Reject(kernel.CodeReferenceInvalid, at, "The container specification is of a "+spec.Type+", the packing names a "+containerType)
	case spec.NetVolume.Sign() <= 0 || spec.Payload.Sign() <= 0:
		return nil, Reject(kernel.CodeReferenceInvalid, at, "The container specification states no capacity")
	}
	return spec, nil
}

// Packable is what Pack checks before it counts quantities: the shipment prepared at expected, the
// evidence readable, the contents naming lines of the shipment. An apparel record is validated
// between Packable and PackApparel.
func (s *Shipment) Packable(expected int64, packages []Package, evidence []string, found map[string]bool) error {
	if err := s.open(expected); err != nil {
		return err
	}
	if err := Readable(evidence, found, "/args/evidence_ids"); err != nil {
		return err
	}
	for i, p := range packages {
		for j, c := range p.Contents {
			if _, _, ok := s.Line(c.LineID); !ok {
				return Reject(kernel.CodeReferenceInvalid, "/args/packages/"+strconv.Itoa(i)+"/contents/"+strconv.Itoa(j)+"/line_id",
					"The shipment has no such line")
			}
		}
	}
	return nil
}

// PackApparel is Pack for a record with apparel members the industry plugin's validator passed:
// the record keeps them. A shipment of another profile takes none (DOCUMENT_PROFILE_MISMATCH at
// /args/shipment_id: the caller refuses the members before it validates them).
func (s *Shipment) PackApparel(kind string, expected int64, packages []Package, apparel *ApparelPacking, evidence []string, found map[string]bool,
	act Act) (*Packing, error) {
	if apparel != nil && !s.Apparel() {
		return nil, kernel.RejectAs(CodeDocumentProfileMismatch, kernel.CategoryInvalid, "/args/shipment_id",
			"A "+s.DocumentProfile+" shipment states no assortment, carton specification or container")
	}
	rec, err := s.Pack(kind, expected, packages, evidence, found, act)
	if err != nil {
		return nil, err
	}
	rec.Apparel = apparel
	return rec, nil
}
