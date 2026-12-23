//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The AI layer's delegations, approval grants, proposals, AI accounts and task budgets over HTTP (S7-06): each list shows
// a person what its read by ID shows it and an agent what names it; an expired delegation or grant says so in its state
// and keeps the status it was recorded with; the budgets are those of the tasks TSK shows the caller, as the runner's own
// reservations count them.
func TestAILists(t *testing.T) {
	w := newAgentWorld(t, false)
	every := slices.Concat(allPermissions, tskPermissions, templatePermissions(t, "sales_clerk"))
	person := func(id, team string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), Permissions: every,
			DataScope: authorization.DataScopeCompany, Team: team})
	}
	own, mate, west := person("ai.own", "east"), person("ai.mate", "east"), person("ai.west", "west")
	second := w.provision(grantOf(w.trdWorld, "agent.second", kernel.ActorAI, "own", templatePermissions(t, "ai_q01_agent")...))
	w.provision(grantOf(w.trdWorld, "agent.gone", kernel.ActorAI, "own", "ai.read"))
	db, closeDB := w.helperDB()
	defer closeDB()
	w.must(policy.WithinScope(w.agent, db, w.scope("company.A"), func(ctx context.Context, exec bentopg.Executor) error {
		_, err := authorization.Grants{}.Revoke(ctx, exec, w.scope("company.A"), "agent.gone", time.Now())
		return err
	}))

	agents := map[string]string{"task.1": agentID, "task.2": "agent.second", "task.3": agentID, "task.4": agentID}
	for id, by := range map[string]context.Context{"task.1": own, "task.2": mate, "task.3": west, "task.4": own} {
		_, err := w.c.TSK.CreateTask(by, tskapi.CreateTask{IdempotencyKey: w.key(), TaskID: id, GoalCode: tskapi.GoalQuoteReady,
			ControlMode: tskapi.ModeAI, AgentID: agents[id], Target: tskapi.Target{CustomerID: "customer.1"}})
		w.must(err)
	}

	// Delegations: two active, one that expires while the test runs, one revoked.
	day, soon := time.Now().Add(24*time.Hour), time.Now().Add(4*time.Second)
	delegations := map[string]policy.Delegation{}
	delegate := func(by context.Context, id, task string, expires time.Time) {
		t.Helper()
		_, err := w.c.AI.GrantDelegation(by, policy.GrantDelegation{IdempotencyKey: w.key(), DelegationID: id, AgentID: agents[task], TaskID: task,
			Capabilities: []string{trdapi.CommandPrepareOrder, trdapi.CommandRequestOrderReview}, Autonomy: "submit", ExpiresAt: expires})
		w.must(err)
		d, err := w.c.AI.GetDelegation(by, id)
		w.must(err)
		delegations[id] = d.Delegation
	}
	delegate(own, "del.1", "task.1", day)
	delegate(mate, "del.2", "task.2", soon)
	delegate(west, "del.3", "task.3", day)
	delegate(own, "del.4", "task.4", day)

	// What the agents propose.
	store := proposal.Store{DB: db, Clock: skewClock(0)}
	hash := func(id string) string { return strings.Repeat(id[len(id)-1:], 64) }
	propose := func(agent context.Context, id, delegation, command string) {
		t.Helper()
		_, made, err := store.Propose(agent, proposal.New{ProposalID: id, TaskID: delegations[delegation].TaskID, Delegation: delegations[delegation],
			Command: command, RequestHash: hash(id), ObjectType: "trd.quote", ObjectID: "quote.1", ObjectVersion: 1, Arguments: []byte(`{"OrderID":"order.1"}`)})
		w.must(err)
		if !made {
			t.Fatalf("%s is not made", id)
		}
	}
	propose(w.agent, "prop.1", "del.1", trdapi.CommandPrepareOrder)
	propose(w.agent, "prop.5", "del.4", trdapi.CommandPrepareOrder)

	// Approval grants, two for each of these: issued, expired while the test runs, revoked, used.
	issue := func(by context.Context, id, delegation, proposed string, expires time.Time) approvalgrant.GrantEntry {
		t.Helper()
		g := approvalgrantIssue(w, id, delegation, trdapi.CommandPrepareOrder, hash(proposed), "quote.1", 1)
		g.ExpiresAt = expires
		_, err := w.c.AI.IssueApprovalGrant(by, g)
		w.must(err)
		v, err := w.c.AI.GetApprovalGrant(by, id)
		w.must(err)
		return v
	}
	issue(own, "grant.1", "del.1", "prop.1", day)
	issue(mate, "grant.2", "del.1", "prop.1", soon)
	issue(west, "grant.3", "del.4", "prop.5", day)
	_, err := w.c.AI.RevokeApprovalGrant(west, approvalgrant.RevokeGrant{IdempotencyKey: w.key(), GrantID: "grant.3", ExpectedVersion: 1, Reason: "the price moved"})
	w.must(err)
	used := issue(own, "grant.4", "del.4", "prop.5", day)
	prepare, err := w.c.AI.Registry.Lookup(w.scope("company.A").Tenant, trdapi.CommandPrepareOrder, "/")
	w.must(err)
	_, _, err = w.c.AI.Grants.Use(w.agent, approvalgrant.Use{GrantID: used.GrantID, Key: "key.used", RequestHash: used.RequestHash,
		Step:   policy.Step{DelegationID: "del.4", TaskID: "task.4", Capability: prepare},
		Object: capability.ObjectRef{Type: used.ObjectType, ID: used.ObjectID, Version: used.ObjectVersion}})
	w.must(err)

	// Proposals in each status.
	claim := func(agent context.Context, id string) {
		t.Helper()
		if _, ok, err := store.Claim(agent, id, "grant.4"); err != nil || !ok {
			t.Fatalf("claim %s: %v %v", id, ok, err)
		}
	}
	propose(second, "prop.2", "del.2", trdapi.CommandPrepareOrder)
	claim(second, "prop.2")
	w.must(store.Settle(second, "prop.2", proposal.Outcome{Status: proposal.StatusRefused, Code: kernel.CodeInvalidState, Path: "/args/quote_id"}))
	propose(w.agent, "prop.3", "del.4", trdapi.CommandRequestOrderReview)
	w.must(store.Settle(w.agent, "prop.3", proposal.Outcome{Status: proposal.StatusSent, ActionID: "act.1"}))
	propose(w.agent, "prop.4", "del.3", trdapi.CommandPrepareOrder)
	w.must(store.Settle(w.agent, "prop.4", proposal.Outcome{Status: proposal.StatusVoid, Code: "DELEGATION_REVOKED"}))
	claim(w.agent, "prop.5")
	propose(second, "prop.6", "del.2", trdapi.CommandPrepareOrder)
	_, err = w.c.AI.DeclineProposal(mate, approvalgrant.DeclineProposal{IdempotencyKey: w.key(), ProposalID: "prop.6", ExpectedVersion: 1, Reason: "the price moved"})
	w.must(err)
	_, err = w.c.AI.RevokeDelegation(west, policy.RevokeDelegation{IdempotencyKey: w.key(), DelegationID: "del.3", ExpectedVersion: 1, Reason: "done by hand"})
	w.must(err)

	const (
		delegationList = apiRoot + "/ai/delegations"
		grantList      = apiRoot + "/ai/approval_grants"
		proposalList   = apiRoot + "/ai/proposals"
		agentList      = apiRoot + "/ai/agents"
		budgetList     = apiRoot + "/ai/task_budgets"
	)
	l := newListProof(t, w.world, "east", "ai.own", "ai.mate", "ai.read", "ai.audit", "tsk.read")
	time.Sleep(time.Until(soon))
	l.prove(t, provedList{route: delegationList, rows: "delegations", id: by("delegation_id"), at: "granted_at", command: "ai/ai.delegation.list",
		get: under(delegationList, "delegation_id"), filters: map[string]func(row) bool{"task_id=task.2": is("task_id", "task.2"),
			"agent_id=agent.second": is("delegation_id", "del.2"), "initiator_id=ai.own": is("initiator_id", "ai.own"),
			"state=active": is("initiator_id", "ai.own"), "state=expired": is("delegation_id", "del.2"), "state=revoked": is("delegation_id", "del.3")}})
	l.prove(t, provedList{route: grantList, rows: "approval_grants", id: by("grant_id"), at: "issued_at", command: "ai/ai.approval_grant.list",
		get: under(grantList, "grant_id"), filters: map[string]func(row) bool{"delegation_id=del.4": is("delegation_id", "del.4"),
			"task_id=task.1": is("task_id", "task.1"), "state=issued": is("grant_id", "grant.1"), "state=expired": is("grant_id", "grant.2"),
			"state=revoked": is("grant_id", "grant.3"), "state=used": is("grant_id", "grant.4")}})
	l.prove(t, provedList{route: proposalList, rows: "proposals", id: by("proposal_id"), at: "proposed_at", command: "ai/ai.proposal.list",
		get: under(proposalList, "proposal_id"), filters: map[string]func(row) bool{"task_id=task.2": is("task_id", "task.2"),
			"delegation_id=del.4": is("delegation_id", "del.4"), "status=pending": is("proposal_id", "prop.1"), "status=refused": is("proposal_id", "prop.2"),
			"status=sent": is("proposal_id", "prop.3"), "status=void": is("proposal_id", "prop.4"), "status=sending": is("proposal_id", "prop.5"),
			"status=declined": is("proposal_id", "prop.6"),
			"command=" + trdapi.CommandRequestOrderReview: is("proposal_id", "prop.3")}})

	// What expired keeps the status it was recorded with, and every row is what the read by ID states, its state too.
	for _, c := range []struct{ list, rows, id, value string }{{delegationList, "delegations", "delegation_id", "del.2"},
		{grantList, "approval_grants", "grant_id", "grant.2"}} {
		r := oneOf(l.reader, c.list, c.rows, is(c.id, c.value))
		if r["state"] != "expired" || (r["status"] != "active" && r["status"] != "issued") {
			t.Errorf("%s is listed %v", c.value, r)
		}
		_, single := l.reader.do(http.MethodGet, c.list+"/"+c.value, nil)
		delete(single, "ok")
		if !reflect.DeepEqual(r, single) {
			t.Errorf("%s is listed %v and read %v", c.value, r, single)
		}
	}
	for _, id := range []string{"prop.1", "prop.2", "prop.3", "prop.4", "prop.5", "prop.6"} {
		r := oneOf(l.reader, proposalList, "proposals", is("proposal_id", id))
		_, single := l.reader.do(http.MethodGet, proposalList+"/"+id, nil)
		delete(single, "ok")
		delete(single, "arguments")
		if !reflect.DeepEqual(r, single) {
			t.Errorf("%s is listed %v and read %v", id, r, single)
		}
	}

	// An agent of the own scope is listed what names it, as its reads by ID answer it.
	scope := w.scope("company.A")
	robot := &client{t: t, base: l.base, token: l.is.token(string(scope.Tenant), string(scope.Company), "agent.second", "ai")}
	for path, want := range map[string]string{delegationList: "delegation_id del.2", grantList: "", proposalList: "proposal_id prop.6,proposal_id prop.2"} {
		status, body := robot.do(http.MethodGet, path, nil)
		rows, _ := body[path[strings.LastIndex(path, "/")+1:]].([]any)
		var got []string
		member, _, _ := strings.Cut(want, " ")
		for _, r := range rows {
			got = append(got, fmt.Sprint(member, " ", r.(row)[member]))
		}
		if status != http.StatusOK || strings.Join(got, ",") != want {
			t.Errorf("%s lists the agent %d %v, want %q", path, status, got, want)
		}
	}

	// The AI accounts a delegation can name: the active ones, without what they may do.
	l.unpaged(t, agentList, "ai/ai.agent.list", nil, "")
	if _, body := l.reader.do(http.MethodGet, agentList, nil); !reflect.DeepEqual(body["agents"], []any{row{"agent_id": agentID}, row{"agent_id": "agent.second"}}) {
		t.Errorf("agents %v", body)
	}
	if status, body := l.others["another company"].do(http.MethodGet, agentList, nil); status != http.StatusOK || body["agents"] != nil {
		t.Errorf("another company's agents: %d %v", status, body)
	}

	// Budgets: task.1 capped by the task, with a known cost, an unknown outcome, an open call and a tool call; task.2 under
	// the runner's default without a cap; task.3 of west; task.4 made no call.
	r := w.runner(model.NewScripted("scripted-q01-v1"))
	ev, priced, usd := w.c.AI.Evidence, pricedProfile(), kernel.MustCurrency("USD", 2)
	reserve := func(limits executionevidence.Limits, task, tool string, retry bool) executionevidence.Call {
		t.Helper()
		v := executionevidence.Reservation{TaskID: task, TaskVersion: 1, Kind: executionevidence.KindModel, Bundle: r.Ref(), Profile: &priced,
			PromptSHA: r.Bundle.PromptSHA256, Retry: retry}
		if tool != "" {
			v.Kind, v.Profile, v.PromptSHA, v.ToolCommand = executionevidence.KindTool, nil, "", tool
		}
		c, err := ev.Reserve(w.agent, limits, v)
		w.must(err)
		return c
	}
	limit, _ := kernel.NewMoney(usd, 50)
	cost, _ := kernel.NewMoney(usd, 2)
	in, out := int64(1000), int64(200)
	capped := executionevidence.Limits{MaxModelCalls: 10, MaxRetries: 2, Currency: usd, Source: "task", MaxCost: &limit}
	open := executionevidence.Limits{MaxModelCalls: 5, Currency: usd, Source: "runner"}
	_, err = ev.Settle(w.agent, reserve(capped, "task.1", "", false).CallID, executionevidence.Outcome{State: executionevidence.StateSucceeded,
		ModelReturned: "scripted-q01-v1", InputSHA256: strings.Repeat("a", 64), OutputSHA256: strings.Repeat("b", 64), InputTokens: &in, OutputTokens: &out,
		Latency: time.Second, FinishReason: "stop", Cost: &cost})
	w.must(err)
	_, err = ev.Settle(w.agent, reserve(capped, "task.1", "", false).CallID, unknownOutcome(executionevidence.CauseTimeout))
	w.must(err)
	reserve(capped, "task.1", "", true)
	reserve(capped, "task.1", trdapi.CommandPrepareOrder, false)
	reserve(open, "task.2", "", false)
	reserve(open, "task.3", "", false)

	budgets := func(c *client, tasks ...string) map[string]row {
		t.Helper()
		status, body := c.do(http.MethodGet, budgetList+"?task_id="+strings.Join(tasks, "&task_id="), nil)
		if status != http.StatusOK {
			t.Fatalf("budgets of %v: %d %v", tasks, status, body)
		}
		if c == l.reader {
			l.probe.record(budgetList, body)
		}
		got := map[string]row{}
		rows, _ := body["budgets"].([]any)
		for _, r := range rows {
			got[r.(row)["task_id"].(string)] = r.(row)
		}
		if len(got) != len(rows) {
			t.Fatalf("a task is listed twice: %v", rows)
		}
		return got
	}
	readBefore, refusedBefore := l.recorded("ai/ai.task_budget.list", "read"), l.recorded("ai/ai.task_budget.list", "rejected")
	got := budgets(l.reader, "task.4", "task.3", "task.2", "task.1", "task.none")
	usdView := func(amount string) row { return row{"currency": "USD", "minor_units": 2.0, "amount": amount} }
	want := row{"task_id": "task.1", "source": "task", "max_model_calls": 10.0, "max_retries": 2.0, "max_cost": usdView("0.50"), "model_calls": 3.0,
		"tool_calls": 1.0, "retries": 1.0, "unknown_calls": 1.0, "corrected_calls": 0.0, "settled": usdView("0.02"), "assumed": usdView("0.01"), "open": usdView("0.01"),
		"total": usdView("0.04"), "tokens": 1200.0}
	if len(got) != 3 || !reflect.DeepEqual(got["task.1"], want) {
		t.Errorf("budgets %v, want task.1 %v", got, want)
	}
	if b := got["task.2"]; b["source"] != "runner" || b["max_cost"] != nil || b["model_calls"] != 1.0 || !reflect.DeepEqual(b["open"], usdView("0.01")) {
		t.Errorf("task.2 %v", b)
	}
	for id, b := range got {
		spend, _, err := ev.Spend(w.agent, id)
		w.must(err)
		if b["model_calls"] != float64(spend.ModelCalls) || b["unknown_calls"] != float64(spend.UnknownCalls) || b["tokens"] != float64(spend.Tokens) ||
			b["total"].(row)["amount"] != spend.Total().Amount() || b["settled"].(row)["amount"] != spend.Settled.Amount() {
			t.Errorf("%s is listed %v and the runner counts %+v", id, b, spend)
		}
	}
	if n := l.recorded("ai/ai.task_budget.list", "read") - readBefore; n != 1 {
		t.Errorf("%d reads recorded, want 1", n)
	}
	// Whose tasks TSK shows a caller, of those it names.
	for name, c := range l.others {
		var want []string
		for _, id := range []string{"task.1", "task.2", "task.3"} {
			if status, _ := c.do(http.MethodGet, apiRoot+"/tsk/tasks/"+id, nil); status == http.StatusOK {
				want = append(want, id)
			}
		}
		listed := budgets(c, "task.1", "task.2", "task.3")
		if got := slices.Sorted(maps.Keys(listed)); !slices.Equal(got, want) {
			t.Errorf("%s is listed the budgets of %v, and TSK shows it %v", name, got, want)
		}
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("task_id=t.%d", i)
	}
	refusedByContext := []string{"", "?task_id=%01", "?task_id=task.1&task_id=task.1", "?" + strings.Join(many, "&")}
	for _, query := range append(refusedByContext, "?task_id=task.1&after=x", "?limit=1", "?nonsense=1") {
		member := "/task_id"
		if _, last, ok := strings.Cut(query, "&after"); ok {
			member = "/after" + last[len(last):]
		} else if query == "?limit=1" || query == "?nonsense=1" {
			member = "/" + strings.TrimSuffix(query[1:], "=1")
		}
		if status, body := l.reader.do(http.MethodGet, budgetList+query, nil); status != http.StatusUnprocessableEntity ||
			body["code"] != kernel.CodeSchemaInvalid || refusedMember(body) != member {
			t.Errorf("task_budgets%s: %d %v", query, status, body)
		}
	}
	if n := l.recorded("ai/ai.task_budget.list", "rejected") - refusedBefore; n != len(refusedByContext) {
		t.Errorf("%d refusals recorded, want %d", n, len(refusedByContext))
	}
	if unmet := l.probe.unmet(budgetList); len(unmet) != 0 {
		t.Errorf("no budget holds %v", unmet)
	}
	// Who may not read tasks learns nothing of their budgets.
	blind := l.caller(scope, "proof.blind", "company", "", []string{"ai.read"})
	if status, body := blind.do(http.MethodGet, budgetList+"?task_id=task.1", nil); status != http.StatusForbidden || body["code"] != kernel.CodePermissionDenied {
		t.Errorf("without tsk.read: %d %v", status, body)
	}
}
