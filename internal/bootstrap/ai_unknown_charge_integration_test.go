//go:build integration

package bootstrap_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-brant/internal/ai"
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
// assumption — at once, whatever the cause, the runner's own stop included; the row stays unknown and
// says why, on what basis, under which rule and when; the system gives nothing back. What a person
// states later, from the provider's bill, is in ai_model_call_correction_integration_test.go.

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

// refusedBy says what refused a statement: the SQLSTATE and the message PostgreSQL gave.
func refusedBy(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code + " " + pg.Message
	}
	if err == nil {
		return "not refused"
	}
	return "no SQLSTATE: " + err.Error()
}

// The budget before and after, for each limit. Cost: a reservation is open until it is settled; an
// unknown outcome moves it to the assumed part, where it stays and fills the cap beside the known
// cost of the other calls, for a timeout, a stop and an incomplete answer alike. Model calls: an
// unknown call keeps its place, so a task out of calls because of unknown calls stays out. For
// good: nothing settles a call out of unknown — not the ledger's Settle, by any principal, and not a
// statement of the application role or of the schema's owner — and the settlement to unknown takes
// the charge only as the rule states it.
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
	five, _ := kernel.NewMoney(usd, 5)
	capped := executionevidence.Limits{MaxModelCalls: 10, Currency: usd, Source: "task", MaxCost: &five}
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

	// A known outcome beside it, at a cost that is not zero and not its reservation: 2000 input
	// tokens at 10 USD a million are 0.02 USD. It is settled; the assumed charge does not move, and
	// no token is counted for the call nothing is known about.
	c2 := reserve()
	in, out := int64(2000), int64(0)
	cost, err := priced.Cost(usd, in, out)
	w.must(err)
	known := executionevidence.Outcome{State: executionevidence.StateSucceeded, ModelReturned: "m", InputTokens: &in, OutputTokens: &out, Cost: &cost}
	c2, err = ev.Settle(w.agent, c2.CallID, known)
	w.must(err)
	if _, charged = c2.AssumedCharge(); charged || cost.MinorString() != "2" || c2.UnknownCause != "" || c2.ChargeBasis != "" || c2.ChargeRule != "" ||
		!c2.AssumedAt.IsZero() {
		t.Fatalf("a succeeded call carries an assumed charge: %+v (cost %s)", c2, cost.MinorString())
	}
	if s := w.spendIs("task.assumed", 2, 1, "2", "1", "0"); s.Tokens != 2000 || s.Total().MinorString() != "3" {
		t.Fatalf("spend %+v", s)
	}

	// The runner's own stop and an answer that was not read whole are charged the same.
	c3, err := ev.Settle(w.agent, reserve().CallID, unknownOutcome(executionevidence.CauseStop))
	w.must(err)
	w.spendIs("task.assumed", 3, 2, "2", "2", "0")
	open := reserve()
	w.spendIs("task.assumed", 4, 2, "2", "2", "1")

	// The cost cap is 0.05: 0.02 known, 0.02 assumed and 0.01 open fill it. The next reservation is
	// refused at the cost cap, and still is once the open call is unknown too: its reservation
	// moved from open to assumed and nothing came back.
	refusedAtTheCap := func(when string) {
		t.Helper()
		_, err := ev.Reserve(w.agent, capped, reservation("task.assumed", &priced))
		if code(err) != "BUDGET_EXHAUSTED" || path(err) != "/budget/max_cost" {
			t.Fatalf("a reservation beyond the cap %s: %s at %q", when, code(err), path(err))
		}
	}
	refusedAtTheCap("with a call open")
	c4, err := ev.Settle(w.agent, open.CallID, unknownOutcome(executionevidence.CauseIncompleteAnswer))
	w.must(err)
	for _, c := range []executionevidence.Call{c3, c4} {
		if charge, charged = c.AssumedCharge(); !charged || charge.MinorString() != "1" || c.ChargeRule != executionevidence.RuleUnknownCharge {
			t.Fatalf("call %s (%s): %+v", c.CallID, c.UnknownCause, c)
		}
	}
	if c3.UnknownCause != executionevidence.CauseStop || c4.UnknownCause != executionevidence.CauseIncompleteAnswer {
		t.Fatalf("causes %s, %s", c3.UnknownCause, c4.UnknownCause)
	}
	if s := w.spendIs("task.assumed", 4, 3, "2", "3", "0"); s.Total().MinorString() != "5" {
		t.Fatalf("spend %+v", s)
	}
	refusedAtTheCap("with every call settled")
	refusedAtTheCap("again")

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

	// For good, in the ledger's own code: no call is settled out of unknown — to unknown again, to a
	// known outcome at its cost, to "unavailable" at zero (which would release the charge) — by the
	// agent, a person or the system; a known call never becomes unknown; an unknown outcome names a
	// cause the settlement can state.
	zero, _ := kernel.NewMoney(usd, 0)
	released := executionevidence.Outcome{State: executionevidence.StateUnavailable, Code: "TOOL_UNAVAILABLE", Cost: &zero}
	for who, ctx := range map[string]context.Context{"the agent": w.agent, "a person": w.clerk, "the system": w.sys} {
		for what, o := range map[string]executionevidence.Outcome{"unknown again": unknownOutcome(executionevidence.CauseStop),
			"a known outcome": known, "unavailable at zero": released} {
			if _, err = ev.Settle(ctx, c1.CallID, o); err == nil || !strings.Contains(err.Error(), "already unknown") {
				t.Fatalf("%s settled an unknown call to %s: %v", who, what, err)
			}
		}
	}
	if _, err = ev.Settle(w.agent, c2.CallID, unknownOutcome(executionevidence.CauseTimeout)); err == nil {
		t.Fatal("a succeeded call became unknown")
	}
	for _, cause := range []string{"", executionevidence.CauseNotRecorded, executionevidence.CauseInterrupted, "lost"} {
		fresh, err := ev.Reserve(w.agent, executionevidence.Limits{MaxModelCalls: 10, Currency: usd, Source: "task"}, reservation("task.causes", &free))
		w.must(err)
		if _, err = ev.Settle(w.agent, fresh.CallID, unknownOutcome(cause)); !errors.Is(err, executionevidence.ErrInvalid) {
			t.Fatalf("an unknown outcome with the cause %q: %v", cause, err)
		}
	}

	// And in the table, whoever writes: each statement is refused, and by what is named — the guard
	// (23000, its own words), a check (23514) or, for the application role, a privilege it does not
	// hold (42501); the schema's owner, who holds every privilege, meets the guard there. The
	// statements a reviewer got through before the guard closed are among them: an unknown call
	// moved to "unavailable" at zero, or to a cost of any size, and a charge under a cause, a rule
	// or a time of the writer's choosing.
	reserved, err := ev.Reserve(w.agent, executionevidence.Limits{MaxModelCalls: 10, Currency: usd, Source: "task"}, reservation("task.guard", &priced))
	w.must(err)
	where := func(c executionevidence.Call) string { return ` WHERE call_id = '` + c.CallID + `'` }
	const (
		settledOnce = "23000 brant_ai.model_call: call"
		withCharge  = "is settled unknown with its cause and its charge assumed at the settlement"
		noDelete    = "23000 model_call: execution evidence is never deleted"
		check       = "23514 "
		privilege   = "42501 permission denied for table model_call"
		toUnknown   = `UPDATE brant_ai.model_call SET state = 'unknown', code = 'TOOL_UNAVAILABLE', settled_at = now()`
		theCharge   = `, charge_basis = 'assumed_reservation', charge_rule = 'ai.unknown_call_charge.v1'`
	)
	for _, x := range []struct{ what, stmt, app, owner string }{
		{"another rule on an unknown call", `UPDATE brant_ai.model_call SET charge_rule = 'other.rule'` + where(c1), settledOnce, settledOnce},
		{"another cause on an unknown call", `UPDATE brant_ai.model_call SET unknown_cause = 'stop'` + where(c1), settledOnce, settledOnce},
		{"another time on an unknown call", `UPDATE brant_ai.model_call SET assumed_at = now()` + where(c1), settledOnce, settledOnce},
		{"a reservation changed", `UPDATE brant_ai.model_call SET reserved_minor = 0` + where(c1), privilege, settledOnce},
		{"a reserved call's deadline moved", `UPDATE brant_ai.model_call SET settle_by = now() + interval '1 day'` + where(reserved), privilege, settledOnce},
		{"an unknown call moved to unavailable at zero", `UPDATE brant_ai.model_call SET state = 'unavailable', cost_minor = 0, unknown_cause = NULL,
			charge_basis = NULL, charge_rule = NULL, assumed_at = NULL` + where(c1), settledOnce, settledOnce},
		{"an unknown call moved to a cost above the cap", `UPDATE brant_ai.model_call SET state = 'succeeded', cost_minor = 100000, code = NULL,
			model_returned = 'm', unknown_cause = NULL, charge_basis = NULL, charge_rule = NULL, assumed_at = NULL` + where(c1), settledOnce, settledOnce},
		{"an unknown call moved to a known outcome, the assumption kept", `UPDATE brant_ai.model_call SET state = 'succeeded', cost_minor = 0,
			code = NULL, model_returned = 'm'` + where(c1), settledOnce, settledOnce},
		{"an assumed charge on a known call", `UPDATE brant_ai.model_call SET unknown_cause = 'timeout', assumed_at = now()` + theCharge + where(c2),
			settledOnce, settledOnce},
		{"unknown without its charge", toUnknown + where(reserved), withCharge, withCharge},
		{"unknown with the cause of the rows before the ledger kept it", toUnknown + `, unknown_cause = 'not_recorded', assumed_at = now()` +
			theCharge + where(reserved), withCharge, withCharge},
		{"unknown with a time of its own", toUnknown + `, unknown_cause = 'timeout', assumed_at = now() - interval '1 day'` + theCharge +
			where(reserved), withCharge, withCharge},
		{"unknown with a cause the ledger does not know", toUnknown + `, unknown_cause = 'lost', assumed_at = now()` + theCharge + where(reserved),
			check, check},
		{"unknown under a rule of its own", toUnknown + `, unknown_cause = 'timeout', assumed_at = now(), charge_basis = 'assumed_reservation',
			charge_rule = 'other.rule'` + where(reserved), check, check},
		{"unknown on a basis of its own", toUnknown + `, unknown_cause = 'timeout', assumed_at = now(), charge_basis = 'free',
			charge_rule = 'ai.unknown_call_charge.v1'` + where(reserved), check, check},
		{"a known outcome with an assumed charge", `UPDATE brant_ai.model_call SET state = 'unavailable', code = 'TOOL_UNAVAILABLE', cost_minor = 0,
			settled_at = now(), unknown_cause = 'timeout', assumed_at = now()` + theCharge + where(reserved), settledOnce, settledOnce},
		{"an unknown call deleted", `DELETE FROM brant_ai.model_call` + where(c1), privilege, noDelete},
	} {
		if got := refusedBy(w.exec("company.A", x.stmt)); !strings.Contains(got, x.app) {
			t.Errorf("%s, as the application role: %s; want %q", x.what, got, x.app)
		}
		if got := refusedBy(migratorTx(w.world, x.stmt)); !strings.Contains(got, x.owner) {
			t.Errorf("%s, as the schema's owner: %s; want %q", x.what, got, x.owner)
		}
	}
	// What the ledger itself writes is what the guard takes: the one statement of a settlement to
	// unknown, as the application role (Settle above), and nothing else moved.
	rows, err := ev.Calls(w.agent, "task.assumed")
	w.must(err)
	if got := rows[0]; got.State != executionevidence.StateUnknown || got.UnknownCause != executionevidence.CauseTimeout ||
		got.ChargeRule != executionevidence.RuleUnknownCharge || !got.AssumedAt.Equal(c1.AssumedAt) || got.Reserved.MinorString() != "1" ||
		got.Cost != nil {
		t.Fatalf("the unknown call after the refused statements: %+v", got)
	}
	if left, err := ev.Calls(w.agent, "task.guard"); err != nil || len(left) != 1 || left[0].State != executionevidence.StateReserved {
		t.Fatalf("the reserved call after the refused statements: %+v, %v", left, err)
	}
	w.spendIs("task.assumed", 4, 3, "2", "3", "0")

	// A reservation's deadline is bounded: the application role cannot insert a model call that is
	// never taken for interrupted — a deadline that never comes, or one more than a day after the
	// reservation — nor a deadline before the reservation or on a tool call. A check refuses each
	// (23514), the one named; a deadline a day after the reservation is the longest it takes.
	probe := func(id string, seq int, kind, deadline string) error {
		model := `profile_id, provider, model_requested, prompt_sha256, NULL`
		if kind == executionevidence.KindTool {
			model = `NULL, NULL, NULL, NULL, 'source.register'`
		}
		return w.exec("company.A", `INSERT INTO brant_ai.model_call (tenant_id, company_id, call_id, task_id, seq, kind, retry, state, actor_id,
			task_version, bundle_id, bundle_sha256, profile_id, provider, model_requested, prompt_sha256, tool_command, currency, minor_units,
			reserved_minor, reserved_at, settle_by)
			SELECT tenant_id, company_id, '`+id+`', task_id, `+fmt.Sprint(seq)+`, '`+kind+`', retry, 'reserved', actor_id, task_version, bundle_id,
				bundle_sha256, `+model+`, currency, minor_units, reserved_minor, reserved_at, `+deadline+`
			FROM brant_ai.model_call`+where(reserved))
	}
	for what, x := range map[string]struct{ kind, deadline, constraint string }{
		"a deadline that never comes":       {executionevidence.KindModel, `'infinity'`, "model_call_settle_by_bound"},
		"a deadline past a day":             {executionevidence.KindModel, `reserved_at + interval '1 day 1 second'`, "model_call_settle_by_bound"},
		"a deadline years on":               {executionevidence.KindModel, `reserved_at + interval '10 years'`, "model_call_settle_by_bound"},
		"a deadline before the reservation": {executionevidence.KindModel, `reserved_at - interval '1 second'`, "model_call_settle_by_bound"},
		"a deadline on a tool call":         {executionevidence.KindTool, `reserved_at + interval '1 minute'`, "model_call_settle_by_check"},
	} {
		err := probe("aic.probe.refused", 90, x.kind, x.deadline)
		var pg *pgconn.PgError
		if got := refusedBy(err); !strings.HasPrefix(got, check) || !errors.As(err, &pg) || pg.ConstraintName != x.constraint {
			t.Errorf("%s: %s; want a violation of %s", what, got, x.constraint)
		}
	}
	w.must(probe("aic.probe.day", 91, executionevidence.KindModel, `reserved_at + interval '1 day'`))
	if left, err := ev.Calls(w.agent, "task.guard"); err != nil || len(left) != 2 || left[1].CallID != "aic.probe.day" ||
		left[1].SettleBy.Sub(left[1].ReservedAt) != executionevidence.MaxSettleWithin {
		t.Fatalf("the calls of the guard's task after the probes: %+v, %v", left, err)
	}
	// And the ledger's own Reserve refuses a deadline beyond that before it reaches the table.
	if _, err = ev.Reserve(w.agent, executionevidence.Limits{MaxModelCalls: 10, Currency: usd, Source: "task"}, executionevidence.Reservation{
		TaskID: "task.guard", TaskVersion: 1, Kind: executionevidence.KindModel, Bundle: r.Ref(), Profile: &priced, PromptSHA: r.Bundle.PromptSHA256,
		SettleWithin: executionevidence.MaxSettleWithin + time.Second}); !errors.Is(err, executionevidence.ErrInvalid) {
		t.Fatalf("a reservation with a deadline beyond a day: %v", err)
	}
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

