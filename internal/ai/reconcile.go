package ai

import (
	"context"

	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Command is one of the AI layer's human-only commands (platformCommands AI). Its Request is
// the ledger identity it was executed with.
type Command interface {
	Request() (kernel.ActionRequest, error)
}

var (
	_ Command = policy.GrantDelegation{}
	_ Command = policy.RevokeDelegation{}
	_ Command = approvalgrant.IssueGrant{}
	_ Command = approvalgrant.RevokeGrant{}
	_ Command = approvalgrant.DeclineProposal{}
	_ Command = executionevidence.CorrectCall{}
)

// Reconciliation is what became of a command whose answer the caller lost.
type Reconciliation struct {
	State    kernel.ReconcileState
	ActionID string
	ObjectID string
	Receipt  *policy.Receipt
}

// Reconcile reports what became of cmd, sent earlier with its idempotency key, without executing
// it (contract 06, 动作对账). It needs ai.read, not the command's own permission; a delegation,
// approval grant, proposal or model call the caller does not see is NOT_FOUND.
func (l *Layer) Reconcile(ctx context.Context, cmd Command) (Reconciliation, error) {
	q, err := cmd.Request()
	if err != nil {
		return Reconciliation{}, err
	}
	r, err := l.ledger.Reconcile(ctx, q.Command, q.IdempotencyKey, q.RequestHash)
	if err != nil {
		return Reconciliation{}, err
	}
	out := Reconciliation{State: r.State, ActionID: r.ActionID, ObjectID: r.ObjectID}
	if r.Result != nil {
		receipt := policy.Receipt(*r.Result)
		out.Receipt = &receipt
	}
	return out, nil
}
