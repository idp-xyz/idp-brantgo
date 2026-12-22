package httpapi

import (
	"net/http"

	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CNX is what the transport needs from the China export context.
type CNX interface {
	cnxapi.Commands
	cnxapi.Queries
	cnxapi.FollowQueries
	cnxapi.LicenseCommands
	cnxapi.LicenseQueries
	cnxapi.InvoiceCommands
	cnxapi.InvoiceQueries
	cnxapi.TaxCaseCommands
	cnxapi.TaxCaseQueries
	cnxapi.DeclarationCommands
	cnxapi.DeclarationQueries
	cnxapi.ChannelCommands
	cnxapi.BundleCommands
	cnxapi.BundleQueries
	cnxapi.CertificateCommands
	cnxapi.CertificateQueries
	cnxapi.TaxOpeningCommands
	cnxapi.TaxOpeningQueries
	cnxapi.Reconciler
	cnxapi.Auditor
}

func cnxCommands(c CNX) *commandSet {
	// CNX's commands name their objects (check_id, order_id, license_id, allocation_id, release_id),
	// so no member is renamed to id; the members follow the reflective mapping (S3-D149).
	return &commandSet{bc: "cnx", contract: cnxapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			cnxapi.CommandEvaluate:        reflected("", "", receiptOf[cnxapi.Receipt](c.Evaluate)),
			cnxapi.CommandDecide:          reflected("", "", receiptOf[cnxapi.Receipt](c.Decide)),
			cnxapi.CommandReopen:          reflected("", "", receiptOf[cnxapi.Receipt](c.Reopen)),
			cnxapi.CommandRegisterLicense: reflected("", "", receiptOf[cnxapi.Receipt](c.RegisterLicense)),
			cnxapi.CommandAllocateLicense: reflected("", "", receiptOf[cnxapi.Receipt](c.AllocateLicense)),
			cnxapi.CommandReleaseLicense:  reflected("", "", receiptOf[cnxapi.Receipt](c.ReleaseLicense)),
			// Purchase invoices and tax refund cases name purchase_invoice_id, case_id, export_lot_id.
			cnxapi.CommandImportInvoice:       reflected("", "", receiptOf[cnxapi.Receipt](c.ImportInvoice)),
			cnxapi.CommandVerifyInvoice:       reflected("", "", receiptOf[cnxapi.Receipt](c.VerifyInvoice)),
			cnxapi.CommandAllocateTaxEvidence: reflected("", "", receiptOf[cnxapi.Receipt](c.AllocateTaxEvidence)),
			cnxapi.CommandRecordTaxResult:     reflected("", "", receiptOf[cnxapi.Receipt](c.RecordTaxResult)),
			cnxapi.CommandRebindPolicy:        reflected("", "", receiptOf[cnxapi.Receipt](c.RebindPolicy)), // S5R-D23
			// Declarations and document bundles name declaration_id, export_lot_id, bundle_id.
			cnxapi.CommandPrepareDeclaration: reflected("", "", receiptOf[cnxapi.Receipt](c.PrepareDeclaration)),
			cnxapi.CommandConfirmDeclaration: reflected("", "", receiptOf[cnxapi.Receipt](c.ConfirmDeclaration)),
			cnxapi.CommandRecordSubmission:   reflected("", "", receiptOf[cnxapi.Receipt](c.RecordSubmission)),
			cnxapi.CommandRecordReceipt:      reflected("", "", receiptOf[cnxapi.Receipt](c.RecordReceipt)),
			// Channel filing (S6-05). Permissions stay record_submission, record_receipt and
			// record_result. Settle is not a route: it is not a second filing.
			cnxapi.CommandSubmitDeclarationChannel:    reflected("", "", receiptOf[cnxapi.Receipt](c.SubmitDeclarationChannel)),
			cnxapi.CommandReconcileDeclarationChannel: reflected("", "", receiptOf[cnxapi.Receipt](c.ReconcileDeclarationChannel)),
			cnxapi.CommandIngestDeclarationReceipts:   reflected("", "", receiptOf[cnxapi.Receipt](c.IngestDeclarationReceipts)),
			cnxapi.CommandSubmitTaxChannel:            reflected("", "", receiptOf[cnxapi.Receipt](c.SubmitTaxChannel)),
			cnxapi.CommandReconcileTaxChannel:         reflected("", "", receiptOf[cnxapi.Receipt](c.ReconcileTaxChannel)),
			cnxapi.CommandCheckBundle:                 reflected("", "", receiptOf[cnxapi.Receipt](c.CheckBundle)),
			cnxapi.CommandResolveReconciliation:       reflected("", "", receiptOf[cnxapi.Receipt](c.ResolveReconciliation)),
			// Certificate results name certificate_id (S5 C5).
			cnxapi.CommandRegisterCertificate: reflected("", "", receiptOf[cnxapi.Receipt](c.RegisterCertificate)),
			// Opening refund material names opening_id (S5 C10).
			cnxapi.CommandRecordTaxOpening: reflected("", "", receiptOf[cnxapi.Receipt](c.RecordTaxOpening)),
		}}
}

