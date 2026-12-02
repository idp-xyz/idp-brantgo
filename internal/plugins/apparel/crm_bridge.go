package apparel

import crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"

// CRMBridge is apparel.crm.bridge, the optional bridge between the apparel plugin and CRM. It
// exists only in a process that composes CRM: NewCRMBridge answers false for a nil lookup, and
// nothing in the plugin needs the bridge, so a company without CRM runs the whole apparel chain
// (design 1.3; APP-T02 proves it end to end).
//
// Version 0.1.0 of the bridge decides one thing, without I/O of its own: whether an opportunity
// CRM resolved may carry an apparel inquiry of a customer.
type CRMBridge struct {
	opportunities crmapi.OpportunityLookups
}

// NewCRMBridge returns the bridge over CRM's opportunity lookup, or false when CRM is off.
func NewCRMBridge(opportunities crmapi.OpportunityLookups) (*CRMBridge, bool) {
	if opportunities == nil {
		return nil, false
	}
	return &CRMBridge{opportunities: opportunities}, true
}

// ID is the bridge's identifier in the plugin manifest's optional_bridges.
func (*CRMBridge) ID() string { return BridgeCRM }

// Opportunities is CRM's lookup, for the caller that resolves the opportunity before it asks Carries.
func (b *CRMBridge) Opportunities() crmapi.OpportunityLookups { return b.opportunities }

// Carries reports whether opportunity o, as CRM resolved it, may carry an apparel inquiry of
// customerID: it is active and it is that customer's.
func (*CRMBridge) Carries(o crmapi.OpportunityRef, customerID string) bool {
	return o.OpportunityID != "" && o.Active && o.CustomerID == customerID
}
