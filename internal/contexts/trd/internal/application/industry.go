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
// and a BOM that is not verified stay TRD's refusals. So are the two instants design 4.3 compares:
// when each sample approval was given (SampleGuard v1) and from when a sample approval must date
// because an approved substitution with sample impact made the cost BOM revision (CostBOMGuard v1).
// An approval given before such a substitution does not satisfy the quote (APP-VAL-03).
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
	// basis is the cost basis the quote is guarded against: the cost BOM revision and content hash
	// its cost snapshot was estimated from, the style revision and the sizes the estimate used. At a
	// freeze it is read from CST's snapshot and sealed with the revision; at an activation it is the
	// sealed one and nothing is read from CST, so the guard does not depend on what the activating
	// actor may read there. An industry quote without one is refused (ADR-BR-EXT-005).
	basis *quote.PluginBasis
	// refusal is what the facts already decide: no cost basis, a citation that is not the
	// snapshot's BOM, or a style that was retired or changed since the cost was estimated.
	refusal func(prefix string) error
}

func ineligible(reason string) func(prefix string) error {
	return func(prefix string) error {
		return kernel.RejectAs(cstapi.CodeCostSnapshotIneligible, kernel.CategoryInvalid, prefix+"/cost_snapshot_ref", reason)
	}
}

// industryFacts reads the facts of data d of an industry quote at stage. policy, rfq and snapshot
// are what the caller already read of POL's pricing policy revision, INQ's RFQ and CST's cost
// snapshot; a nil policy or RFQ is read here at instant at. A freeze takes its cost basis from
// snapshot (the caller's read: a snapshot the freezer does not read, or one without an estimate,
// is a refusal); an activation takes sealed, the basis its freeze sealed, and reads nothing of CST.
func (s Service) industryFacts(ctx context.Context, d quote.Data, policy *polapi.PricingPolicy, rfq *inqapi.RfqRef,
	snapshot *cstapi.ResolvedSnapshot, sealed *quote.PluginBasis, stage string, at time.Time) (industryFacts, error) {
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
	switch {
	case stage == quote.StageActivate && sealed == nil:
		f.refusal = ineligible("The revision was frozen without a sealed cost basis; revise and freeze it again")
	case stage == quote.StageActivate:
		f.basis = sealed
	case snapshot == nil || snapshot.Estimate == nil:
		f.refusal = ineligible("The cost snapshot carries no estimate of the document profile's cost provider; evaluate and freeze the costing again")
	default:
		basis := basisOf(*snapshot.Estimate)
		for _, e := range snapshot.FurtherEstimates {
			basis.Further = append(basis.Further, basisOf(e))
		}
		f.basis = &basis
		if cited := d.CostBOM; cited != nil {
			// The quote cites one cost BOM: of several styles, that of any of them.
			known := false
			for _, b := range f.basis.Styles() {
				if cited.BomID == b.BomID && cited.Revision == b.Revision && (cited.ContentSHA256 == "" || cited.ContentSHA256 == b.ContentSHA256) {
					b.Path, known = "/cost_bom_ref", true
				}
			}
			if !known {
				f.refusal = func(prefix string) error {
					return kernel.Reject(kernel.CodeReferenceInvalid, prefix+"/cost_bom_ref", "The quote cites another cost BOM revision than its cost snapshot was estimated from")
				}
			}
		}
	}
	if f.refusal == nil {
		if err := s.boundStyle(ctx, d, stage, &f); err != nil {
			return f, err
		}
	}
	if f.refusal == nil {
		f.refusal = f.staleStyle(d)
	}
	return f, nil
}

// basisOf is the cost basis estimate e of a cost snapshot gives the lines it is of.
func basisOf(e cstapi.EvaluatedEstimate) quote.PluginBasis {
	b := quote.PluginBasis{SourcingMode: e.SourcingMode, BomID: e.BOM.BomID, Revision: e.BOM.Revision, ContentSHA256: e.BOMHash, Path: "/cost_snapshot_ref",
		StyleID: e.StyleID, StyleRevision: e.StyleRev, StyleHash: e.StyleHash, Lines: []quote.PluginBasisLine{},
		Unmeasured: slices.Sorted(slices.Values(e.Unmeasured))}
	if b.Unmeasured == nil {
		b.Unmeasured = []string{}
	}
	for _, l := range e.Lines {
		b.Lines = append(b.Lines, quote.PluginBasisLine{RfqLineID: l.LineID, SkuID: l.SkuID, ColorCode: l.ColorCode, SizeCode: l.SizeCode})
	}
	return b
}

