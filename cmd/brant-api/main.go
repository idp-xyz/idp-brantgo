// brant-api serves Brant's HTTP API: the S1 command routes and audited reads of EVD, PTY, CAT and
// INQ. Every /api request needs an OIDC access token from the configured issuer; actor, tenant and
// company come from the token, never from a request body.
//
// GET /healthz answers while the process lives; GET /readyz answers 200 when it can also answer
// business requests (it reaches the database and knows the issuer's keys) and 503 otherwise. With
// -metrics-listen it serves GET /metrics in the Prometheus text format on an address of its own:
// requests by route pattern, method and status class, their latency, those in flight, and the
// connection pool. That address has no authentication; keep it on loopback or a private network.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/bootstrap/version"
)

func main() {
	if version.Asked(os.Stdout, "brant-api", os.Args[1:]) {
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "brant-api:", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", "127.0.0.1:8080", "address to serve HTTP on")
	issuer := flag.String("oidc-issuer", "", "OIDC issuer URL; tokens must carry exactly this iss")
	audience := flag.String("oidc-audience", "", "audience the access tokens must name")
	jwks := flag.String("oidc-jwks", "", "JWKS URL; empty discovers it from the issuer")
	insecure := flag.Bool("oidc-insecure-http", false, "accept an http:// issuer and JWKS on a loopback host (local development only)")
	replaySink := flag.String("replay-sink", "", "HTTP sink for dead-letter replay by an authorized human; empty disables the route")
	replayDispatch := flag.Bool("replay-dispatch", false, "dead-letter replay delivers in process to the contexts' consumers, as brant-worker -dispatch, instead of -replay-sink")
	replayTimeout := flag.Duration("replay-timeout", 5*time.Second, "timeout for one replayed publish")
	disableCRM := flag.Bool("disable-crm", false, "do not construct CRM; the trade chain runs without it (BC-AT24)")
	types := flag.String("oidc-token-types", "", "comma-separated accepted JWT typ values; empty accepts at+jwt (RFC 9068) only")
	claims := claimFlags(flag.CommandLine)
	metricsListen := flag.String("metrics-listen", "", "address that serves GET /metrics in the Prometheus text format, such as 127.0.0.1:9463; empty serves none")
	flag.Parse()
	if os.Getenv("BRANT_DISABLE_CRM") == "true" {
		*disableCRM = true
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" || *issuer == "" || *audience == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN, -oidc-issuer and -oidc-audience are required")
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	metrics := bootstrap.NewAPIMetrics()
	handler, err := platform.API(bootstrap.APIConfig{
		Issuer: *issuer, Audience: *audience, JWKSURL: *jwks, TokenTypes: split(*types), Claims: *claims, AllowInsecureHTTP: *insecure,
		ReplaySinkURL: *replaySink, ReplayDispatch: *replayDispatch, ReplayPublishTimeout: *replayTimeout, Logger: logger,
		DisableCRM: *disableCRM, Metrics: metrics,
	})
	if err != nil {
		return err
	}
	if err = platform.VerifyIssuer(ctx); err != nil {
		return err
	}
	if *metricsListen != "" {
		stopped, err := platform.ServeMetrics(ctx, *metricsListen, logger, metrics)
		if err != nil {
			return fmt.Errorf("-metrics-listen: %w", err)
		}
		defer func() { stop(); stopped() }()
	}
	srv := &http.Server{
		Addr: *listen, Handler: handler, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	logger.Info("serving", "listen", *listen, "issuer", *issuer)
	select {
	case err = <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = srv.Shutdown(shutdown); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}

// claimFlags adds the flags that name the claims of the access token. Products differ: Keycloak's sub is
// a random UUID and Entra ID's differs for every application, so a company names its people by a claim of
// its own (ops/runbook-identity-provider.md).
func claimFlags(fs *flag.FlagSet) *bootstrap.ClaimNames {
	var c bootstrap.ClaimNames
	fs.StringVar(&c.Actor, "oidc-claim-actor", "", "claim that names the person or program; empty reads sub")
	fs.StringVar(&c.Tenant, "oidc-claim-tenant", "", "claim that names the tenant; empty reads brant_tenant")
	fs.StringVar(&c.Company, "oidc-claim-company", "", "claim that names the company; empty reads brant_company")
	fs.StringVar(&c.ActorKind, "oidc-claim-actor-kind", "", "claim that says human, ai or system; empty reads brant_actor_kind")
	return &c
}

func split(list string) []string {
	var out []string
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
