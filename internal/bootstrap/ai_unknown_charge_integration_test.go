//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/adapters/model/openaicompat"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What a model call of unknown outcome is charged (owner decision 2026-12-10,
// executionevidence.RuleUnknownCharge; product baseline 17.4, 17.2, 18.2; AI-INV-003), on
// PostgreSQL 16: the task pays for it as if it ran — one model call and its reservation, by
// assumption — at once and for good, whatever the cause, the runner's own stop included; the row
// stays unknown and says why, on what basis, under which rule and when; nothing is given back.

// pricedProfile reserves 0.01 USD a call, so the cost of an unknown call can be seen.
func pricedProfile() executionevidence.ModelProfile {
	p := execution.ScriptedProfile("scripted-q01-v1")
	p.InputPerMTok, p.OutputPerMTok, p.ReservePerCall = "10", "30", "0.01"
	return p
}

func unknownOutcome(cause string) executionevidence.Outcome {
	return executionevidence.Outcome{State: executionevidence.StateUnknown, Code: "TOOL_UNAVAILABLE", UnknownCause: cause, Latency: time.Second}
}

// spendIs compares a task's spend: model calls, calls of unknown outcome, and the settled, assumed
// and open cost in minor units.
func (w *agentWorld) spendIs(task string, calls, unknown int, settled, assumed, open string) executionevidence.Spend {
	w.t.Helper()
	s, ok, err := w.c.AI.Evidence.Spend(w.agent, task)
	w.must(err)
	if !ok || s.ModelCalls != calls || s.UnknownCalls != unknown || s.Settled.MinorString() != settled || s.Assumed.MinorString() != assumed ||
		s.Open.MinorString() != open {
		w.t.Fatalf("spend of %s: %d model calls, %d unknown, settled %s, assumed %s, open %s; want %d, %d, %s, %s, %s", task, s.ModelCalls,
			s.UnknownCalls, s.Settled.MinorString(), s.Assumed.MinorString(), s.Open.MinorString(), calls, unknown, settled, assumed, open)
	}
	return s
}

