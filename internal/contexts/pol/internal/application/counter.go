package application

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/docnumber"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/numbering"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CommandCheckCounterAdvance names the read that says what number_counter.advance would do.
const CommandCheckCounterAdvance = "number_counter.check"

// AdvanceCounter moves a document type's counter on without issuing (api.AdvanceCounter).
func (s Service) AdvanceCounter(ctx context.Context, cmd api.AdvanceCounter) (api.Receipt, error) {
	args := cmd
	args.IdempotencyKey = ""
	return s.run(ctx, action.Command{Name: api.CommandAdvanceCounter, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.DocumentType, Reason: cmd.Reason},
		args, cmd.Validate(), &counterCommand{clock: s.Clock.Now, cmd: cmd})
}

// counterCommand locks the counter number.issue counts on now, then moves it.
type counterCommand struct {
	clock   func() time.Time
	cmd     api.AdvanceCounter
	now     time.Time
	format  *docnumber.Sequence
	refusal error
	counter *numbering.Counter
}

// ruleInForce returns the format of the document type's rule in force, or the refusal number.issue answers
// for want of one.
func ruleInForce(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, documentType string, now time.Time) (format *docnumber.Sequence, refusal, err error) {
	roots, err := postgres.NumberSequences(ctx, exec, sc)
	if err != nil {
		return nil, nil, err
	}
	_, seq, refusal := sequenceInForce(roots, documentType, now)
	if refusal != nil {
		return nil, refusal, nil
	}
	format, err = docnumber.Compile(seq.Content.NumberSequence)
	return format, nil, err
}

// Lock locks the counter, the command's own root; a missing rule is answered in Apply, once the ledger
// authorized the actor.
func (h *counterCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.now, h.counter = h.clock(), nil
	var err error
	if h.format, h.refusal, err = ruleInForce(ctx, exec, scope(ctx), h.cmd.DocumentType, h.now); err != nil || h.refusal != nil {
		return err
	}
	h.counter, err = postgres.LockCounter(ctx, exec, scope(ctx), h.cmd.DocumentType, h.format.Period(h.now))
	return err
}

func (h *counterCommand) Apply(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) (action.Outcome, error) {
	if h.refusal != nil {
		return action.Outcome{}, h.refusal
	}
	from := h.counter.Last
	if err := h.counter.Advance(h.cmd.To, h.format.Capacity()); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: h.counter.DocumentType + ":" + h.counter.Period, RowVersion: h.counter.Last, Status: api.StatusAdvanced},
		postgres.SaveCounter(ctx, exec, scope(ctx), h.counter, from, h.now)
}

// CheckCounterAdvance answers what AdvanceCounter would do now, a refusal as an error like the command's, on
// the counter read without a lock.
func (s Service) CheckCounterAdvance(ctx context.Context, cmd api.AdvanceCounter) (api.CounterAdvance, error) {
	if err := cmd.Validate(); err != nil {
		return api.CounterAdvance{}, s.refuseQuery(ctx, CommandCheckCounterAdvance, err)
	}
	var out api.CounterAdvance
	err := s.Ledger.Read(ctx, CommandCheckCounterAdvance, cmd.DocumentType, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc, now := scope(ctx), s.Clock.Now()
		format, refusal, err := ruleInForce(ctx, exec, sc, cmd.DocumentType, now)
		if err != nil {
			return err
		}
		if refusal != nil {
			return refusal
		}
		counter, err := postgres.ReadCounter(ctx, exec, sc, cmd.DocumentType, format.Period(now))
		if err != nil {
			return err
		}
		out = api.CounterAdvance{DocumentType: cmd.DocumentType, Period: counter.Period, From: counter.Last, To: cmd.To}
		if err = counter.Advance(cmd.To, format.Capacity()); err != nil {
			return err
		}
		number := func(value int64) (string, error) {
			return format.Number(ctx, sc, now, func(context.Context, string) (int64, error) { return value, nil })
		}
		if out.FirstPassedOver, err = number(out.From + 1); err != nil {
			return err
		}
		if out.LastPassedOver, err = number(out.To); err != nil {
			return err
		}
		out.Next, out.NextRefusal, err = s.produced(ctx, storedNumbers(exec, sc), sc, format, counter, now)
		return err
	})
	return out, err
}
