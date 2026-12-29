package requestshape

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// The wire format is one flat row per logical side. JSON structure fields
// remain strings so protocol-specific types need no schema migrations.
type record struct {
	V                 int    `json:"v"`
	Env               string `json:"env"`
	GatewayVersion    string `json:"gateway_version"`
	Origin            string `json:"origin"`
	TraceID           string `json:"trace_id"`
	TraceStartMS      int64  `json:"trace_start_ms"`
	SettingsRevision  int64  `json:"settings_revision"`
	AttemptNo         int    `json:"attempt_no"`
	Boundary          string `json:"boundary"`
	LastAttemptNo     *int   `json:"last_attempt_no,omitempty"`
	FinalAttemptNo    int    `json:"final_attempt_no,omitempty"`
	RequestID         string `json:"request_id,omitempty"`
	OpsRequestID      string `json:"ops_request_id,omitempty"`
	UpstreamRequestID string `json:"upstream_request_id,omitempty"`
	UserID            int64  `json:"user_id,omitempty"`
	APIKeyID          int64  `json:"api_key_id,omitempty"`
	GroupID           int64  `json:"group_id,omitempty"`
	AccountID         int64  `json:"account_id,omitempty"`
	ProxyID           int64  `json:"proxy_id,omitempty"`
	ChannelID         int64  `json:"channel_id,omitempty"`
	ClientName        string `json:"client_name,omitempty"`
	ClientVersion     string `json:"client_version,omitempty"`
	UserAgent         string `json:"user_agent,omitempty"`
	Endpoint          string `json:"endpoint,omitempty"`
	Protocol          string `json:"protocol,omitempty"`
	PromptCacheRule   string `json:"prompt_cache_rule,omitempty"`
	ModelRule         string `json:"model_rule,omitempty"`
	ParameterRule     string `json:"parameter_rule,omitempty"`
	BodyBytes         *int64 `json:"body_bytes,omitempty"`
	RequestShape
	ResponseShape
	ResponseTransport string `json:"response_transport,omitempty"`
	HTTPStatus        int    `json:"http_status,omitempty"`
	StartMS           int64  `json:"start_ms"`
	HeadersMS         int64  `json:"headers_ms,omitempty"`
	FirstOutputMS     int64  `json:"first_output_ms,omitempty"`
	FirstVisibleMS    int64  `json:"first_visible_ms,omitempty"`
	EndMS             int64  `json:"end_ms"`
	ExportMS          int64  `json:"export_ms"`
	UpstreamInput     *int64 `json:"upstream_input_tokens,omitempty"`
	UpstreamCached    *int64 `json:"upstream_cached_tokens,omitempty"`
	UpstreamOutput    *int64 `json:"upstream_output_tokens,omitempty"`
	UpstreamCreated   *int64 `json:"upstream_cache_creation_tokens,omitempty"`
	ClientInput       *int64 `json:"client_input_tokens,omitempty"`
	ClientCached      *int64 `json:"client_cached_tokens,omitempty"`
	ClientOutput      *int64 `json:"client_output_tokens,omitempty"`
	ClientCreated     *int64 `json:"client_cache_creation_tokens,omitempty"`
}

// Include variable-sized strings and a conservative allowance for the
// record, scalar pointers, and bounded enum fields.
func (r *record) cost() int64 {
	size := 2048 + len(r.ShapeData) + len(r.ResponseShapeData) + len(r.UserAgent) + len(r.RequestID) + len(r.OpsRequestID) + len(r.UpstreamRequestID) + len(r.ResponseID) + len(r.PreviousResponseID) + len(r.SessionID) + len(r.Model)
	if r.PromptCacheKey != nil {
		size += len(*r.PromptCacheKey)
	}
	return int64(size)
}

type traceKey struct{}

func WithTrace(ctx context.Context, t *Trace) context.Context {
	if t == nil {
		return ctx
	}
	return context.WithValue(ctx, traceKey{}, t)
}

func From(ctx context.Context) *Trace {
	if ctx == nil || current.Load() == nil {
		return nil
	}
	t, _ := ctx.Value(traceKey{}).(*Trace)
	return t
}

type Trace struct {
	run                 *delivery
	captureInstructions bool
	base                record
	ingress             *Span
	requestID           atomic.Pointer[string]
	sequence            atomic.Int64
	final               atomic.Int64
	channel             atomic.Int64
}

type Span struct {
	t     *Trace
	mu    sync.Mutex
	row   record
	ended bool
}

