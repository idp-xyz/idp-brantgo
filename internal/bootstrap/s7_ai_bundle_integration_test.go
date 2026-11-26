//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The ExecutionBundle's plugin fingerprint and the apparel task profile on PostgreSQL 16 (WBS S7-04,
// unit s7-04-ai; ADR-BR-EXT-006; apparel design 7.1, 7.2; CT14).

// baseQ01BundleSHA256 is the hash of the generic Q01 bundle with the scripted profile and the
// default budget as it was on the tree before S7-04 (base 8005df9): what a generic AI task in
// flight recorded. internal/ai/execution pins the same value.
const baseQ01BundleSHA256 = "145cf2ae0bfa319c568745adfdb43f49fd849f56432ee307da32dc5776251c21"

func apparelRef(t *testing.T, r *execution.Runner) *tskapi.BundleRef {
	t.Helper()
	ref, ok := r.RefOf(execution.ApparelBundleID)
	if !ok {
		t.Fatalf("the runner serves no %s among %v", execution.ApparelBundleID, r.Refs())
	}
	return &tskapi.BundleRef{BundleID: ref.BundleID, SHA256: ref.SHA256}
}

// upgradedRunner is the runner of a process whose apparel plugin is version: the same capabilities
// and model, the apparel bundle fingerprinting that plugin version.
func (w *agentWorld) upgradedRunner(m model.Port, version string) *execution.Runner {
	w.t.Helper()
	cfg := ai.RunnerConfig{Scopes: []kernel.Scope{w.scope("company.A")}, Agents: []string{agentID}, Model: m,
		Profile: execution.ScriptedProfile("scripted-q01-v1"), Budget: execution.Q01DefaultBudget(), Sources: w.c.EVD}
	r, err := w.c.AI.Runner(cfg)
	w.must(err)
	industry := w.c.AI.Industry[0]
	industry.Registration.Manifest.Version = version
	r.Profiles[0].Bundle, r.Profiles[0].Prompt, err = execution.IndustryBundle(industry.Registry, industry.Registration, cfg.Profile, cfg.Budget)
	w.must(err)
	w.must(r.Init(context.Background()))
	return r
}

func (w *agentWorld) pausedIncompatible(res execution.TurnResult, task, at string) {
	w.t.Helper()
	v := w.taskView(task)
	if res.Paused != tskapi.PauseConflict || res.ModelCalls != 0 || res.ToolCalls != 0 || v.Lifecycle != tskapi.StatePaused || v.Pause == nil ||
		!strings.Contains(v.Pause.Reason, "EXECUTION_BUNDLE_INCOMPATIBLE at "+at) || len(w.ledger(task)) != 0 {
		w.t.Fatalf("%s: turn %+v, lifecycle %s, pause %+v, %d ledger rows", task, res, v.Lifecycle, v.Pause, len(w.ledger(task)))
	}
}

