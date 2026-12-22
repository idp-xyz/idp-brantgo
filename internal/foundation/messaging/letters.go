package messaging

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListCommand is the audited list of the dead letters of a company (S7-06), for the people who may
// replay them: it takes the replay's permission.
const ListCommand = "dead_letter.list"

// ListRule is the rule of ListCommand.
func ListRule() authorization.Rule { return authorization.HumanOnly(ListCommand, ReplayPermission) }

// Letters lists dead letters. Ledger is the platform's (accounts.NewLedger), with ListRule among its
// rules: the list belongs to no context, whose event the letter may be.
type Letters struct {
	Ledger *action.Ledger
}

// LetterQuery asks for a page of the letters a replay takes: those not replayed yet, or those already
// replayed when Replayed; of one event source and one event type. After is the Next of the page before,
// Limit 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type LetterQuery struct {
	Source   string
	Type     string
	Replayed bool
	After    string
	Limit    int
}

// Validate checks the closed contract.
func (q LetterQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Source, "/source", kernel.ValidIdentifier),
		kernel.Filter(q.Type, "/type", kernel.ValidIdentifier))
}

// Letter is a dead letter without what the event says: neither its payload nor the text of an error,
// which may quote it. Source and EventID are what a replay takes, Subject is the object the event is
// about. The relay gave the delivery up at DeadAt, after Attempts attempts of which Failures failed,
// for FailureCode; it does not keep when the first one failed, nor which consumer or sink refused it.
type Letter struct {
	Source         string
	EventID        string
	EventType      string
	Subject        string
	FailureCode    string
	Attempts       int64
	Failures       int64
	Critical       bool
	DeadAt         time.Time
	State          string `enum:"dead,replayed"`
	ReplayAttempts int64
	LastReplayAt   time.Time
	ReplayedAt     time.Time
	ReplayedBy     *kernel.ActorRef
}

// LetterPage is a page of a LetterQuery, the latest given up first. Next is the After of the following
// page, empty on the last.
type LetterPage struct {
	DeadLetters []Letter
	Next        string
}

// letterDigest orders the letters given up at one instant: a letter's key is no cursor's ID.
const letterDigest = `encode(sha256(convert_to(concat_ws('/', source, event_id), 'UTF8')), 'hex')`

func letterCursor(l Letter) kernel.ListCursor {
	sum := sha256.Sum256([]byte(l.Source + "/" + l.EventID))
	return kernel.ListCursor{At: l.DeadAt, ID: hex.EncodeToString(sum[:])}
}

// List returns a page of the dead letters of the company of the Principal in ctx.
func (l Letters) List(ctx context.Context, q LetterQuery) (LetterPage, error) {
	rows, next, err := listquery.Page(ctx, l.Ledger, ListCommand, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]Letter, error) {
			scope, _ := bento.ScopeFromContext(ctx)
			state := stateDead
			if q.Replayed {
				state = stateReplayed
			}
			var w listquery.Where
			w.Scope("", scope)
			w.Is("state", state)
			w.Is("source", q.Source)
			w.Is("event_type", q.Type)
			return listquery.Rows(ctx, exec, &w, sight, `source, event_id, event_type, coalesce(envelope->>'subject', ''), failure_code, attempt,
				failures, critical, dead_at, state, replay_attempts, last_replay_at, replayed_at, coalesce(replayed_by_kind, ''),
				coalesce(replayed_by_id, '')`, "brant_msg.dead_letter", "dead_at", letterDigest, func(row pgx.CollectableRow) (Letter, error) {
				var v Letter
				var by kernel.ActorRef
				err := row.Scan(&v.Source, &v.EventID, &v.EventType, &v.Subject, &v.FailureCode, &v.Attempts, &v.Failures, &v.Critical,
					listquery.At(&v.DeadAt), &v.State, &v.ReplayAttempts, listquery.At(&v.LastReplayAt), listquery.At(&v.ReplayedAt), &by.Kind, &by.ID)
				if by.ID != "" {
					v.ReplayedBy = &by
				}
				return v, err
			})
		}, letterCursor)
	return LetterPage{DeadLetters: rows, Next: next}, err
}