// pricedRunner is the agent runner of the world's company with model m under the priced profile:
// its bundle is that profile's, and every model call reserves 0.01 USD.
func (w *agentWorld) pricedRunner(m model.Port) *execution.Runner {
	w.t.Helper()
	r, err := w.c.AI.Runner(ai.RunnerConfig{Scopes: []kernel.Scope{w.scope("company.A")}, Agents: []string{agentID}, Model: m,
		Profile: pricedProfile(), Budget: execution.Q01DefaultBudget(), Sources: w.c.EVD})
	w.must(err)
	w.must(r.Init(context.Background()))
	return r
}

// The cost cap reached through the runner, with money: a priced model, a task capped at 0.04 USD.
// The first call succeeds and costs 0.02 (2000 input tokens; its reservation was 0.01). The next
// two answers cannot be read: each is charged its reservation, 0.01, by assumption. That is the
// cap — 0.02 known and 0.02 assumed — so the reservation of the third retry is refused for the
// cost, the task pauses budget_exhausted (not model_unavailable: retries were left), the model is
// not asked again, and the pause says what is known and what is assumed.
func TestAgentRunnerPausesWhenKnownAndAssumedCostFillTheCap(t *testing.T) {
	w := newAgentWorld(t, false)
	unreadable := &model.CallError{Err: openaicompat.ErrMalformed, Facts: model.CallFacts{Status: 200}}
	first := calls(tc("c1", evdapi.CommandRegisterSource, evdapi.RegisterSource{SourceID: "src.cap", SourceKind: evdapi.KindManualText,
		ContentText: "合成询价 cap"}))
	first.Usage = model.Usage{InputTokens: 2000}
	m := model.NewScripted("scripted-q01-v1", first, model.Step{Err: unreadable}, model.Step{Err: unreadable}, done("没有可做的事。"))
	r := w.pricedRunner(m)
	budget := &tskapi.Budget{MaxModelCalls: 10, MaxRetries: 5, MaxCost: &tskapi.CostCap{Currency: "USD", MinorUnits: 2, Amount: "0.04"}}
	w.aiTask("task.cap", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budget, bundleRef(r), evdapi.CommandRegisterSource)
	res := w.turnOn(r, "task.cap")
	if res.Paused != tskapi.PauseBudgetExhausted || res.ModelCalls != 3 || res.ToolCalls != 1 || m.Remaining() != 1 || res.Lifecycle != tskapi.StatePaused {
		t.Fatalf("turn %+v, %d steps left", res, m.Remaining())
	}
	var rows []string
	for _, c := range w.ledger("task.cap") {
		if c.Kind != executionevidence.KindModel {
			continue
		}
		row := c.State + "/" + c.UnknownCause + "/reserved " + c.Reserved.MinorString()
		if c.Cost != nil {
			row += "/cost " + c.Cost.MinorString()
		}
		if charge, ok := c.AssumedCharge(); ok {
			row += "/assumed " + charge.MinorString()
		}
		rows = append(rows, row)
	}
	if fmt.Sprint(rows) != "[succeeded//reserved 1/cost 2 unknown/incomplete_answer/reserved 1/assumed 1 unknown/incomplete_answer/reserved 1/assumed 1]" {
		t.Fatalf("ledger %v", rows)
	}
	v := w.taskView("task.cap")
	if v.Pause == nil || v.Pause.Cause != tskapi.PauseBudgetExhausted || !strings.Contains(v.Pause.Reason, "BUDGET_EXHAUSTED at /budget/max_cost") ||
		!strings.Contains(v.Pause.Reason, "spent 3 model calls, 1 tool calls, 1 retries, 2000 tokens") ||
		!strings.Contains(v.Pause.Reason, "cost 0.02 USD settled, 0.02 USD assumed for 2 calls of unknown outcome and 0.00 USD open of 0.04 USD") {
		t.Fatalf("pause %+v", v.Pause)
	}
	if s := w.spendIs("task.cap", 3, 2, "2", "2", "0"); s.Total().MinorString() != "4" || s.Limits.MaxCost == nil || s.Limits.MaxCost.MinorString() != "4" {
		t.Fatalf("spend %+v", s)
	}
}

