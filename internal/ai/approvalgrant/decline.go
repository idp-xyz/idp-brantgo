package approvalgrant

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CommandDecline is a person's no to a request an agent proposed (human-only). Its permission is
// CommandIssue's: who may approve a request may decline it.
const CommandDecline = "ai.proposal.decline"

// DeclineProposal declines proposal ProposalID at ExpectedVersion for Reason, for good: no grant is
// issued for the request any more, the agent's runner pauses the task for its owner, and the agent, told
// what was declined and why, may propose another request but not this one.
type DeclineProposal struct {
	IdempotencyKey  string
	ProposalID      string
	ExpectedVersion int64
	Reason          string
}

// Validate checks the closed contract.
func (c DeclineProposal) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.ProposalID):
		return schema("/args/proposal_id")
	case c.ExpectedVersion < 1:
		return schema("/args/expected_version")
	case !policy.Reason(c.Reason):
		return schema("/args/reason")
	}
	return nil
}

// DeclineProposal declines a pending proposal the decliner sees (NOT_FOUND otherwise), at its current
// version. It is INVALID_STATE once a person approved the request — a grant that can still be used is
// revoked first — or the request was sent; and PERMISSION_DENIED for who does not hold the request's own
// permission, as for the grant.
func (s Service) DeclineProposal(ctx context.Context, cmd DeclineProposal) (Receipt, error) {
	if err := cmd.Validate(); err != nil {
		return Receipt{}, s.rejectEarly(ctx, CommandDecline, cmd.ProposalID, err)
	}
	r, err := cmd.Request()
	if err != nil {
		return Receipt{}, err
	}
	res, err := s.Ledger.Execute(ctx, action.Command{Name: r.Command, IdempotencyKey: r.IdempotencyKey, RequestHash: r.RequestHash,
		ObjectID: cmd.ProposalID, Reason: cmd.Reason}, &declineHandler{s: s, cmd: cmd})
	return Receipt(res), err
}

// Request is the ledger identity of c; the expected version is not part of what it asks.
func (c DeclineProposal) Request() (kernel.ActionRequest, error) {
	args := c
	args.IdempotencyKey, args.ExpectedVersion = "", 0
	return requestOf(CommandDecline, c.IdempotencyKey, args)
}

type declineHandler struct {
	s   Service
	cmd DeclineProposal
	p   *proposal.Proposal
}

// Lock locks the proposal's row, which the issue of a grant for it locks too: of a grant and a decline
// that arrive together, one is refused.
func (h *declineHandler) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	h.p, err = proposal.Load(ctx, exec, scopeOf(ctx), h.cmd.ProposalID, policy.ForUpdate)
	return err
}

func (h *declineHandler) Apply(ctx context.Context, exec bentopg.Executor, dec authorization.Decision) (action.Outcome, error) {
	scope, now := scopeOf(ctx), h.s.Clock.Now()
	switch {
	case h.p == nil || !h.p.SeenBy(dec):
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/proposal_id", "")
	case h.p.RowVersion != h.cmd.ExpectedVersion:
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	case h.p.Status != proposal.StatusPending || h.p.Sends > 0:
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/proposal_id", "Only a request that waits for a person and was not sent is declined")
	}
	c, err := h.s.Registry.Lookup(scope.Tenant, h.p.Command, "/args/proposal_id")
	if err != nil {
		return action.Outcome{}, err
	}
	if err = answers(ctx, exec, dec, c, "/args/proposal_id"); err != nil {
		return action.Outcome{}, err
	}
	approved, err := approves(ctx, exec, scope, *h.p, now)
	if err != nil {
		return action.Outcome{}, err
	}
	if approved {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/proposal_id", "An approval grant was issued for it; revoke the grant first")
	}
	if err = proposal.Decline(ctx, exec, scope, *h.p, dec.Actor.ID, dec.Epoch, h.cmd.Reason, now); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: h.p.ProposalID, RowVersion: h.p.RowVersion + 1, Status: proposal.StatusDeclined}, nil
}
