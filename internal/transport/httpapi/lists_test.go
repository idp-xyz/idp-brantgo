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
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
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
		cstSubstitutions:                     "sku_id=sku.1",
		trdAmendments:                        "quote_id=quote.1",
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

// listedSTL and listedCNX are STL and CNX as far as their list reads go: each records the query it was asked.
type listedSTL struct {
	STL
	asked []any
}

func (f *listedSTL) ListStatements(_ context.Context, q stlapi.StatementListQuery) (stlapi.StatementPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.StatementPage{}, nil
}

func (f *listedSTL) ListReceivables(_ context.Context, q stlapi.BalanceListQuery) (stlapi.ReceivablePage, error) {
	f.asked = append(f.asked, q)
	return stlapi.ReceivablePage{}, nil
}

func (f *listedSTL) ListPayables(_ context.Context, q stlapi.BalanceListQuery) (stlapi.PayablePage, error) {
	f.asked = append(f.asked, q)
	return stlapi.PayablePage{Payables: []stlapi.PayableSummary{{StatementID: "st.1", Kind: "payable", AmountMinor: "100", Currency: "CNY", MinorUnits: 2}},
		Next: "next.1"}, nil
}

func (f *listedSTL) ListFundRecords(_ context.Context, q stlapi.FundRecordListQuery) (stlapi.FundRecordPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.FundRecordPage{}, nil
}

func (f *listedSTL) ListCreditNotes(_ context.Context, q stlapi.CreditNoteListQuery) (stlapi.CreditNotePage, error) {
	f.asked = append(f.asked, q)
	return stlapi.CreditNotePage{}, nil
}

func (f *listedSTL) ListCharges(_ context.Context, q stlapi.ChargeListQuery) (stlapi.ChargePage, error) {
	f.asked = append(f.asked, q)
	return stlapi.ChargePage{}, nil
}

func (f *listedSTL) Openings(_ context.Context, q stlapi.OpeningListQuery) (stlapi.OpeningsView, error) {
	f.asked = append(f.asked, q)
	return stlapi.OpeningsView{}, nil
}

type listedCNX struct {
	CNX
	asked []any
}

func (f *listedCNX) ListDeclarations(_ context.Context, q cnxapi.DeclarationListQuery) (cnxapi.DeclarationPage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.DeclarationPage{}, nil
}

func (f *listedCNX) ListBundles(_ context.Context, q cnxapi.BundleListQuery) (cnxapi.BundlePage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.BundlePage{}, nil
}

func (f *listedCNX) ListCertificates(_ context.Context, q cnxapi.CertificateListQuery) (cnxapi.CertificatePage, error) {
	f.asked = append(f.asked, q)
	return cnxapi.CertificatePage{}, nil
}