// ADR-BR-EXT-006 and APP-T09, first half (CT14): a task started under one plugin version and
// resumed under another stops before any model call with EXECUTION_BUNDLE_INCOMPATIBLE; so does a
// task whose bundle names another plugin version than the company activated. A generic task that
// recorded the bundle hash of the tree before this change is run as before, by either runner.
func TestAnApparelTaskStopsWhenThePluginIsNotTheOneItStartedUnderAPPT09(t *testing.T) {
	w := newAgentWorld(t, false)
	w.enableApparel()
	m := model.NewScripted("scripted-q01-v1", done("一"), done("二"), done("三"))
	r := w.runner(m)
	if got := r.Ref(); got.BundleID != "q01.agent" || got.SHA256 != baseQ01BundleSHA256 {
		t.Fatalf("the generic bundle is %s %s, the tree before S7-04 had %s", got.BundleID, got.SHA256, baseQ01BundleSHA256)
	}
	old := apparelRef(t, r)
	if old.BundleID != "q01.agent.apparel" || old.SHA256 == baseQ01BundleSHA256 {
		t.Fatalf("apparel bundle %+v", old)
	}

	// A generic task in flight: it names the hash a task created before this change recorded.
	w.aiTask("task.generic", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil,
		&tskapi.BundleRef{BundleID: "q01.agent", SHA256: baseQ01BundleSHA256}, evdapi.CommandRegisterSource)
	// An apparel task under the installed plugin runs, and its bundle is recorded with the fingerprint.
	w.aiTask("task.apparel", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil, old, evdapi.CommandRegisterSource)
	if res := w.turnOn(r, "task.apparel"); res.ModelCalls != 1 || !res.Verified || res.Paused != "" {
		t.Fatalf("apparel task under its own plugin version: %+v", res)
	}
	if calls := w.ledger("task.apparel"); len(calls) != 1 || calls[0].Bundle.BundleID != old.BundleID || calls[0].Bundle.SHA256 != old.SHA256 {
		t.Fatalf("ledger of the apparel task: %+v", calls)
	}
	recorded, err := w.c.AI.ExecutionBundle(w.clerk, executionevidence.Ref{BundleID: old.BundleID, SHA256: old.SHA256})
	w.must(err)
	manifest := plugin.ApparelManifest()
	if len(recorded.Plugins) != 1 || recorded.Plugins[0] != (executionevidence.PluginRef{ID: manifest.ID, Version: "0.1.0",
		ContractVersion: manifest.ContractVersion, ManifestSHA256: manifest.SHA256()}) || recorded.TaskProfile != "task.profile.apparel.q01@0.1.0" {
		t.Fatalf("recorded apparel bundle: %+v", recorded)
	}
	// migrations/ai/000006: plugins_json restates the hashed content and a recorded bundle never changes.
	for name, sql := range map[string]string{
		"plugins_json rewritten": `UPDATE brant_ai.execution_bundle SET plugins_json = '[]'::jsonb WHERE bundle_id = 'q01.agent.apparel'`,
		"a plugin added to the generic bundle": `UPDATE brant_ai.execution_bundle SET plugins_json = '[{"id":"industry.apparel"}]'::jsonb
			WHERE bundle_id = 'q01.agent'`,
		"a row whose column is not its content": `INSERT INTO brant_ai.execution_bundle (tenant_id, company_id, bundle_id, sha256, content, plugins_json,
			recorded_by_id, recorded_at) SELECT tenant_id, company_id, 'q01.agent.copy', sha256, content, '[]'::jsonb, recorded_by_id, recorded_at
			FROM brant_ai.execution_bundle WHERE bundle_id = 'q01.agent.apparel'`,
	} {
		if err := w.asOwner(sql); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := w.asOwner(`DO $$ BEGIN
		IF (SELECT count(*) FROM brant_ai.execution_bundle WHERE bundle_id = 'q01.agent' AND plugins_json = '[]'::jsonb AND NOT content ? 'plugins') <> 1
			OR (SELECT jsonb_array_length(plugins_json) FROM brant_ai.execution_bundle WHERE bundle_id = 'q01.agent.apparel') <> 1 THEN
			RAISE EXCEPTION 'plugins_json is not what the bundles name';
		END IF; END $$`); err != nil {
		t.Fatal(err)
	}

	// The process is upgraded to plugin 0.2.0 while the task is in flight (it is resumed to running).
	w.aiTask("task.apparel.old", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil, old, evdapi.CommandRegisterSource)
	upgraded := w.upgradedRunner(m, "0.2.0")
	next := apparelRef(t, upgraded)
	if next.SHA256 == old.SHA256 || upgraded.Ref() != r.Ref() {
		t.Fatalf("after the upgrade: apparel %s (was %s), generic %v (was %v)", next.SHA256, old.SHA256, upgraded.Ref(), r.Ref())
	}
	left := m.Remaining()
	w.pausedIncompatible(w.turnOn(upgraded, "task.apparel.old"), "task.apparel.old", "/execution_bundle/sha256")
	// A task that names the new bundle while the company still has 0.1.0 activated: the activation is
	// not the bundle's plugin, and nothing is asked of a model either.
	w.aiTask("task.apparel.new", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil, next, evdapi.CommandRegisterSource)
	w.pausedIncompatible(w.turnOn(upgraded, "task.apparel.new"), "task.apparel.new", "/execution_bundle/plugins/industry.apparel")
	if m.Remaining() != left {
		t.Fatal("a model was asked for a task of another plugin version")
	}
	if _, err = w.c.AI.ExecutionBundle(w.clerk, executionevidence.Ref{BundleID: next.BundleID, SHA256: next.SHA256}); err == nil {
		t.Fatal("the bundle of a plugin version the company did not activate was recorded for it")
	}
	// The generic task in flight is run by the upgraded process as by the old one.
	if res := w.turnOn(upgraded, "task.generic"); res.ModelCalls != 1 || res.Paused != "" || !res.Verified {
		t.Fatalf("generic task after the plugin upgrade: %+v", res)
	}
}

// Design 7.1 with the task profile (WBS S7-04): a company without the plugin has no apparel task
// and holds no apparel bundle; a draining plugin takes no new AI task and lets the one in flight
// go on; plugin.disable is refused while an apparel task is open (PLUGIN_IN_USE).
func TestApparelTasksFollowThePluginsLifecycle(t *testing.T) {
	w := newAgentWorld(t, false)
	m := model.NewScripted("scripted-q01-v1", done("一"), done("二"))
	r := w.runner(m)
	ref := apparelRef(t, r)
	create := func(id string) error {
		_, err := w.c.TSK.CreateTask(w.clerk, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: id, GoalCode: tskapi.GoalQuoteReady,
			ControlMode: tskapi.ModeAI, AgentID: agentID, Target: tskapi.Target{CustomerID: "customer.1"}, ExecutionBundle: ref})
		return err
	}
	// The plugin is not enabled: no apparel task, and the scope holds the generic bundle only.
	w.want(create("task.none"), plugin.CodePluginNotEnabled)
	if _, err := w.c.AI.ExecutionBundle(w.clerk, executionevidence.Ref{BundleID: ref.BundleID, SHA256: ref.SHA256}); err == nil {
		t.Fatal("a company without the plugin holds the apparel bundle")
	}
	if _, err := w.c.AI.ExecutionBundle(w.clerk, r.Ref()); err != nil {
		t.Fatalf("the generic bundle: %v", err)
	}
	w.enableApparel()
	w.aiTask("task.flight", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil, ref, evdapi.CommandRegisterSource)
	_, err := w.c.EXT.EnterReadOnly(w.author, plugin.EnterReadOnlyPlugin{IdempotencyKey: w.key(), PluginID: plugin.ApparelPluginID})
	w.must(err)
	// Draining: no new apparel task, the one in flight is still run, and the plugin cannot be disabled under it.
	w.want(create("task.late"), plugin.CodePluginNotEnabled)
	_, err = w.c.EXT.Disable(w.author, plugin.DisablePlugin{IdempotencyKey: w.key(), PluginID: plugin.ApparelPluginID})
	w.want(err, plugin.CodePluginInUse)
	if res := w.turnOn(r, "task.flight"); res.ModelCalls != 1 || res.Paused != "" || res.Lifecycle != tskapi.StateWaitingInput {
		t.Fatalf("the task in flight while the plugin drains: %+v", res)
	}
	_, err = w.c.EXT.Disable(w.author, plugin.DisablePlugin{IdempotencyKey: w.key(), PluginID: plugin.ApparelPluginID})
	w.want(err, plugin.CodePluginInUse)
	// Once the task has ended nothing of the profile is open and the plugin is disabled.
	v := w.taskView("task.flight")
	_, err = w.c.TSK.CancelTask(w.clerk, tskapi.CancelTask{IdempotencyKey: w.key(), TaskID: "task.flight", ExpectedVersion: v.TaskVersion, Reason: "插件停用"})
	w.must(err)
	// The runner completes the stop barrier of the cancelled task, whatever the plugin's state.
	if res := w.turnOn(r, "task.flight"); res.Lifecycle != tskapi.StateCancelled {
		t.Fatalf("the cancelled apparel task: %+v", res)
	}
	_, err = w.c.EXT.Disable(w.author, plugin.DisablePlugin{IdempotencyKey: w.key(), PluginID: plugin.ApparelPluginID})
	if err != nil {
		t.Fatalf("plugin.disable with no apparel task open: %v", err)
	}
	// A generic task is created and run whatever the plugin's state.
	w.aiTask("task.generic", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil, bundleRef(r), evdapi.CommandRegisterSource)
	if res := w.turnOn(r, "task.generic"); res.ModelCalls != 1 || res.Paused != "" {
		t.Fatalf("generic task with the plugin disabled: %+v", res)
	}
}