// boundStyle settles a quote whose cost basis names a style that was retired since (CAT item.retire):
// CAT answers the cells of a retired style apart from those of the styles in use. A frozen quote
// keeps the style it bound, so its activation reads the retired style's cells, alone for their SKUs,
// and staleStyle compares them as it does any style's. A quote being frozen is a new document, which
// a retired style does not take: REFERENCE_INVALID at the line's SKU.
func (s Service) boundStyle(ctx context.Context, d quote.Data, stage string, f *industryFacts) error {
	if s.Upstream.Styles == nil {
		return nil
	}
	// The style each line was estimated for: "" for a line of a cost BOM bound to a SKU.
	styles := make([]string, len(d.Lines))
	var unheld []string
	for i, l := range d.Lines {
		if b := f.basis.Of(l.RfqLineID); b != nil {
			styles[i] = b.StyleID
		}
		if style := styles[i]; style != "" && !slices.ContainsFunc(f.cells[l.Sku.SkuID], func(c catapi.StyleCell) bool { return c.ItemID == style }) {
			unheld = append(unheld, l.Sku.SkuID)
		}
	}
	unheld = slices.Compact(slices.Sorted(slices.Values(unheld)))
	var retired map[string][]catapi.StyleCell
	if catapi.ValidateStyleLookup(unheld) == nil { // as above: a SKU CAT cannot be asked about has no cell, and staleStyle refuses it
		var err error
		if retired, err = s.Upstream.Styles.ResolveRetiredStyleCells(ctx, unheld); err != nil {
			return err
		}
	}
	for i, l := range d.Lines {
		for _, c := range retired[l.Sku.SkuID] {
			switch {
			case styles[i] == "" || c.ItemID != styles[i]:
			case stage == quote.StageActivate:
				f.cells[l.Sku.SkuID] = []catapi.StyleCell{c}
			case f.refusal == nil:
				f.refusal = func(prefix string) error {
					return kernel.Reject(kernel.CodeReferenceInvalid, fmt.Sprintf("%s/lines/%d/sku_ref", prefix, i),
						"The cost was estimated for style "+c.StyleCode+", which is retired and takes no new quote")
				}
			}
		}
	}
	return nil
}

// staleStyle compares the cost basis with the style cells as CAT answers them now: every line was
// estimated, for the SKU it quotes, and, when the estimate read a style, that style's confirmed
// revision is still the one estimated, with the same content hash, and still gives the SKU the
// colour and size the cost was computed for. A difference is a stale cost (REFERENCE_STALE at the
// cost snapshot): a new evaluation is needed, never a quote on a cost of another size or width. A
// style the caller does not read has no cell and is stale too.
func (f industryFacts) staleStyle(d quote.Data) func(prefix string) error {
	stale := func(line int, why string) func(prefix string) error {
		return func(prefix string) error {
			return kernel.RejectAs(api.CodeReferenceStale, kernel.CategoryConflict, prefix+"/cost_snapshot_ref",
				fmt.Sprintf("Line %d: %s since the cost was estimated; evaluate and freeze the costing again", line, why))
		}
	}
	estimated := map[string]quote.PluginBasisLine{}
	for _, b := range f.basis.Styles() {
		for _, l := range b.Lines {
			estimated[l.RfqLineID] = l
		}
	}
	for i, l := range d.Lines {
		b := f.basis.Of(l.RfqLineID)
		e, ok := estimated[l.RfqLineID]
		if b == nil || !ok || e.SkuID != l.Sku.SkuID {
			return stale(i, "the line was not estimated for this SKU")
		}
		if b.StyleID == "" {
			continue
		}
		current := false
		for _, c := range f.cells[l.Sku.SkuID] {
			if c.ItemID == b.StyleID {
				current = c.Revision == b.StyleRevision && c.ContentHash == b.StyleHash && c.SizeCode == e.SizeCode && c.ColorCode == e.ColorCode
			}
		}
		if !current {
			return stale(i, "the style's confirmed revision, its content or the SKU's colour and size changed")
		}
	}
	return nil
}

