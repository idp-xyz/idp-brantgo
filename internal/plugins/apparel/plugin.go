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

// New returns the registration of industry.apparel: the manifest, the cost provider and the quote
// validator bound to the apparel document profile, and the bridges this process loaded. The
// packing and inspection validators are added by the composition root when it has them.
func New(opt Options) plugin.Registration {
	reg := plugin.Registration{Manifest: Manifest(), Cost: NewCostProvider(), Quote: NewQuoteValidator()}
	if _, ok := NewCRMBridge(opt.CRM); ok {
		reg.Bridges = []string{BridgeCRM}
	}
	return reg
}
