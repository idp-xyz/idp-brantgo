package application

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/costbom"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/costing"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/scenario"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The industry cost estimate of a scenario (WBS S7-03; design 4.2, ADR-BR-EXT-005).
//
// A scenario whose RFQ carries an industry document profile is costed by the cost provider
// registered for that profile, from the cost BOM revision the scenario cites (cost_bom_ref): the
// supply conditions the scenario selects are costed as for every scenario, and the provider's
// components (materials, size labour premiums, minimum surcharges, one-off fees) join them in the
// same evaluation, bound to the BOM revision and to the supply revisions the material prices came
// from. An RFQ of several styles cites one cost BOM more for each further one
// (further_cost_bom_refs): the provider runs once for each style, on the demand lines whose SKUs are
// cells of it, so a minimum and a one-off fee are judged within the style that has them. Without a provider, without a BOM, with a provider that refuses or an estimate that is not
// adoptable, the evaluation is refused: an industry costing never falls back to the generic
// calculation alone.
//
// CST reads everything the provider needs before its transaction and hands it over typed: its own
// cost BOM revision; from SUP the price of each BOM line (the one flat condition line of the
// line's supply_ref whose SKU is the material code, in the BOM line's unit and the calculation
// currency); from CAT the style cells that give each demand line's SKU its colour and size, and
// the style's effective fabric width; from POL the measurement policy of the costing context's
// pricing policy. The provider itself reads nothing.

const (
	bomRefPath  = "/args/data/cost_bom_ref"
	furtherPath = "/args/data/further_cost_bom_refs"
	modePath    = "/args/data/sourcing_mode"
)

// estimated is what prepare read and computed for an industry costing.
type estimated struct {
	profile   plugin.DocumentProfile
	estimates []*scenario.Estimate // of cost_bom_ref, then of each further cost BOM
	err       error
}

// industry reports whether the costing is of an industry document profile.
func (e estimated) industry() bool { return e.profile != "" && e.profile != plugin.ProfileGeneric }

// admit hands the estimates to the evaluation's inputs, or answers what the provider or its inputs
// refused.
func (e estimated) admit(in *scenario.Inputs) error {
	if e.err != nil {
		return e.err
	}
	if len(e.estimates) > 0 {
		in.Estimate, in.FurtherEstimates = e.estimates[0], e.estimates[1:]
	}
	return nil
}

// estimatedBy refuses an industry evaluation that carries no estimate (ADR-BR-EXT-005): an industry
// costing is never the generic calculation alone.
func (e estimated) estimatedBy(c scenario.Computed) error {
	if e.industry() && c.Result.Estimate == nil {
		return notReady(bomRefPath, "The costing was not estimated by its document profile's cost provider")
	}
	return nil
}

func notReady(path, reason string) error {
	return kernel.RejectAs(api.CodeCostInputNotReady, kernel.CategoryInvalid, path, reason)
}

func unsupported(path, reason string) error {
	return kernel.RejectAs(api.CodeDependencyNotSupported, kernel.CategoryInvalid, path, reason)
}

// underBOM moves a provider's refusal, whose path is relative to the estimate's input, under the
// member of the scenario that cites the cost BOM.
func underBOM(err error, path string) error {
	rej, ok := kernel.AsRejection(err)
	if !ok || len(rej.Fields) == 0 {
		return err
	}
	f := rej.Fields[0]
	if rest, found := strings.CutPrefix(f.Path, "/cost_bom_ref"); found {
		path += rest
	}
	return kernel.RejectAs(rej.Code, rej.Category, path, f.Reason)
}

// profileOf is the document profile of the RFQ the evaluation costs; generic when none was read.
func profileOf(in scenario.Inputs) (plugin.DocumentProfile, error) {
	if in.Rfq == nil {
		return plugin.ProfileGeneric, nil
	}
	return plugin.Canonical(in.Rfq.DocumentProfile, "/context/rfq_ref")
}