// sizesOf returns the sizes the lines of basis b were estimated for, each once, sorted: the sizes its
// cost BOM must still have a grade for. They are the style matrix's (staleStyle), never the request's.
func sizesOf(b *quote.PluginBasis) []string {
	var out []string
	for _, l := range b.Lines {
		if l.SizeCode != "" {
			out = append(out, l.SizeCode)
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
// A line of which neither requires a stage is asked for plugin.DefaultSampleStage as a fallback
// fact: SampleGuard v1 runs before CostBOMGuard v1 (CAT before CST), so TRD cannot yet know whether
// the cost BOM revision requires a new sample after a substitution (design 4.3), and the validator,
// which learns it, must have an answer to judge — never none.
// The calls run in (SKU, stage, specification, line) order so two commands lock the approval rows
// in the same order. An unknown or inactive SKU is refused here; whether a missing approval or an
// approval of another specification revision blocks is the validator's decision (APP-VAL-03), so
// those verdicts are returned as facts by line index.
func guardSamples(ctx context.Context, exec bentopg.Executor, d quote.Data, policyStage, prefix string) (map[int][]plugin.SampleFact, error) {
	type named struct {
		index      int
		ref        catapi.SampleRef
		fromPolicy bool
		fallback   bool
	}
	var rows []named
	for i, l := range d.Lines {
		policy := policyStage != polapi.ApparelSampleNone && policyStage != ""
		own := l.SampleStage != "" && l.SampleStage != policyStage
		if policy {
			rows = append(rows, named{index: i, ref: catapi.SampleRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, Stage: policyStage}, fromPolicy: true})
		}
		if own {
			rows = append(rows, named{index: i, ref: catapi.SampleRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, Stage: l.SampleStage}})
		}
		if !policy && l.SampleStage == "" {
			rows = append(rows, named{index: i, ref: catapi.SampleRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision, Stage: plugin.DefaultSampleStage},
				fallback: true})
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
			Code: v.Code, ApprovedSpecRevision: v.ApprovedSpec, SampleApprovalID: v.ApprovalID, ApprovedAt: v.ApprovedAt, Fallback: row.fallback})
	}
	return out, nil
}

// judge runs the validator on revision rev of quote id (data d, calculation c, business hash) at
// stage and returns the plugin snapshot of its findings. A rejecting finding is returned as the
// command's refusal at prefix (the request's /args/data or the stored document's /data).
func (r industryRun) judge(id string, rev int64, d quote.Data, c *quote.Calculation, businessHash, stage, prefix string, f industryFacts,
	samples map[int][]plugin.SampleFact, boms []plugin.QuoteBOM) (*quote.PluginSnapshot, error) {
	if len(boms) == 0 || f.basis == nil {
		// No cost BOM was guarded: an industry quote is never validated without one (ADR-BR-EXT-005).
		return nil, ineligible("The quote has no cost basis to validate")(prefix)
	}
	in, err := r.input(d, c, stage, prefix, f, samples, boms)
	if err != nil {
		return nil, err
	}
	snap, err := r.validate(id, rev, businessHash, stage, f, in)
	if err != nil {
		return nil, err
	}
	if x := snap.Rejection(); x != nil {
		return nil, findingRejection(*x, prefix)
	}
	return snap, nil
}