func Begin(r *http.Request, userID, apiKeyID, groupID int64, endpoint string) *Trace {
	e := current.Load()
	if e == nil {
		return nil
	}
	snap := e.snapshot.Load()
	if !snap.active() || snap.Scope == "selected_groups" && !slices.Contains(snap.GroupIDs, groupID) {
		return nil
	}
	if snap.run.bytes.Load() >= queueBudget || len(snap.run.queue) == cap(snap.run.queue) {
		e.dropped.Add(1)
		return nil
	}
	now := time.Now().UnixMilli()
	t := &Trace{run: snap.run, base: record{
		V: 1, Env: e.env, GatewayVersion: e.version, Origin: "user",
		SettingsRevision: snap.revision, TraceID: uuid.NewString(), TraceStartMS: now,
		UserID: userID, APIKeyID: apiKeyID, GroupID: groupID,
	}}
	t.captureInstructions = snap.CaptureInstructions && (snap.InstructionScope == "all" ||
		snap.InstructionScope == "selected_groups" && slices.Contains(snap.InstructionGroupIDs, groupID))
	t.ingress = &Span{t: t, row: t.base}
	row := &t.ingress.row
	row.StartMS = now
	row.Boundary = "ingress"
	row.Endpoint = endpoint
	row.Protocol = Protocol(endpoint)
	if r != nil {
		row.UserAgent = boundedID(r.UserAgent())
		agent, _, _ := strings.Cut(row.UserAgent, " ")
		name, version, _ := strings.Cut(agent, "/")
		switch strings.ToLower(name) {
		case "codex_cli_rs", "codex-cli", "codex":
			row.ClientName = "Codex CLI"
		case "claude-cli", "claude-code":
			row.ClientName = "Claude Code"
		case "opencode":
			row.ClientName = "OpenCode"
		case "openai", "openai-python":
			row.ClientName = "OpenAI SDK"
		}
		if row.ClientName != "" && len(version) <= 64 {
			row.ClientVersion = version
		}
		t.ingress.readSession(r.Header)
	}
	return t
}

func boundedID(id string) string {
	if len(id) > maxIDBytes {
		return ""
	}
	return strings.Clone(id)
}

func (t *Trace) Ingress() *Span {
	if t == nil {
		return nil
	}
	return t.ingress
}

func (t *Trace) Attempt(accountID, proxyID int64, boundary string) *Span {
	if t == nil || !t.run.valid() {
		return nil
	}
	s := &Span{t: t, row: t.base}
	s.row.StartMS = time.Now().UnixMilli()
	s.row.AttemptNo = int(t.sequence.Add(1))
	s.row.Boundary = boundary
	s.row.AccountID = accountID
	s.row.ProxyID = proxyID
	s.row.ChannelID = t.channel.Load()
	return s
}

func (t *Trace) SetRequestID(id string) {
	if t != nil && id != "" {
		id = boundedID(id)
		t.requestID.Store(&id)
	}
}

func (t *Trace) SetChannel(id int64) {
	if t != nil {
		t.channel.Store(id)
	}
}

func (t *Trace) End(terminal string) { t.Ingress().End(terminal) }

// NewRequestShape uses the ingress group for both sides of every attempt.
func (t *Trace) NewRequestShape() RequestShape {
	return RequestShape{captureInstructions: t.captureInstructions && t.run.valid()}
}

func (s *Span) Request(body []byte, protocol string) {
	if s != nil {
		s.setRequest(s.t.NewRequestShape().extractRequest(body), protocol, int64(len(body)))
	}
}

func (s *Span) RequestMap(body map[string]any, protocol string) {
	if s != nil {
		s.setRequest(s.t.NewRequestShape().extractRequestMap(body), protocol, -1)
	}
}

func (s *Span) setRequest(shape RequestShape, protocol string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	if s.row.SessionIDSource != "" {
		shape.SessionID, shape.SessionIDSource = s.row.SessionID, s.row.SessionIDSource
	}
	s.row.RequestShape = shape
	if protocol != "" {
		s.row.Protocol = protocol
	}
	if n >= 0 {
		s.row.BodyBytes = &n
	}
}

func (s *Span) readSession(h http.Header) {
	for _, name := range []string{"session-id", "session_id", "conversation_id", "X-Session-Affinity", "X-Session-Id", "X-OpenCode-Session", "X-Conversation-ID"} {
		if v := h.Get(name); v != "" {
			s.Session(v, name)
			return
		}
	}
}

func (s *Span) Session(id, source string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.row.SessionID, s.row.SessionIDSource = boundedID(id), source
	}
}

