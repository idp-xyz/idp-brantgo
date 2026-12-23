package api

import (
	"encoding/json"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// A substitution request names the condition that prices the substitute by kind, ID and revision: a
// supplier offer or purchase terms. A request that names none is hashed as it was before it could.
func TestRequestSubstitutionSupply(t *testing.T) {
	cmd := RequestSubstitution{IdempotencyKey: "k1", BomID: "bom.1", ExpectedVersion: 2, SubstitutionID: "sub.1", OriginalLineID: "L1",
		OriginalMaterialCode: "FAB.1", SubstituteMaterialCode: "FAB.2", ApplicableQuantity: "10", TargetSpecRevision: 1, CostDeltaMinor: "0",
		Currency: "USD", MinorUnits: 2, Reason: "out of stock"}
	if err := cmd.Validate(); err != nil {
		t.Fatal(err)
	}
	if doc, err := json.Marshal(cmd); err != nil || strings.Contains(string(doc), "SubstituteSupply") || strings.Contains(string(doc), "SubstituteMeasured") {
		t.Fatalf("a request without the optional members: %s %v", doc, err)
	}
	for _, c := range []struct {
		ref  SupplyRef
		path string // "" for accepted
	}{
		{SupplyRef{Kind: SupplySupplierOffer, ID: "offer.1", Revision: 1}, ""},
		{SupplyRef{Kind: SupplyPurchaseTerms, ID: "terms.1", Revision: 2}, ""},
		{SupplyRef{Kind: SupplyLogisticsOffer, ID: "log.1", Revision: 1}, "/args/substitute_supply/kind"},
		{SupplyRef{ID: "offer.1", Revision: 1}, "/args/substitute_supply/kind"},
		{SupplyRef{Kind: SupplySupplierOffer, Revision: 1}, "/args/substitute_supply"},
		{SupplyRef{Kind: SupplySupplierOffer, ID: "offer.1"}, "/args/substitute_supply/revision"},
	} {
		cmd.SubstituteSupply = &c.ref
		err := cmd.Validate()
		if rej, ok := kernel.AsRejection(err); (c.path == "") != (err == nil) || (c.path != "" && (!ok || rej.Code != kernel.CodeSchemaInvalid || rej.Fields[0].Path != c.path)) {
			t.Errorf("%+v: %v, want %q", c.ref, err, c.path)
		}
	}
}
