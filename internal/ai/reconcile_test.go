package ai

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The ledger identity of the AI layer's four commands: the name and key as they are executed, and
// the hash of every other member but the expected version, the expiry at the stored precision. The
// hashed documents are pinned as the literals a stored command was hashed with.
func TestCommandsHaveTheirLedgerIdentity(t *testing.T) {
	expires := time.Date(2026, 12, 24, 8, 0, 0, 123456789, time.FixedZone("CST", 8*3600))
	sha := func(document any) string {
		h, err := action.RequestHash(document)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	type grant struct {
		IdempotencyKey, DelegationID, AgentID, TaskID string
		Capabilities                                  []string
		Autonomy                                      string
		ExpiresAt                                     string
	}
	type revoke struct {
		IdempotencyKey, DelegationID string
		ExpectedVersion              int64
		Reason                       string
	}
	type issue struct {
		IdempotencyKey, GrantID, DelegationID, Command, RequestHash, ObjectID string
		ObjectVersion                                                         int64
		ExpiresAt                                                             string
	}
	type revokeGrant struct {
		IdempotencyKey, GrantID string
		ExpectedVersion         int64
		Reason                  string
	}
	for _, c := range []struct {
		cmd  Command
		name string
		hash string
	}{
		{policy.GrantDelegation{IdempotencyKey: "k1", DelegationID: "del.1", AgentID: "ai.1", TaskID: "task.1", Capabilities: []string{"b.x", "a.x"}, Autonomy: "draft",
			ExpiresAt: expires}, "ai.delegation.grant",
			sha(grant{"", "del.1", "ai.1", "task.1", []string{"b.x", "a.x"}, "draft", "2026-12-24T00:00:00.123456Z"})},
		{policy.RevokeDelegation{IdempotencyKey: "k1", DelegationID: "del.1", ExpectedVersion: 3, Reason: "done"}, "ai.delegation.revoke",
			sha(revoke{"", "del.1", 0, "done"})},
		{approvalgrant.IssueGrant{IdempotencyKey: "k1", GrantID: "grant.1", DelegationID: "del.1", Command: "rfq.save_draft", RequestHash: "ab", ObjectID: "rfq.1",
			ObjectVersion: 2, ExpiresAt: expires}, "ai.approval_grant.issue",
			sha(issue{"", "grant.1", "del.1", "rfq.save_draft", "ab", "rfq.1", 2, "2026-12-24T00:00:00.123456Z"})},
		{approvalgrant.RevokeGrant{IdempotencyKey: "k1", GrantID: "grant.1", ExpectedVersion: 3, Reason: "wrong"}, "ai.approval_grant.revoke",
			sha(revokeGrant{"", "grant.1", 0, "wrong"})},
	} {
		got, err := c.cmd.Request()
		if want := (kernel.ActionRequest{Command: c.name, IdempotencyKey: "k1", RequestHash: c.hash}); err != nil || got != want {
			t.Errorf("%T: %+v %v, want %+v", c.cmd, got, err, want)
		}
	}
}
