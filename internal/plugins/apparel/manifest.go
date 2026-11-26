// Package apparel is the industry.apparel plugin (trade-extension.v1, design 2.1). It holds pure
// functions only: the cost estimate of a garment from a verified cost BOM (cost.estimate.v1) and
// the validation of an apparel quote (quote.validate.v1). It reads no database, no network, no
// clock and no random source: a context reads what a function needs and hands it over typed
// (ADR-BR-EXT-004). internal/bootstrap is the only package that wires it to the contexts.
package apparel

import "go.idp.xyz/idp-brant/internal/foundation/plugin"

// The plugin's identity. The published declaration is plugin.ApparelManifest; a company enables
// exactly that version and manifest.
const (
	PluginID = plugin.ApparelPluginID
	Version  = "0.1.0"

	// BridgeCRM is the optional bridge to CRM. It is loaded only while CRM is composed.
	BridgeCRM = "apparel.crm.bridge"
)

// Rule identifiers the plugin registers. A second plugin may not reuse one.
const (
	RuleCostBOMVerified = "APP-COST-01" // the estimate rests on a verified, measured cost BOM
	RuleStyleMatrix     = "APP-VAL-01"  // every SKU is a cell of a confirmed apparel style; units convert exactly
	RuleRfqMatrix       = "APP-VAL-02"  // the quantities are the RFQ's verified matrix
	RuleSampleCurrent   = "APP-VAL-03"  // the required sample stages are approved for the quoted specification
	RuleCostBOM         = "APP-VAL-04"  // the cited cost BOM is measured, graded for every size and without an open substitution
	RuleWaiver          = "APP-VAL-05"  // a relaxation is approved explicitly
)

// Manifest is the industry.apparel 0.1.0 manifest with the rules this implementation registers.
func Manifest() plugin.PluginManifest {
	m := plugin.ApparelManifest()
	m.Checks = []string{RuleCostBOMVerified, RuleStyleMatrix, RuleRfqMatrix, RuleSampleCurrent, RuleCostBOM, RuleWaiver}
	return m
}