// The budget before and after, for each limit. Cost: a reservation is open until it is settled; an
// unknown outcome moves it to the assumed part, where it stays and fills the cap like a known cost,
// for a timeout, a stop and an incomplete answer alike. Model calls: an unknown call keeps its place,
// so a task out of calls because of unknown calls stays out. The row cannot be changed or settled
// unknown twice; the one move the ledger still takes is a person's correction to a known outcome
// (not built as a command), which keeps the record of the assumption and frees what it overcharged.
func TestAnUnknownModelCallIsPaidByTheTaskForGood(t *testing.T) {
	w := newAgentWorld(t, false)
	r := w.runner(model.NewScripted("scripted-q01-v1"))
	ev := w.c.AI.Evidence
	usd := kernel.MustCurrency("USD", 2)
	priced, free := pricedProfile(), execution.ScriptedProfile("scripted-q01-v1")
	reservation := func(task string, p *executionevidence.ModelProfile) executionevidence.Reservation {
		return executionevidence.Reservation{TaskID: task, TaskVersion: 1, Kind: executionevidence.KindModel, Bundle: r.Ref(), Profile: p,
			PromptSHA: r.Bundle.PromptSHA256}
	}
	three, _ := kernel.NewMoney(usd, 3)
	capped := executionevidence.Limits{MaxModelCalls: 10, Currency: usd, Source: "task", MaxCost: &three}
	reserve := func() executionevidence.Call {
		t.Helper()
		c, err := ev.Reserve(w.agent, capped, reservation("task.assumed", &priced))
		w.must(err)
		return c
	}

	// Reserved: open. Settled unknown: assumed, with the row saying what it is.
	c1 := reserve()
	w.spendIs("task.assumed", 1, 0, "0", "0", "1")
	before := time.Now().UTC().Add(-time.Second)
	c1, err := ev.Settle(w.agent, c1.CallID, unknownOutcome(executionevidence.CauseTimeout))
	w.must(err)
	charge, charged := c1.AssumedCharge()
	if c1.State != executionevidence.StateUnknown || c1.Cost != nil || c1.Code != "TOOL_UNAVAILABLE" || c1.InputTokens != nil ||
		c1.UnknownCause != executionevidence.CauseTimeout || c1.ChargeBasis != executionevidence.ChargeAssumedReservation ||
		c1.ChargeRule != "ai.unknown_call_charge.v1" || c1.AssumedAt.Before(before) || !c1.AssumedAt.Equal(c1.SettledAt) ||
		!charged || charge.MinorString() != "1" {
		t.Fatalf("the unknown call %+v (assumed charge %v, %t)", c1, charge, charged)
	}
	w.spendIs("task.assumed", 1, 1, "0", "1", "0")

	// A known outcome beside it: settled, at its actual cost (0.004 USD → 0.00); the assumed charge
	// does not move, and no token is counted for the call nothing is known about.
	c2 := reserve()
	in, out := int64(100), int64(100)
	cost, err := priced.Cost(usd, in, out)
	w.must(err)
	known := executionevidence.Outcome{State: executionevidence.StateSucceeded, ModelReturned: "m", InputTokens: &in, OutputTokens: &out, Cost: &cost}
	c2, err = ev.Settle(w.agent, c2.CallID, known)
	w.must(err)
	if _, charged = c2.AssumedCharge(); charged || c2.UnknownCause != "" || c2.ChargeBasis != "" || c2.ChargeRule != "" || !c2.AssumedAt.IsZero() {
		t.Fatalf("a succeeded call carries an assumed charge: %+v", c2)
	}
	if s := w.spendIs("task.assumed", 2, 1, "0", "1", "0"); s.Tokens != 200 || s.Total().MinorString() != "1" {
		t.Fatalf("spend %+v", s)
	}

	// The runner's own stop and an answer that was not read whole are charged the same.
	c3, err := ev.Settle(w.agent, reserve().CallID, unknownOutcome(executionevidence.CauseStop))
	w.must(err)
	c4, err := ev.Settle(w.agent, reserve().CallID, unknownOutcome(executionevidence.CauseIncompleteAnswer))
	w.must(err)
	for _, c := range []executionevidence.Call{c3, c4} {
		if charge, charged = c.AssumedCharge(); !charged || charge.MinorString() != "1" || c.ChargeRule != executionevidence.RuleUnknownCharge {
			t.Fatalf("call %s (%s): %+v", c.CallID, c.UnknownCause, c)
		}
	}
	if c3.UnknownCause != executionevidence.CauseStop || c4.UnknownCause != executionevidence.CauseIncompleteAnswer {
		t.Fatalf("causes %s, %s", c3.UnknownCause, c4.UnknownCause)
	}
	w.spendIs("task.assumed", 4, 3, "0", "3", "0")

	// The cost cap is 0.03 and three assumed charges fill it: the next reservation is refused, and
	// stays refused — nothing gives an unknown call's reservation back.
	for range 2 {
		_, err = ev.Reserve(w.agent, capped, reservation("task.assumed", &priced))
		if code(err) != "BUDGET_EXHAUSTED" || path(err) != "/budget/max_cost" {
			t.Fatalf("a reservation beyond the assumed charges: %s at %q", code(err), path(err))
		}
	}
	w.spendIs("task.assumed", 4, 3, "0", "3", "0")

	// Model calls: two allowed, both of unknown outcome (a timeout and a stop), free profile. The
	// third is refused: the task is out of calls only because of unknown calls, and stays out.
	two := executionevidence.Limits{MaxModelCalls: 2, Currency: usd, Source: "task"}
	for _, cause := range []string{executionevidence.CauseTimeout, executionevidence.CauseStop} {
		c, err := ev.Reserve(w.agent, two, reservation("task.calls", &free))
		w.must(err)
		_, err = ev.Settle(w.agent, c.CallID, unknownOutcome(cause))
		w.must(err)
	}
	_, err = ev.Reserve(w.agent, two, reservation("task.calls", &free))
	if code(err) != "BUDGET_EXHAUSTED" || path(err) != "/budget/max_model_calls" {
		t.Fatalf("a third model call: %s at %q", code(err), path(err))
	}
	w.spendIs("task.calls", 2, 2, "0", "0", "0")

	// An unknown call is not settled unknown again, a known one never becomes unknown, and an
	// outcome without its cause is not an unknown outcome.
	if _, err = ev.Settle(w.agent, c1.CallID, unknownOutcome(executionevidence.CauseStop)); err == nil || !strings.Contains(err.Error(), "already unknown") {
		t.Fatalf("an unknown call settled unknown again: %v", err)
	}
	if _, err = ev.Settle(w.agent, c2.CallID, unknownOutcome(executionevidence.CauseTimeout)); err == nil {
		t.Fatal("a succeeded call became unknown")
	}
	if _, err = ev.Settle(w.agent, c1.CallID, executionevidence.Outcome{State: executionevidence.StateUnknown, Code: "TOOL_UNAVAILABLE"}); err == nil {
		t.Fatal("an unknown outcome without a cause was taken")
	}

	// The table's guard, for the application role: the assumed charge is written by the settlement to
	// unknown and by nothing else.
	open, err := ev.Reserve(w.agent, executionevidence.Limits{MaxModelCalls: 10, Currency: usd, Source: "task"}, reservation("task.guard", &priced))
	w.must(err)
	where := func(c executionevidence.Call) string { return ` WHERE call_id = '` + c.CallID + `'` }
	for what, stmt := range map[string]string{
		"another rule on an unknown call":  `UPDATE brant_ai.model_call SET charge_rule = 'other.rule'` + where(c1),
		"another cause on an unknown call": `UPDATE brant_ai.model_call SET unknown_cause = 'stop'` + where(c1),
		"another time on an unknown call":  `UPDATE brant_ai.model_call SET assumed_at = now()` + where(c1),
		"a reservation changed":            `UPDATE brant_ai.model_call SET reserved_minor = 0` + where(c1),
		"an assumed charge on a known call": `UPDATE brant_ai.model_call SET unknown_cause = 'timeout', charge_basis = 'assumed_reservation',
			charge_rule = 'ai.unknown_call_charge.v1', assumed_at = now()` + where(c2),
		"the assumption erased on the way out of unknown": `UPDATE brant_ai.model_call SET state = 'unavailable', cost_minor = 0, unknown_cause = NULL,
			charge_basis = NULL, charge_rule = NULL, assumed_at = NULL` + where(c1),
		"unknown without its charge": `UPDATE brant_ai.model_call SET state = 'unknown', code = 'TOOL_UNAVAILABLE', settled_at = now()` + where(open),
		"a cause the ledger does not know": `UPDATE brant_ai.model_call SET state = 'unknown', code = 'TOOL_UNAVAILABLE', settled_at = now(),
			unknown_cause = 'lost', charge_basis = 'assumed_reservation', charge_rule = 'ai.unknown_call_charge.v1', assumed_at = now()` + where(open),
		"an unknown call deleted": `DELETE FROM brant_ai.model_call` + where(c1),
	} {
		if err := w.exec("company.A", stmt); err == nil {
			t.Fatalf("%s: the statement went through", what)
		}
	}
	rows, err := ev.Calls(w.agent, "task.assumed")
	w.must(err)
	if got := rows[0]; got.State != executionevidence.StateUnknown || got.UnknownCause != executionevidence.CauseTimeout ||
		got.ChargeRule != executionevidence.RuleUnknownCharge || !got.AssumedAt.Equal(c1.AssumedAt) || got.Reserved.MinorString() != "1" {
		t.Fatalf("the unknown call after the refused statements: %+v", got)
	}

	// The move the ledger still takes, once: out of unknown to a known outcome with a known cost —
	// what a person would record from the provider's statement (no command does it yet). The row
	// keeps why it was unknown, the basis, the rule and the time of the assumption it replaces; the
	// charge is the known cost from then on, and what the assumption overcharged is free again.
	corrected, err := ev.Settle(w.agent, c3.CallID, known)
	w.must(err)
	if _, charged = corrected.AssumedCharge(); charged || corrected.State != executionevidence.StateSucceeded || corrected.Cost == nil ||
		!corrected.Cost.IsZero() || corrected.UnknownCause != executionevidence.CauseStop ||
		corrected.ChargeBasis != executionevidence.ChargeAssumedReservation || corrected.ChargeRule != executionevidence.RuleUnknownCharge ||
		!corrected.AssumedAt.Equal(c3.AssumedAt) || corrected.SettledAt.Before(c3.SettledAt) {
		t.Fatalf("the corrected call %+v", corrected)
	}
	w.spendIs("task.assumed", 4, 2, "0", "2", "0")
	if _, err = ev.Settle(w.agent, c3.CallID, known); err == nil {
		t.Fatal("a corrected call was settled again")
	}
	_, err = ev.Reserve(w.agent, capped, reservation("task.assumed", &priced))
	w.must(err)
	w.spendIs("task.assumed", 5, 2, "0", "2", "1")
}

