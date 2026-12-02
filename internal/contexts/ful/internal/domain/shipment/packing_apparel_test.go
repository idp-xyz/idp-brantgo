package shipment

import "testing"

// What an apparel packing record rests on (apparel design 5.4): the colour and size of every line
// come from the style's confirmed matrix, by SKU; the style is one the packer reads, apparel and
// confirmed.
func TestVariantsComeFromTheStyleMatrix(t *testing.T) {
	s, _ := Prepare(request(), inputs())
	s.DocumentProfile = ProfileApparel
	sku := s.Lines[0].SkuID
	style := &StyleFact{ItemID: "style.st01", DocumentProfile: ProfileApparel, Revision: 2,
		Variants: []StyleVariant{{SkuID: "sku.other", ColorCode: "BLUE", SizeCode: "S"}, {SkuID: sku, ColorCode: "RED", SizeCode: "M"}}}
	got, err := s.Variants(style)
	if err != nil || len(got) != len(s.Lines) || got[0] != (LineVariant{LineID: s.Lines[0].ID, ColorCode: "RED", SizeCode: "M"}) {
		t.Fatalf("%+v %v", got, err)
	}
	// A line whose SKU the matrix does not hold has no colour or size: the validator refuses it.
	style.Variants = style.Variants[:1]
	if got, err = s.Variants(style); err != nil || got[0] != (LineVariant{LineID: s.Lines[0].ID}) {
		t.Fatalf("%+v %v", got, err)
	}
	for want, f := range map[string]*StyleFact{
		"REFERENCE_INVALID /args/assortment/item_id":         nil,
		"DOCUMENT_PROFILE_MISMATCH /args/assortment/item_id": {ItemID: "style.g", DocumentProfile: ProfileGeneric, Revision: 1},
	} {
		if _, err := s.Variants(f); outcome(err) != want {
			t.Errorf("%+v: %s, want %s", f, outcome(err), want)
		}
	}
	if _, err := s.Variants(&StyleFact{ItemID: "style.draft", DocumentProfile: ProfileApparel}); outcome(err) != "REFERENCE_INVALID /args/assortment/item_id" {
		t.Fatal(outcome(err))
	}
}

// APP-D06: a full container is checked against a POL container_spec revision the packer reads, in
// force, of the container type stated and with a capacity.
func TestCheckContainer(t *testing.T) {
	hq := &ContainerSpec{ID: "container.40hq", Revision: 1, Hash: "h", Type: "40HQ", NetVolume: dec("68"), Payload: dec("26000")}
	if got, err := CheckContainer("40HQ", hq, nil); err != nil || got != hq {
		t.Fatalf("%+v %v", got, err)
	}
	refused := Reject(CodeReferenceStale, "/args/container_spec_ref", "POL's verdict")
	for name, c := range map[string]struct {
		kind    string
		spec    *ContainerSpec
		refused error
		want    string
	}{
		"POL's refusal":               {"40HQ", hq, refused, "REFERENCE_STALE /args/container_spec_ref"},
		"no revision the actor reads": {"40HQ", nil, nil, "REFERENCE_INVALID /args/container_spec_ref"},
		"another container type":      {"40GP", hq, nil, "REFERENCE_INVALID /args/container_spec_ref"},
		"no capacity":                 {"40HQ", &ContainerSpec{ID: "c", Revision: 1, Type: "40HQ"}, nil, "REFERENCE_INVALID /args/container_spec_ref"},
	} {
		if _, err := CheckContainer(c.kind, c.spec, c.refused); outcome(err) != c.want {
			t.Errorf("%s: %s, want %s", name, outcome(err), c.want)
		}
	}
}

// Packable is what Pack checks before it counts; PackApparel keeps the apparel members with the
// record, on an apparel shipment only, and is Pack otherwise.
func TestPackableAndPackApparel(t *testing.T) {
	s, _ := Prepare(request(), inputs())
	act := Act{By: agent, Epoch: 8, At: now}
	if s.Apparel() {
		t.Fatal("the fixture's order is generic")
	}
	if err := s.Packable(1, []Package{pkg(19, 0, "10")}, nil, nil); err != nil {
		t.Fatal("Packable does not count quantities:", err)
	}
	other := pkg(1, 0, "200")
	other.Contents[0].LineID = "S9"
	for want, err := range map[string]error{
		"VERSION_CONFLICT /args/expected_version":               s.Packable(2, []Package{pkg(20, 0, "10")}, nil, nil),
		"REFERENCE_INVALID /args/evidence_ids/0":                s.Packable(1, []Package{pkg(20, 0, "10")}, []string{"list"}, map[string]bool{}),
		"REFERENCE_INVALID /args/packages/0/contents/0/line_id": s.Packable(1, []Package{other}, nil, nil),
	} {
		if outcome(err) != want {
			t.Errorf("%s, want %s", outcome(err), want)
		}
	}
	members := &ApparelPacking{ContainerType: ContainerLCL, PluginID: "industry.apparel"}
	if _, err := s.PackApparel(KindPlan, 1, []Package{pkg(20, 0, "10")}, members, nil, nil, act); outcome(err) != "DOCUMENT_PROFILE_MISMATCH /args/shipment_id" {
		t.Fatal(outcome(err))
	}
	if s.RowVersion != 1 || s.Plan != nil {
		t.Fatal("a refused record changes nothing")
	}
	// Without members PackApparel is Pack.
	plain, err := s.PackApparel(KindPlan, 1, []Package{pkg(20, 0, "10")}, nil, nil, nil, act)
	if err != nil || plain.Apparel != nil || s.RowVersion != 2 || s.Plan != plain {
		t.Fatalf("%+v %v", plain, err)
	}
	s.DocumentProfile = ProfileApparel
	if _, err = s.PackApparel(KindActual, 2, []Package{pkg(19, 1, "10")}, members, nil, nil, act); outcome(err) != "INVALID_KNOWN_VALUE /args/packages" {
		t.Fatal("PackApparel keeps Pack's own count:", outcome(err))
	}
	tail := pkg(1, 21, "10")
	tail.Remainder, tail.Contents[0].DyeLot = true, "LOT-A"
	rec, err := s.PackApparel(KindActual, 2, []Package{pkg(19, 1, "10"), tail}, members, nil, nil, act)
	if err != nil || rec.Apparel != members || s.Actual != rec || s.RowVersion != 3 || !rec.Packages[1].Remainder || rec.Packages[1].Contents[0].DyeLot != "LOT-A" {
		t.Fatalf("%+v %v", rec, err)
	}
}
