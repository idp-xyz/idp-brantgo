package bootstrap

import (
	"context"
	"slices"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// qltItems answers QLT's port for the style cell of an apparel inspection (WBS S7-03, apparel
// plugin design 5.4) from CAT's style read. QLT has no Context Map edge to CAT, so the composition
// root adapts CAT's published read instead of QLT importing CAT's api (as clmEvidence does for CLM).
// The read is CAT's audited item.get and needs cat.read: a style CAT does not show the caller, for
// either reason, is not found.
type qltItems struct {
	Items catapi.ItemQueries
}

var _ qlt.ApparelItems = qltItems{}

func (q qltItems) ResolveApparelItem(ctx context.Context, itemID, skuID string, specRevision int64) (qlt.ApparelItem, error) {
	v, err := q.Items.GetItem(ctx, itemID)
	if err != nil {
		if rej, ok := kernel.AsRejection(err); ok && (rej.Code == kernel.CodeNotFound || rej.Code == kernel.CodePermissionDenied) {
			return qlt.ApparelItem{}, nil
		}
		return qlt.ApparelItem{}, err
	}
	out := qlt.ApparelItem{Found: true, ItemID: v.ItemID, Apparel: v.DocumentProfile == catapi.ProfileApparel}
	at := slices.IndexFunc(v.Revisions, func(r catapi.ItemRevisionView) bool {
		return r.Revision == v.CurrentRevision && r.Status == catapi.StatusConfirmed
	})
	if v.CurrentRevision < 1 || at < 0 {
		return out, nil
	}
	rev := v.Revisions[at]
	out.Confirmed, out.Revision, out.DyeLotPolicy = true, rev.Revision, rev.DyeLotPolicy
	out.WarpShrinkagePct, out.WeftShrinkagePct = rev.WarpShrinkage.Value, rev.WeftShrinkage.Value
	out.ColorFastnessGradeMin = rev.ColorFastnessGradeMin
	cell := slices.IndexFunc(rev.Variants, func(c catapi.ItemVariant) bool { return c.SkuID == skuID && c.SpecRevision == specRevision })
	if cell < 0 {
		return out, nil
	}
	out.Holds, out.ColorCode, out.SizeCode = true, rev.Variants[cell].ColorCode, rev.Variants[cell].SizeCode
	return out, nil
}
