package costbom

import (
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func human(id string) kernel.ActorRef { return kernel.ActorRef{Kind: kernel.ActorHuman, ID: id} }

func sample() Content {
	return Content{Profile: "apparel", BaseSize: "M", SkuID: "sku.1", SpecRevision: 1, Lines: []Line{{
		LineID: "L1", MaterialKind: "shell_fabric", MaterialCode: "FAB.1", Unit: "M", GradingMode: GradeSizeGraded,
		ConsumptionPerUnit: "1.45", WastageRatio: "0.03", ShrinkageFactor: "1.04", FabricWidthCM: "150", FabricGSM: "180",
		Measured: true, FormulaBasis: "width_length_m",
		Grades: []Grade{{SizeCode: "S", ConsumptionPerUnit: "1.45"}, {SizeCode: "2XL", ConsumptionPerUnit: "1.78"}},
	}}}
}

// A size the BOM does not store is refused. The base size M is not used in its place.
func TestSizeGradeDoesNotFallBackToTheBaseSize(t *testing.T) {
	line := sample().Lines[0]
	if got, err := line.Consumption("S"); err != nil || got != "1.45" {
		t.Fatalf("S: %s %v", got, err)
	}
	if got, err := line.Consumption("2XL"); err != nil || got != "1.78" {
		t.Fatalf("2XL: %s %v", got, err)
	}
	got, err := line.Consumption("3XL")
	rej, ok := kernel.AsRejection(err)
	if got != "" || !ok || rej.Code != CodeSizeGradeMissing {
		t.Fatalf("3XL: %q %v", got, err)
	}
	uniform := line
	uniform.GradingMode = GradeUniform
	uniform.Grades = nil
	uniform.ConsumptionPerUnit = "1.50"
	if got, err := uniform.Consumption("3XL"); err != nil || got != "1.50" {
		t.Fatalf("uniform: %s %v", got, err)
	}
}

// The drafter does not verify. Another human freezes a hash that changes when the content changes.
func TestVerifyRefusesTheDrafterAndFreezesTheHash(t *testing.T) {
	b := New("bom.1", "drafter", "trade")
	if _, err := b.Save(sample(), human("drafter"), 1, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Verify(1, human("drafter"), 2, time.Unix(2, 0)); err == nil {
		t.Fatal("drafter verified")
	}
	r, err := b.Verify(1, human("checker"), 2, time.Unix(2, 0))
	if err != nil || r.Hash == "" || b.Status != StatusVerified || slices.Contains(r.Contributors, "checker") {
		t.Fatalf("%v %+v", err, r)
	}
	again := sample()
	again.Lines[0].Grades[1].ConsumptionPerUnit = "1.79"
	b2 := New("bom.2", "drafter", "")
	if _, err := b2.Save(again, human("drafter"), 1, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	r2, err := b2.Verify(1, human("checker"), 2, time.Unix(2, 0))
	if err != nil || r2.Hash == r.Hash {
		t.Fatalf("hash changed with the size grade: %v %s %s", err, r.Hash, r2.Hash)
	}
}

// An approved substitution appends a revision and leaves the replaced one as it was. Without a
// supply condition the material alone changes. With one the line is priced from it, and the
// surcharges of the replaced material count the substitute, unless another line still uses that
// material: its minimum is still judged then.
func TestApprovedSubstitutionBindsTheSubstituteItsSupplyAndTheSurcharges(t *testing.T) {
	old, supply := &SupplyRef{Kind: "supplier_offer", ID: "offer.old", Revision: 1}, &SupplyRef{Kind: "purchase_terms", ID: "terms.new", Revision: 3}
	content := func(more ...Line) Content {
		c := sample()
		c.Lines[0].Supply = old
		c.Lines = append(c.Lines, more...)
		c.Surcharges = []Surcharge{{SurchargeID: "dye", Kind: "dye_lot_mcq", MaterialCode: "FAB.1", MCQThreshold: "300", MCQUnit: "M"},
			{SurchargeID: "trim", Kind: "trim_moq_surcharge", MaterialCode: "TRIM.1"}, {SurchargeID: "pattern", Kind: "pattern_fee"}}
		return c
	}
	lining := Line{LineID: "L2", MaterialKind: "lining", MaterialCode: "FAB.1", Unit: "M", GradingMode: GradeUniform, ConsumptionPerUnit: "0.5"}
	for _, c := range []struct {
		name      string
		content   Content
		supply    *SupplyRef
		priced    *SupplyRef
		surcharge string
	}{
		{"without a condition", content(), nil, old, "FAB.1"},
		{"with a condition", content(), supply, supply, "FAB.2"},
		{"with a condition, the material still used on another line", content(lining), supply, supply, "FAB.1"},
	} {
		b := New("bom.1", "drafter", "")
		if _, err := b.Save(c.content, human("drafter"), 1, time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
		verified, err := b.Verify(1, human("checker"), 1, time.Unix(2, 0))
		if err != nil {
			t.Fatal(err)
		}
		before := verified.Hash
		sub := Substitution{LineID: "L1", FromCode: "FAB.1", ToCode: "FAB.2", Requester: "buyer", Measured: true, Supply: c.supply}
		if _, err = b.ApproveSubstitution(sub, human("buyer"), 1, time.Unix(3, 0)); err == nil {
			t.Fatalf("%s: the requester approved", c.name)
		}
		r, err := b.ApproveSubstitution(sub, human("checker"), 1, time.Unix(3, 0))
		if err != nil {
			t.Fatal(err)
		}
		if l := r.Lines[0]; l.MaterialCode != "FAB.2" || *l.Supply != *c.priced || !l.Measured || l.ConsumptionPerUnit != "1.45" || len(l.Grades) != 2 {
			t.Errorf("%s: line %+v, supply %+v", c.name, l, l.Supply)
		}
		if r.Surcharges[0].MaterialCode != c.surcharge || r.Surcharges[0].MCQThreshold != "300" || r.Surcharges[1].MaterialCode != "TRIM.1" || r.Surcharges[2].MaterialCode != "" {
			t.Errorf("%s: surcharges %+v", c.name, r.Surcharges)
		}
		if verified.Status != StatusSuperseded || b.content(verified).Hash() != before || r.Hash == before || r.Hash != b.content(r).Hash() {
			t.Errorf("%s: the replaced revision changed, or the new one is not sealed over its content", c.name)
		}
	}
}
