// brant-worker relays committed Outbox events to an HTTP sink (-sink) or, with -dispatch, in
// process to the consumers the composed contexts subscribe, each through the Inbox in its context's
// own transaction. Delivery is at least once: consumers deduplicate by event ID.
//
//	brant-worker -sink https://...   POST each envelope with its event ID as Idempotency-Key
//	brant-worker -dispatch           deliver to the subscriptions of every context (messaging.Dispatcher)
//	brant-worker -agent ...          run the AI agent runner (S4: internal/ai/execution), alone or beside
//	                                 -sink or -dispatch
//	brant-worker -mail ...           serve one company's mail account (S7-07: internal/transport/mailworker),
//	                                 alone or beside the others
//	brant-worker -tasks ...          start, verify and stop the tasks people work on
//	                                 (internal/transport/taskclerk), alone or beside the others
//
// The relay sends or dispatches -lanes events at the same time, each of another aggregate; the
// events of one aggregate always go one after another, whatever the number of lanes and workers. A
// lane needs one database connection: without pool_max_conns in the DSN the pool is made large
// enough, and a DSN that states too few is refused.
//
// With -dispatch, an event no context subscribes to is settled as delivered; a consumer added later
// never sees it. Each consumer's system actor system:inbox.<consumer> needs its grant in every
// company it serves (brant-admin inbox).
//
// Every -probe-interval the worker reads the Outbox backlog and the age of the oldest undelivered
// event, and logs a WARN when that age reaches -lag-alert and an ERROR at -lag-incident (S5R-D07:
// 60 s and 300 s, confirmed by the owner on 2026-12-23). With -metrics-listen it serves
// GET /metrics in the Prometheus text format: relay latency, backlog, oldest undelivered age,
// failures, dead letters and, with -dispatch, each consumer's outcomes. The reference deployment
// runs at least two -dispatch workers (ops/runbook-outbox-relay.md).
//
// -agent acts as the AI actors of -agent-id in the companies of -agent-scope (tenant/company,
// comma-separated) on the tasks they hold delegations for, every -agent-poll. The model is
// -model scripted (the default, the only one in CI: the turns of the -model-script JSON file) or
// -model openaicompat (an OpenAI-compatible service at -model-base-url, model -model-name; the
// optional bearer key is read from the environment variable -model-key-env, never from a flag, and
// never logged). The runner's system actor system:ai.runner needs its grant in every company
// (brant-admin agent), each agent its role template (brant-admin assign ... -roles ai_q01_agent).
//
// -agent-trace-dir <dir> turns on the runner's local diagnostic trace (off by default): for every
// turn in which the model is asked, a JSON Lines file under <dir>/<tenant>/<company>/<task>/ with the
// prompt, the task's facts, each model reply (text and tool calls with their arguments) and each tool
// result as it went back to the model, and <dir>/tools-<hash>.json with the tools on offer and their
// argument schemas. The model-call ledger keeps hashes only; the trace is how a person sees
// why a live model failed a synthetic trial. It holds source text and tool results in clear, so it
// is for synthetic trials on a developer's machine: the worker refuses it under CI=true, it is not
// evidence, and it never holds the model service's key (the key travels only in the HTTP
// Authorization header; a record that would hold its value is written with it replaced).
//
// -mail serves the account -mail-account (a label of the company's) with the address -mail-address
// for the company -mail-scope (tenant/company). With -mail-imap imaps://host[:993] it looks into
// -mail-mailbox (INBOX) every -mail-poll and archives what the server received from the day
// -mail-since on, always after the last message archived: an earlier day given later brings no older
// message. Nothing on the server is marked, moved or deleted. With -mail-smtp smtp://host[:587]
// (STARTTLS) or smtps://host[:465] it sends, once each, the mails people released (mail.send). A mail
// whose result stays unknown is looked for in -mail-sent-mailbox when that is named. User names and
// passwords are read from the environment only: IDP_BRANT_MAIL_IMAP_USERNAME and _PASSWORD,
// IDP_BRANT_MAIL_SMTP_USERNAME and _PASSWORD. TLS is required unless the server is on this machine.
// Several workers may serve one account. Its system actor system:mail.worker needs its grant in the
// company (brant-admin mail).
//
// -tasks serves the companies of -task-scope (tenant/company, comma-separated): every -task-poll it takes
// new manual tasks to running, verifies the goals of the tasks that await it and finishes stops, with the
// open actions reconciled first. It does the last two for an AI task as well when no agent runner did for
// 2 minutes. Without it a manual task neither starts nor completes. Several workers may serve one
// company. Its system actor system:tsk.clerk needs its grant in every company (brant-admin tasks).
//
// SIGINT or SIGTERM stops the worker: the relay claims nothing more and finishes the events it has
// in hand within -sink-timeout; the agent runner begins no new turn, and the turn under way
// finishes the write in flight, records it and ends within 10 s (a model call under way is cut); a
// mail being sent is finished, within 5 min at most, and its result recorded; the task clerk finishes the
// command under way. A second SIGINT or SIGTERM ends the process at once.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/bootstrap/version"
)

