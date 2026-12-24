package openaicompat

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
)

const secret = "sk-test-not-a-real-key-7f3a"

// The adapter speaks chat completions with tools to an OpenAI-compatible service (decision E-4):
// command names travel as function names with "__" for ".", tool call arguments as JSON strings,
// the bearer key only in the Authorization header; the answer's tool calls come back under the
// command names, with the model ID the service returned, its token usage and the latency.
func TestCompleteSpeaksChatCompletionsWithTools(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s %s", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		}
		if r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("authorization %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Error(err)
		}
		time.Sleep(5 * time.Millisecond)
		_, _ = io.WriteString(w, `{"id":"x","model":"qwen3.8-flash-next-iq3_xxs-served","choices":[{"index":0,"message":{"role":"assistant",
			"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"rfq__save_draft","arguments":"{\"RfqID\":\"rfq.1\"}"}},
			{"id":"call_2","type":"function","function":{"name":"source__register","arguments":{"SourceID":"s.1"}}},
			{"id":"call_3","type":"function","function":{"name":"quote__activate","arguments":"not json"}}]},"finish_reason":"tool_calls"}],
			"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150}}`)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL + "/", Model: "qwen3.8-flash-next-iq3_xxs", APIKey: secret})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Complete(context.Background(), model.Request{MaxOutputTokens: 512, Messages: []model.Message{
		{Role: model.RoleSystem, Content: "rules"},
		{Role: model.RoleUser, Content: "facts"},
		{Role: model.RoleAssistant, ToolCalls: []model.ToolCall{{ID: "c0", Name: "rfq.save_draft", Arguments: json.RawMessage(`{"RfqID":"rfq.0"}`)}}},
		{Role: model.RoleTool, ToolCallID: "c0", Content: `{"ok":true}`},
	}, Tools: []model.Tool{
		{Name: "rfq.save_draft", Description: "save", Parameters: json.RawMessage(`{"type":"object","properties":{"RfqID":{"type":"string"}}}`)},
		{Name: "source.register", Description: "register"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Model != "qwen3.8-flash-next-iq3_xxs-served" || resp.FinishReason != "tool_calls" || resp.Usage != (model.Usage{InputTokens: 120, OutputTokens: 30}) ||
		resp.Latency <= 0 || len(resp.Message.ToolCalls) != 3 {
		t.Fatalf("%+v", resp)
	}
	calls := resp.Message.ToolCalls
	if calls[0].Name != "rfq.save_draft" || string(calls[0].Arguments) != `{"RfqID":"rfq.1"}` ||
		calls[1].Name != "source.register" || string(calls[1].Arguments) != `{"SourceID":"s.1"}` ||
		calls[2].Name != "quote__activate" || string(calls[2].Arguments) != `"not json"` {
		t.Fatalf("calls %+v", calls)
	}
	if got["model"] != "qwen3.8-flash-next-iq3_xxs" || got["max_tokens"] != float64(512) || got["stream"] != false {
		t.Fatalf("request %v", got)
	}
	tools := got["tools"].([]any)
	if fn := tools[0].(map[string]any)["function"].(map[string]any); fn["name"] != "rfq__save_draft" || fn["parameters"] == nil {
		t.Fatalf("tool %v", fn)
	}
	if fn := tools[1].(map[string]any)["function"].(map[string]any); fmt.Sprint(fn["parameters"]) != "map[type:object]" {
		t.Fatalf("tool without parameters %v", fn)
	}
	msgs := got["messages"].([]any)
	asst := msgs[2].(map[string]any)
	call := asst["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if asst["content"] != nil || call["name"] != "rfq__save_draft" || call["arguments"] != `{"RfqID":"rfq.0"}` {
		t.Fatalf("assistant %v", asst)
	}
	if tool := msgs[3].(map[string]any); tool["role"] != "tool" || tool["tool_call_id"] != "c0" || tool["content"] != `{"ok":true}` {
		t.Fatalf("tool message %v", tool)
	}
	for _, s := range []string{c.String(), c.GoString(), fmt.Sprintf("%v %+v %#v", c, c, c)} {
		if strings.Contains(s, secret) {
			t.Fatalf("the key leaks: %s", s)
		}
	}
}

// Without a key no Authorization header is sent; a base URL ending in /v1 keeps its path; the
// service's missing model and finish reason are filled in.
func TestCompleteWithoutKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.URL.Path != "/api/v1/chat/completions" {
			t.Errorf("%q %s", r.Header.Get("Authorization"), r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL + "/api/v1", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Complete(context.Background(), model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: "x"}}})
	if err != nil || resp.Model != "m" || resp.FinishReason != "stop" || resp.Message.Content != "done" || resp.Usage != (model.Usage{}) {
		t.Fatalf("%+v %v", resp, err)
	}
}

// Failures map to the port's errors (BC-AT26: an unavailable model is retried within the budget,
// then the task pauses): connection refused, timeouts, 408/429/5xx and broken answers are
// model.ErrUnavailable; refused credentials ErrAuthentication (also unavailable); other 4xx
// model.ErrInvalidRequest. No error carries the key or the service's message text.
func TestFailuresMapToThePortsErrors(t *testing.T) {
	status, body := 0, ""
	var held atomic.Bool // the service has a request it does not answer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == -1 {
			_, _ = io.Copy(io.Discard, r.Body)
			held.Store(true)
			<-r.Context().Done()
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	req := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: "x"}}}
	// incomplete: the request was sent and the answer was not read whole, so the service may have
	// done the work (model.ErrIncompleteAnswer; the ledger records the outcome as unknown and charges
	// by assumption). Every other failure here is the service saying it did not serve the request —
	// an error status — or the client's timeout, which is unknown for its own cause.
	cases := []struct {
		status            int
		body              string
		want              []error
		http              int
		typ, code, transp string
		incomplete        bool
	}{
		{401, `{"error":{"message":"missing or wrong API key ` + secret + `","type":"authentication_error"}}`, []error{ErrAuthentication, model.ErrUnavailable}, 401, "authentication_error", "", "", false},
		{403, `{}`, []error{ErrAuthentication, model.ErrUnavailable}, 403, "", "", "", false},
		{429, `{"error":{"type":"rate_limit","code":429,"message":"` + secret + `"}}`, []error{model.ErrUnavailable}, 429, "rate_limit", "429", "", false},
		{503, ``, []error{model.ErrUnavailable}, 503, "", "", "", false},
		{500, `{"error":{"message":"` + secret + `","type":"server_error","code":"internal"}}`, []error{model.ErrUnavailable}, 500, "server_error", "internal", "", false},
		{408, ``, []error{model.ErrUnavailable}, 408, "", "", "", false},
		{400, `{"error":{"message":"bad ` + secret + `","type":"invalid_request_error"}}`, []error{model.ErrInvalidRequest}, 400, "invalid_request_error", "", "", false},
		{404, `{"error":{"message":"` + secret + `","type":"not_found_error","code":"model_not_found"}}`, []error{model.ErrInvalidRequest}, 404, "not_found_error", "model_not_found", "", false},
		{409, `{"error":{"message":"` + secret + `","type":"conflict","code":"conflict"}}`, []error{model.ErrInvalidRequest}, 409, "conflict", "conflict", "", false},
		{422, `{"error":{"message":"` + secret + `","type":"unprocessable","code":422}}`, []error{model.ErrInvalidRequest}, 422, "unprocessable", "422", "", false},
		{200, `{"choices":[]}`, []error{ErrMalformed, model.ErrUnavailable}, 200, "", "", "", true},
		{200, `not json`, []error{ErrMalformed, model.ErrUnavailable}, 200, "", "", "", true},
		{200, `{"choices":[{"message":{"role":"assistant","content":"` + strings.Repeat("x", 2048) + `"}}]}`, []error{ErrMalformed}, 200, "", "", "", true},
		// An error status with an answer longer than the client reads is still an error status.
		{500, `{"error":{"type":"server_error","message":"` + strings.Repeat("x", 2048) + `"}}`, []error{model.ErrUnavailable}, 500, "", "", "", false},
		// Held without an answer until the client's timeout.
		{-1, ``, []error{model.ErrUnavailable, context.DeadlineExceeded}, 0, "", "", model.TransportTimeout, false},
	}
	client := func(timeout time.Duration) *Client {
		c, err := New(Config{BaseURL: srv.URL, Model: "m", APIKey: secret, Timeout: timeout, MaxResponseBytes: 1024})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// An answer ends by what the service does: the client's timeout leaves a busy machine all the time it may need.
	c := client(30 * time.Second)
	for _, tc := range cases {
		status, body = tc.status, tc.body
		var err error
		if tc.status != -1 {
			_, err = c.Complete(context.Background(), req)
		}
		// A timeout that passes before the service has the request, on a busy machine, is the end of another call than
		// this one: the client asks again with twice the time.
		for timeout := 100 * time.Millisecond; tc.status == -1 && !held.Load(); timeout *= 2 {
			if timeout > time.Minute {
				t.Fatalf("the service never had the request it was to hold: %v", err)
			}
			_, err = client(timeout).Complete(context.Background(), req)
		}
		for _, w := range tc.want {
			if !errors.Is(err, w) {
				t.Errorf("status %d: %v is not %v", tc.status, err, w)
			}
		}
		if err != nil && (strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "missing or wrong")) {
			t.Errorf("status %d: the error carries the service's text: %v", tc.status, err)
		}
		facts, ok := model.FactsOf(err)
		if !ok || facts.Status != tc.http || facts.Type != tc.typ || facts.Code != tc.code || facts.Transport != tc.transp ||
			strings.Contains(facts.Type, secret) || strings.Contains(facts.Code, secret) {
			t.Errorf("status %d: facts %+v ok=%v", tc.status, facts, ok)
		}
		if got := errors.Is(err, model.ErrIncompleteAnswer); got != tc.incomplete {
			t.Errorf("status %d (%.20s): an incomplete answer %t, want %t: %v", tc.status, tc.body, got, tc.incomplete, err)
		}
		// Every one of these requests reached the service.
		if errors.Is(err, model.ErrNotSent) {
			t.Errorf("status %d (%.20s): reported as not sent: %v", tc.status, tc.body, err)
		}
	}
	// Nobody listening.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	down, err := New(Config{BaseURL: "http://" + addr, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = down.Complete(context.Background(), req); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("connection refused: %v", err)
	}
	if facts, ok := model.FactsOf(err); !ok || facts.Status != 0 || facts.Transport != model.TransportRefused || facts.Type != "" ||
		strings.Contains(err.Error(), "chat/completions") || strings.Contains(err.Error(), secret) {
		t.Fatalf("connection refused facts %+v ok=%v err=%v", facts, ok, err)
	}
	if errors.Is(err, model.ErrIncompleteAnswer) || !errors.Is(err, model.ErrNotSent) {
		t.Fatalf("nothing was sent to a refused connection: %v", err)
	}
	// An invalid request is refused before anything is sent.
	if _, err = c.Complete(context.Background(), model.Request{}); !errors.Is(err, model.ErrInvalidRequest) {
		t.Fatalf("empty request: %v", err)
	}
	// A cancelled caller is not an unavailable model's fault but is reported as unavailable with the
	// context's error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = c.Complete(ctx, req); !errors.Is(err, context.Canceled) || errors.Is(err, model.ErrIncompleteAnswer) ||
		!errors.Is(err, model.ErrNotSent) {
		t.Fatalf("cancelled: %v", err)
	}
}