// Once and only once, under concurrency: eight settlements of one reserved call as unknown, with
// different causes, while eight reservations of the same task arrive. One settlement records the
// call; the charge is counted once whatever the order — as open before it, as assumed after it —
// so the reservations granted are exactly those the cap has room for.
func TestAnUnknownModelCallIsChargedOnce(t *testing.T) {
	w := newAgentWorld(t, false)
	r := w.runner(model.NewScripted("scripted-q01-v1"))
	ev := w.c.AI.Evidence
	usd := kernel.MustCurrency("USD", 2)
	priced := pricedProfile()
	five, _ := kernel.NewMoney(usd, 5)
	limits := executionevidence.Limits{MaxModelCalls: 100, Currency: usd, Source: "task", MaxCost: &five}
	reservation := executionevidence.Reservation{TaskID: "task.once", TaskVersion: 1, Kind: executionevidence.KindModel, Bundle: r.Ref(),
		Profile: &priced, PromptSHA: r.Bundle.PromptSHA256}
	first, err := ev.Reserve(w.agent, limits, reservation)
	w.must(err)

	causes := []string{executionevidence.CauseTimeout, executionevidence.CauseStop, executionevidence.CauseIncompleteAnswer}
	settled, reserved := make(chan error, 8), make(chan error, 8)
	var start sync.WaitGroup
	start.Add(1)
	for i := range 8 {
		go func() {
			start.Wait()
			_, err := ev.Settle(w.agent, first.CallID, unknownOutcome(causes[i%len(causes)]))
			settled <- err
		}()
		go func() {
			start.Wait()
			_, err := ev.Reserve(w.agent, limits, reservation)
			reserved <- err
		}()
	}
	start.Done()
	won, granted, refused := 0, 0, 0
	for range 8 {
		if err := <-settled; err == nil {
			won++
		} else if !strings.Contains(err.Error(), "already unknown") {
			t.Fatalf("a losing settlement: %v", err)
		}
		switch err := <-reserved; code(err) {
		case "OK":
			granted++
		case "BUDGET_EXHAUSTED":
			refused++
		default:
			t.Fatal(err)
		}
	}
	// The cap is 0.05 and the first call holds 0.01 of it throughout: four more fit.
	if won != 1 || granted != 4 || refused != 4 {
		t.Fatalf("%d settlements won, %d reservations granted, %d refused", won, granted, refused)
	}
	calls, err := ev.Calls(w.agent, "task.once")
	w.must(err)
	if len(calls) != 5 || calls[0].State != executionevidence.StateUnknown || !slices.Contains(causes, calls[0].UnknownCause) ||
		calls[0].ChargeRule != executionevidence.RuleUnknownCharge || !calls[0].AssumedAt.Equal(calls[0].SettledAt) {
		t.Fatalf("ledger %+v", calls)
	}
	w.spendIs("task.once", 5, 1, "0", "1", "4")
}

