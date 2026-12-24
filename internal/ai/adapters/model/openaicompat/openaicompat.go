// Package openaicompat is the model.Port of an OpenAI-compatible chat completions service over plain
// net/http (owner decisions E-3/E-4 of 2026-11-12: the local Strata service at
// http://127.0.0.1:8080, model qwen3.8-flash-next-iq3_xxs, cost 0; no new dependency; the scripted
// model stays the default and the only one in CI). It sends the conversation and the offered tools
// (POST <base>/v1/chat/completions, "tools" of type function) and returns the assistant's text and
// tool calls, the model ID the service returned, the token usage it reported and the latency.
//
// The service may require a bearer key: Config.APIKey, which the caller reads from the
// environment. The key is never written to a log, an error or a String form; it lives only in the
// Authorization header of the requests.
//
// Function names of the chat completions contract allow [a-zA-Z0-9_-]; a command name's dots are
// sent as "__" and mapped back through the request's own tool list, so a name the model invents is
// returned as the model wrote it and refused by the gateway.
package openaicompat

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
)

// Defaults of a Config.
const (
	DefaultTimeout          = 120 * time.Second
	DefaultMaxResponseBytes = 8 << 20
	// KeyEnv is the environment variable brant-worker reads the optional bearer key from.
	KeyEnv = "IDP_BRANT_MODEL_API_KEY"
)

// Config configures a Client.
type Config struct {
	// BaseURL is the service, such as http://127.0.0.1:8080 or https://host/v1; the path
	// /v1/chat/completions is appended (/chat/completions when it already ends in /v1).
	BaseURL string
	// Model is the model the requests ask for; the answer names the model that served it.
	Model string
	// APIKey, when set, is sent as a bearer token. Never logged.
	APIKey string
	// OpenAI says that the service is OpenAI's own: the output limit goes as max_completion_tokens (its
	// models since gpt-5 refuse max_tokens) and every request carries store=false, so the service keeps
	// no copy of the conversation for its dashboard. Other services get neither name.
	OpenAI bool
	// Timeout bounds one call, connection and answer included (DefaultTimeout when zero).
	Timeout time.Duration
	// MaxResponseBytes bounds the answer read (DefaultMaxResponseBytes when zero).
	MaxResponseBytes int64
	// HTTPClient, when set, sends the requests (its own Timeout applies too). The client is copied:
	// it follows no redirect (a 3xx is answered as the status it is), and an *http.Transport of
	// it is cloned to dial through its DialContext with the bytes each connection writes counted
	// (attempt).
	HTTPClient *http.Client
}

// Client is the port of one service and model.
type Client struct {
	endpoint string
	model    string
	key      string
	timeout  time.Duration
	limit    int64
	openAI   bool
	http     *http.Client
	// traced: the client's transport is an *http.Transport, which reports every try of a request
	// (attempt). A RoundTripper of the caller's may report nothing.
	traced bool
}

var _ model.Port = (*Client)(nil)

// New checks cfg and returns its client. The base URL must be http or https with a host.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("openaicompat: the base URL is an http or https URL with a host and nothing after its path")
	}
	if strings.TrimSpace(cfg.Model) == "" || len(cfg.Model) > 200 {
		return nil, errors.New("openaicompat: a model is required")
	}
	if strings.ContainsAny(cfg.APIKey, "\r\n") {
		return nil, errors.New("openaicompat: the API key is not a header value")
	}
	path := "/v1/chat/completions"
	if strings.HasSuffix(u.Path, "/v1") {
		path = "/chat/completions"
	}
	c := &Client{endpoint: u.String() + path, model: cfg.Model, key: cfg.APIKey, timeout: cfg.Timeout, limit: cfg.MaxResponseBytes,
		openAI: cfg.OpenAI, http: cfg.HTTPClient}
	if c.timeout <= 0 {
		c.timeout = DefaultTimeout
	}
	if c.limit <= 0 {
		c.limit = DefaultMaxResponseBytes
	}
	client := http.Client{}
	if cfg.HTTPClient != nil {
		client = *cfg.HTTPClient
	}
	switch t := client.Transport.(type) {
	case nil:
		if d, ok := http.DefaultTransport.(*http.Transport); ok {
			client.Transport, c.traced = counting(d), true
		}
	case *http.Transport:
		client.Transport, c.traced = counting(t), true
	}
	// A redirect is not followed: the request would be sent again, to a place the configuration
	// does not name. The 3xx is the answer, and statusError gives it its class.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.http = &client
	return c, nil
}

