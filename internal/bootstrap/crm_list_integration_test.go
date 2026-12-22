//go:build integration

package bootstrap_test

import (
	"context"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"
)

// CRM's leads, opportunities and follow-ups over HTTP (S7-06): each list shows a caller what its read by ID shows it, a
// follow-up with its opportunity.
func TestCRMLists(t *testing.T) {
	w := newWorld(t)
	permissions := []string{crmapi.CommandCaptureLead, crmapi.CommandAdvanceOpportunity, crmapi.CommandRecordFollowUp, "crm.read", "crm.audit"}
	l := newListProof(t, w, "east", "crm.own", "crm.mate", permissions...)
	west := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "crm.west"), Permissions: permissions, DataScope: "own", Team: "west"})
	own, mate := l.as("crm.own"), l.as("crm.mate")
	lead := func(ctx context.Context, id, company, contact string) {
		_, err := w.c.CRM.CaptureLead(ctx, crmapi.CaptureLead{IdempotencyKey: w.key(), LeadID: id, SourceChannel: "fair", CompanyName: company,
			ContactName: contact, Summary: "asked about shirts"})
		w.must(err)
	}
	version := map[string]int64{}
	advance := func(ctx context.Context, cmd crmapi.AdvanceOpportunity) {
		cmd.IdempotencyKey, cmd.ExpectedVersion = w.key(), version[cmd.OpportunityID]
		_, err := w.c.CRM.AdvanceOpportunity(ctx, cmd)
		w.must(err)
		version[cmd.OpportunityID]++
	}
	follow := func(ctx context.Context, id, opportunity, next string) {
		_, err := w.c.CRM.RecordFollowUp(ctx, crmapi.RecordFollowUp{IdempotencyKey: w.key(), FollowUpID: id, OpportunityID: opportunity,
			ExpectedVersion: version[opportunity], Summary: "sent the line sheet", NextStep: next})
		w.must(err)
		version[opportunity]++
	}
	lead(own, "lead.1", "Northwind", "Ada")
	lead(mate, "lead.2", "Contoso", "Grace")
	lead(west, "lead.3", "Fabrikam", "Lin")
	advance(own, crmapi.AdvanceOpportunity{OpportunityID: "opp.1", Title: "Spring shirts", LeadID: "lead.1", CustomerID: "customer.1", ExpectedAmountMinor: 96000, Currency: "USD"})
	advance(mate, crmapi.AdvanceOpportunity{OpportunityID: "opp.2", Title: "Winter coats", LeadID: "lead.2"})
	advance(west, crmapi.AdvanceOpportunity{OpportunityID: "opp.3", Title: "Polo shirts", CustomerID: "customer.2"})
	follow(own, "fu.1", "opp.1", "call")
	follow(west, "fu.2", "opp.3", "")
	follow(own, "fu.3", "opp.1", "send a sample")
	follow(mate, "fu.4", "opp.2", "quote")
	advance(own, crmapi.AdvanceOpportunity{OpportunityID: "opp.1", Stage: crmapi.StageProposal})

	const leads, opportunities, followUps = apiRoot + "/crm/leads", apiRoot + "/crm/opportunities", apiRoot + "/crm/follow_ups"
	l.prove(t, provedList{route: leads, rows: "leads", id: by("lead_id"), at: "captured_at", command: "crm/lead.list", get: under(leads, "lead_id"),
		filters: map[string]func(row) bool{"status=captured": is("status", "captured"), "owner_id=crm.mate": is("owner_actor_id", "crm.mate"),
			"q=TOSO": is("lead_id", "lead.2"), "q=lin": is("lead_id", "lead.3"), "q=lead.1": is("lead_id", "lead.1")}})
	l.prove(t, provedList{route: opportunities, rows: "opportunities", id: by("opportunity_id"), at: "updated_at", command: "crm/opportunity.list",
		get: under(opportunities, "opportunity_id"),
		filters: map[string]func(row) bool{"stage=proposal": is("opportunity_id", "opp.1"), "lead_id=lead.2": is("opportunity_id", "opp.2"),
			"customer_id=customer.2": is("opportunity_id", "opp.3"), "owner_id=crm.west&stage=qualified": is("opportunity_id", "opp.3"),
			"q=shirts": func(r row) bool { return r["opportunity_id"] != "opp.2" }}})
	l.prove(t, provedList{route: followUps, rows: "follow_ups", id: by("follow_up_id"), at: "recorded_at", command: "crm/follow_up.list",
		get:     func(r row) string { return opportunities + "/" + r["opportunity_id"].(string) },
		filters: map[string]func(row) bool{"lead_id=lead.1": is("opportunity_id", "opp.1"), "opportunity_id=opp.3": is("follow_up_id", "fu.2")}})

	readsAnswer(t, l.probe, map[string][]string{leads + "/{id}": {leads + "/lead.1"}, opportunities + "/{id}": {opportunities + "/opp.1"}})
	if o := l.probe.get(opportunities+"/{id}", opportunities+"/opp.1"); o["owner_actor_id"] != "crm.own" || o["created_at"] == o["updated_at"] ||
		o["stage"] != "proposal" || len(o["follow_ups"].([]any)) != 2 {
		t.Errorf("the opportunity is read %v", o)
	}
}
