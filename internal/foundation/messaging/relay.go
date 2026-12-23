package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"go.idp.xyz/idp-bento-go/application"
	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Failure codes recorded by Relay.
const (
	FailurePublishFailed   eventing.FailureCode = "publish.failed"
	FailurePublishRejected eventing.FailureCode = "publish.rejected"
)

// claimAttemptCeiling is the attempt limit the relay hands to Claim. Bento abandons a delivery
// that reaches Claim's limit inside Claim and tells no one, which would skip the dead letter, so
// the relay enforces MaxAttempts itself on the deliveries it claims.
const claimAttemptCeiling = math.MaxUint32

// Relay moves committed Outbox deliveries to a Publisher. Delivery is at least once: a crash
// between Publish and MarkPublished re-delivers after the lease expires, so consumers must
// deduplicate by event ID.
//
// Run publishes Lanes deliveries at a time. Bento leases only the first undelivered event of a
// partition, so the deliveries in flight, of this relay and of every other worker's, are of
// different partitions, and the events of one aggregate are published one after another in their
// order; events of different aggregates have no order between them. A claim takes no more than
// there are free lanes, so each delivery is published as soon as it is claimed and PublishTimeout
// must be shorter than LeaseFor. Leases compare Clock readings, so workers need synchronized clocks.
//
// The relay abandons a delivery that the sink rejects permanently, whose envelope is invalid, whose
// MaxFailures-th publish fails, or that is claimed after MaxAttempts attempts (ADR-BR-015). Each
// abandonment is stored as a dead letter in the same transaction and then reported to Alerter; an
// envelope whose scope does not parse cannot be stored under RLS, so it is abandoned with a
// critical alert. No delivery is dropped without one or the other.
type Relay struct {
	Outbox interface {
		eventing.OutboxClaimer
		eventing.OutboxFinalizer
	}
	DeadLetters    DeadLetterWriter              // shares the Outbox store's transaction owner
	Alerter        Alerter                       // nil means SlogAlerter on Logger
	Critical       func(eventing.EventType) bool // revocation, repudiation and risk events; nil means CriticalEventType
	Publisher      eventing.Publisher
	Clock          application.Clock
	Batch          int // deliveries one claim takes at most
	Lanes          int // deliveries Run publishes at the same time; 0 means 1
	LeaseFor       time.Duration
	PublishTimeout time.Duration // bound on one Publish; a publish cut off by it counts as a failure
	MaxAttempts    uint32        // claims of one delivery; a claim beyond it is abandoned unpublished
	MaxFailures    uint32
	RetryBase      time.Duration // delay after the first failure, doubled per recorded failure up to RetryMax
	RetryMax       time.Duration
	IdleWait       time.Duration
	Logger         *slog.Logger
	// Metrics counts claims, publishes with their latency, failures and dead letters (S5R-D07);
	// nil counts nothing.
	Metrics *RelayMetrics
}

// Run relays until ctx is canceled and then returns ctx.Err(). What is in flight then is still
// finished, for at most PublishTimeout, so that a restart does not leave events waiting for a lease
// to expire; a delivery cut off after that stays leased and another worker re-delivers it.
func (r Relay) Run(ctx context.Context) error {
	if err := r.validate(); err != nil {
		return err
	}
	if r.PublishTimeout >= r.LeaseFor {
		return errors.New("messaging: relay lease must outlast PublishTimeout")
	}
	work, cut := context.WithCancel(context.WithoutCancel(ctx))
	defer cut()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(r.PublishTimeout, cut) })()

	lanes := max(r.Lanes, 1)
	r.Metrics.setLanes(lanes)
	free := make(chan struct{}, lanes) // one token per free lane
	for range lanes {
		free <- struct{}{}
	}
	freed := make(chan struct{}, 1) // a lane was freed since the last look: its partition may have its next event ready
	var inFlight sync.WaitGroup
	defer inFlight.Wait() // before cut
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-free:
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		want := 1
		for ; want < r.Batch && len(free) > 0; want++ { // nobody else takes from free
			<-free
		}
		deliveries, err := r.claim(work, want)
		r.Metrics.round(len(deliveries), r.Clock.Now(), err)
		if err != nil {
			r.logger().Error("outbox relay round failed", "error", err)
		}
		for range want - len(deliveries) {
			free <- struct{}{}
		}
		for _, d := range deliveries {
			inFlight.Go(func() {
				start := time.Now()
				if err := r.settle(work, d); err != nil && work.Err() != nil {
					r.logger().Warn("outbox delivery left leased at stop", "event_id", d.Envelope.ID)
				} else if err != nil {
					r.Metrics.round(0, r.Clock.Now(), err)
					r.logger().Error("outbox relay round failed", "event_id", d.Envelope.ID, "error", err)
				}
				r.Metrics.laneBusy(time.Since(start))
				free <- struct{}{}
				select {
				case freed <- struct{}{}:
				default:
				}
			})
		}
		if len(deliveries) > 0 {
			continue
		}
		next := freed
		if err != nil {
			next = nil // the database answered with an error: wait, whatever the lanes do
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-next:
		case <-time.After(r.IdleWait):
		}
	}
}

