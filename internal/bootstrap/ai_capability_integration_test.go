//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// serving returns a runner of the agents with the scripted model called name in the companies, at skew from the real
// time, that has said which bundles it serves.
func (w *agentWorld) serving(name string, skew time.Duration, agents []string, companies ...string) *execution.Runner {
	w.t.Helper()
	cfg := ai.RunnerConfig{Agents: agents, Model: model.NewScripted(name, done("好")), Profile: execution.ScriptedProfile(name),
		Budget: execution.Q01DefaultBudget(), Sources: w.c.EVD}
	for _, c := range companies {
		cfg.Scopes = append(cfg.Scopes, w.scope(c))
	}
	r, err := w.c.AI.Runner(cfg)
	w.must(err)
	r.Clock, r.Evidence.Clock = skewClock(skew), skewClock(skew)
	w.must(r.Init(context.Background()))
	return r
}

// A person who writes an AI task, a delegation or an approval must name a bundle and capabilities: GET /ai/bundles
// lists what the runners say they serve the company with, for each agent, the newest of each bundle marked, and
// GET /ai/capabilities what an agent can be let do there. An industry bundle and its capabilities are there only while
// the company has the plugin active. What the lists say, task.create and ai.delegation.grant take.
func TestAPersonReadsWhatAnAgentCanBeLetDoAndWithWhichBundle(t *testing.T) {
	w := newAgentWorld(t, false)
	w.enableApparel()
	const second = "agent.second"
	first := w.serving("scripted-q01-v1", -2*time.Hour, []string{agentID, second}, "company.A")
	upgraded := w.serving("scripted-q01-v2", -time.Hour, []string{agentID}, "company.A")
	const served, capable = apiRoot + "/ai/bundles", apiRoot + "/ai/capabilities"
	l := newListProof(t, w.world, "east", "ai.own", "ai.mate", "ai.read", "ai.audit")

	everyone := func(row) bool { return true }
	l.prove(t, provedList{route: served, rows: "bundles", at: "first_served_at", command: "ai/ai.execution_bundle.list",
		id: func(r row) string {
			return r["agent_id"].(string) + " " + r["bundle_id"].(string) + " " + r["model"].(string)
		},
		sees:    map[string]func(row) bool{"own": everyone, "team": everyone, "no data": everyone},
		filters: map[string]func(row) bool{"newest=true": is("newest", true)}})
	newest := func(c *client) map[string]string {
		t.Helper()
		status, body := c.do(http.MethodGet, served+"?newest=true", nil)
		if status != http.StatusOK {
			t.Fatalf("bundles: %d %v", status, body)
		}
		out := map[string]string{}
		rows, _ := body["bundles"].([]any)
		for _, r := range rows {
			out[r.(row)["agent_id"].(string)+" "+r.(row)["bundle_id"].(string)] = r.(row)["model"].(string)
		}
		return out
	}
	expect := func(what string, got map[string]string, first, upgraded string) {
		t.Helper()
		want := map[string]string{agentID + " q01.agent": upgraded, agentID + " q01.agent.apparel": upgraded,
			second + " q01.agent": first, second + " q01.agent.apparel": first}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: the newest bundle of %s names %q, want %q", what, k, got[k], v)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s: newest %v", what, got)
		}
	}
	expect("after the upgrade", newest(l.reader), "scripted-q01-v1", "scripted-q01-v2")
	manifest := plugin.ApparelManifest()
	industry := oneOf(l.reader, served, "bundles", func(r row) bool { return r["bundle_id"] == "q01.agent.apparel" && r["agent_id"] == second })
	if ref, _ := first.RefOf(execution.ApparelBundleID); industry["sha256"] != ref.SHA256 || industry["newest"] != true ||
		industry["first_served_at"] != industry["last_served_at"] ||
		industry["plugins"].([]any)[0].(row)["plugin_id"] != manifest.ID || industry["plugins"].([]any)[0].(row)["version"] != manifest.Version {
		t.Errorf("the apparel bundle of %s: %v", second, industry)
	}

	// A runner says it again once a minute has passed, not before: the one that runs on is served last, whatever was
	// upgraded in between and rolled back.
	pass := func(r *execution.Runner, skew time.Duration) {
		t.Helper()
		r.Clock, r.Evidence.Clock = skewClock(skew), skewClock(skew)
		_, err := r.Pass(context.Background())
		w.must(err)
	}
	pass(upgraded, -time.Hour+50*time.Second)
	if r := oneOf(l.reader, served, "bundles", is("model", "scripted-q01-v2")); r["first_served_at"] != r["last_served_at"] {
		t.Errorf("said again within a minute: %v", r)
	}
	pass(first, -time.Minute)
	expect("after the way back", newest(l.reader), "scripted-q01-v1", "scripted-q01-v1")
	if r := oneOf(l.reader, served, "bundles", is("model", "scripted-q01-v1")); r["first_served_at"].(string) >= r["last_served_at"].(string) {
		t.Errorf("served on: %v", r)
	}
	for name, sql := range map[string]string{
		"served first at another time": `UPDATE brant_ai.bundle_service SET first_served_at = first_served_at - interval '1 hour'`,
		"served last before that":      `UPDATE brant_ai.bundle_service SET last_served_at = last_served_at - interval '1 second'`,
		"another agent's":              `UPDATE brant_ai.bundle_service SET agent_id = 'agent.third'`,
		"deleted":                      `DELETE FROM brant_ai.bundle_service`,
	} {
		if w.asOwner(sql) == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// A company without the plugin is served the platform's own bundle alone, and an agent can do there what that allows.
	other := l.others["another company"]
	w.serving("scripted-q01-v1", 0, []string{agentID}, "company.B")
	if got := newest(other); len(got) != 1 || got[agentID+" q01.agent"] == "" {
		t.Errorf("company B is served %v", got)
	}
	l.unpaged(t, capable, "ai/ai.capability.list", nil, "")
	capabilities := func(c *client) (own, apparel map[string]row) {
		t.Helper()
		status, body := c.do(http.MethodGet, capable, nil)
		if status != http.StatusOK {
			t.Fatalf("capabilities: %d %v", status, body)
		}
		own, apparel = map[string]row{}, map[string]row{}
		for _, v := range body["capabilities"].([]any) {
			r := v.(row)
			switch r["plugin_id"] {
			case nil:
				own[r["command"].(string)] = r
			case manifest.ID:
				apparel[r["command"].(string)] = r
			}
		}
		return own, apparel
	}
	own, apparel := capabilities(l.reader)
	if len(own) != 23 || len(apparel) != 23 {
		t.Errorf("%d capabilities, %d of the apparel plugin", len(own), len(apparel))
	}
	for command, want := range map[string]row{
		"rfq.get":        {"side_effect": "read", "needs_approval_grant": false, "permission": "inq.read"},
		"rfq.save_draft": {"side_effect": "draft", "needs_approval_grant": false, "permission": "rfq.save_draft"},
		"order.prepare":  {"side_effect": "submit", "needs_approval_grant": true, "permission": "order.prepare"},
	} {
		for member, value := range want {
			if own[command][member] != value || apparel[command][member] != value {
				t.Errorf("%s: %s is %v and %v, want %v", command, member, own[command][member], apparel[command][member], value)
			}
		}
	}
	if own, apparel = capabilities(other); len(own) != 23 || len(apparel) != 0 {
		t.Errorf("company B: %d capabilities, %d of the apparel plugin", len(own), len(apparel))
	}
	stranger := l.caller(w.scope("company.A"), "ai.nobody", "company", "", []string{"tsk.read"})
	for _, path := range []string{served, capable} {
		status, body := stranger.do(http.MethodGet, path, nil)
		refused(t, "without ai.read "+path, status, body, kernel.CodePermissionDenied)
	}

	// The names are those the commands take: the newest bundle runs the task, every capability can be delegated.
	bundle := oneOf(l.reader, served+"?newest=true", "bundles", func(r row) bool { return r["bundle_id"] == "q01.agent" && r["agent_id"] == agentID })
	w.aiTask("task.named", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil,
		&tskapi.BundleRef{BundleID: bundle["bundle_id"].(string), SHA256: bundle["sha256"].(string)}, evdapi.CommandRegisterSource)
	if res := w.turnOn(first, "task.named"); res.ModelCalls != 1 || res.Paused != "" {
		t.Errorf("a task of the newest bundle: %+v", res)
	}
	own, _ = capabilities(l.reader)
	var commands []string
	for command := range own {
		commands = append(commands, command)
	}
	slices.Sort(commands)
	_, err := w.c.AI.GrantDelegation(w.clerk, policy.GrantDelegation{IdempotencyKey: w.key(), DelegationID: "del.every", AgentID: agentID,
		TaskID: "task.named", Capabilities: commands, Autonomy: "submit", ExpiresAt: time.Now().Add(time.Hour)})
	w.must(err)

	// The plugin disabled: its capabilities are gone, and a runner no longer says that it serves its bundle.
	_, err = w.c.EXT.EnterReadOnly(w.author, plugin.EnterReadOnlyPlugin{IdempotencyKey: w.key(), PluginID: manifest.ID})
	w.must(err)
	if _, apparel = capabilities(l.reader); len(apparel) != 23 {
		t.Errorf("while the plugin drains: %d capabilities of it", len(apparel))
	}
	_, err = w.c.EXT.Disable(w.author, plugin.DisablePlugin{IdempotencyKey: w.key(), PluginID: manifest.ID})
	w.must(err)
	if _, apparel = capabilities(l.reader); len(apparel) != 0 {
		t.Errorf("after the plugin was disabled: %d capabilities of it", len(apparel))
	}
	before := oneOf(l.reader, served, "bundles", func(r row) bool { return r["bundle_id"] == "q01.agent.apparel" && r["model"] == "scripted-q01-v1" })
	pass(first, time.Hour)
	if after := oneOf(l.reader, served, "bundles", func(r row) bool { return r["bundle_id"] == "q01.agent.apparel" && r["model"] == "scripted-q01-v1" }); after["last_served_at"] != before["last_served_at"] {
		t.Errorf("a disabled plugin's bundle is still served: %v", after)
	}
}
