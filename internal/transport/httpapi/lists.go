package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"

	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/accounts"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
	refapi "go.idp.xyz/idp-brant/internal/reference/api"
)

// The list reads (S7-06 read models): GET /api/brant/v1/<bc>/<objects>[?<filter>=][&after=][&limit=].
// Each returns a page of the objects the caller sees, most recently changed first
// (kernel.ListCursor), with "next": the after of the following page, absent on the last. The
// context validates the filter values; the transport refuses unknown and repeated parameters.

// listParams reads the query of a list read: the named text filters (absent ones are empty), after
// and limit. A filter named in several may be given more than once; its values are r's.
func listParams(r *http.Request, several []string, filters ...string) (map[string]string, int, error) {
	// r.URL.Query() drops the pairs it cannot parse, and a filter that was dropped would answer
	// with the unfiltered list: a query string that does not parse is refused.
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, 0, kernel.Reject(kernel.CodeSchemaInvalid, "/", "query string does not parse")
	}
	for k, v := range q {
		if !slices.Contains(filters, k) && k != "after" && k != "limit" {
			return nil, 0, kernel.Reject(kernel.CodeSchemaInvalid, "/"+k, "unknown query parameter")
		}
		if len(v) != 1 && !slices.Contains(several, k) || slices.Contains(v, "") {
			return nil, 0, kernel.Reject(kernel.CodeSchemaInvalid, "/"+k, "one non-empty value")
		}
	}
	limit := 0
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > kernel.MaxListPage {
			return nil, 0, kernel.Reject(kernel.CodeSchemaInvalid, "/limit", "1 to "+strconv.Itoa(kernel.MaxListPage))
		}
		limit = n
	}
	out := map[string]string{"after": q.Get("after")}
	for _, f := range filters {
		out[f] = q.Get(f)
	}
	return out, limit, nil
}

// flag reads a filter that is either absent or "true".
func flag(p map[string]string, name string) (bool, error) {
	switch p[name] {
	case "":
		return false, nil
	case "true":
		return true, nil
	}
	return false, kernel.Reject(kernel.CodeSchemaInvalid, "/"+name, "true, or absent")
}

// listRoute describes a list read for the OpenAPI document: its text filters, the filters that
// are flags (absent or "true"), and the type of its answer, whose tagged form is the 200 response.
// repeated names a parameter that is given once per value, up to max times, on a read that is not
// paged (no after, no limit).
type listRoute struct {
	filters  []string
	flags    []string
	page     reflect.Type
	repeated string
	max      int
	// unpaged says that the read is one answer, not a page: it takes no after and no limit.
	unpaged bool
	// enums names the values of the filters that take one of a closed set, times the filters that
	// are UTC timestamps and days those that are dates (YYYY-MM-DD): the document states them for a
	// client's generated types. A route that names none is described as before.
	enums map[string][]string
	times []string
	days  []string
	// patterns names the form of the filters that are neither a closed set nor a period (a certificate's market).
	patterns map[string]string
	// several names the filters of a closed set that may be given more than once, each time with another
	// value: the page keeps what any of them names.
	several []string
}

