package application

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// quote.validate.v1 at quote.freeze and at quote.activate and quote.replace (WBS S7-03; design
// 5.2, 6.2, ADR-BR-EXT-004).
//
// A quote of an industry document profile is validated by the quote validator registered for the
// profile, after TRD's own checks, which stay first and are never waived. TRD reads what the
// validator needs and hands it over typed; the validator reads nothing.
//
// Before the transaction (industryFacts): POL's apparel policy of the quote's pricing policy
// revision (the defaults when it states none: a pp_sample approval is required, a missing approval
// and an unmeasured parameter block); CAT's confirmed style cells of the lines' SKUs, which give
// each line its size; INQ's RFQ matrix; CST's cost snapshot with the cost BOM revision it was
// estimated from.
//
// Inside the transaction, in the lock order of the freeze (ADR-BR-011): the quote root FOR UPDATE,
// the authority guard FOR SHARE, then the plugin's activation FOR SHARE (brant_ext; a new freeze
// needs it active, an activation of a quote already frozen goes on while the plugin drains), then
// CAT's SampleGuard v1 for every sample stage a line requires (the policy's stage and the line's
// own, in SKU, stage and specification order), then guardUpstream: CAT SkuGuard v1, CST
// AdoptabilityGuard v1 and CostBOMGuard v1 (once for the revision and once for every size of the
// lines' style cells), INQ, POL, PTY. The guards' verdicts that are a matter of policy
// (SAMPLE_APPROVAL_REQUIRED, SAMPLE_SPEC_MISMATCH, BOM_SIZE_GRADE_MISSING,
// BOM_SUBSTITUTION_UNAPPROVED, an unmeasured BOM) are facts for the validator; an unknown reference
// and a BOM that is not verified stay TRD's refusals.
//
// The findings merge as reject > requires_approval > pass. A rejecting finding refuses the command
// with its code at its path. Otherwise all of them are stored with the revision as a plugin
// snapshot (quote/plugin.go). At activation a finding that requires approval must be one the
// approval's freeze snapshot holds (APPROVAL_STALE otherwise).

// industryFacts is what TRD read before its transaction for an industry quote.
type industryFacts struct {
	policy polapi.ApparelPolicy
	cells  map[string][]catapi.StyleCell
	rfq    []plugin.QuoteRfqLine
	// bom is the cost BOM revision the quote is guarded against: the one its cost snapshot was
	// estimated from, pinned by hash, or the one the quote cites; nil for none. bomPath is the
	// member of the data it comes from.
	bom     *quote.CostBOMRef
	bomPath string
	// refusal is what the facts already decide (a citation that is not the snapshot's BOM).
	refusal func(prefix string) error
}