// industryEstimate computes, before CST's transaction, the estimate of an industry scenario and
// adds the supply revisions it priced from to in. For a generic RFQ it returns the generic profile
// and nothing else; a generic scenario that cites a cost BOM is refused (nothing would read it).
func (s Service) industryEstimate(ctx context.Context, in *scenario.Inputs, d scenario.Data, now time.Time) estimated {
	profile, err := profileOf(*in)
	if err != nil {
		return estimated{profile: plugin.ProfileGeneric, err: err}
	}
	out := estimated{profile: profile}
	if profile == plugin.ProfileGeneric {
		switch {
		case d.CostBOM != nil:
			out.err = plugin.ProfileMismatch(bomRefPath)
		case d.SourcingMode != "":
			out.err = plugin.ProfileMismatch(modePath)
		}
		return out
	}
	out.estimates, out.err = s.estimate(ctx, in, d, profile, now)
	return out
}

// citedBOM is one cost BOM revision the scenario cites, as the caller reads it: path is its member of
// the request, lines the demand lines it is the BOM of (indexes of the costing context's lines).
type citedBOM struct {
	ref     scenario.BOMRef
	path    string
	bom     *costbom.BOM
	content *costbom.Revision
	lines   []int
}

// estimate computes the estimate of every style of the scenario: from cost_bom_ref first, then from
// each further cost BOM in ID order (scenario.Inputs.FurtherEstimates).
func (s Service) estimate(ctx context.Context, in *scenario.Inputs, d scenario.Data, profile plugin.DocumentProfile, now time.Time) ([]*scenario.Estimate, error) {
	provider := s.Plugins.CostProviderFor(profile)
	if provider == nil {
		// ADR-BR-EXT-005: no provider for the profile is a refusal, never the generic calculation.
		return nil, plugin.NotEnabled("/context/rfq_ref")
	}
	if d.SourcingMode != scenario.SourcingFullPackage && d.SourcingMode != scenario.SourcingCutMakeTrim {
		// No default and no inference from the BOM: the scenario states how the garment is sourced.
		return nil, notReady(modePath, "A costing of this document profile states its sourcing mode: full_package or cut_make_trim")
	}
	if d.CostBOM == nil {
		return nil, notReady(bomRefPath, "A costing of this document profile is estimated from the cost BOM it cites")
	}
	if in.Context == nil || in.Context.Revision == nil {
		return nil, nil // the evaluation refuses the missing costing context itself
	}
	cited, err := s.citedBOMs(ctx, d, profile)
	if err != nil {
		return nil, err
	}
	currency, policy, err := s.estimateBasis(ctx, in.Context.Revision.Data, now)
	if err != nil {
		return nil, err
	}
	cells, err := s.styleCells(ctx, in, cited)
	if err != nil {
		return nil, err
	}
	if err = s.assignLines(ctx, in, cited, cells); err != nil {
		return nil, err
	}
	// cut_make_trim costs the company's materials, so each line needs its supply price. A full
	// package is costed by its supply conditions: the BOM's prices are not read and not bound.
	costed := d.SourcingMode == scenario.SourcingCutMakeTrim
	inputs := make([]plugin.CostEstimateInput, len(cited))
	out := make([]*scenario.Estimate, len(cited))
	first := make([]*catapi.StyleCell, len(cited))
	var refs []scenario.Ref
	for i, c := range cited {
		out[i] = &scenario.Estimate{ProviderID: provider.PluginID(), BOM: c.ref, BOMHash: c.content.Hash, SourcingMode: d.SourcingMode}
		inputs[i] = plugin.CostEstimateInput{SourcingMode: d.SourcingMode, Currency: currency,
			RequireMeasured: policy.Unmeasured != polapi.ApparelRequiresApproval,
			BOM:             plugin.CostBOM{BomID: c.bom.ID, Revision: c.content.Number, ContentSHA256: c.content.Hash, Status: string(c.content.Status)}}
		if inputs[i].Lines, first[i], err = s.demandLines(ctx, in, c, cells, out[i]); err != nil {
			return nil, err
		}
		for _, l := range c.content.Lines {
			if r := l.Supply; r != nil && costed {
				refs = append(refs, scenario.Ref{Kind: r.Kind, ID: r.ID, Revision: r.Revision})
			}
		}
	}
	supply, err := s.resolveSupply(ctx, refs, now)
	if err != nil {
		return nil, err
	}
	maps.Copy(in.Supply, supply)
	if err = s.evidenceOf(ctx, in); err != nil {
		return nil, err
	}
	configs, err := s.priceConfigs(ctx, supply, now)
	if err != nil {
		return nil, err
	}
	// The obligations the scenario's logistics offers already settle: none is charged a second time.
	var charged []string
	for _, o := range d.LogisticsOffers {
		if lg := in.Supply[o].Logistics; lg != nil {
			for _, f := range lg.Fees {
				if f.ObligationID != "" {
					charged = append(charged, f.ObligationID)
				}
			}
		}
	}
	for i, c := range cited {
		if err = bomInput(&inputs[i], out[i], c, first[i], supply, configs, costed); err != nil {
			return nil, err
		}
		inputs[i].Charged = charged
		if err = runProvider(provider, inputs[i], out[i], c.path); err != nil {
			return nil, err
		}
		// An offer settles an obligation once: what it settled of this style is not the next one's.
		charged = slices.DeleteFunc(slices.Clone(charged), func(id string) bool { return slices.Contains(out[i].Skipped, id) })
	}
	return out, nil
}

