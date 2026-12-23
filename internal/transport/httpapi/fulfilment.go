package httpapi

import (
	"net/http"
	"strconv"

	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// FUL is what the transport needs from the fulfilment context.
type FUL interface {
	fulapi.Commands
	fulapi.Queries
	fulapi.ListQueries
	fulapi.ReleaseCommands
	fulapi.ReleaseQueries
	fulapi.Reconciler
	fulapi.Auditor
	fulapi.MilestoneCommands
	fulapi.MilestoneQueries
	fulapi.ExportLotCommands
	fulapi.ExportLotQueries
	// S5-08: bookings and the shipment document set.
	fulapi.BookingCommands
	fulapi.BookingQueries
	fulapi.DocumentCommands
	fulapi.DocumentQueries
	// S5-16: the CIF/CIP insurance policy record.
	fulapi.InsuranceCommands
	fulapi.InsuranceQueries
	// S5-09b: shipment reviews after an order change.
	fulapi.ReviewCommands
	fulapi.ReviewQueries
	// S7-05: container consolidations.
	fulapi.ConsolidationCommands
	fulapi.ConsolidationQueries
}

func fulCommands(c FUL) *commandSet {
	// FUL's commands name their objects (shipment_id, plan_id, export_lot_id), so no member is
	// renamed to id; the members follow the reflective mapping (S3-D149).
	return &commandSet{bc: "ful", contract: fulapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			fulapi.CommandPrepareShipment:       reflected("", "", receiptOf[fulapi.Receipt](c.PrepareShipment)),
			fulapi.CommandPlanPacking:           reflected("", "", receiptOf[fulapi.Receipt](c.PlanPacking)),
			fulapi.CommandRecordPacking:         reflected("", "", receiptOf[fulapi.Receipt](c.RecordPacking)),
			fulapi.CommandCancelShipment:        reflected("", "", receiptOf[fulapi.Receipt](c.CancelShipment)),
			fulapi.CommandConfirmShipment:       reflected("", "", receiptOf[fulapi.Receipt](c.ConfirmShipment)),
			fulapi.CommandPlanMilestones:        reflected("", "", c.PlanMilestones),
			fulapi.CommandRecordMilestoneActual: reflected("", "", c.RecordMilestoneActual),
			fulapi.CommandRegisterExportLot:     reflected("", "", c.RegisterExportLot),
			fulapi.CommandEvaluateRelease:       reflected("", "", receiptOf[fulapi.Receipt](c.EvaluateRelease)),
			fulapi.CommandGrantReleaseException: reflected("", "", receiptOf[fulapi.Receipt](c.GrantReleaseException)),
			fulapi.CommandRecordDocumentRelease: reflected("", "", receiptOf[fulapi.Receipt](c.RecordDocumentRelease)),
			// S5-08
			fulapi.CommandRecordBooking:                reflected("", "", c.RecordBooking),
			fulapi.CommandPrepareShipmentDocument:      reflected("", "", receiptOf[fulapi.Receipt](c.PrepareShipmentDocument)),
			fulapi.CommandIssueShipmentDocuments:       reflected("", "", receiptOf[fulapi.Receipt](c.IssueShipmentDocuments)),
			fulapi.CommandRecordSignedShipmentDocument: reflected("", "", c.RecordSignedShipmentDocument),
			// S5-16
			fulapi.CommandRecordInsurance: reflected("", "", receiptOf[fulapi.Receipt](c.RecordInsurance)),
			// S5-09b: a review names its object review_id; shipment_review.open is the Inbox consumer's
			// and is not routed.
			fulapi.CommandSettleShipmentReview: reflected("", "", c.SettleShipmentReview),
			// S7-05
			fulapi.CommandPlanConsolidation:         reflected("", "", c.PlanConsolidation),
			fulapi.CommandRecordConsolidationLoaded: reflected("", "", c.RecordConsolidationLoaded),
			fulapi.CommandCancelConsolidation:       reflected("", "", c.CancelConsolidation),
			fulapi.CommandSettleConsolidationReview: reflected("", "", c.SettleConsolidationReview),
		}}
}

// fulShipments is the list of the page 出运 (owner 2026-12-15): shipments, a page at a time.
const fulShipments = "/api/brant/v1/ful/shipments"

// fulDocumentSets is the list of the page 出运单证 (owner 2026-12-22): shipment document sets, a page at a time.
const fulDocumentSets = "/api/brant/v1/ful/document_sets"

// fulReleases is the list of commercial releases across shipments (the page 待我审批, owner 2026-12-22).
const fulReleases = "/api/brant/v1/ful/commercial_releases"