// industryFacts reads the facts of data d of an industry quote. policy, rfq and snapshot are what
// the caller already read of POL's pricing policy revision, INQ's RFQ and CST's cost snapshot; a
// nil one is read here at instant at.
func (s Service) industryFacts(ctx context.Context, d quote.Data, policy *polapi.PricingPolicy, rfq *inqapi.RfqRef,
	snapshot *cstapi.ResolvedSnapshot, at time.Time) (industryFacts, error) {
	f := industryFacts{policy: polapi.DefaultApparelPolicy(), cells: map[string][]catapi.StyleCell{}}
	if policy == nil && d.PricingPolicy != nil {
		ref := polapi.ConfigRef{Kind: d.PricingPolicy.Kind, ConfigID: d.PricingPolicy.ID, Revision: d.PricingPolicy.Revision}
		if ref.Validate("/") == nil {
			got, err := s.Upstream.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{ref}, at)
			if err != nil {
				return f, err
			}
			policy = got[ref].Data.PricingPolicy
		}
	}
	if policy != nil {
		f.policy = policy.ApparelPolicyOf()
	}
	if rfq == nil && d.Rfq != nil {
		got, err := s.Upstream.Rfqs.ResolveRfqs(ctx, []string{d.Rfq.RfqID})
		if err != nil {
			return f, err
		}
		if r, ok := got[d.Rfq.RfqID]; ok {
			rfq = &r
		}
	}
	if rfq != nil {
		for _, l := range rfq.Lines {
			q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
			if err != nil {
				continue // a line INQ could not have confirmed; the validator finds the matrix short
			}
			f.rfq = append(f.rfq, plugin.QuoteRfqLine{LineID: l.LineID, SkuID: l.SkuID, Quantity: q, UOM: l.UOM})
		}
	}
	if s.Upstream.Styles != nil && len(d.Lines) > 0 {
		ids := make([]string, len(d.Lines))
		for i, l := range d.Lines {
			ids[i] = l.Sku.SkuID
		}
		ids = slices.Compact(slices.Sorted(slices.Values(ids)))
		if catapi.ValidateStyleLookup(ids) == nil {
			cells, err := s.Upstream.Styles.ResolveStyleCells(ctx, ids)
			if err != nil {
				return f, err
			}
			f.cells = cells
		}
	}
	if snapshot == nil && d.Snapshot != nil {
		ref := cstapi.CostSnapshotRef{SnapshotID: d.Snapshot.SnapshotID, ResultHash: d.Snapshot.ResultHash}
		if ref.Validate("/") == nil {
			got, err := s.Upstream.Snapshots.ResolveSnapshots(ctx, []cstapi.CostSnapshotRef{ref}, at)
			if err != nil {
				return f, err
			}
			if rs, ok := got[ref]; ok {
				snapshot = &rs
			}
		}
	}
	cited := d.CostBOM
	var estimated *cstapi.EvaluatedEstimate
	if snapshot != nil {
		estimated = snapshot.Estimate
	}
	switch {
	case estimated != nil && cited != nil:
		if cited.BomID != estimated.BOM.BomID || cited.Revision != estimated.BOM.Revision ||
			(cited.ContentSHA256 != "" && cited.ContentSHA256 != estimated.BOMHash) {
			f.refusal = func(prefix string) error {
				return kernel.Reject(kernel.CodeReferenceInvalid, prefix+"/cost_bom_ref", "The quote cites another cost BOM revision than its cost snapshot was estimated from")
			}
		}
		f.bom = &quote.CostBOMRef{BomID: cited.BomID, Revision: cited.Revision, ContentSHA256: estimated.BOMHash, SizeCode: cited.SizeCode}
		f.bomPath = "/cost_bom_ref"
	case estimated != nil:
		f.bom = &quote.CostBOMRef{BomID: estimated.BOM.BomID, Revision: estimated.BOM.Revision, ContentSHA256: estimated.BOMHash}
		f.bomPath = "/cost_snapshot_ref"
	case cited != nil:
		f.bom, f.bomPath = cited, "/cost_bom_ref"
	}
	return f, nil
}