// countingConn counts the bytes written to a connection, so a call can tell whether anything of
// its request left the process, and notes whether the connection speaks HTTP/2 in the clear (it
// then begins with the protocol's preface).
type countingConn struct {
	net.Conn
	written atomic.Int64
	h2      atomic.Bool
}

const http2Preface = "PRI * HTTP/2.0"

func (c *countingConn) Write(b []byte) (int, error) {
	if c.written.Load() == 0 && bytes.HasPrefix(b, []byte(http2Preface)) {
		c.h2.Store(true)
	}
	n, err := c.Conn.Write(b)
	c.written.Add(int64(n))
	return n, err
}

// counting returns a copy of t whose connections are countingConns.
func counting(t *http.Transport) *http.Transport {
	t = t.Clone()
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &countingConn{Conn: conn}, nil
	}
	return t
}

// The protocol a try's connection speaks, as far as the client knows it.
const (
	protoUnknown = iota
	protoHTTP1
	protoHTTP2
)

// attempt follows one call through the transport, to answer one question when the call fails
// without an HTTP answer: did the request reach the service, or may it have?
//
// The transport may try more than once inside one Do (a kept-alive connection that turns out
// dead is replaced), and each try begins with GetConn: what an earlier try did is forgotten there.
// GotConn is the connection the try writes on, dialled and, for https, past its handshake.
//
// sent is false — the request certainly did not go out whole — only on evidence:
//
//   - the last try obtained no connection: the dial or the handshake failed, timed out, or the
//     call ended during it;
//   - not one byte was written to the connection since the try got it (a connection the client
//     dialled and counts);
//   - on HTTP/1, the failure is a failed write. There the client writes the request and nothing
//     after it, so a failed write is the request's;
//   - on HTTP/2, the transport reported that writing the request failed (WroteRequest with an
//     error). A failed write as such says nothing there: the client goes on writing after the
//     request went out — it answers pings and settings and updates windows — and one such write
//     failing ends every request on the connection with that error, also one the service has read
//     whole and is working on.
//
// Otherwise it is true, which says "may have": that errs toward a charge wherever a client cannot
// tell — a request still leaving when the timeout came; bytes the kernel took for a peer that was
// already gone; a failed write on a connection whose protocol the client does not know (a
// caller's own DialTLSContext); a connection it does not count, where a connection obtained
// counts as sent. And when no try was reported at all, it depends on who would have reported it:
// the client's own *http.Transport reports every try, so none means the call ended before one
// began — not sent; a RoundTripper of the caller's may simply not pass the request's trace on, so
// its silence says nothing and every failure is taken as "may have": a port that cannot tell is
// charged (model.ErrNotSent).
//
// The transport's WroteRequest event is not evidence that an HTTP/1 request was sent: for a
// request smaller than the transport's write buffer it fires, without an error, before the first
// byte is written. On HTTP/2 it fires after the request was written out.
type attempt struct {
	mu        sync.Mutex
	traced    bool // the transport is one that reports every try
	seen      bool // the transport reported a try
	connected bool
	conn      *countingConn
	start     int64
	proto     int
	writeErr  bool // WroteRequest reported an error in this try
}

func (a *attempt) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		GetConn: func(string) {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.seen = true
			a.connected, a.conn, a.start, a.proto, a.writeErr = false, nil, 0, protoUnknown, false
		},
		GotConn: func(info httptrace.GotConnInfo) {
			conn, proto := info.Conn, protoUnknown
			if t, ok := conn.(*tls.Conn); ok {
				proto = protoHTTP1
				if t.ConnectionState().NegotiatedProtocol == "h2" {
					proto = protoHTTP2
				}
				conn = t.NetConn()
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			a.seen, a.connected, a.proto = true, true, proto
			if c, ok := conn.(*countingConn); ok {
				a.conn, a.start = c, c.written.Load()
			}
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.writeErr = info.Err != nil
		},
	}
}