// citedBOMs reads the cost BOM revisions d cites: one the caller does not see or that does not exist
// is REFERENCE_INVALID, one of another document profile DOCUMENT_PROFILE_MISMATCH.
func (s Service) citedBOMs(ctx context.Context, d scenario.Data, profile plugin.DocumentProfile) ([]citedBOM, error) {
	out := []citedBOM{{ref: *d.CostBOM, path: bomRefPath}}
	for _, r := range d.Normalized().FurtherBOMs {
		out = append(out, citedBOM{ref: r, path: index(furtherPath, slices.Index(d.FurtherBOMs, r))})
	}
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, dec authorization.Decision) error {
		for i := range out {
			b, err := postgres.LoadBOM(ctx, exec, scope(ctx), out[i].ref.BomID, postgres.NoLock)
			if err != nil {
				return err
			}
			if b != nil && dec.Sees(b.OwnerActor, b.OwnerTeam) {
				out[i].bom, out[i].content = b, b.Revision(out[i].ref.Revision)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, c := range out {
		if c.content == nil {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, c.path, "")
		}
		if c.bom.Profile != string(profile) {
			return nil, plugin.ProfileMismatch(c.path)
		}
	}
	return out, nil
}

// styleCells asks CAT for the style cells of the demand lines' SKUs, nil when no cited cost BOM is
// bound to a style.
func (s Service) styleCells(ctx context.Context, in *scenario.Inputs, cited []citedBOM) (map[string][]catapi.StyleCell, error) {
	bound := slices.IndexFunc(cited, func(c citedBOM) bool { return c.bom.ItemID != "" })
	if bound < 0 {
		return nil, nil
	}
	if s.Upstream.Styles == nil {
		return nil, unsupported(cited[bound].path, "This process does not read style matrices")
	}
	lines := in.Context.Revision.Data.Lines
	ids := make([]string, len(lines))
	for i, l := range lines {
		ids[i] = l.SkuID
	}
	return s.Upstream.Styles.ResolveStyleCells(ctx, slices.Compact(slices.Sorted(slices.Values(ids))))
}

// covers returns the style cell of line l in c's style, and whether c is the cost BOM of l: l's SKU
// is a cell of the style c is bound to, or the SKU specification a SKU-bound cost BOM names.
func (c citedBOM) covers(l costing.Line, cells map[string][]catapi.StyleCell) (*catapi.StyleCell, bool) {
	if c.bom.ItemID == "" {
		return nil, l.SkuID == c.bom.SkuID && l.SkuSpecRevision == c.bom.SpecRevision
	}
	for _, cell := range cells[l.SkuID] {
		if cell.ItemID == c.bom.ItemID {
			return &cell, true
		}
	}
	return nil, false
}

// assignLines gives each cited cost BOM its demand lines. A scenario's only cost BOM is the BOM of
// every line (demandLines refuses a line of another style). Of several, each line has exactly one,
// that of its style, and each cost BOM has a line: a line of none or of two, or a cost BOM of no
// line, is REFERENCE_INVALID.
func (s Service) assignLines(ctx context.Context, in *scenario.Inputs, cited []citedBOM, cells map[string][]catapi.StyleCell) error {
	lines := in.Context.Revision.Data.Lines
	if len(cited) == 1 {
		for i := range lines {
			cited[0].lines = append(cited[0].lines, i)
		}
		return nil
	}
	for i, l := range lines {
		of := -1
		for n, c := range cited {
			if _, ok := c.covers(l, cells); !ok {
				continue
			}
			if of >= 0 {
				return kernel.Reject(kernel.CodeReferenceInvalid, c.path, "Demand line "+l.LineID+" is of the style of two cited cost BOMs")
			}
			of = n
		}
		if of < 0 {
			reason := "Demand line " + l.LineID + " is of the style of no cited cost BOM"
			for _, c := range cited {
				if retired, err := s.retiredFrom(ctx, c, l); err != nil {
					return err
				} else if retired {
					return kernel.Reject(kernel.CodeReferenceInvalid, c.path, styleRetired)
				}
			}
			return kernel.Reject(kernel.CodeReferenceInvalid, furtherPath, reason)
		}
		cited[of].lines = append(cited[of].lines, i)
	}
	for _, c := range cited {
		if len(c.lines) == 0 {
			return kernel.Reject(kernel.CodeReferenceInvalid, c.path, "The cost BOM is of the style of no demand line")
		}
	}
	return nil
}

const styleRetired = "The cost BOM's style is retired and takes no new estimate"

// retiredFrom reports whether l's SKU is a cell of c's style and that style is retired.
func (s Service) retiredFrom(ctx context.Context, c citedBOM, l costing.Line) (bool, error) {
	if c.bom.ItemID == "" {
		return false, nil
	}
	retired, err := s.Upstream.Styles.ResolveRetiredStyleCells(ctx, []string{l.SkuID})
	return slices.ContainsFunc(retired[l.SkuID], func(cell catapi.StyleCell) bool { return cell.ItemID == c.bom.ItemID }), err
}

// bomInput completes the provider's input with the lines and charges of cost BOM c, and est with the
// supply revisions its prices are of and with what of it is an estimate. cell is the style cell that
// gives the fabric width, nil for a cost BOM bound to a SKU.
func bomInput(input *plugin.CostEstimateInput, est *scenario.Estimate, c citedBOM, cell *catapi.StyleCell, supply map[scenario.Ref]scenario.Supply,
	configs map[scenario.Ref]scenario.Config, costed bool) error {
	for _, l := range c.content.Lines {
		line, err := bomLine(l, cell, supply, configs, input.Currency, costed, c.path)
		if err != nil {
			return err
		}
		if l.Supply != nil && costed {
			est.Supplies = append(est.Supplies, scenario.Ref{Kind: l.Supply.Kind, ID: l.Supply.ID, Revision: l.Supply.Revision})
		}
		// What of this line is an estimate, recorded with the evaluation whatever the policy: the
		// line's own parameters, and the style's fabric width when the line is costed with it. A
		// quote on the snapshot is judged on this record, so an estimated width cannot pass as
		// measured because every BOM line says measured.
		if !l.Measured {
			est.Unmeasured = append(est.Unmeasured, "cost_bom_line:"+l.LineID)
		}
		if usesStyleWidth(l, cell) && !cell.FabricWidth.Measured && !slices.Contains(est.Unmeasured, "style:fabric_width") {
			est.Unmeasured = append(est.Unmeasured, "style:fabric_width")
		}
		input.BOM.Lines = append(input.BOM.Lines, line)
	}
	for _, x := range c.content.Surcharges {
		surcharge, err := bomSurcharge(x, c.path)
		if err != nil {
			return err
		}
		input.BOM.Surcharges = append(input.BOM.Surcharges, surcharge)
	}
	return nil
}

// runProvider runs the provider on input and keeps its result in est. What it refuses, and an estimate
// that is not adoptable, is refused at path.
func runProvider(provider plugin.CostProvider, input plugin.CostEstimateInput, est *scenario.Estimate, path string) error {
	result, err := provider.Estimate(input)
	if err != nil {
		return underBOM(err, path)
	}
	if !result.Adoptable {
		reason := "The estimate is not adoptable"
		if len(result.Findings) > 0 {
			reason = result.Findings[0].Message
		}
		return kernel.RejectAs(api.CodeBOMUnverified, kernel.CategoryInvalid, path, reason)
	}
	est.Skipped = result.Skipped
	for _, u := range result.Usages {
		est.Usages = append(est.Usages, scenario.EstimateUsage{SourceLineID: u.SourceLineID, MaterialKind: u.MaterialKind, MaterialCode: u.MaterialCode,
			Usage: u.Usage.RoundHalfUp(6).String(), Unit: u.Unit})
	}
	for _, m := range result.Minimums {
		est.Minimums = append(est.Minimums, scenario.EstimateMinimum{SurchargeID: m.SurchargeID, Kind: m.Kind, MaterialCode: m.MaterialCode,
			ColorCode: m.ColorCode, Usage: m.Usage.RoundHalfUp(6).String(), Threshold: m.Threshold.RoundHalfUp(6).String(), Unit: m.Unit,
			Triggered: m.Triggered})
	}
	for _, c := range result.Components {
		out := scenario.EstimateComponent{ID: c.ID, Kind: c.Kind, SourceLineID: c.SourceLineID, ObligationID: c.ObligationID,
			MaterialCode: c.MaterialCode, ColorCode: c.ColorCode, Usage: c.Usage, Unit: c.Unit, Threshold: c.Threshold, Allocation: c.Allocation,
			RawAmount: c.RawAmount, Amount: c.Amount}
		for _, sh := range c.Shares {
			out.Shares = append(out.Shares, scenario.EstimateShare(sh))
		}
		est.Components = append(est.Components, out)
	}
	return nil
}

// estimateBasis reads from POL the calculation currency of the costing context and the apparel
// policy of its pricing policy revision, at now. A company that published no apparel policy has
// the default: an unmeasured parameter blocks (APP-D03).
func (s Service) estimateBasis(ctx context.Context, c costing.Data, now time.Time) (kernel.Currency, polapi.ApparelPolicy, error) {
	if c.CalculationCurrency == nil || c.PricingPolicy == nil {
		return kernel.Currency{}, polapi.ApparelPolicy{}, notReady("/args/data/context_ref", "The costing context revision is incomplete")
	}
	cur := polapi.ConfigRef{Kind: c.CalculationCurrency.Kind, ConfigID: c.CalculationCurrency.ID, Revision: c.CalculationCurrency.Revision}
	pol := polapi.ConfigRef{Kind: c.PricingPolicy.Kind, ConfigID: c.PricingPolicy.ID, Revision: c.PricingPolicy.Revision}
	got, err := s.Upstream.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{cur, pol}, now)
	if err != nil {
		return kernel.Currency{}, polapi.ApparelPolicy{}, err
	}
	cd, pd := got[cur].Data.Currency, got[pol].Data.PricingPolicy
	if cd == nil {
		return kernel.Currency{}, polapi.ApparelPolicy{}, kernel.Reject(kernel.CodeReferenceInvalid, "/context/calculation_currency_ref", "")
	}
	if pd == nil {
		return kernel.Currency{}, polapi.ApparelPolicy{}, kernel.Reject(kernel.CodeReferenceInvalid, "/context/pricing_policy_ref", "")
	}
	currency, err := kernel.NewCurrency(cd.Code, cd.MinorUnits)
	if err != nil {
		return kernel.Currency{}, polapi.ApparelPolicy{}, kernel.Reject(kernel.CodeReferenceInvalid, "/context/calculation_currency_ref", "")
	}
	return currency, pd.ApparelPolicyOf(), nil
}

