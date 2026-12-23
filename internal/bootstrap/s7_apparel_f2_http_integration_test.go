//go:build integration

package bootstrap_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// APP-T10, the F2 half (apparel plugin design 8.1; baseline F2), on the composed process with OIDC
// access tokens: an AI actor's token on each writing route the apparel plugin added for a human-only
// decision — approving and revoking a sample, confirming a style, verifying and withdrawing a cost
// BOM, deciding a substitution, and the three plugin lifecycle commands — and on its reconcile
// route, is refused 403 PERMISSION_DENIED before the body is read.
//
// The agent holds every permission, so the refusal is the transport's, not the authorizer's. That
// the body was not read is shown by a body that is no JSON at all: the agent's answer is still 403
// PERMISSION_DENIED, where a human sending the same bytes is told the request is not valid. A
// well-formed plugin.enable from the agent changes nothing: the plugin stays disabled. The route
// walk in internal/transport/httpapi covers every writing route in general; this names these.
func TestAnAIActorIsRefusedOnTheApparelHumanOnlyRoutesAPPT10(t *testing.T) {
	w := newWorld(t)
	grant := func(kind kernel.ActorKind, id string) {
		w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kind, ID: id}, Permissions: allPermissions,
			DataScope: "company", Team: "trade"})
	}
	grant(kernel.ActorAI, "agent.apparel")
	grant(kernel.ActorHuman, "admin.apparel")
	base, is := e2eListen(t, w.platform, false)
	post := func(kind, actor, path, body string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
		w.must(err)
		req.Header.Set("Authorization", "Bearer "+is.token(w.tenant, "company.A", actor, kind))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		w.must(err)
		defer resp.Body.Close()
		var out map[string]any
		if err = json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("POST %s as %s: %v", path, actor, err)
		}
		return resp.StatusCode, out
	}
	routes := []struct{ bc, contract, command string }{
		{"cat", catapi.Contract, "sample.approve"}, {"cat", catapi.Contract, "sample.revoke"}, {"cat", catapi.Contract, "item.confirm"},
		{"cat", catapi.Contract, catapi.CommandRetireItem},
		{"cst", cstapi.Contract, cstapi.CommandVerifyCostBOM}, {"cst", cstapi.Contract, cstapi.CommandWithdrawCostBOM},
		{"cst", cstapi.Contract, cstapi.CommandDecideSubstitution},
		{"ext", plugin.Contract, plugin.CommandEnable}, {"ext", plugin.Contract, plugin.CommandEnterReadOnly}, {"ext", plugin.Contract, plugin.CommandDisable},
	}
	const garbage = `this is not JSON {{{`
	for _, r := range routes {
		for _, path := range []string{"/api/brant/v1/" + r.bc + "/commands/" + r.command, "/api/brant/v1/" + r.bc + "/commands/" + r.command + "/reconcile"} {
			status, out := post("ai", "agent.apparel", path, garbage)
			if status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied || out["ok"] != false {
				t.Errorf("the agent on %s with a body that is no JSON: %d %v", path, status, out)
			}
			// The same bytes from a human are read, and refused for what they are.
			status, out = post("human", "admin.apparel", path, garbage)
			if status == http.StatusForbidden || out["code"] == kernel.CodePermissionDenied || out["ok"] != false {
				t.Errorf("the human on %s with a body that is no JSON: %d %v", path, status, out)
			}
		}
	}
	// A well-formed command the agent's grant would allow: refused all the same, and nothing changed.
	enable := `{"contract":"` + plugin.Contract + `","command":"plugin.enable","idempotency_key":"f2.enable","args":{"plugin_id":"` + plugin.ApparelPluginID + `"}}`
	status, out := post("ai", "agent.apparel", "/api/brant/v1/ext/commands/plugin.enable", enable)
	if status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
		t.Fatalf("the agent's plugin.enable: %d %v", status, out)
	}
	admin := e2eWho(t, base, w.tenant, is, "admin.apparel", "human", 0)
	state := func() any {
		_, list := admin.do(http.MethodGet, "/api/brant/v1/ext/plugins", nil)
		for _, p := range brcList(list["plugins"]) {
			if brcDig(p, "plugin_id") == plugin.ApparelPluginID {
				return brcDig(p, "status")
			}
		}
		return nil
	}
	if got := state(); got != plugin.StatusDisabled {
		t.Fatalf("after the agent's plugin.enable the plugin is %v", got)
	}
	if n := w.count("company.A", "brant_ext.plugin_activation"); n != 0 {
		t.Fatalf("the agent's plugin.enable left %d activation rows", n)
	}
	// The human's same command is carried out.
	status, out = post("human", "admin.apparel", "/api/brant/v1/ext/commands/plugin.enable", enable)
	if status != http.StatusOK || out["status"] != plugin.StatusActive || state() != plugin.StatusActive {
		t.Fatalf("the human's plugin.enable: %d %v", status, out)
	}
}