// Owner decision 2026-12-10: a request that was sent and whose answer was not read whole may have
// been served, and charged; the port says so (model.ErrIncompleteAnswer) instead of reporting an
// unavailable model that cost nothing. What separates the cases is whether the whole request was
// written and what, if anything, the service said:
//
//   - the service closes the connection after reading the request, without a word;
//   - a 200 answer breaks off in its body;
//   - the caller gives up after the request was written (not the client's timeout);
//
// are incomplete answers. A 200 whose body stalls until the client's timeout is a timeout, a 500
// whose body breaks off is an error status, and neither is an incomplete answer.
func TestARequestSentAndNotAnsweredWholeIsAnIncompleteAnswer(t *testing.T) {
	// The first segment of the base URL's path says what the service does with the request.
	received := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		_, _ = io.Copy(io.Discard, r.Body)
		hang := func() {
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = c.Close()
			}
		}
		switch mode {
		case "closed-without-an-answer":
			hang()
		case "200-cut-mid-body", "500-cut-mid-body":
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(map[string]int{"200-cut-mid-body": http.StatusOK, "500-cut-mid-body": http.StatusInternalServerError}[mode])
			_, _ = io.WriteString(w, `{"choices":[`)
			w.(http.Flusher).Flush()
			hang()
		case "200-then-stalled":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "caller-gives-up":
			received <- struct{}{}
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	client := func(mode string, timeout time.Duration) *Client {
		c, err := New(Config{BaseURL: srv.URL + "/" + mode, Model: "m", Timeout: timeout})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	req := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: "x"}}}
	ends := func(mode string, err error, incomplete, deadline bool) {
		t.Helper()
		if !errors.Is(err, model.ErrUnavailable) || errors.Is(err, model.ErrIncompleteAnswer) != incomplete ||
			errors.Is(err, context.DeadlineExceeded) != deadline {
			t.Errorf("%s: %v (incomplete %t, deadline %t)", mode, err, errors.Is(err, model.ErrIncompleteAnswer), errors.Is(err, context.DeadlineExceeded))
		}
		if strings.Contains(fmt.Sprint(err), "chat/completions") {
			t.Errorf("%s: the error names the endpoint: %v", mode, err)
		}
	}
	// These end by what the service does: the client's timeout leaves a busy machine all the time it may need.
	for mode, incomplete := range map[string]bool{"closed-without-an-answer": true, "200-cut-mid-body": true, "500-cut-mid-body": false} {
		_, err := client(mode, 30*time.Second).Complete(context.Background(), req)
		ends(mode, err, incomplete, false)
	}
	// The stalled body ends by the client's timeout. A timeout that passes before the client reads that body, on a busy
	// machine, is the end of another call than this one: the client asks again with twice the time.
	var stalled error
	for timeout := 150 * time.Millisecond; !strings.Contains(fmt.Sprint(stalled), "reading the answer"); timeout *= 2 {
		if timeout > time.Minute {
			t.Fatalf("200-then-stalled: the client never read the body: %v", stalled)
		}
		_, stalled = client("200-then-stalled", timeout).Complete(context.Background(), req)
	}
	ends("200-then-stalled", stalled, false, true)
	// The caller's context ends while the service holds the request it received: the request was
	// sent, so the outcome is not known. (The runner's stop is such a caller; it records the call
	// as cut by the stop.)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-received
		cancel()
	}()
	if _, err := client("caller-gives-up", 30*time.Second).Complete(ctx, req); !errors.Is(err, context.Canceled) || !errors.Is(err, model.ErrIncompleteAnswer) ||
		errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the caller gave up after the request was sent: %v", err)
	}
}

