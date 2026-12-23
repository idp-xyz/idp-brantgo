package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/tenantexit"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The exit of a tenant (WBS S8-04) is an operator's work on the database itself, as the owner role of the schemas
// (IDP_BRANT_MIGRATOR_DSN): it uses no context and no Platform. cmd/brant-admin reaches it through these names.
type (
	TenantExit          = tenantexit.Exit
	TenantExitRecord    = tenantexit.Record
	TenantCloseRequest  = tenantexit.CloseRequest
	TenantExportRequest = tenantexit.ExportRequest
	TenantEraseRequest  = tenantexit.EraseRequest
	TenantManifest      = tenantexit.Manifest
)

// MinTenantWaitingDays is the shortest waiting time a closing can name.
const MinTenantWaitingDays = tenantexit.MinWaitingDays

// OpenTenantExit connects as the owner role; say is told what the commands do.
func OpenTenantExit(ctx context.Context, dsn string, say func(format string, args ...any)) (*TenantExit, error) {
	return tenantexit.Open(ctx, dsn, say)
}

// VerifyTenantExport checks an export without a database.
func VerifyTenantExport(dir string) (*TenantManifest, string, error) { return tenantexit.Verify(dir) }

// Served returns what Remaining leaves of the scopes given with the program's flag, and logs how many it left out: a
// process that serves several tenants starts without those that have left. That nobody remains is an error.
func (p *Platform) Served(ctx context.Context, flag string, scopes []kernel.Scope, logger *slog.Logger) ([]kernel.Scope, error) {
	remaining, err := p.Remaining(ctx, scopes)
	if err != nil {
		return nil, err
	}
	if len(remaining) == 0 {
		return nil, errors.New("every tenant of " + flag + " has left")
	}
	if left := len(scopes) - len(remaining); left > 0 {
		logger.Warn("tenants that have left are not served: take their scopes out of "+flag, "scopes", left)
	}
	return remaining, nil
}

// Remaining returns those of scopes whose tenants have not left (closed or erased), so that one tenant's exit stops
// nothing for the others.
func (p *Platform) Remaining(ctx context.Context, scopes []kernel.Scope) (remaining []kernel.Scope, err error) {
	for _, scope := range scopes {
		_, err = p.inAuthority(ctx, scope, func(ctx context.Context, exec bentopg.Executor, _ authorization.Grants, _ time.Time) (int64, error) {
			left, err := authorization.Exited(ctx, exec, scope)
			if !left {
				remaining = append(remaining, scope)
			}
			return 0, err
		})
		if err != nil {
			return nil, err
		}
	}
	return remaining, nil
}