// cnxReads are CNX's read routes in the OpenAPI document.
var cnxReads = []readRoute{
	{cnxChecks, "cnx.trade_compliance.list", "cnx",
		"A page of the trade compliance checks the caller sees across orders, most recently changed first (a check changes with every evaluation, decision and reopening); a check is its opener's, so the caller's data scope narrows the page as it narrows the read by ID. Each with the order revision it binds, its stored status (pending, clear, blocked) and, as of checked_at, its state and reason as TradeComplianceGuard v1 decides them, its current evaluation and decision IDs (absent while it has none, as after a reopening), its latest evaluation (outcome, the screening_regulation revision it applied, the country programme list versions it used, who evaluated it and when, until when it may be relied on) and its latest decision (the evaluation it concluded, conclusion, whether an export licence is required, until when a clear conclusion holds, who decided and when), how many times it was reopened and the latest reopening (cause, who, when), the check of the order's previous revision, who opened it and when; status keeps those checks, outcome, regulation_id and list_code those whose latest evaluation had that outcome, applied that regulation or used that programme list, order_id the checks of one sales order's revisions, from (included) and until (excluded) bound the opening, q keeps those whose ID or order ID contains the text (?status=, ?outcome=, ?order_id=, ?regulation_id=, ?list_code=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cnx/trade_compliance_checks/{id}", "cnx.trade_compliance.get", "cnx",
		"A trade compliance check of an order revision: its state now as TradeComplianceGuard v1 decides it, every evaluation with its facts, findings and gaps, every decision and reopening", []string{"id"}, false},
	{"/api/brant/v1/cnx/orders/{id}/trade_compliance", "cnx.trade_compliance.order_checks", "cnx",
		"The trade compliance checks of a sales order's revisions, newest first, each with its state now", []string{"id"}, false},
	{"/api/brant/v1/cnx/regulations/{id}/trade_compliance", "cnx.trade_compliance.by_regulation", "cnx",
		"The clear trade compliance conclusions that follow a screening_regulation, at ?revision= only (a positive integer) when given, each with the programme list versions it used and its state now", []string{"id"}, false},
	{"/api/brant/v1/cnx/programme_lists/{id}/trade_compliance", "cnx.trade_compliance.by_list", "cnx",
		"The clear trade compliance conclusions whose evaluation used a country programme list, at ?version= only when given, each with its state now (pending, list_updated when the list has a newer version)", []string{"id"}, false},
	{cnxLicenses, "cnx.export_license.list", "cnx",
		"A page of the company's export licences, most recently changed first (a licence changes with every allocation and release); a licence belongs to the company, so the data scope does not narrow the page. Each with its licence number, issuer, holder, the goods it covers, destination, end user, validity, usage mode and customs office, the currency of its value as the read by ID states it (the POL revision, its code and minor units), its status (registered) and, as of checked_at, its state (valid, expired, not_yet_valid) and its usage (licensed, outstanding allocated and available quantity and value, from its allocations and releases as the read by ID derives them), how many allocations it has, who registered it and when; state keeps the licences in that state now, number those with this licence number (unique for its issuer: licences of two issuers may share one), destination those for that country, shipment_id those with an allocation to that shipment or to an export lot of it, from (included) and until (excluded) keep those whose validity overlaps the period, q those whose ID, licence number, issuer or holder contains the text (?state=, ?number=, ?destination=, ?shipment_id=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cnx/export_licenses/{id}", "cnx.export_license.get", "cnx",
		"An export licence: its terms, its state now, its usage derived from its allocations and every allocation with its releases and the external results they rest on", []string{"id"}, false},
	{"/api/brant/v1/cnx/shipments/{id}/export_license", "cnx.export_license.shipment", "cnx",
		"What ExportLicenseGuard v1 decides now for a shipment, read without locks: covered, status, reason, the allocation and what remains outstanding", []string{"id"}, false},
	{cnxInvoices, "cnx.purchase_invoice.list", "cnx",
		"A page of the company's purchase invoices, most recently changed first (an invoice changes when it is decided and when a red invoice reverses it); an invoice belongs to the company, so the data scope does not narrow the page. Each with its status, whether its facts are verified, and what they state — the verified facts once verified, the candidate before: kind, colour, number, issue date, supplier, the currency's code and minor units and the net, tax and gross totals as the invoice states them (decimal text in that currency), how many lines — the purchase commitments its matches name, for a red invoice the blue one it reverses, for a reversed blue one the red invoice that reversed what remained, who imported it and when, the decision with who made it and when; status, kind, colour and supplier_id keep those invoices, number the one with this invoice number, commitment_id those with a match to a line of that purchase commitment, from (included) and until (excluded) are dates (YYYY-MM-DD) that bound the issue date, q keeps those whose ID, invoice number or supplier name contains the text (?status=, ?kind=, ?colour=, ?supplier_id=, ?number=, ?commitment_id=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cnx/purchase_invoices/{id}", "cnx.purchase_invoice.get", "cnx",
		"A purchase invoice: its original, the candidate and who produced it, the verified facts and who verified them, their differences with both sources, its matches to purchase commitment lines with their state, and per line and purpose the tax evidence allocated and available", []string{"id"}, false},
	{cnxTaxCases, "cnx.tax_refund_case.list", "cnx",
		"A page of the company's tax refund cases, most recently changed first (a case changes with every allocation, result and rebinding); a case belongs to the company, so the data scope does not narrow the page. Each with its export lot (an opening case's export reference) and attempt, sales order, export date, whether it was opened from opening material, the export tax policy revision it binds with the refund method, its state, the tax period of its latest planned stage, the amounts its results state — the latest expected, planned, approved with its offset, and received amount, in minor units of currency_code with its minor_units; no difference is computed — how many evidence allocations it has, who opened it and when; status keeps those cases, export_lot_id and order_id those of one export lot or sales order, tax_period (YYYY-MM) those whose latest planned stage has that tax period, from (included) and until (excluded) bound the export date, q keeps those whose ID, export lot or order ID contains the text (?status=, ?export_lot_id=, ?order_id=, ?tax_period=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cnx/tax_refund_cases/{id}", "cnx.tax_refund_case.get", "cnx",
		"A tax refund case: the export lot, the export tax policy revision in force at its export date, every evidence allocation with its state, every recorded stage and the expected, planned, approved and received amounts side by side", []string{"id"}, false},
	{cnxDeclarations, "cnx.declaration_case.list", "cnx",
		"A page of the company's customs declaration cases, most recently changed first (a case changes with every version, confirmation, submission and receipt); a case belongs to the company, so the data scope does not narrow the page. Each with our formal number of it (absent until it is confirmed and for one confirmed before declarations were numbered), its export lot and attempt, shipment, sales order, state, current version and mapping, customs' declaration number and the export date once a receipt states them, who opened it and when; status, shipment_id, export_lot_id and order_id keep those cases, number the case with this number of ours, from (included) and until (excluded) bound the opening, q keeps those whose ID, our number or customs' declaration number contains the text (?status=, ?shipment_id=, ?export_lot_id=, ?order_id=, ?number=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{cnxDeclarations + "/{id}", "cnx.declaration_case.get", "cnx",
		"A customs declaration case of an export lot: every version of the declared items with their profiles, conversions, legal quantities and mapping, every confirmation, manual submission and external result with its original text, mapping version and external sequence; customs release is not departure or delivery", []string{"id"}, false},
	{cnxBundles, "cnx.document_bundle.list", "cnx",
		"A page of the company's document bundles, most recently changed first (a bundle changes with every check and reconciliation); a bundle belongs to the company, so the data scope does not narrow the page. Each with its export lot, sales order, state (incomplete, complete), how many checks and reconciliations it has, who opened it and when; status, export_lot_id and order_id keep those bundles, from (included) and until (excluded) bound the opening, q keeps those whose ID or export lot contains the text (?status=, ?export_lot_id=, ?order_id=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{cnxBundles + "/{id}", "cnx.document_bundle.get", "cnx",
		"A document bundle of an export lot: the current requirement checklist (kind, version, missing, present or verified, owner, due date, attachments, linked declaration and fund records as commercial allocations, certificate results with the lot lines they cover), every check and every external reconciliation", []string{"id"}, false},
	// Certificate results (S5 C5).
	{cnxCertificates, "cnx.certificate.list", "cnx",
		"A page of the company's official certificate results, most recently changed first (a certificate changes with every correction); a certificate belongs to the company, so the data scope does not narrow the page. Each as its current revision states it (kind, the issuer's number, issuer, market, object, validity) with its state now (valid, expired, not_yet_valid) and intact true; a certificate whose current revision is missing, does not match its hash or cannot be read is listed with intact false, not_intact_kind (no_revision, revision_mismatch, unreadable), not_intact_reason for the first two, and only its own row's kind, number, issuer, revision numbers and times, and never fails the page (a superseded revision is verified by the read by ID only). kind keeps those certificates, number the one with this issuer's number, q those whose ID, issuer's number or issuer contains the text; market, object_kind and object_id keep the intact certificates whose current revision states them, reading at most 1,000 certificates for one page, so that a page may hold fewer entries than limit, or none, and still have next (?kind=, ?market=, ?object_kind=, ?object_id=, ?number=, ?q=, ?after=, ?limit=)", nil, false},
	{cnxCertificates + "/{id}", "cnx.certificate.get", "cnx",
		"An official certificate result: every revision as registered (issuer, number, object with the lines CNX read of it, market, validity, file, verification basis and evidence, verifier, correction reason), its current revision and its state now", []string{"id"}, false},
	{cnxCertificates + "/{id}/applicability", "cnx.certificate.applicability", "cnx",
		"What CertificateResultRef v1 answers now for the certificate's current revision on the shipment or export lot ?target_kind=shipment|export_lot&target_id=: applicable or the code and reason (kind, market_unknown, market, not_yet_valid, expired, goods), the destination and the lines it covers", []string{"id"}, false},
	// Opening refund material (S5 C10).
	{cnxTaxOpenings, "cnx.tax_opening.list", "cnx",
		"A page of the company's opening refund material, most recently recorded first (an item never changes); an item belongs to the company, so the data scope does not narrow the page. Each item as the read by ID shows it now: invoice balances (per line and purpose what declarations finished before the cutoff consumed, the remaining balance at the cutoff, allocated and available now) and opening refund cases (the export declared before the cutoff, the position it opened in, the case now); kind, purchase_invoice_id and case_id keep those items, cutoff_at (a UTC timestamp) those of that cutoff, source_document the item of that source document, q those whose ID, source document or export reference contains the text (?kind=, ?cutoff_at=, ?purchase_invoice_id=, ?case_id=, ?source_document=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/cnx/tax_openings/{id}", "cnx.tax_opening.get", "cnx",
		"An opening item of refund material: its cutoff, source document and evidence; an invoice balance's lines with what was consumed before the cutoff, remained at it, is allocated and available now; an opening case's export reference and date, order reference, position at the cutoff and the case now", []string{"id"}, false},
}

