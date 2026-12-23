package httpapi

import (
	"net/http"

	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
)

// PUR is what the transport needs from the purchasing context.
type PUR interface {
	purapi.Commands
	purapi.Queries
	purapi.ListQueries
	purapi.Reconciler
	purapi.Auditor
}

func purCommands(c PUR) *commandSet {
	// PUR's commands name their objects as Python's T04 A46 contract does (draft_id), so no member
	// is renamed to id.
	return &commandSet{bc: "pur", contract: purapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			purapi.CommandPrepareDraft: reflected("", "", receiptOf[purapi.Receipt](c.PrepareDraft)),
			purapi.CommandVoidDraft:    reflected("", "", receiptOf[purapi.Receipt](c.VoidDraft)),
			// Purchase commitments (S5-01); they name their object commitment_id.
			purapi.CommandRequestCommitment:          reflected("", "", receiptOf[purapi.Receipt](c.RequestCommitment)),
			purapi.CommandDecideCommitment:           reflected("", "", receiptOf[purapi.Receipt](c.DecideCommitment)),
			purapi.CommandRevokeCommitment:           reflected("", "", receiptOf[purapi.Receipt](c.RevokeCommitment)),
			purapi.CommandIssueCommitment:            reflected("", "", receiptOf[purapi.Receipt](c.IssueCommitment)),
			purapi.CommandRecordSupplierConfirmation: reflected("", "", receiptOf[purapi.Receipt](c.RecordSupplierConfirmation)),
			// The paper a supplier is sent with a purchase order (S8 round 2); it names its object commitment_id.
			purapi.CommandGenerateCommitmentDocument: reflected("", "", receiptOf[purapi.Receipt](c.GenerateCommitmentDocument)),
			// Supplier deliveries (S5-15); they name their object delivery_id.
			purapi.CommandRecordSupplierDelivery: reflected("", "", receiptOf[purapi.Receipt](c.RecordSupplierDelivery)),
			purapi.CommandVerifySupplierDelivery: reflected("", "", receiptOf[purapi.Receipt](c.VerifySupplierDelivery)),
			// Commitment changes and cancellation (S5-19); a change names its object change_id.
			purapi.CommandPrepareCommitmentChange: reflected("", "", receiptOf[purapi.Receipt](c.PrepareCommitmentChange)),
			purapi.CommandDecideCommitmentChange:  reflected("", "", receiptOf[purapi.Receipt](c.DecideCommitmentChange)),
			purapi.CommandApplyCommitmentChange:   reflected("", "", receiptOf[purapi.Receipt](c.ApplyCommitmentChange)),
			purapi.CommandCancelCommitment:        reflected("", "", receiptOf[purapi.Receipt](c.CancelCommitment)),
			// Allocation reviews after an order change (S5-09b); a review names its object review_id.
			// allocation_review.open is the Inbox consumer's and is not routed.
			purapi.CommandSettleAllocationReview: reflected("", "", receiptOf[purapi.Receipt](c.SettleAllocationReview)),
			// Dispositions of delivered goods (S5R-04, S5R-D05); a disposition names its object disposition_id.
			purapi.CommandDisposeCommitment: reflected("", "", receiptOf[purapi.Receipt](c.DisposeCommitment)),
			purapi.CommandDecideDisposition: reflected("", "", receiptOf[purapi.Receipt](c.DecideDisposition)),
		}}
}

