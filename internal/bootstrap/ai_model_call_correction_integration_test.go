//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What a person states later of a model call whose outcome the system did not learn
// (ai.model_call.correct; AI-INV-003; migrations/ai/000012), on PostgreSQL 16.

// unknownCalls records n calls of task that ended unknown, each with 0.01 USD reserved under a cap of 0.05.
func (w *agentWorld) unknownCalls(task string, n int) (executionevidence.Limits, executionevidence.Reservation, []executionevidence.Call) {
	w.t.Helper()
	r := w.runner(model.NewScripted("scripted-q01-v1"))
	w.aiTask(task, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, nil, bundleRef(r), evdapi.CommandRegisterSource)
	usd, priced := kernel.MustCurrency("USD", 2), pricedProfile()
	five, err := kernel.NewMoney(usd, 5)
	w.must(err)
	limits := executionevidence.Limits{MaxModelCalls: 100, Currency: usd, Source: "task", MaxCost: &five}
	res := executionevidence.Reservation{TaskID: task, TaskVersion: 1, Kind: executionevidence.KindModel, Bundle: r.Ref(), Profile: &priced,
		PromptSHA: r.Bundle.PromptSHA256}
	out := make([]executionevidence.Call, n)
	for i := range out {
		c, err := w.c.AI.Evidence.Reserve(w.agent, limits, res)
		w.must(err)
		out[i], err = w.c.AI.Evidence.Settle(w.agent, c.CallID, unknownOutcome(executionevidence.CauseTimeout))
		w.must(err)
	}
	return limits, res, out
}

// treasurer is the person who holds the provider's bills, under the template treasury, and has
// registered one as EVD source src.bill.
func (w *agentWorld) treasurer(id string) context.Context {
	w.t.Helper()
	p := w.provision(grantOf(w.trdWorld, id, kernel.ActorHuman, "company", templatePermissions(w.t, "treasury")...))
	if _, err := w.c.EVD.GetSource(p, "src.bill"); code(err) == kernel.CodeNotFound {
		_, err = w.c.EVD.RegisterSource(p, evdapi.RegisterSource{IdempotencyKey: w.key(), SourceID: "src.bill",
			SourceKind: evdapi.KindManualText, ContentText: "合成账单：模型服务商 2026-12，调用 1 收 0.02 美元，调用 2 无记录"})
		w.must(err)
	}
	return p
}

func providerCharged(call, amount string) executionevidence.CorrectCall {
	return executionevidence.CorrectCall{CallID: call, ExpectedVersion: 2, Outcome: executionevidence.OutcomeExecuted,
		Cost:        &executionevidence.Charge{Currency: "USD", MinorUnits: 2, Amount: amount},
		EvidenceIDs: []string{"src.bill"}, Reason: "服务商账单 2026-12"}
}

func providerHasNoSuchCall(call string) executionevidence.CorrectCall {
	c := providerCharged(call, "0.00")
	c.Outcome, c.Cost = executionevidence.OutcomeNotExecuted, nil
	return c
}

