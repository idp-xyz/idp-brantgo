package execution

import (
	"context"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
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
	ended := make(chan error, 1)
	tr := &turn{r: &Runner{Model: modelFunc(func(ctx context.Context) error {
		<-ctx.Done()
		ended <- ctx.Err()
		return ctx.Err()
	})}, agent: work, stop: caller}
	go func() { _, _ = tr.complete(model.Request{}) }()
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
