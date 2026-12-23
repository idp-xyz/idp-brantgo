package messaging

import (
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-brant/internal/foundation/promtext"
)

// S5R-D07 froze these as engineering targets of the Outbox relay for the reference deployment and
// the reference load (16 command users and 16 read users of tests/load). The sign-off is simulated
// (E0): a real owner of operations and finance must confirm the values before B0, and G4 stays
// NO-GO. brant-worker takes the alert thresholds as flags so a confirmed value needs no release.
const (
	// RelayLatencyP95 and RelayLatencyP99 bound the relay latency: from an event's commit (its
	// recorded_at, stamped in the committing transaction) until the relay marks it published, which
	// with brant-worker -dispatch is after every consumer processed it. Dead letters do not count.
	RelayLatencyP95 = 5 * time.Second
	RelayLatencyP99 = 30 * time.Second
	// OldestUndeliveredAlert and OldestUndeliveredIncident are the ages of the oldest undelivered
	// event at which operations is alerted and at which the lag is an incident.
	OldestUndeliveredAlert    = 60 * time.Second
	OldestUndeliveredIncident = 300 * time.Second
	// ReferenceDispatchWorkers is the number of brant-worker -dispatch processes of the reference
	// deployment, scaled to 3 under load.
	ReferenceDispatchWorkers = 2
)

// latencyBuckets are the upper bounds, in seconds, of the relay latency histogram. They hold the
// targets and thresholds of S5R-D07 (5, 30, 60 and 300 s), so the share of deliveries within a
// target is exact: P95 <= 5 s holds when at least 95 % of the deliveries fall in the 5 s bucket.
var latencyBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600}

// stepBuckets are the upper bounds, in seconds, of one step of one delivery: a consumer's time on
// it, or the relay's settlement in the Outbox.
var stepBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// RelayMetrics counts what the Outbox relay and the Dispatcher of one worker process do, keeps the
// relay latency histogram and the last Outbox backlog its RelayMonitor read (S5R-D07), and serves
// them in the Prometheus text format (Handler). Counters start at zero with the process; each
// worker reports its own deliveries, while the backlog gauges describe the one Outbox every worker
// shares. A nil *RelayMetrics counts nothing, so the relay and the dispatcher run without one.
type RelayMetrics struct {
	mu          sync.Mutex
	latency     map[string]*promtext.Histogram // by event source
	settle      *promtext.Histogram
	failures    map[eventing.FailureCode]uint64
	deadLetters map[deadLetterKey]uint64
	claimed     uint64
	leaseLost   uint64
	roundErrors uint64
	lastRound   time.Time
	lanes       int
	busy        time.Duration
	consumers   map[consumerKey]uint64
	consumerDur map[eventing.InboxConsumer]*promtext.Histogram
	backlog     OutboxBacklog
	probed      bool
	probeErrors uint64
}

type deadLetterKey struct {
	code             eventing.FailureCode
	critical, stored bool
}

type consumerKey struct {
	consumer eventing.InboxConsumer
	outcome  InboxOutcome
}

// NewRelayMetrics returns metrics with every counter at zero.
func NewRelayMetrics() *RelayMetrics {
	return &RelayMetrics{
		latency: map[string]*promtext.Histogram{}, settle: promtext.NewHistogram(stepBuckets), failures: map[eventing.FailureCode]uint64{}, deadLetters: map[deadLetterKey]uint64{},
		consumers: map[consumerKey]uint64{}, consumerDur: map[eventing.InboxConsumer]*promtext.Histogram{},
	}
}

// round records a claim round of the relay: claimed deliveries, and the time of the round when it
// ended without an error.
func (m *RelayMetrics) round(claimed int, at time.Time, err error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claimed += uint64(max(claimed, 0))
	if err != nil {
		m.roundErrors++
		return
	}
	m.lastRound = at
}

// setLanes records how many deliveries the relay publishes at the same time.
func (m *RelayMetrics) setLanes(n int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lanes = n
}

// laneBusy records that one lane worked on one delivery for took, its settlement included.
func (m *RelayMetrics) laneBusy(took time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.busy += max(took, 0)
}

// published records a delivery the relay marked published latency after the event was recorded.
func (m *RelayMetrics) published(source string, latency time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.latency[source]
	if h == nil {
		h = promtext.NewHistogram(latencyBuckets)
		m.latency[source] = h
	}
	h.Observe(max(latency, 0).Seconds())
}