// A person who holds the provider's bill states what a call of unknown outcome cost, once. From then on
// the task's budget counts that in place of the assumption, which stays in the record beside it; a call the
// provider has not gives its charge back and room under the cap with it. The task's owner lowers nothing;
// who may not correct, or cites what is not there, changes nothing.
func TestAPersonCorrectsTheChargeOfAnUnknownCall(t *testing.T) {
	w := newAgentWorld(t, false)
	const task = "task.bill"
	limits, reservation, unknown := w.unknownCalls(task, 5)
	bills := w.treasurer("clerk.treasury")
	owner := w.provision(grantOf(w.trdWorld, "clerk.ai", kernel.ActorHuman, "company",
		append(templatePermissions(t, "sales_clerk"), executionevidence.CommandCorrect)...))
	apart := w.provision(grantOf(w.trdWorld, "clerk.apart", kernel.ActorHuman, "own", templatePermissions(t, "treasury")...))
	colleague := w.provision(grantOf(w.trdWorld, "clerk.colleague", kernel.ActorHuman, "company", templatePermissions(t, "sales_clerk")...))
	correct := func(by context.Context, cmd executionevidence.CorrectCall) (int64, bool, error) {
		if cmd.IdempotencyKey == "" {
			cmd.IdempotencyKey = w.key()
		}
		r, err := w.c.AI.CorrectModelCall(by, cmd)
		if err == nil && (r.ObjectID != cmd.CallID || r.Status != "corrected") {
			t.Fatalf("receipt %+v", r)
		}
		return r.RowVersion, r.Replayed, err
	}
	w.spendIs(task, 5, 5, "0", "5", "0")
	if _, err := w.c.AI.Evidence.Reserve(w.agent, limits, reservation); code(err) != "BUDGET_EXHAUSTED" {
		t.Fatalf("a reservation beyond the cap: %v", err)
	}

	first, second := unknown[0].CallID, unknown[1].CallID
	edited := func(cmd executionevidence.CorrectCall, edit func(*executionevidence.CorrectCall)) executionevidence.CorrectCall {
		edit(&cmd)
		return cmd
	}
	for name, x := range map[string]struct {
		by         context.Context
		cmd        executionevidence.CorrectCall
		code, path string
	}{
		"the owner lowers it":           {owner, providerHasNoSuchCall(first), executionevidence.CodeIndependentReviewRequired, "/args/call_id"},
		"a person without the role":     {colleague, providerCharged(first, "0.02"), kernel.CodePermissionDenied, "/"},
		"the agent":                     {w.agent, providerCharged(first, "0.02"), kernel.CodePermissionDenied, "/"},
		"a system actor":                {w.sys, providerCharged(first, "0.02"), kernel.CodePermissionDenied, "/"},
		"who does not see the task":     {apart, providerCharged(first, "0.02"), kernel.CodeNotFound, "/args/call_id"},
		"a call that is none":           {bills, providerCharged("aic.none", "0.02"), kernel.CodeNotFound, "/args/call_id"},
		"at the version it had":         {bills, edited(providerCharged(first, "0.02"), func(c *executionevidence.CorrectCall) { c.ExpectedVersion = 1 }), kernel.CodeVersionConflict, "/args/expected_version"},
		"in another currency":           {bills, edited(providerCharged(first, "0.02"), func(c *executionevidence.CorrectCall) { c.Cost.Currency = "EUR" }), kernel.CodeInvalidKnownValue, "/args/cost/currency"},
		"on evidence that is not there": {bills, edited(providerCharged(first, "0.02"), func(c *executionevidence.CorrectCall) { c.EvidenceIDs = []string{"src.bill", "src.none"} }), kernel.CodeReferenceInvalid, "/args/evidence_ids/1"},
		"an executed call without cost": {bills, edited(providerCharged(first, "0.02"), func(c *executionevidence.CorrectCall) { c.Cost = nil }), kernel.CodeSchemaInvalid, "/args/cost"},
	} {
		if _, _, err := correct(x.by, x.cmd); code(err) != x.code || path(err) != x.path {
			t.Errorf("%s: %s at %q, want %s at %q", name, code(err), path(err), x.code, x.path)
		}
	}
	w.spendIs(task, 5, 5, "0", "5", "0")

	// The bill says 0.02, more than was reserved; it states no tokens. Replayed, it is the same answer; with
	// another content under its key it is refused; a second correction finds the first.
	cmd := providerCharged(first, "0.02")
	cmd.IdempotencyKey = w.key()
	version, replayed, err := correct(bills, cmd)
	w.must(err)
	again, repeated, err := correct(bills, cmd)
	w.must(err)
	if version != 3 || replayed || again != 3 || !repeated {
		t.Fatalf("corrected at %d (%t), again %d (%t)", version, replayed, again, repeated)
	}
	other := cmd
	other.Reason = "另一条理由"
	if _, _, err = correct(bills, other); code(err) != kernel.CodeIdempotencyPayloadConflict {
		t.Fatalf("another request under the key: %v", err)
	}
	if _, _, err = correct(bills, providerCharged(first, "0.01")); code(err) != kernel.CodeVersionConflict {
		t.Fatalf("a second correction at the version before: %v", err)
	}
	if _, _, err = correct(bills, edited(providerCharged(first, "0.01"), func(c *executionevidence.CorrectCall) { c.ExpectedVersion = 3 })); code(err) != kernel.CodeInvalidState ||
		path(err) != "/args/call_id" {
		t.Fatalf("a second correction: %v", err)
	}
	if s := w.spendIs(task, 5, 4, "2", "4", "0"); s.CorrectedCalls != 1 || s.Total().MinorString() != "6" || s.Tokens != 0 {
		t.Fatalf("spend %+v", s)
	}
	// What the owner states may only cost the task as much as was assumed, or more.
	in, out := int64(1200), int64(80)
	if _, _, err = correct(owner, edited(providerCharged(unknown[2].CallID, "0.01"), func(c *executionevidence.CorrectCall) { c.InputTokens, c.OutputTokens = &in, &out })); err != nil {
		t.Fatalf("the owner confirms the assumption: %v", err)
	}
	if s := w.spendIs(task, 5, 3, "3", "3", "0"); s.Tokens != 1280 {
		t.Fatalf("spend %+v", s)
	}
	if _, err = w.c.AI.Evidence.Reserve(w.agent, limits, reservation); code(err) != "BUDGET_EXHAUSTED" {
		t.Fatalf("a reservation above the cap: %v", err)
	}
	// Two calls the provider does not have: 0.04 stays used, and one more reservation fits.
	for _, id := range []string{second, unknown[3].CallID} {
		_, _, err = correct(bills, providerHasNoSuchCall(id))
		w.must(err)
	}
	w.spendIs(task, 5, 1, "3", "1", "0")
	fresh, err := w.c.AI.Evidence.Reserve(w.agent, limits, reservation)
	w.must(err)
	w.spendIs(task, 6, 1, "3", "1", "1")
	if _, _, err = correct(bills, edited(providerCharged(fresh.CallID, "0.01"), func(c *executionevidence.CorrectCall) { c.ExpectedVersion = 1 })); code(err) != kernel.CodeInvalidState {
		t.Fatalf("a call that still runs: %v", err)
	}

	// The record: the call and its assumption as they were, the correction beside them.
	rows := w.ledger(task)
	if got := rows[0]; got.State != executionevidence.StateUnknown || got.Cost != nil || got.ChargeRule != executionevidence.RuleUnknownCharge ||
		!got.AssumedAt.Equal(unknown[0].AssumedAt) || got.Correction == nil || got.Correction.Cost.String() != "0.02 USD" ||
		got.Correction.CorrectedByID != "clerk.treasury" || got.Correction.Reason != cmd.Reason || !slices.Equal(got.Correction.EvidenceIDs, cmd.EvidenceIDs) ||
		got.Correction.CorrectedAt.Before(got.AssumedAt) || got.Version() != 3 {
		t.Fatalf("the corrected call %+v, %+v", got, got.Correction)
	}
	if rows[4].Correction != nil || rows[4].Version() != 2 || rows[1].Correction.Outcome != executionevidence.OutcomeNotExecuted ||
		rows[1].Correction.Cost.MinorString() != "0" || *rows[2].Correction.InputTokens != in {
		t.Fatalf("calls %+v", rows)
	}
	audited := 0
	entries, err := w.c.AI.AuditPage(w.provision(grantOf(w.trdWorld, "auditor.1", kernel.ActorHuman, "company", templatePermissions(t, "compliance")...)),
		kernel.AuditQuery{Command: executionevidence.CommandCorrect, ObjectID: first})
	w.must(err)
	for _, e := range entries.Entries {
		if e.Outcome == "succeeded" && e.Actor.ID == "clerk.treasury" && e.Reason == cmd.Reason {
			audited++
		}
	}
	if audited != 1 || len(entries.Entries) < 9 {
		t.Fatalf("audit %+v", entries.Entries)
	}

	// In the table, whoever writes: only a call of unknown outcome is corrected, once, and no correction
	// changes or goes away; another company sees none.
	const guard, privilege = "23000 brant_ai.model_call_correction", "42501 permission denied"
	insert := func(call string) string {
		return `INSERT INTO brant_ai.model_call_correction (tenant_id, company_id, call_id, outcome, cost_minor, evidence_ids, reason,
			corrected_by_id, corrected_epoch, corrected_at) VALUES ('` + w.tenant + `', 'company.A', '` + call + `', 'not_executed', 0, '{src.bill}', 'x', 'clerk.x', 1, now())`
	}
	for _, x := range []struct{ what, stmt, app, owner string }{
		{"a call that still runs", insert(fresh.CallID), guard, guard},
		{"a call a second time", insert(first), "23505 ", "23505 "},
		{"a correction changed", `UPDATE brant_ai.model_call_correction SET cost_minor = 0 WHERE call_id = '` + first + `'`, privilege, guard},
		{"a correction deleted", `DELETE FROM brant_ai.model_call_correction WHERE call_id = '` + first + `'`, privilege, guard},
	} {
		if got := refusedBy(w.exec("company.A", x.stmt)); !strings.Contains(got, x.app) {
			t.Errorf("%s, as the application role: %s; want %q", x.what, got, x.app)
		}
		if got := refusedBy(migratorTx(w.world, x.stmt)); !strings.Contains(got, x.owner) {
			t.Errorf("%s, as the schema's owner: %s; want %q", x.what, got, x.owner)
		}
	}
	if a, b := w.count("company.A", "brant_ai.model_call_correction"), w.count("company.B", "brant_ai.model_call_correction"); a != 4 || b != 0 {
		t.Fatalf("%d corrections here, %d in another company", a, b)
	}
}