func TestConfigIsChecked(t *testing.T) {
	for _, cfg := range []Config{
		{BaseURL: "", Model: "m"},
		{BaseURL: "ftp://host", Model: "m"},
		{BaseURL: "http://", Model: "m"},
		{BaseURL: "http://host?x=1", Model: "m"},
		{BaseURL: "http://user:pw@host", Model: "m"},
		{BaseURL: "http://host", Model: ""},
		{BaseURL: "http://host", Model: "m", APIKey: "a\nb"},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%+v accepted", cfg)
		}
	}
	if WireName("cost_scenario.save_draft") != "cost_scenario__save_draft" || WireName("quote.response.record") != "quote__response__record" {
		t.Fatal(WireName("quote.response.record"))
	}
}

// A failure with no HTTP answer is one fixed transport word. A deadline wins over a reset wrapped
// under it; the four words are the only ones.
func TestTransportWord(t *testing.T) {
	ctx := context.Background()
	if got := transportWord(&net.OpError{Err: syscall.ECONNREFUSED}, ctx); got != model.TransportRefused {
		t.Fatalf("refused %q", got)
	}
	if got := transportWord(&net.OpError{Err: syscall.ECONNRESET}, ctx); got != model.TransportReset {
		t.Fatalf("reset %q", got)
	}
	if got := transportWord(errors.New("no such host"), ctx); got != model.TransportOther {
		t.Fatalf("other %q", got)
	}
	dctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	reset := &net.OpError{Err: syscall.ECONNRESET}
	if got := transportWord(reset, dctx); got != model.TransportTimeout {
		t.Fatalf("a deadline is a timeout, got %q", got)
	}
}