// input is what quote.validate.v1 and outcome.check.v1 read of data d with calculation c at stage:
// the lines as the calculation bound them, with the style cells and the sample verdicts, the RFQ's
// matrix, the cost BOM of each style as CostBOMGuard v1 judged it, in the order of the cost basis
// (none: none was guarded), with what the estimate itself says is an estimate, the waivers and the
// company's policy.
func (r industryRun) input(d quote.Data, c *quote.Calculation, stage, prefix string, f industryFacts, samples map[int][]plugin.SampleFact,
	boms []plugin.QuoteBOM) (plugin.QuoteValidationInput, error) {
	var none plugin.QuoteValidationInput
	if c == nil {
		return none, kernel.Reject(kernel.CodeInvalidState, prefix, "The revision carries no server calculation")
	}
	bound := map[string]quote.LineBinding{}
	for _, b := range c.CostScope.Lines {
		bound[b.LineID] = b
	}
	in := plugin.QuoteValidationInput{Stage: stage, RfqLines: f.rfq, Policy: plugin.QuotePolicy{
		RequiredSampleStage:        f.policy.RequiredSampleStage,
		SampleMissingNeedsApproval: f.policy.SampleMissing == polapi.ApparelRequiresApproval,
		UnmeasuredNeedsApproval:    f.policy.Unmeasured == polapi.ApparelRequiresApproval}}
	styles := f.basis.Styles()
	if len(boms) > 0 && len(boms) != len(styles) {
		return none, fmt.Errorf("trd: %d cost BOMs were judged of a cost basis of %d", len(boms), len(styles))
	}
	for i, judged := range boms {
		// What the estimate itself says is an estimate, besides what the guard found on the BOM's lines.
		judged.UnmeasuredInputs = slices.Clone(judged.UnmeasuredInputs)
		for _, input := range styles[i].Unmeasured {
			if strings.HasPrefix(input, "cost_bom_line:") {
				judged.Unmeasured = true
			} else {
				judged.UnmeasuredInputs = append(judged.UnmeasuredInputs, input)
			}
		}
		if i == 0 {
			in.BOM = &judged
		} else {
			in.FurtherBOMs = append(in.FurtherBOMs, judged)
		}
	}
	for i, l := range d.Lines {
		b, ok := bound[l.LineID]
		if !ok {
			return none, kernel.Reject(kernel.CodeInvalidState, fmt.Sprintf("%s/lines/%d", prefix, i), "The calculation binds no such line")
		}
		quantity, err1 := kernel.ParseDecimal(b.Quantity, kernel.FactorFormat)
		converted, err2 := kernel.ParseDecimal(b.NormalizedQuantity, kernel.FactorFormat)
		if err1 != nil || err2 != nil {
			return none, kernel.Reject(kernel.CodeInvalidState, fmt.Sprintf("%s/lines/%d/quantity", prefix, i), "The calculation's quantity does not parse")
		}
		line := plugin.QuoteLine{Index: i, LineID: l.LineID, RfqLineID: l.RfqLineID, SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision,
			Quantity: quantity, Unit: b.Unit, Converted: converted, BaseUnit: b.CostUnit, Samples: samples[i]}
		if style := f.basis.Of(l.RfqLineID); len(styles) > 1 && style != nil {
			line.BomID = style.BomID
		}
		for _, cell := range f.cells[l.Sku.SkuID] {
			line.Styles = append(line.Styles, plugin.StyleCell{ItemID: cell.ItemID, Revision: cell.Revision, DocumentProfile: cell.DocumentProfile,
				StyleCode: cell.StyleCode, ColorCode: cell.ColorCode, SizeCode: cell.SizeCode, SpecRevision: cell.SpecRevision})
		}
		in.Lines = append(in.Lines, line)
	}
	for i, w := range d.Waivers {
		in.Waivers = append(in.Waivers, plugin.QuoteWaiver{Index: i, Kind: w.Kind, Reason: w.Reason})
	}
	return in, nil
}

// validate runs the validator on in and returns the plugin snapshot of every finding, rejecting
// ones included: the caller decides what a rejection means (a command refuses, a goal is not met).
func (r industryRun) validate(id string, rev int64, businessHash, stage string, f industryFacts, in plugin.QuoteValidationInput) (*quote.PluginSnapshot, error) {
	policy := quote.PluginPolicy{RequiredSampleStage: f.policy.RequiredSampleStage, SampleMissing: f.policy.SampleMissing, Unmeasured: f.policy.Unmeasured}
	findings, err := r.reg.Quote.ValidateQuote(in)
	if err != nil {
		return nil, fmt.Errorf("trd: the quote validator of %s refused its input: %w", r.run.PluginID, err)
	}
	stored := make([]quote.PluginFinding, len(findings))
	for i, x := range findings {
		stored[i] = quote.PluginFinding{RuleID: x.RuleID, Verdict: string(x.Verdict), Code: x.Code, Path: "/data" + x.Path, Subject: x.Subject, Message: x.Message,
			Waivable: x.Waivable, ApprovalScope: x.ApprovalScope, EvidenceIDs: slices.Clone(x.EvidenceIDs)}
	}
	return quote.NewPluginSnapshot(id, rev, stage, businessHash, r.run, policy, f.basis, stored)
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
