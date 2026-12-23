package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.idp.xyz/idp-brant/internal/bootstrap/version"
	"go.idp.xyz/idp-brant/internal/foundation/promtext"
	"go.idp.xyz/idp-brant/internal/transport/httpapi"
)

// NewAPIMetrics returns the request metrics of one API process: give them to APIConfig.Metrics and to
// ServeMetrics.
func NewAPIMetrics() *httpapi.Metrics { return httpapi.NewMetrics() }

// ServeMetrics serves GET /metrics on address, in the Prometheus text format, until ctx ends: metrics,
// the process's build and its connection pool. It returns once it listens; stopped waits until the
// server has ended. The address has no authentication: it belongs on loopback or a private network.
func (p *Platform) ServeMetrics(ctx context.Context, address string, logger *slog.Logger, metrics promtext.Source) (stopped func(), err error) {
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promtext.Handler(metrics, processMetrics{p.pool}))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("metrics server stopped", "error", err)
		}
	}()
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	logger.Info("serving metrics", "address", ln.Addr().String(), "path", "/metrics")
	return func() { <-done }, nil
}

// processMetrics states what every process has: its build and its connection pool.
type processMetrics struct{ pool *pgxpool.Pool }

// WritePrometheus writes the build and the pool as they are now.
func (m processMetrics) WritePrometheus(w io.Writer) error {
	var b strings.Builder
	build := version.Read()
	promtext.Family(&b, "brant_build_info", "gauge", "The build of this process; the value is always 1.")
	promtext.Sample(&b, "brant_build_info", 1, promtext.L("release", build.Release), promtext.L("commit", build.Commit), promtext.L("go", build.Go))
	s := m.pool.Stat()
	promtext.Family(&b, "brant_db_pool_connections", "gauge", "Connections of the process's pool by state: in use, idle, being opened.")
	promtext.Sample(&b, "brant_db_pool_connections", float64(s.ConstructingConns()), promtext.L("state", "constructing"))
	promtext.Sample(&b, "brant_db_pool_connections", float64(s.IdleConns()), promtext.L("state", "idle"))
	promtext.Sample(&b, "brant_db_pool_connections", float64(s.AcquiredConns()), promtext.L("state", "used"))
	promtext.Family(&b, "brant_db_pool_max_connections", "gauge", "The most connections the pool opens (pool_max_conns of the DSN).")
	promtext.Sample(&b, "brant_db_pool_max_connections", float64(s.MaxConns()))
	promtext.Family(&b, "brant_db_pool_acquires_total", "counter", "Connections taken from the pool.")
	promtext.Sample(&b, "brant_db_pool_acquires_total", float64(s.AcquireCount()))
	promtext.Family(&b, "brant_db_pool_waits_total", "counter", "Connections taken only after waiting, because none was idle.")
	promtext.Sample(&b, "brant_db_pool_waits_total", float64(s.EmptyAcquireCount()))
	promtext.Family(&b, "brant_db_pool_wait_seconds_total", "counter", "Time spent waiting for a connection when none was idle.")
	promtext.Sample(&b, "brant_db_pool_wait_seconds_total", s.EmptyAcquireWaitTime().Seconds())
	promtext.Family(&b, "brant_db_pool_canceled_acquires_total", "counter", "Waits for a connection that ended without one: the request gave up.")
	promtext.Sample(&b, "brant_db_pool_canceled_acquires_total", float64(s.CanceledAcquireCount()))
	_, err := io.WriteString(w, b.String())
	return err
}

// readyTimeout bounds one readiness check, so that a prober gets its answer.
const readyTimeout = 2 * time.Second

// ready says why the API cannot answer business requests now, or nil: it reaches the database through its
// own pool, and it has the identity provider's keys.
func (p *Platform) ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if err := p.pool.Ping(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if !p.verifier.HasKeys() {
		return errors.New("identity provider: no signing keys loaded")
	}
	return nil
}