// scriptedConn is a connection whose writes the test decides: write, when set, replaces the
// connection's own; a write that blocks returns when the connection is closed.
type scriptedConn struct {
	net.Conn
	write  func(c *scriptedConn, b []byte) (int, error)
	once   sync.Once
	closed chan struct{}
}

func (c *scriptedConn) Write(b []byte) (int, error) {
	if c.write != nil {
		return c.write(c, b)
	}
	return c.Conn.Write(b)
}

func (c *scriptedConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// A call whose request certainly did not reach the service says so (model.ErrNotSent), however it
// ended, and the ledger then charges nothing for it (owner decision 2026-12-10, point 4: not sent,
// class kept, cost zero). A timeout or a cancellation alone does not say whether anything was sent:
// what does is whether the try obtained a connection, whether a write failed, and whether one byte
// was written to the connection.
//
//   - no connection: the dial times out (the transport's own timeout), the TLS handshake times
//     out, the dial hangs until the client's timeout, or the caller gives up during the dial;
//   - a connection and a failed write: the first write fails, or a later one after part of a large
//     request went out — a request that is not whole cannot be served;
//   - a connection and not one byte written, when the client's timeout comes or the caller gives up.
//
// Against that: once the request was written, a timeout is a timeout of a request that was sent.
func TestACallThatWasNotSentSaysSo(t *testing.T) {
	answered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-answered:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(answered)
	addr := srv.Listener.Addr().String()
	// A listener that takes connections and says nothing: a TLS handshake against it never ends.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
		}
	}()

	dialTo := func(write func(c *scriptedConn, b []byte) (int, error)) func(context.Context, string, string) (net.Conn, error) {
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &scriptedConn{Conn: conn, write: write, closed: make(chan struct{})}, nil
		}
	}
	hang := func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	brokenPipe := &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}
	var passed atomic.Int64
	writing := make(chan struct{}, 4)
	blocked := func(c *scriptedConn, _ []byte) (int, error) {
		writing <- struct{}{}
		<-c.closed
		return 0, net.ErrClosed
	}
	small := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: "x"}}}
	large := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: strings.Repeat("x", 256<<10)}}}

	for _, tc := range []struct {
		name      string
		base      string
		transport *http.Transport
		timeout   time.Duration
		req       model.Request
		cancel    bool // the caller gives up once the call is under way
		sent      bool
		deadline  bool
		transp    string
	}{
		{name: "the dial times out", transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			time.Sleep(20 * time.Millisecond)
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}
		}}, timeout: 5 * time.Second, req: small, deadline: true, transp: model.TransportTimeout},
		{name: "the TLS handshake times out", base: "https://" + silent.Addr().String(),
			transport: &http.Transport{TLSHandshakeTimeout: 100 * time.Millisecond}, timeout: 5 * time.Second, req: small, deadline: true,
			transp: model.TransportTimeout},
		{name: "the dial hangs until the client's timeout", transport: &http.Transport{DialContext: hang}, timeout: 100 * time.Millisecond,
			req: small, deadline: true, transp: model.TransportTimeout},
		{name: "the caller gives up during the dial", transport: &http.Transport{DialContext: hang}, timeout: 5 * time.Second, req: small,
			cancel: true, transp: model.TransportOther},
		{name: "the first write fails", transport: &http.Transport{DialContext: dialTo(func(*scriptedConn, []byte) (int, error) {
			return 0, brokenPipe
		})}, timeout: 5 * time.Second, req: small, transp: model.TransportOther},
		{name: "a write fails after part of the request went out", transport: &http.Transport{DialContext: dialTo(func(c *scriptedConn, b []byte) (int, error) {
			if passed.Add(int64(len(b))) > 16<<10 {
				return 0, brokenPipe
			}
			return c.Conn.Write(b)
		})}, timeout: 5 * time.Second, req: large, transp: model.TransportOther},
		{name: "nothing written when the client's timeout comes", transport: &http.Transport{DialContext: dialTo(blocked)},
			timeout: 100 * time.Millisecond, req: small, deadline: true, transp: model.TransportTimeout},
		{name: "nothing written when the caller gives up", transport: &http.Transport{DialContext: dialTo(blocked)}, timeout: 5 * time.Second,
			req: small, cancel: true, transp: model.TransportOther},
		// The request went out and the service holds it: the timeout is of a request that was sent.
		{name: "written, then the client's timeout", transport: &http.Transport{DialContext: dialTo(nil)}, timeout: 100 * time.Millisecond,
			req: small, sent: true, deadline: true, transp: model.TransportTimeout},
		{name: "a large request written, then the client's timeout", transport: &http.Transport{DialContext: dialTo(nil)},
			timeout: 300 * time.Millisecond, req: large, sent: true, deadline: true, transp: model.TransportTimeout},
	} {
		base := tc.base
		if base == "" {
			base = srv.URL
		}
		c, err := New(Config{BaseURL: base, Model: "m", Timeout: tc.timeout, HTTPClient: &http.Client{Transport: tc.transport}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		if tc.cancel {
			go func() {
				select {
				case <-writing:
				case <-time.After(50 * time.Millisecond):
				}
				cancel()
			}()
		}
		_, err = c.Complete(ctx, tc.req)
		cancel()
		facts, _ := model.FactsOf(err)
		if !errors.Is(err, model.ErrUnavailable) || errors.Is(err, model.ErrNotSent) == tc.sent || errors.Is(err, model.ErrIncompleteAnswer) ||
			errors.Is(err, context.DeadlineExceeded) != tc.deadline || errors.Is(err, context.Canceled) != tc.cancel ||
			facts.Status != 0 || facts.Transport != tc.transp {
			t.Errorf("%s: %v (not sent %t, deadline %t, cancelled %t, facts %+v)", tc.name, err, errors.Is(err, model.ErrNotSent),
				errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), facts)
		}
		tc.transport.CloseIdleConnections()
	}
}

