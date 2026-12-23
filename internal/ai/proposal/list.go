package proposal

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CommandList is the audited list of proposals (S7-06; permission ai.read): a page of those the
// caller sees as ai.proposal.get decides it, most recently proposed first. The time is that of the
// first attempt: a request proposed again after a refusal keeps its place.
const CommandList = "ai.proposal.list"

// Statuses are the statuses a ListQuery may name.
var Statuses = []string{StatusPending, StatusSending, StatusSent, StatusRefused, StatusVoid, StatusDeclined}

// ListQuery asks for a page of proposals: of one task, one delegation, one status, one command. After
// is the Next of the page before, Limit 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type ListQuery struct {
	TaskID       string
	DelegationID string
	Status       string
	Command      string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q ListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.TaskID, "/task_id", kernel.ValidIdentifier),
		kernel.Filter(q.DelegationID, "/delegation_id", kernel.ValidIdentifier), kernel.Filter(q.Status, "/status", kernel.OneOf(Statuses...)),
		kernel.Filter(q.Command, "/command", kernel.ValidIdentifier))
}

// Entry is a proposal of a page: what its read by ID states but for the request's arguments, which a
// person reads there before approving.
type Entry struct {
	ProposalID    string
	TaskID        string
	DelegationID  string
	AgentID       string
	InitiatorID   string
	Command       string
	RequestHash   string
	ObjectType    string
	ObjectID      string
	ObjectVersion int64
	Status        string `enum:"pending,sending,sent,refused,void,declined"`
	RowVersion    int64
	Attempts      int
	Sends         int
	ProposedAt    time.Time
	ClaimedAt     time.Time
	GrantID       string
	SettledAt     time.Time
	OutcomeCode   string
	OutcomePath   string
	ActionID      string
	DeclinedByID  string
	DeclineReason string
}

// Page is a page of a ListQuery. Next is the After of the following page, empty on the last.
type Page struct {
	Proposals []Entry
	Next      string
}

// List returns a page of the proposals the caller sees.
func (s Service) List(ctx context.Context, q ListQuery) (Page, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, CommandList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]Entry, error) {
			scope, err := scopeOf(ctx)
			if err != nil {
				return nil, err
			}
			var w listquery.Where
			w.Scope("", scope)
			w.Is("task_id", q.TaskID)
			w.Is("delegation_id", q.DelegationID)
			w.Is("status", q.Status)
			w.Is("command", q.Command)
			policy.OfAgentOrSeen(&w, sight, "initiator_id")
			return listquery.Rows(ctx, exec, &w, sight, `proposal_id, task_id, delegation_id, agent_id, initiator_id, command, request_hash,
				object_type, object_id, object_version, status, row_version, attempts, sends, proposed_at, claimed_at, coalesce(grant_id, ''),
				settled_at, coalesce(outcome_code, ''), coalesce(outcome_path, ''), coalesce(action_id, ''), coalesce(declined_by_id, ''),
				coalesce(decline_reason, '')`,
				"brant_ai.proposal", "proposed_at", "proposal_id", func(row pgx.CollectableRow) (Entry, error) {
					var e Entry
					err := row.Scan(&e.ProposalID, &e.TaskID, &e.DelegationID, &e.AgentID, &e.InitiatorID, &e.Command, &e.RequestHash, &e.ObjectType,
						&e.ObjectID, &e.ObjectVersion, &e.Status, &e.RowVersion, &e.Attempts, &e.Sends, listquery.At(&e.ProposedAt),
						listquery.At(&e.ClaimedAt), &e.GrantID, listquery.At(&e.SettledAt), &e.OutcomeCode, &e.OutcomePath, &e.ActionID,
						&e.DeclinedByID, &e.DeclineReason)
					return e, err
				})
		}, func(e Entry) kernel.ListCursor { return kernel.ListCursor{At: e.ProposedAt, ID: e.ProposalID} })
	return Page{Proposals: rows, Next: next}, err
}
