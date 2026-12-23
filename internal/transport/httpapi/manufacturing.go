package httpapi

import (
	"net/http"

	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
)

// MFG is what the transport needs from the manufacturing context. Nil leaves its commands and reads
// out.
type MFG interface {
	mfgapi.Commands
	mfgapi.Queries
	mfgapi.ListQueries
	mfgapi.Reconciler
	mfgapi.Auditor
}

func mfgCommands(c MFG) *commandSet {
	return &commandSet{bc: "mfg", contract: mfgapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			mfgapi.CommandConfigure: reflected("", "", receiptOf[mfgapi.Receipt](c.ConfigureModule)),
			mfgapi.CommandPublish:   reflected("", "", receiptOf[mfgapi.Receipt](c.PublishPlan)),
			mfgapi.CommandIssue:     reflected("", "", receiptOf[mfgapi.Receipt](c.IssueSubcontract)),
			mfgapi.CommandProgress:  reflected("", "", receiptOf[mfgapi.Receipt](c.RecordProgress)),
			mfgapi.CommandHandover:  reflected("", "", receiptOf[mfgapi.Receipt](c.RecordMaterialHandover)),
		}}
}

// The reads of the subcontract orders and the collaboration plans (S7-12 follow-up,
// ADR-BR-NUM-007): what the workbench shows of a subcontract order, its formal number included.
const mfgSubcontracts = "/api/brant/v1/mfg/subcontracts"

// mfgReads are MFG's read routes in the OpenAPI document.
var mfgReads = []readRoute{
	{mfgSubcontracts, "mfg.subcontract_order.list", "mfg",
		"A page of the subcontract orders the caller sees, most recently issued first, each with its formal number (absent for one issued before subcontract orders were numbered) and what its issue bound: plan and operation, factory, SKU, quantity, processing fee, the sales order line it serves and the purchase commitment it cites; plan_id, factory_id, order_id and commitment_id keep the subcontracts that name them, number the one that has this number, q those whose ID or number contains the text (?status=, ?plan_id=, ?factory_id=, ?order_id=, ?commitment_id=, ?number=, ?q=, ?after=, ?limit=)", nil, false},
	{mfgSubcontracts + "/{id}", "mfg.subcontract_order.get", "mfg",
		"A subcontract order: its formal number (absent for one issued before subcontract orders were numbered), status, what its issue bound — plan and operation, factory, SKU specification, quantity, processing fee, the sales order line and revision it serves, the purchase commitment it cites — who issued it and when, the factory's progress claims recorded on it, oldest first (a claim is not a stock receipt or a quality release), and the material handed over under it, oldest first: handovers holds those whose recorder the caller sees, handovers_withheld says that there are others", []string{"id"}, false},
	{"/api/brant/v1/mfg/collaboration_plans/{id}", "mfg.collaboration_plan.get", "mfg",
		"A collaboration plan: its status, factory, note, operations and material responsibilities", []string{"id"}, false},
}

// mfgRoutes registers MFG's reads.
func (s *server) mfgRoutes(mux routeMux) {
	mux.Handle("GET "+mfgSubcontracts, s.authenticated(s.listSubcontracts))
	mux.Handle("GET "+mfgSubcontracts+"/{id}", s.authenticated(read(s, s.cfg.MFG.GetSubcontract, okView[mfgapi.SubcontractView])))
	mux.Handle("GET /api/brant/v1/mfg/collaboration_plans/{id}", s.authenticated(read(s, s.cfg.MFG.GetPlan, okView[mfgapi.PlanView])))
}

func (s *server) listSubcontracts(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[mfgSubcontracts].params(r)
	if err == nil {
		var page mfgapi.SubcontractPage
		if page, err = s.cfg.MFG.ListSubcontracts(r.Context(), mfgapi.SubcontractListQuery{Status: p["status"], PlanID: p["plan_id"],
			FactoryID: p["factory_id"], OrderID: p["order_id"], CommitmentID: p["commitment_id"], Number: p["number"], Search: p["q"],
			After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
