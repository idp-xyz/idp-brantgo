package apparel

import (
	crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// Options are what the composition root decides when it loads the plugin.
type Options struct {
	// CRM is the opportunity lookup of a composed CRM, nil when CRM is off. The plugin never
	// requires it: without it apparel.crm.bridge is simply not loaded (design 1.3, APP-T02).
	CRM crmapi.OpportunityLookups
}

// New returns the registration of industry.apparel: the manifest, the four extension points bound
// to the apparel document profile (cost.estimate.v1, quote.validate.v1, packing.validate.v1,
// inspection.validate.v1), the five AI contracts (ai_contracts.go), and the bridges this process
// loaded.
func New(opt Options) plugin.Registration {
	ai := NewAI()
	reg := plugin.Registration{Manifest: Manifest(), Cost: NewCostProvider(), Quote: NewQuoteValidator(),
		Packing: NewPackingValidator(), Inspection: NewInspectionValidator(),
		Semantics: ai, Context: ai, TaskProfile: ai, Actions: ai, Outcome: ai}
	if _, ok := NewCRMBridge(opt.CRM); ok {
		reg.Bridges = []string{BridgeCRM}
	}
	return reg
}