// A request that was sent and whose answer was not read whole — the answer broke off, or a 200
// carried something that is not an answer — used to be recorded as an unavailable model at a cost
// of zero. It is an unknown outcome now, charged by assumption (owner decision 2026-12-10, point
// 4). What the runner does next is what it did before: it asks again as a retry, within
// max_retries, and pauses the task (model_unavailable) when they are used; it asks the model
// exactly as often as for an unavailable model (TestAgentRunnerPausesAtItsBudget: three calls,
// one scripted step left) and a paused task gets no further call.
func TestAgentRunnerChargesAnAnswerItCouldNotRead(t *testing.T) {
	w := newAgentWorld(t, false)
	cutOff := &model.CallError{Err: fmt.Errorf("%w: reading the answer: %w", model.ErrIncompleteAnswer, io.ErrUnexpectedEOF),
		Facts: model.CallFacts{Transport: model.TransportOther}}
	unreadable := &model.CallError{Err: openaicompat.ErrMalformed, Facts: model.CallFacts{Status: 200}}
	timedOut := &model.CallError{Err: fmt.Errorf("%w: %w", model.ErrUnavailable, context.DeadlineExceeded),
		Facts: model.CallFacts{Transport: model.TransportTimeout}}

	// One unreadable answer, then the model answers: asked twice, the second call a retry.
	m := model.NewScripted("scripted-q01-v1", model.Step{Err: unreadable}, done("没有可做的事。"))
	r := w.runner(m)
	var log bytes.Buffer
	r.Logger = slog.New(slog.NewTextHandler(&log, nil))
	w.aiTask("task.unreadable", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r), evdapi.CommandRegisterSource)
	res := w.turnOn(r, "task.unreadable")
	if res.Paused != "" || res.ModelCalls != 2 || res.Lifecycle != tskapi.StateWaitingInput || m.Remaining() != 0 {
		t.Fatalf("turn %+v, %d steps left", res, m.Remaining())
	}
	calls := w.ledger("task.unreadable")
	charge, charged := calls[0].AssumedCharge()
	if len(calls) != 2 || calls[0].State != executionevidence.StateUnknown || calls[0].Retry || calls[0].Cost != nil ||
		calls[0].Code != "TOOL_UNAVAILABLE" || calls[0].UnknownCause != executionevidence.CauseIncompleteAnswer ||
		calls[0].ChargeBasis != executionevidence.ChargeAssumedReservation || calls[0].ChargeRule != executionevidence.RuleUnknownCharge ||
		!charged || !charge.IsZero() || calls[1].State != executionevidence.StateSucceeded || !calls[1].Retry || calls[1].UnknownCause != "" {
		t.Fatalf("ledger %+v", calls)
	}
	if line := log.String(); strings.Count(line, `msg="model call failed"`) != 1 || !strings.Contains(line, "class=incomplete") ||
		!strings.Contains(line, "http_status=200") {
		t.Fatalf("log:\n%s", line)
	}
	w.spendIs("task.unreadable", 2, 1, "0", "0", "0")

	// The answer keeps breaking off: retried twice (max_retries 2), then the task pauses. Three
	// calls, the fourth step never asked — the counts of an unavailable model.
	m = model.NewScripted("scripted-q01-v1", model.Step{Err: cutOff}, model.Step{Err: unreadable}, model.Step{Err: cutOff}, model.Step{Err: cutOff})
	r = w.runner(m)
	w.aiTask("task.cut", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r), evdapi.CommandRegisterSource)
	res = w.turnOn(r, "task.cut")
	if res.Paused != tskapi.PauseModelUnavailable || res.ModelCalls != 3 || m.Remaining() != 1 || res.Lifecycle != tskapi.StatePaused {
		t.Fatalf("turn %+v, %d steps left", res, m.Remaining())
	}
	var rows []string
	for _, c := range w.ledger("task.cut") {
		rows = append(rows, fmt.Sprintf("%s/%s/%t/%t", c.State, c.UnknownCause, c.Retry, c.Cost == nil))
	}
	if fmt.Sprint(rows) != "[unknown/incomplete_answer/false/true unknown/incomplete_answer/true/true unknown/incomplete_answer/true/true]" {
		t.Fatalf("ledger %v", rows)
	}
	v := w.taskView("task.cut")
	if !strings.Contains(v.Pause.Reason, "TOOL_UNAVAILABLE") || !strings.Contains(v.Pause.Reason, "BUDGET_EXHAUSTED at /budget/max_retries") ||
		!strings.Contains(v.Pause.Reason, "spent 3 model calls, 0 tool calls, 2 retries") ||
		!strings.Contains(v.Pause.Reason, "cost 0.00 USD settled, 0.00 USD assumed for 3 calls of unknown outcome and 0.00 USD open") {
		t.Fatalf("pause %+v", v.Pause)
	}
	if res = w.turnOn(r, "task.cut"); res.ModelCalls != 0 || res.Skipped == "" || m.Remaining() != 1 {
		t.Fatalf("a paused task got a turn: %+v, %d steps left", res, m.Remaining())
	}

	// A task that is out of model calls only because of unknown calls cannot proceed: two calls
	// allowed, a timeout and a broken answer use them, and the third reservation is refused for the
	// calls, not for the retries; the model's answer is never asked for. A person who resumes the
	// task changes nothing of that: the next turn pauses again without a call.
	m = model.NewScripted("scripted-q01-v1", model.Step{Err: timedOut}, model.Step{Err: cutOff}, done("没有可做的事。"))
	r = w.runner(m)
	w.aiTask("task.out", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(2, 5), bundleRef(r), evdapi.CommandRegisterSource)
	res = w.turnOn(r, "task.out")
	if res.Paused != tskapi.PauseBudgetExhausted || res.ModelCalls != 2 || m.Remaining() != 1 {
		t.Fatalf("turn %+v, %d steps left", res, m.Remaining())
	}
	rows = rows[:0]
	for _, c := range w.ledger("task.out") {
		rows = append(rows, c.State+"/"+c.UnknownCause)
	}
	v = w.taskView("task.out")
	if fmt.Sprint(rows) != "[unknown/timeout unknown/incomplete_answer]" || !strings.Contains(v.Pause.Reason, "BUDGET_EXHAUSTED at /budget/max_model_calls") ||
		!strings.Contains(v.Pause.Reason, "assumed for 2 calls of unknown outcome") {
		t.Fatalf("ledger %v, pause %+v", rows, v.Pause)
	}
	_, err := w.c.TSK.ResumeTask(w.clerk, tskapi.ResumeTask{IdempotencyKey: w.key(), TaskID: "task.out", ExpectedVersion: v.TaskVersion, Reason: "再试一次"})
	w.must(err)
	res = w.turnOn(r, "task.out")
	if res.Paused != tskapi.PauseBudgetExhausted || res.ModelCalls != 0 || m.Remaining() != 1 || len(w.ledger("task.out")) != 2 {
		t.Fatalf("the resumed task %+v, %d steps left", res, m.Remaining())
	}
}