// The milestone plan of one object and the export lots of one shipment: what the pages 销售订单 and 出运 look up before
// they plan an object or register a lot (owner 2026-12-22).
const (
	fulOrderPlan    = "/api/brant/v1/ful/orders/{id}/milestone_plan"
	fulShipmentPlan = fulShipments + "/{id}/milestone_plan"
	fulShipmentLots = fulShipments + "/{id}/export_lots"
)

// The shipment reviews after an order change: across orders (the workbench's queue 出运复核, owner 2026-12-22), by ID
// and of one sales order.
const (
	fulReviews      = "/api/brant/v1/ful/shipment_reviews"
	fulReview       = fulReviews + "/{id}"
	fulOrderReviews = "/api/brant/v1/ful/orders/{id}/shipment_reviews"
)

// fulConsolidations is the list of the container consolidations (S7-05), and fulConsolidation one of them.
const (
	fulConsolidations = "/api/brant/v1/ful/container_consolidations"
	fulConsolidation  = fulConsolidations + "/{id}"
)

// fulReads are FUL's read routes in the OpenAPI document.
var fulReads = []readRoute{
	{fulShipments, "ful.shipment.list", "ful",
		"A page of the shipments the caller sees, most recently prepared first (a shipment that is packed, confirmed or cancelled keeps its place), each with its formal number (absent for one prepared before shipments were numbered), document profile, status, route, the sales order and revision it binds, its customer, the number of its lines, how far it is packed (packing: none, planned or actual), the status of its commercial release for the goods and for the documents (shipment_release and documents_release: blocked, granted or consumed, absent for one that was never evaluated), who prepared it and when, and when it was confirmed or cancelled; awaiting_release keeps those that wait to leave: prepared, and their shipment release not granted; order_id and customer_id keep the shipments of one sales order or customer, commitment_id, delivery_id and quality_release_id those with a line that draws on that purchase commitment, supplier delivery or quality release, number the one that has this number, q those whose ID or number contains the text; from (included) and until (not included) are UTC timestamps that bound the preparation (?status=, ?route=, ?order_id=, ?customer_id=, ?commitment_id=, ?delivery_id=, ?quality_release_id=, ?number=, ?q=, ?from=, ?until=, ?awaiting_release=true, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/ful/shipments/{id}", "ful.shipment.get", "ful",
		"A shipment: the order revision it binds, its lines with their supplier delivery lines and quality releases, the parties its confirmation screens, its current packing plan and actual packing, and its confirmation with every guard's answer or its cancellation; consolidation is the container consolidation it is in now, with its status and whether a review of it is open (absent for a shipment in none). Once the shipment is confirmed, carton_measurements states each package of an actual packing with a carton specification as CST's measurement.record_verified takes a package: length, width and height in metres and net and gross weight of one carton in kilograms, exact, with packed_carton, the reference the measured package carries, and what one carton holds (absent before the confirmation, without a carton specification, or when a dimension has more than 4 decimals in centimetres)", []string{"id"}, false},
	{"/api/brant/v1/ful/orders/{id}/fulfilment", "ful.order_fulfilment.get", "ful",
		"An order's fulfilment: its lines at the current revision with what confirmed shipments shipped of each over every revision, what remains and what prepared shipments plan, and its shipments (those outside the caller's data scope without their IDs)", []string{"id"}, false},
	{"/api/brant/v1/ful/milestone_plans/{id}", "ful.milestone_plan.get", "ful",
		"A milestone plan: the order or shipment it follows, the nodes of its current revision with the latest supplier claim, internal verification and accepted fact of each and whether it is overdue now, and every actual in the order recorded", []string{"id"}, false},
	{"/api/brant/v1/ful/export_lots/{id}", "ful.export_lot.get", "ful",
		"An export lot (ExportLotRef v1): the shipment and order it is of, its lines with quantities and amounts at the order's prices, its totals, and how it stands against its shipment now (awaiting_confirmation, matched or review_required with the differences)", []string{"id"}, false},
	{fulOrderPlan, "ful.milestone_plan.order", "ful",
		"The milestone plan that follows a sales order the caller reads (an order has one at most): the plan as its read by ID shows it, absent when there is none; restricted says that one follows the order and is outside the caller's data scope", []string{"id"}, false},
	{fulShipmentPlan, "ful.milestone_plan.shipment", "ful",
		"The milestone plan that follows a shipment the caller sees (a shipment has one at most): the plan as its read by ID shows it, absent when there is none; restricted says that one follows the shipment and is outside the caller's data scope", []string{"id"}, false},
	{fulShipmentLots, "ful.export_lot.list", "ful",
		"The export lots of a shipment the caller sees, by lot ID, each as its read by ID shows it; held_outside_scope names the shipment's lines that lots outside the caller's data scope hold (a shipment line goes into one lot)", []string{"id"}, false},
	{fulReleases, "ful.commercial_release.page", "ful",
		"A page of the commercial releases of the shipments the caller sees, most recently opened first (a release that is evaluated again, granted or consumed keeps its place), each with its shipment's number, status and customer, its scope and status, who evaluated it last and when, the first unmet guard, code and reason of that evaluation when it blocked, and its gates: how every guard answered, in the order they are judged (passed, refused with its code and reason, or not_asked because it does not apply; absent for an evaluation recorded before they were kept). payment_blocked keeps the blocked releases whose latest evaluation found the payment condition the first unmet guard, those commercial_release.grant_exception may be about, and payment is then what STL answered: the reason, the first unpaid stage and its shortfall in minor units (the exception judges it anew). caller_involved: the caller recorded an evaluation of the release, so the exception is someone else's (?status=, ?scope=, ?shipment_id=, ?order_id=, ?payment_blocked=true, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/ful/commercial_releases/{id}", "ful.commercial_release.get", "ful",
		"A commercial release of a shipment and scope (shipment or documents): its state, every evaluation with its outcome, the first unmet guard and code when blocked, its gates — how every guard answered, in the order they are judged: passed, refused with its code and reason, or not_asked because it does not apply (absent for an evaluation recorded before they were kept) —, the evidence of each guard's answer, its SHA-256 and what each guard bound (trade compliance check, licence allocation, screenings, supplier delivery lines, quality releases, payment condition, order), the payment-condition exceptions, and what consumed it", []string{"id"}, false},
	{"/api/brant/v1/ful/shipments/{id}/commercial_releases", "ful.commercial_release.list", "ful",
		"The commercial releases of a shipment, shipment scope first", []string{"id"}, false},
	{"/api/brant/v1/ful/shipments/{id}/bookings", "ful.booking.get", "ful",
		"A shipment's booking: the current version and every version with the forwarder's or carrier's service role, booking number, vessel and voyage, ETD, cut-off, containers, ports, evidence and the reason of a correction", []string{"id"}, false},
	{fulDocumentSets, "ful.shipment_document_set.list", "ful",
		"A page of the shipment document sets the caller sees, most recently created first (a set keeps its place): a set is seen by whoever sees its shipment, and by its owner. Each with its status (draft while a document of it has a draft version, issued when none has), its shipment with number and status, the sales order and revision, the customer, the draft and issued version of each document (commercial invoice, packing list, bill of lading, certificate of origin, insurance policy) with its number, the status of its shipment's documents release (documents_release: blocked, granted or consumed, absent when it was never evaluated), how many times it was issued, and who created it and when; it does not state the reconciliation, which the read by ID judges. awaiting_handover keeps the sets whose bill of lading waits to be handed over: it is issued, the shipment is not cancelled and the documents release is not consumed. shipment_id keeps the set of one shipment (one at most), number the sets with a document of exactly that number in any version, q those whose ID, shipment, shipment number or a document's number contains the text, from and until bound the creation", nil, false},
	{"/api/brant/v1/ful/document_sets/{id}", "ful.shipment_document_set.get", "ful",
		"A shipment document set, seen by whoever sees its shipment and by its owner: its status, its shipment's number, status and customer, every version of its commercial invoice, packing list, bill of lading and certificate of origin records with state, number, POL revisions, sources, renditions, commit evidence and signed copies, its issues with the differences they accepted, and the item-by-item reconciliation now (differences with their paths)", []string{"id"}, false},
	{"/api/brant/v1/ful/document_sets/{id}/documents/{kind}/versions/{version}/{language}", "ful.shipment_document.get", "ful",
		"One language of a rendered commercial invoice or packing list version with its bytes in Base64, verified against the stored SHA-256 on every read", []string{"id", "kind", "version", "language"}, false},
	{"/api/brant/v1/ful/document_sets/{id}/insurance", "ful.insurance.get", "ful",
		"A document set's insurance: the Incoterm of the commercial invoice it stands on and whether that needs a policy (CIF, CIP), the current policy record and FUL-INV-005 applied to it now (invoice total, percentage, amount required HALF_UP, amount insured, sufficient), and every version with insurer, policy number, clauses, amounts, file, the cover and the premium's comparison with the costing's insurance component (equal, different, not_comparable, no_component, unavailable) found when it was recorded", []string{"id"}, false},
	{fulReviews, "ful.shipment_review.page", "ful",
		"A page of the shipment reviews of the sales orders the caller reads, most recently opened first (a review that is settled or superseded keeps its place), each with the order and the revision it follows, what happened to the order (cause), its status (open while it waits for shipment_review.settle), the number of its items, the role that settles it, when it was opened, who settled it and when, and the review of a later order change that superseded it; order_id keeps the reviews of one order (?status=, ?cause=, ?order_id=, ?after=, ?limit=)", nil, false},
	{fulReview, "ful.shipment_review.get", "ful",
		"A shipment review after an order change: the order revision, change and TRD event it follows, its state (open, settled or superseded) and responsible role, every item — a prepared shipment that can no longer be confirmed with its lines set against the amended revision, its current packing plan and actual packing, booking and draft documents, a granted release nothing can consume — with what FUL knew of it then, and each item's disposition with the replacement shipment and counterpart it names; the caller's access to the order is re-checked", []string{"id"}, false},
	{fulOrderReviews, "ful.shipment_review.list", "ful",
		"The shipment reviews of a sales order, by order version", []string{"id"}, false},
	{fulConsolidations, "ful.container_consolidation.list", "ful",
		"A page of the container consolidations the caller sees, most recently planned first (one that is planned again, loaded or cancelled keeps its place): a consolidation is seen by whoever sees every shipment that is or was in it. Each with its status (planned, loaded or cancelled), customer, document profile and container type, the container and seal number once it was loaded, the number of its shipments and their sales orders, whether a review of it is open, who planned it and when, and when it was loaded or cancelled; order_id and shipment_id keep those that hold — or, once cancelled, held — a shipment of that sales order, or that shipment, review_open those consolidation.settle_review or a new plan waits for, q those whose ID, container or seal number contains the text (?status=, ?customer_id=, ?order_id=, ?shipment_id=, ?review_open=true, ?q=, ?after=, ?limit=)", nil, false},
	{fulConsolidation, "ful.container_consolidation.get", "ful",
		"A container consolidation, seen by whoever sees every shipment that is or was in it: its status, customer, document profile, container type and the capacity of the container specification it was planned with; its shipments with number, status, the order revision each binds, its booking and its volume, weights, cartons and pieces — by the current packing, and once loaded by what was measured then, which does not change; their totals and how much of the volume and the payload they take in percent (absent while a shipment's packing leaves out a weight or a volume); its loading with container and seal number and evidence; every review with the shipment, the cause and the order revision it is about and how it was settled; and who planned, changed, loaded and cancelled it and when", []string{"id"}, false},
}