// A connection kept alive from an earlier call and dead by now, whose replacement cannot be
// dialled: the transport tries the request again by itself, and what the first try did is not what
// the call reports — nothing reached the service, on either connection. Over a connection the
// client counts (plain HTTP through the transport's dialler) and over one it does not (the
// transport's own TLS dialler), where only the new try's missing connection says so.
func TestADeadKeptAliveConnectionIsNotARequestSent(t *testing.T) {
	const answer = `{"model":"m","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	})
	req := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: "x"}}}
	for _, secure := range []bool{false, true} {
		srv := httptest.NewUnstartedServer(handler)
		if secure {
			srv.StartTLS()
		} else {
			srv.Start()
		}
		addr := srv.Listener.Addr().String()
		var dials atomic.Int64
		var dead atomic.Bool
		// dial gives the first connection, which stops taking writes once dead, and refuses every later one.
		dial := func(ctx context.Context, network string) (net.Conn, error) {
			if dials.Add(1) > 1 {
				return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
			}
			var conn net.Conn
			var err error
			if secure {
				conn, err = (&tls.Dialer{Config: srv.Client().Transport.(*http.Transport).TLSClientConfig}).DialContext(ctx, network, addr)
			} else {
				conn, err = (&net.Dialer{}).DialContext(ctx, network, addr)
			}
			if err != nil {
				return nil, err
			}
			return &scriptedConn{Conn: conn, closed: make(chan struct{}), write: func(c *scriptedConn, b []byte) (int, error) {
				if dead.Load() {
					return 0, &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}
				}
				return c.Conn.Write(b)
			}}, nil
		}
		transport := &http.Transport{}
		if secure {
			transport.DialTLSContext = func(ctx context.Context, network, _ string) (net.Conn, error) { return dial(ctx, network) }
		} else {
			transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) { return dial(ctx, network) }
		}
		c, err := New(Config{BaseURL: srv.URL, Model: "m", Timeout: 5 * time.Second, HTTPClient: &http.Client{Transport: transport}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.Complete(context.Background(), req); err != nil {
			t.Fatalf("secure %t: the first call: %v", secure, err)
		}
		dead.Store(true)
		_, err = c.Complete(context.Background(), req)
		if facts, _ := model.FactsOf(err); !errors.Is(err, model.ErrNotSent) || errors.Is(err, model.ErrIncompleteAnswer) || dials.Load() != 2 ||
			facts.Transport != model.TransportRefused {
			t.Errorf("secure %t: the second call: %v (dials %d, facts %+v)", secure, err, dials.Load(), facts)
		}
		srv.Close()
	}
}

// A status that is not a success is the answer, and keeps its class whatever becomes of its body:
// a redirect is not followed (the request is not sent again to a place the configuration does not
// name — a host that refuses, a login page that answers 200), and an error status whose body
// stalls until the client's timeout is that status, not a timeout of unknown outcome. A success
// that is not 200 carries no chat completion, whatever its body: the request may have been served
// (model.ErrNotAnAnswer, an unknown outcome), and since the same request would get the same answer
// it is not an unavailable model and is not retried.
func TestAStatusKeepsItsClassWhateverBecomesOfItsBody(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refusing := "http://" + l.Addr().String()
	_ = l.Close()
	var followed atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		_, _ = io.Copy(io.Discard, r.Body)
		switch mode {
		case "login":
			followed.Add(1)
			_, _ = io.WriteString(w, "<html>sign in</html>")
		case "to-a-refusing-host":
			w.Header().Set("Location", refusing+"/"+rest)
			w.WriteHeader(http.StatusTemporaryRedirect)
		case "to-a-login-page":
			w.Header().Set("Location", "/login")
			w.WriteHeader(http.StatusFound)
		case "429-then-stalled", "400-then-stalled":
			w.WriteHeader(map[string]int{"429-then-stalled": http.StatusTooManyRequests, "400-then-stalled": http.StatusBadRequest}[mode])
			_, _ = io.WriteString(w, `{"error":{"type":"rate_`)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "204":
			w.WriteHeader(http.StatusNoContent)
		case "201":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"model":"m","choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
		}
	}))
	defer srv.Close()
	req := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: "x"}}}
	for _, tc := range []struct {
		mode       string
		status     int
		want       error
		incomplete bool
		retried    bool // an unavailable model: the runner asks again
	}{
		{"to-a-refusing-host", http.StatusTemporaryRedirect, model.ErrInvalidRequest, false, false},
		{"to-a-login-page", http.StatusFound, model.ErrInvalidRequest, false, false},
		{"429-then-stalled", http.StatusTooManyRequests, model.ErrUnavailable, false, true},
		{"400-then-stalled", http.StatusBadRequest, model.ErrInvalidRequest, false, false},
		{"204", http.StatusNoContent, model.ErrNotAnAnswer, false, false},
		{"201", http.StatusCreated, model.ErrNotAnAnswer, false, false},
	} {
		ask := func(timeout time.Duration) (model.CallFacts, error) {
			c, err := New(Config{BaseURL: srv.URL + "/" + tc.mode, Model: "m", Timeout: timeout})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Complete(context.Background(), req)
			facts, _ := model.FactsOf(err)
			return facts, err
		}
		// The two that stall end by the client's timeout, which a busy machine may spend before the status arrives: then the
		// client asks again with twice the time. The others end by what the service does.
		timeout := 30 * time.Second
		if strings.HasSuffix(tc.mode, "-then-stalled") {
			timeout = 150 * time.Millisecond
		}
		facts, err := ask(timeout)
		for facts.Status == 0 && timeout < time.Minute {
			timeout *= 2
			facts, err = ask(timeout)
		}
		if !errors.Is(err, tc.want) || errors.Is(err, model.ErrIncompleteAnswer) != tc.incomplete || errors.Is(err, model.ErrNotSent) ||
			errors.Is(err, context.DeadlineExceeded) || facts.Status != tc.status || facts.Transport != "" ||
			errors.Is(err, model.ErrUnavailable) != tc.retried {
			t.Errorf("%s: %v (incomplete %t, retried %t, facts %+v)", tc.mode, err, errors.Is(err, model.ErrIncompleteAnswer),
				errors.Is(err, model.ErrUnavailable), facts)
		}
	}
	if followed.Load() != 0 {
		t.Fatalf("a redirect was followed %d times", followed.Load())
	}
}

