package authorization

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ErrTenantExit reports a change of grants in a tenant that is being closed, is closed or is being erased.
var ErrTenantExit = errors.New("authorization: the tenant is leaving, its grants do not change")

// A tenant leaves through its record in brant_auth.tenant_exit, which foundation/tenantexit writes as the owner role.
// Closing it ends its grants, so every check of this package denies without knowing the record. What needs the record is
// what would open the tenant again (Provision, every change of a grant) and what writes without a grant (Exited).
const (
	currentExit = `SELECT state FROM brant_auth.tenant_exit WHERE tenant = $1 AND state IN ('closing', 'closed', 'erasing')`
	exited      = `SELECT EXISTS (SELECT 1 FROM brant_auth.tenant_exit
		WHERE tenant = $1 AND (state IN ('closed', 'erasing') OR (state = 'erased' AND NOT $2)))`
	suspendGrants = `UPDATE brant_auth.actor_grant SET active = false, changed_epoch = $4, changed_at = $5
		WHERE tenant_id = $1 AND company_id = $2 AND active AND actor_kind = ANY ($3)`
	resumeGrants = `UPDATE brant_auth.actor_grant SET active = true, changed_epoch = $4, changed_at = $5
		WHERE tenant_id = $1 AND company_id = $2 AND NOT active AND changed_epoch > $3`
)

// Exited reports whether scope belongs to a tenant that has left: closed, being erased, or erased and not provisioned
// again. What writes without an authorized command asks it in its own transaction, after its other locks: the entry a
// refused call leaves in an audit trail (foundation/action) and the AI layer's own records (ai/policy.WithinScope).
// It holds the scope's guard row FOR SHARE, so a closing waits for a writer that was let through.
func Exited(ctx context.Context, exec bentopg.Executor, scope kernel.Scope) (bool, error) {
	var epoch int64
	err := exec.QueryRow(ctx, lockScopeShared, string(scope.Tenant), string(scope.Company)).Scan(&epoch)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	// A statement of its own: its snapshot is younger than the lock and sees what the closing committed.
	var left bool
	err = exec.QueryRow(ctx, exited, string(scope.Tenant), err == nil).Scan(&left)
	return left, err
}

// refuseExit returns ErrTenantExit while an exit of scope's tenant is current.
func refuseExit(ctx context.Context, exec bentopg.Executor, scope kernel.Scope) error {
	var state string
	err := exec.QueryRow(ctx, currentExit, string(scope.Tenant)).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: %s is %s", ErrTenantExit, scope.Tenant, state)
}

// Suspend ends the active grants of kinds in scope for the closing of its tenant. It returns the scope's epoch after the
// call and how many grants ended.
func (Grants) Suspend(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, kinds []kernel.ActorKind, at time.Time) (epoch, ended int64, err error) {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	return changeAll(ctx, exec, scope, suspendGrants, names, at)
}

// Resume gives back the grants of scope that ended after the epoch after: those Suspend ended, for no other change is
// possible in between. It returns the scope's epoch after the call and how many grants are active again.
func (Grants) Resume(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, after int64, at time.Time) (epoch, resumed int64, err error) {
	return changeAll(ctx, exec, scope, resumeGrants, after, at)
}

func changeAll(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, change string, which any, at time.Time) (epoch, changed int64, err error) {
	tenant, company := string(scope.Tenant), string(scope.Company)
	if err = exec.QueryRow(ctx, lockScopeForChange, tenant, company).Scan(&epoch); err != nil {
		return 0, 0, err
	}
	tag, err := exec.Exec(ctx, change, tenant, company, which, epoch+1, kernel.Instant(at))
	if err != nil || tag.RowsAffected() == 0 {
		return epoch, 0, err
	}
	epoch, err = bump(ctx, exec, scope)
	return epoch, tag.RowsAffected(), err
}
