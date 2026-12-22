package httpapi

import (
	"net/http"

	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
)

// CLM is what the transport needs from the claims context. Nil leaves its commands and reads out.
type CLM interface {
	clmapi.Commands
	clmapi.Queries
	clmapi.ListQueries
	clmapi.Reconciler
	clmapi.Auditor
}

func clmCommands(c CLM) *commandSet {
	return &commandSet{bc: "clm", contract: clmapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			clmapi.CommandOpenClaim:      reflected("", "", receiptOf[clmapi.Receipt](c.OpenClaim)),
			clmapi.CommandRegisterReturn: reflected("", "", receiptOf[clmapi.Receipt](c.RegisterReturn)),
			clmapi.CommandDecideRemedy:   reflected("", "", receiptOf[clmapi.Receipt](c.DecideRemedy)),
			clmapi.CommandCloseClaim:     reflected("", "", receiptOf[clmapi.Receipt](c.CloseClaim)),
		}}
}

// The reads of claims (S7-12 follow-up, ADR-BR-NUM-007): what the workbench shows of a claim, its
// formal number included. Until then claim.get was in process only.
const clmClaims = "/api/brant/v1/clm/claims"

// clmReads are CLM's read routes in the OpenAPI document.
var clmReads = []readRoute{
	{clmClaims, "clm.claim.list", "clm",
		"A page of the claims the caller sees, most recently opened first, each with its formal number (absent for one opened before claims were numbered), status, the order, customer, shipment line and SKU it is on with the quantity shipped, its reason, the kind and amount of its remedy once one is decided, who opened it and when, and when it was closed; order_id, customer_id and shipment_id keep the claims on them, number the one that has this number, q those whose ID or number contains the text (?status=, ?order_id=, ?customer_id=, ?shipment_id=, ?number=, ?q=, ?after=, ?limit=)", nil, false},
	{clmClaims + "/{id}", "clm.claim.get", "clm",
		"A claim: its formal number (absent for one opened before claims were numbered), status, the confirmed shipment line it is on — order, customer, order line, SKU specification, quantity shipped, currency — its reason and evidence, who opened it and when, its returns, its remedy with who decided it, and its closure", []string{"id"}, false},
}

// clmRoutes registers CLM's reads.
func (s *server) clmRoutes(mux routeMux) {
	mux.Handle("GET "+clmClaims, s.authenticated(s.listClaims))
	mux.Handle("GET "+clmClaims+"/{id}", s.authenticated(read(s, s.cfg.CLM.GetClaim, okView[clmapi.ClaimView])))
}

func (s *server) listClaims(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[clmClaims].params(r)
	if err == nil {
		var page clmapi.ClaimPage
		if page, err = s.cfg.CLM.ListClaims(r.Context(), clmapi.ClaimListQuery{Status: p["status"], OrderID: p["order_id"], CustomerID: p["customer_id"],
			ShipmentID: p["shipment_id"], Number: p["number"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