// roundTripper is a transport of the caller's own.
type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// On HTTP/2 a failed write does not say the request was not sent: the client goes on writing after
// the request went out (here a ping, when the connection has been silent), and one such write
// failing ends the request with that error — a request the service has read whole and is working
// on. It may have been served: an incomplete answer, charged, not "not sent". What does say an
// HTTP/2 request was not sent is the transport reporting that writing it failed, or not one byte
// leaving on the connection. Against a real HTTP/2 server.
func TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent(t *testing.T) {
	type seen struct {
		proto int
		body  int64
	}
	received := make(chan seen, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The handler starts on the request's headers. A body cut off by the broken connection ends with
		// an error: that request was not read whole.
		n, err := io.Copy(io.Discard, r.Body)
		if err == nil {
			received <- seen{r.ProtoMajor, n}
		}
		<-r.Context().Done()
	}))
	srv.EnableHTTP2 = true
	// The service pings a connection that has been silent, and the client answers: a write of the
	// client's after its request went out.
	srv.Config.HTTP2 = &http.HTTP2Config{SendPingTimeout: 50 * time.Millisecond, PingTimeout: 5 * time.Second}
	srv.StartTLS()
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	large := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: strings.Repeat("x", 256<<10)}}}
	brokenPipe := &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}

	// client is a client of the server whose connection fails every write once fail says so.
	client := func(fail func(written int64) bool) *Client {
		transport := srv.Client().Transport.(*http.Transport).Clone()
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			var written atomic.Int64
			return &scriptedConn{Conn: conn, closed: make(chan struct{}), write: func(c *scriptedConn, b []byte) (int, error) {
				if fail(written.Load()) {
					return 0, brokenPipe
				}
				n, err := c.Conn.Write(b)
				written.Add(int64(n))
				return n, err
			}}, nil
		}
		c, err := New(Config{BaseURL: srv.URL, Model: "m", Timeout: 5 * time.Second, HTTPClient: &http.Client{Transport: transport}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// The service has the whole request; then the connection takes no more writes, and the client's
	// next write — its answer to the service's ping — fails with a write error, which is what the
	// request ends with.
	var dead atomic.Bool
	c := client(func(int64) bool { return dead.Load() })
	done := make(chan error, 1)
	go func() {
		_, err := c.Complete(context.Background(), large)
		done <- err
	}()
	got := <-received
	dead.Store(true)
	err := <-done
	var op *net.OpError
	if got.proto != 2 || got.body < 256<<10 || !errors.Is(err, model.ErrIncompleteAnswer) || errors.Is(err, model.ErrNotSent) ||
		errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HTTP/%d, %d body bytes read by the service: %v", got.proto, got.body, err)
	}
	if !errors.As(err, &op) || op.Op != "write" {
		t.Fatalf("the request did not end with the failed write this test is about: %v", err)
	}

	// The connection stops taking writes while the request's body is leaving: the transport says the
	// request was not written, and the service never has it whole.
	var connected atomic.Bool
	c = client(func(written int64) bool { return connected.Load() && written > 32<<10 })
	// The test's own trace arms the failure when the try gets the connection. The transport calls it
	// on its way to writing the request, so the failure is armed before the request's first byte
	// leaves and falls inside the body: more than 32 KiB written, of a request of 256 KiB.
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	_, err = c.Complete(ctx, large)
	select {
	case got = <-received:
		t.Fatalf("the service read a request whose writing failed: HTTP/%d, %d bytes", got.proto, got.body)
	default:
	}
	if !errors.Is(err, model.ErrNotSent) || errors.Is(err, model.ErrIncompleteAnswer) {
		t.Fatalf("the request's own write failed: %v", err)
	}
}

