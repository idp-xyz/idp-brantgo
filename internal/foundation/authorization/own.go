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
	p, err := identity.FromContext(ctx)
	if err == nil {
		err = p.Validate()
	}
	if err != nil {
		return Holding{}, errors.Join(kernel.Reject(kernel.CodePermissionDenied, "/", ""), err)
	}
	var h Holding
	err = bento.ScopeTransactor{DB: o.DB, Scope: p.Scope}.WithinTransaction(ctx, func(ctx context.Context) error {
		exec, err := o.DB.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		h, err = Authorizer{}.Qualify(ctx, exec, p.Actor.ID)
		return err
	})
	if err != nil {
		return Holding{}, err
	}
	if !h.Active || h.Actor.Kind != p.Actor.Kind {
		return Holding{}, kernel.Reject(kernel.CodePermissionDenied, "/", "")
	}
	return h, nil
}