func (a *attempt) sent(err error) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.seen {
		return !a.traced
	}
	if !a.connected {
		return false
	}
	proto := a.proto
	if a.conn != nil {
		if a.conn.written.Load() == a.start {
			return false
		}
		if proto == protoUnknown { // a connection in the clear: what was written on it says which
			proto = protoHTTP1
			if a.conn.h2.Load() {
				proto = protoHTTP2
			}
		}
	}
	switch proto {
	case protoHTTP1:
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "write" {
			return false
		}
	case protoHTTP2:
		if a.writeErr {
			return false
		}
	}
	return true
}

// String names the endpoint and model, never the key.
func (c *Client) String() string {
	return fmt.Sprintf("openaicompat(%s, model %s, key set: %t)", c.endpoint, c.model, c.key != "")
}

// GoString is String, so %#v does not print the key either.
func (c *Client) GoString() string { return c.String() }

// Errors of a call besides model.ErrUnavailable and model.ErrInvalidRequest, each wrapping one of
// them.
var (
	// ErrAuthentication: the service refused the credentials (401, 403). Retrying does not help;
	// it wraps model.ErrUnavailable, so the task pauses once its retries are used.
	ErrAuthentication = fmt.Errorf("%w: the service refused the credentials", model.ErrUnavailable)
	// ErrMalformed: the service answered 200 and the answer is not a chat completion, or is longer
	// than the client reads. The service may have done the work: model.ErrIncompleteAnswer.
	ErrMalformed = fmt.Errorf("%w: the answer is not a chat completion", model.ErrIncompleteAnswer)
)

type wireFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type wireTool struct {
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireCallFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type wireCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function wireCallFunction `json:"function"`
}

type wireMessage struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content"`
	ToolCalls  []wireCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type wireRequest struct {
	Model     string        `json:"model"`
	Messages  []wireMessage `json:"messages"`
	Tools     []wireTool    `json:"tools,omitempty"`
	MaxTokens int           `json:"max_tokens,omitempty"`
	Stream    bool          `json:"stream"`
	// The two fields of OpenAI's own service (Config.OpenAI).
	MaxCompletionTokens int   `json:"max_completion_tokens,omitempty"`
	Store               *bool `json:"store,omitempty"`
}

type wireResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message      wireMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
}

type wireError struct {
	Error struct {
		Type string `json:"type"`
		Code any    `json:"code"`
	} `json:"error"`
}

// WireName is the function name a tool name is sent as.
func WireName(name string) string { return strings.ReplaceAll(name, ".", "__") }

