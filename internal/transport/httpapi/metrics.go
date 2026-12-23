package httpapi

import (
	"cmp"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.idp.xyz/idp-brant/internal/foundation/promtext"
)

// Metric names. The alert rules (deploy/monitoring) and ops/runbook-deploy.md refer to them.
const (
	metricRequests = "brant_http_requests_total"
	metricDuration = "brant_http_request_duration_seconds"
	metricInFlight = "brant_http_requests_in_flight"
)

// durationBuckets are the upper bounds, in seconds, of the request latency histogram. They hold the
// targets of S5-11 (P95 of reads 0.5 s, of business commands 0.8 s), so the share of requests within a
// target is exact, and the API's own write timeout of 30 s.
var durationBuckets = []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.8, 1, 2.5, 5, 10, 30}

// Metrics counts the requests of one API process by route pattern, method and status class, keeps
// their latency by route pattern and how many are in flight, and writes them as a promtext.Source.
// Counters start at zero with the process. A nil *Metrics counts nothing.
//
// The route is the pattern the transport registered ("/api/brant/v1/trd/orders/{id}"), "/" for a path
// it does not serve; every business command has the one pattern of the command route.
type Metrics struct {
	mu       sync.Mutex
	inFlight int
	requests map[requestKey]uint64
	duration map[string]*promtext.Histogram
}

type requestKey struct{ route, method, class string }

// NewMetrics returns metrics with every counter at zero.
func NewMetrics() *Metrics {
	return &Metrics{requests: map[requestKey]uint64{}, duration: map[string]*promtext.Histogram{}}
}

// methods are the methods a label names; a caller may send any other word.
var methods = []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions}

// observed counts what next, the request multiplexer, answers. A request that panicked before it
// answered counts as the 500 the transport then sends.
func (m *Metrics) observed(next http.Handler) http.Handler {
	if m == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.inFlight++
		m.mu.Unlock()
		start, answer := time.Now(), &statusWriter{ResponseWriter: w}
		defer func() {
			took, status := time.Since(start), answer.status
			if status == 0 {
				status = http.StatusInternalServerError
			}
			m.finished(r, status, took)
		}()
		next.ServeHTTP(answer, r)
		if answer.status == 0 {
			answer.status = http.StatusOK // net/http sends it for a handler that wrote nothing
		}
	})
}

// finished counts one answered request. The multiplexer left the pattern it matched in r.
func (m *Metrics) finished(r *http.Request, status int, took time.Duration) {
	method, route := r.Method, r.Pattern
	if _, path, ok := strings.Cut(route, " "); ok {
		route = path
	}
	if route == "" { // the multiplexer redirects a path that is not clean without naming a pattern
		route = "/"
	}
	if !slices.Contains(methods, method) {
		method = "other"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inFlight--
	m.requests[requestKey{route: route, method: method, class: strconv.Itoa(status/100) + "xx"}]++
	h := m.duration[route]
	if h == nil {
		h = promtext.NewHistogram(durationBuckets)
		m.duration[route] = h
	}
	h.Observe(took.Seconds())
}

// WritePrometheus writes every metric in the Prometheus text exposition format 0.0.4, label values in
// sorted order.
func (m *Metrics) WritePrometheus(w io.Writer) error {
	var b strings.Builder
	m.mu.Lock()
	promtext.Family(&b, metricRequests, "counter", "Requests answered, by route pattern, method and status class (5xx: the system failed; 4xx: it refused).")
	for _, k := range slices.SortedFunc(maps.Keys(m.requests), func(a, b requestKey) int {
		return cmp.Or(strings.Compare(a.route, b.route), strings.Compare(a.method, b.method), strings.Compare(a.class, b.class))
	}) {
		promtext.Sample(&b, metricRequests, float64(m.requests[k]), promtext.L("route", k.route), promtext.L("method", k.method), promtext.L("status", k.class))
	}
	promtext.Family(&b, metricDuration, "histogram", "Time from a request's headers until its answer was written, by route pattern "+
		"(S5-11: P95 of reads <= 0.5 s, of business commands <= 0.8 s, at up to 32 command users per API process).")
	for _, route := range slices.Sorted(maps.Keys(m.duration)) {
		m.duration[route].Write(&b, metricDuration, promtext.L("route", route))
	}
	promtext.Family(&b, metricInFlight, "gauge", "Requests being answered.")
	promtext.Sample(&b, metricInFlight, float64(m.inFlight))
	m.mu.Unlock()
	_, err := io.WriteString(w, b.String())
	return err
}

// statusWriter keeps the status of an answer.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}
