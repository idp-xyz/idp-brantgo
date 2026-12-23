package application

import (
	"context"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/cat/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
)

// ResolveStyleCells answers api.StyleLookups: the cells of the confirmed current revisions, of the
// styles in use, that hold skuIDs, for styles the caller sees. It is a lock-free read in a CAT
// transaction of its own; a downstream context asks before it opens its transaction.
func (s Service) ResolveStyleCells(ctx context.Context, skuIDs []string) (map[string][]api.StyleCell, error) {
	return s.styleCells(ctx, skuIDs, false)
}

// ResolveRetiredStyleCells answers the same of the retired styles.
func (s Service) ResolveRetiredStyleCells(ctx context.Context, skuIDs []string) (map[string][]api.StyleCell, error) {
	return s.styleCells(ctx, skuIDs, true)
}

func (s Service) styleCells(ctx context.Context, skuIDs []string, retired bool) (map[string][]api.StyleCell, error) {
	if err := api.ValidateStyleLookup(skuIDs); err != nil {
		return nil, err
	}
	out := map[string][]api.StyleCell{}
	if len(skuIDs) == 0 {
		return out, nil
	}
	ids := slices.Compact(slices.Sorted(slices.Values(skuIDs)))
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.StyleCells(ctx, exec, scope(ctx), ids, retired)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if !d.Sees(r.OwnerActor, r.OwnerTeam) {
				continue
			}
			out[r.SkuID] = append(out[r.SkuID], api.StyleCell{SkuID: r.SkuID, SpecRevision: r.SpecRevision, ItemID: r.ItemID, Revision: r.Revision,
				ContentHash: r.ContentHash, DocumentProfile: r.Profile, StyleCode: r.StyleCode, ColorCode: r.ColorCode, SizeCode: r.SizeCode,
				FabricWidth:  api.MeasuredValue{Value: r.Width, Unit: api.UnitCentimetre, Measured: r.WidthMeasured, SourceEvidenceID: r.WidthSource},
				FabricGSM:    api.MeasuredValue{Value: r.GSM, Unit: api.UnitGSM, Measured: r.GSMMeasured, SourceEvidenceID: r.GSMSource},
				DyeLotPolicy: r.DyeLotPolicy})
		}
		return nil
	})
	return out, err
}
