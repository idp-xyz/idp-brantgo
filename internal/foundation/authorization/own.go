package authorization

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Own answers a caller what its own grant holds, so that a client shows it only the work it may do
// (owner 2026-12-22: the page 待我审批). It takes no actor: nobody reads another actor's permissions
// here. It is not audited, as it tells the caller nothing of the company's records, and it decides
// nothing: each command authorizes its caller again.
type Own struct {
	DB *bentopg.DB
}

// Permissions returns the grant of the Principal in ctx in its scope, or PERMISSION_DENIED when the
// Principal has no active grant of its kind there.
func (o Own) Permissions(ctx context.Context) (Holding, error) {
	var own Holding
	err := asCaller(ctx, o.DB, func(_ context.Context, _ bentopg.Executor, h Holding) error {
		own = h
		return nil
	})
	return own, err
}

// asCaller runs read in the scope of the Principal in ctx with the Principal's own active grant there; without
// one it answers PERMISSION_DENIED.
func asCaller(ctx context.Context, db *bentopg.DB, read func(context.Context, bentopg.Executor, Holding) error) error {
	p, err := identity.FromContext(ctx)
	if err == nil {
		err = p.Validate()
	}
	if err != nil {
		return errors.Join(kernel.Reject(kernel.CodePermissionDenied, "/", ""), err)
	}
	return bento.ScopeTransactor{DB: db, Scope: p.Scope}.WithinTransaction(ctx, func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		h, err := Authorizer{}.Qualify(ctx, exec, p.Actor.ID)
		if err != nil {
			return err
		}
		if !h.Active || h.Actor.Kind != p.Actor.Kind {
			return kernel.Reject(kernel.CodePermissionDenied, "/", "")
		}
		return read(ctx, exec, h)
	})
}
