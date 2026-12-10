//go:build integration

package bootstrap_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
)

// documentProbe is a schema probe over HTTP for the caller actorID (human) of company.A in the world
// of p.
func documentProbe(t *testing.T, p *bootstrap.Platform, tenant, actorID string) *schemaProbe {
	t.Helper()
	is := newIssuer(t)
	handler, err := p.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return newSchemaProbe(t, &client{t: t, base: srv.URL, token: is.token(tenant, "company.A", actorID, "human")})
}

// listsAnswer reads each list route of lists with each of its queries, and the page after the first
// one ?limit=1 gives, and fails when the route's schema names a member no entry held.
func listsAnswer(t *testing.T, p *schemaProbe, lists map[string][]string) {
	t.Helper()
	for route, queries := range lists {
		for _, query := range queries {
			out := p.get(route, route+query)
			if query == "?limit=1" {
				next, _ := out["next"].(string)
				if next == "" {
					t.Errorf("GET %s%s has no next", route, query)
					continue
				}
				p.get(route, route+"?limit=1&after="+url.QueryEscape(next))
			}
		}
		if unmet := p.unmet(route); len(unmet) != 0 {
			t.Errorf("GET %s: its schema names %v, which no entry held", route, unmet)
		}
	}
}

// The response schemas of the reads of MFG, STK and CLM (S7-12 follow-up, ADR-BR-NUM-007) say what
// the handlers write: the workbench's types are generated from them. Every answer of the three list
// reads and of the reads by ID — subcontracts issued, in progress and cancelled, with and without a
// commitment; plans; movements of every kind, inbound with their cost layer and outbound with their
// allocations, numbered and not; balances; claims open, with a return, closed with a credit note and
// with a rejection — satisfies its schema: no member the schema does not name, none it requires
// absent, every value of the type it says. Every member a list entry names appears in a real entry,
// and every list is read whole, narrowed by each of its filters, empty, and a page at a time. An
// object the caller does not see is NOT_FOUND over HTTP as in process.
func TestDocumentReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	const api = "/api/brant/v1"
	t.Run("mfg", func(t *testing.T) {
		w := newMfgFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "mfg.lead")
		lead, err := w.c.MFG.GetSubcontract(w.lead, "sc.lead")
		w.must(err)
		listsAnswer(t, p, map[string][]string{api + "/mfg/subcontracts": {"",
			"?status=in_progress&plan_id=plan.a&factory_id=factory.1&order_id=" + w.order.ObjectID + "&commitment_id=commitment.1&number=" + lead.Number + "&q=lead",
			"?status=completed", "?q=nothing", "?limit=1"}})
		for route, paths := range map[string][]string{
			api + "/mfg/subcontracts/{id}":        {"/mfg/subcontracts/sc.lead", "/mfg/subcontracts/sc.eve", "/mfg/subcontracts/sc.solo"},
			api + "/mfg/collaboration_plans/{id}": {"/mfg/collaboration_plans/plan.a", "/mfg/collaboration_plans/plan.solo"},
		} {
			for _, path := range paths {
				p.get(route, api+path)
			}
			t.Logf("GET %s: named by the schema and in none of these answers: %v", route, p.unmet(route))
		}
		if v := p.get(api+"/mfg/subcontracts/{id}", api+"/mfg/subcontracts/sc.lead"); v["number"] != lead.Number || v["commitment_id"] != "commitment.1" ||
			len(v["progress"].([]any)) != 1 {
			t.Errorf("sc.lead over HTTP: %v", v)
		}
		ann := documentProbe(t, w.platform, w.tenant, "mfg.ann")
		if status, out := ann.client.do("GET", api+"/mfg/subcontracts/sc.lead", nil); status != http.StatusNotFound || out["code"] != "NOT_FOUND" {
			t.Errorf("the east team reads the lead's subcontract: %d %v", status, out)
		}
		if out := ann.get(api+"/mfg/subcontracts", api+"/mfg/subcontracts"); len(out["subcontracts"].([]any)) != 1 {
			t.Errorf("the east team lists %v", out)
		}
	})

	t.Run("stk", func(t *testing.T) {
		s := newStkFixture(t)
		p := documentProbe(t, s.platform, s.tenant, "stk.lead")
		r1, err := s.c.STK.GetMovement(s.lead, "mv.r1")
		s.must(err)
		listsAnswer(t, p, map[string][]string{api + "/stk/movements": {"", "?document_type=stock_adjustment", "?kind=issue",
			"?kind=receive&number=" + r1.Number + "&sku_id=sku.1&location_id=loc.1&batch_id=batch.1&custody_kind=own_warehouse" +
				"&from=2026-01-01T00:00:00.000000Z&until=2026-01-02T00:00:00.000000Z&q=r1",
			"?source_kind=ful_shipment_line&source_id=shipment.1", "?source_id=mv.h1", "?kind=receive&document_type=stock_issue", "?limit=1"}})
		for route, paths := range map[string][]string{
			api + "/stk/movements/{id}": {"/stk/movements/mv.r1", "/stk/movements/mv.r2", "/stk/movements/mv.i1", "/stk/movements/mv.i2",
				"/stk/movements/mv.a1", "/stk/movements/mv.a2", "/stk/movements/" + s.ship, "/stk/movements/mv.h1", "/stk/movements/mv.h1.in"},
			api + "/stk/balances/{sku_id}/{location_id}/{batch_id}/{custody_kind}": {"/stk/balances/sku.1/loc.1/batch.1/own_warehouse",
				"/stk/balances/sku.1/loc.factory/batch.1/external_factory_material", "/stk/balances/sku.2/loc.1/batch.1/own_warehouse"},
		} {
			for _, path := range paths {
				p.get(route, api+path)
			}
			if unmet := p.unmet(route); route == api+"/stk/movements/{id}" && len(unmet) != 0 {
				// Every kind of movement is read: inbound with its layer, outbound with its allocations.
				t.Errorf("GET %s: its schema names %v, which no answer held", route, unmet)
			}
		}
		receipt := p.get(api+"/stk/movements/{id}", api+"/stk/movements/mv.r1")
		issue := p.get(api+"/stk/movements/{id}", api+"/stk/movements/mv.i1")
		if receipt["number"] != r1.Number || receipt["cost_layer"] == nil || receipt["allocations"] != nil || issue["cost_layer"] != nil ||
			issue["total_cost_minor"] != float64(200) || len(issue["allocations"].([]any)) != 1 {
			t.Errorf("a receipt %v and an issue %v over HTTP", receipt, issue)
		}
		solo := documentProbe(t, s.platform, s.tenant, "stk.solo")
		if status, out := solo.client.do("GET", api+"/stk/movements/mv.r1", nil); status != http.StatusNotFound || out["code"] != "NOT_FOUND" {
			t.Errorf("an own-scope actor reads the lead's receipt: %d %v", status, out)
		}
		// Its own issue on the lead's balance: the movement, not the balance.
		solo.get(api+"/stk/movements/{id}", api+"/stk/movements/mv.i2")
		if status, out := solo.client.do("GET", api+"/stk/balances/sku.1/loc.1/batch.1/own_warehouse", nil); status != http.StatusNotFound {
			t.Errorf("an own-scope actor reads the lead's balance: %d %v", status, out)
		}
		if status, out := p.client.do("GET", api+"/stk/balances/sku.1/loc.1/batch.1/warehouse", nil); status == http.StatusOK {
			t.Errorf("a balance of no custody kind: %d %v", status, out)
		}
	})

	t.Run("clm", func(t *testing.T) {
		w := newClmFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "merch.1")
		e1, err := w.c.CLM.GetClaim(w.merch, "claim.e1")
		w.must(err)
		listsAnswer(t, p, map[string][]string{api + "/clm/claims": {"",
			"?status=closed&order_id=" + w.order.ObjectID + "&customer_id=" + e1.CustomerID + "&shipment_id=shipment.1&number=" + e1.Number + "&q=e1",
			"?status=open", "?q=nothing", "?limit=1"}})
		for _, path := range []string{"/clm/claims/claim.m1", "/clm/claims/claim.e1", "/clm/claims/claim.l1"} {
			p.get(api+"/clm/claims/{id}", api+path)
		}
		if unmet := p.unmet(api + "/clm/claims/{id}"); len(unmet) != 0 {
			t.Logf("GET /clm/claims/{id}: named by the schema and in none of these answers: %v", unmet)
		}
		open := p.get(api+"/clm/claims/{id}", api+"/clm/claims/claim.m1")
		if by, ok := open["closed_by"].(map[string]any); !ok || len(by) != 0 || open["remedy"] != nil || len(open["returns"].([]any)) != 1 {
			t.Errorf("an open claim with a return is written %v", open)
		}
		closed := p.get(api+"/clm/claims/{id}", api+"/clm/claims/claim.e1")
		if closed["number"] != e1.Number || closed["remedy"] == nil || closed["closed_at"] == nil || closed["sku_id"] == nil {
			t.Errorf("the closed claim over HTTP: %v", closed)
		}
		entry := p.get(api+"/clm/claims", api+"/clm/claims?q=e1")["claims"].([]any)[0].(map[string]any)
		members := slices.Sorted(maps.Keys(entry))
		want := []string{"claim_id", "closed_at", "currency", "customer_id", "minor_units", "number", "opened_at", "opened_by", "order_id", "order_line_id",
			"owner_actor_id", "reason", "remedy_amount_minor", "remedy_kind", "row_version", "shipment_id", "shipment_line_id", "shipped_quantity",
			"sku_id", "status", "unit_id"}
		if !slices.Equal(members, want) {
			t.Errorf("a closed claim's entry holds %v", members)
		}
		ann := documentProbe(t, w.platform, w.tenant, "clm.ann")
		if status, out := ann.client.do("GET", api+"/clm/claims/claim.m1", nil); status != http.StatusNotFound || out["code"] != "NOT_FOUND" {
			t.Errorf("the east team reads the merchandiser's claim: %d %v", status, out)
		}
	})
}
