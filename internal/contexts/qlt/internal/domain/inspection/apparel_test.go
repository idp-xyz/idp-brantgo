package inspection

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func cell() *ApparelItemFact {
	return &ApparelItemFact{Found: true, Apparel: true, Confirmed: true, Holds: true, Item: ApparelItem{ItemID: "style.1", Revision: 2,
		ColorCode: "red", SizeCode: "M", DyeLotPolicy: "same_lot_per_color", SpecWarp: q("3"), SpecWeft: q("2.5"), SpecGradeMin: "4"}}
}

func apparelRequest() Request {
	r := request("insp.1", "120", "120")
	warp := q("2.5")
	r.ApparelItemID = "style.1"
	r.ApparelChecks = []ApparelCheck{{DyeLotNo: "A", Grade: "4-5", Warp: &warp, Evidence: []string{"ev"}}, {DyeLotNo: "B", Evidence: []string{"ev"}}}
	return r
}

// WBS S7-03, design 5.4: an inspection with apparel checks binds the style cell CAT showed and
// keeps every check as stated. A value that was not measured stays absent (APP-T10): nil, not zero.
func TestRecordBindsTheStyleCellAndKeepsUnmeasuredValuesAbsent(t *testing.T) {
	in := inputs()
	in.ApparelItem = cell()
	i, _, err := Record(apparelRequest(), in)
	if err != nil {
		t.Fatal(err)
	}
	a := i.Apparel
	if a == nil || a.Item.ItemID != "style.1" || a.Item.Revision != 2 || a.Item.ColorCode != "red" || a.Item.SizeCode != "M" ||
		a.Item.DyeLotPolicy != "same_lot_per_color" || !a.Item.SpecWarp.Equal(q("3")) || !a.Item.SpecWeft.Equal(q("2.5")) ||
		a.Item.SpecGradeMin != "4" || len(a.Checks) != 2 {
		t.Fatalf("%+v", a)
	}
	if c := a.Checks[0]; c.DyeLotNo != "A" || c.Grade != "4-5" || c.Warp == nil || !c.Warp.Equal(q("2.5")) || c.Weft != nil || c.Pass != nil {
		t.Fatalf("%+v", c)
	}
	if c := a.Checks[1]; c.Grade != "" || c.Warp != nil || c.Weft != nil || c.Pass != nil {
		t.Fatalf("unmeasured values are not absent: %+v", c)
	}
	if got := a.Sources(); len(got) != 1 || got[0] != "ev" {
		t.Fatal(got)
	}
	// An inspection without apparel checks binds nothing, whatever CAT said.
	i, _, err = Record(request("insp.2", "120", "120"), in)
	if err != nil || i.Apparel != nil || i.Apparel.Sources() != nil {
		t.Fatalf("%+v %v", i, err)
	}
}

// The style a recording names is one the recorder reads, an apparel style with a confirmed
// revision that holds the subject's SKU specification; the evidence of each check is readable.
func TestRecordRefusesAStyleOrEvidenceItCannotBind(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Request, *Inputs)
		want string
	}{
		{"no answer", func(_ *Request, in *Inputs) { in.ApparelItem = nil }, "REFERENCE_INVALID /args/apparel_item_id"},
		{"not found", func(_ *Request, in *Inputs) { in.ApparelItem.Found = false }, "REFERENCE_INVALID /args/apparel_item_id"},
		{"another style", func(r *Request, _ *Inputs) { r.ApparelItemID = "style.2" }, "REFERENCE_INVALID /args/apparel_item_id"},
		{"generic style", func(_ *Request, in *Inputs) { in.ApparelItem.Apparel = false }, "REFERENCE_INVALID /args/apparel_item_id"},
		{"draft only", func(_ *Request, in *Inputs) { in.ApparelItem.Confirmed = false }, "REFERENCE_INVALID /args/apparel_item_id"},
		{"another sku", func(_ *Request, in *Inputs) { in.ApparelItem.Holds = false }, "REFERENCE_INVALID /args/apparel_item_id"},
		{"evidence", func(r *Request, _ *Inputs) { r.ApparelChecks[1].Evidence = []string{"ev", "hidden"} },
			"REFERENCE_INVALID /args/apparel_checks/1/evidence_ids/1"},
		// The refusals before it keep their place.
		{"report first", func(_ *Request, in *Inputs) { in.Report, in.ApparelItem = nil, nil }, "REFERENCE_INVALID /args/report_file_id"},
	} {
		req, in := apparelRequest(), inputs()
		in.ApparelItem = cell()
		c.edit(&req, &in)
		if _, _, err := Record(req, in); outcome(err) != c.want {
			t.Errorf("%s: %s, want %s", c.name, outcome(err), c.want)
		}
	}
	if _, ok := Codes[kernel.CodeReferenceInvalid]; ok {
		t.Fatal("REFERENCE_INVALID is a kernel code")
	}
}
