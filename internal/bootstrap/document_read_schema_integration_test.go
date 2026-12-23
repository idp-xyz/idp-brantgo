//go:build integration

package bootstrap_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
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

// readsAnswer reads each path of each read by ID of reads, and fails when the route's schema names a
// member no answer held: every member is set in the fixtures.
func readsAnswer(t *testing.T, p *schemaProbe, reads map[string][]string) {
	t.Helper()
	for route, paths := range reads {
		for _, path := range paths {
			p.get(route, path)
		}
		if unmet := p.unmet(route); len(unmet) != 0 {
			t.Errorf("GET %s: its schema names %v, which no answer held", route, unmet)
		}
	}
}

// unseenAsMissing fails unless c is answered alike for each pair: an object it does not see and one
// that does not exist (a read by ID: 404 NOT_FOUND at the same path), or a list narrowed to one and
// to the other (the same page). Only the correlation ID differs: the answer does not tell whether
// an object outside the caller's sight exists.
func unseenAsMissing(t *testing.T, c *client, pairs [][2]string) {
	t.Helper()
	for _, pair := range pairs {
		s1, unseen := c.do("GET", pair[0], nil)
		s2, missing := c.do("GET", pair[1], nil)
		delete(unseen, "correlation_id")
		delete(missing, "correlation_id")
		if s1 != s2 || !reflect.DeepEqual(unseen, missing) || (s1 != http.StatusOK && (s1 != http.StatusNotFound || unseen["code"] != "NOT_FOUND")) {
			t.Errorf("GET %s answers %d %v, GET %s %d %v", pair[0], s1, unseen, pair[1], s2, missing)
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
// and every list is read whole, narrowed by each of its filters, empty, and a page at a time; every
// member a read by ID's schema names appears in a real answer too. For each of the eight reads, an
// object the caller does not see is answered exactly as one that does not exist (review round: the
// read of a claim told them apart by the path of its NOT_FOUND).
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
		readsAnswer(t, p, map[string][]string{
			api + "/mfg/subcontracts/{id}": {api + "/mfg/subcontracts/sc.lead", api + "/mfg/subcontracts/sc.eve", api + "/mfg/subcontracts/sc.solo",
				api + "/mfg/subcontracts/sc.nt"},
			api + "/mfg/collaboration_plans/{id}": {api + "/mfg/collaboration_plans/plan.a", api + "/mfg/collaboration_plans/plan.solo"},
		})
		if v := p.get(api+"/mfg/subcontracts/{id}", api+"/mfg/subcontracts/sc.lead"); v["number"] != lead.Number || v["commitment_id"] != "commitment.1" ||
			len(v["progress"].([]any)) != 1 || len(v["handovers"].([]any)) != 2 || v["handovers_withheld"] != false {
			t.Errorf("sc.lead over HTTP: %v", v)
		}
		// A handover is seen by who sees whoever recorded it, as its stock movement is; the read says
		// that it withholds others.
		mate := documentProbe(t, w.platform, w.tenant, "mfg.mate")
		if v := mate.get(api+"/mfg/subcontracts/{id}", api+"/mfg/subcontracts/sc.lead"); len(v["handovers"].([]any)) != 1 ||
			v["handovers"].([]any)[0].(map[string]any)["movement_id"] != "mv.lead" || v["handovers_withheld"] != true {
			t.Errorf("sc.lead as the lead's team sees it: %v", v)
		}
		ann := documentProbe(t, w.platform, w.tenant, "mfg.ann")
		if status, out := ann.client.do("GET", api+"/mfg/subcontracts/sc.lead", nil); status != http.StatusNotFound || out["code"] != "NOT_FOUND" {
			t.Errorf("the east team reads the lead's subcontract: %d %v", status, out)
		}
		if out := ann.get(api+"/mfg/subcontracts", api+"/mfg/subcontracts"); len(out["subcontracts"].([]any)) != 1 {
			t.Errorf("the east team lists %v", out)
		}
		unseenAsMissing(t, ann.client, [][2]string{
			{api + "/mfg/subcontracts/sc.lead", api + "/mfg/subcontracts/sc.none"},
			{api + "/mfg/collaboration_plans/plan.a", api + "/mfg/collaboration_plans/plan.none"},
			{api + "/mfg/subcontracts?number=" + lead.Number, api + "/mfg/subcontracts?number=SUB-1999-99999"},
			{api + "/mfg/subcontracts?q=sc.lead", api + "/mfg/subcontracts?q=sc.none"},
			{api + "/mfg/subcontracts?commitment_id=commitment.1", api + "/mfg/subcontracts?commitment_id=commitment.none"},
		})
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
		movements := []string{}
		for _, id := range []string{"mv.r1", "mv.r2", "mv.i1", "mv.i2", "mv.a1", "mv.a2", s.ship, "mv.h1", "mv.h1.in"} {
			movements = append(movements, api+"/stk/movements/"+id)
		}
		// Every kind of movement is read: inbound with its layer, outbound with its allocations.
		readsAnswer(t, p, map[string][]string{
			api + "/stk/movements/{id}": movements,
			api + "/stk/balances/{sku_id}/{location_id}/{batch_id}/{custody_kind}": {api + "/stk/balances/sku.1/loc.1/batch.1/own_warehouse",
				api + "/stk/balances/sku.1/loc.factory/batch.1/external_factory_material", api + "/stk/balances/sku.2/loc.1/batch.1/own_warehouse"},
		})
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
		// Its own issue on the lead's balance: the movement, not the balance; of the lead's receipt it
		// took from, the layer's ID and nothing else.
		own := solo.get(api+"/stk/movements/{id}", api+"/stk/movements/mv.i2")
		if a := own["allocations"].([]any)[0].(map[string]any); !slices.Equal(slices.Sorted(maps.Keys(a)),
			[]string{"amount_minor", "currency", "layer_id", "minor_units", "quantity"}) {
			t.Errorf("an own issue from another's receipt states %v", a)
		}
		if a := p.get(api+"/stk/movements/{id}", api+"/stk/movements/mv.i2")["allocations"].([]any)[0].(map[string]any); a["layer_movement_id"] != "mv.r1" {
			t.Errorf("the lead reads mv.i2's allocation %v", a)
		}
		if status, out := solo.client.do("GET", api+"/stk/balances/sku.1/loc.1/batch.1/own_warehouse", nil); status != http.StatusNotFound {
			t.Errorf("an own-scope actor reads the lead's balance: %d %v", status, out)
		}
		if status, out := p.client.do("GET", api+"/stk/balances/sku.1/loc.1/batch.1/warehouse", nil); status == http.StatusOK {
			t.Errorf("a balance of no custody kind: %d %v", status, out)
		}
		// A balance viewer is not shown a shipment issue (FUL's actor's) or another's issue on the balance;
		// the east team not a handover leg (the lead's).
		mate := documentProbe(t, s.platform, s.tenant, "stk.mate")
		unseenAsMissing(t, mate.client, [][2]string{{api + "/stk/movements/" + s.ship, api + "/stk/movements/mv.none"},
			{api + "/stk/movements/mv.i1", api + "/stk/movements/mv.none"}, {api + "/stk/movements?source_id=shipment.1", api + "/stk/movements?source_id=shipment.none"}})
		ann := documentProbe(t, s.platform, s.tenant, "stk.ann")
		unseenAsMissing(t, ann.client, [][2]string{{api + "/stk/movements/mv.h1", api + "/stk/movements/mv.none"},
			{api + "/stk/movements?source_kind=mfg_handover", api + "/stk/movements?source_kind=none"}})
		unseenAsMissing(t, solo.client, [][2]string{
			{api + "/stk/movements/mv.r1", api + "/stk/movements/mv.none"},
			{api + "/stk/balances/sku.1/loc.1/batch.1/own_warehouse", api + "/stk/balances/sku.none/loc.1/batch.1/own_warehouse"},
			{api + "/stk/movements?number=" + r1.Number, api + "/stk/movements?number=GRN-1999-99999"},
			{api + "/stk/movements?source_id=shipment.1", api + "/stk/movements?source_id=shipment.none"},
			{api + "/stk/movements?sku_id=sku.2", api + "/stk/movements?sku_id=sku.none"},
		})
	})

	t.Run("clm", func(t *testing.T) {
		w := newClmFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "merch.1")
		e1, err := w.c.CLM.GetClaim(w.merch, "claim.e1")
		w.must(err)
		listsAnswer(t, p, map[string][]string{api + "/clm/claims": {"",
			"?status=closed&order_id=" + w.order.ObjectID + "&customer_id=" + e1.CustomerID + "&shipment_id=shipment.1&number=" + e1.Number + "&q=e1",
			"?status=open", "?q=nothing", "?limit=1"}})
		readsAnswer(t, p, map[string][]string{api + "/clm/claims/{id}": {api + "/clm/claims/claim.m1", api + "/clm/claims/claim.e1",
			api + "/clm/claims/claim.l1"}})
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
		m1, err := w.c.CLM.GetClaim(w.merch, "claim.m1")
		w.must(err)
		unseenAsMissing(t, ann.client, [][2]string{
			{api + "/clm/claims/claim.m1", api + "/clm/claims/claim.none"},
			{api + "/clm/claims?number=" + m1.Number, api + "/clm/claims?number=CLM-1999-99999"},
			{api + "/clm/claims?shipment_id=shipment.2", api + "/clm/claims?shipment_id=shipment.none"},
			{api + "/clm/claims?q=claim.m1", api + "/clm/claims?q=claim.none"},
		})
	})
}
