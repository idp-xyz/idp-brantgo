package api

import (
	"context"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// StyleCell is one cell of the confirmed revision of a style: the colour and size SkuID
// stands for at SpecRevision, the style it belongs to with its document profile, and the fabric
// parameters of that revision with their measured flags (WBS S7-03). A downstream context reads
// cells before its own transaction to learn the size and colour of a line's SKU; it never copies
// them into a fact of its own without naming Revision and ContentHash.
type StyleCell struct {
	SkuID           string
	SpecRevision    int64
	ItemID          string
	Revision        int64
	ContentHash     string
	DocumentProfile string
	StyleCode       string
	ColorCode       string
	SizeCode        string
	FabricWidth     MeasuredValue
	FabricGSM       MeasuredValue
	DyeLotPolicy    string
}

// StyleLookups answers which confirmed style cells hold SKUs. It needs no permission beyond an
// active grant and is not audited. A SKU that is a cell of no confirmed style the caller sees is
// absent from the answer; a SKU in several styles has several cells and the caller decides. At
// most MaxLookup SKUs are asked at once (SCHEMA_INVALID otherwise).
type StyleLookups interface {
	// ResolveStyleCells answers of the styles in use.
	ResolveStyleCells(ctx context.Context, skuIDs []string) (map[string][]StyleCell, error)
	// ResolveRetiredStyleCells answers of the retired styles, with the revision each was retired
	// with. Such a cell admits no new document: a document that bound the revision while the style
	// was in use is finished with it, and a refusal names the style with it.
	ResolveRetiredStyleCells(ctx context.Context, skuIDs []string) (map[string][]StyleCell, error)
}

// ValidateStyleLookup checks the SKUs of a StyleLookups call.
func ValidateStyleLookup(skuIDs []string) error {
	if len(skuIDs) > MaxLookup {
		return schema("/sku_ids")
	}
	for _, id := range skuIDs {
		if !kernel.ValidIdentifier(id) {
			return schema("/sku_ids")
		}
	}
	return nil
}