// The list reads of the settlement and customs pages (owner 2026-12-15) are routed only when their context is
// composed, need a token, hand every filter of the query to the member of the context's query it names — with after
// and limit — and refuse a malformed query at the transport, before the context is asked: a parameter the route does
// not have (another list's filter included), a repeated or an empty one, and a limit outside 1 to 200. A page is
// written with its entries and next; a page without an entry is {"ok": true}.
func TestSettlementAndCustomsListRoutes(t *testing.T) {
	const api = "/api/brant/v1"
	routes := []struct {
		path, query, foreign string
		want                 any
	}{
		{api + "/stl/settlement_statements", "kind=sales&status=confirmed&counterparty_id=c.1&order_id=o.1&commitment_id=m.1&number=ARS-1&from=f&until=u&q=x",
			"due_from=f", stlapi.StatementListQuery{Kind: "sales", Status: "confirmed", CounterpartyID: "c.1", OrderID: "o.1", CommitmentID: "m.1",
				Number: "ARS-1", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/receivables", "status=confirmed&counterparty_id=c.1&order_id=o.1&number=ARS-1&currency=USD&open=true&due_from=f&due_until=u&q=x", "commitment_id=m.1",
			stlapi.BalanceListQuery{Status: "confirmed", Currency: "USD", Open: true, CounterpartyID: "c.1", OrderID: "o.1", Number: "ARS-1", DueFrom: "f",
				DueUntil: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/payables", "status=confirmed&counterparty_id=c.1&order_id=o.1&commitment_id=m.1&number=APS-1&currency=CNY&open=true&due_from=f&due_until=u&q=x", "open=yes",
			stlapi.BalanceListQuery{Status: "confirmed", Currency: "CNY", Open: true, CounterpartyID: "c.1", OrderID: "o.1", CommitmentID: "m.1",
				Number: "APS-1", DueFrom: "f", DueUntil: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/fund_records", "direction=in&kind=receipt&status=recorded&counterparty_id=c.1&currency=USD&number=RV-1&claim_id=cl.1&from=f&until=u&q=x", "open=true",
			stlapi.FundRecordListQuery{Direction: "in", Kind: "receipt", Status: "recorded", Currency: "USD", CounterpartyID: "c.1", Number: "RV-1", ClaimID: "cl.1", From: "f",
				Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/credit_notes", "kind=return&status=requested&statement_id=s.1&order_id=o.1&counterparty_id=c.1&number=CN-1&claim_id=cl.1&from=f&until=u&q=x",
			"direction=in", stlapi.CreditNoteListQuery{Kind: "return", Status: "requested", StatementID: "s.1", OrderID: "o.1", CounterpartyID: "c.1",
				Number: "CN-1", ClaimID: "cl.1", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/charges", "status=pending&source_kind=internal&source_party_id=p.1&order_id=o.1&cost_component=other&number=CHG-1&from=f&until=u&q=x",
			"counterparty_id=c.1", stlapi.ChargeListQuery{Status: "pending", SourceKind: "internal", SourcePartyID: "p.1", OrderID: "o.1",
				CostComponent: "other", Number: "CHG-1", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		// The opening items, a list since stl-read-followups (until then any other parameter was ignored).
		{api + "/stl/opening_balances", "cutoff_at=c", "kind=receivable", stlapi.OpeningListQuery{CutoffAt: "c", After: "a", Limit: 7}},
		// Bank statements and their lines (S8-03).
		{api + "/stl/bank_statements", "bank_account_id=b.1&state=open&gap=found&from=f&until=u&q=x", "statement_id=s.1", stlapi.BankStatementListQuery{
			BankAccountID: "b.1", State: "open", Gap: "found", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/stl/bank_statement_lines", "bank_account_id=b.1&statement_id=s.1&state=open&direction=in&from=f&until=u&q=x", "gap=found",
			stlapi.BankLineListQuery{BankAccountID: "b.1", StatementID: "s.1", State: "open", Direction: "in", From: "f", Until: "u", Search: "x", After: "a",
				Limit: 7}},
		{api + "/cnx/declaration_cases", "status=draft&shipment_id=s.1&export_lot_id=l.1&order_id=o.1&number=DEC-1&from=f&until=u&q=x", "kind=sales",
			cnxapi.DeclarationListQuery{Status: "draft", ShipmentID: "s.1", ExportLotID: "l.1", OrderID: "o.1", Number: "DEC-1", From: "f", Until: "u",
				Search: "x", After: "a", Limit: 7}},
		{api + "/cnx/document_bundles", "status=complete&export_lot_id=l.1&order_id=o.1&from=f&until=u&q=x", "shipment_id=s.1",
			cnxapi.BundleListQuery{Status: "complete", ExportLotID: "l.1", OrderID: "o.1", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}},
		{api + "/cnx/certificates", "kind=license_copy&market=DE&object_kind=shipment&object_id=s.1&number=N-1&q=x", "status=valid",
			cnxapi.CertificateListQuery{Kind: "license_copy", Market: "DE", ObjectKind: "shipment", ObjectID: "s.1", Number: "N-1", Search: "x",
				After: "a", Limit: 7}},
	}
	base := Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})}
	without, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		if a := call(t, without, "GET", r.path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
			t.Errorf("%s without its context composed: %d %v", r.path, a.status, a.body)
		}
	}
	stl, cnx := &listedSTL{}, &listedCNX{}
	base.STL, base.CNX = stl, cnx
	h, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		if a := call(t, h, "GET", r.path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", r.path, a.status, a.body)
		}
		for _, query := range []string{r.foreign, "owner=u1", "q=A&q=B", "q=", "after=a&after=b", "after=", "limit=0", "limit=201", "limit=x"} {
			if a := call(t, h, "GET", r.path+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", r.path, query, a.status, a.body)
			}
		}
	}
	if len(stl.asked)+len(cnx.asked) != 0 {
		t.Fatalf("a context was asked a malformed query: %v %v", stl.asked, cnx.asked)
	}
	for _, r := range routes {
		a := call(t, h, "GET", r.path+"?"+r.query+"&after=a&limit=7", "Bearer good", "")
		asked := append(append([]any{}, stl.asked...), cnx.asked...)
		if a.status != 200 || a.body["ok"] != true || len(asked) == 0 || !reflect.DeepEqual(asked[len(asked)-1], r.want) {
			t.Errorf("%s?%s: %d %v; the context was asked %+v, want %+v", r.path, r.query, a.status, a.body, asked, r.want)
		}
		if r.path == api+"/stl/payables" {
			list, _ := a.body["payables"].([]any)
			if len(list) != 1 || a.body["next"] != "next.1" || list[0].(map[string]any)["amount_minor"] != "100" {
				t.Errorf("a page of payables is written %v", a.body)
			}
		} else if len(a.body) != 1 {
			t.Errorf("%s: a page without an entry is written %v", r.path, a.body)
		}
		stl.asked, cnx.asked = nil, nil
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
		purDrafts:       {"number=PO-1", "draft_id=d.1"},
		purCommitments:  {"commitment_id=c.1", "pending=true"},
		purDeliveries:   {"draft_id=d.1", "pending=yes", "pending=false"},
		qltInspections:  {"inspection_id=i.1", "nonconforming=1"},
		qltReleases:     {"number=QC-1", "nonconforming=true", "from=2026-01-01T00:00:00Z"},
		qltSubjects:     {"status=confirmed", "subject_id=c.1", "q=x"},
		fulShipments:    {"supplier_id=s.1", "subject_id=c.1"},
		fulDocumentSets: {"route=stock", "document_kind=packing_list"},
		purChanges:      {"draft_id=d.1", "q=x", "from=2026-01-01T00:00:00Z"},
		purDispositions: {"supplier_id=s.1", "number=PO-1"},
		fulReleases:     {"number=SH-1", "payment_blocked=yes", "payment_blocked=false"},

		fulConsolidations: {"number=SH-1", "review_open=yes", "review_open=false", "from=2026-01-01T00:00:00Z"},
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

// validated is a list query of a context: its closed contract.
type validated interface{ Validate() error }

// The closed filters of the lists of settlement and customs carry their values in the contract, and their periods the
// form they take (stl-read-followups): each value the document names is one the context's query accepts when the
// transport hands it on, a value it does not name is refused at its member, a period of timestamps takes a UTC
// timestamp and refuses a day, a period of days (charges) the reverse, and a market and a currency take their pattern's
// form and refuse others. Every enum, pattern, timestamp and day of every list route names a filter of the route.
func TestSettlementAndCustomsListsStateTheirClosedFilters(t *testing.T) {
	for path, l := range listRoutes {
		for f, values := range l.enums {
			if !slices.Contains(l.filters, f) || len(values) == 0 || len(slices.Compact(slices.Sorted(slices.Values(values)))) != len(values) {
				t.Errorf("%s: the enum of %s is %v", path, f, values)
			}
		}
		for f := range l.patterns {
			if !slices.Contains(l.filters, f) || l.enums[f] != nil {
				t.Errorf("%s: %s has a pattern it does not take", path, f)
			}
		}
		for _, f := range slices.Concat(l.times, l.days) {
			if !slices.Contains(l.filters, f) || slices.Contains(l.times, f) && slices.Contains(l.days, f) {
				t.Errorf("%s: %s is a period's bound it does not take", path, f)
			}
		}
	}
	const api = "/api/brant/v1"
	// The values are the contexts' own sets, the ones their queries' Validate accepts.
	routes := map[string]struct {
		enums       map[string][]string
		times, days []string
	}{
		api + "/stl/settlement_statements": {map[string][]string{"kind": stlapi.StatementKinds, "status": stlapi.StatementStatuses}, period, nil},
		api + "/stl/receivables":           {map[string][]string{"status": stlapi.StatementStatuses}, duePeriod, nil},
		api + "/stl/payables":              {map[string][]string{"status": stlapi.StatementStatuses}, duePeriod, nil},
		api + "/stl/fund_records": {map[string][]string{"direction": stlapi.FundDirections, "kind": stlapi.FundKinds, "status": stlapi.FundStatuses},
			period, nil},
		api + "/stl/credit_notes": {map[string][]string{"kind": stlapi.CreditNoteKinds, "status": stlapi.CreditNoteStatuses}, period, nil},
		api + "/stl/charges": {map[string][]string{"status": stlapi.ChargeStatuses, "source_kind": stlapi.ChargeSourceKinds,
			"cost_component": stlapi.CostComponents}, nil, period},
		api + "/stl/bank_statements": {map[string][]string{"state": stlapi.BankStatementStates, "gap": {stlapi.BankGapFound}}, nil, period},
		api + "/stl/bank_statement_lines": {map[string][]string{"state": stlapi.BankLineStates, "direction": stlapi.FundDirections}, nil,
			period},
		api + "/cnx/declaration_cases": {map[string][]string{"status": cnxapi.DeclarationStatuses}, period, nil},
		api + "/cnx/document_bundles":  {map[string][]string{"status": cnxapi.BundleStatuses}, period, nil},
		api + "/cnx/certificates":      {map[string][]string{"kind": cnxapi.CertificateKinds, "object_kind": cnxapi.CertificateObjectKinds}, nil, nil},
	}
	stl, cnx := &listedSTL{}, &listedCNX{}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, STL: stl, CNX: cnx, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	// asked hands the query to the route and returns the context's judgement of the query it was asked.
	asked := func(path, query string) error {
		t.Helper()
		stl.asked, cnx.asked = nil, nil
		if a := call(t, h, "GET", path+"?"+query, "Bearer good", ""); a.status != 200 {
			t.Fatalf("%s?%s: %d %v", path, query, a.status, a.body)
		}
		all := append(append([]any{}, stl.asked...), cnx.asked...)
		if len(all) != 1 {
			t.Fatalf("%s?%s asked %v", path, query, all)
		}
		return all[0].(validated).Validate()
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
	// The filters of a form: the pattern the contract states, a value of the form and values outside it.
	patterns := map[string]struct {
		pattern, value string
		outside        []string
	}{
		"market":   {cnxapi.MarketPattern, "DE", []string{"de", "DEU", "D1"}},
		"currency": {"^[A-Z]{3}$", "EUR", []string{"eur", "EU", "EURO", "E1R"}},
	}
	for path, want := range routes {
		l := listRoutes[path]
		if !maps.EqualFunc(l.enums, want.enums, slices.Equal) || !slices.Equal(l.times, want.times) || !slices.Equal(l.days, want.days) {
			t.Errorf("%s states enums %v, timestamps %v, days %v", path, l.enums, l.times, l.days)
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
					t.Errorf("%s?%s=%v is refused by the context: %v", path, f, v, err)
				}
			}
			// Values outside the set: another word, and a value of the set in another case.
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
		for f, schema := range params {
			if p := patterns[f]; schema["pattern"] != nil || p.pattern != "" {
				if schema["pattern"] != p.pattern {
					t.Errorf("%s: %s has the pattern %v, want %q", path, f, schema["pattern"], p.pattern)
				}
				if err := asked(path, f+"="+p.value); err != nil {
					t.Errorf("%s?%s=%s is refused: %v", path, f, p.value, err)
				}
				for _, outside := range p.outside {
					if err := asked(path, f+"="+outside); !refusedAt(err, "/"+f) {
						t.Errorf("%s?%s=%s is not refused at /%s: %v", path, f, outside, f, err)
					}
				}
			}
			if _, ok := schema["enum"]; ok && want.enums[f] == nil && !slices.Contains(l.flags, f) {
				t.Errorf("%s: %s has an enum %v", path, f, schema["enum"])
			}
			if format, ok := schema["format"]; ok && !slices.Contains(slices.Concat(want.times, want.days), f) {
				t.Errorf("%s: %s has the format %v", path, f, format)
			}
		}
	}
}
