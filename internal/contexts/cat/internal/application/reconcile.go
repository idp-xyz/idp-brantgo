package application

import (
	"context"

	"go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// request is the ledger identity of cmd: its name, its idempotency key and the business arguments
// its request hash covers. Executing a command and reconciling it both take it from here. A member
// added to a command later is left out of the arguments when it is empty (its json tag in package
// api), so a request that does not state it keeps its hash.
func request(cmd api.Command) (name, key string, args any) {
	switch c := cmd.(type) {
	case api.SaveSku:
		return api.CommandSaveSku, c.IdempotencyKey, struct{ ID, Name, BaseUnit string }{c.SkuID, c.Name, c.BaseUnit}
	case api.ConfirmSku:
		return api.CommandConfirmSku, c.IdempotencyKey, struct {
			ID       string
			Evidence []string
		}{c.SkuID, c.EvidenceIDs}
	case api.ReviseSpec:
		return api.CommandReviseSpec, c.IdempotencyKey, struct{ ID, Reason string }{c.SkuID, c.Reason}
	case api.DeactivateSku:
		return api.CommandDeactivateSku, c.IdempotencyKey, struct{ ID, Reason string }{c.SkuID, c.Reason}
	case api.SaveItemCodeMapping:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandSaveItemCodeMapping, key, c
	case api.PublishItemCodeMapping:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandPublishItemCodeMapping, key, c
	case api.SaveDeclarationProfile:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandSaveDeclarationProfile, key, c
	case api.VerifyDeclarationProfile:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandVerifyDeclarationProfile, key, c
	case api.SaveItem:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandSaveItem, key, c
	case api.ConfirmItem:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandConfirmItem, key, c
	case api.RetireItem:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandRetireItem, key, c
	case api.SaveSample:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandSaveSample, key, c
	case api.ApproveSample:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandApproveSample, key, c
	case api.RevokeSample:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandRevokeSample, key, c
	}
	return "", "", nil
}

// Reconcile reports what became of cmd, sent earlier with its idempotency key, without executing
// it (api.Reconciler; contract 06, 动作对账).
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
	if r.Result != nil {
		receipt := api.Receipt(*r.Result)
		out.Receipt = &receipt
	}
	return out, nil
}
