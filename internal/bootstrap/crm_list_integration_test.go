//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"
	"go.idp.xyz/idp-brant/internal/kernel"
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
	follow := func(ctx context.Context, id, opportunity, next, due string) {
		_, err := w.c.CRM.RecordFollowUp(ctx, crmapi.RecordFollowUp{IdempotencyKey: w.key(), FollowUpID: id, OpportunityID: opportunity,
			ExpectedVersion: version[opportunity], Summary: "sent the line sheet", NextStep: next, DueOn: due})
		w.must(err)
		version[opportunity]++
	}
	lead(own, "lead.1", "Northwind", "Ada")
	lead(mate, "lead.2", "Contoso", "Grace")
	lead(west, "lead.3", "Fabrikam", "Lin")
	advance(own, crmapi.AdvanceOpportunity{OpportunityID: "opp.1", Title: "Spring shirts", LeadID: "lead.1", CustomerID: "customer.1", ExpectedAmountMinor: 96000, Currency: "USD"})
	advance(mate, crmapi.AdvanceOpportunity{OpportunityID: "opp.2", Title: "Winter coats", LeadID: "lead.2"})
	advance(west, crmapi.AdvanceOpportunity{OpportunityID: "opp.3", Title: "Polo shirts", CustomerID: "customer.2"})
	advance(own, crmapi.AdvanceOpportunity{OpportunityID: "opp.4", Title: "Rain jackets"})
	follow(own, "fu.1", "opp.1", "call", "2026-12-01")
	follow(west, "fu.2", "opp.3", "", "")
	follow(own, "fu.3", "opp.1", "send a sample", "2027-01-10")
	follow(mate, "fu.4", "opp.2", "quote", "2027-01-09")
	follow(own, "fu.5", "opp.4", "call again", "2026-12-20")
	advance(own, crmapi.AdvanceOpportunity{OpportunityID: "opp.1", Stage: crmapi.StageProposal})
	advance(own, crmapi.AdvanceOpportunity{OpportunityID: "opp.4", Stage: crmapi.StageAbandoned, Reason: "bought elsewhere"})

	const leads, opportunities, followUps = apiRoot + "/crm/leads", apiRoot + "/crm/opportunities", apiRoot + "/crm/follow_ups"
	l.prove(t, provedList{route: leads, rows: "leads", id: by("lead_id"), at: "captured_at", command: "crm/lead.list", get: under(leads, "lead_id"),
		filters: map[string]func(row) bool{"status=captured": is("status", "captured"), "owner_id=crm.mate": is("owner_actor_id", "crm.mate"),
			"q=TOSO": is("lead_id", "lead.2"), "q=lin": is("lead_id", "lead.3"), "q=lead.1": is("lead_id", "lead.1")}})
	l.prove(t, provedList{route: opportunities, rows: "opportunities", id: by("opportunity_id"), at: "updated_at", command: "crm/opportunity.list",
		get: under(opportunities, "opportunity_id"),
		filters: map[string]func(row) bool{"stage=proposal": is("opportunity_id", "opp.1"), "lead_id=lead.2": is("opportunity_id", "opp.2"),
			"customer_id=customer.2": is("opportunity_id", "opp.3"), "owner_id=crm.west&stage=qualified": is("opportunity_id", "opp.3"),
			"q=shirts": func(r row) bool { return r["opportunity_id"] == "opp.1" || r["opportunity_id"] == "opp.3" },
			// The next step is the latest follow-up's: that of opp.1 is due on 2027-01-10, not on the day of the one
			// before. The step of an abandoned opportunity (opp.4) is due no more.
			"due_before=2027-01-10": is("opportunity_id", "opp.2"), "due_before=2027-01-11&owner_id=crm.own": is("opportunity_id", "opp.1")}})
	l.prove(t, provedList{route: followUps, rows: "follow_ups", id: by("follow_up_id"), at: "recorded_at", command: "crm/follow_up.list",
		get:     func(r row) string { return opportunities + "/" + r["opportunity_id"].(string) },
		filters: map[string]func(row) bool{"lead_id=lead.1": is("opportunity_id", "opp.1"), "opportunity_id=opp.3": is("follow_up_id", "fu.2")}})

	readsAnswer(t, l.probe, map[string][]string{leads + "/{id}": {leads + "/lead.1"}, opportunities + "/{id}": {opportunities + "/opp.1", opportunities + "/opp.4"}})
	if o := l.probe.get(opportunities+"/{id}", opportunities+"/opp.1"); o["owner_actor_id"] != "crm.own" || o["created_at"] == o["updated_at"] ||
		o["stage"] != "proposal" || len(o["follow_ups"].([]any)) != 2 {
		t.Errorf("the opportunity is read %v", o)
	}
}

