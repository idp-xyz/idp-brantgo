package execution

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
)

// modelFunc is a model port that answers nothing and returns what f returns for the call's context.
type modelFunc func(ctx context.Context) error

func (f modelFunc) Complete(ctx context.Context, _ model.Request) (model.Response, error) {
	return model.Response{}, f(ctx)
}

// A turn's work context carries the caller's values (the Principals go on it), does not end with
// the caller's context — the worker's stop must not cut the read after a committed command — and
// ends the grace after it, or at once when the turn ends.
func TestATurnsWorkOutlivesTheStopByTheGraceOnly(t *testing.T) {
	type key struct{}
	const grace = 200 * time.Millisecond
	caller, stop := context.WithCancel(context.WithValue(context.Background(), key{}, "principal"))
	work, cancel := afterStop(caller, grace)
	defer cancel()
	if work.Value(key{}) != "principal" {
		t.Fatal("the work context lost the caller's values")
	}
	stop()
	stopped := time.Now()
	select {
	case <-work.Done():
		t.Fatal("the work context ended with the caller's")
	case <-time.After(grace / 4):
	}
	select {
	case <-work.Done():
	case <-time.After(time.Minute):
		t.Fatal("the work context outlived the grace")
	}
	if took := time.Since(stopped); took < grace {
		t.Fatalf("the work context ended %s after the stop, before the grace of %s", took, grace)
	}

	work, cancel = afterStop(context.Background(), time.Hour)
	cancel()
	if work.Err() == nil {
		t.Fatal("cancel did not end the work context")
	}
	work, cancel = afterStop(caller, time.Hour) // the caller ended before the turn began
	defer cancel()
	if work.Err() != nil {
		t.Fatal("the work context of a stopped caller ended at once")
	}
}

// A stopped runner cuts a model call: complete's context ends with the stop, while the work
// context it derives from goes on.
func TestAModelCallEndsWithTheStop(t *testing.T) {
	caller, stop := context.WithCancel(context.Background())
	work, cancel := afterStop(caller, time.Hour)
	defer cancel()
	asked, ended := make(chan struct{}), make(chan error, 1)
	tr := &turn{r: &Runner{Model: modelFunc(func(ctx context.Context) error {
		close(asked)
		<-ctx.Done()
		ended <- ctx.Err()
		return ctx.Err()
	})}, agent: work, stop: caller}
	go func() { _, _ = tr.complete(model.Request{}) }()
	<-asked
	stop()
	select {
	case err := <-ended:
		if err == nil || work.Err() != nil {
			t.Fatalf("the call ended with %v, the work context with %v", err, work.Err())
		}
	case <-time.After(time.Minute):
		t.Fatal("the stop did not cut the model call")
	}
}

// A stop that came after ask's stop point and before the call was sent (while it was reserved) sends
// nothing: complete does not ask the model and answers an unavailable call (nothing charged).
func TestAStoppedRunnerSendsNoModelCall(t *testing.T) {
	caller, stop := context.WithCancel(context.Background())
	work, cancel := afterStop(caller, time.Hour)
	defer cancel()
	stop()
	asked := false
	tr := &turn{r: &Runner{Model: modelFunc(func(context.Context) error {
		asked = true
		return nil
	})}, agent: work, stop: caller}
	if _, err := tr.complete(model.Request{}); asked || !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("after the stop the model was asked %v; complete answered %v", asked, err)
	}
}