// A call the port says was not sent costs nothing, however it ended (owner decision 2026-12-10,
// point 4: not sent, class kept, cost zero): a connection that could not be made before the timeout
// is an unavailable model — not an unknown outcome charged by assumption — and is retried as one;
// and a call the runner's stop ended while its connection was still being made is a call not made:
// unavailable, nothing charged, the next turn asks. Under the priced profile, so that a charge
// would show.
func TestAgentRunnerChargesNothingForACallThatWasNotSent(t *testing.T) {
	w := newAgentWorld(t, false)
	noConnection := &model.CallError{Err: fmt.Errorf("%w: %w", model.ErrNotSent, context.DeadlineExceeded),
		Facts: model.CallFacts{Transport: model.TransportTimeout}}
	m := model.NewScripted("scripted-q01-v1", model.Step{Err: noConnection}, model.Step{Err: noConnection}, done("没有可做的事。"))
	r := w.pricedRunner(m)
	var log bytes.Buffer
	r.Logger = slog.New(slog.NewTextHandler(&log, nil))
	budget := &tskapi.Budget{MaxModelCalls: 10, MaxRetries: 2, MaxCost: &tskapi.CostCap{Currency: "USD", MinorUnits: 2, Amount: "0.02"}}
	w.aiTask("task.unsent", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budget, bundleRef(r), evdapi.CommandRegisterSource)
	res := w.turnOn(r, "task.unsent")
	if res.Paused != "" || res.ModelCalls != 3 || res.Lifecycle != tskapi.StateWaitingInput || m.Remaining() != 0 {
		t.Fatalf("turn %+v, %d steps left", res, m.Remaining())
	}
	var rows []string
	for _, c := range w.ledger("task.unsent") {
		if c.Kind != executionevidence.KindModel {
			continue
		}
		row := fmt.Sprintf("%s/%s/%t", c.State, c.UnknownCause, c.Retry)
		if c.Cost != nil {
			row += "/cost " + c.Cost.MinorString()
		}
		rows = append(rows, row)
	}
	if fmt.Sprint(rows) != "[unavailable//false/cost 0 unavailable//true/cost 0 succeeded//true/cost 1]" {
		t.Fatalf("ledger %v", rows)
	}
	// Charged by assumption, the two calls would have filled the cap of 0.02 and the third been refused.
	w.spendIs("task.unsent", 3, 0, "1", "0", "0")
	if line := log.String(); strings.Count(line, `msg="model call failed"`) != 2 || strings.Count(line, "class=unavailable") != 2 ||
		strings.Count(line, "transport="+model.TransportTimeout) != 2 || strings.Contains(line, "class=timeout") {
		t.Fatalf("log:\n%s", line)
	}

	// The stop ends a call whose connection is still being made.
	w.aiTask("task.unsent.stop", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budget, bundleRef(r), evdapi.CommandRegisterSource)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.Model = stopModel{stop: stop, err: &model.CallError{Err: fmt.Errorf("%w: %w", model.ErrNotSent, context.Canceled),
		Facts: model.CallFacts{Transport: model.TransportOther}}}
	log.Reset()
	res = w.stoppedTurn(r, ctx, "task.unsent.stop")
	if res.Paused != "" || res.Lifecycle != tskapi.StateRunning || res.ModelCalls != 1 ||
		res.Skipped != "the runner is stopping; the next model call is left to the next turn" {
		t.Fatalf("stopped during the connection: %+v", res)
	}
	stopped := w.ledger("task.unsent.stop")
	if len(stopped) != 1 || stopped[0].State != executionevidence.StateUnavailable || stopped[0].Cost == nil || !stopped[0].Cost.IsZero() ||
		stopped[0].UnknownCause != "" || stopped[0].Retry {
		t.Fatalf("ledger %+v", stopped)
	}
	w.spendIs("task.unsent.stop", 1, 0, "0", "0", "0")
	if strings.Contains(log.String(), "model call failed") {
		t.Fatalf("the stop was logged as the model's failure:\n%s", log.String())
	}
	r.Model = model.NewScripted("scripted-q01-v1", done("没有可做的事。"))
	if res = w.turnOn(r, "task.unsent.stop"); res.ModelCalls != 1 || res.Lifecycle != tskapi.StateWaitingInput {
		t.Fatalf("the next turn %+v", res)
	}
}