// demandLines returns the demand lines of cost BOM c as the provider costs them: pieces, and for a
// BOM bound to a style the colour and size of each SKU in the style's confirmed matrix. A SKU that
// is no cell of the BOM's style, or is not the SKU a SKU-bound BOM names, is REFERENCE_INVALID; so
// is every SKU of a retired style, which takes no new estimate.
// It also returns the style cell of the first line (the style's fabric width), nil for none.
func (s Service) demandLines(ctx context.Context, in *scenario.Inputs, c citedBOM, cells map[string][]catapi.StyleCell,
	est *scenario.Estimate) ([]plugin.CostDemandLine, *catapi.StyleCell, error) {
	var first *catapi.StyleCell
	out := make([]plugin.CostDemandLine, 0, len(c.lines))
	for _, i := range c.lines {
		l := in.Context.Revision.Data.Lines[i]
		p := index("/context/lines", i)
		q, err := kernel.ParseDecimal(l.Quantity, kernel.QuantityFormat)
		if err != nil || q.Sign() <= 0 {
			return nil, nil, kernel.Reject(kernel.CodeInvalidKnownValue, p+"/quantity", "")
		}
		// The provider's contract counts pieces (design 4.2: 订单行数量已换算至基础单位 PCS); a demand
		// line in another unit is refused, never read as pieces.
		if u := in.Configs[scenario.Ref{Kind: l.Unit.Kind, ID: l.Unit.ID, Revision: l.Unit.Revision}].Unit; u == nil || u.Code != "PCS" {
			return nil, nil, unsupported(p+"/unit_ref", "An apparel estimate counts pieces: the demand line's unit is PCS")
		}
		line := plugin.CostDemandLine{LineID: l.LineID, SkuID: l.SkuID, Quantity: q}
		cell, ok := c.covers(l, cells)
		switch {
		case !ok && c.bom.ItemID != "":
			reason := "The SKU of demand line " + l.LineID + " is no cell of the cost BOM's confirmed style"
			if retired, err := s.retiredFrom(ctx, c, l); err != nil {
				return nil, nil, err
			} else if retired {
				reason = styleRetired
			}
			return nil, nil, kernel.Reject(kernel.CodeReferenceInvalid, c.path, reason)
		case !ok:
			return nil, nil, kernel.Reject(kernel.CodeReferenceInvalid, c.path, "The cost BOM is of another SKU specification than demand line "+l.LineID)
		case cell != nil:
			line.ColorCode, line.SizeCode = cell.ColorCode, cell.SizeCode
			if first == nil {
				first = cell
				est.StyleID, est.StyleRev, est.StyleHash = cell.ItemID, cell.Revision, cell.ContentHash
			}
		}
		out = append(out, line)
		est.Lines = append(est.Lines, scenario.EstimateLine{LineID: l.LineID, SkuID: l.SkuID, ColorCode: line.ColorCode, SizeCode: line.SizeCode})
	}
	return out, first, nil
}

