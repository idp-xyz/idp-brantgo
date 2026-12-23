package application

import (
	"context"
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// request is the ledger identity of cmd: its name, its idempotency key and the business arguments
// its request hash covers. Executing a command and reconciling it both take it from here.
func request(cmd api.Command) (name, key string, args any) {
	switch c := cmd.(type) {
	case api.SaveDraft:
		return api.CommandSaveDraft, c.IdempotencyKey, draftArgs(c)
	case api.DiscardDraft:
		return api.CommandDiscardDraft, c.IdempotencyKey, struct{ Kind, ID, Reason string }{c.Kind, c.ConfigID, c.Reason}
	case api.Publish:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandPublish, key, c
	case api.Retire:
		return api.CommandRetire, c.IdempotencyKey, struct{ Kind, ID, Reason string }{c.Kind, c.ConfigID, c.Reason}
	case api.IssueNumber:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandIssueNumber, key, c
	case api.CaptureSnapshot:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandCaptureSnapshot, key, c
	case api.AdvanceCounter:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandAdvanceCounter, key, c
	}
	return "", "", nil
}

// Reconcile reports what became of cmd, sent earlier with its idempotency key, without executing
// it (api.Reconciler; contract 06, 动作对账). When the key committed another request about a bank
// account, the answer does not name the account: which accounts a reader sees is decided by
// GetConfig's rules (accounts), not by the ledger. A committed request names what its sender
// already stated.
func (s Service) Reconcile(ctx context.Context, cmd api.Command) (api.Reconciliation, error) {
	name, key, args := request(cmd)
	if name == "" {
		return api.Reconciliation{}, kernel.Reject(kernel.CodeSchemaInvalid, "/command", "")
	}
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Reconciliation{}, err
	}
	r, err := s.Ledger.Reconcile(ctx, name, key, hash)
	if err != nil {
		return api.Reconciliation{}, err
	}
	out := api.Reconciliation{State: r.State, ActionID: r.ActionID, ObjectID: r.ObjectID}
	if r.State == kernel.ReconcilePayloadConflict && strings.HasPrefix(r.ObjectID, api.ObjectID(api.KindBankAccount, "")) {
		out.ActionID, out.ObjectID = "", ""
	}
	if r.Result != nil {
		receipt := api.Receipt(*r.Result)
		out.Receipt = &receipt
	}
	return out, nil
}
