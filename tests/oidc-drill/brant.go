package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// brant is Brant as its operator runs it: brant-api behind the provider, and brant-admin.
type brant struct {
	bin, dsn, issuer string
	out              string
	base             string
	log              string
	api              *exec.Cmd
	done             chan struct{} // closed when brant-api has ended, with ended
	ended            error
	hc               *http.Client
	keys             atomic.Int64
}

// apiArgs are the flags of a deployment whose people are named by the claim brant_actor. Only the last one is the
// drill's own: its Keycloak speaks http on loopback.
func (b *brant) apiArgs(listen string) []string {
	return []string{"-listen", listen, "-oidc-issuer", b.issuer, "-oidc-audience", "brant-api", "-oidc-claim-actor", "brant_actor", "-oidc-insecure-http"}
}

func (b *brant) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(b.bin, name), args...)
	cmd.Env = append(os.Environ(), "IDP_BRANT_POSTGRES_DSN="+b.dsn)
	return cmd
}

// start runs brant-api and waits until it serves.
func (b *brant) start(ctx context.Context) error {
	port, err := freePort()
	if err != nil {
		return err
	}
	listen := "127.0.0.1:" + strconv.Itoa(port)
	b.base, b.log = "http://"+listen, filepath.Join(b.out, "brant-api.log")
	f, err := os.Create(b.log)
	if err != nil {
		return err
	}
	b.api, b.done = b.command("brant-api", b.apiArgs(listen)...), make(chan struct{})
	b.api.Stdout, b.api.Stderr = f, f
	if err = b.api.Start(); err != nil {
		_ = f.Close()
		return fmt.Errorf("start brant-api: %w", err)
	}
	go func() { b.ended = b.api.Wait(); _ = f.Close(); close(b.done) }()
	for range 300 {
		select {
		case <-b.done:
			return errors.Join(fmt.Errorf("brant-api ended before it served (see %s)", b.log), b.ended)
		default:
		}
		if a, err := b.get(ctx, "", "/healthz"); err == nil && a.status == http.StatusOK {
			return nil
		}
		if err = sleep(ctx, 200*time.Millisecond); err != nil {
			return err
		}
	}
	return errors.New("brant-api did not answer /healthz within a minute")
}

// stop ends brant-api as a supervisor does.
func (b *brant) stop() {
	if b.api == nil || b.api.Process == nil {
		return
	}
	_ = b.api.Process.Signal(syscall.SIGTERM)
	select {
	case <-b.done:
	case <-time.After(15 * time.Second):
		_ = b.api.Process.Kill()
		<-b.done
	}
}

// admin runs brant-admin and keeps what it printed.
func (b *brant) admin(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, filepath.Join(b.bin, "brant-admin"), args...)
	cmd.Env = append(os.Environ(), "IDP_BRANT_POSTGRES_DSN="+b.dsn)
	out, err := cmd.CombinedOutput()
	if f, ferr := os.OpenFile(b.adminLog(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); ferr == nil {
		_, _ = fmt.Fprintf(f, "brant-admin %s\n%s", args[0], out)
		_ = f.Close()
	}
	if err != nil {
		return fmt.Errorf("brant-admin %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (b *brant) adminLog() string { return filepath.Join(b.out, "brant-admin.log") }

// answer is what the API said and how long it took.
type answer struct {
	status      int
	code        string
	correlation string
	body        map[string]any
	took        time.Duration
}

func (a answer) String() string {
	if a.code == "" {
		return fmt.Sprintf("HTTP %d", a.status)
	}
	return fmt.Sprintf("HTTP %d %s", a.status, a.code)
}

func (b *brant) get(ctx context.Context, token, path string) (answer, error) {
	return b.send(ctx, token, http.MethodGet, path, nil)
}

// post sends a command of context bc under a fresh idempotency key.
func (b *brant) post(ctx context.Context, token, bc, contract, command string, args map[string]any) (answer, error) {
	return b.send(ctx, token, http.MethodPost, "/api/brant/v1/"+bc+"/commands/"+command, map[string]any{"contract": contract, "command": command,
		"idempotency_key": "drill." + strconv.FormatInt(b.keys.Add(1), 10), "args": args})
}

// register sends source.register, the cheapest command that writes something.
func (b *brant) register(ctx context.Context, token, id string) (answer, error) {
	return b.post(ctx, token, "evd", "brant.evd/0.1.0", "source.register", map[string]any{"id": id, "source_kind": "manual_text", "content_text": "演练：" + id})
}

func (b *brant) send(ctx context.Context, token, method, path string, body any) (answer, error) {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return answer{}, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, payload)
	if err != nil {
		return answer{}, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	started := time.Now()
	resp, err := b.hc.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	a := answer{status: resp.StatusCode, correlation: resp.Header.Get("X-Correlation-ID")}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return a, err
	}
	a.took = time.Since(started)
	if json.Unmarshal(raw, &a.body) == nil {
		if a.code, _ = a.body["code"].(string); a.code == "" {
			a.code, _ = a.body["transport_error"].(string)
		}
	}
	return a, nil
}

var reasonAttr = regexp.MustCompile(`reason=("(?:[^"\\]|\\.)*"|\S+)`)

// reason is why the API did not take the token of a request, as its log says: the operator finds it there by the
// correlation ID; the caller is told nothing.
func (b *brant) reason(correlation string) string {
	raw, err := os.ReadFile(b.log)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(raw)) {
		if !strings.Contains(line, "correlation_id="+correlation+" ") {
			continue
		}
		if m := reasonAttr.FindStringSubmatch(line); m != nil {
			said, err := strconv.Unquote(m[1])
			if err != nil {
				said = m[1]
			}
			return strings.TrimPrefix(strings.TrimPrefix(said, "identity: unauthenticated: "), "oidc: ")
		}
	}
	return ""
}

// freePort returns a loopback port nobody listens on right now.
func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