// RunOnce claims one batch and settles its deliveries one after another. They share the batch's
// lease, so Batch × PublishTimeout must be shorter than LeaseFor. It returns how many deliveries it
// claimed.
func (r Relay) RunOnce(ctx context.Context) (int, error) {
	if err := r.validate(); err != nil {
		return 0, err
	}
	if time.Duration(r.Batch)*r.PublishTimeout >= r.LeaseFor {
		return 0, errors.New("messaging: relay lease must outlast Batch × PublishTimeout")
	}
	deliveries, err := r.claim(ctx, r.Batch)
	if err == nil {
		for _, d := range deliveries {
			if err = r.settle(ctx, d); err != nil {
				break
			}
		}
	}
	if ctx.Err() == nil {
		r.Metrics.round(len(deliveries), r.Clock.Now(), err)
	}
	return len(deliveries), err
}

func (r Relay) claim(ctx context.Context, limit int) ([]eventing.Delivery, error) {
	return r.Outbox.Claim(ctx, eventing.OutboxClaim{
		Now: r.Clock.Now(), Limit: limit, LeaseFor: r.LeaseFor, MaxAttempts: claimAttemptCeiling,
	})
}

func (r Relay) settle(ctx context.Context, d eventing.Delivery) error {
	if err := d.Envelope.Validate(); err != nil {
		return r.bury(ctx, d, eventing.FailureEnvelopeInvalidOnPublish, d.Failures, err)
	}
	if d.Attempt > r.MaxAttempts {
		// Earlier attempts ended unsettled (crash or lost lease) and the attempt budget is spent.
		return r.bury(ctx, d, eventing.FailureClaimLimitExceeded, d.Failures,
			fmt.Errorf("claimed for attempt %d of %d; earlier attempts ended unsettled", d.Attempt, r.MaxAttempts))
	}
	publishCtx, cancel := context.WithTimeout(ctx, r.PublishTimeout)
	err := r.Publisher.Publish(publishCtx, d.Envelope)
	cancel()
	switch {
	case err == nil:
		at, start := r.Clock.Now(), time.Now()
		err = r.Outbox.MarkPublished(ctx, d.Ref, at)
		if err == nil {
			r.Metrics.published(d.Envelope.Source, at.Sub(d.Envelope.RecordedAt))
			r.Metrics.settled(time.Since(start))
		}
		return r.leaseLostIsSettled(d, err)
	case ctx.Err() != nil:
		// Stopping: the lease expires and another worker re-delivers.
		return ctx.Err()
	case errors.Is(err, eventing.ErrPublishRejected):
		r.logger().Warn("outbox delivery rejected by sink", "event_id", d.Envelope.ID, "error", err)
		return r.bury(ctx, d, FailurePublishRejected, d.Failures, err)
	case d.Failures+1 >= r.MaxFailures || d.Attempt >= r.MaxAttempts:
		r.logger().Warn("outbox publish failed; budget spent", "event_id", d.Envelope.ID, "failures", d.Failures+1, "attempt", d.Attempt, "error", err)
		return r.bury(ctx, d, FailurePublishFailed, d.Failures+1, err)
	default:
		r.logger().Warn("outbox publish failed", "event_id", d.Envelope.ID, "failures", d.Failures+1, "error", err)
		failedAt := r.Clock.Now()
		err = r.Outbox.RecordFailure(ctx, d.Ref, eventing.DeliveryFailure{
			FailedAt: failedAt, RetryAt: failedAt.Add(r.backoff(d.Failures)), Code: FailurePublishFailed, MaxFailures: r.MaxFailures,
		})
		if err == nil {
			r.Metrics.failed(FailurePublishFailed)
		}
		return r.leaseLostIsSettled(d, err)
	}
}

