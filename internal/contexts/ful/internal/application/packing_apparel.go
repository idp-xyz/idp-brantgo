package application

import (
	"context"
	"fmt"
	"strconv"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The apparel members of packing.plan and packing.record_actual (WBS S7-03; apparel design 5.4,
// ADR-BR-EXT-004). A record of an apparel shipment is judged by the industry plugin's
// packing.validate.v1, a pure function: FUL reads what it needs — the style's matrix from CAT and
// the container specification from POL before its transaction — and hands it over as typed values.
// A generic shipment states none of the members and is packed as before.

// Style is what CAT says of a style: its document profile, its current confirmed revision (0: none)
// and that revision's matrix.
type Style struct {
	ItemID          string
	DocumentProfile string
	Revision        int64
	Variants        []StyleVariant
}

// StyleVariant is one cell of a style's matrix: a SKU with its colour and size.
type StyleVariant struct {
	SkuID     string
	ColorCode string
	SizeCode  string
}

// Styles is FUL's read of CAT's style matrix: the colour and size of each SKU of the style an
// assortment names. CAT is not an upstream FUL imports (the Context Map has no CAT→FUL relationship),
// so internal/bootstrap adapts CAT's style read to this port; nil refuses an assortment
// (DEPENDENCY_NOT_SUPPORTED). ResolveStyle is asked before FUL's transaction, as the acting actor;
// a style the actor does not read is nil.
type Styles interface {
	ResolveStyle(ctx context.Context, itemID string) (*Style, error)
}

// apparelFacts is what packCommand read before its transaction for the apparel members.
type apparelFacts struct {
	style     *shipment.StyleFact
	container *shipment.ContainerSpec
	refused   error // POL's verdict on the container specification, at its path
}

// readApparel reads the style of the assortment and the container specification the members name.
func (s Service) readApparel(ctx context.Context, a api.ApparelPacking) (apparelFacts, error) {
	var f apparelFacts
	if r := a.Assortment; r != nil && s.Upstream.Styles != nil {
		st, err := s.Upstream.Styles.ResolveStyle(ctx, r.ItemID)
		if err != nil {
			return f, err
		}
		if st != nil {
			f.style = &shipment.StyleFact{ItemID: st.ItemID, DocumentProfile: st.DocumentProfile, Revision: st.Revision}
			for _, v := range st.Variants {
				f.style.Variants = append(f.style.Variants, shipment.StyleVariant(v))
			}
		}
	}
	if r := a.ContainerSpecRef; r != nil {
		var err error
		if f.container, f.refused, err = s.readContainer(ctx, *r); err != nil {
			return f, err
		}
	}
	return f, nil
}

const atContainerSpec = "/args/container_spec_ref"

// readContainer reads the POL container_spec revision r names (nil for one the actor does not read or
// that states no capacity) and POL's refusal of it now, before the transaction (ConfigRef v1, R49).
func (s Service) readContainer(ctx context.Context, r api.ConfigRef) (spec *shipment.ContainerSpec, refused, err error) {
	ref := polRef(r)
	got, err := s.Upstream.Documents.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{ref}, s.Clock.Now())
	if err != nil {
		return nil, nil, err
	}
	rc, ok := got[ref]
	if !ok {
		return nil, nil, nil
	}
	if d := rc.Data.ContainerSpec; d != nil {
		volume, okV := api.Quantity(d.NetVolumeCbm)
		payload, okP := api.Quantity(d.PayloadKg)
		if okV && okP {
			spec = &shipment.ContainerSpec{ID: rc.Ref.ConfigID, Revision: rc.Ref.Revision, Hash: rc.ContentHash, Type: d.ContainerType,
				NetVolume: volume, Payload: payload}
		}
	}
	return spec, rc.Check(atContainerSpec), nil
}

// guardContainer refuses, at path at, container specification spec when it is no longer in force or no
// longer the one read (ConfigGuard v1 with FUL's executor, which keeps the revision FOR SHARE until FUL
// commits; another content hash is REFERENCE_STALE).
func (s Service) guardContainer(ctx context.Context, exec bentopg.Executor, spec shipment.ContainerSpec, at string) error {
	v, err := s.Upstream.Documents.Configs.GuardConfig(ctx, exec, polRef(api.ConfigRef{Kind: api.KindContainerSpec, ID: spec.ID, Revision: spec.Revision}),
		s.Clock.Now())
	if err != nil {
		return err
	}
	if err = v.Check(at); err != nil {
		return err
	}
	if v.ContentHash != spec.Hash {
		return shipment.Reject(shipment.CodeReferenceStale, at, "The container specification's content hash is not the one read")
	}
	return nil
}

// profileMismatch refuses the first apparel member a generic shipment's packing states.
func profileMismatch(a api.ApparelPacking, ps []api.Package) error {
	path := "/args/packages"
	switch {
	case a.Assortment != nil:
		path = "/args/assortment"
	case a.CartonSpec != nil:
		path = "/args/carton_spec"
	case a.ContainerType != "":
		path = "/args/container_type"
	case a.ContainerSpecRef != nil:
		path = "/args/container_spec_ref"
	default:
	find:
		for i, p := range ps {
			if p.Remainder {
				path = "/args/packages/" + strconv.Itoa(i) + "/remainder"
				break
			}
			for j, c := range p.Contents {
				if c.DyeLotNo != "" {
					path = "/args/packages/" + strconv.Itoa(i) + "/contents/" + strconv.Itoa(j) + "/dye_lot_no"
					break find
				}
			}
		}
	}
	return kernel.RejectAs(plugin.CodeDocumentProfileMismatch, kernel.CategoryInvalid, path,
		"Only an apparel shipment states an assortment, a carton specification, a container, a remainder carton or a dye lot")
}

// apparelPacking builds what the record keeps of the apparel members a, judging the facts read
// before the transaction: the style gives every line its colour and size (shipment.Variants), and a
// full container's POL revision is the one read, in force now (guardContainer).
func (h *packCommand) apparelPacking(ctx context.Context, exec bentopg.Executor, s *shipment.Shipment, validator plugin.PackingValidator) (*shipment.ApparelPacking,
	error) {
	a := h.apparel
	out := &shipment.ApparelPacking{ContainerType: a.ContainerType, PluginID: validator.PluginID()}
	if r := a.Assortment; r != nil {
		if h.s.Upstream.Styles == nil {
			return nil, shipment.Reject(shipment.CodeDependencyNotSupported, "/args/assortment/item_id", "CAT's styles are not wired to FUL")
		}
		variants, err := s.Variants(h.facts.style)
		if err != nil {
			return nil, err
		}
		as := &shipment.Assortment{ItemID: r.ItemID, ItemRevision: h.facts.style.Revision, Mode: r.Mode, AllowRemainder: r.AllowRemainderCarton,
			SameDyeLot: r.SameDyeLotPerCarton}
		for _, z := range r.Sizes {
			as.Sizes = append(as.Sizes, shipment.SizeUnits{SizeCode: z.SizeCode, Units: decimal(z.UnitsPerCarton)})
		}
		if r.UnitsPerCarton != "" {
			u := decimal(r.UnitsPerCarton)
			as.Units = &u
		}
		out.Assortment, out.Variants = as, variants
	}
	if c := a.CartonSpec; c != nil {
		out.Carton = &shipment.CartonSpec{Length: decimal(c.LengthCm), Width: decimal(c.WidthCm), Height: decimal(c.HeightCm),
			Net: decimal(c.NetWeightKg), Gross: decimal(c.GrossWeightKg)}
	}
	if api.FullContainer(a.ContainerType) {
		spec, err := shipment.CheckContainer(a.ContainerType, h.facts.container, h.facts.refused)
		if err != nil {
			return nil, err
		}
		if err = h.s.guardContainer(ctx, exec, *spec, atContainerSpec); err != nil {
			return nil, err
		}
		out.Container = spec
	}
	return out, nil
}

// validationInput is the record as packing.validate.v1 takes it.
func validationInput(kind string, s *shipment.Shipment, packages []shipment.Package, a *shipment.ApparelPacking) plugin.PackingValidationInput {
	in := plugin.PackingValidationInput{Kind: plugin.PackingPlan}
	if kind == shipment.KindActual {
		in.Kind = plugin.PackingActual
	}
	for _, l := range s.Lines {
		line := plugin.PackingLine{LineID: l.ID, Quantity: l.Quantity}
		if a != nil {
			for _, v := range a.Variants {
				if v.LineID == l.ID {
					line.ColorCode, line.SizeCode = v.ColorCode, v.SizeCode
				}
			}
		}
		in.Lines = append(in.Lines, line)
	}
	for _, p := range packages {
		k := plugin.PackingPackage{Cartons: p.Cartons, Remainder: p.Remainder, GrossWeightKg: p.Gross, NetWeightKg: p.Net, VolumeCbm: p.Volume}
		for _, c := range p.Contents {
			k.Contents = append(k.Contents, plugin.PackingContent{LineID: c.LineID, QuantityPerCarton: c.PerCarton, DyeLotNo: c.DyeLot})
		}
		in.Packages = append(in.Packages, k)
	}
	if a == nil {
		return in
	}
	if r := a.Assortment; r != nil {
		in.Assortment = &plugin.PackingAssortment{Mode: r.Mode, AllowRemainderCarton: r.AllowRemainder, SameDyeLotPerCarton: r.SameDyeLot}
		for _, z := range r.Sizes {
			in.Assortment.Sizes = append(in.Assortment.Sizes, plugin.PackingSizeUnits{SizeCode: z.SizeCode, UnitsPerCarton: z.Units})
		}
		if r.Units != nil {
			in.Assortment.UnitsPerCarton = *r.Units
		}
	}
	if c := a.Carton; c != nil {
		in.Carton = &plugin.PackingCarton{LengthCm: c.Length, WidthCm: c.Width, HeightCm: c.Height, NetWeightKg: c.Net, GrossWeightKg: c.Gross}
	}
	if k := a.Container; k != nil {
		in.Container = &plugin.PackingContainer{ContainerType: k.Type, NetVolumeCbm: k.NetVolume, PayloadKg: k.Payload}
	}
	return in
}

// refusal turns the validator's findings into FUL's refusal: the first finding that is not a pass,
// with its code at its path. Packing has no approval that waives a finding, so one that requires
// approval refuses as well. A code FUL does not declare is an error, never a pass.
func refusal(findings []plugin.Finding) error {
	for _, f := range findings {
		if f.Verdict == plugin.VerdictPass {
			continue
		}
		if _, ok := shipment.Codes[f.Code]; !ok {
			return fmt.Errorf("ful: packing.validate.v1 gave finding %s with the undeclared code %q", f.RuleID, f.Code)
		}
		path := f.Path
		if path == "" {
			path = "/args/packages"
		}
		return shipment.Reject(f.Code, path, f.Message)
	}
	return nil
}

// packApparel records the packing of an apparel shipment, or refuses the apparel members of a
// generic one. The caller holds the shipment FOR UPDATE and passed its visibility. It checks, in
// this order: the shipment's state and version, the evidence and the line references
// (shipment.Packable); the profile (DOCUMENT_PROFILE_MISMATCH); that a validator of the profile is
// registered (PLUGIN_NOT_ENABLED: an apparel record is never accepted unchecked); the facts of the
// members; the validator's findings; then it records as Pack does.
func (h *packCommand) packApparel(ctx context.Context, exec bentopg.Executor, s *shipment.Shipment, act shipment.Act) (*shipment.Packing, error) {
	if err := s.Packable(h.expected, h.packages, h.evidence, h.sources); err != nil {
		return nil, err
	}
	if !s.Apparel() {
		return nil, profileMismatch(h.apparel, h.stated)
	}
	validator := h.s.Upstream.Packing
	if validator == nil || string(validator.DocumentProfile()) != s.DocumentProfile {
		return nil, plugin.NotEnabled("/args/shipment_id")
	}
	var apparel *shipment.ApparelPacking
	if h.apparel.Stated(h.stated) {
		var err error
		if apparel, err = h.apparelPacking(ctx, exec, s, validator); err != nil {
			return nil, err
		}
	}
	findings, err := validator.ValidatePacking(validationInput(h.kind, s, h.packages, apparel))
	if err != nil {
		return nil, err
	}
	if err = refusal(findings); err != nil {
		return nil, err
	}
	return s.PackApparel(h.kind, h.expected, h.packages, apparel, h.evidence, h.sources, act)
}