var listRoutes = map[string]listRoute{
	"/api/brant/v1/pty/parties":         {filters: []string{"status", "role", "q"}, page: reflect.TypeFor[ptyapi.PartyPage]()},
	"/api/brant/v1/pty/contacts":        {filters: []string{"party_id", "status", "q"}, page: reflect.TypeFor[ptyapi.ContactPage]()},
	"/api/brant/v1/cat/skus":            {filters: []string{"status", "q"}, page: reflect.TypeFor[catapi.SkuPage]()},
	"/api/brant/v1/pol/configs/{kind}":  {filters: []string{"q"}, flags: []string{"active"}, page: reflect.TypeFor[polapi.ConfigPage]()},
	"/api/brant/v1/sup/supplier_rfqs":   {filters: []string{"rfq_id", "supplier_id", "status", "number"}, page: reflect.TypeFor[supapi.SupplierRfqPage]()},
	"/api/brant/v1/sup/supplier_offers": {filters: []string{"rfq_id", "supplier_id", "status"}, page: reflect.TypeFor[supapi.OfferPage]()},
	"/api/brant/v1/sup/purchase_terms":  {filters: []string{"supplier_id", "status"}, page: reflect.TypeFor[supapi.PurchaseTermsPage]()},
	"/api/brant/v1/inq/rfqs":            {filters: []string{"status", "customer_id", "opportunity_id", "number"}, page: reflect.TypeFor[inqapi.RfqPage]()},
	"/api/brant/v1/trd/quotes":          {filters: []string{"status", "customer_id", "rfq_id", "quote_number"}, flags: []string{"awaiting_response", "active_expired", "awaiting_decision"}, page: reflect.TypeFor[trdapi.QuotePage]()},
	"/api/brant/v1/trd/orders":          {filters: []string{"status", "quote_id", "customer_id", "order_number", "old_number"}, flags: []string{"open_review"}, page: reflect.TypeFor[trdapi.OrderPage]()},
	"/api/brant/v1/trd/customer_responses": {filters: []string{"quote_id", "classification"}, flags: []string{"unverified"},
		page: reflect.TypeFor[trdapi.ResponsePage]()},
	trdCoverage:               {repeated: "rfq_id", max: trdapi.MaxCoverageRfqs, page: reflect.TypeFor[trdapi.RfqCoverage]()},
	ptyNames:                  {repeated: "id", max: kernel.MaxAsked, page: reflect.TypeFor[ptyapi.Names]()},
	catNames:                  {repeated: "id", max: kernel.MaxAsked, page: reflect.TypeFor[catapi.Names]()},
	polNumbers:                {repeated: "ref", max: kernel.MaxAsked, page: reflect.TypeFor[polapi.DocumentNumbers]()},
	"/api/brant/v1/tsk/tasks": {filters: []string{"lifecycle", "control_mode", "rfq_id", "quote_id"}, page: reflect.TypeFor[tskapi.TaskPage]()},

	// The costing, cost BOM and style pages (S7-06 unit F).
	"/api/brant/v1/cst/costing_contexts": {filters: []string{"rfq_id", "status"}, page: reflect.TypeFor[cstapi.ContextPage]()},
	"/api/brant/v1/cst/cost_scenarios":   {filters: []string{"context_id", "rfq_id", "status"}, page: reflect.TypeFor[cstapi.ScenarioPage]()},
	"/api/brant/v1/cst/cost_snapshots":   {filters: []string{"rfq_id", "scenario_id"}, page: reflect.TypeFor[cstapi.SnapshotPage]()},
	"/api/brant/v1/cst/cost_boms":        {filters: []string{"status", "item_id", "sku_id", "document_profile", "q"}, page: reflect.TypeFor[cstapi.CostBOMPage]()},
	"/api/brant/v1/cat/items":            {filters: []string{"status", "document_profile", "q"}, page: reflect.TypeFor[catapi.ItemPage]()},
	"/api/brant/v1/cat/sample_approvals": {filters: []string{"sku_id", "status", "stage"}, page: reflect.TypeFor[catapi.SampleApprovalPage]()},

	// The numbering page (S7-11).
	"/api/brant/v1/pol/number_counters": {filters: []string{"document_type"}, page: reflect.TypeFor[polapi.CounterPage]()},
	"/api/brant/v1/pol/issued_numbers": {filters: []string{"number", "document_type", "business_ref", "period", "sequence_id"},
		page: reflect.TypeFor[polapi.IssuedNumberPage]()},

	// The company's mail (S7-07).
	mailMessages: {filters: []string{"status", "customer_id", "object_type", "object_id", "sender", "from", "until", "q"},
		page: reflect.TypeFor[evdapi.MailMessagePage](), enums: map[string][]string{"status": evdapi.MailMessageStatuses}, times: period},
	outgoingMails: {filters: []string{"status", "object_type", "object_id", "recipient", "q"},
		page: reflect.TypeFor[evdapi.OutgoingMailPage](), enums: map[string][]string{"status": evdapi.OutgoingMailStatuses}},

	// The documents of MFG, STK and CLM and their formal numbers (S7-12 follow-up, ADR-BR-NUM-007).
	mfgSubcontracts: {filters: []string{"status", "plan_id", "factory_id", "order_id", "commitment_id", "number", "q"},
		page: reflect.TypeFor[mfgapi.SubcontractPage]()},
	stkMovements: {filters: []string{"kind", "document_type", "number", "sku_id", "location_id", "batch_id", "custody_kind", "source_kind",
		"source_id", "from", "until", "q"}, page: reflect.TypeFor[stkapi.MovementPage]()},
	clmClaims: {filters: []string{"status", "order_id", "customer_id", "shipment_id", "number", "q"}, page: reflect.TypeFor[clmapi.ClaimPage]()},

	// The documents of STL (the workbench's pages 对账结算, 收款与核销 and 费用与应付).
	stlStatements: {filters: []string{"kind", "status", "counterparty_id", "order_id", "commitment_id", "number", "from", "until", "q"},
		page:  reflect.TypeFor[stlapi.StatementPage](),
		enums: map[string][]string{"kind": stlapi.StatementKinds, "status": stlapi.StatementStatuses}, times: period},
	stlReceivables: {filters: []string{"status", "counterparty_id", "order_id", "number", "currency", "due_from", "due_until", "q"}, flags: []string{"open"},
		page: reflect.TypeFor[stlapi.ReceivablePage](), enums: map[string][]string{"status": stlapi.StatementStatuses}, times: duePeriod, patterns: currencyFilter},
	stlPayables: {filters: []string{"status", "counterparty_id", "order_id", "commitment_id", "number", "currency", "due_from", "due_until", "q"}, flags: []string{"open"},
		page: reflect.TypeFor[stlapi.PayablePage](), enums: map[string][]string{"status": stlapi.StatementStatuses}, times: duePeriod, patterns: currencyFilter},
	stlFundRecords: {filters: []string{"direction", "kind", "status", "counterparty_id", "number", "claim_id", "currency", "from", "until", "q"},
		page: reflect.TypeFor[stlapi.FundRecordPage](), enums: map[string][]string{"direction": stlapi.FundDirections, "kind": stlapi.FundKinds,
			"status": stlapi.FundStatuses}, times: period, patterns: currencyFilter},
	stlCreditNotes: {filters: []string{"kind", "status", "statement_id", "order_id", "counterparty_id", "number", "claim_id", "from", "until", "q"},
		page:  reflect.TypeFor[stlapi.CreditNotePage](),
		enums: map[string][]string{"kind": stlapi.CreditNoteKinds, "status": stlapi.CreditNoteStatuses}, times: period},
	stlCharges: {filters: []string{"status", "source_kind", "source_party_id", "order_id", "cost_component", "number", "from", "until", "q"},
		page: reflect.TypeFor[stlapi.ChargePage](), enums: map[string][]string{"status": stlapi.ChargeStatuses, "source_kind": stlapi.ChargeSourceKinds,
			"cost_component": stlapi.CostComponents}, days: period},
	// The opening items, paged since stl-read-followups (until then every item at once, and any other parameter ignored).
	stlOpenings: {filters: []string{"cutoff_at"}, page: reflect.TypeFor[stlapi.OpeningsView](), times: []string{"cutoff_at"}},

	// The documents of CNX's page 报关: until then each of the three answered every object of the company at once.
	cnxDeclarations: {filters: []string{"status", "shipment_id", "export_lot_id", "order_id", "number", "from", "until", "q"},
		page: reflect.TypeFor[cnxapi.DeclarationPage](), enums: map[string][]string{"status": cnxapi.DeclarationStatuses}, times: period},
	cnxBundles: {filters: []string{"status", "export_lot_id", "order_id", "from", "until", "q"}, page: reflect.TypeFor[cnxapi.BundlePage](),
		enums: map[string][]string{"status": cnxapi.BundleStatuses}, times: period},
	cnxCertificates: {filters: []string{"kind", "market", "object_kind", "object_id", "number", "q"},
		page:     reflect.TypeFor[cnxapi.CertificatePage](),
		enums:    map[string][]string{"kind": cnxapi.CertificateKinds, "object_kind": cnxapi.CertificateObjectKinds},
		patterns: map[string]string{"market": cnxapi.MarketPattern}},
	// The documents of CNX's pages 贸易合规, 出口许可 and 退税与进项发票 (owner 2026-12-21): checks across orders, new; until
	// then the other four answered every object of the company at once.
	cnxChecks: {filters: []string{"status", "outcome", "order_id", "regulation_id", "list_code", "from", "until", "q"},
		page: reflect.TypeFor[cnxapi.CheckPage](), enums: map[string][]string{"status": cnxapi.CheckStatuses, "outcome": cnxapi.CheckOutcomes},
		times: period},
	cnxLicenses: {filters: []string{"state", "number", "destination", "shipment_id", "from", "until", "q"}, page: reflect.TypeFor[cnxapi.LicensePage](),
		enums: map[string][]string{"state": cnxapi.LicenseStates}, times: period, patterns: map[string]string{"destination": cnxapi.CountryPattern}},
	cnxInvoices: {filters: []string{"status", "kind", "colour", "supplier_id", "number", "commitment_id", "from", "until", "q"},
		page: reflect.TypeFor[cnxapi.InvoicePage](), enums: map[string][]string{"status": cnxapi.InvoiceStatuses, "kind": cnxapi.InvoiceKinds,
			"colour": cnxapi.InvoiceColours}, days: period},
	cnxTaxCases: {filters: []string{"status", "export_lot_id", "order_id", "tax_period", "from", "until", "q"},
		page: reflect.TypeFor[cnxapi.TaxCasePage](), enums: map[string][]string{"status": cnxapi.TaxCaseStatuses}, times: period,
		patterns: map[string]string{"tax_period": cnxapi.TaxPeriodPattern}},
	cnxTaxOpenings: {filters: []string{"kind", "cutoff_at", "purchase_invoice_id", "case_id", "source_document", "q"},
		page: reflect.TypeFor[cnxapi.TaxOpeningPage](), enums: map[string][]string{"kind": cnxapi.OpeningKinds}, times: []string{"cutoff_at"}},
	// The documents of purchasing, quality and shipping (the pages 采购, 供应商交货, 检验与放行 and 出运; owner 2026-12-15).
	purDrafts: {filters: []string{"status", "supplier_id", "order_id", "q", "from", "until"}, page: reflect.TypeFor[purapi.DraftPage](),
		enums: map[string][]string{"status": purapi.DraftStatuses}, times: period},
	purCommitments: {filters: []string{"status", "supplier_id", "order_id", "draft_id", "number", "q", "from", "until"},
		page: reflect.TypeFor[purapi.CommitmentPage](), enums: map[string][]string{"status": purapi.CommitmentStatuses}, times: period},
	purDeliveries: {filters: []string{"status", "commitment_id", "supplier_id", "order_id", "number", "q", "from", "until"},
		flags: []string{"pending"}, page: reflect.TypeFor[purapi.DeliveryPage](), enums: map[string][]string{"status": purapi.DeliveryStatuses},
		times: period},
	qltInspections: {filters: []string{"status", "subject_kind", "subject_id", "subject_line_id", "supplier_id", "order_id", "number", "q",
		"from", "until"}, flags: []string{"nonconforming"}, page: reflect.TypeFor[qltapi.InspectionPage](),
		enums: map[string][]string{"status": qltapi.InspectionStatuses, "subject_kind": qltapi.SubjectKinds}, times: period},
	qltReleases: {filters: []string{"status", "subject_kind", "subject_id", "subject_line_id", "supplier_id", "order_id", "inspection_id", "q"},
		page:  reflect.TypeFor[qltapi.ReleasePage](),
		enums: map[string][]string{"status": qltapi.ReleaseStatuses, "subject_kind": qltapi.SubjectKinds}},
	qltSubjects: {filters: []string{"waiting", "supplier_id", "order_id"}, page: reflect.TypeFor[qltapi.SubjectPage](),
		enums: map[string][]string{"waiting": qltapi.WaitingFor}},
	fulShipments: {filters: []string{"status", "route", "order_id", "customer_id", "commitment_id", "delivery_id", "quality_release_id",
		"number", "q", "from", "until"}, flags: []string{"awaiting_release"}, page: reflect.TypeFor[fulapi.ShipmentPage](),
		enums: map[string][]string{"status": fulapi.ShipmentStatuses, "route": fulapi.ShipmentRoutes}, times: period},
	fulDocumentSets: {filters: []string{"status", "shipment_id", "order_id", "customer_id", "number", "q", "from", "until"},
		flags: []string{"awaiting_handover"}, page: reflect.TypeFor[fulapi.DocumentSetPage](), enums: map[string][]string{"status": fulapi.DocumentSetStatuses}, times: period},
	fulConsolidations: {filters: []string{"status", "customer_id", "order_id", "shipment_id", "q"}, flags: []string{"review_open"},
		page: reflect.TypeFor[fulapi.ConsolidationPage](), enums: map[string][]string{"status": fulapi.ConsolidationStatuses}},
	// What waits for an approval across orders, commitments, shipments and cost BOMs (the page 待我审批; owner 2026-12-22).
	trdAmendments: {filters: []string{"status", "order_id", "number"}, page: reflect.TypeFor[trdapi.AmendmentPage](),
		enums: map[string][]string{"status": trdapi.AmendmentStatuses}},
	purChanges: {filters: []string{"status", "commitment_id", "supplier_id", "order_id", "number"}, page: reflect.TypeFor[purapi.ChangePage](),
		enums: map[string][]string{"status": purapi.ChangeStatuses}},
	purDispositions: {filters: []string{"status", "commitment_id", "order_id"}, page: reflect.TypeFor[purapi.DispositionPage](),
		enums: map[string][]string{"status": purapi.DispositionStatuses}},
	// What an order change left to settle, and how far orders are allocated (the page 供需分配 and the workbench's queues;
	// owner 2026-12-22).
	purReviews: {filters: []string{"status", "cause", "order_id"}, page: reflect.TypeFor[purapi.AllocationReviewPage](),
		enums: map[string][]string{"status": purapi.AllocationReviewStatuses, "cause": purapi.AllocationReviewCauses}},
	fulReviews: {filters: []string{"status", "cause", "order_id"}, page: reflect.TypeFor[fulapi.ShipmentReviewPage](),
		enums: map[string][]string{"status": fulapi.ShipmentReviewStatuses, "cause": fulapi.ShipmentReviewCauses}},
	purCoverage: {repeated: "order_id", max: purapi.MaxCoverageOrders, page: reflect.TypeFor[purapi.OrderCoverage]()},
	fulReleases: {filters: []string{"status", "scope", "shipment_id", "order_id"}, flags: []string{"payment_blocked"},
		page:  reflect.TypeFor[fulapi.ReleasePage](),
		enums: map[string][]string{"status": fulapi.ReleaseStatuses, "scope": fulapi.ReleaseScopes}},
	cstSubstitutions: {filters: []string{"status", "bom_id"}, page: reflect.TypeFor[cstapi.SubstitutionPage](),
		enums: map[string][]string{"status": cstapi.SubstitutionStatuses}},
	// The credit and order result reads of the pages 客户信用 and 订单损益 (owner 2026-12-21, ui-reads-d).
	stlCustomerCredits: {filters: []string{"party_id", "limit_status", "q"}, flags: []string{"request_pending"},
		page: reflect.TypeFor[stlapi.CustomerCreditPage](), enums: map[string][]string{"limit_status": stlapi.LimitStatuses}},
	stlLimitRequests: {filters: []string{"party_id", "status", "from", "until", "q"}, page: reflect.TypeFor[stlapi.LimitRequestPage](),
		enums: map[string][]string{"status": stlapi.LimitRequestStatuses}, times: period},
	stlReservations: {filters: []string{"party_id", "order_id", "status", "from", "until", "q"}, page: reflect.TypeFor[stlapi.ReservationPage](),
		enums: map[string][]string{"status": stlapi.ReservationStatuses}, times: period},
	stlDecisions: {filters: []string{"party_id", "order_id", "status", "from", "until", "q"}, page: reflect.TypeFor[stlapi.DecisionPage](),
		enums: map[string][]string{"status": stlapi.DecisionStatuses}, times: period},
	stlOrderResults: {filters: []string{"order_id", "customer_id", "status", "from", "until", "q"}, flags: []string{"figures"},
		page: reflect.TypeFor[stlapi.OrderResultPage](), enums: map[string][]string{"status": stlapi.OrderResultStatuses}, times: period},
	stlGLExports: {filters: []string{"status", "from", "until", "q"}, page: reflect.TypeFor[stlapi.GLExportPage](),
		enums: map[string][]string{"status": stlapi.GLExportStatuses}, times: period},

	// The reads the web workbench still lacked (S7-06, second half; owner 2026-12-22).
	auditPath: {filters: auditFilters, page: reflect.TypeFor[auditPage](), enums: map[string][]string{"outcome": kernel.AuditOutcomes},
		times: period, several: []string{"outcome"}},
	companyAuditPath: {filters: auditFilters, page: reflect.TypeFor[companyAuditPage](), enums: map[string][]string{"outcome": kernel.AuditOutcomes},
		times: period, several: []string{"outcome"}},
	crmLeads: {filters: []string{"status", "owner_id", "q"}, page: reflect.TypeFor[crmapi.LeadPage](),
		enums: map[string][]string{"status": crmapi.LeadStatuses}},
	crmOpportunities: {filters: []string{"stage", "lead_id", "customer_id", "owner_id", "due_before", "q"}, page: reflect.TypeFor[crmapi.OpportunityPage](),
		enums: map[string][]string{"stage": crmapi.Stages}, days: []string{"due_before"}},
	crmFollowUps: {filters: []string{"lead_id", "opportunity_id"}, page: reflect.TypeFor[crmapi.FollowUpPage]()},
	evdSources: {filters: []string{"kind", "provider", "file_id", "q", "from", "until"}, page: reflect.TypeFor[evdapi.SourcePage](),
		enums: map[string][]string{"kind": evdapi.SourceKinds}, times: period},
	evdFiles: {filters: []string{"mime_type", "origin", "q", "from", "until"}, page: reflect.TypeFor[evdapi.FilePage](),
		enums: map[string][]string{"mime_type": evdapi.MimeTypes, "origin": evdapi.FileOrigins}, times: period},
	supLogisticsOffers: {filters: []string{"supplier_id", "status", "q"}, page: reflect.TypeFor[supapi.LogisticsOfferPage](),
		enums: map[string][]string{"status": supapi.LogisticsOfferStatuses}},
	cstMeasurements: {filters: []string{"status", "kind", "line_id", "q"}, page: reflect.TypeFor[cstapi.MeasurementPage](),
		enums: map[string][]string{"status": cstapi.MeasurementStatuses, "kind": cstapi.MeasurementKinds}},
	cstAttestations: {filters: []string{"source_id", "verdict"}, page: reflect.TypeFor[cstapi.AttestationPage](),
		enums: map[string][]string{"verdict": cstapi.AttestationVerdicts}},
	catProfiles: {filters: []string{"sku_id", "status", "q"}, page: reflect.TypeFor[catapi.DeclarationProfilePage](),
		enums: map[string][]string{"status": catapi.DeclarationProfileStatuses}},
	catMappings: {filters: []string{"party_id", "sku_id", "status", "q"}, page: reflect.TypeFor[catapi.ItemCodeMappingPage](),
		enums: map[string][]string{"status": catapi.ItemCodeMappingStatuses}},
	refScreeningLists: {filters: []string{"q"}, page: reflect.TypeFor[refapi.ListPage]()},
	refProgrammeLists: {filters: []string{"q"}, page: reflect.TypeFor[refapi.ProgrammeListPage]()},
	stkModule:         {unpaged: true, page: reflect.TypeFor[stkapi.SettingView]()},
	stkBalances: {filters: []string{"sku_id", "location_id", "batch_id", "custody_kind", "q"}, flags: []string{"available"},
		page: reflect.TypeFor[stkapi.BalancePage](), enums: map[string][]string{"custody_kind": stkapi.CustodyKinds}},
	stkReservations: {filters: []string{"status", "sku_id", "order_id", "q"}, page: reflect.TypeFor[stkapi.ReservationPage](),
		enums: map[string][]string{"status": stkapi.ReservationStatuses}},
	mfgModule: {unpaged: true, page: reflect.TypeFor[mfgapi.SettingView]()},
	mfgPlans: {filters: []string{"status", "order_id", "factory_id", "q"}, page: reflect.TypeFor[mfgapi.PlanPage](),
		enums: map[string][]string{"status": mfgapi.PlanStatuses}},
	stlOrderAccounts: {filters: []string{"party_id", "order_id", "status", "q"}, flags: []string{"open"},
		page: reflect.TypeFor[stlapi.OrderAccountPage](), enums: map[string][]string{"status": stlapi.OrderAccountStatuses}},
	stlPlanReviews: {filters: []string{"status", "order_id"}, page: reflect.TypeFor[stlapi.PaymentPlanReviewPage](),
		enums: map[string][]string{"status": stlapi.PaymentPlanReviewStatuses}},
	stlReceivableAging: {unpaged: true, filters: []string{"as_of", "counterparty_id"}, page: reflect.TypeFor[stlapi.AgingView](), times: []string{"as_of"}},
	stlPayableAging:    {unpaged: true, filters: []string{"as_of", "counterparty_id"}, page: reflect.TypeFor[stlapi.AgingView](), times: []string{"as_of"}},
	stlMarginSummary:   {unpaged: true, filters: []string{"from", "until", "customer_id"}, page: reflect.TypeFor[stlapi.MarginSummary](), times: period},
	aiDelegations: {filters: []string{"task_id", "agent_id", "initiator_id", "state"}, page: reflect.TypeFor[policy.DelegationPage](),
		enums: map[string][]string{"state": policy.DelegationStates}},
	aiGrants: {filters: []string{"delegation_id", "task_id", "state"}, page: reflect.TypeFor[approvalgrant.GrantPage](),
		enums: map[string][]string{"state": approvalgrant.GrantStates}},
	aiProposals: {filters: []string{"task_id", "delegation_id", "status", "command"}, page: reflect.TypeFor[proposal.Page](),
		enums: map[string][]string{"status": proposal.Statuses}},
	aiAgents:       {unpaged: true, page: reflect.TypeFor[ai.Agents]()},
	aiBudgets:      {repeated: "task_id", max: ai.MaxBudgetTasks, page: reflect.TypeFor[taskBudgets]()},
	aiCapabilities: {unpaged: true, page: reflect.TypeFor[ai.Capabilities]()},
	aiServed:       {flags: []string{"newest"}, page: reflect.TypeFor[executionevidence.ServedPage]()},
	authAccounts: {filters: []string{"kind", "active", "role", "q"}, page: reflect.TypeFor[accounts.Page](),
		enums: map[string][]string{"kind": accounts.Kinds, "active": accounts.Activity}},
	authRoles:      {unpaged: true, page: reflect.TypeFor[accounts.Roles]()},
	msgDeadLetters: {filters: []string{"source", "type"}, flags: []string{"replayed"}, page: reflect.TypeFor[messaging.LetterPage]()},
	// Bank statements (S8-03).
	stlBankStatements: {filters: []string{"bank_account_id", "state", "gap", "from", "until", "q"}, page: reflect.TypeFor[stlapi.BankStatementPage](),
		enums: map[string][]string{"state": stlapi.BankStatementStates, "gap": {stlapi.BankGapFound}}, days: []string{"from", "until"}},
	stlBankLines: {filters: []string{"bank_account_id", "statement_id", "state", "direction", "from", "until", "q"},
		page: reflect.TypeFor[stlapi.BankLinePage](), enums: map[string][]string{"state": stlapi.BankLineStates, "direction": stlapi.FundDirections},
		days: []string{"from", "until"}},
	stlBankReconciliation: {unpaged: true, filters: []string{"bank_account_id", "from", "until"}, page: reflect.TypeFor[stlapi.BankReconciliationView](),
		days: []string{"from", "until"}},
	// Export credit insurance and forward exchange contracts (S8-01).
	stlPolicies: {filters: []string{"state", "ending_before", "q"}, page: reflect.TypeFor[stlapi.InsurancePolicyPage](),
		enums: map[string][]string{"state": stlapi.InsuranceStates}, times: []string{"ending_before"}},
	stlBuyerLimits: {filters: []string{"policy_id", "party_id", "state", "ending_before", "q"}, page: reflect.TypeFor[stlapi.BuyerLimitPage](),
		enums: map[string][]string{"state": stlapi.InsuranceStates}, times: []string{"ending_before"}},
	stlDeclarations: {filters: []string{"state", "party_id", "order_id", "due_before", "q"}, page: reflect.TypeFor[stlapi.DeclarationPage](),
		enums: map[string][]string{"state": stlapi.DeclarationStates}, days: []string{"due_before"}},
	stlForwards: {filters: []string{"state", "bank_account_id", "sold_currency", "deliver_before", "q"}, page: reflect.TypeFor[stlapi.FXForwardPage](),
		enums: map[string][]string{"state": stlapi.ForwardStates}, days: []string{"deliver_before"}, patterns: map[string]string{"sold_currency": "^[A-Z]{3}$"}},
	stlLetters: {filters: []string{"status", "customer_id", "order_id", "amendment", "expires_before", "latest_shipment_before", "q"},
		flags: []string{"waiting"}, page: reflect.TypeFor[stlapi.LetterPage](),
		enums: map[string][]string{"status": stlapi.LetterStatuses, "amendment": stlapi.LetterAmendments},
		days:  []string{"expires_before", "latest_shipment_before"}},
	stlPresentations: {filters: []string{"status", "order_id", "shipment_id", "letter_of_credit_id", "last_day_before", "discrepancy", "q"},
		page: reflect.TypeFor[stlapi.PresentationPage](), enums: map[string][]string{"status": stlapi.PresentationStatuses,
			"discrepancy": {stlapi.DiscrepancyFilterOpen}}, days: []string{"last_day_before"}},
	// Intercompany (S8-02).
	icoCounterparts: {filters: []string{"state"}, page: reflect.TypeFor[icoapi.CounterpartPage](),
		enums: map[string][]string{"state": icoapi.RegistrationStates}},
	icoAgreements: {filters: []string{"state", "counterpart_company_id", "side", "q"}, flags: []string{"to_sign"}, page: reflect.TypeFor[icoapi.AgreementPage](),
		enums: map[string][]string{"state": icoapi.AgreementStates, "side": {icoapi.SideSells, icoapi.SideBuys}}},
	icoOrders: {filters: []string{"state", "counterpart_company_id", "side", "agreement_id", "order_id", "q"}, flags: []string{"to_answer", "to_bind", "deviating"},
		page:  reflect.TypeFor[icoapi.InternalOrderPage](),
		enums: map[string][]string{"state": icoapi.OrderStates, "side": {icoapi.SideSells, icoapi.SideBuys}}},
	icoSettlements: {filters: []string{"state", "counterpart_company_id"}, flags: []string{"unaccepted"}, page: reflect.TypeFor[icoapi.SettlementPage](),
		enums: map[string][]string{"state": icoapi.SettlementStates}},
	icoMessages: {filters: []string{"state", "kind", "direction", "counterpart_company_id", "object_id"}, page: reflect.TypeFor[icoapi.MessagePage](),
		enums: map[string][]string{"state": icoapi.MessageStates, "kind": icoapi.MessageKinds, "direction": icoapi.MessageDirections}},
	icoGroupMargins: {filters: []string{"counterpart_company_id", "from", "until"}, page: reflect.TypeFor[icoapi.GroupMarginPage](), times: period},
}