// bury abandons d and stores its dead letter in one transaction, then alerts. failures is the
// failure count after the abandonment.
//
// A publish failure abandons through RecordFailure with the budget set to this failure, so the
// failure is counted, and Bento abandons in the same statement (failures + 1 >= MaxFailures).
// RecordFailure does not report that it abandoned; it does not need to, because only the lease
// holder changes failures, so the outcome is known before the call. Every other cause abandons
// through Abandon.
func (r Relay) bury(ctx context.Context, d eventing.Delivery, code eventing.FailureCode, failures uint32, cause error) error {
	at := r.Clock.Now()
	settle := func(ctx context.Context) error { return r.Outbox.Abandon(ctx, d.Ref, at, code) }
	if failures > d.Failures {
		settle = func(ctx context.Context) error {
			return r.Outbox.RecordFailure(ctx, d.Ref, eventing.DeliveryFailure{
				FailedAt: at, RetryAt: at.Add(r.backoff(d.Failures)), Code: code, MaxFailures: failures,
			})
		}
	}
	alert := DeadLetterAlert{
		Source: d.Ref.Source, EventID: d.Ref.EventID, EventType: d.Envelope.Type, Scope: d.Envelope.Scope,
		Code: code, Attempt: d.Attempt, Failures: failures, DeadAt: kernel.Instant(at), Critical: r.critical(d.Envelope.Type),
	}
	if cause != nil {
		alert.Error = cutText(cause.Error(), maxErrorBytes)
	}
	scope, scopeErr := kernel.ParseScope(d.Envelope.Scope)
	var err error
	if scopeErr == nil {
		alert.Stored = true
		err = r.DeadLetters.Bury(ctx, DeadLetter{
			Scope: scope, Source: d.Ref.Source, EventID: d.Ref.EventID, Envelope: d.Envelope,
			Attempt: d.Attempt, Failures: failures, Code: code, LastError: alert.Error, Critical: alert.Critical, DeadAt: at,
		}, settle)
	} else {
		// RLS cannot hold a letter without a scope. Abandon anyway: retrying cannot fix the scope.
		alert.Critical = true
		alert.Error = cutText(strings.TrimPrefix(alert.Error+"; no dead letter: "+scopeErr.Error(), "; "), maxErrorBytes)
		err = settle(ctx)
	}
	if err != nil {
		return r.leaseLostIsSettled(d, fmt.Errorf("messaging: abandon %s: %w", d.Ref.EventID, err))
	}
	r.Metrics.deadLettered(alert)
	r.alerter().Alert(context.WithoutCancel(ctx), alert)
	return nil
}

// leaseLostIsSettled treats a lost lease as settled: another worker owns the delivery now.
func (r Relay) leaseLostIsSettled(d eventing.Delivery, err error) error {
	if errors.Is(err, eventing.ErrLeaseLost) {
		r.Metrics.lostLease()
		r.logger().Warn("outbox lease lost", "event_id", d.Envelope.ID)
		return nil
	}
	return err
}

func (r Relay) backoff(failures uint32) time.Duration {
	delay := r.RetryBase
	for i := uint32(0); i < failures && delay < r.RetryMax; i++ {
		delay *= 2
	}
	return min(delay, r.RetryMax)
}

func (r Relay) validate() error {
	if r.Outbox == nil || r.DeadLetters == nil || r.Publisher == nil || r.Clock == nil || r.Batch < 1 || r.Batch > eventing.MaxOutboxClaimLimit ||
		r.Lanes < 0 || r.LeaseFor <= 0 || r.PublishTimeout <= 0 || r.MaxAttempts == 0 || r.MaxFailures == 0 || r.IdleWait <= 0 {
		return errors.New("messaging: relay misconfigured")
	}
	return nil
}

func (r Relay) critical(t eventing.EventType) bool {
	if r.Critical == nil {
		return CriticalEventType(t)
	}
	return r.Critical(t)
}

func (r Relay) alerter() Alerter {
	if r.Alerter == nil {
		return SlogAlerter{Logger: r.logger()}
	}
	return r.Alerter
}

func (r Relay) logger() *slog.Logger {
	if r.Logger == nil {
		return slog.Default()
	}
	return r.Logger
}
