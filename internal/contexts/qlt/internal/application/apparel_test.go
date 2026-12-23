package application

import (
	"context"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

type fakeValidator struct{ profile plugin.DocumentProfile }

func (fakeValidator) PluginID() string                          { return plugin.ApparelPluginID }
func (v fakeValidator) DocumentProfile() plugin.DocumentProfile { return v.profile }
func (fakeValidator) ValidateInspection(plugin.InspectionValidationInput) ([]plugin.Finding, error) {
	return nil, nil
}

func refusal(err error) string {
	if err == nil {
		return "OK"
	}
	r, ok := kernel.AsRejection(err)
	if !ok {
		return err.Error()
	}
	return r.Code + " " + string(r.Category) + " " + r.Fields[0].Path
}

// WBS S7-03, design 5.4: apparel checks are admitted only on a subject PUR states as apparel, and
// only while the apparel inspection validator and CAT's styles are wired — never unchecked. A
// profile the port does not state is not apparel. A profile the port could not learn is refused for
// what it is and with the port's reason, never as a mismatch: REFERENCE_INVALID when it was not
// readable (TRD shows the recorder no such order), DEPENDENCY_NOT_SUPPORTED when the subject's
// owner states none (MFG's subcontract operations).
func TestApparelChecksAreAdmittedOnlyForAnApparelSubjectWithAValidator(t *testing.T) {
	wired := Service{Upstream: Upstream{Items: struct{ ApparelItems }{}, Inspection: fakeValidator{plugin.ProfileApparel}}}
	named := func(name string) subjectProfile { return subjectProfile{name: name} }
	unread := subjectProfile{code: kernel.CodeReferenceInvalid, reason: "TRD shows the caller no order order.1"}
	unstated := subjectProfile{code: api.CodeDependencyNotSupported, reason: "MFG states none"}
	for _, c := range []struct {
		s       Service
		profile subjectProfile
		want    string
	}{
		{wired, named("apparel"), "OK"},
		{wired, named("generic"), "DOCUMENT_PROFILE_MISMATCH invalid /args/apparel_checks"},
		{wired, named(""), "DOCUMENT_PROFILE_MISMATCH invalid /args/apparel_checks"},
		{wired, unread, "REFERENCE_INVALID invalid /args/apparel_checks"},
		{wired, unstated, "DEPENDENCY_NOT_SUPPORTED invalid /args/apparel_checks"},
		// A reason outranks a name: a port that names apparel and says it could not read it is not believed.
		{wired, subjectProfile{name: "apparel", code: kernel.CodeReferenceInvalid, reason: "x"}, "REFERENCE_INVALID invalid /args/apparel_checks"},
		{Service{Upstream: Upstream{Items: wired.Upstream.Items}}, named("apparel"), "PLUGIN_NOT_ENABLED invalid /args/apparel_checks"},
		{Service{Upstream: Upstream{Items: wired.Upstream.Items, Inspection: fakeValidator{plugin.ProfileGeneric}}}, named("apparel"),
			"PLUGIN_NOT_ENABLED invalid /args/apparel_checks"},
		{Service{Upstream: Upstream{Inspection: fakeValidator{plugin.ProfileApparel}}}, named("apparel"),
			"DEPENDENCY_NOT_SUPPORTED invalid /args/apparel_item_id"},
		// The profile is judged first: a generic subject is told so whatever is wired.
		{Service{}, named("generic"), "DOCUMENT_PROFILE_MISMATCH invalid /args/apparel_checks"},
	} {
		if got := refusal(c.s.admitApparel(c.profile)); got != c.want {
			t.Errorf("%+v: %s, want %s", c.profile, got, c.want)
		}
	}
	// The refusal carries the port's reason, so the recorder reads what happened.
	rej, _ := kernel.AsRejection(wired.admitApparel(unread))
	if rej == nil || rej.Fields[0].Reason != "The document profile of the subject's order is not known: TRD shows the caller no order order.1" {
		t.Fatalf("%+v", rej)
	}
	rej, _ = kernel.AsRejection(wired.admitApparel(unstated))
	if rej == nil || rej.Fields[0].Reason != "Apparel checks are not recorded on this subject: MFG states none" {
		t.Fatalf("%+v", rej)
	}
	// Neither port is needed by a process that records no apparel checks. (POL's number.issue is,
	// since S7-12: every inspection report takes its number.)
	if (Upstream{}).Complete() || !(Upstream{Subjects: NotWired{}, Sources: struct{ evdapi.Queries }{}, Agencies: struct{ Agencies }{},
		Consumption: func(context.Context, bentopg.Executor, string) ([]Consumed, error) { return nil, nil }, Numbers: struct{ Numbers }{}}).Complete() {
		t.Fatal("Complete")
	}
}

// CAT's answer as the rules read it: a cell is held only with a specification QLT can read and a
// dye lot policy it knows — anything else is not held, never a default.
func TestApparelFactNeverDefaultsACell(t *testing.T) {
	cell := ApparelItem{Found: true, Apparel: true, Confirmed: true, Holds: true, ItemID: "style.1", Revision: 2, ColorCode: "RED", SizeCode: "M",
		DyeLotPolicy: plugin.DyeLotSameColor, WarpShrinkagePct: "3.25", WeftShrinkagePct: "2"}
	f := apparelFact(cell)
	if !f.Holds || f.Item.ItemID != "style.1" || f.Item.Revision != 2 || f.Item.ColorCode != "RED" || f.Item.SizeCode != "M" ||
		f.Item.DyeLotPolicy != plugin.DyeLotSameColor || f.Item.SpecWarp.String() != "3.25" || f.Item.SpecWeft.String() != "2" ||
		f.Item.SpecGradeMin != "" {
		t.Fatalf("%+v", f)
	}
	for _, grade := range api.ColorFastnessGrades() {
		asked := cell
		asked.ColorFastnessGradeMin = grade
		if got := apparelFact(asked); !got.Holds || got.Item.SpecGradeMin != grade {
			t.Errorf("grade %s: %+v", grade, got)
		}
	}
	for name, edit := range map[string]func(*ApparelItem){
		"no warp":        func(a *ApparelItem) { a.WarpShrinkagePct = "" },
		"weft above 100": func(a *ApparelItem) { a.WeftShrinkagePct = "101" },
		"unknown policy": func(a *ApparelItem) { a.DyeLotPolicy = "same_lot_per_shipment" },
		"no policy":      func(a *ApparelItem) { a.DyeLotPolicy = "" },
		"no revision":    func(a *ApparelItem) { a.Revision = 0 },
		"no colour":      func(a *ApparelItem) { a.ColorCode = "" },
		"no size":        func(a *ApparelItem) { a.SizeCode = "" },
		"unknown grade":  func(a *ApparelItem) { a.ColorFastnessGradeMin = "4.5" },
	} {
		bad := cell
		edit(&bad)
		if got := apparelFact(bad); got.Holds || !got.Found {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := apparelFact(ApparelItem{}); got.Found || got.Holds {
		t.Fatalf("%+v", got)
	}
}

// A check as the rules read it: what the request left out stays absent.
func TestApparelChecksKeepUnmeasuredValuesAbsent(t *testing.T) {
	no := false
	got := apparelChecks(api.RecordInspection{ApparelChecks: []api.ApparelCheck{
		{DyeLotNo: "A", EvidenceIDs: []string{"wash"}},
		{DyeLotNo: "B", ColorFastnessGrade: "4", MeasuredWarpShrinkagePct: "0", MeasuredWeftShrinkagePct: "2.5", MeasurementTolerancePass: &no,
			EvidenceIDs: []string{"wash"}}}})
	if len(got) != 2 || got[0].Grade != "" || got[0].Warp != nil || got[0].Weft != nil || got[0].Pass != nil {
		t.Fatalf("%+v", got)
	}
	if b := got[1]; b.Grade != "4" || b.Warp == nil || b.Warp.Sign() != 0 || b.Weft == nil || b.Weft.String() != "2.5" || b.Pass == nil || *b.Pass {
		t.Fatalf("%+v", b)
	}
	if apparelChecks(api.RecordInspection{}) == nil || len(apparelChecks(api.RecordInspection{})) != 0 {
		t.Fatal("no checks")
	}
}
