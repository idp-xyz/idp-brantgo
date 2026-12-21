package httpapi

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// listedCompliance records the queries of the lists of the pages 贸易合规, 出口许可 and 退税与进项发票 it is asked; a
// licence list answers one entry and a next, the others an empty page.
type listedCompliance struct {
	CNX
	asked []any
}

func (f *listedCompliance) ListChecks(_ context.Context, q cnxapi.CheckListQuery) (cnxapi.CheckPage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.CheckPage{}, nil
}

func (f *listedCompliance) ListLicenses(_ context.Context, q cnxapi.LicenseListQuery) (cnxapi.LicensePage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.LicensePage{Licenses: []cnxapi.LicenseEntry{{LicenseID: "elc-1", Usage: cnxapi.Usage{AvailableValueMinor: "100"}}},
		Next: "next.1"}, nil
}

func (f *listedCompliance) ListInvoices(_ context.Context, q cnxapi.InvoiceListQuery) (cnxapi.InvoicePage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.InvoicePage{}, nil
}

func (f *listedCompliance) ListTaxCases(_ context.Context, q cnxapi.TaxCaseListQuery) (cnxapi.TaxCasePage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.TaxCasePage{}, nil
}

func (f *listedCompliance) ListTaxOpenings(_ context.Context, q cnxapi.TaxOpeningListQuery) (cnxapi.TaxOpeningPage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.TaxOpeningPage{TaxOpenings: []cnxapi.TaxOpeningView{}}, nil
}

func complianceServer(t *testing.T, cnx CNX) http.Handler {
	t.Helper()
	cfg := Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})}
	if cnx != nil {
		cfg.CNX = cnx
	}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// The list reads of the pages 贸易合规, 出口许可 and 退税与进项发票 (owner 2026-12-21) are routed only when CNX is
