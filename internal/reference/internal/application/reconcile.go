package application

import (
	"context"

	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/reference/api"
)

// request is the ledger identity of cmd: its name, its idempotency key and the business arguments
// its request hash covers. Importing a list version and reconciling an import both take it from
// here.
func request(cmd api.Command) (name, key string, args any) {
	switch c := cmd.(type) {
	case api.ImportScreeningList:
		key, c.IdempotencyKey = c.IdempotencyKey, ""
		return api.CommandImportScreeningList, key, c
	case api.ImportCountryProgrammes:
		return api.CommandImportCountryProgrammes, c.IdempotencyKey, canonicalImport(c)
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