// Complete sends one turn.
//
// What a failure says about the work (owner decision 2026-12-10; the ledger charges an unknown
// outcome by assumption and a known failure nothing):
//
//   - the request is invalid: model.ErrInvalidRequest, nothing sent;
//   - the request certainly did not reach the service (attempt.sent) — the connection was refused,
//     timed out or was given up while it was being made, or the request could not be written:
//     model.ErrNotSent, also when the call ended as a timeout or was cancelled;
//   - the service answered with a status that is not a success: the status's class (statusError),
//     whatever became of the answer's body afterwards — it broke off, stalled until the timeout or
//     is longer than the client reads. The status already said the request was not served. A
//     redirect is such a status: it is not followed;
//   - the request was sent, or may have been, and no whole answer was read — the connection broke
//     or the caller gave up after the request went out, or a 200 answer broke off, is longer than
//     the client reads or is not a chat completion: model.ErrIncompleteAnswer (ErrMalformed for an
//     answer that arrived);
//   - the service answered with a success other than 200: model.ErrNotAnAnswer, an unknown outcome
//     too, and not retried;
//   - the request was sent, or may have been, and the client's timeout came before a whole answer:
//     model.ErrUnavailable wrapping context.DeadlineExceeded.
//
// The request carries no identifier the service could be asked about later and the port has no
// such question, so an outcome that is not learned here is never learned.
func (c *Client) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	if err := req.Validate(); err != nil {
		return model.Response{}, err
	}
	names := map[string]string{}
	body := wireRequest{Model: c.model, MaxTokens: req.MaxOutputTokens}
	if c.openAI {
		body.MaxTokens, body.MaxCompletionTokens, body.Store = 0, req.MaxOutputTokens, new(bool)
	}
	for _, t := range req.Tools {
		wire := WireName(t.Name)
		names[wire] = t.Name
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object"}`)
		}
		body.Tools = append(body.Tools, wireTool{Type: "function", Function: wireFunction{Name: wire, Description: t.Description, Parameters: params}})
	}
	for _, m := range req.Messages {
		body.Messages = append(body.Messages, toWire(m))
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return model.Response{}, fmt.Errorf("%w: %w", model.ErrInvalidRequest, err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	tried := attempt{traced: c.traced}
	ctx = httptrace.WithClientTrace(ctx, tried.trace())
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return model.Response{}, fmt.Errorf("%w: %w", model.ErrInvalidRequest, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if c.key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.key)
	}
	start := time.Now()
	resp, err := c.http.Do(httpReq)
	if err != nil {
		// No HTTP answer: the connection was refused or reset, DNS, TLS or a timeout. The model
		// cannot answer now. Whether the call cost anything turns on whether the request went out:
		// not sent, it did not; sent, the outcome is unknown — for the timeout's cause when the
		// call timed out, as an incomplete answer otherwise.
		word := transportWord(err, ctx)
		class := model.ErrNotSent
		if tried.sent(err) {
			class = model.ErrUnavailable
			if word != model.TransportTimeout {
				class = model.ErrIncompleteAnswer
			}
		}
		return model.Response{}, &model.CallError{Err: fmt.Errorf("%w: %w", class, sanitize(err, ctx)), Facts: model.CallFacts{Transport: word}}
	}
	defer func() { _ = resp.Body.Close() }()
	success := resp.StatusCode >= 200 && resp.StatusCode <= 299
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.limit+1))
	latency := time.Since(start)
	if !success {
		// The status said the request was not served. What became of the body does not change
		// that: only a body read whole and within the limit adds the error's type and code.
		if err != nil || int64(len(data)) > c.limit {
			data = nil
		}
		return model.Response{}, statusError(resp.StatusCode, data)
	}
	if resp.StatusCode != http.StatusOK {
		// 201, 202, 204 and the like: a success that is no chat completion, whatever its body. The
		// request may have been served; asking again would get the same.
		return model.Response{}, &model.CallError{Err: fmt.Errorf("%w: status %d", model.ErrNotAnAnswer, resp.StatusCode),
			Facts: model.CallFacts{Status: resp.StatusCode}}
	}
	if err != nil {
		// A success answer broke off, or stalled until the timeout: the service was answering.
		word := transportWord(err, ctx)
		class := model.ErrUnavailable
		if word != model.TransportTimeout {
			class = model.ErrIncompleteAnswer
		}
		return model.Response{}, &model.CallError{Err: fmt.Errorf("%w: reading the answer: %w", class, sanitize(err, ctx)),
			Facts: model.CallFacts{Transport: word}}
	}
	if int64(len(data)) > c.limit {
		return model.Response{}, &model.CallError{Err: fmt.Errorf("%w: the answer exceeds %d bytes", ErrMalformed, c.limit),
			Facts: model.CallFacts{Status: resp.StatusCode}}
	}
	var out wireResponse
	if err = json.Unmarshal(data, &out); err != nil || len(out.Choices) == 0 {
		return model.Response{}, &model.CallError{Err: ErrMalformed, Facts: model.CallFacts{Status: resp.StatusCode}}
	}
	choice := out.Choices[0]
	msg, err := fromWire(choice.Message, names)
	if err != nil {
		return model.Response{}, err
	}
	r := model.Response{Model: out.Model, Message: msg, FinishReason: choice.FinishReason, Latency: latency}
	if r.Model == "" {
		r.Model = c.model // the service did not say; the request's model is recorded
	}
	if r.FinishReason == "" {
		r.FinishReason = "stop"
		if len(msg.ToolCalls) > 0 {
			r.FinishReason = "tool_calls"
		}
	}
	if out.Usage != nil {
		r.Usage = model.Usage{InputTokens: max(out.Usage.PromptTokens, 0), OutputTokens: max(out.Usage.CompletionTokens, 0)}
	}
	return r, nil
}