// period are the filters that bound a period, and duePeriod those that bound the due instant of an installment;
// currencyFilter is the form of a filter by currency.
var (
	period         = []string{"from", "until"}
	duePeriod      = []string{"due_from", "due_until"}
	currencyFilter = map[string]string{"currency": "^[A-Z]{3}$"}
)

// params is listParams for the route at path, flags included.
func (l listRoute) params(r *http.Request) (map[string]string, int, error) {
	if q := r.URL.Query(); l.unpaged {
		for _, k := range []string{"after", "limit"} {
			if q.Has(k) {
				return nil, 0, kernel.Reject(kernel.CodeSchemaInvalid, "/"+k, "unknown query parameter")
			}
		}
	}
	return listParams(r, l.several, append(append([]string{}, l.filters...), l.flags...)...)
}

// listOf answers the list read at path: ask makes the context's query of the route's parameters — a flag is "true" or
// empty, any other value of it is refused here — and list asks the context.
func listOf[Q, P any](s *server, path string, ask func(p map[string]string, limit int) Q, list func(context.Context, Q) (P, error)) http.Handler {
	route := listRoutes[path]
	return s.authenticated(func(w http.ResponseWriter, r *http.Request) {
		p, limit, err := route.params(r)
		for _, f := range route.flags {
			if err == nil {
				_, err = flag(p, f)
			}
		}
		if err == nil {
			var page P
			if page, err = list(r.Context(), ask(p, limit)); err == nil {
				writeJSON(w, http.StatusOK, okView(page))
				return
			}
		}
		s.fail(w, r, err)
	})
}