// agentFlags are the flags of -agent.
type agentFlags struct {
	on                                  *bool
	scopes, agents, accepts, trace      *string
	poll, timeout                       *time.Duration
	steps                               *int
	kind, script, name, baseURL, keyEnv *string
	profile                             *string
}

func defineAgentFlags() agentFlags {
	return agentFlags{
		on: flag.Bool("agent", false, "run the AI agent runner; on SIGINT or SIGTERM the turn under way finishes the write in flight and ends "+
			"within 10 s, and a second signal ends the process at once"),
		scopes:  flag.String("agent-scope", "", "tenant/company pairs the runner serves, comma-separated"),
		agents:  flag.String("agent-id", "", "AI actor IDs the runner acts as, comma-separated"),
		accepts: flag.String("agent-accept-bundles", "", "SHA-256s of earlier ExecutionBundles the runner still runs, comma-separated"),
		trace: flag.String("agent-trace-dir", "", "directory for the local diagnostic trace of every agent turn (facts, model replies, tool results in clear); "+
			"empty, the default, writes none; refused under CI=true; synthetic trials only, never evidence"),
		poll:    flag.Duration("agent-poll", 5*time.Second, "wait between passes over the runner's tasks"),
		steps:   flag.Int("agent-steps", 8, "model turns per task and pass"),
		kind:    flag.String("model", "scripted", "model of the runner: scripted or openaicompat"),
		script:  flag.String("model-script", "", "JSON script of the scripted model's turns"),
		name:    flag.String("model-name", "", "model name (default scripted-q01-v1 or qwen3.8-flash-next-iq3_xxs)"),
		profile: flag.String("model-profile", "", "price list and dialect of the openaicompat service: empty or strata.local.v1 (a service that costs nothing) or openai.gpt-5.5.v1 (OpenAI's own, at list price)"),
		baseURL: flag.String("model-base-url", "http://127.0.0.1:8080", "base URL of the OpenAI-compatible service"),
		keyEnv:  flag.String("model-key-env", "IDP_BRANT_MODEL_API_KEY", "environment variable holding the service's optional bearer key"),
		timeout: flag.Duration("model-timeout", 2*time.Minute, "timeout of one model call (a model call this worker reserves and does not settle within it, the stop grace and a minute is taken for interrupted)"),
	}
}

// mailFlags are the flags of -mail.
type mailFlags struct {
	on   *bool
	poll *time.Duration
	cfg  bootstrap.MailConfig
}

func defineMailFlags() *mailFlags {
	f := &mailFlags{
		on:   flag.Bool("mail", false, "serve one mail account of one company: archive what arrives and send what people released"),
		poll: flag.Duration("mail-poll", time.Minute, "wait between looks into the mailbox"),
	}
	flag.StringVar(&f.cfg.Scope, "mail-scope", "", "tenant/company the account belongs to")
	flag.StringVar(&f.cfg.AccountRef, "mail-account", "", "label the company knows the account by; it stays with this mailbox for good")
	flag.StringVar(&f.cfg.Address, "mail-address", "", "mail address of the account, which its mail is sent from")
	flag.StringVar(&f.cfg.IMAP, "mail-imap", "", "IMAP server, imaps://host[:993] or imap://host[:143] with STARTTLS; empty receives nothing")
	flag.StringVar(&f.cfg.Mailbox, "mail-mailbox", "INBOX", "mailbox whose messages are archived")
	flag.StringVar(&f.cfg.Since, "mail-since", "", "first day, YYYY-MM-DD, whose messages are archived; required with -mail-imap")
	flag.StringVar(&f.cfg.SentMailbox, "mail-sent-mailbox", "", "mailbox where the server keeps copies of sent mail, looked into for mails of unknown result")
	flag.StringVar(&f.cfg.SMTP, "mail-smtp", "", "SMTP server, smtps://host[:465] or smtp://host[:587] with STARTTLS; empty sends nothing")
	return f
}

