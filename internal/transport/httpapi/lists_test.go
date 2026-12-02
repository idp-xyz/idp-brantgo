package httpapi

import "testing"

// The list reads of the costing, cost BOM and style pages (S7-06 unit F) refuse a malformed query
// at the transport, before the context is asked: a parameter the route does not have (another
// list's filter included), a repeated or an empty one, and a limit outside 1 to 200.
func TestCostingAndStyleListRoutesRefuseMalformedQueries(t *testing.T) {
	h := newServer(t, &fakeINQ{})
	for route, foreign := range map[string]string{
		"/api/brant/v1/cst/costing_contexts": "context_id=context.1",
		"/api/brant/v1/cst/cost_scenarios":   "scenario_id=scenario.1",
		"/api/brant/v1/cst/cost_snapshots":   "status=frozen",
		"/api/brant/v1/cst/cost_boms":        "rfq_id=rfq.1",
		"/api/brant/v1/cat/items":            "sku_id=sku.1",
		"/api/brant/v1/cat/sample_approvals": "q=pp",
	} {
		for _, query := range []string{foreign, "owner=u1", "after=a&after=b", "after=", "limit=0", "limit=201", "limit=x"} {
			if a := call(t, h, "GET", route+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", route, query, a.status, a.body)
			}
		}
		if a := call(t, h, "GET", route, "", ""); a.status != 401 {
			t.Errorf("%s without a token: %d %v", route, a.status, a.body)
		}
	}
}
