package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// OpenProfile reports a non-terminal task of an industry task profile (WBS S7-04; apparel design
// 7.1): a task whose ExecutionBundle is the bundle of the profile's task profile (plugin.
// ProfileOfBundle: q01.agent.apparel for apparel) and that has not ended. plugin.disable asks
// before its own transaction and refuses while one is open (PLUGIN_IN_USE). Ended are completed,
// closed_unfulfilled, cancelled and failed. A task of the generic profile carries no plugin and
// never blocks one.
func (s Service) OpenProfile(ctx context.Context, profile string) (bool, error) {
	p, err := plugin.Canonical(profile, "/")
	if err != nil || p == plugin.ProfileGeneric {
		return false, err
	}
	var open bool
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		scope, _ := bento.ScopeFromContext(ctx)
		return exec.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM brant_tsk.business_task
			WHERE tenant_id = $1 AND company_id = $2 AND bundle_id = $3
			  AND lifecycle NOT IN ('completed', 'closed_unfulfilled', 'cancelled', 'failed'))`,
			string(scope.Tenant), string(scope.Company), plugin.TaskBundleID(plugin.TaskBundleBase, p)).Scan(&open)
	})
	return open, err
}

// requireProfile refuses a new task of an industry task profile while the profile's plugin is not
// active for the company (PLUGIN_NOT_ENABLED at the bundle; apparel design 7.1: a plugin that is
// draining or disabled takes no new AI task). It runs inside task.create's transaction after the
// task row is locked and the caller authorized, and holds the activation FOR SHARE until the task
// is written, so plugin.disable either sees the task or the task is refused.
func requireProfile(ctx context.Context, exec bentopg.Executor, bundleID string) error {
	p := plugin.ProfileOfBundle(bundleID)
	if p == plugin.ProfileGeneric {
		return nil
	}
	return plugin.RequireActive(ctx, exec, plugin.ApparelPluginID, string(p), "/args/execution_bundle/bundle_id")
}
