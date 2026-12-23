package httpapi

import crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"

// CRM is what the transport needs from the optional CRM context. Nil on Config leaves the
// commands and the reads unregistered (BC-AT24): a human POST is UNSUPPORTED_CONTRACT, an AI POST
// is PERMISSION_DENIED before the body is read, and a GET under /crm/ is NOT_FOUND.
type CRM interface {
	crmapi.Commands
	crmapi.Queries
	crmapi.Auditor
	crmapi.Reconciler
}

func crmCommands(c CRM) *commandSet {
	// CRM names its objects lead_id, opportunity_id and follow_up_id, so no member is renamed to id.
	return &commandSet{bc: "crm", contract: crmapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile), commands: map[string]commandFunc{
		crmapi.CommandCaptureLead:        reflected("", "", receiptOf[crmapi.Receipt](c.CaptureLead)),
		crmapi.CommandAdvanceOpportunity: reflected("", "", receiptOf[crmapi.Receipt](c.AdvanceOpportunity)),
		crmapi.CommandRecordFollowUp:     reflected("", "", receiptOf[crmapi.Receipt](c.RecordFollowUp)),
	}}
}

const (
	crmLeads         = "/api/brant/v1/crm/leads"
	crmOpportunities = "/api/brant/v1/crm/opportunities"
	crmFollowUps     = "/api/brant/v1/crm/follow_ups"
)

func (s *server) crmRoutes(mux routeMux) {
	c := s.cfg.CRM
	mux.Handle("GET "+crmLeads, listOf(s, crmLeads, func(p map[string]string, limit int) crmapi.LeadListQuery {
		return crmapi.LeadListQuery{Status: p["status"], OwnerID: p["owner_id"], Search: p["q"], After: p["after"], Limit: limit}
	}, c.ListLeads))
	mux.Handle("GET "+crmLeads+"/{id}", s.authenticated(read(s, c.GetLead, okView[crmapi.LeadView])))
	mux.Handle("GET "+crmOpportunities, listOf(s, crmOpportunities, func(p map[string]string, limit int) crmapi.OpportunityListQuery {
		return crmapi.OpportunityListQuery{Stage: p["stage"], LeadID: p["lead_id"], CustomerID: p["customer_id"], OwnerID: p["owner_id"],
			DueBefore: p["due_before"], Search: p["q"], After: p["after"], Limit: limit}
	}, c.ListOpportunities))
	mux.Handle("GET "+crmOpportunities+"/{id}", s.authenticated(read(s, c.GetOpportunity, okView[crmapi.OpportunityView])))
	mux.Handle("GET "+crmFollowUps, listOf(s, crmFollowUps, func(p map[string]string, limit int) crmapi.FollowUpListQuery {
		return crmapi.FollowUpListQuery{LeadID: p["lead_id"], OpportunityID: p["opportunity_id"], After: p["after"], Limit: limit}
	}, c.ListFollowUps))
}

var crmReads = []readRoute{
	{crmLeads, "crm.lead.list", "crm",
		"A page of the leads the caller sees, most recently captured first (a lead is never revised), without their summaries; owner_id keeps those one actor captured, q those whose ID, company or contact contains the text. CRM is optional: a process without it has none of its routes (?status=, ?owner_id=, ?q=, ?after=, ?limit=)", nil, false},
	{crmLeads + "/{id}", "crm.lead.get", "crm", "A lead with its summary, who captured it and when", []string{"id"}, false},
	{crmOpportunities, "crm.opportunity.list", "crm",
		"A page of the opportunities the caller sees, most recently changed first (a stage that moved, a follow-up recorded); lead_id keeps those that came from one lead, q those whose ID or title contains the text; next_step and next_step_due_on are those of the latest follow-up, absent when it names none, and due_before (YYYY-MM-DD) keeps the opportunities, neither lost nor abandoned, whose next step is due before that day; close_reason is why an opportunity was lost or abandoned, absent when no reason was given; expected_amount_minor is in integer minor units, and 0 without a currency when no amount was stated (?stage=, ?lead_id=, ?customer_id=, ?owner_id=, ?due_before=, ?q=, ?after=, ?limit=)", nil, false},
	{crmOpportunities + "/{id}", "crm.opportunity.get", "crm", "An opportunity and its follow-ups, oldest first, each with who recorded it and the day its next step is due; both are absent on a follow-up recorded before CRM kept them", []string{"id"}, false},
	{crmFollowUps, "crm.follow_up.list", "crm",
		"A page of the follow-ups of the opportunities the caller sees, most recently recorded first, each with its opportunity's ID and title, what happened, the next step and the day it is due, and who recorded it (recorded_by_id, absent on one recorded before CRM kept it); lead_id keeps those of the opportunities that came from one lead (?lead_id=, ?opportunity_id=, ?after=, ?limit=)", nil, false},
}
