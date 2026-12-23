package messaging

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-bento-go/testkit"
)

// partitioned is an Outbox that claims like Bento's store: at most one delivery per partition is
// leased, the partition's first undelivered one.
type partitioned struct {
	mu         sync.Mutex
	partitions map[string][]eventing.Delivery // undelivered, in order
	leased     map[string]bool
	limits     []int // of every claim
	published  []eventing.EventID
	claimErr   error
	settleErr  error
}

// partitionedOutbox holds events "<partition>/<n>", n from 1, for each partition.
func partitionedOutbox(events int, partitions ...string) *partitioned {
	o := &partitioned{partitions: map[string][]eventing.Delivery{}, leased: map[string]bool{}}
	for _, p := range partitions {
		for n := range events {
			d := delivery(fmt.Sprintf("%s/%d", p, n+1), 0)
			d.Envelope.PartitionKey = p
			o.partitions[p] = append(o.partitions[p], d)
		}
	}
	return o
}

func (o *partitioned) Claim(_ context.Context, c eventing.OutboxClaim) ([]eventing.Delivery, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.limits = append(o.limits, c.Limit)
	if o.claimErr != nil {
		return nil, o.claimErr
	}
	var out []eventing.Delivery
	for _, p := range slices.Sorted(maps.Keys(o.partitions)) {
		if len(out) < c.Limit && !o.leased[p] && len(o.partitions[p]) > 0 {
			o.leased[p] = true
			out = append(out, o.partitions[p][0])
		}
	}
	return out, nil
}

func (o *partitioned) MarkPublished(ctx context.Context, ref eventing.DeliveryRef, _ time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.settleErr != nil {
		return o.settleErr
	}
	p, _, _ := strings.Cut(string(ref.EventID), "/")
	o.partitions[p], o.leased[p] = o.partitions[p][1:], false
	o.published = append(o.published, ref.EventID)
	return nil
}

func (o *partitioned) RecordFailure(context.Context, eventing.DeliveryRef, eventing.DeliveryFailure) error {
	return errors.New("unexpected failure")
}

func (o *partitioned) Abandon(context.Context, eventing.DeliveryRef, time.Time, eventing.FailureCode) error {
	return errors.New("unexpected abandonment")
}

func (o *partitioned) done() []eventing.EventID {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.published)
}

func (o *partitioned) claims() []int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.limits)
}

// lanesRelay is testRelay with lanes, and an idle wait no test lives to see.
func lanesRelay(o *partitioned, lanes int, publisher eventing.PublisherFunc) Relay {
	r := testRelay(&fakeOutbox{}, publisher)
	r.Outbox, r.Lanes, r.IdleWait, r.Clock = o, lanes, time.Hour, testkit.NewFixedClock(relayNow)
	return r
}

// start runs r and returns its stop, which waits for Run and returns what it returned.
func start(t *testing.T, r Relay) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- r.Run(ctx) }()
	var once sync.Once
	var err error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case err = <-ended:
			case <-time.After(20 * time.Second):
				t.Error("the relay did not stop")
			}
		})
		return err
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// As many deliveries as there are lanes are published at the same time, never more, and a claim
// takes no more than there are free lanes: a claimed delivery never waits for a lane.
func TestRelayPublishesInItsLanesAtTheSameTime(t *testing.T) {
	o := partitionedOutbox(1, "a", "b", "c", "d", "e", "f", "g")
	arrived, release := make(chan eventing.EventID, 7), make(chan struct{})
	r := lanesRelay(o, 3, func(_ context.Context, e eventing.Envelope) error { arrived <- e.ID; <-release; return nil })
	stop := start(t, r)
	for range 3 {
		<-arrived
	}
	time.Sleep(20 * time.Millisecond)
	if n := len(arrived); n != 0 {
		t.Fatalf("%d more deliveries than lanes were published at the same time", n)
	}
	if c := o.claims(); !slices.Equal(c, []int{3}) {
		t.Fatalf("claims with the lanes full: %v, want one of 3", c)
	}
	release <- struct{}{} // one lane is free: one delivery more
	<-arrived
	eventually(t, "a claim for the freed lane", func() bool { return len(o.claims()) >= 2 })
	if c := o.claims(); c[1] != 1 {
		t.Fatalf("claims %v, want the second for the one free lane", c)
	}
	close(release)
	eventually(t, "all published", func() bool { return len(o.done()) == 7 })
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v", err)
	}
}