// Design 7.2 (task.profile.v1, action.provider.v1, context.provider.v1, industry.semantics.v1) through
// the runner: an agent of the apparel profile is given the apparel instruction and vocabulary and
// the industry context with its freshness; its RFQ draft is an apparel RFQ although it names no
// profile; its tools offer the cost BOM citation and the sourcing mode; the same call under the
// generic profile drafts a generic RFQ; and the same intent with other content is
// IDEMPOTENCY_PAYLOAD_CONFLICT (APP-T08).
func TestAnApparelAgentIsToldTheVocabularyAndTheContextAndDraftsApparel(t *testing.T) {
	w := newAgentWorld(t, false)
	w.enableApparel()
	w.apparelDraft() // rfq.apparel with its costing and style, without a sample approval
	rfq := func(id string) inqapi.SaveRfq {
		return inqapi.SaveRfq{RfqID: id, CustomerID: "customer.1", ContactID: "contact.1", SourceIDs: []string{"src.1"}, UnresolvedFields: []string{},
			Lines: []inqapi.RfqLine{{LineID: "L1", SkuID: "sku.1", Quantity: "24", UOM: "PCS", SourceID: "src.1", Locator: "第1段"}}}
	}
	args := func(id string) map[string]any {
		return map[string]any{"RfqID": id, "CustomerID": "customer.1", "ContactID": "contact.1", "SourceIDs": []string{"src.1"},
			"Lines": []map[string]any{{"LineID": "L1", "SkuID": "sku.1", "Quantity": "24", "UOM": "PCS", "SourceID": "src.1", "Locator": "第1段"}}}
	}
	m := model.NewScripted("scripted-q01-v1", calls(tc("c1", inqapi.CommandSaveRfq, args("rfq.agent.apparel"))), done("询价草稿已保存。"),
		calls(tc("c2", inqapi.CommandSaveRfq, args("rfq.agent.generic"))), done("询价草稿已保存。"))
	r := w.runner(m)
	w.aiTask("task.app", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1", RfqID: "rfq.apparel"}, nil, apparelRef(t, r), inqapi.CommandSaveRfq,
		cstapi.CommandSaveScenario)
	res := w.turnOn(r, "task.app")
	if res.ModelCalls != 2 || len(res.Receipts) != 1 || res.Receipts[0].Stage != execution.Verified || len(res.Refusals) != 0 {
		for _, c := range w.ledger("task.app") {
			t.Logf("call %s %s %s at %s: %s", c.Kind, c.ToolCommand, c.Code, c.RefusalPath, c.RefusalReason)
		}
		t.Fatalf("apparel turn %+v", res)
	}
	saved, err := w.c.INQ.GetRfq(w.clerk, "rfq.agent.apparel")
	w.must(err)
	if saved.DocumentProfile != "apparel" {
		t.Fatalf("the apparel agent's RFQ draft is %q", saved.DocumentProfile)
	}
	// What the model was sent: the apparel prompt, the industry facts, the apparel tools.
	first := m.Requests()[0]
	prompt, facts := first.Messages[0].Content, first.Messages[1].Content
	if !strings.HasPrefix(prompt, execution.Q01Prompt) || !strings.Contains(prompt, "This task is an apparel inquiry") || !strings.Contains(prompt, "产前样") {
		t.Fatal("the apparel agent was not sent the apparel instruction and vocabulary")
	}
	var told struct {
		Industry struct {
			Profile     string `json:"profile"`
			TaskProfile string `json:"task_profile"`
			Plugin      string `json:"plugin"`
			Context     []struct {
				Subject, Key, Freshness, Reason string
				Values                          map[string]string
			} `json:"context"`
		} `json:"industry"`
	}
	w.must(json.Unmarshal([]byte(facts), &told))
	got := map[string]string{}
	for _, c := range told.Industry.Context {
		got[c.Subject] = c.Freshness + " " + c.Reason
	}
	// The style matrix and the cost BOM were read and are current; no read tells an agent the sample
	// approvals of a SKU, so they are unconfirmed, never approved.
	if told.Industry.Profile != "apparel" || told.Industry.Plugin != "industry.apparel@0.1.0" || got[plugin.SubjectStyleMatrix] != "current " ||
		got[plugin.SubjectCostBOM] != "current " || got[plugin.SubjectSampleApproval] != "unconfirmed not_readable" {
		t.Fatalf("industry facts: %+v (%s)", got, facts)
	}
	var scenario *model.Tool
	for i, tool := range first.Tools {
		if tool.Name == cstapi.CommandSaveScenario {
			scenario = &first.Tools[i]
		}
	}
	if scenario == nil || !strings.Contains(string(scenario.Parameters), `"SourcingMode"`) || !strings.Contains(string(scenario.Parameters), `"CostBOMRef"`) {
		t.Fatal("the apparel agent's cost_scenario.save_draft does not offer the cost BOM citation and the sourcing mode")
	}

	// The same call under the generic profile: a generic RFQ, the Q01 prompt, no industry facts,
	// and a scenario tool without the two members.
	w.aiTask("task.gen", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1", RfqID: "rfq.apparel"}, nil, bundleRef(r), inqapi.CommandSaveRfq,
		cstapi.CommandSaveScenario)
	if res = w.turnOn(r, "task.gen"); len(res.Receipts) != 1 || len(res.Refusals) != 0 {
		t.Fatalf("generic turn %+v", res)
	}
	saved, err = w.c.INQ.GetRfq(w.clerk, "rfq.agent.generic")
	w.must(err)
	third := m.Requests()[2]
	if saved.DocumentProfile == "apparel" || third.Messages[0].Content != execution.Q01Prompt || strings.Contains(third.Messages[1].Content, `"industry"`) {
		t.Fatalf("the generic agent: RFQ profile %q, industry facts %v", saved.DocumentProfile, strings.Contains(third.Messages[1].Content, `"industry"`))
	}
	for _, tool := range third.Tools {
		if tool.Name == cstapi.CommandSaveScenario && strings.Contains(string(tool.Parameters), `"SourcingMode"`) {
			t.Fatal("the generic agent is offered the sourcing mode")
		}
	}

	// APP-T08: the same business intent with other content is refused, and nothing is sent.
	sends := 0
	step := func(quantity string) execution.Step {
		cmd := rfq("rfq.agent.intent")
		cmd.DocumentProfile, cmd.Lines[0].Quantity = "apparel", quantity
		return execution.Step{TaskID: "task.app", BusinessIntentID: "apparel.rfq.intent", Context: tskapi.TargetINQ, Command: cmd,
			Send: func(ctx context.Context, c any) (capability.Result, error) {
				sends++
				r, err := w.c.INQ.SaveRfq(ctx, c.(inqapi.SaveRfq))
				return capability.Result{Receipt: capability.Receipt(r), Detail: r}, err
			}}
	}
	if _, err = w.c.AI.RunStep(w.clerk, step("24")); err != nil {
		t.Fatalf("the first run of the intent: %v", err)
	}
	_, err = w.c.AI.RunStep(w.clerk, step("36"))
	w.want(err, kernel.CodeIdempotencyPayloadConflict)
	if sends != 1 {
		t.Fatalf("%d sends for one intent", sends)
	}
}
