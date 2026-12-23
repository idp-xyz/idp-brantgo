package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
)

func metricsServer(t *testing.T, inq *fakeINQ, m *Metrics, ready func(context.Context) error) http.Handler {
	t.Helper()
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: inq, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{}), Metrics: m, Ready: ready})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func written(t *testing.T, m *Metrics) string {
	t.Helper()
	var b strings.Builder
	if err := m.WritePrometheus(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// The metrics name the registered pattern, a known method and the status class, and nothing else. What a caller
// chooses, an ID, a path the transport does not serve or a method of its own, never becomes a label, and neither
// does the actor of the token.
func TestMetricsCountByPatternMethodAndStatusClass(t *testing.T) {
	m := NewMetrics()
	h := metricsServer(t, &fakeINQ{}, m, nil)
	call(t, h, "GET", "/api/brant/v1/inq/rfqs/rfq.1", "Bearer good", "")
	call(t, h, "GET", "/api/brant/v1/inq/rfqs/other", "Bearer good", "")
	call(t, h, "GET", "/api/brant/v1/inq/rfqs/rfq.1", "Bearer forged", "")
	call(t, h, "POST", saveRoute, "Bearer good", request(`{"id":"r","expected_version":0}`))
	call(t, h, "GET", "/api/brant/v1/secret-path/x", "Bearer good", "")
	call(t, h, "BREW", "/healthz", "", "")
	out := written(t, m)
	for _, line := range []string{
		`brant_http_requests_total{route="/",method="GET",status="4xx"} 1`,
		`brant_http_requests_total{route="/",method="other",status="4xx"} 1`,
		`brant_http_requests_total{route="/api/brant/v1/inq/rfqs/{id}",method="GET",status="2xx"} 1`,
		`brant_http_requests_total{route="/api/brant/v1/inq/rfqs/{id}",method="GET",status="4xx"} 2`,
		`brant_http_requests_total{route="/api/brant/v1/{bc}/commands/{command}",method="POST",status="2xx"} 1`,
		`brant_http_request_duration_seconds_count{route="/api/brant/v1/inq/rfqs/{id}"} 3`,
		`brant_http_request_duration_seconds_bucket{route="/api/brant/v1/inq/rfqs/{id}",le="0.5"} 3`,
		`brant_http_request_duration_seconds_bucket{route="/api/brant/v1/{bc}/commands/{command}",le="0.8"} 1`,
		`brant_http_requests_in_flight 0`,
	} {
		if !strings.Contains(out, line+"\n") {
			t.Errorf("missing %s", line)
		}
	}
	if n := strings.Count(out, "\nbrant_http_requests_total{"); n != 5 {
		t.Errorf("%d series of requests, want the 5 above", n)
	}
	for _, chosen := range []string{"rfq.1", "secret-path", "BREW", "rfq.save_draft", alice.Actor.ID} {
		if strings.Contains(out, chosen) {
			t.Errorf("%q is in the metrics:\n%s", chosen, out)
		}
	}
}

// A request is in flight until its answer is written; one that panics counts as the 500 the caller gets, and no
// longer counts as in flight.
func TestMetricsCountPanicsAndRequestsInFlight(t *testing.T) {
	m := NewMetrics()
	h := metricsServer(t, &fakeINQ{}, m, func(context.Context) error {
		if out := written(t, m); !strings.Contains(out, "brant_http_requests_in_flight 1\n") {
			t.Errorf("a request being answered is in flight:\n%s", out)
		}
		panic("lost")
	})
	if a := call(t, h, "GET", "/readyz", "", ""); a.status != http.StatusInternalServerError {
		t.Fatalf("%d %v", a.status, a.body)
	}
	out := written(t, m)
	if !strings.Contains(out, `brant_http_requests_total{route="/readyz",method="GET",status="5xx"} 1`+"\n") ||
		!strings.Contains(out, "brant_http_requests_in_flight 0\n") {
		t.Fatal(out)
	}
}

// GET /readyz follows Ready and needs no token; the reason a process is not ready stays in its log.
func TestReadinessFollowsReady(t *testing.T) {
	var failing error
	h := metricsServer(t, &fakeINQ{}, nil, func(context.Context) error { return failing })
	if a := call(t, h, "GET", "/readyz", "", ""); a.status != http.StatusOK || a.body["ok"] != true {
		t.Fatalf("%d %v", a.status, a.body)
	}
	failing = errors.New("database: 10.0.0.1 refused")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if w.Code != http.StatusServiceUnavailable || strings.TrimSpace(w.Body.String()) != `{"ok":false}` {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if a := call(t, h, "GET", "/healthz", "", ""); a.status != http.StatusOK {
		t.Fatal("a process that is not ready still lives")
	}
}