func decimalOf(s string, f kernel.DecimalFormat, path string) (kernel.Decimal, error) {
	d, err := kernel.ParseDecimal(s, f)
	if err != nil {
		return kernel.Decimal{}, kernel.Reject(kernel.CodeInvalidKnownValue, path, "")
	}
	return d, nil
}

func moneyOf(minor, currency string, units int, path string) (*kernel.Money, error) {
	c, err := kernel.NewCurrency(currency, units)
	if err != nil {
		return nil, kernel.Reject(kernel.CodeInvalidKnownValue, path, "")
	}
	m, err := kernel.ParseMinor(c, minor)
	if err != nil {
		return nil, kernel.Reject(kernel.CodeInvalidKnownValue, path, "")
	}
	return &m, nil
}

// bomLine is cost BOM line l as the provider reads it, with its supply price and, for a shell
// fabric costed by length, the effective width of the style's fabric: the BOM line states the
// width its consumption was planned for, the style revision the width the fabric has. A style
// width that is an estimate makes the line unmeasured.
func bomLine(l costbom.Line, cell *catapi.StyleCell, supply map[scenario.Ref]scenario.Supply, configs map[scenario.Ref]scenario.Config,
	currency kernel.Currency, costed bool, path string) (plugin.CostBOMLine, error) {
	p := path + "/lines/" + l.LineID
	out := plugin.CostBOMLine{LineID: l.LineID, MaterialKind: l.MaterialKind, MaterialCode: l.MaterialCode, Unit: l.Unit,
		SizeGraded: l.GradingMode == costbom.GradeSizeGraded, Formula: l.FormulaBasis, Measured: l.Measured}
	var err error
	if out.Consumption, err = decimalOf(l.ConsumptionPerUnit, kernel.QuantityFormat, p+"/consumption_per_unit"); err != nil {
		return out, err
	}
	if out.Wastage, err = decimalOf(l.WastageRatio, kernel.PriceFormat, p+"/wastage_ratio"); err != nil {
		return out, err
	}
	if out.Shrinkage, err = decimalOf(l.ShrinkageFactor, kernel.PriceFormat, p+"/shrinkage_factor"); err != nil {
		return out, err
	}
	if l.FabricWidthCM != "" {
		w, err := decimalOf(l.FabricWidthCM, kernel.QuantityFormat, p+"/fabric_width_cm")
		if err != nil {
			return out, err
		}
		actual := w
		if usesStyleWidth(l, cell) {
			if actual, err = decimalOf(cell.FabricWidth.Value, kernel.QuantityFormat, p+"/fabric_width_cm"); err != nil {
				return out, err
			}
			out.Measured = out.Measured && cell.FabricWidth.Measured
		}
		out.BaseWidthCM, out.ActualWidthCM = &w, &actual
	}
	if l.FabricGSM != "" {
		g, err := decimalOf(l.FabricGSM, kernel.QuantityFormat, p+"/fabric_gsm")
		if err != nil {
			return out, err
		}
		out.GSM = &g
	}
	for _, g := range l.Grades {
		grade := plugin.CostSizeGrade{SizeCode: g.SizeCode}
		if grade.Consumption, err = decimalOf(g.ConsumptionPerUnit, kernel.QuantityFormat, p+"/size_grades"); err != nil {
			return out, err
		}
		if g.SizeCMDeltaMinor != "" {
			if grade.LabourDelta, err = moneyOf(g.SizeCMDeltaMinor, g.Currency, g.MinorUnits, p+"/size_grades"); err != nil {
				return out, err
			}
		}
		out.Grades = append(out.Grades, grade)
	}
	if l.Supply == nil || !costed {
		return out, nil // cut_make_trim: the provider refuses a line without a price; full_package reads none
	}
	out.Price, err = supplyPrice(l, supply, configs, currency, p+"/supply_ref")
	return out, err
}

