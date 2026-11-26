package application

import (
	"context"
	"testing"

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
	bom := &costbom.BOM{ID: "bom.1", SkuID: "sku.1", SpecRevision: 1}
	var s Service
	lines, _, err := s.demandLines(context.Background(), inputs("PCS"), bom, &scenario.Estimate{})
	if err != nil || len(lines) != 1 || !lines[0].Quantity.Equal(kernel.MustDecimal("2")) {
		t.Fatalf("a line in pieces: %+v, %v", lines, err)
	}
	_, _, err = s.demandLines(context.Background(), inputs("DOZEN"), bom, &scenario.Estimate{})
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != api.CodeDependencyNotSupported || rej.Fields[0].Path != "/context/lines/0/unit_ref" {
		t.Fatalf("a line in dozens: %v", err)
	}
	// A unit POL did not answer is not taken for pieces either.
	unknown := inputs("PCS")
	unknown.Configs = map[scenario.Ref]scenario.Config{}
	if _, _, err = s.demandLines(context.Background(), unknown, bom, &scenario.Estimate{}); err == nil {
		t.Fatal("a line whose unit is unknown was costed as pieces")
	}
}
