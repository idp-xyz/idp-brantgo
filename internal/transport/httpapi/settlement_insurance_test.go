package httpapi

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of export credit insurance and forwards of listedSTL record what they are asked (S8-01).

func (f *listedSTL) ListInsurancePolicies(_ context.Context, q stlapi.InsurancePolicyListQuery) (stlapi.InsurancePolicyPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.InsurancePolicyPage{}, nil
}

func (f *listedSTL) ListBuyerLimits(_ context.Context, q stlapi.BuyerLimitListQuery) (stlapi.BuyerLimitPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.BuyerLimitPage{}, nil
}

func (f *listedSTL) ListDeclarations(_ context.Context, q stlapi.DeclarationListQuery) (stlapi.DeclarationPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.DeclarationPage{}, nil
}

func (f *listedSTL) ListFXForwards(_ context.Context, q stlapi.FXForwardListQuery) (stlapi.FXForwardPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.FXForwardPage{}, nil
}

func (f *listedSTL) GetInsurancePolicy(_ context.Context, id string) (stlapi.InsurancePolicyView, error) {
	f.asked = append(f.asked, id)
	return stlapi.InsurancePolicyView{InsurancePolicySummary: stlapi.InsurancePolicySummary{PolicyID: id}}, nil
}

func (f *listedSTL) GetBuyerLimit(_ context.Context, id string) (stlapi.BuyerLimitView, error) {
	f.asked = append(f.asked, id)
	return stlapi.BuyerLimitView{BuyerLimitStandingView: stlapi.BuyerLimitStandingView{OpenMinor: "100"}}, nil
}

func (f *listedSTL) GetDeclaration(_ context.Context, id string) (stlapi.DeclarationView, error) {
	f.asked = append(f.asked, id)
	return stlapi.DeclarationView{}, kernel.Reject(kernel.CodeNotFound, "/id", "")
}

func (f *listedSTL) GetFXForward(_ context.Context, id string, reference *stlapi.ConfigRef) (stlapi.FXForwardView, error) {
	f.asked = append(f.asked, id)
	if reference != nil {
		f.asked = append(f.asked, *reference)
	}
	return stlapi.FXForwardView{FXForwardSummary: stlapi.FXForwardSummary{ForwardID: id}}, nil
}

