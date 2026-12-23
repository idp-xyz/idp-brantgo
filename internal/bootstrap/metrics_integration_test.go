//go:build integration

package bootstrap_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

func fetch(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// GET /readyz of the composed API answers 503 until the issuer's keys are loaded, 200 while the database
// answers, and 503 again once it does not; GET /healthz answers 200 throughout. The metrics listener
// serves the requests it counted, the build and the pool, and stops with its context.
func TestAPIReadinessAndMetrics(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: os.Getenv(pgtest.AppDSNEnv)})
	if err != nil {
		t.Fatal(err)
	}
	defer platform.Close()
	is, metrics := newIssuer(t), bootstrap.NewAPIMetrics()
	handler, err := platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true, Metrics: metrics})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	answers := func(ready, live int) {
		t.Helper()
		if code, body := fetch(t, srv.URL+"/readyz"); code != ready {
			t.Fatalf("GET /readyz %d %s, want %d", code, body, ready)
		}
		if code, _ := fetch(t, srv.URL+"/healthz"); code != live {
			t.Fatalf("GET /healthz %d, want %d", code, live)
		}
	}
	answers(http.StatusServiceUnavailable, http.StatusOK)
	if err = platform.VerifyIssuer(ctx); err != nil {
		t.Fatal(err)
	}
	answers(http.StatusOK, http.StatusOK)

	logs := &strings.Builder{}
	stopped, err := platform.ServeMetrics(ctx, "127.0.0.1:0", slog.New(slog.NewTextHandler(logs, nil)), metrics)
	if err != nil {
		t.Fatal(err)
	}
	address := regexp.MustCompile(`address=(\S+)`).FindStringSubmatch(logs.String())
	if address == nil {
		t.Fatalf("log %q", logs)
	}
	code, text := fetch(t, "http://"+address[1]+"/metrics")
	if code != http.StatusOK {
		t.Fatalf("GET /metrics %d", code)
	}
	for _, sample := range []string{
		`brant_http_requests_total\{route="/readyz",method="GET",status="5xx"\} 1`,
		`brant_http_requests_total\{route="/readyz",method="GET",status="2xx"\} 1`,
		`brant_build_info\{release="devel",commit="[^"]+",go="go1\.[^"]+"\} 1`,
		`brant_db_pool_connections\{state="used"\} 0`,
		`brant_db_pool_max_connections [1-9]\d*`,
		`brant_db_pool_acquires_total [1-9]\d*`,
	} {
		if !regexp.MustCompile(`(?m)^` + sample + `$`).MatchString(text) {
			t.Errorf("no sample %s in\n%s", sample, text)
		}
	}

	platform.Close() // the database is gone
	answers(http.StatusServiceUnavailable, http.StatusOK)
	stop()
	stopped()
	if res, err := http.Get("http://" + address[1] + "/metrics"); err == nil {
		_ = res.Body.Close()
		t.Fatal("the metrics listener serves after its context ended")
	}
}