// Once, under concurrency: two people correct one call eight times while eight reservations of its task
// arrive. One correction counts, and the reservations granted are those the cap has room for after it.
func TestAnUnknownCallIsCorrectedOnce(t *testing.T) {
	w := newAgentWorld(t, false)
	const task = "task.twice"
	limits, reservation, unknown := w.unknownCalls(task, 5)
	people := []context.Context{w.treasurer("clerk.treasury"), w.treasurer("clerk.treasury.2")}
	corrected, reserved := make(chan error, 8), make(chan error, 8)
	var start sync.WaitGroup
	start.Add(1)
	for i := range 8 {
		cmd := providerHasNoSuchCall(unknown[0].CallID)
		cmd.IdempotencyKey = w.key()
		go func() {
			start.Wait()
			_, err := w.c.AI.CorrectModelCall(people[i%2], cmd)
			corrected <- err
		}()
		go func() {
			start.Wait()
			_, err := w.c.AI.Evidence.Reserve(w.agent, limits, reservation)
			reserved <- err
		}()
	}
	start.Done()
	won, granted := 0, 0
	for range 8 {
		if err := <-corrected; err == nil {
			won++
		} else if code(err) != kernel.CodeVersionConflict {
			t.Fatalf("a losing correction: %v", err)
		}
		if err := <-reserved; err == nil {
			granted++
		} else if code(err) != "BUDGET_EXHAUSTED" {
			t.Fatal(err)
		}
	}
	if won != 1 || granted > 1 {
		t.Fatalf("%d corrections, %d reservations granted", won, granted)
	}
	if granted == 0 { // every reservation came before the correction; there is room for one now
		_, err := w.c.AI.Evidence.Reserve(w.agent, limits, reservation)
		w.must(err)
	}
	w.spendIs(task, 6, 4, "0", "4", "1")
}