// later is a clock ahead of the system's.
type later time.Duration

func (d later) Now() time.Time { return time.Now().Add(time.Duration(d)) }

// A model call that was reserved and never settled — the worker was killed during the call or
// before it recorded the outcome, or its settlement failed — used to stay reserved for ever: one
// call and its reservation held as "open", looking like a call in flight. The next turn on the task
// settles it under the same rule once it can no longer be in flight: unknown, cause interrupted,
// charged its reservation by assumption. The budget does not move — what was open is assumed.
//
// "Can no longer be in flight" is the call's own deadline, which its runner states with the
// reservation: its model timeout, the grace of a stop and a minute. Whoever looks goes by that
// deadline, not by a timeout of its own, so workers with different timeouts cannot take each
// other's calls in flight. A call reserved without a deadline (before the ledger kept them, or by a
// runner that knows no timeout) is taken by the age of its reservation against the looking
// runner's own bound — its timeout twice, the grace and a minute — and never by a runner that
// knows no timeout. A tool call is never taken (it reserves nothing and counts in no limit). The
// runner that made the call, should it settle after all, is refused like any second settlement;
// and of a settlement and the sweeps that race it exactly one records the call.
func TestAgentRunnerSettlesAModelCallLeftReserved(t *testing.T) {
	w := newAgentWorld(t, false)
	ev := w.c.AI.Evidence
	usd := kernel.MustCurrency("USD", 2)
	priced := pricedProfile()
	limits := executionevidence.Limits{MaxModelCalls: 10, MaxRetries: 2, Currency: usd, Source: "task"}
	var r *execution.Runner
	left := func(task, kind string) executionevidence.Call {
		t.Helper()
		res := executionevidence.Reservation{TaskID: task, TaskVersion: 1, Kind: kind, Bundle: r.Ref()}
		if kind == executionevidence.KindModel {
			res.Profile, res.PromptSHA = &priced, r.Bundle.PromptSHA256
		} else {
			res.ToolCommand = evdapi.CommandRegisterSource
		}
		c, err := ev.Reserve(w.agent, limits, res)
		w.must(err)
		return c
	}
	states := func(task string) string {
		t.Helper()
		var out []string
		for _, c := range w.ledger(task) {
			out = append(out, c.Kind+"/"+c.State+"/"+c.UnknownCause)
		}
		return fmt.Sprint(out)
	}
	turn := func(task string, timeout time.Duration, ahead time.Duration) string {
		t.Helper()
		r = w.runner(model.NewScripted("scripted-q01-v1", done("没有可做的事。")))
		var log bytes.Buffer
		r.Logger, r.ModelTimeout, r.Clock = slog.New(slog.NewTextHandler(&log, nil)), timeout, later(ahead)
		w.aiTask(task, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(10, 2), bundleRef(r), evdapi.CommandRegisterSource)
		left(task, executionevidence.KindModel)
		left(task, executionevidence.KindTool)
		w.spendIs(task, 1, 0, "0", "0", "1")
		if res := w.turnOn(r, task); res.ModelCalls != 1 || res.Lifecycle != tskapi.StateWaitingInput {
			t.Fatalf("the turn on %s: %+v", task, res)
		}
		return log.String()
	}
	const timeout = 2 * time.Minute // twice that, the stop's grace and a minute: 5m10s

	// Not yet: the reservation is five minutes old. And never, for a runner that knows no timeout.
	if log := turn("task.left.young", timeout, 5*time.Minute); states("task.left.young") != "[model/reserved/ tool/reserved/ model/succeeded/]" ||
		strings.Contains(log, "model call interrupted") {
		t.Fatalf("a call five minutes old: %s\n%s", states("task.left.young"), log)
	}
	w.spendIs("task.left.young", 2, 0, "0", "0", "1")
	if log := turn("task.left.unbounded", 0, 10*time.Minute); states("task.left.unbounded") != "[model/reserved/ tool/reserved/ model/succeeded/]" ||
		strings.Contains(log, "model call interrupted") {
		t.Fatalf("a runner without a model timeout: %s\n%s", states("task.left.unbounded"), log)
	}

	// Five minutes and twenty seconds old: settled before the model is asked, the tool call left.
	log := turn("task.left", timeout, 5*time.Minute+20*time.Second)
	if states("task.left") != "[model/unknown/interrupted tool/reserved/ model/succeeded/]" || strings.Count(log, `msg="model call interrupted"`) != 1 {
		t.Fatalf("a call past the bound: %s\n%s", states("task.left"), log)
	}
	c := w.ledger("task.left")[0]
	if charge, ok := c.AssumedCharge(); !ok || charge.MinorString() != "1" || c.Cost != nil || c.Code != "TOOL_UNAVAILABLE" ||
		c.ChargeBasis != executionevidence.ChargeAssumedReservation || c.ChargeRule != executionevidence.RuleUnknownCharge ||
		c.AssumedAt.IsZero() || !c.AssumedAt.Equal(c.SettledAt) || c.LatencyMS != nil || c.InputSHA256 != "" {
		t.Fatalf("the interrupted call %+v", c)
	}
	// What was open is assumed: one call, 0.01, before and after.
	w.spendIs("task.left", 2, 1, "0", "1", "0")

	// The runner that made the call settles after all: refused, and the row is what it was.
	zero, _ := kernel.NewMoney(usd, 0)
	in := int64(10)
	late := executionevidence.Outcome{State: executionevidence.StateSucceeded, ModelReturned: "m", InputTokens: &in, OutputTokens: &in, Cost: &zero}
	if _, err := ev.Settle(w.agent, c.CallID, late); err == nil || !strings.Contains(err.Error(), "already unknown") {
		t.Fatalf("a settlement after the call was taken for interrupted: %v", err)
	}
	again, err := ev.SettleInterrupted(w.agent, "task.left", time.Now().Add(time.Hour), time.Minute)
	if err != nil || len(again) != 0 || states("task.left") != "[model/unknown/interrupted tool/reserved/ model/succeeded/]" {
		t.Fatalf("a second sweep: %+v, %v; %s", again, err, states("task.left"))
	}
	w.spendIs("task.left", 2, 1, "0", "1", "0")

	// A task that is not running gets its call recorded too: the turn does nothing else for a task
	// that waits for people. And a runner told to stop begins no such write.
	waiting := left("task.left", executionevidence.KindModel)
	r.Clock = later(5*time.Minute + 20*time.Second)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	tasks := r.Tasks
	r.Tasks = newStopTasks(r, stop, 1, "") // told to stop as the turn reads the task
	if res := w.stoppedTurn(r, ctx, "task.left"); res.ModelCalls != 0 || res.Lifecycle != tskapi.StateWaitingInput {
		t.Fatalf("the stopped turn on the waiting task: %+v", res)
	}
	r.Tasks = tasks
	if got := states("task.left"); got != "[model/unknown/interrupted tool/reserved/ model/succeeded/ model/reserved/]" {
		t.Fatalf("a stopped runner settled an interrupted call: %s", got)
	}
	if res := w.turnOn(r, "task.left"); res.ModelCalls != 0 || res.Lifecycle != tskapi.StateWaitingInput || !strings.Contains(res.Skipped, tskapi.StateWaitingInput) {
		t.Fatalf("the turn on the waiting task: %+v", res)
	}
	if got := states("task.left"); got != "[model/unknown/interrupted tool/reserved/ model/succeeded/ model/unknown/interrupted]" {
		t.Fatalf("a waiting task's call past the bound: %s", got)
	}
	if rows := w.ledger("task.left"); rows[3].CallID != waiting.CallID || !rows[3].AssumedAt.Equal(rows[3].SettledAt) {
		t.Fatalf("the waiting task's call %+v", rows[3])
	}
	w.spendIs("task.left", 3, 2, "0", "2", "0")

	// A call with a deadline of its own — its runner's timeout was an hour, so the deadline is an
	// hour, ten seconds and a minute after the reservation. A runner with a timeout of a second
	// leaves it, ten minutes on and an hour on; only past the deadline is it taken, and then also
	// by a runner that knows no timeout: the deadline is the call's, not the looking runner's.
	stamped := func(task string) executionevidence.Call {
		t.Helper()
		c, err := ev.Reserve(w.agent, limits, executionevidence.Reservation{TaskID: task, TaskVersion: 1, Kind: executionevidence.KindModel,
			Bundle: r.Ref(), Profile: &priced, PromptSHA: r.Bundle.PromptSHA256, SettleWithin: time.Hour + 10*time.Second + time.Minute})
		w.must(err)
		return c
	}
	long := stamped("task.left")
	if got := long.SettleBy.Sub(long.ReservedAt); got != time.Hour+70*time.Second {
		t.Fatalf("the deadline is %s after the reservation", got)
	}
	r.ModelTimeout = time.Second
	for _, ahead := range []time.Duration{10 * time.Minute, time.Hour} {
		r.Clock = later(ahead)
		if res := w.turnOn(r, "task.left"); res.ModelCalls != 0 {
			t.Fatalf("the turn %s on: %+v", ahead, res)
		}
		if rows := w.ledger("task.left"); rows[4].CallID != long.CallID || rows[4].State != executionevidence.StateReserved ||
			!rows[4].SettleBy.Equal(long.SettleBy) {
			t.Fatalf("a call in flight by its own deadline was taken %s on by a runner with a shorter timeout: %+v", ahead, rows[4])
		}
	}
	r.ModelTimeout, r.Clock = 0, later(time.Hour+80*time.Second)
	if res := w.turnOn(r, "task.left"); res.ModelCalls != 0 {
		t.Fatalf("the turn past the deadline: %+v", res)
	}
	if rows := w.ledger("task.left"); rows[4].State != executionevidence.StateUnknown || rows[4].UnknownCause != executionevidence.CauseInterrupted ||
		!rows[4].SettleBy.Equal(long.SettleBy) {
		t.Fatalf("a call past its own deadline: %+v", rows[4])
	}
	w.spendIs("task.left", 4, 3, "0", "3", "0")

	// One call, its runner's settlement and eight sweeps at once: exactly one of them records it.
	for round := range 4 {
		task := fmt.Sprintf("task.left.race.%d", round)
		raced := left(task, executionevidence.KindModel)
		outcomes := make(chan string, 9)
		var start sync.WaitGroup
		start.Add(1)
		go func() {
			start.Wait()
			if _, err := ev.Settle(w.agent, raced.CallID, late); err == nil {
				outcomes <- "settled"
			} else if strings.Contains(err.Error(), "already unknown") {
				outcomes <- ""
			} else {
				outcomes <- err.Error()
			}
		}()
		for range 8 {
			go func() {
				start.Wait()
				swept, err := ev.SettleInterrupted(w.agent, task, time.Now().Add(time.Hour), time.Minute)
				switch {
				case err != nil:
					outcomes <- err.Error()
				case len(swept) == 1 && swept[0].CallID == raced.CallID && swept[0].UnknownCause == executionevidence.CauseInterrupted:
					outcomes <- "interrupted"
				case len(swept) == 0:
					outcomes <- ""
				default:
					outcomes <- fmt.Sprintf("swept %+v", swept)
				}
			}()
		}
		start.Done()
		var won []string
		for range 9 {
			if o := <-outcomes; o != "" {
				won = append(won, o)
			}
		}
		rows, err := ev.Calls(w.agent, task)
		w.must(err)
		want := map[string]string{"settled": executionevidence.StateSucceeded, "interrupted": executionevidence.StateUnknown}
		if len(won) != 1 || len(rows) != 1 || want[won[0]] == "" || rows[0].State != want[won[0]] {
			t.Fatalf("round %d: %v recorded the call; the row is %s/%s", round, won, rows[0].State, rows[0].UnknownCause)
		}
	}
}