// composed, need a token, hand every filter of the query to the member of the context's query it names — with after
// and limit — and refuse a malformed query at the transport, before the context is asked: a parameter the route does
// not have (another of the five lists' filter included), a repeated or an empty one, and a limit outside 1 to 200. A
// page is written with its entries and next; a page without an entry is {"ok": true}.
func TestComplianceAndTaxListRoutes(t *testing.T) {
	routes := []struct {
		path, query, foreign string
		want                 any
	}{
		{cnxChecks, "status=clear&outcome=no_match&order_id=o.1&regulation_id=r.1&list_code=l.1&from=f&until=u&q=x", "state=valid",
			cnxapi.CheckListQuery{Status: "clear", Outcome: "no_match", OrderID: "o.1", RegulationID: "r.1", ListCode: "l.1", From: "f", Until: "u",
				Search: "x", After: "a", Limit: 7}},
		{cnxLicenses, "state=valid&number=N-1&destination=DE&shipment_id=s.1&from=f&until=u&q=x", "status=registered",
			cnxapi.LicenseListQuery{State: "valid", Number: "N-1", Destination: "DE", ShipmentID: "s.1", From: "f", Until: "u", Search: "x",
				After: "a", Limit: 7}},
		{cnxInvoices, "status=verified&kind=special_vat&colour=blue&supplier_id=p.1&number=N-1&commitment_id=c.1&from=f&until=u&q=x", "order_id=o.1",
			cnxapi.InvoiceListQuery{Status: "verified", Kind: "special_vat", Colour: "blue", SupplierID: "p.1", Number: "N-1", CommitmentID: "c.1",
				From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{cnxTaxCases, "status=planned&export_lot_id=l.1&order_id=o.1&tax_period=2026-12&from=f&until=u&q=x", "number=N-1",
			cnxapi.TaxCaseListQuery{Status: "planned", ExportLotID: "l.1", OrderID: "o.1", TaxPeriod: "2026-12", From: "f", Until: "u", Search: "x",
				After: "a", Limit: 7}},
		{cnxTaxOpenings, "kind=refund_case&cutoff_at=c&purchase_invoice_id=p.1&case_id=t.1&source_document=D-1&q=x", "from=f",
			cnxapi.TaxOpeningListQuery{Kind: "refund_case", CutoffAt: "c", PurchaseInvoiceID: "p.1", CaseID: "t.1", SourceDocument: "D-1", Search: "x",
				After: "a", Limit: 7}},
	}
	without := complianceServer(t, nil)
	for _, r := range routes {
		if a := call(t, without, "GET", r.path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
			t.Errorf("%s without CNX composed: %d %v", r.path, a.status, a.body)
		}
	}
	cnx := &listedCompliance{}
	h := complianceServer(t, cnx)
	for _, r := range routes {
		if a := call(t, h, "GET", r.path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", r.path, a.status, a.body)
		}
		for _, query := range []string{r.foreign, "owner=u1", "q=A&q=B", "q=", "after=a&after=b", "after=", "limit=0", "limit=201", "limit=x",
			"q=%zz"} {
			if a := call(t, h, "GET", r.path+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", r.path, query, a.status, a.body)
			}
		}
	}
	if len(cnx.asked) != 0 {
		t.Fatalf("CNX was asked a malformed query: %v", cnx.asked)
	}
	for _, r := range routes {
		a := call(t, h, "GET", r.path+"?"+r.query+"&after=a&limit=7", "Bearer good", "")
		if a.status != 200 || a.body["ok"] != true || len(cnx.asked) != 1 || !reflect.DeepEqual(cnx.asked[0], r.want) {
			t.Errorf("%s?%s: %d %v; CNX was asked %+v, want %+v", r.path, r.query, a.status, a.body, cnx.asked, r.want)
		}
		if r.path == cnxLicenses {
			list, _ := a.body["licenses"].([]any)
			if len(list) != 1 || a.body["next"] != "next.1" || list[0].(map[string]any)["usage"].(map[string]any)["available_value_minor"] != "100" {
				t.Errorf("a page of licences is written %v", a.body)
			}
		} else if len(a.body) != 1 {
			t.Errorf("%s: a page without an entry is written %v", r.path, a.body)
		}
		cnx.asked = nil
	}
	// The reads by ID of a check across orders keep their route beside the list's.
	if a := call(t, h, "GET", cnxChecks+"/", "Bearer good", ""); a.status != 404 {
		t.Errorf("%s/: %d %v", cnxChecks, a.status, a.body)
	}
}

// The closed filters of the five lists carry their values in the contract, the periods the form they take and the
// tax period and the destination their patterns: each value the document names is one CNX's query accepts when the
// route hands it on, a value outside is refused at its member, and no other parameter states a set, a pattern or a
// format.
func TestComplianceAndTaxListsStateTheirClosedFilters(t *testing.T) {
	routes := map[string]struct {
		enums       map[string][]string
		times, days []string
		patterns    map[string]string
	}{
		cnxChecks:      {map[string][]string{"status": cnxapi.CheckStatuses, "outcome": cnxapi.CheckOutcomes}, period, nil, nil},
		cnxLicenses:    {map[string][]string{"state": cnxapi.LicenseStates}, period, nil, map[string]string{"destination": cnxapi.CountryPattern}},
		cnxInvoices:    {map[string][]string{"status": cnxapi.InvoiceStatuses, "kind": cnxapi.InvoiceKinds, "colour": cnxapi.InvoiceColours}, nil, period, nil},
		cnxTaxCases:    {map[string][]string{"status": cnxapi.TaxCaseStatuses}, period, nil, map[string]string{"tax_period": cnxapi.TaxPeriodPattern}},
		cnxTaxOpenings: {map[string][]string{"kind": cnxapi.OpeningKinds}, []string{"cutoff_at"}, nil, nil},
	}
	cnx := &listedCompliance{}
	h := complianceServer(t, cnx)
	asked := func(path, query string) error {
		t.Helper()
		cnx.asked = nil
		if a := call(t, h, "GET", path+"?"+query, "Bearer good", ""); a.status != 200 {
			t.Fatalf("%s?%s: %d %v", path, query, a.status, a.body)
		}
		if len(cnx.asked) != 1 {
			t.Fatalf("%s?%s asked %v", path, query, cnx.asked)
		}
		return cnx.asked[0].(validated).Validate()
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
		if !maps.EqualFunc(l.enums, want.enums, slices.Equal) || !slices.Equal(l.times, want.times) || !slices.Equal(l.days, want.days) ||
			!maps.Equal(l.patterns, want.patterns) {
			t.Errorf("%s states enums %v, timestamps %v, days %v, patterns %v", path, l.enums, l.times, l.days, l.patterns)
		}
		params := map[string]map[string]any{}
		ps, _ := contract["paths"].(map[string]any)[path].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
		for _, p := range ps {
			m := p.(map[string]any)
			params[m["name"].(string)] = m["schema"].(map[string]any)
		}
		for _, f := range slices.Sorted(maps.Keys(want.enums)) {
			named, _ := params[f]["enum"].([]any)
			if len(named) != len(want.enums[f]) {
				t.Errorf("%s: the contract names %v for %s", path, named, f)
			}
			for _, v := range named {
				if err := asked(path, f+"="+url.QueryEscape(v.(string))); err != nil {
					t.Errorf("%s?%s=%v is refused by CNX: %v", path, f, v, err)
				}
			}
			for _, outside := range []string{"not_" + f, strings.ToUpper(want.enums[f][0])} {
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
		for _, f := range want.days {
			if params[f]["format"] != "date" {
				t.Errorf("%s: the contract says %s is %v", path, f, params[f])
			}
			if err := asked(path, f+"=2026-12-01"); err != nil {
				t.Errorf("%s?%s=<day> is refused: %v", path, f, err)
			}
			if err := asked(path, f+"=2026-12-01T00:00:00.000000Z"); !refusedAt(err, "/"+f) {
				t.Errorf("%s?%s=<timestamp> is not refused: %v", path, f, err)
			}
		}
		for f, pattern := range want.patterns {
			if params[f]["pattern"] != pattern {
				t.Errorf("%s: the contract says %s is %v", path, f, params[f])
			}
		}
		if path == cnxTaxCases {
			if err := asked(path, "tax_period=2026-12"); err != nil {
				t.Errorf("tax_period=2026-12 is refused: %v", err)
			}
			for _, outside := range []string{"2026-13", "2026-1", "202612"} {
				if err := asked(path, "tax_period="+outside); !refusedAt(err, "/tax_period") {
					t.Errorf("tax_period=%s is not refused: %v", outside, err)
				}
			}
		}
		if path == cnxLicenses {
			if err := asked(path, "destination=DE"); err != nil {
				t.Errorf("destination=DE is refused: %v", err)
			}
			for _, outside := range []string{"de", "DEU", "D1"} {
				if err := asked(path, "destination="+outside); !refusedAt(err, "/destination") {
					t.Errorf("destination=%s is not refused: %v", outside, err)
				}
			}
		}
		for f, schema := range params {
			if _, ok := schema["pattern"]; ok && want.patterns[f] == "" {
				t.Errorf("%s: %s has the pattern %v", path, f, schema["pattern"])
			}
			if _, ok := schema["enum"]; ok && want.enums[f] == nil {
				t.Errorf("%s: %s has an enum %v", path, f, schema["enum"])
			}
			if format, ok := schema["format"]; ok && !slices.Contains(slices.Concat(want.times, want.days), f) {
				t.Errorf("%s: %s has the format %v", path, f, format)
			}
		}
	}
}

// The reads by ID and the per-object lists the three pages open have a 200 schema: the reads of an api structure
// describe its tagged form, the lists of a regulation's and a programme list's clear conclusions and of the parties
// whose screening is due describe their owner member and their elements; the instant of the due screenings is a
// timestamp, and the three reads declare the query parameters their handlers take.
func TestComplianceAndTaxReadsHaveTheirSchemas(t *testing.T) {
	doc, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(doc, &contract); err != nil {
		t.Fatal(err)
	}
	schema := func(path string) map[string]any {
		r, _ := contract.Paths[path]["get"]["responses"].(map[string]any)
		s, _ := r["200"].(map[string]any)["content"].(map[string]any)
		if s == nil {
			t.Fatalf("GET %s has no 200 content", path)
		}
		return s["application/json"].(map[string]any)["schema"].(map[string]any)
	}
	for path, member := range map[string]string{cnxLicenses + "/{id}": "usage", "/api/brant/v1/cnx/shipments/{id}/export_license": "covered",
		cnxInvoices + "/{id}": "balances", cnxTaxCases + "/{id}": "amounts", cnxTaxOpenings + "/{id}": "lines",
		"/api/brant/v1/pty/parties/{id}/screening": "screenings"} {
		if _, ok := schema(path)["properties"].(map[string]any)[member]; !ok {
			t.Errorf("GET %s: the schema names no %s", path, member)
		}
	}
	for path, members := range map[string][2]string{
		"/api/brant/v1/cnx/regulations/{id}/trade_compliance":     {"regulation_id", "checks"},
		"/api/brant/v1/cnx/programme_lists/{id}/trade_compliance": {"list_code", "checks"},
		"/api/brant/v1/pty/screenings/due":                        {"at", "due"},
	} {
		s := schema(path)
		props := s["properties"].(map[string]any)
		items, _ := props[members[1]].(map[string]any)["items"].(map[string]any)
		if !slices.Equal(anyStrings(s["required"]), []string{"ok", members[0], members[1]}) || items["type"] != "object" {
			t.Errorf("GET %s: %v", path, s)
		}
	}
	if at := schema("/api/brant/v1/pty/screenings/due")["properties"].(map[string]any)["at"].(map[string]any); at["format"] != "date-time" {
		t.Errorf("the instant of the due screenings is %v", at)
	}
	for path, want := range map[string]string{"/api/brant/v1/cnx/regulations/{id}/trade_compliance": "revision:integer",
		"/api/brant/v1/cnx/programme_lists/{id}/trade_compliance": "version:string", "/api/brant/v1/pty/screenings/due": "at:string"} {
		var got []string
		ps, _ := contract.Paths[path]["get"]["parameters"].([]any)
		for _, p := range ps {
			if m := p.(map[string]any); m["in"] == "query" {
				got = append(got, m["name"].(string)+":"+m["schema"].(map[string]any)["type"].(string))
			}
		}
		if !slices.Equal(got, []string{want}) {
			t.Errorf("GET %s declares the query parameters %v, want %s", path, got, want)
		}
	}
}

func anyStrings(v any) []string {
	var out []string
	switch l := v.(type) {
	case []any:
		for _, x := range l {
			out = append(out, x.(string))
		}
	case []string:
		out = l
	}
	return out
}
