package apparel

import (
	"cmp"
	"maps"
	"slices"

	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// cost.estimate.v1 (design 4.2). The estimate is a function of its input alone and exact until
// the amount of one demand line of one cost BOM line, which is rounded HALF_UP once to the
// currency's minor unit:
//
//	effective consumption, direct_qty      = size consumption × (1 + wastage)
//	effective consumption, width_length_m  = size consumption × (base width ÷ actual width) × shrinkage × (1 + wastage)
//	effective consumption, gsm_weight_kg   = (size consumption in m² × GSM ÷ 1000) × shrinkage × (1 + wastage)
//	usage of a demand line                 = pieces × effective consumption
//	cost of a demand line                  = RoundHalfUp(usage × unit price ÷ price basis)
//
// The size consumption of a uniform line is the line's; of a size-graded line it is the grade of
// the demand line's size and no other: a size without a grade is BOM_SIZE_GRADE_MISSING, never the
// base size. A minimum (dye lot, trim) compares the usage of its material, per colour or over the
// order, with its threshold and, below it, is charged as an explicit surcharge that keeps the
// colour, the usage and the threshold; a threshold without an amount is CHARGE_SCOPE_UNRESOLVED,
// never zero. Sample development and pattern fees are explicit one-off components. Every surcharge
// and fee is allocated to demand lines by pieces with the largest remainder, so its shares sum to
// it to the minor unit, and one obligation is never charged twice.
//
// The sourcing mode decides what of this is cost (owner decision 2026-11-26). In cut_make_trim the
// purchase price is the processing fee and the BOM lists what the company supplies: its lines and
// charges are components, and a labor_cm line or a size labour premium is refused, because it would
// count the fee's labour twice (CHARGE_DOUBLE_COUNT). In full_package the supplier's price holds
// materials and labour: the estimate tells the usage of each line and each minimum against its
// threshold and yields no component and no amount, and it needs no supply price. The mode is the
// context's statement; the provider never infers it from the BOM.
//
// A cost BOM revision that is not verified, or one with an unmeasured line under a policy that
// demands measurement, yields no amount: the estimate is not adoptable (BOM_UNVERIFIED). The
// provider never produces a selling price.

// CostProvider is the apparel implementation of plugin.CostProvider.
type CostProvider struct{}

// NewCostProvider returns the cost provider of the apparel document profile.
func NewCostProvider() CostProvider { return CostProvider{} }

// PluginID is the plugin the provider belongs to.
func (CostProvider) PluginID() string { return PluginID }

// DocumentProfile is the profile the provider estimates for.
func (CostProvider) DocumentProfile() plugin.DocumentProfile { return plugin.ProfileApparel }

const bomPath = "/cost_bom_ref"

func refuse(code, path, reason string) error {
	category, ok := cstapi.Category(code)
	if !ok {
		return kernel.Reject(code, path, reason)
	}
	return kernel.RejectAs(code, category, path, reason)
}

// Estimate computes the estimate of in. An error is a refusal with a registered code and the
// path of the cost BOM member it is about; a result with Adoptable false carries the findings.
func (CostProvider) Estimate(in plugin.CostEstimateInput) (plugin.CostEstimateOutput, error) {
	if in.Currency.IsZero() {
		return plugin.CostEstimateOutput{}, refuse(cstapi.CodeCostInputNotReady, "/currency", "The estimate needs its calculation currency")
	}
	if len(in.Lines) == 0 {
		return plugin.CostEstimateOutput{}, refuse(cstapi.CodeCostInputNotReady, "/lines", "The estimate needs at least one demand line")
	}
	if len(in.BOM.Lines) == 0 {
		return plugin.CostEstimateOutput{}, refuse(cstapi.CodeCostInputNotReady, bomPath+"/lines", "The cost BOM has no line")
	}
	if in.SourcingMode != plugin.SourcingFullPackage && in.SourcingMode != plugin.SourcingCutMakeTrim {
		// No default and no inference from the BOM's content: the costing states how the garment is sourced.
		return plugin.CostEstimateOutput{}, refuse(cstapi.CodeCostInputNotReady, "/sourcing_mode", "The estimate needs the sourcing mode: full_package or cut_make_trim")
	}
	if findings := unverified(in); len(findings) > 0 {
		return plugin.CostEstimateOutput{Adoptable: false, Findings: findings}, nil
	}
	seen := map[string]bool{}
	for _, l := range in.Lines {
		if l.LineID == "" || seen[l.LineID] || l.Quantity.Sign() <= 0 {
			return plugin.CostEstimateOutput{}, kernel.Reject(kernel.CodeInvalidKnownValue, "/lines", "A demand line has an ID of its own and a positive quantity")
		}
		seen[l.LineID] = true
	}
	if in.SourcingMode == plugin.SourcingCutMakeTrim {
		if err := noLabour(in.BOM); err != nil {
			return plugin.CostEstimateOutput{}, err
		}
	}
	e := estimator{in: in, zero: mustMoney(in.Currency, 0), charged: map[string]bool{}, costed: in.SourcingMode == plugin.SourcingCutMakeTrim}
	for _, id := range in.Charged {
		e.charged[id] = true
	}
	lines := slices.SortedFunc(slices.Values(in.BOM.Lines), func(a, b plugin.CostBOMLine) int { return cmp.Compare(a.LineID, b.LineID) })
	for _, l := range lines {
		if err := e.material(l); err != nil {
			return plugin.CostEstimateOutput{}, err
		}
	}
	surcharges := slices.SortedFunc(slices.Values(in.BOM.Surcharges), func(a, b plugin.CostBOMSurcharge) int {
		return cmp.Compare(a.SurchargeID, b.SurchargeID)
	})
	for _, s := range surcharges {
		if err := e.surcharge(s); err != nil {
			return plugin.CostEstimateOutput{}, err
		}
	}
	total := e.zero
	for _, c := range e.components {
		total, _ = total.Add(c.Amount)
	}
	return plugin.CostEstimateOutput{Amount: total, Adoptable: true, Components: e.components, Skipped: e.skipped, Usages: e.usages, Minimums: e.minimums,
		Findings: []plugin.Finding{{RuleID: RuleCostBOMVerified, Verdict: plugin.VerdictPass, Path: bomPath}}}, nil
}

// unverified returns the findings that make the estimate not adoptable.
func unverified(in plugin.CostEstimateInput) []plugin.Finding {
	finding := func(path, message string) plugin.Finding {
		return plugin.Finding{RuleID: RuleCostBOMVerified, Verdict: plugin.VerdictReject, Code: cstapi.CodeBOMUnverified, Path: path, Message: message}
	}
	if in.BOM.Status != plugin.BOMVerified {
		return []plugin.Finding{finding(bomPath, "The cost BOM revision is "+in.BOM.Status+", not verified")}
	}
	if !in.RequireMeasured {
		return nil
	}
	var out []plugin.Finding
	for _, l := range slices.SortedFunc(slices.Values(in.BOM.Lines), func(a, b plugin.CostBOMLine) int { return cmp.Compare(a.LineID, b.LineID) }) {
		if !l.Measured {
			out = append(out, finding(bomPath+"/lines/"+l.LineID+"/measured", "The parameters of this line are estimates; the company's policy needs them measured"))
		}
	}
	return out
}

type estimator struct {
	in      plugin.CostEstimateInput
	zero    kernel.Money
	charged map[string]bool
	// costed is true in cut_make_trim: the BOM's lines and charges become components. In
	// full_package the estimate only tells usage and minimums.
	costed     bool
	components []plugin.CostComponent
	skipped    []string
	usages     []plugin.CostUsage
	minimums   []plugin.CostMinimum
	// usage is the usage of each cost BOM line by demand line, for the minimums.
	usage []lineUsage
}

type lineUsage struct {
	line   plugin.CostBOMLine
	byLine map[string]kernel.Decimal
}

func mustMoney(c kernel.Currency, minor int64) kernel.Money {
	m, err := kernel.NewMoney(c, minor)
	if err != nil {
		panic("apparel: " + err.Error())
	}
	return m
}

var (
	one      = kernel.DecimalFromInt(1)
	thousand = kernel.DecimalFromInt(1000)
)

// consumption returns the net consumption of l for size and the labour premium of that size.
func consumption(l plugin.CostBOMLine, size string) (kernel.Decimal, *kernel.Money, error) {
	if !l.SizeGraded {
		return l.Consumption, nil, nil
	}
	for _, g := range l.Grades {
		if g.SizeCode == size && size != "" {
			return g.Consumption, g.LabourDelta, nil
		}
	}
	reason := "The cost BOM line " + l.LineID + " has no grade for size " + size + "; the base size is never used instead"
	if size == "" {
		reason = "The cost BOM line " + l.LineID + " is graded by size and the demand line has no size"
	}
	return kernel.Decimal{}, nil, refuse(cstapi.CodeBOMSizeGradeMissing, bomPath+"/lines/"+l.LineID+"/size_grades", reason)
}

// effective returns the consumption of one piece after the formula basis, shrinkage and wastage.
func effective(l plugin.CostBOMLine, net kernel.Decimal) (kernel.Decimal, error) {
	p := bomPath + "/lines/" + l.LineID
	if net.Sign() <= 0 || l.Wastage.Sign() < 0 {
		return kernel.Decimal{}, kernel.Reject(kernel.CodeInvalidKnownValue, p, "A consumption is positive and a wastage ratio is not negative")
	}
	waste := one.Add(l.Wastage)
	switch l.Formula {
	case plugin.FormulaDirect:
		return net.Mul(waste), nil
	case plugin.FormulaWidth:
		if l.BaseWidthCM == nil || l.ActualWidthCM == nil || l.BaseWidthCM.Sign() <= 0 || l.ActualWidthCM.Sign() <= 0 {
			return kernel.Decimal{}, refuse(cstapi.CodeCostInputNotReady, p+"/fabric_width_cm", "A fabric costed by length needs its base and its effective width")
		}
		if l.Shrinkage.Sign() <= 0 {
			return kernel.Decimal{}, kernel.Reject(kernel.CodeInvalidKnownValue, p+"/shrinkage_factor", "A shrinkage factor is positive")
		}
		ratio, err := l.BaseWidthCM.Quo(*l.ActualWidthCM)
		if err != nil {
			return kernel.Decimal{}, err
		}
		return net.Mul(ratio).Mul(l.Shrinkage).Mul(waste), nil
	case plugin.FormulaGSM:
		if l.GSM == nil || l.GSM.Sign() <= 0 {
			return kernel.Decimal{}, refuse(cstapi.CodeCostInputNotReady, p+"/fabric_gsm", "A fabric costed by weight needs its weight per square metre")
		}
		if l.Shrinkage.Sign() <= 0 {
			return kernel.Decimal{}, kernel.Reject(kernel.CodeInvalidKnownValue, p+"/shrinkage_factor", "A shrinkage factor is positive")
		}
		kg, err := net.Mul(*l.GSM).Quo(thousand)
		if err != nil {
			return kernel.Decimal{}, err
		}
		return kg.Mul(l.Shrinkage).Mul(waste), nil
	}
	return kernel.Decimal{}, kernel.Reject(kernel.CodeInvalidKnownValue, p+"/formula_basis", "The formula basis is direct_qty, width_length_m or gsm_weight_kg")
}

// noLabour refuses, in cut_make_trim, what would count labour twice: the purchase allocation's
// price is the processing fee, so the cost BOM lists only what the company supplies. A labor_cm line
// is labour; so is a size labour premium, which the factory prices in the fee of that size's SKU
// (each SKU has its own condition line), not in the BOM.
func noLabour(bom plugin.CostBOM) error {
	for _, l := range slices.SortedFunc(slices.Values(bom.Lines), func(a, b plugin.CostBOMLine) int { return cmp.Compare(a.LineID, b.LineID) }) {
		p := bomPath + "/lines/" + l.LineID
		if l.MaterialKind == cstapi.MaterialLabor {
			return refuse(cstapi.CodeChargeDoubleCount, p+"/material_kind", "In cut_make_trim the labour is the purchase price: a labor_cm line of the cost BOM would count it twice")
		}
		for _, g := range l.Grades {
			if g.LabourDelta != nil {
				return refuse(cstapi.CodeChargeDoubleCount, p+"/size_grades", "In cut_make_trim a size labour premium belongs to the processing fee of that size's SKU, not to the cost BOM")
			}
		}
	}
	return nil
}

// material computes what one cost BOM line uses over every demand line and, in cut_make_trim,
// costs it as a material component.
func (e *estimator) material(l plugin.CostBOMLine) error {
	p := bomPath + "/lines/" + l.LineID
	if e.costed {
		if l.Price == nil {
			return refuse(cstapi.CodeCostInputNotReady, p+"/supply_ref", "The cost BOM line names no priced supply; a material is never costed at zero")
		}
		if l.Price.UnitPrice.Sign() <= 0 || l.Price.Basis.Sign() <= 0 {
			// No silent zero: a supplier's free material is not a price the estimate may take for one.
			return refuse(cstapi.CodeCostInputNotReady, p+"/supply_ref", "The supply price of a material is positive, per a positive basis quantity; a material is never costed at zero")
		}
	}
	c := plugin.CostComponent{ID: "bom:" + l.LineID, Kind: plugin.ComponentMaterial, SourceLineID: l.LineID, ObligationID: "bom:" + l.LineID,
		MaterialCode: l.MaterialCode, Unit: l.Unit, Amount: e.zero}
	usage := lineUsage{line: l, byLine: map[string]kernel.Decimal{}}
	for _, d := range e.in.Lines {
		net, _, err := consumption(l, d.SizeCode)
		if err != nil {
			return err
		}
		per, err := effective(l, net)
		if err != nil {
			return err
		}
		used := d.Quantity.Mul(per)
		usage.byLine[d.LineID] = used
		c.Usage = c.Usage.Add(used)
		if !e.costed {
			continue
		}
		raw, err := used.Mul(l.Price.UnitPrice).Quo(l.Price.Basis)
		if err != nil {
			return err
		}
		amount, err := kernel.RoundMoney(e.in.Currency, raw)
		if err != nil {
			return err
		}
		c.RawAmount = c.RawAmount.Add(raw)
		c.Amount, _ = c.Amount.Add(amount)
		c.Shares = append(c.Shares, plugin.CostShare{LineID: d.LineID, Weight: used, Amount: amount})
	}
	e.usage = append(e.usage, usage)
	e.usages = append(e.usages, plugin.CostUsage{SourceLineID: l.LineID, MaterialKind: l.MaterialKind, MaterialCode: l.MaterialCode, Unit: l.Unit, Usage: c.Usage})
	if e.costed {
		e.components = append(e.components, c)
	}
	return nil
}

// group is the demand lines one surcharge or fee is judged and charged over.
type group struct {
	color string
	lines []plugin.CostDemandLine
}

// groups returns the demand lines of s by its scope: one group per colour (the named colour only,
// when s names one), or one group of every line.
func (e *estimator) groups(s plugin.CostBOMSurcharge, path string) ([]group, error) {
	if s.Scope != plugin.ScopePerColor {
		if s.Scope != plugin.ScopePerStyle && s.Scope != plugin.ScopePerOrder {
			return nil, refuse(cstapi.CodeChargeScopeUnresolved, path+"/scope", "The scope is per_color, per_style or per_order")
		}
		return []group{{lines: e.in.Lines}}, nil
	}
	by := map[string][]plugin.CostDemandLine{}
	for _, d := range e.in.Lines {
		if d.ColorCode == "" {
			return nil, refuse(cstapi.CodeChargeScopeUnresolved, path+"/scope", "A charge per colour needs the colour of every demand line")
		}
		by[d.ColorCode] = append(by[d.ColorCode], d)
	}
	var out []group
	for _, color := range slices.Sorted(maps.Keys(by)) {
		if s.ColorCode == "" || s.ColorCode == color {
			out = append(out, group{color: color, lines: by[color]})
		}
	}
	return out, nil
}

// surcharge judges one minimum or one-off fee of the cost BOM and charges what is due.
func (e *estimator) surcharge(s plugin.CostBOMSurcharge) error {
	p := bomPath + "/surcharges/" + s.SurchargeID
	minimum := s.Kind == plugin.SurchargeDyeLot || s.Kind == plugin.SurchargeTrim
	switch {
	case !minimum && s.Kind != plugin.SurchargeSample && s.Kind != plugin.SurchargePattern:
		return refuse(cstapi.CodeChargeScopeUnresolved, p+"/surcharge_kind", "The kind of the charge is not known")
	case s.Allocation != plugin.AllocationQty && s.Allocation != plugin.AllocationLump:
		return refuse(cstapi.CodeChargeScopeUnresolved, p+"/allocation", "The allocation is order_lump_sum or allocate_by_qty")
	case minimum && s.Threshold == nil:
		return refuse(cstapi.CodeChargeScopeUnresolved, p+"/mcq_threshold", "A minimum states the quantity below which it is charged")
	case !minimum && s.Threshold != nil:
		return refuse(cstapi.CodeChargeScopeUnresolved, p+"/mcq_threshold", "A one-off fee has no threshold")
	case !e.costed && !minimum:
		return nil // full_package: a one-off fee of the BOM is the supplier's and tells nothing of usage
	case !e.costed:
		// full_package: the minimum is judged for what it tells; its amount is not the company's.
	case s.Amount == nil:
		// A threshold or a fee without an amount is never taken as zero.
		return refuse(cstapi.CodeChargeScopeUnresolved, p+"/amount_minor", "The charge states no amount")
	case s.Amount.Currency() != e.in.Currency:
		return refuse(cstapi.CodeDependencyNotSupported, p+"/currency", "A charge is stated in the calculation currency")
	case s.Amount.Sign() < 0:
		return kernel.Reject(kernel.CodeInvalidKnownValue, p+"/amount_minor", "A charge is not negative")
	}
	var materials []lineUsage
	if minimum {
		if s.MaterialCode == "" {
			return refuse(cstapi.CodeChargeScopeUnresolved, p+"/material_code", "A minimum names the material whose usage it counts")
		}
		for _, u := range e.usage {
			if u.line.MaterialCode != s.MaterialCode {
				continue
			}
			if u.line.Unit != s.ThresholdUnit {
				return refuse(cstapi.CodeChargeScopeUnresolved, p+"/mcq_unit", "The threshold's unit is not the unit of the material's cost BOM line")
			}
			materials = append(materials, u)
		}
		if len(materials) == 0 {
			return refuse(cstapi.CodeChargeScopeUnresolved, p+"/material_code", "No cost BOM line uses this material")
		}
	}
	groups, err := e.groups(s, p)
	if err != nil {
		return err
	}
	for _, g := range groups {
		c := plugin.CostComponent{ID: "surcharge:" + s.SurchargeID, Kind: plugin.ComponentOneOffFee, SourceLineID: s.SurchargeID,
			ObligationID: s.SurchargeID, MaterialCode: s.MaterialCode, ColorCode: g.color, Allocation: s.Allocation}
		if s.Amount != nil {
			c.RawAmount, c.Amount = s.Amount.Decimal(), *s.Amount
		}
		if g.color != "" {
			c.ID, c.ObligationID = c.ID+":"+g.color, c.ObligationID+":"+g.color
		}
		if minimum {
			c.Kind, c.Unit, c.Threshold = plugin.ComponentSurcharge, s.ThresholdUnit, s.Threshold
			for _, u := range materials {
				for _, d := range g.lines {
					c.Usage = c.Usage.Add(u.byLine[d.LineID])
				}
			}
			triggered := c.Usage.Cmp(*s.Threshold) < 0
			e.minimums = append(e.minimums, plugin.CostMinimum{SurchargeID: s.SurchargeID, Kind: s.Kind, MaterialCode: s.MaterialCode, ColorCode: g.color,
				Usage: c.Usage, Threshold: *s.Threshold, Unit: s.ThresholdUnit, Triggered: triggered})
			if !triggered {
				continue // the usage reaches the minimum: nothing is charged
			}
		}
		if !e.costed {
			continue // full_package: told, not charged
		}
		if e.charged[c.ObligationID] {
			e.skipped = append(e.skipped, c.ObligationID)
			continue
		}
		e.charged[c.ObligationID] = true
		over := g.lines
		if s.Allocation == plugin.AllocationLump {
			over = e.in.Lines // booked against the whole order
		}
		shares := make([]kernel.Share, len(over))
		for i, d := range over {
			shares[i] = kernel.Share{ID: d.LineID, Weight: d.Quantity}
		}
		parts, err := s.Amount.Allocate(shares)
		if err != nil {
			return kernel.Reject(kernel.CodeInvalidKnownValue, p+"/allocation", "The charge cannot be allocated to the demand lines")
		}
		for i, d := range over {
			c.Shares = append(c.Shares, plugin.CostShare{LineID: d.LineID, Weight: d.Quantity, Amount: parts[i]})
		}
		e.components = append(e.components, c)
	}
	return nil
}
