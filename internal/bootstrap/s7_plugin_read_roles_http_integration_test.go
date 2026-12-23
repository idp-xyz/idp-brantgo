//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"testing"

	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The owner's decision of 2026-12-02 (for the workbench, WBS S7-06), on the composed process with OIDC
// access tokens and every actor holding its role template the way a tenant assigns it
// (bootstrap.Platform.AssignRoles, which brant-admin assign calls):
//
//   - a holder of each of the fifteen templates a person holds reads GET /ext/plugins, and reads
//     the state the administrator set (disabled, then active, then draining_readonly);
//   - none but the administrator turns the plugin on, to read-only or off: each of the three
//     commands answers the fourteen others 403 PERMISSION_DENIED and changes nothing;
//   - the Q01 AI execution identity (ai_q01_agent), whose template the decision leaves as it was,
//     is refused the read.
//
// The template catalog itself is pinned by authorization.TestEveryHumanTemplateReadsThePluginState.
func TestEveryHumanTemplateReadsThePluginStateAndOnlyTheAdministratorChangesIt(t *testing.T) {
	w := newWorld(t)
	base, is := e2eListen(t, w.platform, false)
	clients := map[string]*client{}
	var humans []string
	for i, tpl := range authorization.Templates() {
		kind := kernel.ActorHuman
		if tpl.Code == "ai_q01_agent" {
			kind = kernel.ActorAI
		} else {
			humans = append(humans, tpl.Code)
		}
		id := "holder." + tpl.Code
		if _, err := w.platform.AssignRoles(context.Background(), w.scope("company.A"), kernel.ActorRef{Kind: kind, ID: id}, []string{tpl.Code},
			authorization.DataScopeOwn, ""); err != nil {
			t.Fatal(err)
		}
		clients[tpl.Code] = e2eWho(t, base, w.tenant, is, id, string(kind), 100*i)
	}
	if len(humans) != 15 {
		t.Fatalf("%d templates a person holds: %v", len(humans), humans)
	}
	// Every person reads the same state, and that the administrator brought the plugin into it just now; before the first
	// plugin.enable nobody did.
	last := ""
	read := func(want string, changed bool) {
		t.Helper()
		before := last
		for _, code := range humans {
			status, out := clients[code].do(http.MethodGet, "/api/brant/v1/ext/plugins", nil)
			if status != http.StatusOK || out["ok"] != true {
				t.Errorf("%s reads /ext/plugins: %d %v", code, status, out)
				continue
			}
			var got map[string]any
			for _, p := range brcList(out["plugins"]) {
				if brcDig(p, "plugin_id") == plugin.ApparelPluginID {
					got = brcMap(p)
				}
			}
			by, _ := brcDig(got, "updated_by", "id").(string)
			last, _ = got["updated_at"].(string)
			if got["status"] != want || (last > before) != changed || (by == "holder.administrator") != (last != "") {
				t.Errorf("%s reads industry.apparel as %v, want %s, changed since %q: %v", code, got, want, before, changed)
			}
		}
	}
	// No one but the administrator carries out command; the activation rows stay as they were.
	refused := func(command string) {
		t.Helper()
		rows := w.count("company.A", "brant_ext.plugin_activation")
		for _, code := range humans {
			if code == "administrator" {
				continue
			}
			status, out := clients[code].try("ext", plugin.Contract, command, map[string]any{"plugin_id": plugin.ApparelPluginID})
			if status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied || out["ok"] != false {
				t.Errorf("%s runs %s: %d %v", code, command, status, out)
			}
		}
		if n := w.count("company.A", "brant_ext.plugin_activation"); n != rows {
			t.Errorf("%s by the others: %d activation rows, were %d", command, n, rows)
		}
	}
	admin := clients["administrator"]

	read(plugin.StatusDisabled, false)
	refused(plugin.CommandEnable)
	read(plugin.StatusDisabled, false)
	if out := admin.command("ext", plugin.Contract, plugin.CommandEnable, map[string]any{"plugin_id": plugin.ApparelPluginID}); out["status"] != plugin.StatusActive {
		t.Fatalf("the administrator's plugin.enable: %v", out)
	}
	read(plugin.StatusActive, true)
	refused(plugin.CommandEnterReadOnly)
	read(plugin.StatusActive, false)
	if out := admin.command("ext", plugin.Contract, plugin.CommandEnterReadOnly, map[string]any{"plugin_id": plugin.ApparelPluginID}); out["status"] != plugin.StatusDraining {
		t.Fatalf("the administrator's plugin.enter_readonly: %v", out)
	}
	read(plugin.StatusDraining, true)
	refused(plugin.CommandDisable)
	read(plugin.StatusDraining, false)
	if out := admin.command("ext", plugin.Contract, plugin.CommandDisable, map[string]any{"plugin_id": plugin.ApparelPluginID}); out["status"] != plugin.StatusDisabled {
		t.Fatalf("the administrator's plugin.disable: %v", out)
	}
	read(plugin.StatusDisabled, true)

	// The agent's template is not a job a person holds: it reads no plugin state.
	status, out := clients["ai_q01_agent"].do(http.MethodGet, "/api/brant/v1/ext/plugins", nil)
	if status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
		t.Fatalf("the Q01 agent reads /ext/plugins: %d %v", status, out)
	}
}