// A slow consumer of one aggregate holds up that aggregate only, and the next event of an aggregate
// is claimed as soon as the one before is settled, without waiting for the idle time.
func TestRelaySlowDeliveryHoldsUpItsPartitionOnly(t *testing.T) {
	o := partitionedOutbox(4, "a", "b", "slow")
	slow := make(chan struct{})
	r := lanesRelay(o, 2, func(_ context.Context, e eventing.Envelope) error {
		if e.PartitionKey == "slow" {
			<-slow
		}
		return nil
	})
	start(t, r)
	eventually(t, "the other partitions done", func() bool { return len(o.done()) == 8 })
	if got := o.done(); !inOrder(got) || slices.ContainsFunc(got, func(id eventing.EventID) bool { return strings.HasPrefix(string(id), "slow") }) {
		t.Fatalf("published %v", got)
	}
	close(slow)
	eventually(t, "the slow partition done", func() bool { return len(o.done()) == 12 })
	if got := o.done(); !inOrder(got) {
		t.Fatalf("published %v", got)
	}
}

// inOrder reports whether each partition's events "<partition>/<n>" come in the order of n.
func inOrder(ids []eventing.EventID) bool {
	last := map[string]string{}
	for _, id := range ids {
		p, n, _ := strings.Cut(string(id), "/")
		if n <= last[p] {
			return false
		}
		last[p] = n
	}
	return true
}

func TestRelayWithoutLanesPublishesOneAtATime(t *testing.T) {
	o := partitionedOutbox(3, "a", "b", "c")
	var mu sync.Mutex
	var now, most int
	r := lanesRelay(o, 0, func(context.Context, eventing.Envelope) error {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		time.Sleep(time.Millisecond)
		mu.Lock()
		now--
		mu.Unlock()
		return nil
	})
	start(t, r)
	eventually(t, "all published", func() bool { return len(o.done()) == 9 })
	mu.Lock()
	defer mu.Unlock()
	if most != 1 {
		t.Fatalf("%d deliveries at the same time, want 1", most)
	}
}

// Stopping finishes what is in flight, so its aggregates do not wait for a lease to expire, and
// claims nothing more.
func TestRelayStopFinishesWhatIsInFlight(t *testing.T) {
	o := partitionedOutbox(2, "a", "b")
	arrived, release := make(chan struct{}, 4), make(chan struct{})
	r := lanesRelay(o, 2, func(context.Context, eventing.Envelope) error { arrived <- struct{}{}; <-release; return nil })
	stop := start(t, r)
	<-arrived
	<-arrived
	ended := make(chan error, 1)
	go func() { ended <- stop() }()
	time.Sleep(20 * time.Millisecond)
	select {
	case err := <-ended:
		t.Fatalf("Run returned %v with deliveries in flight", err)
	default:
	}
	close(release)
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v", err)
	}
	if got := o.done(); len(got) != 2 || !slices.Contains(got, "a/1") || !slices.Contains(got, "b/1") {
		t.Fatalf("published %v, want the two in flight and nothing more", got)
	}
}

