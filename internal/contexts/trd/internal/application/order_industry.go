package application

import (
	"cmp"
	"context"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/order"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The industry's part of an order of an industry document profile (WBS S7-04, review point 3;
// apparel design 3.2, 6.2, 9 APP-T06, 10.2 APP-D01): an apparel order becomes active, and an
// amendment of an active apparel order is applied, only while the sample stage the company's
// policy requires is approved for the specification revision of every line the order then has.
//
// Inside the command's transaction, after the order root and the authority rows and before CAT's
// SkuGuard (the lock order of design 6.2): the plugin's activation FOR SHARE (active or draining,
// at the version and manifest this process registered), then CAT's SampleGuard v1 for the policy's
// stage on the order's lines in (SKU, specification revision) order. The verdict is the policy's:
//
//   - an approval that binds another specification revision is SAMPLE_SPEC_MISMATCH, always a
//     refusal;
//   - no approval is SAMPLE_APPROVAL_REQUIRED: a refusal under the default policy (block); under
//     the policy that lets a person accept it (requires_approval) it is a risk of the order, which
//     the order approval acknowledges like any other (ORDER_RISK_UNACKNOWLEDGED otherwise), and at
//     an amendment's application it is recorded with the amendment the reviewer approved;
//   - an unknown or inactive SKU is the guard's refusal.
//
// CostBOMGuard is not called here: the cost basis is a matter of the quote the customer accepted,
// and the design names only the sample at order activation. The comparison of a sample approval
// with a substitution of the cost BOM (design 4.3) is therefore the quote's too.

// orderIndustry is what a command on an order of an industry profile read before its transaction:
// the company's apparel policy of the pricing policy revision the order's source revision binds.
type orderIndustry struct {
	policy polapi.ApparelPolicy
}

// orderIndustryOf reads, before a transaction of order id, the apparel policy the order is held
// to; nil for an order that is not apparel or that the caller does not find. A pricing policy POL
// no longer resolves leaves the default policy, which blocks.
func (s Service) orderIndustryOf(ctx context.Context, id string) (*orderIndustry, error) {
	o, q, err := s.orderOf(ctx, id)
	if err != nil || o == nil || o.DocumentProfile != string(plugin.ProfileApparel) {
		return nil, err
	}
	out := &orderIndustry{policy: polapi.DefaultApparelPolicy()}
	rev := q.Revision(o.Source.Revision)
	if rev == nil || rev.Data.PricingPolicy == nil {
		return out, nil
	}
	p := *rev.Data.PricingPolicy
	ref := polapi.ConfigRef{Kind: p.Kind, ConfigID: p.ID, Revision: p.Revision}
	got, err := s.Upstream.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{ref}, s.Clock.Now())
	if err != nil {
		if _, refused := kernel.AsRejection(err); refused {
			return out, nil
		}
		return nil, err
	}
	if policy := got[ref].Data.PricingPolicy; policy != nil {
		out.policy = policy.ApparelPolicyOf()
	}
	return out, nil
}

// orderSamples is what the sample check of an order's lines found: the first refusal, and the
// lines whose missing approval the policy lets a person accept, as risks.
type orderSamples struct {
	refusal error
	risks   []order.Risk
}

// sampleLine is one line of an order as the sample check reads it: its SKU specification revision
// and where a finding about it points.
type sampleLine struct {
	sku  quote.SkuRef
	path string
}

// guardOrderSamples runs the industry's check on lines of an apparel order inside the command's
// transaction: the plugin's activation, then SampleGuard v1 for the policy's stage. ind nil (the
// command read no policy) is the default policy, which blocks.
func (s Service) guardOrderSamples(ctx context.Context, exec bentopg.Executor, ind *orderIndustry, lines []sampleLine, path string) (orderSamples, error) {
	var out orderSamples
	policy := polapi.DefaultApparelPolicy()
	if ind != nil {
		policy = ind.policy
	}
	keep := func(refusal error) {
		if out.refusal == nil {
			out.refusal = refusal
		}
	}
	if _, err := s.industryActive(ctx, exec, quote.StageActivate, path); err != nil {
		if _, refused := kernel.AsRejection(err); !refused {
			return out, err
		}
		keep(err)
	}
	stage := policy.RequiredSampleStage
	if stage == "" || stage == polapi.ApparelSampleNone {
		return out, nil
	}
	lines = slices.Clone(lines)
	slices.SortStableFunc(lines, func(a, b sampleLine) int {
		return cmp.Or(cmp.Compare(a.sku.SkuID, b.sku.SkuID), cmp.Compare(a.sku.SpecRevision, b.sku.SpecRevision))
	})
	seen := map[quote.SkuRef]bool{}
	for _, l := range lines {
		if seen[l.sku] {
			continue
		}
		seen[l.sku] = true
		ref := catapi.SampleRef{SkuID: l.sku.SkuID, SpecRevision: l.sku.SpecRevision, Stage: stage}
		v, err := catapi.ScanSampleGuard(ref, exec.QueryRow(ctx, catapi.SampleGuardSQL, catapi.SampleGuardArgs(ref)...).Scan)
		if err != nil {
			return out, err
		}
		switch {
		case v.Approved && v.Code == "":
		case v.Code == catapi.CodeSampleApprovalRequired && policy.SampleMissing == polapi.ApparelRequiresApproval:
			out.risks = append(out.risks, order.Risk{Path: l.path, Code: v.Code, Detail: stage})
		default:
			keep(v.Check(l.path))
		}
	}
	return out, nil
}

// orderSampleLines are the lines of the order's current revision as the sample check reads them.
func orderSampleLines(o *order.Order) ([]sampleLine, error) {
	rev, err := o.Revision()
	if err != nil {
		return nil, err
	}
	out := make([]sampleLine, len(rev.Lines))
	for i, l := range rev.Lines {
		out[i] = sampleLine{sku: l.Sku, path: index("/order/lines", i) + "/sku_ref"}
	}
	return out, nil
}

// proposalSampleLines are the lines an amendment proposes, which the order has once it is applied.
func proposalSampleLines(lines []orderrev.ProposedLine, prefix string) []sampleLine {
	out := make([]sampleLine, len(lines))
	for i, l := range lines {
		out[i] = sampleLine{sku: l.Sku, path: index(prefix+"/lines", i) + "/sku_ref"}
	}
	return out
}
