package httpapi

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The credit and order result reads of listedSTL record the query they are asked (ui-reads-d).

func (f *listedSTL) ListCustomerCredits(_ context.Context, q stlapi.CustomerCreditListQuery) (stlapi.CustomerCreditPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.CustomerCreditPage{}, nil
}

func (f *listedSTL) ListLimitRequests(_ context.Context, q stlapi.LimitRequestListQuery) (stlapi.LimitRequestPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.LimitRequestPage{}, nil
}

func (f *listedSTL) GetLimitRequest(_ context.Context, id string) (stlapi.LimitRequestDetail, error) {
	f.asked = append(f.asked, id)
	if id != "limit.1" {
		return stlapi.LimitRequestDetail{}, kernel.Reject(kernel.CodeNotFound, "/id", "")
	}
	return stlapi.LimitRequestDetail{PartyID: "customer.1", LimitRequestView: stlapi.LimitRequestView{RequestID: id, Status: stlapi.RequestRequested,
		Version: 1, Currency: "USD", AmountMinor: "1000000"}}, nil
}

func (f *listedSTL) ListReservations(_ context.Context, q stlapi.ReservationListQuery) (stlapi.ReservationPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.ReservationPage{}, nil
}

func (f *listedSTL) ListDecisions(_ context.Context, q stlapi.DecisionListQuery) (stlapi.DecisionPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.DecisionPage{Decisions: []stlapi.DecisionView{{DecisionID: "dec.1", PartyID: "customer.1", Status: stlapi.DecisionOpen,
		Reasons: []string{"CREDIT_LIMIT_EXCEEDED"}, ExcessMinor: "100000"}}, Next: "next.1"}, nil
}

func (f *listedSTL) ListOrderResults(_ context.Context, q stlapi.OrderResultListQuery) (stlapi.OrderResultPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.OrderResultPage{}, nil
}

// The lists of the pages 客户信用 and 订单损益 (owner 2026-12-21, ui-reads-d) are routed only when STL is composed; each
// needs a token, refuses a malformed query before STL is asked — a parameter the route does not have (a filter of a
// neighbouring list), a repeated or an empty one, a flag that is not "true", a limit outside 1 to 200 — and hands each
// filter to the member it names, the flag as a boolean; a page is written with its entries and next, an empty one as
// {"ok": true}. The limit request's read by ID hands on its ID and answers NOT_FOUND as STL does.
func TestCreditAndResultListRoutes(t *testing.T) {
	const api = "/api/brant/v1"
	routes := []struct {
		path, query string
		foreign     []string
		want        any
	}{
		{api + "/stl/customer_credits", "party_id=c.1&limit_status=in_force&request_pending=true&q=x",
			[]string{"status=open", "order_id=o.1", "request_pending=yes", "request_pending=false"},
			stlapi.CustomerCreditListQuery{PartyID: "c.1", LimitStatus: "in_force", RequestPending: true, Search: "x", After: "a", Limit: 7}},
		{api + "/stl/credit_limit_requests", "party_id=c.1&status=requested&from=f&until=u&q=x", []string{"order_id=o.1", "limit_status=none"},
			stlapi.LimitRequestListQuery{PartyID: "c.1", Status: "requested", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/credit_reservations", "party_id=c.1&order_id=o.1&status=consumed&from=f&until=u&q=x", []string{"basis=within_limit",
			"counterparty_id=c.1"},
			stlapi.ReservationListQuery{PartyID: "c.1", OrderID: "o.1", Status: "consumed", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/credit_decisions", "party_id=c.1&order_id=o.1&status=open&from=f&until=u&q=x", []string{"reason=CREDIT_LIMIT_EXCEEDED",
			"request_pending=true"},
			stlapi.DecisionListQuery{PartyID: "c.1", OrderID: "o.1", Status: "open", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/order_results", "order_id=o.1&customer_id=c.1&status=settled&from=f&until=u&q=x", []string{"party_id=c.1", "number=X-1"},
			stlapi.OrderResultListQuery{OrderID: "o.1", CustomerID: "c.1", Status: "settled", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
	}
	base := Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})}
	without, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{api + "/stl/customer_credits", api + "/stl/credit_limit_requests", api + "/stl/credit_limit_requests/limit.1",
		api + "/stl/credit_reservations", api + "/stl/credit_decisions", api + "/stl/order_results"} {
		if a := call(t, without, "GET", path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
			t.Errorf("%s without STL composed: %d %v", path, a.status, a.body)
		}
	}
	stl := &listedSTL{}
	base.STL = stl
	h, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		if a := call(t, h, "GET", r.path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", r.path, a.status, a.body)
		}
		for _, query := range append(r.foreign, "owner=u1", "q=A&q=B", "q=", "after=a&after=b", "after=", "limit=0", "limit=201", "limit=x") {
			if a := call(t, h, "GET", r.path+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", r.path, query, a.status, a.body)
			}
		}
	}
	if len(stl.asked) != 0 {
		t.Fatalf("STL was asked a malformed query: %v", stl.asked)
	}
	for _, r := range routes {
		a := call(t, h, "GET", r.path+"?"+r.query+"&after=a&limit=7", "Bearer good", "")
		if a.status != 200 || a.body["ok"] != true || len(stl.asked) != 1 || !reflect.DeepEqual(stl.asked[0], r.want) {
			t.Errorf("%s?%s: %d %v; STL was asked %+v, want %+v", r.path, r.query, a.status, a.body, stl.asked, r.want)
		}
		if r.path == api+"/stl/credit_decisions" {
			list, _ := a.body["decisions"].([]any)
			if len(list) != 1 || a.body["next"] != "next.1" || list[0].(map[string]any)["excess_minor"] != "100000" {
				t.Errorf("a page of decisions is written %v", a.body)
			}
		} else if len(a.body) != 1 {
			t.Errorf("%s: a page without an entry is written %v", r.path, a.body)
		}
		stl.asked = nil
	}
	// The flag absent is false.
	if a := call(t, h, "GET", api+"/stl/customer_credits", "Bearer good", ""); a.status != 200 || len(stl.asked) != 1 ||
		stl.asked[0] != (stlapi.CustomerCreditListQuery{}) {
		t.Errorf("customer credits without a query: %d; STL was asked %+v", a.status, stl.asked)
	}
	stl.asked = nil
	if a := call(t, h, "GET", api+"/stl/credit_limit_requests/limit.1", "Bearer good", ""); a.status != 200 || a.body["party_id"] != "customer.1" ||
		a.body["request_id"] != "limit.1" || a.body["amount_minor"] != "1000000" || !reflect.DeepEqual(stl.asked, []any{"limit.1"}) {
		t.Errorf("a limit request: %d %v; STL was asked %v", a.status, a.body, stl.asked)
	}
	if a := call(t, h, "GET", api+"/stl/credit_limit_requests/limit.2", "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
		t.Errorf("a limit request STL does not show: %d %v", a.status, a.body)
	}
}

