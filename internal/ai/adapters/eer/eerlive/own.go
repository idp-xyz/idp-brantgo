//go:build eerlive

package eerlive

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/adapters/eer"
)

// Runs against an EER of the run's own. A run that kills EER's worker, or that lets an approval
// expire, belongs on a runtime nobody else works with; without one these runs are NOT EXECUTED.

// OwnWorkerPrefix begins the name of every container a run may kill: the worker of a shared platform
// has another name and is refused.
const OwnWorkerPrefix = "brant-eer-"

// Own is the runtime of the run's own.
type Own struct {
	// Worker is the container of its eer-worker.
	Worker string
	// Connector serves every Actor of the plan the runs drive.
	Connector *Connector
}

var (
	ownConnector     *Connector
	ownConnectorOnce sync.Once
	errOwnConnector  error
)

// StartConnector serves the synthetic connector when the environment configures one: the runtime
// routes every Actor of the plan to it, so it must stand before any run of the package. stop closes it.
func StartConnector() (stop func(), err error) {
	stop = func() {}
	addr := os.Getenv("IDP_BRANT_EER_CONNECTOR_LISTEN")
	if addr == "" {
		return stop, nil
	}
	ownConnectorOnce.Do(func() {
		c := &Connector{token: os.Getenv("IDP_BRANT_EER_CONNECTOR_TOKEN"), effects: map[string]string{}, held: map[string]chan struct{}{}}
		if len(c.token) < 16 {
			errOwnConnector = fmt.Errorf("IDP_BRANT_EER_CONNECTOR_TOKEN needs at least 16 characters")
			return
		}
		l, err := net.Listen("tcp", addr)
		if err != nil {
			errOwnConnector = err
			return
		}
		srv := &http.Server{Handler: c, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = srv.Serve(l) }()
		stop = func() { _ = srv.Close() }
		ownConnector = c
	})
	return stop, errOwnConnector
}

// OwnRuntime returns the run's own runtime, or skips the test as NOT EXECUTED.
func OwnRuntime(t testing.TB) Own {
	t.Helper()
	w := os.Getenv("IDP_BRANT_EER_OWN_WORKER")
	if w == "" || ownConnector == nil {
		t.Skip("NOT EXECUTED: this run needs an EER of its own (IDP_BRANT_EER_OWN_WORKER, IDP_BRANT_EER_CONNECTOR_LISTEN); it never kills the worker of a shared platform")
	}
	if !strings.HasPrefix(w, OwnWorkerPrefix) {
		t.Fatalf("IDP_BRANT_EER_OWN_WORKER is %q: a run kills only a container whose name begins with %s", w, OwnWorkerPrefix)
	}
	return Own{Worker: w, Connector: ownConnector}
}

// Kill ends the worker as a crash does (SIGKILL), and has it running again when the test ends.
func (o Own) Kill(t testing.TB) {
	t.Helper()
	t.Cleanup(func() { o.docker(t, "start") })
	o.docker(t, "kill")
}

// Start starts the killed worker again.
func (o Own) Start(t testing.TB) {
	t.Helper()
	o.docker(t, "start")
}

func (o Own) docker(t testing.TB, verb string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", verb, o.Worker).CombinedOutput(); err != nil {
		t.Fatalf("docker %s %s: %v: %s", verb, o.Worker, err, out)
	}
}

// Person returns a client that acts as a person EER's configuration lets work on human tasks.
func Person(t testing.TB) (c *eer.Client, actor string) {
	t.Helper()
	actor, tok := os.Getenv("IDP_BRANT_EER_PERSON_ACTOR"), os.Getenv("IDP_BRANT_EER_PERSON_TOKEN")
	if actor == "" || tok == "" {
		t.Skip("NOT EXECUTED: no person of EER's may work on human tasks here (IDP_BRANT_EER_PERSON_ACTOR, IDP_BRANT_EER_PERSON_TOKEN)")
	}
	cfg := Config(t)
	cfg.ActorID, cfg.Tokens = actor, eer.StaticToken(tok)
	c, err := eer.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c, actor
}

// Call is one invocation the connector received.
type Call struct {
	Execution, Step, Capability, Actor, Key string
	Attempt                                 int
	Deduplicated                            bool
}

// Connector stands for the systems EER's steps act on. It keeps one effect for one idempotency key,
// as every connector must, and can hold an answer back after the effect took place.
type Connector struct {
	token string

	mu      sync.Mutex
	effects map[string]string        // idempotency key -> effect reference
	calls   []Call                   // in the order received
	held    map[string]chan struct{} // execution ID -> closed when an answer of it is being held
}

// HoldFirst makes the connector carry out the first step of the execution and keep the answer to
// itself. The returned channel is closed once the effect took place.
func (c *Connector) HoldFirst(executionID string) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan struct{})
	c.held[executionID] = ch
	return ch
}

// Calls returns what the connector received for an execution.
func (c *Connector) Calls(executionID string) []Call {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []Call
	for _, x := range c.calls {
		if x.Execution == executionID {
			out = append(out, x)
		}
	}
	return out
}

// ServeHTTP answers one invocation.
func (c *Connector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TenantID       string `json:"tenant_id"`
		ExecutionID    string `json:"execution_id"`
		StepID         string `json:"step_id"`
		Attempt        int    `json:"attempt"`
		ActorID        string `json:"actor_id"`
		Capability     string `json:"capability"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if r.Header.Get("Authorization") != "Bearer "+c.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || in.IdempotencyKey == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	ref, again := c.effects[in.IdempotencyKey]
	if !again {
		ref = fmt.Sprintf("effect:brant-live-%d", len(c.effects)+1)
		c.effects[in.IdempotencyKey] = ref
	}
	c.calls = append(c.calls, Call{Execution: in.ExecutionID, Step: in.StepID, Capability: in.Capability, Actor: in.ActorID,
		Key: in.IdempotencyKey, Attempt: in.Attempt, Deduplicated: again})
	hold := c.held[in.ExecutionID]
	delete(c.held, in.ExecutionID)
	c.mu.Unlock()
	if hold != nil {
		close(hold)
		<-r.Context().Done() // the caller is gone; the answer never leaves
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"tenant_id": in.TenantID, "schema_version": 1, "idempotency_key": in.IdempotencyKey,
		"status": "completed", "effect_ref": ref, "verified": true, "deduplicated": again, "reason": nil, "retryable": false, "data": map[string]any{}})
}