// usesStyleWidth reports whether line l is costed with the style's effective fabric width: a shell
// fabric costed by length, of a BOM bound to a style.
func usesStyleWidth(l costbom.Line, cell *catapi.StyleCell) bool {
	return cell != nil && l.MaterialKind == api.MaterialShell && l.FormulaBasis == api.FormulaWidth
}

// priceConfigs reads from POL the units and currencies the lines of supply are priced in.
func (s Service) priceConfigs(ctx context.Context, supply map[scenario.Ref]scenario.Supply, now time.Time) (map[scenario.Ref]scenario.Config, error) {
	var priced []scenario.Ref
	for _, sc := range supply {
		for _, l := range lines(sc) {
			if l.PriceUnit != nil {
				priced = append(priced, *l.PriceUnit)
			}
			if l.Currency != nil {
				priced = append(priced, *l.Currency)
			}
		}
	}
	return s.resolveConfigs(ctx, priced, now)
}

// conditionLine is the line of the supply condition revision BOM line l names that prices it: the
// one condition line whose SKU is the line's material code, priced flat (one tier) in the BOM line's
// unit. Tiers and another unit are not converted: they are refused (DEPENDENCY_NOT_SUPPORTED) rather
// than priced by a rule nobody verified.
func conditionLine(l costbom.Line, supply map[scenario.Ref]scenario.Supply, configs map[scenario.Ref]scenario.Config, path string) (*scenario.ConditionLine, error) {
	sc, ok := supply[scenario.Ref{Kind: l.Supply.Kind, ID: l.Supply.ID, Revision: l.Supply.Revision}]
	if !ok || (sc.Offer == nil && sc.Terms == nil) {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "No verified supplier offer or purchase terms revision of this kind is visible")
	}
	var found []scenario.ConditionLine
	for _, cl := range lines(sc) {
		if cl.SkuID == l.MaterialCode {
			found = append(found, cl)
		}
	}
	if len(found) != 1 {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "The supply condition has not exactly one line for material "+l.MaterialCode)
	}
	cl := found[0]
	if cl.PricingMode != "flat" || len(cl.Tiers) != 1 {
		return nil, unsupported(path, "A material is priced by a flat condition line; tiers are not supported")
	}
	if cl.PriceUnit == nil || configs[*cl.PriceUnit].Unit == nil || configs[*cl.PriceUnit].Unit.Code != l.Unit {
		return nil, unsupported(path, "The price unit of the supply condition is not the cost BOM line's unit "+l.Unit)
	}
	return &cl, nil
}