// A transport of the caller's own may report nothing of what it did with a request. Its silence is
// not evidence that the request was not sent — the port's contract is that a port which cannot tell
// is charged — so a failure through it may have been sent, whatever it is. A transport that passes
// the request on to an *http.Transport reports through it, and is believed. (The client's own
// transport reports every try: with it, no try reported means the call ended before one began.)
func TestATransportThatReportsNothingIsNotBelievedToHaveSentNothing(t *testing.T) {
	req := model.Request{Messages: []model.Message{{Role: model.RoleUser, Content: "x"}}}
	silent := func(err error) *Client {
		c, newErr := New(Config{BaseURL: "http://model.invalid", Model: "m", Timeout: 5 * time.Second,
			HTTPClient: &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) { return nil, err })}})
		if newErr != nil {
			t.Fatal(newErr)
		}
		return c
	}
	_, err := silent(errors.New("the gateway's client failed")).Complete(context.Background(), req)
	if !errors.Is(err, model.ErrIncompleteAnswer) || errors.Is(err, model.ErrNotSent) {
		t.Fatalf("a failure of a silent transport: %v", err)
	}
	_, err = silent(&net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}).Complete(context.Background(), req)
	if !errors.Is(err, model.ErrIncompleteAnswer) || errors.Is(err, model.ErrNotSent) {
		t.Fatalf("a failed write a silent transport reports: %v", err)
	}
	_, err = silent(&net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}).Complete(context.Background(), req)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, model.ErrNotSent) || errors.Is(err, model.ErrIncompleteAnswer) {
		t.Fatalf("a timeout a silent transport reports: %v", err)
	}

	// A wrapper around a real transport: the request's trace travels with its context, the inner
	// transport reports the try, and a connection that was refused is a request not sent.
	l, lerr := net.Listen("tcp", "127.0.0.1:0")
	if lerr != nil {
		t.Fatal(lerr)
	}
	refusing := "http://" + l.Addr().String()
	_ = l.Close()
	inner := &http.Transport{}
	defer inner.CloseIdleConnections()
	wrapped, newErr := New(Config{BaseURL: refusing, Model: "m", Timeout: 5 * time.Second,
		HTTPClient: &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) { return inner.RoundTrip(r) })}})
	if newErr != nil {
		t.Fatal(newErr)
	}
	if _, err = wrapped.Complete(context.Background(), req); !errors.Is(err, model.ErrNotSent) {
		t.Fatalf("a refused connection through a wrapping transport: %v", err)
	}
}

// OpenAI's own service refuses max_tokens for its models since gpt-5 and is told to keep no copy; every
// other service gets the request it always got, without either field.
func TestTheOutputLimitAndStoreGoAsTheServiceTakesThem(t *testing.T) {
	for _, openAI := range []bool{false, true} {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Error(err)
			}
			_, _ = io.WriteString(w, `{"model":"m","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		}))
		c, err := New(Config{BaseURL: srv.URL, Model: "m", OpenAI: openAI})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Complete(context.Background(), model.Request{MaxOutputTokens: 512, Messages: []model.Message{{Role: model.RoleUser, Content: "facts"}}})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		_, old := got["max_tokens"]
		_, limit := got["max_completion_tokens"]
		store, stored := got["store"]
		if openAI && (old || got["max_completion_tokens"] != float64(512) || store != false) {
			t.Errorf("OpenAI's own service got %v", got)
		}
		if !openAI && (got["max_tokens"] != float64(512) || limit || stored) {
			t.Errorf("another service got %v", got)
		}
	}
}
