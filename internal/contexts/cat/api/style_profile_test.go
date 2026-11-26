package api

import "testing"

// Design 5.1 rule 1: an apparel document takes only SKUs that are cells of a confirmed apparel
// style; any other document takes none of them, whatever else the SKU is a cell of.
func TestSkuStyleProfileFits(t *testing.T) {
	for _, c := range []struct {
		name             string
		p                SkuStyleProfile
		apparel, generic bool
	}{
		{"in no style", SkuStyleProfile{SkuID: "sku.1"}, false, true},
		{"in a generic style", SkuStyleProfile{SkuID: "sku.1", OtherStyles: 1}, false, true},
		{"in an apparel style", SkuStyleProfile{SkuID: "sku.1", ApparelStyles: 1}, true, false},
		{"in an apparel and a generic style", SkuStyleProfile{SkuID: "sku.1", ApparelStyles: 1, OtherStyles: 2}, true, false},
	} {
		if got := c.p.Fits(ProfileApparel); got != c.apparel {
			t.Errorf("%s on an apparel document: %v", c.name, got)
		}
		for _, profile := range []string{ProfileGeneric, ""} {
			if got := c.p.Fits(profile); got != c.generic {
				t.Errorf("%s on a document of profile %q: %v", c.name, profile, got)
			}
		}
	}
	if args := StyleProfileArgs(nil); len(args) != 1 || args[0] == nil {
		t.Fatalf("no SKUs are an empty array, not NULL: %v", args)
	}
}
