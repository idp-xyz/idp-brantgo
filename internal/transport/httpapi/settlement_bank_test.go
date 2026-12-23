package httpapi

import (
	"context"
	"reflect"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of bank statements of listedSTL record what they are asked (S8-03).

func (f *listedSTL) ListBankStatements(_ context.Context, q stlapi.BankStatementListQuery) (stlapi.BankStatementPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.BankStatementPage{}, nil
}

func (f *listedSTL) ListBankLines(_ context.Context, q stlapi.BankLineListQuery) (stlapi.BankLinePage, error) {
	f.asked = append(f.asked, q)
	return stlapi.BankLinePage{}, nil
}

func (f *listedSTL) GetBankStatement(_ context.Context, id string) (stlapi.BankStatementView, error) {
	f.asked = append(f.asked, id)
	if id != "s.1" {
		return stlapi.BankStatementView{}, kernel.Reject(kernel.CodeNotFound, "/id", "")
	}
	return stlapi.BankStatementView{BankStatementSummary: stlapi.BankStatementSummary{StatementID: id}, Lines: []stlapi.BankLineView{}}, nil
}

func (f *listedSTL) GetBankReconciliation(_ context.Context, q stlapi.BankReconciliationQuery) (stlapi.BankReconciliationView, error) {
	f.asked = append(f.asked, q)
	return stlapi.BankReconciliationView{BankAccountID: q.BankAccountID}, nil
}

// A bank statement and the reconciliation of an account need a token and STL. The reconciliation is one answer, not a page:
// it takes its three parameters and no other.
func TestBankStatementRoutes(t *testing.T) {
	base := Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})}
	without, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	stl := &listedSTL{}
	base.STL = stl
	h, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{stlBankStatements + "/s.1", stlBankReconciliation} {
		if a := call(t, without, "GET", path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
			t.Errorf("%s without STL composed: %d %v", path, a.status, a.body)
		}
		if a := call(t, h, "GET", path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", path, a.status, a.body)
		}
	}
	for _, query := range []string{"after=a", "limit=5", "state=open", "from=", "from=a&from=b", "from=%zz"} {
		if a := call(t, h, "GET", stlBankReconciliation+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
			t.Errorf("reconciliation?%s: %d %v", query, a.status, a.body)
		}
	}
	if len(stl.asked) != 0 {
		t.Fatalf("STL was asked a malformed query: %v", stl.asked)
	}
	for path, want := range map[string]any{
		stlBankStatements + "/s.1": "s.1",
		stlBankReconciliation + "?bank_account_id=b.1&from=2026-11-01&until=2026-11-30": stlapi.BankReconciliationQuery{BankAccountID: "b.1",
			From: "2026-11-01", Until: "2026-11-30"},
	} {
		stl.asked = nil
		if a := call(t, h, "GET", path, "Bearer good", ""); a.status != 200 || a.body["ok"] != true || !reflect.DeepEqual(stl.asked, []any{want}) {
			t.Errorf("%s: %d %v; STL was asked %+v", path, a.status, a.body, stl.asked)
		}
	}
	if a := call(t, h, "GET", stlBankStatements+"/s.2", "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
		t.Errorf("a statement STL does not show: %d %v", a.status, a.body)
	}
}
