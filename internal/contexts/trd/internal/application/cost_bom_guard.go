package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// bindCostBOM records the cost BOM revision an apparel quote with data d is guarded against and the
// sizes of its lines. The SQL runs later, inside guardUpstream after CAT's SkuGuard and CST's
// AdoptabilityGuard, so the lock order stays CAT then CST. A quote without a BOM binds none.
func (g *guarded) bindCostBOM(f industryFacts, d quote.Data) {
	if b := f.basis; b != nil {
		ref := &quote.CostBOMRef{BomID: b.BomID, Revision: b.Revision, ContentSHA256: b.ContentSHA256}
		if d.CostBOM != nil {
			ref.SizeCode = d.CostBOM.SizeCode
		}
		g.costBOM, g.bomSizes, g.bomPath, g.bom = ref, f.sizes(), b.Path, &plugin.QuoteBOM{}
	}
}

// guardCostBOM calls CostBOMGuard v1 for the cost BOM revision an apparel quote is guarded against:
// once for the revision (and the size the quote names itself), then once for every size of the
// quote's lines in the style matrix, in size order. TRD refuses what is not a matter of policy: an
// unknown BOM or a hash that is not the frozen one (REFERENCE_INVALID), a BOM of another profile
// (DOCUMENT_PROFILE_MISMATCH), a revision that is not verified (BOM_UNVERIFIED). What the validator
// decides is returned as facts: a size without a grade, a blocking substitution without a decision,
// a verified revision with an unmeasured line (the guard's last check, status verified with
// BOM_UNVERIFIED), and the instant from which a sample approval must date when an approved
// substitution with sample impact made the revision (design 4.3).
func guardCostBOM(ctx context.Context, exec bentopg.Executor, ref quote.CostBOMRef, sizes []string, path string) (plugin.QuoteBOM, error) {
	facts := plugin.QuoteBOM{BomID: ref.BomID, Revision: ref.Revision}
	ask := func(size string) error {
		cited := cstapi.CostBOMRef{BomID: ref.BomID, Revision: ref.Revision, ContentSHA256: ref.ContentSHA256, SizeCode: size}
		verdict, err := cstapi.ScanCostBOMGuard(cited, exec.QueryRow(ctx, cstapi.CostBOMGuardSQL, cstapi.CostBOMGuardArgs(cited)...).Scan)
		if err != nil {
			return err
		}
		if verdict.SampleRequiredFrom.After(facts.SampleRequiredFrom) {
			facts.SampleRequiredFrom = verdict.SampleRequiredFrom
		}
		if verdict.Known {
			profile := verdict.DocumentProfile
			if profile == "" {
				profile = string(plugin.ProfileGeneric)
			}
			if profile != string(plugin.ProfileApparel) {
				return plugin.ProfileMismatch(path)
			}
		}
		switch {
		case !verdict.Known || verdict.Status != cstapi.StatusVerifiedBOM:
			return verdict.Check(path)
		case verdict.Code == cstapi.CodeBOMSizeGradeMissing:
			facts.MissingSizes = append(facts.MissingSizes, size)
		case verdict.Code == cstapi.CodeBOMSubstitutionUnapproved:
			facts.SubstitutionUnapproved = true
		case verdict.Code == cstapi.CodeBOMUnverified:
			facts.Unmeasured = true
		case verdict.Code != "":
			return verdict.Check(path)
		}
		return nil
	}
	if err := ask(ref.SizeCode); err != nil {
		return facts, err
	}
	for _, size := range sizes {
		if size == ref.SizeCode {
			continue
		}
		if err := ask(size); err != nil {
			return facts, err
		}
	}
	return facts, nil
}