// heldModel is a model whose answer waits: it says when it was asked and answers when released.
type heldModel struct {
	asked, release chan struct{}
	answer         model.Step
}

func (m heldModel) Complete(ctx context.Context, _ model.Request) (model.Response, error) {
	close(m.asked)
	select {
	case <-m.release:
	case <-ctx.Done():
		return model.Response{}, ctx.Err()
	}
	return model.Response{Model: "scripted-q01-v1", Message: model.Message{Role: model.RoleAssistant, Content: m.answer.Reply.Content,
		ToolCalls: m.answer.Reply.ToolCalls}, FinishReason: "stop", Usage: m.answer.Usage}, nil
}

// Two workers on one task. The first is in a model call; the second takes a turn on the task
// meanwhile.
//
// Clocks that agree: the second leaves the call alone — its deadline, the first worker's own, has
// not passed, however short the second worker's timeout is — and the first settles it with the
// answer it got.
//
// A second worker whose clock is ten minutes ahead (far beyond the minute a deadline allows): it
// takes the call for interrupted while the first is still in it. The first worker's settlement is
// then refused, and that is not an error of its turn: the turn ends, the answer is not used (the
// call is charged by assumption, once), the task pauses for its owner with what to look at, and no
// later pass makes another call whose answer would be thrown away the same way.
func TestAgentRunnerWhoseCallWasTakenForInterruptedPausesTheTask(t *testing.T) {
	w := newAgentWorld(t, false)
	source := func(id string) model.Step {
		return calls(tc("c."+id, evdapi.CommandRegisterSource, evdapi.RegisterSource{SourceID: "src." + id, SourceKind: evdapi.KindManualText,
			ContentText: "合成询价 " + id}))
	}
	for _, tc := range []struct {
		task  string
		ahead time.Duration
		taken bool
	}{
		{"task.two.agree", 0, false},
		{"task.two.ahead", 10 * time.Minute, true},
	} {
		held := heldModel{asked: make(chan struct{}), release: make(chan struct{}), answer: done("没有可做的事。")}
		first := w.pricedRunner(held)
		first.ModelTimeout = 2 * time.Minute
		var log bytes.Buffer
		first.Logger = slog.New(slog.NewTextHandler(&log, nil))
		budget := &tskapi.Budget{MaxModelCalls: 3, MaxRetries: 2}
		w.aiTask(tc.task, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budget, bundleRef(first), evdapi.CommandRegisterSource)
		type outcome struct {
			res execution.TurnResult
			err error
		}
		turned := make(chan outcome, 1)
		go func() {
			res, err := first.Turn(context.Background(), w.scope("company.A"), agentID, tc.task)
			turned <- outcome{res, err}
		}()
		<-held.asked

		// The second worker: a timeout of a second, one step a turn so that it leaves the task running.
		second := w.pricedRunner(model.NewScripted("scripted-q01-v1", source(tc.task)))
		second.ModelTimeout, second.MaxSteps, second.Clock = time.Second, 1, later(tc.ahead)
		if res := w.turnOn(second, tc.task); res.ModelCalls != 1 || res.ToolCalls != 1 || res.Lifecycle != tskapi.StateRunning {
			t.Fatalf("%s: the second worker's turn %+v", tc.task, res)
		}
		inFlight := w.ledger(tc.task)[0]
		if (inFlight.State == executionevidence.StateUnknown) != tc.taken || inFlight.SettleBy.Sub(inFlight.ReservedAt) != 3*time.Minute+10*time.Second {
			t.Fatalf("%s: the call in flight after the second worker's turn: %+v", tc.task, inFlight)
		}

		close(held.release)
		got := <-turned
		if got.err != nil {
			t.Fatalf("%s: the first worker's turn failed: %+v, %v", tc.task, got.res, got.err)
		}
		rows := w.ledger(tc.task)
		if !tc.taken {
			if got.res.Paused != "" || rows[0].State != executionevidence.StateSucceeded || rows[0].Cost == nil || rows[0].Cost.MinorString() != "1" ||
				strings.Contains(log.String(), "settled late") {
				t.Fatalf("%s: the first worker's turn %+v, its call %+v\n%s", tc.task, got.res, rows[0], log.String())
			}
			continue
		}
		v := w.taskView(tc.task)
		if got.res.Paused != tskapi.PauseConflict || got.res.Lifecycle != tskapi.StatePaused || v.Pause == nil || v.Pause.Cause != tskapi.PauseConflict ||
			!strings.Contains(v.Pause.Reason, "INVALID_STATE: model call "+rows[0].CallID+" was recorded as interrupted") ||
			!strings.Contains(v.Pause.Reason, "its answer was not used") || !strings.Contains(v.Pause.Reason, "clocks differ by more than a minute") ||
			!strings.Contains(v.Pause.ResumeCondition, "clocks agree") {
			t.Fatalf("%s: the first worker's turn %+v, pause %+v", tc.task, got.res, v.Pause)
		}
		if rows[0].State != executionevidence.StateUnknown || rows[0].UnknownCause != executionevidence.CauseInterrupted || rows[0].Cost != nil ||
			rows[0].OutputTokens != nil || strings.Count(log.String(), `msg="model call settled late"`) != 1 ||
			strings.Contains(log.String(), "agent turn failed") {
			t.Fatalf("%s: the taken call %+v\n%s", tc.task, rows[0], log.String())
		}
		// Charged once, by assumption; the second worker's own call at its cost; and no further call:
		// the paused task gets none from either worker.
		before := w.spendIs(tc.task, 2, 1, "1", "1", "0")
		for _, r := range []*execution.Runner{first, second} {
			if res := w.turnOn(r, tc.task); res.ModelCalls != 0 || res.Lifecycle != tskapi.StatePaused {
				t.Fatalf("%s: a turn on the paused task %+v", tc.task, res)
			}
		}
		if after := w.spendIs(tc.task, 2, 1, "1", "1", "0"); after.ToolCalls != before.ToolCalls {
			t.Fatalf("%s: spend moved on the paused task: %+v", tc.task, after)
		}
	}
}

