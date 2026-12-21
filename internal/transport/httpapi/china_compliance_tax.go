package httpapi

import (
	"net/http"

	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
)

// The lists of the workbench's pages 贸易合规, 出口许可 and 退税与进项发票 (owner 2026-12-21): trade compliance checks
// across orders, export licences, purchase invoices, tax refund cases and opening refund material. Until then the last
// four answered every object of the company at once, under the member names their pages keep; an empty page is
// {"ok": true}.
const (
	cnxChecks      = "/api/brant/v1/cnx/trade_compliance_checks"
	cnxLicenses    = "/api/brant/v1/cnx/export_licenses"
	cnxInvoices    = "/api/brant/v1/cnx/purchase_invoices"
	cnxTaxCases    = "/api/brant/v1/cnx/tax_refund_cases"
	cnxTaxOpenings = "/api/brant/v1/cnx/tax_openings"
)

// complianceChecks answers GET /api/brant/v1/cnx/trade_compliance_checks: a page (lists.go).
func (s *server) complianceChecks(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cnxChecks].params(r)
	if err == nil {
		var page cnxapi.CheckPage
		if page, err = s.cfg.CNX.ListChecks(r.Context(), cnxapi.CheckListQuery{Status: p["status"], Outcome: p["outcome"], OrderID: p["order_id"],
			RegulationID: p["regulation_id"], ListCode: p["list_code"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"],
			Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// exportLicenses answers GET /api/brant/v1/cnx/export_licenses: a page. Until the page 出口许可 it answered every
// licence of the company with "licenses": [] when there was none.
func (s *server) exportLicenses(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cnxLicenses].params(r)
	if err == nil {
		var page cnxapi.LicensePage
		if page, err = s.cfg.CNX.ListLicenses(r.Context(), cnxapi.LicenseListQuery{State: p["state"], Number: p["number"],
			Destination: p["destination"], ShipmentID: p["shipment_id"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"],
			Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// purchaseInvoices answers GET /api/brant/v1/cnx/purchase_invoices: a page. Until the page 退税与进项发票 it answered
// every invoice of the company with "purchase_invoices": [] when there was none.
func (s *server) purchaseInvoices(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cnxInvoices].params(r)
	if err == nil {
		var page cnxapi.InvoicePage
		if page, err = s.cfg.CNX.ListInvoices(r.Context(), cnxapi.InvoiceListQuery{Status: p["status"], Kind: p["kind"], Colour: p["colour"],
			SupplierID: p["supplier_id"], Number: p["number"], CommitmentID: p["commitment_id"], From: p["from"], Until: p["until"],
			Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// taxRefundCases answers GET /api/brant/v1/cnx/tax_refund_cases: a page. Until the page 退税与进项发票 it answered
// every case of the company with "tax_refund_cases": [] when there was none.
func (s *server) taxRefundCases(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cnxTaxCases].params(r)
	if err == nil {
		var page cnxapi.TaxCasePage
		if page, err = s.cfg.CNX.ListTaxCases(r.Context(), cnxapi.TaxCaseListQuery{Status: p["status"], ExportLotID: p["export_lot_id"],
			OrderID: p["order_id"], TaxPeriod: p["tax_period"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"],
			Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// taxOpenings answers GET /api/brant/v1/cnx/tax_openings: a page (S5 C10). Until the page 退税与进项发票 it answered
// every opening item of the company, by cutoff, with "tax_openings": [] when there was none.
func (s *server) taxOpenings(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cnxTaxOpenings].params(r)
	if err == nil {
		var page cnxapi.TaxOpeningPage
		if page, err = s.cfg.CNX.ListTaxOpenings(r.Context(), cnxapi.TaxOpeningListQuery{Kind: p["kind"], CutoffAt: p["cutoff_at"],
			PurchaseInvoiceID: p["purchase_invoice_id"], CaseID: p["case_id"], SourceDocument: p["source_document"], Search: p["q"],
			After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
