package policy

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CommandList is the audited list of delegations (S7-06; permission ai.read): a page of those the
// caller sees as ai.delegation.get decides it, most recently granted first. A delegation keeps no one
// time of its last change, and a revocation does not move it in the list.
const CommandList = "ai.delegation.list"

// StateExpired is the state of a delegation whose expiry has passed and that nobody revoked. Its
// recorded status stays active; it allows nothing any more (Check: GRANT_EXPIRED).
const StateExpired = "expired"

// DelegationStates are the states a DelegationListQuery may name.
var DelegationStates = []string{StatusActive, StateExpired, StatusRevoked}

// DelegationListQuery asks for a page of delegations: of one task, one agent, one initiator, and in
// one state at the read. After is the Next of the page before, Limit 0 (kernel.DefaultListPage) to
// kernel.MaxListPage.
type DelegationListQuery struct {
	TaskID      string
	AgentID     string
	InitiatorID string
	State       string
	After       string
	Limit       int
}

// Validate checks the closed contract.
func (q DelegationListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.TaskID, "/task_id", kernel.ValidIdentifier),
		kernel.Filter(q.AgentID, "/agent_id", kernel.ValidIdentifier), kernel.Filter(q.InitiatorID, "/initiator_id", kernel.ValidIdentifier),
		kernel.Filter(q.State, "/state", kernel.OneOf(DelegationStates...)))
}

// DelegationEntry is a delegation as a page and its read by ID state it, with the state it was in at the
// page's CheckedAt or when it was read: its recorded status, or expired.
type DelegationEntry struct {
	Delegation
	State string `enum:"active,expired,revoked"`
}

// DelegationPage is a page of a DelegationListQuery. Next is the After of the following page, empty
// on the last.
type DelegationPage struct {
	Delegations []DelegationEntry
	Next        string
	CheckedAt   time.Time
}

// StateAt is the delegation's state at now.
func (d Delegation) StateAt(now time.Time) string {
	if d.Status == StatusActive && d.Expired(now) {
		return StateExpired
	}
	return d.Status
}

// ListDelegations returns a page of the delegations the caller sees.
func (s Service) ListDelegations(ctx context.Context, q DelegationListQuery) (DelegationPage, error) {
	out := DelegationPage{CheckedAt: kernel.Instant(s.Clock.Now())}
	rows, next, err := listquery.Page(ctx, s.Ledger, CommandList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]Delegation, error) {
			var w listquery.Where
			w.Scope("", scopeOf(ctx))
			w.Is("task_id", q.TaskID)
			w.Is("agent_id", q.AgentID)
			w.Is("initiator_id", q.InitiatorID)
			InState(&w, q.State, StatusActive, out.CheckedAt)
			OfAgentOrSeen(&w, sight, "initiator_id")
			return listquery.Rows(ctx, exec, &w, sight, delegationColumns, "brant_ai.delegation", "granted_at", "delegation_id",
				func(row pgx.CollectableRow) (Delegation, error) { return scanDelegation(row) })
		}, func(d Delegation) kernel.ListCursor { return kernel.ListCursor{At: d.GrantedAt, ID: d.DelegationID} })
	if err != nil {
		return DelegationPage{}, err
	}
	out.Next = next
	for _, d := range rows {
		out.Delegations = append(out.Delegations, DelegationEntry{Delegation: d, State: d.StateAt(out.CheckedAt)})
	}
	return out, nil
}

// InState keeps the rows in state at now, when one is asked for: open is the recorded status of a row
// that is good until its expires_at, and expired one of that status whose expiry has passed.
func InState(w *listquery.Where, state, open string, now time.Time) {
	switch state {
	case StateExpired:
		w.Is("status", open)
		w.Add("expires_at <= " + w.Arg(now))
	case open:
		w.Is("status", open)
		w.Add("expires_at > " + w.Arg(now))
	default:
		w.Is("status", state)
	}
}

// OfAgentOrSeen keeps the rows the caller sees as SeenBy decides it: those of the caller as their AI
// agent, and those its data scope shows it of the actor in column owner.
func OfAgentOrSeen(w *listquery.Where, s listquery.Sight, owner string) {
	if seen := w.SeesClause(s, owner, "owner_team_id"); seen != "" {
		w.Add("(agent_id = " + w.Arg(s.ActorID) + " OR " + seen + ")")
	}
}
