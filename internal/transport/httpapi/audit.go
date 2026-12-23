package httpapi

import (
	"cmp"
	"context"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The audit trails. Every context keeps one of its own, and so does the platform for its own reads (auth); each is
// read under its own permission. The company's trail is all of them put together here, above the contexts: each is
// asked for its own page, and none reads another's schema. Reading a trail is not an entry of it, so a client that
// pages meets no entry of its own.
const (
	auditPath        = "/api/brant/v1/{bc}/audit"
	companyAuditPath = "/api/brant/v1/audit"
)

// refusedObjects is what both reads say about object_id in the entry of a refusal.
const refusedObjects = "The entry of a refused command names the object the command's success names when the request states it, and none when it " +
	"does not. Entries from before this rule name what the command was asked on: the export lot for document_bundle.check and " +
	"tax_refund_case.allocate, the order for trade_compliance.evaluate, the shipment for commercial_release.evaluate, " +
	"commercial_release.grant_exception and document_release.record, the customer's response for quote.response.verify. A refused " +
	"cost_scenario.evaluate or cost_snapshot.freeze names the scenario and a refused number.issue the business reference, before and since: " +
	"the evaluation, the snapshot and the number exist only once the command succeeded"

var auditFilters = []string{"actor_id", "object_id", "command", "outcome", "correlation_id", "from", "until"}

// AuditView is an entry of a trail as the reads show it. (It is exported because companyAuditView embeds it: the
// document's schema is built of exported embedded structures.)
type AuditView struct {
	Seq            int64     `json:"seq"`
	Actor          actorView `json:"actor"`
	Command        string    `json:"command"`
	ObjectID       string    `json:"object_id,omitempty"`
	Outcome        string    `json:"outcome" enum:"succeeded,replayed,rejected,read"`
	Code           string    `json:"code,omitempty"`
	CorrelationID  string    `json:"correlation_id"`
	RecordedAt     string    `json:"recorded_at"`
	Reason         string    `json:"reason,omitempty"`
	AuthorityEpoch int64     `json:"authority_epoch,omitempty"`
}

func auditViewOf(e kernel.AuditEntry) AuditView {
	return AuditView{Seq: e.Seq, Actor: actorView{string(e.Actor.Kind), e.Actor.ID}, Command: e.Command, ObjectID: e.ObjectID, Outcome: e.Outcome,
		Code: e.Code, CorrelationID: e.CorrelationID, RecordedAt: timestamp(e.RecordedAt), Reason: e.Reason, AuthorityEpoch: e.AuthorityEpoch}
}

// auditPage is a page of a context's audit trail as its read shows it, members in alphabetical order; entries is empty,
// not absent, when nothing matches.
type auditPage struct {
	Entries []AuditView `json:"entries"`
	Next    string      `json:"next,omitempty"`
	OK      bool        `json:"ok"`
}

// companyAuditView is an entry of the company's trail and the context (or auth) whose trail holds it: seq is its place
// in that one.
type companyAuditView struct {
	BC string `json:"bc"`
	AuditView
}

// companyAuditPage is a page of the company's trail. Read names the trails it was put together from and NotPermitted
// those the caller may not read, both in alphabetical order; a trail this process does not serve is in neither.
type companyAuditPage struct {
	Entries      []companyAuditView `json:"entries"`
	Next         string             `json:"next,omitempty"`
	NotPermitted []string           `json:"not_permitted"`
	OK           bool               `json:"ok"`
	Read         []string           `json:"read"`
}

// auditQuery reads the query of the audit route at path.
func auditQuery(path string, r *http.Request) (kernel.AuditQuery, error) {
	p, limit, err := listRoutes[path].params(r)
	if err != nil {
		return kernel.AuditQuery{}, err
	}
	return kernel.AuditQuery{ActorID: p["actor_id"], ObjectID: p["object_id"], Command: p["command"], Outcomes: r.URL.Query()["outcome"],
		CorrelationID: p["correlation_id"], From: p["from"], Until: p["until"], After: p["after"], Limit: limit}, nil
}

// audit answers GET /api/brant/v1/<bc>/audit: a page of the trail, most recently recorded first.
func (s *server) audit(w http.ResponseWriter, r *http.Request) {
	trail := s.trails()[r.PathValue("bc")]
	if trail == nil {
		s.reject(w, r, kernel.Reject(kernel.CodeNotFound, "/", ""))
		return
	}
	q, err := auditQuery(auditPath, r)
	var page kernel.AuditPage
	if err == nil {
		page, err = trail(r.Context(), q)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := auditPage{Entries: make([]AuditView, len(page.Entries)), Next: page.Next, OK: true}
	for i, e := range page.Entries {
		out.Entries[i] = auditViewOf(e)
	}
	writeJSON(w, http.StatusOK, out)
}

// companyAudit answers GET /api/brant/v1/audit: a page of every trail of the company the caller may read, as one, most
// recently recorded first. A caller who may read none is refused.
func (s *server) companyAudit(w http.ResponseWriter, r *http.Request) {
	q, err := auditQuery(companyAuditPath, r)
	var at trailPosition
	if err == nil {
		at, err = positionOf(q.After)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := companyAuditPage{Entries: []companyAuditView{}, Read: []string{}, NotPermitted: []string{}, OK: true}
	var parts []trailPart
	trails := s.trails()
	for _, bc := range slices.Sorted(maps.Keys(trails)) {
		q.After = at.in(bc)
		page, err := trails[bc](r.Context(), q)
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
			out.NotPermitted = append(out.NotPermitted, bc)
			continue
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out.Read = append(out.Read, bc)
		parts = append(parts, trailPart{bc: bc, entries: page.Entries, more: page.Next != ""})
	}
	if len(out.Read) == 0 {
		s.fail(w, r, kernel.Reject(kernel.CodePermissionDenied, "/", ""))
		return
	}
	entries, next := together(parts, kernel.ListSize(q.Limit))
	for _, e := range entries {
		out.Entries = append(out.Entries, companyAuditView{BC: e.bc, AuditView: auditViewOf(e.AuditEntry)})
	}
	out.Next = next
	writeJSON(w, http.StatusOK, out)
}

// trails are the audit trails this process serves: its contexts', and auth, the trail of the platform's own reads.
func (s *server) trails() map[string]func(context.Context, kernel.AuditQuery) (kernel.AuditPage, error) {
	out := make(map[string]func(context.Context, kernel.AuditQuery) (kernel.AuditPage, error), len(s.contexts)+1)
	for bc, set := range s.contexts {
		out[bc] = set.audit
	}
	if s.cfg.Accounts != nil {
		out["auth"] = s.cfg.Accounts.AuditPage
	}
	return out
}

// trailPosition is the last entry of a page of the company's trail: the instant it was recorded at, whose trail holds it
// and its place there. Entries of one instant are in the order of the trails' names, those of one trail the later first.
type trailPosition struct {
	at  time.Time
	bc  string
	seq int64
}

// positionOf reads the after of a page of the company's trail; the zero position is that of the first page.
func positionOf(after string) (trailPosition, error) {
	c, invalid := kernel.ListPosition(after, 0)
	if c == nil && invalid == "" {
		return trailPosition{}, nil
	}
	if c != nil {
		bc, seq, _ := strings.Cut(c.ID, ":")
		if n, err := strconv.ParseInt(seq, 10, 64); err == nil && n > 0 {
			return trailPosition{at: c.At, bc: bc, seq: n}, nil
		}
	}
	return trailPosition{}, kernel.Reject(kernel.CodeSchemaInvalid, "/after", "")
}

// String is the position as the after of the page that follows it.
func (p trailPosition) String() string {
	return kernel.ListCursor{At: p.at, ID: p.bc + ":" + strconv.FormatInt(p.seq, 10)}.String()
}

// in is the position in the trail of bc, as that trail's own query takes it: what this trail holds of the same instant
// follows when its name comes after the position's, and was shown when it comes before (no entry precedes the first).
func (p trailPosition) in(bc string) string {
	if p.bc == "" {
		return ""
	}
	seq := p.seq
	switch cmp.Compare(bc, p.bc) {
	case 1:
		seq = math.MaxInt64
	case -1:
		seq = 1
	}
	return kernel.ListCursor{At: p.at, ID: strconv.FormatInt(seq, 10)}.String()
}

// trailPart is what one trail answered: its entries after the position, at most as many as a page holds, and whether
// it has older ones than these.
type trailPart struct {
	bc      string
	entries []kernel.AuditEntry
	more    bool
}

type trailEntry struct {
	bc string
	kernel.AuditEntry
}

// together puts the parts into one list, most recently recorded first, cut to size, and returns the after of the page
// that follows it, empty when nothing does.
func together(parts []trailPart, size int) (entries []trailEntry, next string) {
	more := false
	for _, p := range parts {
		more = more || p.more
		for _, e := range p.entries {
			entries = append(entries, trailEntry{p.bc, e})
		}
	}
	slices.SortFunc(entries, func(a, b trailEntry) int {
		return cmp.Or(b.RecordedAt.Compare(a.RecordedAt), cmp.Compare(a.bc, b.bc), cmp.Compare(b.Seq, a.Seq))
	})
	if len(entries) > size {
		entries, more = entries[:size], true
	}
	if !more {
		return entries, ""
	}
	last := entries[len(entries)-1]
	return entries, trailPosition{at: last.RecordedAt, bc: last.bc, seq: last.Seq}.String()
}
