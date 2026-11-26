package application

import (
	"context"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/inspection"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Apparel inspections (WBS S7-03, apparel plugin design 5.4, ADR-BR-EXT-004, APP-D02, APP-T10).
//
// inspection.record takes apparel_checks only for a subject PUR states as serving an apparel order
// (DOCUMENT_PROFILE_MISMATCH otherwise) and only while the process holds the apparel inspection
// validator (PLUGIN_NOT_ENABLED otherwise: checks nothing would judge are not accepted). It reads
// the style cell from CAT through the port ApparelItems before its transaction and binds it with
// the checks. The command does not ask the plugin platform whether the plugin is active: a plugin
// that drains lets work in flight finish (design 7.1).
//
// quality_release.grant, after QLT-INV-001 passed, hands the apparel checks of the subject's valid
// inspections — and the dye lots of the valid inspections of the same order, style and colour on
// other subjects, read without a lock inside the transaction — to the validator, a pure function,
// and refuses on its first finding that is not a pass. The validator only adds refusals.

// ApparelItems is QLT's port for the style a recording with apparel checks names. QLT has no
// Context Map edge to CAT, so the composition root adapts CAT's style read to it; QLT asks before
// its own transaction.
type ApparelItems interface {
	// ResolveApparelItem says what CAT shows the caller of style itemID for the SKU specification
	// (skuID, specRevision).
	ResolveApparelItem(ctx context.Context, itemID, skuID string, specRevision int64) (ApparelItem, error)
}

// ApparelItem is CAT's answer: Found false for a style the caller does not read; otherwise whether
// it is an apparel style (Apparel) with a confirmed revision (Confirmed, Revision) that holds the
// SKU specification (Holds), and then the cell's colour and size, the style's dye lot policy and
// its warp and weft shrinkage specification in percent (kernel.QuantityFormat).
type ApparelItem struct {
	Found            bool
	Apparel          bool
	Confirmed        bool
	Holds            bool
	ItemID           string
	Revision         int64
	ColorCode        string
	SizeCode         string
	DyeLotPolicy     string
	WarpShrinkagePct string
	WeftShrinkagePct string
}

// apparelFact is CAT's answer as the rules read it. A cell whose specification QLT cannot read is
// not held.
func apparelFact(a ApparelItem) *inspection.ApparelItemFact {
	f := &inspection.ApparelItemFact{Found: a.Found, Apparel: a.Apparel, Confirmed: a.Confirmed, Holds: a.Holds,
		Item: inspection.ApparelItem{ItemID: a.ItemID, Revision: a.Revision, ColorCode: a.ColorCode, SizeCode: a.SizeCode, DyeLotPolicy: a.DyeLotPolicy}}
	if !f.Holds {
		return f
	}
	warp, okWarp := api.ShrinkagePct(a.WarpShrinkagePct)
	weft, okWeft := api.ShrinkagePct(a.WeftShrinkagePct)
	switch a.DyeLotPolicy {
	case plugin.DyeLotNone, plugin.DyeLotSameColor, plugin.DyeLotSameOrder:
	default:
		okWarp = false
	}
	if !okWarp || !okWeft || a.Revision < 1 || !kernel.ValidIdentifier(a.ColorCode) || !kernel.ValidIdentifier(a.SizeCode) {
		f.Holds = false
		return f
	}
	f.Item.SpecWarp, f.Item.SpecWeft = warp, weft
	return f
}

// apparelChecks are the checks of cmd as the rules read them; Validate checked their form.
func apparelChecks(cmd api.RecordInspection) []inspection.ApparelCheck {
	out := make([]inspection.ApparelCheck, 0, len(cmd.ApparelChecks))
	for _, c := range cmd.ApparelChecks {
		k := inspection.ApparelCheck{DyeLotNo: c.DyeLotNo, Grade: c.ColorFastnessGrade, Evidence: slices.Clone(c.EvidenceIDs)}
		if d, ok := api.ShrinkagePct(c.MeasuredWarpShrinkagePct); ok && c.MeasuredWarpShrinkagePct != "" {
			k.Warp = &d
		}
		if d, ok := api.ShrinkagePct(c.MeasuredWeftShrinkagePct); ok && c.MeasuredWeftShrinkagePct != "" {
			k.Weft = &d
		}
		if p := c.MeasurementTolerancePass; p != nil {
			pass := *p
			k.Pass = &pass
		}
		out = append(out, k)
	}
	return out
}

// validator returns the registered apparel inspection validator, or nil.
func (s Service) validator() plugin.InspectionValidator {
	v := s.Upstream.Inspection
	if v == nil || v.DocumentProfile() != plugin.ProfileApparel {
		return nil
	}
	return v
}

// admitApparel decides whether a recording may state apparel checks on a subject of profile:
// DOCUMENT_PROFILE_MISMATCH for a subject PUR does not state as apparel, PLUGIN_NOT_ENABLED without
// the validator, DEPENDENCY_NOT_SUPPORTED without CAT's styles.
func (s Service) admitApparel(profile string) error {
	const at = "/args/apparel_checks"
	switch {
	case profile != string(plugin.ProfileApparel):
		return kernel.RejectAs(plugin.CodeDocumentProfileMismatch, kernel.CategoryInvalid, at,
			"Apparel checks are recorded on a subject of an apparel order")
	case s.validator() == nil:
		return plugin.NotEnabled(at)
	case s.Upstream.Items == nil:
		return api.Reject(api.CodeDependencyNotSupported, "/args/apparel_item_id", "CAT's styles are not wired")
	}
	return nil
}

func apparelInput(i *inspection.Inspection, own bool) plugin.ApparelInspection {
	a := i.Apparel
	out := plugin.ApparelInspection{InspectionID: i.ID, Own: own, OrderID: i.Subject.OrderID, ItemID: a.Item.ItemID, ItemRevision: a.Item.Revision,
		ColorCode: a.Item.ColorCode, SizeCode: a.Item.SizeCode, DyeLotPolicy: a.Item.DyeLotPolicy, SpecWarpShrinkagePct: a.Item.SpecWarp,
		SpecWeftShrinkagePct: a.Item.SpecWeft, Concession: i.Conceded().Sign() > 0}
	for _, c := range a.Checks {
		out.Checks = append(out.Checks, plugin.ApparelCheck{DyeLotNo: c.DyeLotNo, ColorFastnessGrade: c.Grade, WarpShrinkagePct: c.Warp,
			WeftShrinkagePct: c.Weft, MeasurementTolerancePass: c.Pass, EvidenceIDs: slices.Clone(c.Evidence)})
	}
	return out
}

// judgeApparel runs inspection.validate.v1 for a release of subject on its inspections, which the
// caller holds FOR UPDATE: the valid inspections at the subject's specification that carry apparel
// checks, with the valid inspections of the same order, style and colour on other subjects. A
// subject without such an inspection is not judged. Without the validator the release is refused
// (PLUGIN_NOT_ENABLED): checks nobody judges never count as passed. The first finding that is not a
// pass refuses the release with its code when QLT declares it, INVALID_STATE otherwise.
func (s Service) judgeApparel(ctx context.Context, exec bentopg.Executor, subject *inspection.Subject, inspections []*inspection.Inspection) error {
	spec := subject.Spec()
	var in plugin.InspectionValidationInput
	type colour struct{ item, color string }
	var colours []colour
	for _, i := range inspections {
		if !i.Counts(spec) || i.Apparel == nil {
			continue
		}
		in.Inspections = append(in.Inspections, apparelInput(i, true))
		if k := (colour{i.Apparel.Item.ItemID, i.Apparel.Item.ColorCode}); !slices.Contains(colours, k) {
			colours = append(colours, k)
		}
	}
	if len(in.Inspections) == 0 {
		return nil
	}
	v := s.validator()
	if v == nil {
		return plugin.NotEnabled("/args/subject")
	}
	for _, k := range colours {
		others, err := postgres.LoadColourInspections(ctx, exec, scope(ctx), subject.OrderID, k.item, k.color, subject.Ref)
		if err != nil {
			return err
		}
		for _, o := range others {
			in.Inspections = append(in.Inspections, apparelInput(o, false))
		}
	}
	findings, err := v.ValidateInspection(in)
	if err != nil {
		return err
	}
	for _, f := range findings {
		if f.Verdict == plugin.VerdictPass {
			continue
		}
		path := f.Path
		if path == "" {
			path = "/args/subject"
		}
		if _, ok := api.Category(f.Code); ok {
			return api.Reject(f.Code, path, f.Message)
		}
		return kernel.Reject(kernel.CodeInvalidState, path, f.Message)
	}
	return nil
}

func apparelView(a *inspection.Apparel) *api.ApparelView {
	if a == nil {
		return nil
	}
	v := &api.ApparelView{Item: api.ApparelItemBinding{ItemID: a.Item.ItemID, ItemRevision: a.Item.Revision, ColorCode: a.Item.ColorCode,
		SizeCode: a.Item.SizeCode, DyeLotPolicy: a.Item.DyeLotPolicy, SpecWarpShrinkagePct: postgres.Text(a.Item.SpecWarp),
		SpecWeftShrinkagePct: postgres.Text(a.Item.SpecWeft)}}
	for _, c := range a.Checks {
		k := api.ApparelCheckView{DyeLotNo: c.DyeLotNo, ColorFastnessMeasured: c.Grade != "", ColorFastnessGrade: c.Grade,
			WarpShrinkageMeasured: c.Warp != nil, WeftShrinkageMeasured: c.Weft != nil, MeasurementToleranceMeasured: c.Pass != nil,
			EvidenceIDs: slices.Clone(c.Evidence)}
		if c.Warp != nil {
			k.MeasuredWarpShrinkagePct = postgres.Text(*c.Warp)
		}
		if c.Weft != nil {
			k.MeasuredWeftShrinkagePct = postgres.Text(*c.Weft)
		}
		if c.Pass != nil {
			pass := *c.Pass
			k.MeasurementTolerancePass = &pass
		}
		v.Checks = append(v.Checks, k)
	}
	return v
}
