package httpapi

import (
	"net/http"

	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
)

// QLT is what the transport needs from the quality context.
type QLT interface {
	qltapi.Commands
	qltapi.Queries
	qltapi.ListQueries
	qltapi.Reconciler
	qltapi.Auditor
}

func qltCommands(c QLT) *commandSet {
	// QLT's commands name their objects by kind (inspection_id, release_id), as PUR's do, so no
	// member is renamed to id.
	return &commandSet{bc: "qlt", contract: qltapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			qltapi.CommandRecordInspection:  reflected("", "", receiptOf[qltapi.Receipt](c.RecordInspection)),
			qltapi.CommandDecideDisposition: reflected("", "", receiptOf[qltapi.Receipt](c.DecideDisposition)),
			qltapi.CommandGrantRelease:      reflected("", "", receiptOf[qltapi.Receipt](c.GrantRelease)),
			qltapi.CommandRevokeRelease:     reflected("", "", receiptOf[qltapi.Receipt](c.RevokeRelease)),
		}}
}

// qualitySubject answers GET /api/brant/v1/qlt/subjects/<kind>/<id>/lines/<line_id>: the subject's
// quality standing now — what its valid inspections cover and find conforming, what was released
// and what may still be released, with its inspections and releases.
func (s *server) qualitySubject(w http.ResponseWriter, r *http.Request) {
	ref := qltapi.SubjectRef{Kind: r.PathValue("kind"), ID: r.PathValue("id"), LineID: r.PathValue("line_id")}
	v, err := s.cfg.QLT.GetSubject(r.Context(), ref)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, okView(v))
}

// The lists of the page 检验与放行 (owner 2026-12-15): inspections and quality releases, a page at a
// time.
const (
	qltInspections = "/api/brant/v1/qlt/inspections"
	qltReleases    = "/api/brant/v1/qlt/quality_releases"
	// What waits for an inspector (UI-01, 2026-12-23).
	qltSubjects = "/api/brant/v1/qlt/subjects"
)

func (s *server) listQualitySubjects(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[qltSubjects].params(r)
	if err == nil {
		var page qltapi.SubjectPage
		if page, err = s.cfg.QLT.ListSubjects(r.Context(), qltapi.SubjectListQuery{Waiting: p["waiting"], SupplierID: p["supplier_id"],
			OrderID: p["order_id"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listInspections(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[qltInspections].params(r)
	var nonconforming bool
	if err == nil {
		nonconforming, err = flag(p, "nonconforming")
	}
	if err == nil {
		var page qltapi.InspectionPage
		if page, err = s.cfg.QLT.ListInspections(r.Context(), qltapi.InspectionListQuery{Status: p["status"], Nonconforming: nonconforming,
			SubjectKind: p["subject_kind"], SubjectID: p["subject_id"], SubjectLineID: p["subject_line_id"], SupplierID: p["supplier_id"],
			OrderID: p["order_id"], Number: p["number"], Search: p["q"], From: p["from"], Until: p["until"], After: p["after"],
			Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listQualityReleases(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[qltReleases].params(r)
	if err == nil {
		var page qltapi.ReleasePage
		if page, err = s.cfg.QLT.ListReleases(r.Context(), qltapi.ReleaseListQuery{Status: p["status"], SubjectKind: p["subject_kind"],
			SubjectID: p["subject_id"], SubjectLineID: p["subject_line_id"], SupplierID: p["supplier_id"], OrderID: p["order_id"],
			InspectionID: p["inspection_id"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}
