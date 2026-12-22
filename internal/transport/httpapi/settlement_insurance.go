package httpapi

import (
	"net/http"
	"net/url"

	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Export credit insurance and forward exchange contracts (S8-01).
const (
	stlPolicies     = "/api/brant/v1/stl/credit_insurance_policies"
	stlBuyerLimits  = "/api/brant/v1/stl/insured_buyer_limits"
	stlDeclarations = "/api/brant/v1/stl/insurance_declarations"
	stlForwards     = "/api/brant/v1/stl/fx_forwards"
)

// stlInsuranceRoutes registers STL's reads of export credit insurance and forward exchange contracts.
func (s *server) stlInsuranceRoutes(mux routeMux) {
	mux.Handle("GET "+stlPolicies, listOf(s, stlPolicies, func(p map[string]string, limit int) stlapi.InsurancePolicyListQuery {
		return stlapi.InsurancePolicyListQuery{State: p["state"], EndingBefore: p["ending_before"], Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListInsurancePolicies))
	mux.Handle("GET "+stlPolicies+"/{id}", s.authenticated(read(s, s.cfg.STL.GetInsurancePolicy, okView[stlapi.InsurancePolicyView])))
	mux.Handle("GET "+stlBuyerLimits, listOf(s, stlBuyerLimits, func(p map[string]string, limit int) stlapi.BuyerLimitListQuery {
		return stlapi.BuyerLimitListQuery{PolicyID: p["policy_id"], PartyID: p["party_id"], State: p["state"], EndingBefore: p["ending_before"],
			Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListBuyerLimits))
	mux.Handle("GET "+stlBuyerLimits+"/{id}", s.authenticated(read(s, s.cfg.STL.GetBuyerLimit, okView[stlapi.BuyerLimitView])))
	mux.Handle("GET "+stlDeclarations, listOf(s, stlDeclarations, func(p map[string]string, limit int) stlapi.DeclarationListQuery {
		return stlapi.DeclarationListQuery{State: p["state"], PartyID: p["party_id"], OrderID: p["order_id"], DueBefore: p["due_before"],
			Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListDeclarations))
	mux.Handle("GET "+stlDeclarations+"/{id}", s.authenticated(read(s, s.cfg.STL.GetDeclaration, okView[stlapi.DeclarationView])))
	mux.Handle("GET "+stlForwards, listOf(s, stlForwards, func(p map[string]string, limit int) stlapi.FXForwardListQuery {
		return stlapi.FXForwardListQuery{State: p["state"], BankAccountID: p["bank_account_id"], SoldCurrency: p["sold_currency"],
			DeliverBefore: p["deliver_before"], Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListFXForwards))
	mux.Handle("GET "+stlForwards+"/{id}", s.authenticated(s.fxForward))
}

// referenceRate reads ?reference_rate_id=&reference_rate_revision=, both or neither: the POL fx_rate revision a contract is
// compared with, nil for none.
func referenceRate(r *http.Request) (*stlapi.ConfigRef, error) {
	const name = "reference_rate_id"
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/", "query string does not parse")
	}
	ids := q[name]
	delete(q, name)
	nums, err := queryValues(q, "reference_rate_revision")
	switch revision := nums["reference_rate_revision"]; {
	case err != nil:
		return nil, err
	case len(ids) == 0 && revision == 0:
		return nil, nil
	case len(ids) != 1 || revision == 0:
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/"+name, "one ID, together with reference_rate_revision")
	default:
		return &stlapi.ConfigRef{Kind: stlapi.KindFXRate, ConfigID: ids[0], Revision: revision}, nil
	}
}

// fxForward answers GET /api/brant/v1/stl/fx_forwards/{id}[?reference_rate_id=&reference_rate_revision=].
func (s *server) fxForward(w http.ResponseWriter, r *http.Request) {
	reference, err := referenceRate(r)
	if err == nil {
		var v stlapi.FXForwardView
		if v, err = s.cfg.STL.GetFXForward(r.Context(), r.PathValue("id"), reference); err == nil {
			writeJSON(w, http.StatusOK, okView(v))
			return
		}
	}
	s.fail(w, r, err)
}