// fulRoutes registers FUL's reads.
func (s *server) fulRoutes(mux routeMux) {
	mux.Handle("GET "+fulShipments, listOf(s, fulShipments, func(p map[string]string, limit int) fulapi.ShipmentListQuery {
		return fulapi.ShipmentListQuery{Status: p["status"], Route: p["route"], OrderID: p["order_id"], CustomerID: p["customer_id"],
			CommitmentID: p["commitment_id"], DeliveryID: p["delivery_id"], QualityReleaseID: p["quality_release_id"], Number: p["number"],
			Search: p["q"], From: p["from"], Until: p["until"], AwaitingRelease: p["awaiting_release"] != "", After: p["after"], Limit: limit}
	}, s.cfg.FUL.ListShipments))
	mux.Handle("GET /api/brant/v1/ful/shipments/{id}", s.authenticated(read(s, s.cfg.FUL.GetShipment, okView[fulapi.ShipmentView])))
	mux.Handle("GET /api/brant/v1/ful/orders/{id}/fulfilment", s.authenticated(read(s, s.cfg.FUL.GetFulfilment, okView[fulapi.FulfilmentView])))
	mux.Handle("GET /api/brant/v1/ful/milestone_plans/{id}", s.authenticated(read(s, s.cfg.FUL.GetMilestonePlan, okView[fulapi.MilestonePlanView])))
	mux.Handle("GET /api/brant/v1/ful/export_lots/{id}", s.authenticated(read(s, s.cfg.FUL.GetExportLot, okView[fulapi.ExportLotView])))
	mux.Handle("GET "+fulOrderPlan, s.authenticated(read(s, s.cfg.FUL.OrderMilestonePlan, okView[fulapi.SubjectPlanView])))
	mux.Handle("GET "+fulShipmentPlan, s.authenticated(read(s, s.cfg.FUL.ShipmentMilestonePlan, okView[fulapi.SubjectPlanView])))
	mux.Handle("GET "+fulShipmentLots, s.authenticated(read(s, s.cfg.FUL.ListShipmentExportLots, okView[fulapi.ShipmentExportLots])))
	mux.Handle("GET "+fulReleases, s.authenticated(s.listReleases))
	mux.Handle("GET /api/brant/v1/ful/commercial_releases/{id}", s.authenticated(read(s, s.cfg.FUL.GetRelease, okView[fulapi.ReleaseView])))
	mux.Handle("GET /api/brant/v1/ful/shipments/{id}/commercial_releases", s.authenticated(read(s, s.cfg.FUL.ShipmentReleases,
		okView[fulapi.ShipmentReleases])))
	mux.Handle("GET /api/brant/v1/ful/shipments/{id}/bookings", s.authenticated(read(s, s.cfg.FUL.GetBookings, okView[fulapi.ShipmentBookingsView])))
	mux.Handle("GET "+fulDocumentSets, listOf(s, fulDocumentSets, func(p map[string]string, limit int) fulapi.DocumentSetListQuery {
		return fulapi.DocumentSetListQuery{Status: p["status"], ShipmentID: p["shipment_id"], OrderID: p["order_id"], CustomerID: p["customer_id"],
			Number: p["number"], Search: p["q"], From: p["from"], Until: p["until"], AwaitingHandover: p["awaiting_handover"] != "",
			After: p["after"], Limit: limit}
	}, s.cfg.FUL.ListDocumentSets))
	mux.Handle("GET /api/brant/v1/ful/document_sets/{id}", s.authenticated(read(s, s.cfg.FUL.GetDocumentSet, okView[fulapi.DocumentSetView])))
	mux.Handle("GET /api/brant/v1/ful/document_sets/{id}/documents/{kind}/versions/{version}/{language}", s.authenticated(s.shipmentDocument))
	mux.Handle("GET /api/brant/v1/ful/document_sets/{id}/insurance", s.authenticated(read(s, s.cfg.FUL.GetInsurance, okView[fulapi.InsuranceView])))
	mux.Handle("GET "+fulReviews, s.authenticated(s.listShipmentReviews))
	mux.Handle("GET "+fulReview, s.authenticated(read(s, s.cfg.FUL.GetShipmentReview, okView[fulapi.ShipmentReviewView])))
	mux.Handle("GET "+fulOrderReviews, s.authenticated(read(s, s.cfg.FUL.ListShipmentReviews, okView[fulapi.OrderShipmentReviews])))
	mux.Handle("GET "+fulConsolidations, s.authenticated(s.listConsolidations))
	mux.Handle("GET "+fulConsolidation, s.authenticated(read(s, s.cfg.FUL.GetConsolidation, okView[fulapi.ConsolidationView])))
}