// The closed filters of the credit and order result lists carry the contexts' own sets in the contract (their queries'
// Validate accepts each value the document names and refuses another word and a value in another case at its member),
// the periods are UTC timestamps (a day is refused), and no other parameter has an enum, a pattern or a format.
func TestCreditAndResultListsStateTheirClosedFilters(t *testing.T) {
	const api = "/api/brant/v1"
	routes := map[string]struct {
		enums map[string][]string
		times []string
	}{
		api + "/stl/customer_credits":      {map[string][]string{"limit_status": stlapi.LimitStatuses}, nil},
		api + "/stl/credit_limit_requests": {map[string][]string{"status": stlapi.LimitRequestStatuses}, period},
		api + "/stl/credit_reservations":   {map[string][]string{"status": stlapi.ReservationStatuses}, period},
		api + "/stl/credit_decisions":      {map[string][]string{"status": stlapi.DecisionStatuses}, period},
		api + "/stl/order_results":         {map[string][]string{"status": stlapi.OrderResultStatuses}, period},
	}
	stl := &listedSTL{}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, STL: stl, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	asked := func(path, query string) error {
		t.Helper()
		stl.asked = nil
		if a := call(t, h, "GET", path+"?"+query, "Bearer good", ""); a.status != 200 || len(stl.asked) != 1 {
			t.Fatalf("%s?%s: %d %v, asked %v", path, query, a.status, a.body, stl.asked)
		}
		return stl.asked[0].(validated).Validate()
	}
	refusedAt := func(err error, path string) bool {
		rej, ok := kernel.AsRejection(err)
		return ok && rej.Code == kernel.CodeSchemaInvalid && len(rej.Fields) == 1 && rej.Fields[0].Path == path
	}
	doc, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var contract map[string]any
	if err := json.Unmarshal(doc, &contract); err != nil {
		t.Fatal(err)
	}
	for path, want := range routes {
		l := listRoutes[path]
		if !maps.EqualFunc(l.enums, want.enums, slices.Equal) || !slices.Equal(l.times, want.times) || len(l.days) != 0 || len(l.patterns) != 0 {
			t.Errorf("%s states enums %v, timestamps %v, days %v, patterns %v", path, l.enums, l.times, l.days, l.patterns)
		}
		params := map[string]map[string]any{}
		ps, _ := contract["paths"].(map[string]any)[path].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
		for _, p := range ps {
			m := p.(map[string]any)
			params[m["name"].(string)] = m["schema"].(map[string]any)
		}
		for f, values := range want.enums {
			named, _ := params[f]["enum"].([]any)
			if len(named) != len(values) {
				t.Errorf("%s: the contract names %v for %s", path, named, f)
			}
			for _, v := range named {
				if err := asked(path, f+"="+url.QueryEscape(v.(string))); err != nil {
					t.Errorf("%s?%s=%v is refused by STL: %v", path, f, v, err)
				}
			}
			for _, outside := range []string{"not_" + f, strings.ToUpper(values[0]), stlapi.StateExpired} {
				if err := asked(path, f+"="+url.QueryEscape(outside)); !refusedAt(err, "/"+f) {
					t.Errorf("%s?%s=%s is not refused at /%s: %v", path, f, outside, f, err)
				}
			}
		}
		for _, f := range want.times {
			if params[f]["format"] != "date-time" {
				t.Errorf("%s: the contract says %s is %v", path, f, params[f])
			}
			if err := asked(path, f+"=2026-12-01T00:00:00.000000Z"); err != nil {
				t.Errorf("%s?%s=<timestamp> is refused: %v", path, f, err)
			}
			if err := asked(path, f+"=2026-12-01"); !refusedAt(err, "/"+f) {
				t.Errorf("%s?%s=<day> is not refused: %v", path, f, err)
			}
		}
		for f, schema := range params {
			if _, ok := schema["enum"]; ok && want.enums[f] == nil && !slices.Contains(l.flags, f) {
				t.Errorf("%s: %s has an enum %v", path, f, schema["enum"])
			}
			if _, ok := schema["pattern"]; ok {
				t.Errorf("%s: %s has the pattern %v", path, f, schema["pattern"])
			}
			if format, ok := schema["format"]; ok && !slices.Contains(want.times, f) {
				t.Errorf("%s: %s has the format %v", path, f, format)
			}
		}
	}
	if flag := listRoutes[api+"/stl/customer_credits"].flags; !slices.Equal(flag, []string{"request_pending"}) {
		t.Errorf("the customer credit list's flags are %v", flag)
	}
}