// settled records how long marking one published delivery took in the Outbox. The latency of the
// delivery ends before it (when every consumer is done), but the relay claims the partition's next
// event only after it, and it waits for the partition row an enqueueing transaction holds.
func (m *RelayMetrics) settled(took time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settle.Observe(max(took, 0).Seconds())
}

// failed records a failed publish the relay will retry.
func (m *RelayMetrics) failed(code eventing.FailureCode) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures[code]++
}

// deadLettered records a delivery the relay abandoned (ADR-BR-015).
func (m *RelayMetrics) deadLettered(a DeadLetterAlert) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deadLetters[deadLetterKey{code: a.Code, critical: a.Critical, stored: a.Stored}]++
}

// lostLease records a settlement that found its lease taken over by another worker.
func (m *RelayMetrics) lostLease() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.leaseLost++
}

// consumed records one consumer's outcome of one delivery of the Dispatcher and its time on it.
func (m *RelayMetrics) consumed(consumer eventing.InboxConsumer, outcome InboxOutcome, took time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.consumers[consumerKey{consumer, outcome}]++
	h := m.consumerDur[consumer]
	if h == nil {
		h = promtext.NewHistogram(stepBuckets)
		m.consumerDur[consumer] = h
	}
	h.Observe(max(took, 0).Seconds())
}

// observeBacklog keeps the backlog a probe read.
func (m *RelayMetrics) observeBacklog(b OutboxBacklog) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.backlog, m.probed = b, true
}

// probeFailed counts a probe that could not read the backlog; the last backlog read stays, with
// its time.
func (m *RelayMetrics) probeFailed() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.probeErrors++
}

// Handler serves the metrics in the Prometheus text exposition format 0.0.4 on GET and HEAD.
func (m *RelayMetrics) Handler() http.Handler { return promtext.Handler(m) }

// Metric names. The runbook (ops/runbook-outbox-relay.md) and tests/load refer to them.
const (
	metricLatency        = "brant_outbox_relay_delivery_latency_seconds"
	metricSettle         = "brant_outbox_relay_settle_duration_seconds"
	metricClaimed        = "brant_outbox_relay_claimed_total"
	metricFailures       = "brant_outbox_relay_publish_failures_total"
	metricDeadLetters    = "brant_outbox_relay_dead_letters_total"
	metricLeaseLost      = "brant_outbox_relay_lease_lost_total"
	metricRoundErrors    = "brant_outbox_relay_round_errors_total"
	metricLastRound      = "brant_outbox_relay_last_round_timestamp_seconds"
	metricLanes          = "brant_outbox_relay_lanes"
	metricLaneBusy       = "brant_outbox_relay_lane_busy_seconds_total"
	metricConsumer       = "brant_dispatch_consumer_deliveries_total"
	metricConsumerTime   = "brant_dispatch_consumer_duration_seconds"
	metricBacklog        = "brant_outbox_backlog_events"
	metricOldestAge      = "brant_outbox_oldest_undelivered_age_seconds"
	metricProbeTimestamp = "brant_outbox_probe_timestamp_seconds"
	metricProbeErrors    = "brant_outbox_probe_errors_total"
)