func (s *Span) PromptCacheRule(rule string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.row.PromptCacheRule = rule
	}
}

func (s *Span) Headers(status int, transport, upstreamRequestID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.row.HTTPStatus = status
	s.row.ResponseTransport = transport
	s.row.UpstreamRequestID = boundedID(upstreamRequestID)
	if status > 0 && s != s.t.ingress {
		s.row.HeadersMS = time.Now().UnixMilli()
	}
}

func (s *Span) Observe(payload []byte) {
	s.observe(payload, false)
}

func (s *Span) observe(payload []byte, validated bool) {
	if s == nil || !s.t.run.valid() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	var visible bool
	if validated {
		visible = s.row.ResponseShape.observeObject(payload)
	} else {
		visible = s.row.Observe(payload)
	}
	if visible && s.row.FirstOutputMS == 0 && s.row.FirstVisibleMS == 0 {
		if s == s.t.ingress {
			s.row.FirstVisibleMS = time.Now().UnixMilli()
		} else {
			s.row.FirstOutputMS = time.Now().UnixMilli()
		}
	}
}

func (s *Span) End(terminal string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.ended = true
	if !s.t.run.valid() {
		return
	}
	r := &s.row
	r.EndMS = time.Now().UnixMilli()
	r.ExportMS = r.EndMS
	if id := s.t.requestID.Load(); id != nil {
		r.RequestID = *id
	}
	if r.CaptureState == "" {
		r.CaptureState = "unobserved"
	}
	r.ResponseShape.Finish()
	// A completed upstream SSE is often closed deliberately to stop the
	// next pending read. A downstream write failure still wins on its side.
	if s != s.t.ingress && r.ResponseTransport == "sse" && r.TerminalEvent != "" && r.Terminal != "" {
		terminal = ""
	}
	if terminal != "" {
		r.Terminal = terminal
	} else if r.HTTPStatus == 429 {
		r.Terminal = "rate_limited"
	} else if r.HTTPStatus >= 400 {
		r.Terminal = "failed"
	} else if r.Terminal == "" {
		switch r.ResponseTransport {
		case "sse", "ws":
			r.Terminal = "interrupted"
		default:
			if r.HTTPStatus > 0 {
				r.Terminal = "completed"
			} else {
				r.Terminal = "transport_error"
			}
		}
	}
	if r.Terminal == "client_disconnected" || r.Terminal == "interrupted" || r.Terminal == "write_failed" || r.Terminal == "timeout" {
		r.ResponseCaptureState = "partial"
	}
	if s == s.t.ingress {
		if r.Terminal == "completed" {
			r.OpsRequestID = ""
		}
		n := int(s.t.sequence.Load())
		r.LastAttemptNo = &n
		r.FinalAttemptNo = int(s.t.final.Load())
		r.ClientInput, r.ClientCached, r.ClientOutput, r.ClientCreated = r.InputTokens, r.CachedTokens, r.OutputTokens, r.CacheCreationTokens
	} else {
		if r.Terminal == "completed" {
			s.t.final.Store(int64(r.AttemptNo))
		}
		r.UpstreamInput, r.UpstreamCached, r.UpstreamOutput, r.UpstreamCreated = r.InputTokens, r.CachedTokens, r.OutputTokens, r.CacheCreationTokens
	}
	// Do not retain the trace, mutable request context or in-flight spans.
	out := *r
	s.t.run.submit(&out)
}

// Protocol maps URL paths to known names without recording URLs or path parameters.
func Protocol(path string) string {
	switch {
	case strings.Contains(path, "/responses"):
		return "responses_http"
	case strings.Contains(path, "/chat/completions"):
		return "chat_completions"
	case strings.Contains(path, "/messages"):
		return "messages"
	case strings.Contains(path, "/images/"):
		return "images"
	case strings.Contains(path, "/embeddings"):
		return "embeddings"
	case strings.Contains(path, "/models/") || strings.Contains(path, "/v1beta"):
		return "gemini"
	default:
		return "http"
	}
}

// Enabled is the fast path for gateway middleware, including unconfigured nodes.
func Enabled() bool {
	e := current.Load()
	return e != nil && e.snapshot.Load().active()
}

func (s *Span) ScannedRequest(shape RequestShape, size int) {
	if s != nil {
		shape.Finish()
		s.setRequest(shape, "", int64(size))
	}
}

func (s *Span) OpsID(id string) {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.ended {
			s.row.OpsRequestID = boundedID(id)
		}
	}
}
