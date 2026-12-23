package bootstrap

import (
	"context"
	"log/slog"
	"time"

	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/transport/taskclerk"
)

// TaskClerk assembles the task clerk of brant-worker -tasks for the companies scopes names
// (tenant/company pairs, comma-separated).
func (c *Contexts) TaskClerk(scopes string, logger *slog.Logger) (*taskclerk.Clerk, error) {
	served, err := ParseScopes(scopes)
	if err != nil {
		return nil, err
	}
	return &taskclerk.Clerk{Tasks: c.TSK, Goals: c.TRD, Scopes: served, Now: time.Now, Logger: logger}, nil
}

// ProvisionTaskClerkFor gives the task clerk's system actor system:tsk.clerk exactly
// taskclerk.Permissions with data scope company in one company (brant-admin tasks). It returns the
// company's authority epoch after the change.
func (p *Platform) ProvisionTaskClerkFor(ctx context.Context, tenant, company string) (int64, error) {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return 0, err
	}
	return p.Provision(ctx, Grant{Scope: scope, Actor: kernel.ActorRef{Kind: kernel.ActorSystem, ID: taskclerk.Actor},
		Permissions: taskclerk.Permissions, DataScope: authorization.DataScopeCompany})
}