// The reads of policies, buyer limits, declarations and forwards need a token and STL; each list hands every filter to
// the member it names and refuses a malformed query before STL is asked; the filters with a closed set, a day, a timestamp
// or a form are stated so in the contract, and STL's own check of its queries takes and refuses the same.
func TestInsuranceAndForwardRoutes(t *testing.T) {
	routes := []struct {
		path, query, foreign string
		want                 validated
		enum                 []string // the values the contract states for state
		format               string   // of the filter named bound
		bound                string
	}{
		{stlPolicies, "state=ended&ending_before=2027-01-01T00:00:00.000000Z&q=x", "party_id=c.1", stlapi.InsurancePolicyListQuery{State: "ended",
			EndingBefore: "2027-01-01T00:00:00.000000Z", Search: "x", After: "a", Limit: 7}, stlapi.InsuranceStates, "date-time", "ending_before"},
		{stlBuyerLimits, "policy_id=p.1&party_id=c.1&state=in_force&ending_before=2027-01-01T00:00:00.000000Z&q=x", "order_id=o.1",
			stlapi.BuyerLimitListQuery{PolicyID: "p.1", PartyID: "c.1", State: "in_force", EndingBefore: "2027-01-01T00:00:00.000000Z", Search: "x",
				After: "a", Limit: 7}, stlapi.InsuranceStates, "date-time", "ending_before"},
		{stlDeclarations, "state=overdue&party_id=c.1&order_id=o.1&due_before=2027-01-01&q=x", "policy_id=p.1", stlapi.DeclarationListQuery{
			State: "overdue", PartyID: "c.1", OrderID: "o.1", DueBefore: "2027-01-01", Search: "x", After: "a", Limit: 7}, stlapi.DeclarationStates, "date",
			"due_before"},
		{stlForwards, "state=lapsed&bank_account_id=b.1&sold_currency=USD&deliver_before=2027-01-01&q=x", "bought_currency=CNY",
			stlapi.FXForwardListQuery{State: "lapsed", BankAccountID: "b.1", SoldCurrency: "USD", DeliverBefore: "2027-01-01", Search: "x", After: "a",
				Limit: 7}, stlapi.ForwardStates, "date", "deliver_before"},
	}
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
	doc, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name     string
				Required bool
				Schema   map[string]any
			}
		}
	}
	if err = json.Unmarshal(doc, &contract); err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		for _, path := range []string{r.path, r.path + "/x.1"} {
			if a := call(t, without, "GET", path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
				t.Errorf("%s without STL composed: %d %v", path, a.status, a.body)
			}
			if a := call(t, h, "GET", path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
				t.Errorf("%s without a token: %d %v", path, a.status, a.body)
			}
		}
		for _, query := range []string{r.foreign, "state=", "state=a&state=b", "limit=201", "q=%zz"} {
			if a := call(t, h, "GET", r.path+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", r.path, query, a.status, a.body)
			}
		}
		if len(stl.asked) != 0 {
			t.Fatalf("STL was asked a malformed query: %v", stl.asked)
		}
		a := call(t, h, "GET", r.path+"?"+r.query+"&after=a&limit=7", "Bearer good", "")
		if a.status != 200 || !reflect.DeepEqual(stl.asked, []any{r.want}) {
			t.Errorf("%s?%s: %d %v; STL was asked %+v", r.path, r.query, a.status, a.body, stl.asked)
		}
		stl.asked = nil
		for _, p := range contract.Paths[r.path]["get"].Parameters {
			if p.Required {
				t.Errorf("%s: %s is required", r.path, p.Name)
			}
			switch p.Name {
			case "state":
				var named []string
				for _, v := range p.Schema["enum"].([]any) {
					named = append(named, v.(string))
				}
				if !slices.Equal(named, r.enum) {
					t.Errorf("%s: state is one of %v", r.path, named)
				}
			case r.bound:
				if p.Schema["format"] != r.format {
					t.Errorf("%s: %s is %v", r.path, r.bound, p.Schema)
				}
			case "sold_currency":
				if p.Schema["pattern"] != "^[A-Z]{3}$" {
					t.Errorf("%s: sold_currency is %v", r.path, p.Schema)
				}
			}
		}
	}
	// STL's own check takes every value the contract states and refuses others at the filter.
	check := func(path, filter, value string) string {
		stl.asked = nil
		if a := call(t, h, "GET", path+"?"+filter+"="+value, "Bearer good", ""); a.status != 200 || len(stl.asked) != 1 {
			t.Fatalf("%s?%s=%s: %d %v", path, filter, value, a.status, a.body)
		}
		err := stl.asked[0].(validated).Validate()
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeSchemaInvalid {
			return rej.Fields[0].Path
		} else if err != nil {
			return err.Error()
		}
		return ""
	}
	for _, r := range routes {
		day, instant := "2027-01-01", "2027-01-01T00:00:00.000000Z"
		if r.format == "date-time" {
			day, instant = instant, day
		}
		for _, v := range r.enum {
			if at := check(r.path, "state", v); at != "" {
				t.Errorf("%s?state=%s is refused at %s", r.path, v, at)
			}
		}
		if at := check(r.path, "state", "recorded"); at != "/state" {
			t.Errorf("%s?state=recorded is refused at %q", r.path, at)
		}
		if at := check(r.path, r.bound, day); at != "" {
			t.Errorf("%s?%s=%s is refused at %s", r.path, r.bound, day, at)
		}
		if at := check(r.path, r.bound, instant); at != "/"+r.bound {
			t.Errorf("%s?%s=%s is refused at %q", r.path, r.bound, instant, at)
		}
	}
	if at := check(stlForwards, "sold_currency", "usd"); at != "/sold_currency" || check(stlForwards, "sold_currency", "USD") != "" {
		t.Errorf("sold_currency=usd is refused at %q", at)
	}
	stl.asked = nil
	for path, want := range map[string]any{stlPolicies + "/p.1": "p.1", stlBuyerLimits + "/b.1": "b.1", stlForwards + "/f.1": "f.1"} {
		if a := call(t, h, "GET", path, "Bearer good", ""); a.status != 200 || a.body["ok"] != true || !reflect.DeepEqual(stl.asked, []any{want}) {
			t.Errorf("%s: %d %v; STL was asked %v", path, a.status, a.body, stl.asked)
		}
		stl.asked = nil
	}
	if a := call(t, h, "GET", stlDeclarations+"/s.1", "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
		t.Errorf("a declaration STL does not show: %d %v", a.status, a.body)
	}
	stl.asked = nil

	// The reference rate is an ID with its revision, both or neither.
	one := stlForwards + "/f.1"
	for _, query := range []string{"reference_rate_id=r.1", "reference_rate_revision=1", "reference_rate_id=r.1&reference_rate_revision=0",
		"reference_rate_id=r.1&reference_rate_id=r.2&reference_rate_revision=1", "reference_rate_id=r.1&reference_rate_revision=x", "rate=1", "x=%zz"} {
		if a := call(t, h, "GET", one+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" || len(stl.asked) != 0 {
			t.Errorf("%s?%s: %d %v; STL was asked %v", one, query, a.status, a.body, stl.asked)
		}
	}
	a := call(t, h, "GET", one+"?reference_rate_id=r.1&reference_rate_revision=2", "Bearer good", "")
	if a.status != 200 || !reflect.DeepEqual(stl.asked, []any{"f.1", stlapi.ConfigRef{Kind: stlapi.KindFXRate, ConfigID: "r.1", Revision: 2}}) {
		t.Errorf("with a reference rate: %d %v; STL was asked %v", a.status, a.body, stl.asked)
	}
	var named []string
	for _, p := range contract.Paths[stlForwards+"/{id}"]["get"].Parameters {
		named = append(named, p.Name)
	}
	if slices.Sort(named); !slices.Equal(named, []string{"id", "reference_rate_id", "reference_rate_revision"}) {
		t.Errorf("a forward's read takes %v", named)
	}
}
