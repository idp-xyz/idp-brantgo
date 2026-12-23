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
	// A retired style holds no SKU: the profile is that of the styles in use, and only a SKU of none is retired.
	for _, c := range []struct {
		name    string
		p       SkuStyleProfile
		retired bool
	}{
		{"in no style", SkuStyleProfile{SkuID: "sku.1"}, false},
		{"of a retired style only", SkuStyleProfile{SkuID: "sku.1", RetiredStyles: 2}, true},
		{"of a retired and an apparel style", SkuStyleProfile{SkuID: "sku.1", ApparelStyles: 1, RetiredStyles: 1}, false},
		{"of a retired and a generic style", SkuStyleProfile{SkuID: "sku.1", OtherStyles: 1, RetiredStyles: 1}, false},
	} {
		if got := c.p.Retired(); got != c.retired {
			t.Errorf("%s: retired %v", c.name, got)
		}
		if c.p.Fits(ProfileApparel) != (c.p.ApparelStyles > 0) || c.p.Fits(ProfileGeneric) != (c.p.ApparelStyles == 0) {
			t.Errorf("%s: a retired style decided a document's profile", c.name)
		}
	}
	if args := StyleProfileArgs(nil); len(args) != 1 || args[0] == nil {
		t.Fatalf("no SKUs are an empty array, not NULL: %v", args)
	}
}
