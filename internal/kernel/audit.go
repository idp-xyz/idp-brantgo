package kernel

import (
	"slices"
	"strconv"
	"time"
)

// AuditEntry is one line of a context's audit trail: who did what to which object, with which
// outcome. It never holds request content (Python test_limits_unknown_contract_and_sensitive_audit).
type AuditEntry struct {
	Seq            int64
	Actor          ActorRef
	Command        string
	ObjectID       string
	Outcome        string // one of AuditOutcomes
	Code           string // the rejection code of a rejected outcome
	CorrelationID  string
	RecordedAt     time.Time
	Reason         string // the reason a cancelling or closing command gave
	AuthorityEpoch int64  // the authority epoch the check saw; 0 for a rejection
}

// AuditOutcomes are the outcomes an audit entry records: a command that committed, one that was answered from its
// stored result, a refusal, and an audited read.
var AuditOutcomes = []string{"succeeded", "replayed", "rejected", "read"}

// AuditQuery asks for a page of a context's audit trail, most recently recorded first. ActorID, ObjectID, Command
// and CorrelationID keep the entries that name exactly this one, Outcomes those of any of these AuditOutcomes; From
// (included) and Until (excluded) bound when the entry was recorded (UTC timestamps). A member that is empty keeps
// every entry. After is the Next of the previous page, empty for the first. Limit is 0 (DefaultListPage) to
// MaxListPage.
type AuditQuery struct {
	ActorID       string
	ObjectID      string
	Command       string
	Outcomes      []string
	CorrelationID string
	From          string
	Until         string
	After         string
	Limit         int
}

// Validate checks the closed contract.
func (q AuditQuery) Validate() error {
	if err := CheckList(q.After, q.Limit, Filter(q.ActorID, "/actor_id", ValidIdentifier), Filter(q.ObjectID, "/object_id", ValidIdentifier),
		Filter(q.Command, "/command", ValidIdentifier), Filter(q.CorrelationID, "/correlation_id", ValidIdentifier)); err != nil {
		return err
	}
	for i, o := range q.Outcomes {
		if !slices.Contains(AuditOutcomes, o) || slices.Contains(q.Outcomes[:i], o) {
			return Reject(CodeSchemaInvalid, "/outcome", "")
		}
	}
	if _, _, ok := q.position(); !ok {
		return Reject(CodeSchemaInvalid, "/after", "")
	}
	_, _, err := ListPeriod(q.From, q.Until)
	return err
}

// Position is the entry After names: the instant it was recorded at and its Seq, nil for the first page. Validate
// has accepted it.
func (q AuditQuery) Position() (at *time.Time, seq int64) {
	at, seq, _ = q.position()
	return at, seq
}

func (q AuditQuery) position() (*time.Time, int64, bool) {
	pos, _ := ListPosition(q.After, 0)
	if pos == nil {
		return nil, 0, true
	}
	seq, err := strconv.ParseInt(pos.ID, 10, 64)
	return &pos.At, seq, err == nil && seq > 0
}

// AuditPage is a page of an AuditQuery. Next is the After of the following page, empty on the last.
type AuditPage struct {
	Entries []AuditEntry
	Next    string
}