// The runner's class word of a failed model call (the worker log and the trace carry it): a deadline
// and a request that was sent and not answered whole have words of their own, because the ledger
// records both as an unknown outcome and charges them by assumption (owner decision 2026-12-10),
// and both are retried as an unavailable model is.
func TestModelFailClassNamesTheUnknownOutcomes(t *testing.T) {
	timeout := &model.CallError{Err: fmt.Errorf("%w: %w", model.ErrUnavailable, context.DeadlineExceeded)}
	incomplete := &model.CallError{Err: fmt.Errorf("%w: %w", model.ErrIncompleteAnswer, io.ErrUnexpectedEOF)}
	for want, err := range map[string]error{
		"":            nil,
		"timeout":     timeout,
		"incomplete":  incomplete,
		"unavailable": model.ErrUnavailable,
		"refused":     model.ErrInvalidRequest,
	} {
		if got := modelFailClass(err); got != want {
			t.Errorf("%v: class %q, want %q", err, got, want)
		}
	}
	if !errors.Is(incomplete, model.ErrUnavailable) || errors.Is(timeout, model.ErrIncompleteAnswer) ||
		errors.Is(errNotAsked, model.ErrIncompleteAnswer) {
		t.Fatal("an incomplete answer is retried as an unavailable model; a timeout and a call not sent are not incomplete answers")
	}
	// A call the port says was not sent is an unavailable model, however it ended: a timeout while
	// the connection was being made is not class timeout, which names an unknown outcome. The
	// runner's own call not asked because of the stop is such a call.
	for _, ended := range []error{context.DeadlineExceeded, context.Canceled, io.ErrUnexpectedEOF} {
		if got := modelFailClass(&model.CallError{Err: fmt.Errorf("%w: %w", model.ErrNotSent, ended)}); got != "unavailable" {
			t.Errorf("not sent, ended with %v: class %q", ended, got)
		}
	}
	// A success that is no answer leaves an unknown outcome like an incomplete answer, and is not an
	// unavailable model: it is not retried.
	notAnAnswer := &model.CallError{Err: fmt.Errorf("%w: status 202", model.ErrNotAnAnswer), Facts: model.CallFacts{Status: 202}}
	if modelFailClass(notAnAnswer) != "incomplete" || errors.Is(notAnAnswer, model.ErrUnavailable) {
		t.Fatalf("a success that is no answer: class %q, retried %t", modelFailClass(notAnAnswer), errors.Is(notAnAnswer, model.ErrUnavailable))
	}
	if !errors.Is(errNotAsked, model.ErrNotSent) || !errors.Is(model.ErrNotSent, model.ErrUnavailable) {
		t.Fatal("a call not asked is a call not sent, and a call not sent is an unavailable model")
	}
}

// A runner states with each model call until when it may still settle the call itself: its model
// timeout, the grace of a stop and a minute. A call without such a deadline it takes for
// interrupted only when the reservation is older than that and its timeout once more. A runner that
// knows no model timeout states no deadline and takes no call without one.
func TestARunnerStatesUntilWhenItSettlesItsModelCalls(t *testing.T) {
	if r := (&Runner{}); r.settleWithin() != 0 || r.unstampedAfter() != 0 {
		t.Fatalf("a runner without a model timeout: %s, %s", r.settleWithin(), r.unstampedAfter())
	}
	r := &Runner{ModelTimeout: 2 * time.Minute}
	if r.settleWithin() != 3*time.Minute+10*time.Second || r.unstampedAfter() != 5*time.Minute+10*time.Second {
		t.Fatalf("%s, %s", r.settleWithin(), r.unstampedAfter())
	}
	// The deadline lies within a day of the reservation (the ledger's check), so the longest model
	// timeout is a day less the grace and the minute; a runner with a longer one does not start.
	if MaxModelTimeout != 23*time.Hour+58*time.Minute+50*time.Second ||
		(&Runner{ModelTimeout: MaxModelTimeout}).settleWithin() != executionevidence.MaxSettleWithin {
		t.Fatalf("the longest model timeout is %s", MaxModelTimeout)
	}
	if err := (&Runner{ModelTimeout: MaxModelTimeout + time.Second}).Init(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "model timeout of 23h58m51s") {
		t.Fatalf("a runner with a model timeout beyond the longest: %v", err)
	}
	// At the longest timeout Init goes on to its next check, not this one.
	if err := (&Runner{ModelTimeout: MaxModelTimeout}).Init(context.Background()); err == nil || strings.Contains(err.Error(), "model timeout") {
		t.Fatalf("a runner with the longest model timeout: %v", err)
	}
}
