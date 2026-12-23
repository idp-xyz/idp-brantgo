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
// (DOCUMENT_PROFILE_MISMATCH otherwise; a profile that could not be learned is refused for what it
// is, admitApparel) and only while the process holds the apparel inspection validator
// (PLUGIN_NOT_ENABLED otherwise: checks nothing would judge are not accepted). It reads the style
// cell from CAT through the port ApparelItems before its transaction and binds it with the checks.
// The command does not ask the plugin platform whether the plugin is active: a plugin that drains
// lets work in flight finish (design 7.1). The checks are optional on the recording.
//
// quality_release.grant, after QLT-INV-001 passed, hands every valid inspection of an apparel
// subject — with or without apparel checks — and the dye lots of the valid inspections of the same
// order, style and colour on other subjects to the validator, a pure function, and refuses on its
// first finding that is not a pass (judgeApparel). The validator only adds refusals.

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
// SKU specification (Holds), and then the cell's colour and size, the style's dye lot policy, its
// warp and weft shrinkage specification in percent (kernel.QuantityFormat) and the lowest colour
// fastness grade it accepts (one of api.ColorFastnessGrades, empty when it asks for none).
type ApparelItem struct {
	Found                 bool
	Apparel               bool
	Confirmed             bool
	Holds                 bool
	ItemID                string
	Revision              int64
	ColorCode             string
	SizeCode              string
	DyeLotPolicy          string
	WarpShrinkagePct      string
	WeftShrinkagePct      string
	ColorFastnessGradeMin string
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
	okGrade := a.ColorFastnessGradeMin == "" || slices.Contains(api.ColorFastnessGrades(), a.ColorFastnessGradeMin)
	if !okWarp || !okWeft || !okGrade || a.Revision < 1 || !kernel.ValidIdentifier(a.ColorCode) || !kernel.ValidIdentifier(a.SizeCode) {
		f.Holds = false
		return f
	}
	f.Item.SpecWarp, f.Item.SpecWeft, f.Item.SpecGradeMin = warp, weft, a.ColorFastnessGradeMin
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

// subjectProfile is what the Subjects port said of the document profile of the subject's order:
// its name (generic or apparel, "" when not stated) and, when the port could not learn it, why
// (code REFERENCE_INVALID: it exists and was not readable; DEPENDENCY_NOT_SUPPORTED: the subject's
// owner states none: an MFG composed without TRD's OrderProfile v1).
type subjectProfile struct{ name, code, reason string }

func profileOf(s Subject) subjectProfile {
	return subjectProfile{name: s.DocumentProfile, code: s.ProfileCode, reason: s.ProfileReason}
}

func (p subjectProfile) apparel() bool {
	return p.code == "" && p.name == string(plugin.ProfileApparel)
}

// admitApparel decides whether a recording may state apparel checks on a subject of profile p. A
// profile the port could not learn is refused for what it is, never as a mismatch:
// DEPENDENCY_NOT_SUPPORTED for a subject whose owner states none (an MFG composed without TRD's
// OrderProfile v1), REFERENCE_INVALID for one that was not readable (TRD shows the recorder no such
// order). Then DOCUMENT_PROFILE_MISMATCH for a subject that is not apparel, PLUGIN_NOT_ENABLED
// without the validator, DEPENDENCY_NOT_SUPPORTED without CAT's styles.
func (s Service) admitApparel(p subjectProfile) error {
	const at = "/args/apparel_checks"
	switch {
	case p.code == api.CodeDependencyNotSupported:
		return api.Reject(api.CodeDependencyNotSupported, at, "Apparel checks are not recorded on this subject: "+p.reason)
	case p.code != "":
		return kernel.Reject(kernel.CodeReferenceInvalid, at, "The document profile of the subject's order is not known: "+p.reason)
	case !p.apparel():
		return kernel.RejectAs(plugin.CodeDocumentProfileMismatch, kernel.CategoryInvalid, at,
			"Apparel checks are recorded on a subject of an apparel order")
	case s.validator() == nil:
		return plugin.NotEnabled(at)
	case s.Upstream.Items == nil:
		return api.Reject(api.CodeDependencyNotSupported, "/args/apparel_item_id", "CAT's styles are not wired")
	}
	return nil
}

// apparelInput is inspection i as the validator reads it. An inspection that states no apparel
// checks bound no style cell: it is handed over as Unchecked, which the validator reads as nothing
// measured and the dye lot unknown.
func apparelInput(i *inspection.Inspection, own bool) plugin.ApparelInspection {
	a := i.Apparel
	if a == nil {
		return plugin.ApparelInspection{InspectionID: i.ID, Own: own, OrderID: i.Subject.OrderID, Unchecked: true,
			Concession: i.Conceded().Sign() > 0}
	}
	out := plugin.ApparelInspection{InspectionID: i.ID, Own: own, OrderID: i.Subject.OrderID, ItemID: a.Item.ItemID, ItemRevision: a.Item.Revision,
		ColorCode: a.Item.ColorCode, SizeCode: a.Item.SizeCode, DyeLotPolicy: a.Item.DyeLotPolicy, SpecWarpShrinkagePct: a.Item.SpecWarp,
		SpecWeftShrinkagePct: a.Item.SpecWeft, SpecColorFastnessGradeMin: a.Item.SpecGradeMin, Concession: i.Conceded().Sign() > 0}
	for _, c := range a.Checks {
		out.Checks = append(out.Checks, plugin.ApparelCheck{DyeLotNo: c.DyeLotNo, ColorFastnessGrade: c.Grade, WarpShrinkagePct: c.Warp,
			WeftShrinkagePct: c.Weft, MeasurementTolerancePass: c.Pass, EvidenceIDs: slices.Clone(c.Evidence)})
	}
	return out
}

// judgeApparel runs inspection.validate.v1 for a release of subject on its inspections, which the
// caller holds FOR UPDATE. A subject is judged as apparel when the Subjects port states its order
// as apparel or one of the inspections the release rests on carries apparel checks; then EVERY
// valid inspection at the subject's specification is handed to the validator — one that states no
// apparel checks as Unchecked, never left out — together with the valid inspections of the same
// order, style and colour on other subjects (read without a lock inside the transaction). Stating
// apparel checks is optional on inspection.record and is not a way around the rules at release.
//
//   - Without the validator an apparel release is refused (PLUGIN_NOT_ENABLED at /args/subject):
//     nothing is released unchecked.
//   - A subject whose profile could not be learned because TRD has no such order — a PUR line, or
//     an MFG subcontract operation that names an order nobody prepared yet — is not released on
//     the assumption that it is generic (REFERENCE_INVALID at /args/subject): the order may be
//     prepared as an apparel order afterwards, and the release would stand unjudged.
//   - A subject that is not apparel, or whose owner states no profile at all (an in-memory port,
//     an MFG composed without TRD's OrderProfile v1), is not judged: QLT-INV-001 decided. A
//     subcontract operation of an apparel order is judged like a purchase commitment line (design
//     5.4).
//
// The first finding that is not a pass refuses the release with its code when QLT declares it,
// INVALID_STATE otherwise. The validator only adds refusals.
func (s Service) judgeApparel(ctx context.Context, exec bentopg.Executor, subject *inspection.Subject, p subjectProfile,
	inspections []*inspection.Inspection) error {
	spec := subject.Spec()
	var counted []*inspection.Inspection
	carries := false
	for _, i := range inspections {
		if i.Counts(spec) {
			counted = append(counted, i)
			carries = carries || i.Apparel != nil
		}
	}
	if !p.apparel() && !carries {
		if p.code == kernel.CodeReferenceInvalid {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/subject", "The document profile of the subject's order is not known: "+
				p.reason+"; a release is not granted on it unchecked")
		}
		return nil
	}
	v := s.validator()
	if v == nil {
		return plugin.NotEnabled("/args/subject")
	}
	var in plugin.InspectionValidationInput
	type colour struct{ item, color string }
	var colours []colour
	for _, i := range counted {
		in.Inspections = append(in.Inspections, apparelInput(i, true))
		if i.Apparel == nil {
			continue
		}
		if k := (colour{i.Apparel.Item.ItemID, i.Apparel.Item.ColorCode}); !slices.Contains(colours, k) {
			colours = append(colours, k)
		}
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
		SpecWeftShrinkagePct: postgres.Text(a.Item.SpecWeft), SpecColorFastnessGradeMin: a.Item.SpecGradeMin}}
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
