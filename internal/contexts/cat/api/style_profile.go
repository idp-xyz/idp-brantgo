package api

// SkuStyleProfile v1 (WBS S7-03; apparel plugin design 5.1 rule 1, ADR-BR-EXT-003) says, for each
// SKU asked, how many styles in use hold it as a cell of their current confirmed revision, apart by
// document profile, and how many retired styles held it so. CAT publishes it as
// brant_cat.sku_style_profile_v1 (migrations/cat/000009_cat_sku_style_profile.sql, 000012):
//
//	(p_sku_ids text[])
//	    RETURNS TABLE (sku_id text, apparel_styles bigint, other_styles bigint, retired_styles bigint)
//
// A downstream context runs it with its own executor inside its own transaction, after it locked
// its own root, to refuse a line whose SKU does not belong on a document of its profile: a line of
// an apparel document needs ApparelStyles > 0, a line of a generic document ApparelStyles == 0
// (SkuStyleProfile.Fits). It takes no lock and applies no data scope, unlike StyleLookups: whether a
// SKU is apparel does not depend on who asks. A SKU that is in no style, or does not exist, answers
// zeros.
const (
	StyleProfileFunction = "brant_cat.sku_style_profile_v1"
	StyleProfileSQL      = `SELECT sku_id, apparel_styles, other_styles, retired_styles FROM brant_cat.sku_style_profile_v1($1)`

	// StyleRetired v1 (000012) says whether a style is retired, NULL for a style the company does not
	// have. CST runs it with its own executor inside its own transaction before it saves or verifies
	// a cost BOM of the style. It takes no lock and applies no data scope.
	StyleRetiredFunction = "brant_cat.style_retired_v1"
	StyleRetiredSQL      = `SELECT brant_cat.style_retired_v1($1)`
)

// StyleProfileArgs returns the arguments of StyleProfileSQL for skuIDs.
func StyleProfileArgs(skuIDs []string) []any {
	if skuIDs == nil {
		skuIDs = []string{}
	}
	return []any{skuIDs}
}

// SkuStyleProfile is one row of StyleProfileSQL.
type SkuStyleProfile struct {
	SkuID         string
	ApparelStyles int64
	OtherStyles   int64
	RetiredStyles int64
}

// ScanStyleProfile reads one row of StyleProfileSQL through scan.
func ScanStyleProfile(scan func(dest ...any) error) (SkuStyleProfile, error) {
	var p SkuStyleProfile
	err := scan(&p.SkuID, &p.ApparelStyles, &p.OtherStyles, &p.RetiredStyles)
	return p, err
}

// Retired reports whether the SKU is a cell of no style in use because its styles were retired.
func (p SkuStyleProfile) Retired() bool {
	return p.ApparelStyles == 0 && p.OtherStyles == 0 && p.RetiredStyles > 0
}

// Fits reports whether the SKU may be a line of a document of documentProfile: an apparel document
// takes only cells of a confirmed apparel style, any other document none of them.
func (p SkuStyleProfile) Fits(documentProfile string) bool {
	if documentProfile == ProfileApparel {
		return p.ApparelStyles > 0
	}
	return p.ApparelStyles == 0
}