// Only a settlement that finds its call taken for interrupted ends the turn that way. Any other
// settlement of a call that is settled already — here the call was recorded as timed out, or as
// answered, while the runner was still in it — is what it always was: a call is settled once, the
// second settlement is the turn's error, and the task is not paused for it.
func TestAgentRunnerWhoseCallWasSettledOtherwiseFailsItsTurn(t *testing.T) {
	w := newAgentWorld(t, false)
	ev := w.c.AI.Evidence
	usd := kernel.MustCurrency("USD", 2)
	zero, _ := kernel.NewMoney(usd, 0)
	in := int64(10)
	for task, settledAs := range map[string]executionevidence.Outcome{
		"task.settled.timeout": unknownOutcome(executionevidence.CauseTimeout),
		"task.settled.known":   {State: executionevidence.StateSucceeded, ModelReturned: "m", InputTokens: &in, OutputTokens: &in, Cost: &zero},
	} {
		held := heldModel{asked: make(chan struct{}), release: make(chan struct{}), answer: done("没有可做的事。")}
		r := w.pricedRunner(held)
		r.ModelTimeout = 2 * time.Minute
		w.aiTask(task, tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budgetOf(3, 2), bundleRef(r), evdapi.CommandRegisterSource)
		turned := make(chan error, 1)
		go func() {
			_, err := r.Turn(context.Background(), w.scope("company.A"), agentID, task)
			turned <- err
		}()
		<-held.asked
		inFlight := w.ledger(task)[0]
		_, err := ev.Settle(w.agent, inFlight.CallID, settledAs)
		w.must(err)
		close(held.release)
		err = <-turned
		var settled *executionevidence.SettledError
		if !errors.As(err, &settled) || settled.CallID != inFlight.CallID || settled.State != settledAs.State ||
			settled.UnknownCause == executionevidence.CauseInterrupted {
			t.Fatalf("%s: the turn's error: %v", task, err)
		}
		if v := w.taskView(task); v.Lifecycle != tskapi.StateRunning || v.Pause != nil {
			t.Fatalf("%s: the task is %s, pause %+v", task, v.Lifecycle, v.Pause)
		}
		if rows := w.ledger(task); len(rows) != 1 || rows[0].State != settledAs.State || rows[0].UnknownCause != settledAs.UnknownCause {
			t.Fatalf("%s: ledger %+v", task, rows)
		}
	}
}