// What a follow-up and a lost opportunity remember, over HTTP: who recorded the follow-up and by when its next step is
// due, and why the opportunity was lost. A request without the new members is the request it was, what was stored
// before says nothing of them, and the reason is fixed with the stage it explains.
func TestCRMRemembersWhoAndWhen(t *testing.T) {
	w := newWorld(t)
	permissions := []string{crmapi.CommandAdvanceOpportunity, crmapi.CommandRecordFollowUp, "crm.read", "crm.audit"}
	l := newListProof(t, w, "east", "crm.own", "crm.mate", permissions...)
	own, mate := l.others["own"], l.others["team"]
	send := func(c *client, command, key string, args map[string]any) (int, map[string]any) {
		t.Helper()
		return c.do(http.MethodPost, apiRoot+"/crm/commands/"+command, map[string]any{"contract": crmapi.Contract, "command": command, "idempotency_key": key, "args": args})
	}
	ok := func(c *client, command, key string, args map[string]any) {
		t.Helper()
		if status, out := send(c, command, key, args); status != http.StatusOK || out["ok"] != true {
			t.Fatalf("%s %v: %d %v", command, args, status, out)
		}
	}
	ok(own, crmapi.CommandAdvanceOpportunity, "a1", map[string]any{"opportunity_id": "opp.1", "expected_version": 0, "title": "Spring shirts"})
	ok(own, crmapi.CommandRecordFollowUp, "f1", map[string]any{"opportunity_id": "opp.1", "expected_version": 1, "follow_up_id": "fu.1",
		"summary": "sent the line sheet", "next_step": "call", "due_on": "2027-01-08"})
	ok(mate, crmapi.CommandRecordFollowUp, "f2", map[string]any{"opportunity_id": "opp.1", "expected_version": 2, "follow_up_id": "fu.2", "summary": "called"})
	for path, args := range map[string]map[string]any{
		"/args/due_on": {"opportunity_id": "opp.1", "expected_version": 3, "follow_up_id": "fu.3", "summary": "called", "due_on": "2027-01-08"},
		"/args/reason": {"opportunity_id": "opp.1", "expected_version": 3, "stage": "proposal", "reason": "bought elsewhere"},
	} {
		command := crmapi.CommandRecordFollowUp
		if args["stage"] != nil {
			command = crmapi.CommandAdvanceOpportunity
		}
		status, out := send(own, command, "refused."+path[6:], args)
		refused(t, path, status, out, kernel.CodeSchemaInvalid)
		if refusedMember(out) != path {
			t.Fatalf("%s: %v", path, out)
		}
	}
	ok(own, crmapi.CommandAdvanceOpportunity, "a2", map[string]any{"opportunity_id": "opp.1", "expected_version": 3, "stage": "proposal"})
	ok(own, crmapi.CommandAdvanceOpportunity, "a3", map[string]any{"opportunity_id": "opp.1", "expected_version": 4, "stage": "lost", "reason": "价格高于对手 8%"})
	// The next step of a lost opportunity may still be recorded, and its reason stays.
	ok(own, crmapi.CommandRecordFollowUp, "f3", map[string]any{"opportunity_id": "opp.1", "expected_version": 5, "follow_up_id": "fu.3", "summary": "thanked them",
		"next_step": "ask again in summer", "due_on": "2027-06-01"})
	status, o := own.do(http.MethodGet, apiRoot+"/crm/opportunities/opp.1", nil)
	ups, _ := o["follow_ups"].([]any)
	if status != http.StatusOK || o["stage"] != "lost" || o["close_reason"] != "价格高于对手 8%" || len(ups) != 3 {
		t.Fatalf("the lost opportunity: %d %v", status, o)
	}
	for i, want := range []string{"crm.own call 2027-01-08", "crm.mate <nil> <nil>", "crm.own ask again in summer 2027-06-01"} {
		if f := ups[i].(row); fmt.Sprint(f["recorded_by_id"], " ", f["next_step"], " ", f["due_on"]) != want {
			t.Errorf("follow-up %d: %v, want %s", i+1, f, want)
		}
	}
	listed := oneOf(own, apiRoot+"/crm/opportunities", "opportunities", is("opportunity_id", "opp.1"))
	if listed["next_step"] != "ask again in summer" || listed["next_step_due_on"] != "2027-06-01" || listed["close_reason"] != "价格高于对手 8%" {
		t.Errorf("the lost opportunity is listed %v", listed)
	}
	if status, due := own.do(http.MethodGet, apiRoot+"/crm/opportunities?due_before=2027-12-31", nil); status != http.StatusOK || due["opportunities"] != nil {
		t.Errorf("a lost opportunity is still to be done: %v", due)
	}
	// The reason is in the audit trail too, as that of every command that ends something.
	page, err := w.c.CRM.AuditPage(l.as("crm.own"), kernel.AuditQuery{Command: crmapi.CommandAdvanceOpportunity, ObjectID: "opp.1", Outcomes: []string{"succeeded"}, Limit: 1})
	w.must(err)
	if len(page.Entries) != 1 || page.Entries[0].Reason != "价格高于对手 8%" {
		t.Errorf("the audit trail: %+v", page.Entries)
	}

	// The schema holds it: a stored reason and a stored recorder do not change, and none is stored with a stage that
	// takes none.
	for _, sql := range []string{
		`UPDATE brant_crm.opportunity SET close_reason = 'another', row_version = row_version + 1 WHERE opportunity_id = 'opp.1'`,
		`UPDATE brant_crm.opportunity SET close_reason = NULL, row_version = row_version + 1 WHERE opportunity_id = 'opp.1'`,
		`UPDATE brant_crm.follow_up SET recorded_by_id = 'crm.own' WHERE follow_up_id = 'fu.2'`,
	} {
		if err := w.exec("company.A", sql); err == nil {
			t.Errorf("accepted: %s", sql)
		}
	}
	// What was recorded before CRM kept them says nothing of its recorder and its day.
	w.must(w.exec("company.A", `INSERT INTO brant_crm.follow_up (tenant_id, company_id, follow_up_id, opportunity_id, summary, next_step, recorded_at)
		SELECT tenant_id, company_id, 'fu.0', opportunity_id, 'met at the fair', 'send the line sheet', created_at FROM brant_crm.opportunity WHERE opportunity_id = 'opp.1'`))
	before := oneOf(own, apiRoot+"/crm/follow_ups", "follow_ups", is("follow_up_id", "fu.0"))
	if _, said := before["recorded_by_id"]; said || before["due_on"] != nil || before["next_step"] != "send the line sheet" {
		t.Errorf("a follow-up from before: %v", before)
	}
}