// shipmentDocument answers GET /api/brant/v1/ful/document_sets/<id>/documents/<kind>/versions/<version>/<language>:
// one language of a rendered version with its bytes (Base64), verified on every read.
func (s *server) shipmentDocument(w http.ResponseWriter, r *http.Request) {
	version, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || version < 1 {
		s.fail(w, r, kernel.Reject(kernel.CodeSchemaInvalid, "/version", "positive integer"))
		return
	}
	v, err := s.cfg.FUL.GetShipmentDocument(r.Context(), r.PathValue("id"), r.PathValue("kind"), version, r.PathValue("language"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, okView(v))
}

func (s *server) listReleases(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[fulReleases].params(r)
	var blocked bool
	if err == nil {
		blocked, err = flag(p, "payment_blocked")
	}
	if err == nil {
		var page fulapi.ReleasePage
		if page, err = s.cfg.FUL.ListReleases(r.Context(), fulapi.ReleaseListQuery{Status: p["status"], Scope: p["scope"], ShipmentID: p["shipment_id"],
			OrderID: p["order_id"], PaymentBlocked: blocked, After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listShipmentReviews(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[fulReviews].params(r)
	if err == nil {
		var page fulapi.ShipmentReviewPage
		if page, err = s.cfg.FUL.ListReviews(r.Context(), fulapi.ShipmentReviewListQuery{Status: p["status"], Cause: p["cause"],
			OrderID: p["order_id"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listConsolidations(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[fulConsolidations].params(r)
	var open bool
	if err == nil {
		open, err = flag(p, "review_open")
	}
	if err == nil {
		var page fulapi.ConsolidationPage
		if page, err = s.cfg.FUL.ListConsolidations(r.Context(), fulapi.ConsolidationListQuery{Status: p["status"], CustomerID: p["customer_id"],
			OrderID: p["order_id"], ShipmentID: p["shipment_id"], ReviewOpen: open, Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
