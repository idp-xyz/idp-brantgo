package httpapi

import (
	"testing"

	"go.idp.xyz/idp-bento-go/application"
)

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

// The reads of MFG, STK and CLM (S7-12 follow-up, ADR-BR-NUM-007) are routed only when the context
// is composed, and their lists refuse a malformed query at the transport, before the context is
// asked: a parameter the route does not have (another of the three lists' filters included), a
// repeated or an empty one, and a limit outside 1 to 200. Every read needs a token.
func TestDocumentReadRoutesRefuseMalformedQueries(t *testing.T) {
	reads := []string{"/api/brant/v1/mfg/subcontracts", "/api/brant/v1/mfg/subcontracts/sc.1", "/api/brant/v1/mfg/collaboration_plans/plan.1",
		"/api/brant/v1/stk/movements", "/api/brant/v1/stk/movements/mv.1", "/api/brant/v1/stk/balances/sku.1/loc.1/batch.1/own_warehouse",
		"/api/brant/v1/clm/claims", "/api/brant/v1/clm/claims/claim.1"}
	without := newServer(t, &fakeINQ{})
	for _, path := range reads {
		if a := call(t, without, "GET", path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
			t.Errorf("%s without its context composed: %d %v", path, a.status, a.body)
		}
	}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, STK: struct{ STK }{}, MFG: struct{ MFG }{},
		CLM: struct{ CLM }{}, Verifier: tokens{"Bearer good": alice}, Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range reads {
		if a := call(t, h, "GET", path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", path, a.status, a.body)
		}
	}
	for route, foreign := range map[string]string{
		"/api/brant/v1/mfg/subcontracts": "kind=receive",
		"/api/brant/v1/stk/movements":    "status=open",
		"/api/brant/v1/clm/claims":       "plan_id=plan.1",
	} {
		for _, query := range []string{foreign, "owner=u1", "number=A&number=B", "q=", "after=a&after=b", "after=", "limit=0", "limit=201", "limit=x"} {
			if a := call(t, h, "GET", route+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", route, query, a.status, a.body)
			}
		}
	}
}

// The lists of PUR, QLT and FUL (the pages 采购, 供应商交货, 检验与放行 and 出运; owner 2026-12-15): the
// list of FUL is routed only when FUL is composed; every list needs a token and
// refuses a malformed query at the transport, before the context is asked: a parameter the route
// does not have (a filter of another of the six included), a repeated or an empty one, a flag that
// is not "true", and a limit outside 1 to 200.
func TestGoodsFlowListRoutesRefuseMalformedQueries(t *testing.T) {
	without := newServer(t, &fakeINQ{})
	if a := call(t, without, "GET", fulShipments, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
		t.Errorf("%s without FUL composed: %d %v", fulShipments, a.status, a.body)
	}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, QLT: struct{ QLT }{}, FUL: struct{ FUL }{},
		Verifier: tokens{"Bearer good": alice}, Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	for route, foreign := range map[string][]string{
		purDrafts:      {"number=PO-1", "draft_id=d.1"},
		purCommitments: {"commitment_id=c.1", "pending=true"},
		purDeliveries:  {"draft_id=d.1", "pending=yes", "pending=false"},
		qltInspections: {"inspection_id=i.1", "nonconforming=1"},
		qltReleases:    {"number=QC-1", "nonconforming=true", "from=2026-01-01T00:00:00Z"},
		fulShipments:   {"supplier_id=s.1", "subject_id=c.1"},
	} {
		if a := call(t, h, "GET", route, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", route, a.status, a.body)
		}
		for _, query := range append(foreign, "owner=u1", "status=a&status=b", "q=", "after=a&after=b", "after=", "limit=0", "limit=201", "limit=x") {
			if a := call(t, h, "GET", route+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", route, query, a.status, a.body)
			}
		}
	}
}

// A query string that does not parse is refused: net/url drops the pairs it cannot parse, so a
// malformed filter would otherwise answer with the unfiltered list (review of the list reads,
// 2026-12-16). The context is not asked.
func TestListRoutesRefuseAQueryStringThatDoesNotParse(t *testing.T) {
	h := newServer(t, &fakeINQ{})
	for _, route := range []string{"/api/brant/v1/inq/rfqs", "/api/brant/v1/pty/parties", purCommitments, qltInspections} {
		for _, query := range []string{"status=%zz", "status=draft&q=%", "status=a;q=b", "%zz=1"} {
			if a := call(t, h, "GET", route+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", route, query, a.status, a.body)
			}
		}
	}
}
