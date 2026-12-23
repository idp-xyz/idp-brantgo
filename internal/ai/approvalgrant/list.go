package approvalgrant

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CommandList is the audited list of approval grants (S7-06; permission ai.read): a page of those the
// caller sees as ai.approval_grant.get decides it, most recently issued first. A grant keeps no one
// time of its last change, and a use or a revocation does not move it in the list.
const CommandList = "ai.approval_grant.list"

// StateExpired is the state of an issued grant whose expiry has passed: its recorded status stays
// issued and nothing can use it any more (Use: GRANT_EXPIRED).
const StateExpired = "expired"

// GrantStates are the states a GrantListQuery may name.
var GrantStates = []string{StatusIssued, StateExpired, StatusUsed, StatusRevoked}

// GrantListQuery asks for a page of approval grants: of one delegation, one task, and in one state at
// the read. After is the Next of the page before, Limit 0 (kernel.DefaultListPage) to
// kernel.MaxListPage.
type GrantListQuery struct {
	DelegationID string
	TaskID       string
	State        string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q GrantListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.DelegationID, "/delegation_id", kernel.ValidIdentifier),
		kernel.Filter(q.TaskID, "/task_id", kernel.ValidIdentifier), kernel.Filter(q.State, "/state", kernel.OneOf(GrantStates...)))
}

// GrantEntry is a grant as a page and its reads state it, with the state it was in at the page's
// CheckedAt or when it was read: its recorded status, or expired.
type GrantEntry struct {
	Grant
	State string `enum:"issued,expired,used,revoked"`
}

// GrantPage is a page of a GrantListQuery. Next is the After of the following page, empty on the last.
type GrantPage struct {
	ApprovalGrants []GrantEntry
	Next           string
	CheckedAt      time.Time
}

// StateAt is the grant's state at now.
func (g Grant) StateAt(now time.Time) string {
	if g.Status == StatusIssued && !now.Before(g.ExpiresAt) {
		return StateExpired
	}
	return g.Status
}

// ListGrants returns a page of the approval grants the caller sees.
func (s Service) ListGrants(ctx context.Context, q GrantListQuery) (GrantPage, error) {
	out := GrantPage{CheckedAt: kernel.Instant(s.Clock.Now())}
	rows, next, err := listquery.Page(ctx, s.Ledger, CommandList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]Grant, error) {
			var w listquery.Where
			w.Scope("", scopeOf(ctx))
			w.Is("delegation_id", q.DelegationID)
			w.Is("task_id", q.TaskID)
			policy.InState(&w, q.State, StatusIssued, out.CheckedAt)
			policy.OfAgentOrSeen(&w, sight, "issuer_id")
			return listquery.Rows(ctx, exec, &w, sight, grantColumns, "brant_ai.approval_grant", "issued_at", "grant_id", scanGrant)
		}, func(g Grant) kernel.ListCursor { return kernel.ListCursor{At: g.IssuedAt, ID: g.GrantID} })
	if err != nil {
		return GrantPage{}, err
	}
	out.Next = next
	for _, g := range rows {
		out.ApprovalGrants = append(out.ApprovalGrants, GrantEntry{Grant: g, State: g.StateAt(out.CheckedAt)})
	}
	return out, nil
}