// supplyPrice reads the price of BOM line l from its condition line, which is stated in the
// calculation currency: another currency is not converted either.
func supplyPrice(l costbom.Line, supply map[scenario.Ref]scenario.Supply, configs map[scenario.Ref]scenario.Config, currency kernel.Currency,
	path string) (*plugin.SupplyPrice, error) {
	cl, err := conditionLine(l, supply, configs, path)
	if err != nil {
		return nil, err
	}
	if cl.Currency == nil || configs[*cl.Currency].Currency == nil || configs[*cl.Currency].Currency.Code != currency.Code() {
		return nil, unsupported(path, "The supply condition is not priced in the calculation currency "+currency.Code())
	}
	price, err := decimalOf(cl.Tiers[0].UnitPrice, kernel.PriceFormat, path)
	if err != nil {
		return nil, err
	}
	basis, err := decimalOf(cl.PriceBasisQuantity, kernel.QuantityFormat, path)
	if err != nil {
		return nil, err
	}
	return &plugin.SupplyPrice{UnitPrice: price, Basis: basis}, nil
}

func bomSurcharge(c costbom.Surcharge, path string) (plugin.CostBOMSurcharge, error) {
	p := path + "/surcharges/" + c.SurchargeID
	out := plugin.CostBOMSurcharge{SurchargeID: c.SurchargeID, Kind: c.Kind, Scope: c.Scope, ColorCode: c.ColorCode, MaterialCode: c.MaterialCode,
		ThresholdUnit: c.MCQUnit, Allocation: c.Allocation, FeeCategory: c.FeeCategory}
	if c.MCQThreshold != "" {
		t, err := decimalOf(c.MCQThreshold, kernel.QuantityFormat, p+"/mcq_threshold")
		if err != nil {
			return out, err
		}
		out.Threshold = &t
	}
	if c.AmountMinor != "" {
		m, err := moneyOf(c.AmountMinor, c.Currency, c.MinorUnits, p+"/amount_minor")
		if err != nil {
			return out, err
		}
		out.Amount = m
	}
	return out, nil
}

// guardBOMInput re-checks, inside CST's transaction, the cost BOM revision an evaluation bound,
// through CostBOMGuard v1 on CST's own rows (the root, the revision and its lines FOR SHARE): the
// revision is still the verified one at the bound hash and no blocking substitution waits. An
// unmeasured line was the provider's decision under the company's policy when it estimated; the
// lines of a verified revision never change, so that decision still holds.
func guardBOMInput(ctx context.Context, exec bentopg.Executor, b scenario.BoundInput, path string) error {
	ref := api.CostBOMRef{BomID: b.ID, Revision: b.Revision, ContentSHA256: b.ContentHash}
	v, err := api.ScanCostBOMGuard(ref, exec.QueryRow(ctx, api.CostBOMGuardSQL, api.CostBOMGuardArgs(ref)...).Scan)
	if err != nil {
		return err
	}
	if v.Known && v.Status == api.StatusVerifiedBOM && v.Code == api.CodeBOMUnverified {
		return nil
	}
	return v.Check(path)
}