// ai/000007 as brant-migrate applies it (newOldSchema: brant_ai's execution evidence as its earlier
// files made it, holding the calls of two tenants as the ledger wrote them — one still reserved, one
// succeeded, two of unknown outcome — copied without the new columns; then the file as the
// migrator, in one transaction, with no scope set). Every row stays. The unknown calls of both
// tenants fall under the rule: charged at the reservation by assumption, their cause "not
// recorded" (the ledger did not keep it then), the time the migration's. The other calls carry
// nothing of it. The guard is back in place afterwards.
func TestTheUnknownChargeMigrationAsItIsApplied(t *testing.T) {
	usd := kernel.MustCurrency("USD", 2)
	priced := pricedProfile()
	var tenants []string
	for range 2 {
		w := newAgentWorld(t, false)
		r := w.runner(model.NewScripted("scripted-q01-v1"))
		ev := w.c.AI.Evidence
		limits := executionevidence.Limits{MaxModelCalls: 10, Currency: usd, Source: "task"}
		var calls []executionevidence.Call
		for range 4 {
			c, err := ev.Reserve(w.agent, limits, executionevidence.Reservation{TaskID: "task.old", TaskVersion: 1, Kind: executionevidence.KindModel,
				Bundle: r.Ref(), Profile: &priced, PromptSHA: r.Bundle.PromptSHA256})
			w.must(err)
			calls = append(calls, c)
		}
		zero, _ := kernel.NewMoney(usd, 0)
		in := int64(10)
		_, err := ev.Settle(w.agent, calls[1].CallID, executionevidence.Outcome{State: executionevidence.StateSucceeded, ModelReturned: "m",
			InputTokens: &in, OutputTokens: &in, Cost: &zero})
		w.must(err)
		_, err = ev.Settle(w.agent, calls[2].CallID, unknownOutcome(executionevidence.CauseTimeout))
		w.must(err)
		_, err = ev.Settle(w.agent, calls[3].CallID, unknownOutcome(executionevidence.CauseStop))
		w.must(err)
		tenants = append(tenants, w.tenant)
	}

	o := newOldSchema(t, "ai", "000007_ai_model_call_unknown_charge.sql")
	o.only = []string{"execution_bundle", "task_budget", "model_call"}
	for _, tenant := range tenants {
		o.copyFrom(tenant)
	}
	type row struct {
		seq                int
		state, cause       string
		basis, rule        string
		reserved           string
		assumed, costKnown bool
	}
	rowsOf := func(tenant string, migrated bool) []row {
		t.Helper()
		columns := `'', '', '', false`
		if migrated {
			columns = `coalesce(unknown_cause, ''), coalesce(charge_basis, ''), coalesce(charge_rule, ''), assumed_at IS NOT NULL`
		}
		var out []row
		o.must(pgx.BeginFunc(context.Background(), o.migrator, func(tx pgx.Tx) error {
			ctx := context.Background()
			if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, tenant); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT seq, state, reserved_minor::text, cost_minor IS NOT NULL, `+columns+` FROM `+o.schema+`.model_call
				WHERE task_id = 'task.old' ORDER BY seq`)
			if err != nil {
				return err
			}
			var x row
			_, err = pgx.ForEachRow(rows, []any{&x.seq, &x.state, &x.reserved, &x.costKnown, &x.cause, &x.basis, &x.rule, &x.assumed}, func() error {
				out = append(out, x)
				return nil
			})
			return err
		}))
		return out
	}
	for _, tenant := range tenants {
		if got := fmt.Sprint(rowsOf(tenant, false)); got != "[{1 reserved    1 false false} {2 succeeded    1 false true} {3 unknown    1 false false} {4 unknown    1 false false}]" {
			t.Fatalf("%s before the file: %s", tenant, got)
		}
	}
	before := time.Now().Add(-time.Minute)
	if err := o.migrate(); err != nil {
		t.Fatal(err)
	}
	for _, tenant := range tenants {
		want := "[{1 reserved    1 false false} {2 succeeded    1 false true}" +
			" {3 unknown not_recorded assumed_reservation ai.unknown_call_charge.v1 1 true false}" +
			" {4 unknown not_recorded assumed_reservation ai.unknown_call_charge.v1 1 true false}]"
		if got := fmt.Sprint(rowsOf(tenant, true)); got != want {
			t.Fatalf("%s after the file: %s", tenant, got)
		}
	}
	// The time of the assumption is the migration's, later than the calls' own settlement; and the
	// guard and row level security are back: in a company's scope the migrator can neither change
	// the assumption nor see the other tenant's calls.
	scoped := func(tenant string, fn func(ctx context.Context, tx pgx.Tx) error) error {
		ctx := context.Background()
		return pgx.BeginFunc(ctx, o.migrator, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', 'company.A', true)`, tenant); err != nil {
				return err
			}
			return fn(ctx, tx)
		})
	}
	o.must(scoped(tenants[0], func(ctx context.Context, tx pgx.Tx) error {
		var late, visible int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE assumed_at >= settled_at AND assumed_at >= $1), count(*) FROM `+o.schema+`.model_call
			WHERE state = 'unknown'`, before).Scan(&late, &visible); err != nil {
			return err
		}
		if late != 2 || visible != 2 {
			return fmt.Errorf("%d unknown calls visible in one tenant's scope, %d with the migration's time", visible, late)
		}
		return nil
	}))
	for what, stmt := range map[string]string{
		"the cause of a migrated call":        `UPDATE ` + o.schema + `.model_call SET unknown_cause = 'timeout' WHERE state = 'unknown'`,
		"the rule of a migrated call":         `UPDATE ` + o.schema + `.model_call SET charge_rule = 'other.rule' WHERE state = 'unknown'`,
		"an assumed charge on a known call":   `UPDATE ` + o.schema + `.model_call SET unknown_cause = 'not_recorded' WHERE state = 'succeeded'`,
		"a reserved call unknown, no charge":  `UPDATE ` + o.schema + `.model_call SET state = 'unknown', code = 'TOOL_UNAVAILABLE', settled_at = now() WHERE state = 'reserved'`,
		"a migrated call's reservation moved": `UPDATE ` + o.schema + `.model_call SET reserved_minor = 0 WHERE state = 'unknown'`,
	} {
		err := scoped(tenants[0], func(ctx context.Context, tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, stmt)
			if err == nil && tag.RowsAffected() == 0 {
				return fmt.Errorf("the statement met no row")
			}
			return err
		})
		if err == nil || strings.Contains(err.Error(), "met no row") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// A settlement as the ledger writes it from now on, in the migrated schema: reserved to unknown
	// with its charge in the one statement; and the one move out of unknown, which keeps the record.
	o.must(scoped(tenants[0], func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE `+o.schema+`.model_call SET state = 'unknown', code = 'TOOL_UNAVAILABLE', settled_at = now(),
			unknown_cause = 'incomplete_answer', charge_basis = 'assumed_reservation', charge_rule = 'ai.unknown_call_charge.v1', assumed_at = now()
			WHERE state = 'reserved'`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE `+o.schema+`.model_call SET state = 'succeeded', cost_minor = 0, code = NULL, model_returned = 'm',
			settled_at = now() WHERE seq = 3`)
		return err
	}))
	if got := fmt.Sprint(rowsOf(tenants[0], true)); got != "[{1 unknown incomplete_answer assumed_reservation ai.unknown_call_charge.v1 1 true false}"+
		" {2 succeeded    1 false true} {3 succeeded not_recorded assumed_reservation ai.unknown_call_charge.v1 1 true true}"+
		" {4 unknown not_recorded assumed_reservation ai.unknown_call_charge.v1 1 true false}]" {
		t.Fatalf("after the settlements in the migrated schema: %s", got)
	}
}