// orderAllocationReviews answers GET /api/brant/v1/pur/orders/<id>/allocation_reviews: the allocation
// reviews of the order, by order version.
func (s *server) orderAllocationReviews(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.PUR.GetAllocationReviews(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v == nil {
		v = []purapi.AllocationReviewView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order_id": r.PathValue("id"), "allocation_reviews": wire(v)})
}

// commitmentChanges answers GET /api/brant/v1/pur/purchase_commitments/<id>/changes: the changes of
// the commitment the caller sees, by change ID.
func (s *server) commitmentChanges(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.PUR.GetCommitmentChanges(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v == nil {
		v = []purapi.ChangeView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "commitment_id": r.PathValue("id"), "changes": wire(v)})
}

// commitmentDocument answers GET /api/brant/v1/pur/purchase_commitments/<id>/revisions/<revision>/documents/<language>:
// the paper of that revision of the purchase order in that language, with its binding and bytes (Base64), verified on
// every read.
func (s *server) commitmentDocument(w http.ResponseWriter, r *http.Request) {
	rev, err := revisionParam(r)
	if err == nil {
		var v purapi.CommitmentDocument
		if v, err = s.cfg.PUR.GetCommitmentDocument(r.Context(), r.PathValue("id"), rev, r.PathValue("language")); err == nil {
			writeJSON(w, http.StatusOK, okView(v))
			return
		}
	}
	s.fail(w, r, err)
}

// orderCommitments answers GET /api/brant/v1/pur/orders/<id>/commitments: the purchase commitments
// of the order the caller sees, by commitment ID.
func (s *server) orderCommitments(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.PUR.GetOrderCommitments(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v == nil {
		v = []purapi.CommitmentView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order_id": r.PathValue("id"), "commitments": wire(v)})
}

// allocations answers GET /api/brant/v1/pur/orders/<id>/allocations: the demand allocation of every
// drafted line of the order, ordered by line.
func (s *server) allocations(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.PUR.GetAllocations(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v == nil {
		v = []purapi.AllocationView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order_id": r.PathValue("id"), "allocations": wire(v)})
}

// The lists of the pages 采购 and 供应商交货 (owner 2026-12-15): purchase drafts, purchase commitments
// and supplier deliveries, a page at a time.
const (
	purDrafts      = "/api/brant/v1/pur/purchase_drafts"
	purCommitments = "/api/brant/v1/pur/purchase_commitments"
	purDeliveries  = "/api/brant/v1/pur/supplier_deliveries"
	// What an order reviewer decides of an issued commitment (the page 待我审批, owner 2026-12-22).
	purChanges      = "/api/brant/v1/pur/purchase_commitment_changes"
	purDispositions = "/api/brant/v1/pur/purchase_commitment_dispositions"
	// The page 供需分配 (owner 2026-12-22): the allocation reviews across orders, and how far orders are allocated.
	purReviews  = "/api/brant/v1/pur/allocation_reviews"
	purCoverage = "/api/brant/v1/pur/order_coverage"
)

func (s *server) listPurchaseDrafts(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[purDrafts].params(r)
	if err == nil {
		var page purapi.DraftPage
		if page, err = s.cfg.PUR.ListDrafts(r.Context(), purapi.DraftListQuery{Status: p["status"], SupplierID: p["supplier_id"],
			OrderID: p["order_id"], Search: p["q"], From: p["from"], Until: p["until"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listPurchaseCommitments(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[purCommitments].params(r)
	if err == nil {
		var page purapi.CommitmentPage
		if page, err = s.cfg.PUR.ListCommitments(r.Context(), purapi.CommitmentListQuery{Status: p["status"], SupplierID: p["supplier_id"],
			OrderID: p["order_id"], DraftID: p["draft_id"], Number: p["number"], Search: p["q"], From: p["from"], Until: p["until"],
			After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listSupplierDeliveries(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[purDeliveries].params(r)
	var pending bool
	if err == nil {
		pending, err = flag(p, "pending")
	}
	if err == nil {
		var page purapi.DeliveryPage
		if page, err = s.cfg.PUR.ListDeliveries(r.Context(), purapi.DeliveryListQuery{Status: p["status"], Pending: pending,
			CommitmentID: p["commitment_id"], SupplierID: p["supplier_id"], OrderID: p["order_id"], Number: p["number"], Search: p["q"],
			From: p["from"], Until: p["until"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listCommitmentChanges(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[purChanges].params(r)
	if err == nil {
		var page purapi.ChangePage
		if page, err = s.cfg.PUR.ListChanges(r.Context(), purapi.ChangeListQuery{Status: p["status"], CommitmentID: p["commitment_id"],
			SupplierID: p["supplier_id"], OrderID: p["order_id"], Number: p["number"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listDispositions(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[purDispositions].params(r)
	if err == nil {
		var page purapi.DispositionPage
		if page, err = s.cfg.PUR.ListDispositions(r.Context(), purapi.DispositionListQuery{Status: p["status"], CommitmentID: p["commitment_id"],
			OrderID: p["order_id"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listAllocationReviews(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[purReviews].params(r)
	if err == nil {
		var page purapi.AllocationReviewPage
		if page, err = s.cfg.PUR.ListAllocationReviews(r.Context(), purapi.AllocationReviewListQuery{Status: p["status"], Cause: p["cause"],
			OrderID: p["order_id"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