func toWire(m model.Message) wireMessage {
	w := wireMessage{Role: string(m.Role), ToolCallID: m.ToolCallID}
	if m.Content != "" || len(m.ToolCalls) == 0 {
		content := m.Content
		w.Content = &content
	}
	for _, tc := range m.ToolCalls {
		args, _ := json.Marshal(string(tc.Arguments)) // the contract's arguments are a JSON string
		w.ToolCalls = append(w.ToolCalls, wireCall{ID: tc.ID, Type: "function", Function: wireCallFunction{Name: WireName(tc.Name), Arguments: args}})
	}
	return w
}

// fromWire reads the assistant's message. Arguments arrive as a JSON string holding the JSON
// object (the contract) or, from some services, as the object itself; anything else is passed on as
// a JSON string, which the gateway refuses (SCHEMA_INVALID).
func fromWire(w wireMessage, names map[string]string) (model.Message, error) {
	m := model.Message{Role: model.RoleAssistant}
	if w.Content != nil {
		m.Content = *w.Content
	}
	for i, tc := range w.ToolCalls {
		name, ok := names[tc.Function.Name]
		if !ok {
			name = tc.Function.Name
		}
		id := tc.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", i)
		}
		m.ToolCalls = append(m.ToolCalls, model.ToolCall{ID: id, Name: name, Arguments: arguments(tc.Function.Arguments)})
	}
	return m, nil
}

func arguments(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	var s string
	if len(trimmed) > 0 && trimmed[0] == '"' && json.Unmarshal(trimmed, &s) == nil {
		if json.Valid([]byte(s)) {
			return json.RawMessage(s)
		}
		quoted, _ := json.Marshal(s)
		return quoted
	}
	if len(trimmed) > 0 && json.Valid(trimmed) {
		return json.RawMessage(bytes.Clone(trimmed))
	}
	quoted, _ := json.Marshal(string(raw))
	return quoted
}

// statusError maps an answer whose status is not a success: 401/403 ErrAuthentication; 408, 429
// and 5xx model.ErrUnavailable; every other status — the other 4xx, and a 3xx, which is a
// misconfigured address and is not followed — model.ErrInvalidRequest. Such a status is the
// service saying it did not serve the request, so none of these is model.ErrIncompleteAnswer: the
// call keeps its class and costs nothing. (The client cannot tell an intermediary's 502 or 504 from
// the service's own.) Only the status and the error type and code the service gave are kept (an
// error message may echo the request); body is nil when the answer's body was not read whole. The
// same type and code, bounded as here, travel on model.CallError for the worker log.
func statusError(status int, body []byte) error {
	typ, code := errorFields(body)
	detail := ""
	if typ != "" {
		detail = " " + typ
		if code != "" {
			detail += " (" + code + ")"
		}
	}
	var err error
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		err = fmt.Errorf("%w: status %d%s", ErrAuthentication, status, detail)
	case status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500:
		err = fmt.Errorf("%w: status %d%s", model.ErrUnavailable, status, detail)
	default:
		err = fmt.Errorf("%w: status %d%s", model.ErrInvalidRequest, status, detail)
	}
	return &model.CallError{Err: err, Facts: model.CallFacts{Status: status, Type: typ, Code: code}}
}

// errorFields is the error type and code of an HTTP error body, bounded, never the message.
// A code is kept only when a type is present, as statusError has always done.
func errorFields(body []byte) (string, string) {
	var we wireError
	if json.Unmarshal(body, &we) != nil || we.Error.Type == "" {
		return "", ""
	}
	typ := oneLine(bounded(we.Error.Type, 60))
	code := ""
	if we.Error.Code != nil {
		code = oneLine(bounded(fmt.Sprint(we.Error.Code), 60))
	}
	return typ, code
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	return strings.ReplaceAll(s, "\n", "")
}

// transportWord is the fixed word for a failure that produced no HTTP answer.
func transportWord(err error, ctx context.Context) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return model.TransportTimeout
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Timeout() {
		return model.TransportTimeout
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return model.TransportRefused
	case errors.Is(err, syscall.ECONNRESET):
		return model.TransportReset
	default:
		return model.TransportOther
	}
}

// sanitize keeps the cause of a transport error without the request URL's query or anything else
// the error string may carry; context errors stay matchable with errors.Is.
func sanitize(err error, ctx context.Context) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return context.DeadlineExceeded
		}
		return ue.Err
	}
	return err
}

func bounded(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