// WritePrometheus writes every metric in the Prometheus text exposition format 0.0.4, label values
// in sorted order.
func (m *RelayMetrics) WritePrometheus(w io.Writer) error {
	var b strings.Builder
	m.mu.Lock()
	promtext.Family(&b, metricLatency, "histogram", "Time from an event's recorded_at (its committing transaction) until the relay marked it published, "+
		"every consumer done (S5R-D07: P95 <= 5 s, P99 <= 30 s at the reference load). Dead letters are not counted.")
	for _, source := range slices.Sorted(maps.Keys(m.latency)) {
		m.latency[source].Write(&b, metricLatency, promtext.L("source", source))
	}
	promtext.Family(&b, metricSettle, "histogram", "Time the relay took to mark one published delivery in the Outbox (its transaction, "+
		"which waits for the partition row an enqueueing transaction holds); the next event of the partition waits for it.")
	m.settle.Write(&b, metricSettle)
	promtext.Family(&b, metricClaimed, "counter", "Deliveries the relay claimed from the Outbox.")
	promtext.Sample(&b, metricClaimed, float64(m.claimed))
	promtext.Family(&b, metricFailures, "counter", "Publishes that failed and will be retried with backoff.")
	for _, code := range slices.Sorted(maps.Keys(m.failures)) {
		promtext.Sample(&b, metricFailures, float64(m.failures[code]), promtext.L("failure_code", string(code)))
	}
	promtext.Family(&b, metricDeadLetters, "counter", "Deliveries the relay abandoned (ADR-BR-015); stored=false: no dead letter, the scope does not parse.")
	keys := make([]deadLetterKey, 0, len(m.deadLetters))
	for k := range m.deadLetters {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b deadLetterKey) int {
		return strings.Compare(string(a.code)+" "+strconv.FormatBool(a.critical)+" "+strconv.FormatBool(a.stored),
			string(b.code)+" "+strconv.FormatBool(b.critical)+" "+strconv.FormatBool(b.stored))
	})
	for _, k := range keys {
		promtext.Sample(&b, metricDeadLetters, float64(m.deadLetters[k]), promtext.L("failure_code", string(k.code)),
			promtext.L("critical", strconv.FormatBool(k.critical)), promtext.L("stored", strconv.FormatBool(k.stored)))
	}
	promtext.Family(&b, metricLeaseLost, "counter", "Settlements that found the lease taken over by another worker (the delivery outlived its lease).")
	promtext.Sample(&b, metricLeaseLost, float64(m.leaseLost))
	promtext.Family(&b, metricRoundErrors, "counter", "Claim rounds that ended with an error (database unreachable, settlement failed).")
	promtext.Sample(&b, metricRoundErrors, float64(m.roundErrors))
	promtext.Family(&b, metricLastRound, "gauge", "Unix time of the last claim round that ended without an error; it stops moving when the relay stalls.")
	if !m.lastRound.IsZero() {
		promtext.Sample(&b, metricLastRound, promtext.UnixSeconds(m.lastRound))
	}
	promtext.Family(&b, metricLanes, "gauge", "Deliveries the relay publishes at the same time (brant-worker -lanes).")
	promtext.Sample(&b, metricLanes, float64(m.lanes))
	promtext.Family(&b, metricLaneBusy, "counter", "Seconds the lanes spent on deliveries, all lanes together; its rate divided by the lanes is the "+
		"share of them that is busy.")
	promtext.Sample(&b, metricLaneBusy, m.busy.Seconds())
	promtext.Family(&b, metricConsumer, "counter", "Deliveries of the Dispatcher by consumer and outcome (processed, duplicate, retry, rejected).")
	ckeys := make([]consumerKey, 0, len(m.consumers))
	for k := range m.consumers {
		ckeys = append(ckeys, k)
	}
	slices.SortFunc(ckeys, func(a, b consumerKey) int {
		if c := strings.Compare(string(a.consumer), string(b.consumer)); c != 0 {
			return c
		}
		return strings.Compare(a.outcome.String(), b.outcome.String())
	})
	for _, k := range ckeys {
		promtext.Sample(&b, metricConsumer, float64(m.consumers[k]), promtext.L("consumer", string(k.consumer)), promtext.L("outcome", k.outcome.String()))
	}
	promtext.Family(&b, metricConsumerTime, "histogram", "Time one consumer took on one delivery of the Dispatcher, its transaction included.")
	for _, c := range slices.Sorted(maps.Keys(m.consumerDur)) {
		m.consumerDur[c].Write(&b, metricConsumerTime, promtext.L("consumer", string(c)))
	}
	promtext.Family(&b, metricBacklog, "gauge", "Undelivered Outbox events of every tenant at the last probe, by state: pending (never failed), "+
		"retrying (after a failed publish), leased (claimed), lease_expired (claimed by a worker that stopped).")
	promtext.Family(&b, metricOldestAge, "gauge", "Age of the oldest undelivered Outbox event at the last probe, 0 when there is none "+
		"(S5R-D07: alert at 60 s, incident at 300 s).")
	promtext.Family(&b, metricProbeTimestamp, "gauge", "Unix time of the last probe that read the backlog.")
	if m.probed {
		bl := m.backlog
		for _, s := range []struct {
			state string
			n     int64
		}{{"lease_expired", bl.LeaseExpired}, {"leased", bl.Leased}, {"pending", bl.Pending}, {"retrying", bl.Retrying}} {
			promtext.Sample(&b, metricBacklog, float64(s.n), promtext.L("state", s.state))
		}
		promtext.Sample(&b, metricOldestAge, bl.OldestAge().Seconds())
		promtext.Sample(&b, metricProbeTimestamp, promtext.UnixSeconds(bl.At))
	}
	promtext.Family(&b, metricProbeErrors, "counter", "Probes that could not read the backlog.")
	promtext.Sample(&b, metricProbeErrors, float64(m.probeErrors))
	m.mu.Unlock()
	_, err := io.WriteString(w, b.String())
	return err
}