// cnxRoutes registers CNX's reads.
func (s *server) cnxRoutes(mux routeMux) {
	mux.Handle("GET "+cnxChecks, s.authenticated(s.complianceChecks))
	mux.Handle("GET /api/brant/v1/cnx/trade_compliance_checks/{id}", s.authenticated(read(s, s.cfg.CNX.GetCheck, okView[cnxapi.CheckView])))
	mux.Handle("GET /api/brant/v1/cnx/orders/{id}/trade_compliance", s.authenticated(s.orderComplianceChecks))
	mux.Handle("GET /api/brant/v1/cnx/regulations/{id}/trade_compliance", s.authenticated(s.regulationComplianceChecks))
	mux.Handle("GET /api/brant/v1/cnx/programme_lists/{id}/trade_compliance", s.authenticated(s.listComplianceChecks))
	mux.Handle("GET /api/brant/v1/cnx/export_licenses", s.authenticated(s.exportLicenses))
	mux.Handle("GET /api/brant/v1/cnx/export_licenses/{id}", s.authenticated(read(s, s.cfg.CNX.GetLicense, okView[cnxapi.LicenseView])))
	mux.Handle("GET /api/brant/v1/cnx/shipments/{id}/export_license",
		s.authenticated(read(s, s.cfg.CNX.ShipmentLicense, okView[cnxapi.ShipmentLicenseView])))
	mux.Handle("GET /api/brant/v1/cnx/purchase_invoices", s.authenticated(s.purchaseInvoices))
	mux.Handle("GET /api/brant/v1/cnx/purchase_invoices/{id}", s.authenticated(read(s, s.cfg.CNX.GetInvoice, okView[cnxapi.InvoiceView])))
	mux.Handle("GET /api/brant/v1/cnx/tax_refund_cases", s.authenticated(s.taxRefundCases))
	mux.Handle("GET /api/brant/v1/cnx/tax_refund_cases/{id}", s.authenticated(read(s, s.cfg.CNX.GetTaxCase, okView[cnxapi.TaxCaseView])))
	s.cnxDeclarationRoutes(mux)
	s.cnxCertificateRoutes(mux)
	mux.Handle("GET /api/brant/v1/cnx/tax_openings", s.authenticated(s.taxOpenings))
	mux.Handle("GET /api/brant/v1/cnx/tax_openings/{id}", s.authenticated(read(s, s.cfg.CNX.GetTaxOpening, okView[cnxapi.TaxOpeningView])))
}