// A delivery that does not end in time is cut off and stays leased; the stop never hangs on it.
func TestRelayStopCutsADeliveryThatDoesNotEnd(t *testing.T) {
	o := partitionedOutbox(1, "a")
	arrived := make(chan struct{})
	r := lanesRelay(o, 2, func(ctx context.Context, _ eventing.Envelope) error { close(arrived); <-ctx.Done(); return ctx.Err() })
	r.PublishTimeout, r.LeaseFor = 50*time.Millisecond, 30*time.Second
	// The publish itself outlives its own timeout here: only the stop's cut can end the settlement.
	hang := make(chan struct{})
	o2 := &hangingOutbox{partitioned: o, hang: hang}
	r.Outbox = o2
	stop := start(t, r)
	<-arrived
	<-hang
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v", err)
	}
	if len(o.done()) != 0 || !o.leased["a"] {
		t.Fatalf("published %v, leased %v; want the delivery left leased", o.done(), o.leased)
	}
}

// hangingOutbox records a failure only when its context ends, as a database that does not answer.
type hangingOutbox struct {
	*partitioned
	hang chan struct{} // closed when the call has begun
}

func (o *hangingOutbox) RecordFailure(ctx context.Context, _ eventing.DeliveryRef, _ eventing.DeliveryFailure) error {
	close(o.hang)
	<-ctx.Done()
	return ctx.Err()
}

// While the database answers with errors the relay waits its idle time between claims; it never
// spins, and it goes on when the database is back.
func TestRelayWaitsWhileClaimsFail(t *testing.T) {
	o := partitionedOutbox(1, "a")
	o.claimErr = errors.New("connection refused")
	r := lanesRelay(o, 4, func(context.Context, eventing.Envelope) error { return nil })
	r.IdleWait, r.Metrics = 20*time.Millisecond, NewRelayMetrics()
	began := time.Now()
	start(t, r)
	eventually(t, "a second claim", func() bool { return len(o.claims()) >= 2 })
	time.Sleep(100 * time.Millisecond)
	o.mu.Lock()
	n, took := len(o.limits), time.Since(began)
	o.claimErr = nil
	o.mu.Unlock()
	if n > int(took/r.IdleWait)+1 {
		t.Fatalf("%d claims in %s with an idle wait of %s", n, took, r.IdleWait)
	}
	eventually(t, "published after the errors", func() bool { return len(o.done()) == 1 })
	if s := series(t, r.Metrics); s[metricRoundErrors] < 2 || s[metricLastRound] == 0 {
		t.Fatalf("round errors %v, last round %v", s[metricRoundErrors], s[metricLastRound])
	}
}

// A settlement that fails is counted and logged, its delivery stays leased, and the other lanes go on.
func TestRelayGoesOnWhenASettlementFails(t *testing.T) {
	o := partitionedOutbox(1, "a", "b")
	o.settleErr = errors.New("commit failed")
	seen := make(chan eventing.EventID, 4)
	r := lanesRelay(o, 2, func(_ context.Context, e eventing.Envelope) error { seen <- e.ID; return nil })
	r.Metrics = NewRelayMetrics()
	stop := start(t, r)
	<-seen
	<-seen
	eventually(t, "both settlements counted as errors", func() bool { return series(t, r.Metrics)[metricRoundErrors] == 2 })
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v", err)
	}
	s := series(t, r.Metrics)
	if s[metricLanes] != 2 || s[metricLaneBusy] <= 0 || s[metricClaimed] != 2 || len(o.done()) != 0 {
		t.Fatalf("lanes %v, busy %v, claimed %v, published %v", s[metricLanes], s[metricLaneBusy], s[metricClaimed], o.done())
	}
}

func TestRelayRunRefusesALeaseAPublishCanOutlast(t *testing.T) {
	publish := func(context.Context, eventing.Envelope) error { return nil }
	r := lanesRelay(partitionedOutbox(1, "a"), 2, publish)
	r.PublishTimeout = r.LeaseFor
	if err := r.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "lease") {
		t.Fatalf("Run = %v", err)
	}
	r = lanesRelay(partitionedOutbox(1, "a"), -1, publish)
	if err := r.Run(context.Background()); err == nil {
		t.Fatal("a relay with a negative number of lanes must not run")
	}
}
