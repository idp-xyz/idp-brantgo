package application

import (
	"context"
	"slices"
	"testing"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/costbom"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/costing"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/scenario"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Review finding 8 (design 4.2 formula 5: the demand quantity is in the base unit PCS): the cost
// provider counts pieces, so a demand line in another unit is refused, never read as pieces. 2
// DOZEN costed as 2 pieces would be a twelfth of the material.
func TestAnApparelEstimateCountsPieces(t *testing.T) {
	unit := func(code string) costing.Ref { return costing.Ref{Kind: "unit", ID: code, Revision: 1} }
	inputs := func(code string) *scenario.Inputs {
		return &scenario.Inputs{
			Context: &scenario.Context{ID: "context.1", Revision: &costing.Revision{Number: 1, Data: costing.Data{
				Lines: []costing.Line{{LineID: "L1", SkuID: "sku.1", SkuSpecRevision: 1, Quantity: "2", Unit: unit(code)}}}}},
			Configs: map[scenario.Ref]scenario.Config{{Kind: "unit", ID: code, Revision: 1}: {Unit: &scenario.Unit{Code: code}}}}
	}
	bom := citedBOM{path: bomRefPath, bom: &costbom.BOM{ID: "bom.1", SkuID: "sku.1", SpecRevision: 1}, lines: []int{0}}
	var s Service
	lines, _, err := s.demandLines(context.Background(), inputs("PCS"), bom, nil, &scenario.Estimate{})
	if err != nil || len(lines) != 1 || !lines[0].Quantity.Equal(kernel.MustDecimal("2")) {
		t.Fatalf("a line in pieces: %+v, %v", lines, err)
	}
	_, _, err = s.demandLines(context.Background(), inputs("DOZEN"), bom, nil, &scenario.Estimate{})
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != api.CodeDependencyNotSupported || rej.Fields[0].Path != "/context/lines/0/unit_ref" {
		t.Fatalf("a line in dozens: %v", err)
	}
	// A unit POL did not answer is not taken for pieces either.
	unknown := inputs("PCS")
	unknown.Configs = map[scenario.Ref]scenario.Config{}
	if _, _, err = s.demandLines(context.Background(), unknown, bom, nil, &scenario.Estimate{}); err == nil {
		t.Fatal("a line whose unit is unknown was costed as pieces")
	}
}

// Of several cited cost BOMs every demand line has exactly one, that of its style, and every cost
// BOM has a line (NB-03): a line of none, a line of two and a cost BOM of no line are refused, at
// the cost BOM they are about.
func TestDemandLinesAreAssignedToTheCostBOMOfTheirStyle(t *testing.T) {
	const further = "/args/data/further_cost_bom_refs"
	styled := func(path, id, item string) citedBOM {
		return citedBOM{path: path, bom: &costbom.BOM{ID: id, ItemID: item}}
	}
	cells := map[string][]catapi.StyleCell{"sku.a1": {{SkuID: "sku.a1", ItemID: "item.a"}}, "sku.a2": {{SkuID: "sku.a2", ItemID: "item.a"}},
		"sku.b1": {{SkuID: "sku.b1", ItemID: "item.b"}}}
	inputs := func(skus ...string) *scenario.Inputs {
		rev := &costing.Revision{Number: 1}
		for i, sku := range skus {
			rev.Data.Lines = append(rev.Data.Lines, costing.Line{LineID: "L" + string(rune('1'+i)), SkuID: sku, SkuSpecRevision: 1, Quantity: "1"})
		}
		return &scenario.Inputs{Context: &scenario.Context{ID: "context.1", Revision: rev}}
	}
	s := Service{Upstream: Upstream{Styles: retiredStyles{"sku.r1": "item.b"}}}
	both := func() []citedBOM {
		return []citedBOM{styled(bomRefPath, "bom.a", "item.a"), styled(further+"/0", "bom.b", "item.b")}
	}
	assigned := both()
	if err := s.assignLines(context.Background(), inputs("sku.a1", "sku.b1", "sku.a2"), assigned, cells); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(assigned[0].lines, []int{0, 2}) || !slices.Equal(assigned[1].lines, []int{1}) {
		t.Fatalf("lines %v and %v", assigned[0].lines, assigned[1].lines)
	}
	sameStyle := []citedBOM{styled(bomRefPath, "bom.a", "item.a"), styled(further+"/0", "bom.a2", "item.a")}
	ofSKU := append(both(), citedBOM{path: further + "/1", bom: &costbom.BOM{ID: "bom.s", SkuID: "sku.s", SpecRevision: 1}})
	if err := s.assignLines(context.Background(), inputs("sku.a1", "sku.s", "sku.b1"), ofSKU, cells); err != nil || !slices.Equal(ofSKU[2].lines, []int{1}) {
		t.Fatalf("a cost BOM bound to a SKU: %v, %v", ofSKU[2].lines, err)
	}
	for name, x := range map[string]struct {
		cited []citedBOM
		skus  []string
		path  string
	}{
		"a line of no cited style":     {both(), []string{"sku.a1", "sku.b1", "sku.other"}, further},
		"a line of a retired style":    {both(), []string{"sku.a1", "sku.r1"}, further + "/0"},
		"two cost BOMs of one style":   {sameStyle, []string{"sku.a1"}, further + "/0"},
		"a cost BOM of no demand line": {both(), []string{"sku.a1", "sku.a2"}, further + "/0"},
	} {
		err := s.assignLines(context.Background(), inputs(x.skus...), x.cited, cells)
		rej, ok := kernel.AsRejection(err)
		if !ok || rej.Code != kernel.CodeReferenceInvalid || rej.Fields[0].Path != x.path {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// retiredStyles answers the retired style that holds each SKU.
type retiredStyles map[string]string

func (retiredStyles) ResolveStyleCells(context.Context, []string) (map[string][]catapi.StyleCell, error) {
	return nil, nil
}

func (r retiredStyles) ResolveRetiredStyleCells(_ context.Context, skus []string) (map[string][]catapi.StyleCell, error) {
	out := map[string][]catapi.StyleCell{}
	for _, sku := range skus {
		if item, ok := r[sku]; ok {
			out[sku] = []catapi.StyleCell{{SkuID: sku, ItemID: item}}
		}
	}
	return out, nil
}