// orderComplianceChecks answers GET /api/brant/v1/cnx/orders/<id>/trade_compliance.
func (s *server) orderComplianceChecks(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.CNX.OrderChecks(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v == nil {
		v = []cnxapi.CheckSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order_id": r.PathValue("id"), "checks": wire(v)})
}

// regulationComplianceChecks answers GET /api/brant/v1/cnx/regulations/<id>/trade_compliance[?revision=N].
func (s *server) regulationComplianceChecks(w http.ResponseWriter, r *http.Request) {
	q, err := queryInts(r, "revision")
	var v []cnxapi.ClearCheck
	if err == nil {
		v, err = s.cfg.CNX.ChecksByRegulation(r.Context(), r.PathValue("id"), q["revision"])
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "regulation_id": r.PathValue("id"), "checks": wire(clearChecks(v))})
}

// listComplianceChecks answers GET /api/brant/v1/cnx/programme_lists/<code>/trade_compliance[?version=v].
func (s *server) listComplianceChecks(w http.ResponseWriter, r *http.Request) {
	var v []cnxapi.ClearCheck
	var err error
	q := r.URL.Query()
	for k := range q {
		if k != "version" || len(q[k]) != 1 {
			err = kernel.Reject(kernel.CodeSchemaInvalid, "/"+k, "unknown or repeated query parameter")
		}
	}
	if err == nil {
		v, err = s.cfg.CNX.ChecksByList(r.Context(), r.PathValue("id"), q.Get("version"))
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "list_code": r.PathValue("id"), "checks": wire(clearChecks(v))})
}

func clearChecks(v []cnxapi.ClearCheck) []cnxapi.ClearCheck {
	if v == nil {
		return []cnxapi.ClearCheck{}
	}
	return v
}
