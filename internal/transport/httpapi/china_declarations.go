package httpapi

import (
	"net/http"

	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
)

// The lists of the workbench's page 报关: declaration cases, document bundles and (china_certificates.go)
// certificate results.
const (
	cnxDeclarations = "/api/brant/v1/cnx/declaration_cases"
	cnxBundles      = "/api/brant/v1/cnx/document_bundles"
	cnxCertificates = "/api/brant/v1/cnx/certificates"
)

// cnxDeclarationRoutes registers CNX's declaration and document bundle reads (S5 C3a).
func (s *server) cnxDeclarationRoutes(mux routeMux) {
	mux.Handle("GET "+cnxDeclarations, s.authenticated(s.declarationCases))
	mux.Handle("GET "+cnxDeclarations+"/{id}", s.authenticated(read(s, s.cfg.CNX.GetDeclaration, okView[cnxapi.DeclarationView])))
	mux.Handle("GET "+cnxBundles, s.authenticated(s.documentBundles))
	mux.Handle("GET "+cnxBundles+"/{id}", s.authenticated(read(s, s.cfg.CNX.GetBundle, okView[cnxapi.BundleView])))
}

// declarationCases answers GET /api/brant/v1/cnx/declaration_cases: a page (lists.go). Until the page 报关 it
// answered every case of the company with "declaration_cases": [] when there was none; an empty page is {"ok": true}.
func (s *server) declarationCases(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cnxDeclarations].params(r)
	if err == nil {
		var page cnxapi.DeclarationPage
		if page, err = s.cfg.CNX.ListDeclarations(r.Context(), cnxapi.DeclarationListQuery{Status: p["status"], ShipmentID: p["shipment_id"],
			ExportLotID: p["export_lot_id"], OrderID: p["order_id"], Number: p["number"], From: p["from"], Until: p["until"], Search: p["q"],
			After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// documentBundles answers GET /api/brant/v1/cnx/document_bundles: a page, as declarationCases.
func (s *server) documentBundles(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cnxBundles].params(r)
	if err == nil {
		var page cnxapi.BundlePage
		if page, err = s.cfg.CNX.ListBundles(r.Context(), cnxapi.BundleListQuery{Status: p["status"], ExportLotID: p["export_lot_id"],
			OrderID: p["order_id"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