func (f agentFlags) config(logger *slog.Logger) (bootstrap.AgentConfig, error) {
	scopes, err := bootstrap.ParseScopes(*f.scopes)
	if err != nil {
		return bootstrap.AgentConfig{}, err
	}
	agents := split(*f.agents)
	if len(agents) == 0 {
		return bootstrap.AgentConfig{}, errors.New("-agent needs -agent-id")
	}
	if *f.trace != "" && os.Getenv("CI") == "true" {
		return bootstrap.AgentConfig{}, errors.New("-agent-trace-dir is a local diagnostic and never runs under CI=true")
	}
	mc := bootstrap.ModelConfig{Kind: *f.kind, Name: *f.name, Profile: *f.profile, BaseURL: *f.baseURL, APIKey: os.Getenv(*f.keyEnv), Timeout: *f.timeout}
	if mc.Kind == bootstrap.ModelScripted {
		if *f.script == "" {
			return bootstrap.AgentConfig{}, errors.New("-model scripted needs -model-script")
		}
		if mc.Script, err = os.ReadFile(*f.script); err != nil {
			return bootstrap.AgentConfig{}, err
		}
	}
	m, profile, err := bootstrap.NewModel(mc)
	if err != nil {
		return bootstrap.AgentConfig{}, err
	}
	return bootstrap.AgentConfig{Scopes: scopes, Agents: agents, Model: m, Profile: profile, Accepts: split(*f.accepts),
		MaxSteps: *f.steps, Logger: logger, TraceDir: *f.trace, TraceSecrets: []string{mc.APIKey}, ModelTimeout: mc.Timeout}, nil
}

// stopOnSignal returns a context that ends at the first SIGINT or SIGTERM. The signals' default
// handling is back before it ends, so a second one ends the process at once instead of waiting for
// the graceful stop (the turn the agent runner finishes).
func stopOnSignal() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case <-signals:
		case <-ctx.Done():
		}
		signal.Stop(signals)
		cancel()
	}()
	return ctx, cancel
}

// maxLanes bounds -lanes; spareConnections are the pool's connections beside one per lane: the
// claim, the backlog probe, and the agent runner or the mail account of the same process. The task
// clerk needs one more.
const (
	maxLanes         = 64
	spareConnections = 4
)

func split(list string) []string {
	var out []string
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func main() {
	if version.Asked(os.Stdout, "brant-worker", os.Args[1:]) {
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "brant-worker:", err)
		os.Exit(1)
	}
}

