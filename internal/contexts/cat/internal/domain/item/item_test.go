package item

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func tech() Tech {
	return Tech{
		FabricComposition: "cotton",
		FabricWidth:       Param{Value: "150", Unit: "cm", Measured: true, SourceID: "src.1"},
		FabricGSM:         Param{Value: "180", Unit: "g/m2", Measured: false, SourceID: "src.1"},
		WarpShrinkage:     Param{Value: "3", Unit: "pct", Measured: false, SourceID: "src.1"},
		WeftShrinkage:     Param{Value: "2", Unit: "pct", Measured: false, SourceID: "src.1"},
		DyeLotPolicy:      "none",
		Variants:          []Variant{{ColorCode: "NAVY", SizeCode: "M", SkuID: "sku.1", SpecRevision: 1}},
	}
}

func TestConfirmKeepsAnUnmeasuredParameter(t *testing.T) {
	now := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	editor := kernel.ActorRef{Kind: kernel.ActorHuman, ID: "merch.1"}
	it := New("item.1", "apparel", "STYLE-1", editor.ID, "")
	rev, fresh := it.Save(tech(), editor, 1, now)
	if !fresh || rev.Number != 1 || rev.Tech.FabricGSM.Measured || rev.Tech.WarpShrinkage.Measured {
		t.Fatalf("draft %+v fresh %v", rev, fresh)
	}
	if _, err := it.CheckConfirm(it.Version, 1); err != nil {
		t.Fatal(err)
	}
	it.Confirm(editor, 2, []string{"src.1"}, now)
	if it.Draft != nil || it.Confirmed == nil || it.Confirmed.Tech.FabricGSM.Measured || it.Current != 1 {
		t.Fatalf("confirmed %+v draft %v", it.Confirmed, it.Draft)
	}
	again, fresh := it.Save(tech(), editor, 3, now)
	if !fresh || again.Number != 2 {
		t.Fatalf("next draft %+v %v", again, fresh)
	}
	old := it.Confirm(editor, 4, []string{"src.1"}, now)
	if old == nil || old.Status != Superseded || it.Current != 2 || it.Confirmed.Number != 2 {
		t.Fatalf("supersede %+v current %d", old, it.Current)
	}
}

// The content hash covers the lowest colour fastness grade a style accepts, and only when it states
// one: a body without it keeps the hash it had before the member existed (computed with the code of
// main f7411a41).
func TestTheColourFastnessGradeIsHashedOnlyWhenStated(t *testing.T) {
	by := kernel.ActorRef{Kind: kernel.ActorHuman, ID: "h"}
	hash := func(grade string) string {
		body := tech()
		body.ColorFastnessGradeMin = grade
		rev, _ := New("item.1", "apparel", "STYLE-1", "h", "").Save(body, by, 1, time.Now())
		if rev.Tech.ColorFastnessGradeMin != grade {
			t.Fatalf("the draft keeps %q, want %q", rev.Tech.ColorFastnessGradeMin, grade)
		}
		return rev.Hash
	}
	const before = "fc0a10d64b44c25cb2c36d26d10d29db5aa10fbe4470cd97bce95574e532892a"
	if got := hash(""); got != before {
		t.Errorf("a style without the grade hashes to %s, before the member %s", got, before)
	}
	if hash("4") == before || hash("4") == hash("4-5") {
		t.Error("the hash does not cover the grade")
	}
}

func TestStyleCodeIsFixed(t *testing.T) {
	it := New("item.1", "generic", "STYLE-1", "h", "")
	it.Save(tech(), kernel.ActorRef{Kind: kernel.ActorHuman, ID: "h"}, 1, time.Now())
	if err := CheckSave(it, it.Version, "apparel", "STYLE-1"); err == nil {
		t.Fatal("profile changed")
	}
	if CheckStyle(true) == nil || CheckStyle(false) != nil {
		t.Fatal("style code")
	}
}

// A style is retired once, confirmed or still a draft, at its current version; after that it takes no
// save, no confirmation and no second retirement, and its revisions stay as they are.
func TestARetiredStyleIsFinal(t *testing.T) {
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	by := kernel.ActorRef{Kind: kernel.ActorHuman, ID: "merch.1"}
	refused := func(what string, err error, code, path string) {
		t.Helper()
		if rej, ok := kernel.AsRejection(err); !ok || rej.Code != code || rej.Fields[0].Path != path {
			t.Fatalf("%s: %v, want %s at %s", what, err, code, path)
		}
	}
	var none *Item
	refused("no style", none.CheckRetire(1), kernel.CodeNotFound, "/args/id")
	for _, confirmed := range []bool{false, true} {
		it := New("item.1", "apparel", "STYLE-1", by.ID, "")
		it.Save(tech(), by, 1, now)
		if confirmed {
			it.Confirm(by, 1, []string{"src.1"}, now)
			it.Save(tech(), by, 1, now)
		}
		refused("another version", it.CheckRetire(it.Version+1), kernel.CodeVersionConflict, "/args/expected_version")
		if err := it.CheckRetire(it.Version); err != nil {
			t.Fatal(err)
		}
		version, draft, current := it.Version, *it.Draft, it.Current
		it.Retire(by, 7, "out of the collection", []string{"src.1"}, now)
		if it.Version != version+1 || it.Retired == nil || it.Retired.By != by || it.Retired.Epoch != 7 || it.Retired.Reason != "out of the collection" ||
			!it.Retired.At.Equal(now) || it.Current != current || it.Draft.Hash != draft.Hash || (it.Confirmed != nil) != confirmed {
			t.Fatalf("retired %+v %+v", it, it.Retired)
		}
		refused("a save", CheckSave(it, it.Version, "apparel", "STYLE-1"), kernel.CodeInvalidState, "/args/id")
		_, err := it.CheckConfirm(it.Version, it.Draft.Number)
		refused("a confirmation", err, kernel.CodeInvalidState, "/args/id")
		refused("a second retirement", it.CheckRetire(it.Version), kernel.CodeInvalidState, "/args/id")
	}
}