// one answers the read at path that takes no parameter.
func one[P any](s *server, path string, get func(context.Context) (P, error)) http.Handler {
	return listOf(s, path, func(map[string]string, int) struct{} { return struct{}{} },
		func(ctx context.Context, _ struct{}) (P, error) { return get(ctx) })
}

func (s *server) listRfqs(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/inq/rfqs"].params(r)
	if err == nil {
		var page inqapi.RfqPage
		if page, err = s.cfg.INQ.ListRfqs(r.Context(), inqapi.RfqQuery{Status: p["status"], CustomerID: p["customer_id"],
			OpportunityID: p["opportunity_id"], Number: p["number"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listQuotes(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/trd/quotes"].params(r)
	var awaiting, expired, decision bool
	if err == nil {
		awaiting, err = flag(p, "awaiting_response")
	}
	if err == nil {
		expired, err = flag(p, "active_expired")
	}
	if err == nil {
		decision, err = flag(p, "awaiting_decision")
	}
	if err == nil {
		var page trdapi.QuotePage
		if page, err = s.cfg.TRD.ListQuotes(r.Context(), trdapi.QuoteListQuery{Status: p["status"], CustomerID: p["customer_id"],
			RfqID: p["rfq_id"], QuoteNumber: p["quote_number"], AwaitingResponse: awaiting, ActiveExpired: expired, AwaitingDecision: decision, After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// The lists of order amendments and material substitutions (the page 待我审批, owner 2026-12-22).
const (
	trdAmendments    = "/api/brant/v1/trd/order_amendments"
	cstSubstitutions = "/api/brant/v1/cst/cost_bom_substitutions"
)

func (s *server) listAmendments(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[trdAmendments].params(r)
	if err == nil {
		var page trdapi.AmendmentPage
		if page, err = s.cfg.TRD.ListAmendments(r.Context(), trdapi.AmendmentListQuery{Status: p["status"], OrderID: p["order_id"],
			Number: p["number"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listSubstitutions(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[cstSubstitutions].params(r)
	if err == nil {
		var page cstapi.SubstitutionPage
		if page, err = s.cfg.CST.ListSubstitutions(r.Context(), cstapi.SubstitutionListQuery{Status: p["status"], BomID: p["bom_id"],
			After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listResponses(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/trd/customer_responses"].params(r)
	var unverified bool
	if err == nil {
		unverified, err = flag(p, "unverified")
	}
	if err == nil {
		var page trdapi.ResponsePage
		if page, err = s.cfg.TRD.ListResponses(r.Context(), trdapi.ResponseListQuery{QuoteID: p["quote_id"], Classification: p["classification"],
			Unverified: unverified, After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// repeatedParam reads the query of a read that takes one parameter, name, once per value and nothing else;
// the context bounds how many and what they are. As in listParams, a query string that does not parse is
// refused: a value that was dropped would be missing from the answer without a word.
func repeatedParam(r *http.Request, name string) ([]string, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/", "query string does not parse")
	}
	for k := range q {
		if k != name {
			return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/"+k, "unknown query parameter")
		}
	}
	return q[name], nil
}

// The reads that say what the IDs a page shows are called: the names of parties, contacts, SKUs and styles, and the
// numbers of documents (S7-06, unit NAMES).
const (
	ptyNames   = "/api/brant/v1/pty/names"
	catNames   = "/api/brant/v1/cat/names"
	polNumbers = "/api/brant/v1/pol/document_numbers"
)

const trdCoverage = "/api/brant/v1/trd/rfq_coverage"

// askedFor answers the read at path of the objects its repeated parameter names, once per object of the page a
// workbench shows: read asks the context, which bounds how many and what they are.
func askedFor[V any](s *server, path string, read func(ctx context.Context, asked []string) (V, error)) http.Handler {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request) {
		asked, err := repeatedParam(r, listRoutes[path].repeated)
		if err == nil {
			var v V
			if v, err = read(r.Context(), asked); err == nil {
				writeJSON(w, http.StatusOK, okView(v))
				return
			}
		}
		s.fail(w, r, err)
	})
}

func (s *server) listOrders(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/trd/orders"].params(r)
	var open bool
	if err == nil {
		open, err = flag(p, "open_review")
	}
	if err == nil {
		var page trdapi.OrderPage
		if page, err = s.cfg.TRD.ListOrders(r.Context(), trdapi.OrderListQuery{Status: p["status"], QuoteID: p["quote_id"], CustomerID: p["customer_id"], OrderNumber: p["order_number"],
			OldNumber:  p["old_number"],
			OpenReview: open, After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listTasks(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/tsk/tasks"].params(r)
	if err == nil {
		var page tskapi.TaskPage
		if page, err = s.cfg.TSK.ListTasks(r.Context(), tskapi.TaskQuery{Lifecycle: p["lifecycle"], ControlMode: p["control_mode"],
			RfqID: p["rfq_id"], QuoteID: p["quote_id"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listParties(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/pty/parties"].params(r)
	if err == nil {
		var page ptyapi.PartyPage
		if page, err = s.cfg.PTY.ListParties(r.Context(), ptyapi.PartyQuery{Status: p["status"], Role: p["role"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listContacts(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/pty/contacts"].params(r)
	if err == nil {
		var page ptyapi.ContactPage
		if page, err = s.cfg.PTY.ListContacts(r.Context(), ptyapi.ContactQuery{PartyID: p["party_id"], Status: p["status"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listSkus(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/cat/skus"].params(r)
	if err == nil {
		var page catapi.SkuPage
		if page, err = s.cfg.CAT.ListSkus(r.Context(), catapi.SkuQuery{Status: p["status"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listSupplierRfqs(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/sup/supplier_rfqs"].params(r)
	if err == nil {
		var page supapi.SupplierRfqPage
		if page, err = s.cfg.SUP.ListSupplierRfqs(r.Context(), supapi.SupplierRfqQuery{RfqID: p["rfq_id"], SupplierID: p["supplier_id"], Status: p["status"], Number: p["number"],
			After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listSupplierOffers(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/sup/supplier_offers"].params(r)
	if err == nil {
		var page supapi.OfferPage
		if page, err = s.cfg.SUP.ListOffers(r.Context(), supapi.OfferQuery{RfqID: p["rfq_id"], SupplierID: p["supplier_id"], Status: p["status"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listPurchaseTerms(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/sup/purchase_terms"].params(r)
	if err == nil {
		var page supapi.PurchaseTermsPage
		if page, err = s.cfg.SUP.ListPurchaseTerms(r.Context(), supapi.PurchaseTermsQuery{SupplierID: p["supplier_id"], Status: p["status"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listItems(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/cat/items"].params(r)
	if err == nil {
		var page catapi.ItemPage
		if page, err = s.cfg.CAT.ListItems(r.Context(), catapi.ItemQuery{Status: p["status"], DocumentProfile: p["document_profile"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listSampleApprovals(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/cat/sample_approvals"].params(r)
	if err == nil {
		var page catapi.SampleApprovalPage
		if page, err = s.cfg.CAT.ListSampleApprovals(r.Context(), catapi.SampleApprovalQuery{SkuID: p["sku_id"], Status: p["status"], Stage: p["stage"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listCostingContexts(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/cst/costing_contexts"].params(r)
	if err == nil {
		var page cstapi.ContextPage
		if page, err = s.cfg.CST.ListContexts(r.Context(), cstapi.ContextListQuery{RfqID: p["rfq_id"], Status: p["status"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listCostScenarios(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/cst/cost_scenarios"].params(r)
	if err == nil {
		var page cstapi.ScenarioPage
		if page, err = s.cfg.CST.ListScenarios(r.Context(), cstapi.ScenarioListQuery{ContextID: p["context_id"], RfqID: p["rfq_id"], Status: p["status"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listCostSnapshots(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/cst/cost_snapshots"].params(r)
	if err == nil {
		var page cstapi.SnapshotPage
		if page, err = s.cfg.CST.ListSnapshots(r.Context(), cstapi.SnapshotListQuery{RfqID: p["rfq_id"], ScenarioID: p["scenario_id"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listCostBOMs(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes["/api/brant/v1/cst/cost_boms"].params(r)
	if err == nil {
		var page cstapi.CostBOMPage
		if page, err = s.cfg.CST.ListCostBOMs(r.Context(), cstapi.CostBOMListQuery{Status: p["status"], ItemID: p["item_id"], SkuID: p["sku_id"],
			DocumentProfile: p["document_profile"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
