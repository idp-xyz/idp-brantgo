package bootstrap

import (
	"context"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// fulStyles reads the matrix of a CAT style for FUL's apparel packing check (S7-03, apparel design
// 5.4): the colour and size of each SKU, from the style's current confirmed revision. The Context
// Map has no CAT→FUL relationship and FUL does not import CAT, so the adapter stays in the
// composition root. The read is CAT's audited style read (item.get, cat.read) as the acting actor:
// a style the actor does not read, or may not read, is absent.
type fulStyles struct {
	Items catapi.ItemQueries
}

var _ ful.Styles = fulStyles{}

// FULStyles adapts CAT's style read to FUL's port. A composition that builds FUL itself (a test
// with an in-memory port to another context) uses it to keep the real CAT read.
func FULStyles(items catapi.ItemQueries) ful.Styles { return fulStyles{Items: items} }

func (s fulStyles) ResolveStyle(ctx context.Context, itemID string) (*ful.Style, error) {
	v, err := s.Items.GetItem(ctx, itemID)
	if rej, ok := kernel.AsRejection(err); ok && (rej.Code == kernel.CodeNotFound || rej.Code == kernel.CodePermissionDenied) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &ful.Style{ItemID: v.ItemID, DocumentProfile: v.DocumentProfile}
	for _, r := range v.Revisions {
		if r.Revision != v.CurrentRevision || r.Status != catStatusConfirmed {
			continue
		}
		out.Revision = r.Revision
		for _, c := range r.Variants {
			out.Variants = append(out.Variants, ful.StyleVariant{SkuID: c.SkuID, ColorCode: c.ColorCode, SizeCode: c.SizeCode})
		}
	}
	return out, nil
}

// catStatusConfirmed is the state of a style revision CAT published (ItemRevisionView.Status).
const catStatusConfirmed = "confirmed"