// A success that is no answer — a 202 from a gateway in front of the service, the same for every
// request — is an unknown outcome, charged once, and not retried: the task pauses as for a request
// the model refused, after one call. Retried like an incomplete answer it would be asked, and
// charged, once and max_retries times more for the same 202.
func TestAgentRunnerDoesNotRetryASuccessThatIsNoAnswer(t *testing.T) {
	w := newAgentWorld(t, false)
	accepted := &model.CallError{Err: fmt.Errorf("%w: status 202", model.ErrNotAnAnswer), Facts: model.CallFacts{Status: 202}}
	m := model.NewScripted("scripted-q01-v1", model.Step{Err: accepted}, model.Step{Err: accepted}, model.Step{Err: accepted})
	r := w.pricedRunner(m)
	var log bytes.Buffer
	r.Logger = slog.New(slog.NewTextHandler(&log, nil))
	budget := &tskapi.Budget{MaxModelCalls: 10, MaxRetries: 2}
	w.aiTask("task.202", tskapi.GoalQuoteReady, tskapi.Target{CustomerID: "customer.1"}, budget, bundleRef(r), evdapi.CommandRegisterSource)
	res := w.turnOn(r, "task.202")
	if res.Paused != tskapi.PauseModelUnavailable || res.ModelCalls != 1 || m.Remaining() != 2 || res.Lifecycle != tskapi.StatePaused {
		t.Fatalf("turn %+v, %d steps left", res, m.Remaining())
	}
	rows := w.ledger("task.202")
	if charge, ok := rows[0].AssumedCharge(); len(rows) != 1 || !ok || charge.MinorString() != "1" || rows[0].Retry ||
		rows[0].UnknownCause != executionevidence.CauseIncompleteAnswer {
		t.Fatalf("ledger %+v", rows)
	}
	v := w.taskView("task.202")
	if !strings.Contains(v.Pause.Reason, "the model refused or broke the request") ||
		!strings.Contains(v.Pause.Reason, "0.01 USD assumed for 1 calls of unknown outcome") {
		t.Fatalf("pause %+v", v.Pause)
	}
	if line := log.String(); strings.Count(line, `msg="model call failed"`) != 1 || !strings.Contains(line, "class=incomplete") ||
		!strings.Contains(line, "http_status=202") {
		t.Fatalf("log:\n%s", line)
	}
	w.spendIs("task.202", 1, 1, "0", "1", "0")
}

