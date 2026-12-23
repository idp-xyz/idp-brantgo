package authorization

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// MaxDisplayName is the most characters the name of an account holds.
const MaxDisplayName = 100

const (
	setDisplayName = `UPDATE brant_auth.actor_grant SET display_name = nullif($4, '')
		WHERE tenant_id = $1 AND company_id = $2 AND actor_id = $3`
	readDisplayNames = `SELECT actor_kind, actor_id, display_name FROM brant_auth.actor_grant
		WHERE tenant_id = $1 AND company_id = $2 AND display_name IS NOT NULL ORDER BY actor_id`
)

// SetName gives an actor's account the name its colleagues know it by; an empty name takes it away. An
// account that is closed can be named too: its records stay. The name is no authority, so the epoch
// stays as it is. It is a person's data: records, events, audit entries, logs and documents name a person
// by the actor ID, and the name goes into none of them. In a tenant that is leaving it stays as it was exported
// (ErrTenantExit).
func (Grants) SetName(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, actorID, name string) error {
	if name != "" && !validDisplayName(name) {
		return fmt.Errorf("%w: a name is 1 to %d characters without control characters or space at its ends", ErrInvalidPolicy, MaxDisplayName)
	}
	if err := refuseExit(ctx, exec, scope); err != nil {
		return err
	}
	tag, err := exec.Exec(ctx, setDisplayName, string(scope.Tenant), string(scope.Company), actorID, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s has no grant in %s", ErrForbidden, actorID, scope)
	}
	return nil
}

func validDisplayName(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= MaxDisplayName && strings.TrimSpace(name) == name &&
		!strings.ContainsFunc(name, unicode.IsControl)
}

// Named is an account of a company and the name its colleagues know it by.
type Named struct {
	Actor kernel.ActorRef
	Name  string
}

// Names answers the people of a company what its accounts are called, closed ones included, so that a page
// shows a name where a record holds a code. Accounts without a name are left out. Like Own it is not
// audited: it tells nothing of the company's records. Only a person reads it; no agent needs it.
type Names struct {
	DB *bentopg.DB
}

// Names returns the named accounts of the company of the Principal in ctx, in the order of their IDs, or
// PERMISSION_DENIED when the Principal is not a person with an active grant there.
func (n Names) Names(ctx context.Context) ([]Named, error) {
	var out []Named
	err := asCaller(ctx, n.DB, func(ctx context.Context, exec bentopg.Executor, h Holding) error {
		if h.Actor.Kind != kernel.ActorHuman {
			return kernel.Reject(kernel.CodePermissionDenied, "/", "")
		}
		scope, _ := bento.ScopeFromContext(ctx)
		rows, err := exec.Query(ctx, readDisplayNames, string(scope.Tenant), string(scope.Company))
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Named, error) {
			var a Named
			err := row.Scan(&a.Actor.Kind, &a.Actor.ID, &a.Name)
			return a, err
		})
		return err
	})
	return out, err
}
