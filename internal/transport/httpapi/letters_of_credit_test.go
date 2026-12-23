package httpapi

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of letters of credit and presentations of listedSTL record what they are asked (S8-01).

func (f *listedSTL) ListLettersOfCredit(_ context.Context, q stlapi.LetterListQuery) (stlapi.LetterPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.LetterPage{}, nil
}

func (f *listedSTL) GetLetterOfCredit(_ context.Context, id string) (stlapi.LetterView, error) {
	f.asked = append(f.asked, id)
	if id != "lc.1" {
		return stlapi.LetterView{}, kernel.Reject(kernel.CodeNotFound, "/id", "")
	}
	return stlapi.LetterView{LetterSummary: stlapi.LetterSummary{LetterOfCreditID: id, Status: stlapi.LetterAccepted}}, nil
}

func (f *listedSTL) ListPresentations(_ context.Context, q stlapi.PresentationListQuery) (stlapi.PresentationPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.PresentationPage{}, nil
}

func (f *listedSTL) GetPresentation(_ context.Context, id string) (stlapi.PresentationView, error) {
	f.asked = append(f.asked, id)
	if id != "pres.1" {
		return stlapi.PresentationView{}, kernel.Reject(kernel.CodeNotFound, "/id", "")
	}
	return stlapi.PresentationView{PresentationSummary: stlapi.PresentationSummary{PresentationRef: stlapi.PresentationRef{PresentationID: id,
		Status: stlapi.PresentationPresented}}}, nil
}

// The routes of letters of credit and presentations need a token and STL; each list hands every filter to the member it names and
// refuses a parameter it does not have, the read by ID hands on its ID.
func TestLetterOfCreditRoutes(t *testing.T) {
	const letters, presentations = "/api/brant/v1/stl/letters_of_credit", "/api/brant/v1/stl/presentations"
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
	for _, path := range []string{letters, letters + "/lc.1", presentations, presentations + "/pres.1"} {
		if a := call(t, without, "GET", path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
			t.Errorf("%s without STL composed: %d %v", path, a.status, a.body)
		}
		if a := call(t, h, "GET", path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", path, a.status, a.body)
		}
	}
	for _, path := range []string{letters + "?party_id=c.1", letters + "?q=", letters + "?status=accepted&status=closed", letters + "?limit=201",
		presentations + "?customer_id=c.1", presentations + "?limit=x"} {
		if a := call(t, h, "GET", path, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
			t.Errorf("%s: %d %v", path, a.status, a.body)
		}
	}
	if len(stl.asked) != 0 {
		t.Fatalf("STL was asked a malformed query: %v", stl.asked)
	}
	for _, c := range []struct {
		path string
		want any
	}{
		{letters + "?status=accepted&customer_id=c.1&order_id=o.1&expires_before=e&latest_shipment_before=l&amendment=received&waiting=true&q=x&after=a&limit=7",
			stlapi.LetterListQuery{Status: "accepted", CustomerID: "c.1", OrderID: "o.1", ExpiresBefore: "e", LatestShipmentBefore: "l", Amendment: "received",
				Waiting: true, Search: "x", After: "a", Limit: 7}},
		{presentations + "?status=presented&order_id=o.1&shipment_id=s.1&letter_of_credit_id=lc.1&last_day_before=d&discrepancy=open&q=x&after=a&limit=7",
			stlapi.PresentationListQuery{Status: "presented", OrderID: "o.1", ShipmentID: "s.1", LetterOfCreditID: "lc.1", LastDayBefore: "d", Discrepancy: "open",
				Search: "x", After: "a", Limit: 7}},
		{letters + "/lc.1", "lc.1"},
		{presentations + "/pres.1", "pres.1"},
	} {
		stl.asked = nil
		if a := call(t, h, "GET", c.path, "Bearer good", ""); a.status != 200 || a.body["ok"] != true || !reflect.DeepEqual(stl.asked, []any{c.want}) {
			t.Errorf("%s: %d %v; STL was asked %+v", c.path, a.status, a.body, stl.asked)
		}
	}
	for _, path := range []string{letters + "/lc.2", presentations + "/pres.2"} {
		if a := call(t, h, "GET", path, "Bearer good", ""); a.status != 404 {
			t.Errorf("%s, which STL does not show: %d %v", path, a.status, a.body)
		}
	}
}

// The contract states the closed filters and the calendar dates of both lists.
func TestLetterOfCreditListContract(t *testing.T) {
	doc, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Parameters  []struct {
				Name   string
				Schema struct {
					Enum   []string
					Format string
				}
			}
		}
	}
	if err = json.Unmarshal(doc, &contract); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]struct {
		operation string
		closed    map[string][]string
		dates     []string
		count     int
	}{
		"/api/brant/v1/stl/letters_of_credit": {"stl.letter_of_credit.list", map[string][]string{"status": stlapi.LetterStatuses,
			"amendment": stlapi.LetterAmendments, "waiting": {"true"}}, []string{"expires_before", "latest_shipment_before"}, 10},
		"/api/brant/v1/stl/presentations": {"stl.presentation.list", map[string][]string{"status": stlapi.PresentationStatuses,
			"discrepancy": {stlapi.DiscrepancyFilterOpen}}, []string{"last_day_before"}, 9},
	} {
		list := contract.Paths[path]["get"]
		for _, p := range list.Parameters {
			if !slices.Equal(p.Schema.Enum, want.closed[p.Name]) {
				t.Errorf("%s: %s is one of %v", path, p.Name, p.Schema.Enum)
			}
			if slices.Contains(want.dates, p.Name) != (p.Schema.Format == "date") {
				t.Errorf("%s: %s has the format %q", path, p.Name, p.Schema.Format)
			}
		}
		if len(list.Parameters) != want.count || list.OperationID != want.operation {
			t.Errorf("%s: the list %s takes %d parameters", path, list.OperationID, len(list.Parameters))
		}
	}
}

// Whoever is told why a payment condition blocks is told one of STL's reasons: where STL shows an order's conditions, and where
// FUL shows what a release saw and what the last evaluation missed.
func TestThePaymentReasonsAreStatedInTheContract(t *testing.T) {
	want := strings.Join(stlapi.PaymentReasons, ",")
	for _, v := range []any{stlapi.ConditionView{}, fulapi.PaymentBinding{}, fulapi.ReleaseShortfall{}} {
		f, _ := reflect.TypeOf(v).FieldByName("Reason")
		if got := f.Tag.Get("enum"); got != want {
			t.Errorf("%T states the reasons %q, STL has %q", v, got, want)
		}
	}
}