func run() error {
	schema := flag.String("schema", bentopg.DefaultSchema, "Bento schema that holds the outbox")
	sink := flag.String("sink", "", "HTTP endpoint that receives each event envelope as a JSON POST")
	dispatch := flag.Bool("dispatch", false, "deliver each event in process to the consumers the contexts subscribe, instead of -sink")
	lanes := flag.Int("lanes", 8, "deliveries sent or dispatched at the same time, each of another aggregate; the events of one aggregate always go one after another")
	batch := flag.Int("batch", 10, "deliveries one claim takes at most; it never takes more than there are free lanes")
	lease := flag.Duration("lease", time.Minute, "lease on a claimed delivery; an unsettled one is re-claimed after it expires")
	poll := flag.Duration("poll", time.Second, "wait between claims while the outbox is idle")
	maxAttempts := flag.Uint("max-attempts", 50, "claims of one delivery before it is abandoned; keep well above -max-failures (Bento suggests 5x)")
	maxFailures := flag.Uint("max-failures", 10, "recorded publish failures before a delivery is abandoned")
	retryBase := flag.Duration("retry-base", time.Second, "delay after the first publish failure, doubled per failure")
	retryMax := flag.Duration("retry-max", 5*time.Minute, "upper bound for the retry delay")
	sinkTimeout := flag.Duration("sink-timeout", 5*time.Second, "timeout for one sink request, or with -dispatch for one event's consumers together")
	metricsListen := flag.String("metrics-listen", "", "address that serves GET /metrics in the Prometheus text format, such as 127.0.0.1:9464; empty serves none")
	probeInterval := flag.Duration("probe-interval", 15*time.Second, "how often the outbox backlog and the oldest undelivered event's age are read; 0 reads neither and raises no lag alert")
	lagAlert := flag.Duration("lag-alert", 60*time.Second, "age of the oldest undelivered event that logs a lag alert (S5R-D07)")
	lagIncident := flag.Duration("lag-incident", 300*time.Second, "age of the oldest undelivered event that logs a lag incident (S5R-D07)")
	af := defineAgentFlags()
	mf := defineMailFlags()
	tasks := flag.Bool("tasks", false, "start, verify and stop the tasks people work on, and verify and stop AI tasks no agent runner serves")
	taskScope := flag.String("task-scope", "", "tenant/company pairs whose tasks -tasks serves, comma-separated")
	taskPoll := flag.Duration("task-poll", 5*time.Second, "wait between passes over the tasks")
	flag.Parse()
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	relaying := *sink != "" || *dispatch
	if dsn == "" || (*sink != "" && *dispatch) || (!relaying && !*af.on && !*mf.on && !*tasks) {
		return errors.New("IDP_BRANT_POSTGRES_DSN and one of -sink and -dispatch, or -agent, -mail or -tasks, are required")
	}
	if *mf.on && *mf.poll <= 0 {
		return errors.New("-mail-poll must be positive")
	}
	if *tasks && *taskPoll <= 0 {
		return errors.New("-task-poll must be positive")
	}
	// A delivery is sent as soon as it is claimed. If its lease could end before the sink answers,
	// another worker would send it as well.
	if *lanes < 1 || *lanes > maxLanes || *batch < 1 || *sinkTimeout <= 0 || *lease <= *sinkTimeout {
		return fmt.Errorf("-lanes must be 1 to %d, -batch at least 1, and -lease longer than -sink-timeout", maxLanes)
	}
	if *probeInterval < 0 || (*probeInterval > 0 && (*lagAlert <= 0 || *lagIncident <= *lagAlert)) {
		return errors.New("-probe-interval must not be negative, and 0 < -lag-alert < -lag-incident")
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := stopOnSignal()
	defer stop()

	connections := 0
	if relaying {
		connections = *lanes + spareConnections
		if *tasks {
			connections++
		}
	}
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn, BentoSchema: *schema, Connections: connections})
	if err != nil {
		return err
	}
	defer platform.Close()
	var contexts *bootstrap.Contexts
	if *dispatch || *af.on || *mf.on || *tasks {
		if contexts, err = platform.Contexts(); err != nil {
			return err
		}
	}
	done := make(chan error, 4)
	running := 0
	// wait returns when everything that runs has ended; the first to end ends the others.
	wait := func() error {
		err := <-done
		stop()
		for range running - 1 {
			if e := <-done; err == nil || errors.Is(err, context.Canceled) {
				err = e
			}
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
		logger.Info("stopped")
		return nil
	}
	// The mail worker starts last: a configuration error of the others never cuts a mail being sent.
	serveMail := func() {}
	if *mf.on {
		mf.cfg.Logger = logger
		w, err := contexts.MailWorker(mf.cfg, os.Getenv)
		if err != nil {
			return err
		}
		serveMail = func() {
			logger.Info("serving mail account", "scope", mf.cfg.Scope, "account", mf.cfg.AccountRef, "imap", mf.cfg.IMAP, "mailbox", mf.cfg.Mailbox, "since", mf.cfg.Since,
				"sent_mailbox", mf.cfg.SentMailbox, "smtp", mf.cfg.SMTP, "poll", *mf.poll)
			running++
			go func() { done <- w.Run(ctx, *mf.poll) }()
		}
	}
	// So does the task clerk: nothing it began is cut by a configuration error either.
	serveTasks := func() {}
	if *tasks {
		clerk, err := contexts.TaskClerk(*taskScope, logger)
		if err != nil {
			return err
		}
		if clerk.Scopes, err = platform.Served(ctx, "-task-scope", clerk.Scopes, logger); err != nil {
			return err
		}
		serveTasks = func() {
			logger.Info("serving tasks", "scopes", clerk.Scopes, "poll", *taskPoll)
			running++
			go func() { done <- clerk.Run(ctx, *taskPoll) }()
		}
	}
	if *af.on {
		acfg, err := af.config(logger)
		if err != nil {
			return err
		}
		if acfg.Scopes, err = platform.Served(ctx, "-agent-scope", acfg.Scopes, logger); err != nil {
			return err
		}
		runner, err := contexts.Agent(acfg)
		if err != nil {
			return err
		}
		if err = runner.Init(ctx); err != nil {
			return err
		}
		ref := runner.Ref()
		trace := "off"
		if acfg.TraceDir != "" {
			trace = acfg.TraceDir
		}
		// The bundles of the industry task profiles the runner also serves, one line each before the
		// line of the runner's own bundle: a task of the profile names that bundle.
		for _, industry := range runner.Refs()[1:] {
			logger.Info("serving industry task profile", "task_bundle", industry.BundleID, "task_bundle_sha256", industry.SHA256)
		}
		logger.Info("running agents", "agents", acfg.Agents, "scopes", len(acfg.Scopes), "model", *af.kind, "profile", acfg.Profile.ProfileID,
			"bundle", ref.BundleID, "bundle_sha256", ref.SHA256, "poll", *af.poll, "trace", trace)
		running++
		go func() { done <- runner.Run(ctx, *af.poll) }()
	}
	if !relaying {
		serveTasks()
		serveMail()
		return wait()
	}
	metrics := bootstrap.NewRelayMetrics()
	cfg := bootstrap.RelayConfig{
		SinkURL:        *sink,
		Batch:          *batch,
		Lanes:          *lanes,
		LeaseFor:       *lease,
		PublishTimeout: *sinkTimeout,
		MaxAttempts:    uint32(*maxAttempts),
		MaxFailures:    uint32(*maxFailures),
		RetryBase:      *retryBase,
		RetryMax:       *retryMax,
		IdleWait:       *poll,
		Logger:         logger,
		Metrics:        metrics,
	}
	subscriptions := 0
	if *dispatch {
		dispatcher, err := contexts.Dispatcher()
		if err != nil {
			return err
		}
		dispatcher.SetMetrics(metrics)
		cfg.Publisher, subscriptions = dispatcher, len(dispatcher.Subscriptions())
	}
	relay, err := platform.Relay(cfg)
	if err != nil {
		return err
	}
	var background sync.WaitGroup
	defer background.Wait()
	bgCtx, stopBackground := context.WithCancel(ctx)
	defer stopBackground()
	if *probeInterval > 0 {
		monitor, err := platform.RelayMonitor(bootstrap.MonitorConfig{
			Metrics: metrics, Interval: *probeInterval, Alert: *lagAlert, Incident: *lagIncident, Logger: logger,
		})
		if err != nil {
			return err
		}
		background.Go(func() { _ = monitor.Run(bgCtx) })
	}
	if *metricsListen != "" {
		stopped, err := platform.ServeMetrics(bgCtx, *metricsListen, logger, metrics)
		if err != nil {
			return fmt.Errorf("-metrics-listen: %w", err)
		}
		background.Go(stopped)
	}
	logger.Info("relaying outbox", "schema", *schema, "sink", *sink, "dispatch", *dispatch, "subscriptions", subscriptions, "lanes", *lanes, "lease", *lease,
		"probe_interval", *probeInterval, "lag_alert", *lagAlert, "lag_incident", *lagIncident)
	running++
	go func() { done <- relay.Run(ctx) }()
	serveTasks()
	serveMail()
	return wait()
}