// The command and its reads over HTTP, with the members of the contract.
func TestModelCallCorrectionOverHTTP(t *testing.T) {
	w := newHTTPTaskWorld(t)
	_, _, unknown := w.unknownCalls("task.http", 2)
	w.treasurer("clerk.http")
	args := map[string]any{"call_id": unknown[0].CallID, "expected_version": 2, "outcome": "executed", "input_tokens": 900, "output_tokens": 40,
		"cost": map[string]any{"currency": "USD", "minor_units": 2, "amount": "0.03"}, "evidence_ids": []string{"src.bill"}, "reason": "账单"}
	status, out := w.send(w.agent, "ai", ai.Contract, executionevidence.CommandCorrect, args)
	refused(t, "the agent", status, out, kernel.CodePermissionDenied)
	without := map[string]any{"currency": "USD", "amount": "0.03"}
	bad := map[string]any{"call_id": unknown[0].CallID, "expected_version": 2, "outcome": "executed", "cost": without, "evidence_ids": []string{"src.bill"}, "reason": "x"}
	status, out = w.send(w.clerk, "ai", ai.Contract, executionevidence.CommandCorrect, bad)
	if refused(t, "a cost without its minor units", status, out, kernel.CodeSchemaInvalid); refusedMember(out) != "/args/cost/minor_units" {
		t.Fatalf("a cost without its minor units: %v", out)
	}
	status, out = w.send(w.clerk, "ai", ai.Contract, executionevidence.CommandCorrect, args)
	if status != http.StatusOK || out["object_id"] != unknown[0].CallID || out["row_version"] != float64(3) || out["status"] != "corrected" {
		t.Fatalf("corrected: %d %v", status, out)
	}
	rows, _ := w.get(w.clerk, "/api/brant/v1/ai/tasks/task.http/model_calls")["calls"].([]any)
	first, second := rows[0].(map[string]any), rows[1].(map[string]any)
	c, _ := first["correction"].(map[string]any)
	if first["state"] != "unknown" || first["row_version"] != float64(3) || first["cost"] != nil || first["assumed_charge"] == nil || c["outcome"] != "executed" ||
		c["input_tokens"] != float64(900) || c["cost"].(map[string]any)["amount"] != "0.03" || c["corrected_by_id"] != "clerk.http" || c["reason"] != "账单" ||
		c["corrected_at"] == nil || len(c["evidence_ids"].([]any)) != 1 || second["correction"] != nil || second["row_version"] != float64(2) {
		t.Fatalf("calls %v, %v", first, second)
	}
	b, _ := w.get(w.clerk, "/api/brant/v1/ai/task_budgets?task_id=task.http")["budgets"].([]any)
	budget := b[0].(map[string]any)
	if budget["unknown_calls"] != float64(1) || budget["corrected_calls"] != float64(1) || budget["settled"].(map[string]any)["amount"] != "0.03" ||
		budget["assumed"].(map[string]any)["amount"] != "0.01" || budget["total"].(map[string]any)["amount"] != "0.04" || budget["tokens"] != float64(940) {
		t.Fatalf("budget %v", budget)
	}
}