// ai/000007 as brant-migrate applies it (newOldSchema: brant_ai's execution evidence as its earlier
// files made it, holding the calls of two tenants as the ledger wrote them — one still reserved, one
// succeeded, two of unknown outcome — copied without the new columns; then the file as the
// migrator, in one transaction, with no scope set). Every row stays. The unknown calls of both
// tenants fall under the rule: charged at the reservation by assumption, their cause "not
// recorded" (the ledger did not keep it then), the time the migration's. The other calls carry
// nothing of it. The guard is back in place afterwards, and closed: it takes no move out of
// unknown, and not the unknown outcome of the binary before the file, which states no charge (so a
// worker of that binary must not run on the migrated schema: migrations/ai/000007, deployment).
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
		"the cause of a migrated call":      `UPDATE ` + o.schema + `.model_call SET unknown_cause = 'timeout' WHERE state = 'unknown'`,
		"the rule of a migrated call":       `UPDATE ` + o.schema + `.model_call SET charge_rule = 'other.rule' WHERE state = 'unknown'`,
		"an assumed charge on a known call": `UPDATE ` + o.schema + `.model_call SET unknown_cause = 'not_recorded' WHERE state = 'succeeded'`,
		"a migrated call's reservation":     `UPDATE ` + o.schema + `.model_call SET reserved_minor = 0 WHERE state = 'unknown'`,
		"a migrated call moved out of unknown": `UPDATE ` + o.schema + `.model_call SET state = 'succeeded', cost_minor = 0, code = NULL,
			model_returned = 'm', settled_at = now() WHERE seq = 3`,
		// The settlement of the binary before this file: unknown, and nothing about its charge.
		"the earlier binary's unknown outcome": `UPDATE ` + o.schema + `.model_call SET state = 'unknown', code = 'TOOL_UNAVAILABLE', settled_at = now()
			WHERE state = 'reserved'`,
	} {
		err := scoped(tenants[0], func(ctx context.Context, tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, stmt)
			if err == nil && tag.RowsAffected() == 0 {
				return fmt.Errorf("the statement met no row")
			}
			return err
		})
		if got := refusedBy(err); !strings.HasPrefix(got, "23000 ") && !strings.HasPrefix(got, "23514 ") {
			t.Fatalf("%s: %s", what, got)
		}
	}
	// A settlement as the ledger writes it from now on, in the migrated schema: reserved to unknown
	// with its charge in the one statement, the time of the assumption the settlement's.
	o.must(scoped(tenants[0], func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE `+o.schema+`.model_call SET state = 'unknown', code = 'TOOL_UNAVAILABLE', settled_at = now(),
			unknown_cause = 'incomplete_answer', charge_basis = 'assumed_reservation', charge_rule = 'ai.unknown_call_charge.v1', assumed_at = now()
			WHERE state = 'reserved'`)
		return err
	}))
	if got := fmt.Sprint(rowsOf(tenants[0], true)); got != "[{1 unknown incomplete_answer assumed_reservation ai.unknown_call_charge.v1 1 true false}"+
		" {2 succeeded    1 false true} {3 unknown not_recorded assumed_reservation ai.unknown_call_charge.v1 1 true false}"+
		" {4 unknown not_recorded assumed_reservation ai.unknown_call_charge.v1 1 true false}]" {
		t.Fatalf("after the settlement in the migrated schema: %s", got)
	}
}