// sizes returns the sizes of d's lines in the confirmed apparel style matrix, each once, sorted: the
// sizes the cited cost BOM must have a grade for (a line's size comes from its SKU's cell, never
// from the request).
func (f industryFacts) sizes(d quote.Data) []string {
	var out []string
	for _, l := range d.Lines {
		for _, c := range f.cells[l.Sku.SkuID] {
			if c.DocumentProfile == string(plugin.ProfileApparel) && c.SizeCode != "" {
				out = append(out, c.SizeCode)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// industryRun is the validator of a quote's profile and what ran.
type industryRun struct {
	reg plugin.Registration
	run quote.PluginRun
}

// industryActive locks the plugin's activation FOR SHARE and returns the validator bound to the
// apparel profile. A freeze needs the plugin active; an activation needs it active or draining.
// The registered implementation must be the version and manifest the company activated.
func (s Service) industryActive(ctx context.Context, exec bentopg.Executor, stage, path string) (industryRun, error) {
	v, err := plugin.ReadActivation(ctx, exec, plugin.ApparelPluginID, string(plugin.ProfileApparel))
	if err != nil {
		return industryRun{}, err
	}
	if stage == quote.StageFreeze {
		err = v.Require(path)
	} else {
		err = v.InFlight(path)
	}
	if err != nil {
		return industryRun{}, err
	}
	reg, ok := s.Plugins.QuoteValidatorFor(plugin.ProfileApparel)
	if !ok {
		// No validator for the profile: the quote is refused, never accepted unchecked.
		return industryRun{}, plugin.NotEnabled(path)
	}
	if err = v.Runs(reg.Manifest); err != nil {
		return industryRun{}, err
	}
	m := reg.Manifest
	return industryRun{reg: reg, run: quote.PluginRun{PluginID: m.ID, PluginVersion: m.Version, ContractVersion: m.ContractVersion,
		ManifestSHA256: m.SHA256()}}, nil
}

// guardSamples calls CAT's SampleGuard v1 for every sample stage the lines of d require: the stage
// the company's policy requires of every line, and the stage a line names itself, which only adds.
// The calls run in (SKU, stage, specification, line) order so two commands lock the approval rows
// in the same order. An unknown or inactive SKU is refused here; whether a missing approval or an
// approval of another specification revision blocks is the validator's decision (APP-VAL-03), so
// those verdicts are returned as facts by line index.
func guardSamples(ctx context.Context, exec bentopg.Executor, d quote.Data, policyStage, prefix string) (map[int][]plugin.SampleFact, error) {
	type named struct {
		index      int
		ref        catapi.SampleRef
		fromPolicy bool
	}
	var rows []named
	for i, l := range d.Lines {
		if policyStage != polapi.ApparelSampleNone && policyStage != "" {
			rows = append(rows, named{i, catapi.SampleRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, Stage: policyStage}, true})
		}
		if l.SampleStage != "" && l.SampleStage != policyStage {
			rows = append(rows, named{i, catapi.SampleRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, Stage: l.SampleStage}, false})
		}
	}
	slices.SortFunc(rows, func(a, b named) int {
		return cmp.Or(cmp.Compare(a.ref.SkuID, b.ref.SkuID), cmp.Compare(a.ref.Stage, b.ref.Stage),
			cmp.Compare(a.ref.SpecRevision, b.ref.SpecRevision), cmp.Compare(a.index, b.index))
	})
	out := map[int][]plugin.SampleFact{}
	for _, row := range rows {
		v, err := catapi.ScanSampleGuard(row.ref, exec.QueryRow(ctx, catapi.SampleGuardSQL, catapi.SampleGuardArgs(row.ref)...).Scan)
		if err != nil {
			return nil, err
		}
		if !v.Approved && v.Code != catapi.CodeSampleApprovalRequired && v.Code != catapi.CodeSampleSpecMismatch {
			return nil, v.Check(fmt.Sprintf("%s/lines/%d/sample_stage", prefix, row.index))
		}
		out[row.index] = append(out[row.index], plugin.SampleFact{Stage: row.ref.Stage, FromPolicy: row.fromPolicy, Approved: v.Approved && v.Code == "",
			Code: v.Code, ApprovedSpecRevision: v.ApprovedSpec, SampleApprovalID: v.ApprovalID})
	}
	return out, nil
}

// judge runs the validator on revision rev of quote id (data d, calculation c, business hash) at
// stage and returns the plugin snapshot of its findings. A rejecting finding is returned as the
// command's refusal at prefix (the request's /args/data or the stored document's /data).
func (r industryRun) judge(id string, rev int64, d quote.Data, c *quote.Calculation, businessHash, stage, prefix string, f industryFacts,
	samples map[int][]plugin.SampleFact, bom *plugin.QuoteBOM) (*quote.PluginSnapshot, error) {
	if c == nil {
		return nil, kernel.Reject(kernel.CodeInvalidState, prefix, "The revision carries no server calculation")
	}
	bound := map[string]quote.LineBinding{}
	for _, b := range c.CostScope.Lines {
		bound[b.LineID] = b
	}
	policy := quote.PluginPolicy{RequiredSampleStage: f.policy.RequiredSampleStage, SampleMissing: f.policy.SampleMissing, Unmeasured: f.policy.Unmeasured}
	in := plugin.QuoteValidationInput{Stage: stage, RfqLines: f.rfq, BOM: bom, Policy: plugin.QuotePolicy{
		RequiredSampleStage:        f.policy.RequiredSampleStage,
		SampleMissingNeedsApproval: f.policy.SampleMissing == polapi.ApparelRequiresApproval,
		UnmeasuredNeedsApproval:    f.policy.Unmeasured == polapi.ApparelRequiresApproval}}
	for i, l := range d.Lines {
		b, ok := bound[l.LineID]
		if !ok {
			return nil, kernel.Reject(kernel.CodeInvalidState, fmt.Sprintf("%s/lines/%d", prefix, i), "The calculation binds no such line")
		}
		quantity, err1 := kernel.ParseDecimal(b.Quantity, kernel.FactorFormat)
		converted, err2 := kernel.ParseDecimal(b.NormalizedQuantity, kernel.FactorFormat)
		if err1 != nil || err2 != nil {
			return nil, kernel.Reject(kernel.CodeInvalidState, fmt.Sprintf("%s/lines/%d/quantity", prefix, i), "The calculation's quantity does not parse")
		}
		line := plugin.QuoteLine{Index: i, LineID: l.LineID, RfqLineID: l.RfqLineID, SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision,
			Quantity: quantity, Unit: b.Unit, Converted: converted, BaseUnit: b.CostUnit, Samples: samples[i]}
		for _, cell := range f.cells[l.Sku.SkuID] {
			line.Styles = append(line.Styles, plugin.StyleCell{ItemID: cell.ItemID, Revision: cell.Revision, DocumentProfile: cell.DocumentProfile,
				StyleCode: cell.StyleCode, ColorCode: cell.ColorCode, SizeCode: cell.SizeCode, SpecRevision: cell.SpecRevision})
		}
		in.Lines = append(in.Lines, line)
	}
	for i, w := range d.Waivers {
		in.Waivers = append(in.Waivers, plugin.QuoteWaiver{Index: i, Kind: w.Kind, Reason: w.Reason})
	}
	findings, err := r.reg.Quote.ValidateQuote(in)
	if err != nil {
		return nil, fmt.Errorf("trd: the quote validator of %s refused its input: %w", r.run.PluginID, err)
	}
	stored := make([]quote.PluginFinding, len(findings))
	for i, x := range findings {
		stored[i] = quote.PluginFinding{RuleID: x.RuleID, Verdict: string(x.Verdict), Code: x.Code, Path: "/data" + x.Path, Message: x.Message,
			Waivable: x.Waivable, ApprovalScope: x.ApprovalScope, EvidenceIDs: slices.Clone(x.EvidenceIDs)}
	}
	snap, err := quote.NewPluginSnapshot(id, rev, stage, businessHash, r.run, policy, stored)
	if err != nil {
		return nil, err
	}
	if x := snap.Rejection(); x != nil {
		return nil, findingRejection(*x, prefix)
	}
	return snap, nil
}

// findingRejection is a rejecting finding as the command's refusal: its registered code with the
// category its owner gives it, at the finding's path under prefix.
func findingRejection(f quote.PluginFinding, prefix string) error {
	path := prefix + strings.TrimPrefix(f.Path, "/data")
	for _, category := range []func(string) (kernel.Category, bool){api.Category, cstapi.Category, catapi.Category} {
		if c, ok := category(f.Code); ok {
			return kernel.RejectAs(f.Code, c, path, f.Message)
		}
	}
	switch f.Code {
	case plugin.CodeDocumentProfileMismatch:
		return plugin.ProfileMismatch(path)
	case kernel.CodeReferenceInvalid, kernel.CodeInvalidKnownValue, kernel.CodeSchemaInvalid, kernel.CodeInvalidState:
		return kernel.Reject(f.Code, path, f.Message)
	}
	return kernel.RejectAs(f.Code, kernel.CategoryInvalid, path, f.Message)
}

// refuseIndustryCitations refuses a quote of the generic profile that names a sample stage, cites a
// cost BOM or asks for an apparel waiver: only an industry quote's validation reads them.
func refuseIndustryCitations(d quote.Data, path string) error {
	if len(d.Waivers) > 0 {
		return plugin.ProfileMismatch(path + "/apparel_waivers")
	}
	return refuseApparelCitations(d, path)
}
