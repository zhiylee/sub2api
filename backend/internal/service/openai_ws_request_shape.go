package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	openaiwsv2 "github.com/Wei-Shaw/sub2api/internal/service/openai_ws_v2"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// OpenAIWSRequestLog follows the client connection across account changes.
// Only a newly accepted generation frame starts a turn. Retries and reconstructed
// payloads share the original trace, including a retry on another transport.
type OpenAIWSRequestLog struct {
	request                   *http.Request
	endpoint                  string
	userID, apiKeyID, groupID int64
	current                   atomic.Pointer[requestshape.Trace]
}

func NewOpenAIWSRequestLog(c *gin.Context, userID, apiKeyID int64, first []byte) *OpenAIWSRequestLog {
	log := &OpenAIWSRequestLog{
		request: c.Request, endpoint: c.FullPath(),
		userID: userID, apiKeyID: apiKeyID, groupID: getOpenAIGroupIDFromContext(c),
	}
	log.begin(first, true)
	return log
}

func (h *OpenAIWSIngressHooks) requestLog() *OpenAIWSRequestLog {
	if h == nil {
		return nil
	}
	return h.RequestLog
}

func (l *OpenAIWSRequestLog) begin(payload []byte, validated bool) {
	if l == nil {
		return
	}
	trace := requestshape.Begin(l.request, l.userID, l.apiKeyID, l.groupID, l.endpoint)
	if trace == nil {
		return
	}
	if kind := strings.TrimSpace(gjson.GetBytes(payload, "type").Str); kind != "" && kind != "response.create" {
		return
	}
	if validated {
		trace.Ingress().KnownRequest(payload, "responses_ws")
	} else {
		trace.Ingress().Request(payload, "responses_ws")
	}
	trace.Ingress().Headers(0, "ws", "")
	l.current.Store(trace)
}

func (l *OpenAIWSRequestLog) trace() *requestshape.Trace {
	if l == nil {
		return nil
	}
	return l.current.Load()
}

func (l *OpenAIWSRequestLog) SetChannel(id int64) {
	l.trace().SetChannel(id)
}

type openAIWSBridgeCacheRuleKey struct{}

func (l *OpenAIWSRequestLog) bridgeContext(ctx context.Context, cacheRule string) context.Context {
	if trace := l.trace(); trace != nil {
		if cacheRule != "" {
			ctx = context.WithValue(ctx, openAIWSBridgeCacheRuleKey{}, cacheRule)
		}
		return requestshape.WithTrace(ctx, trace)
	}
	return ctx
}

// Only account for the transformed frame after the socket write succeeds.
// The upstream may still report its own terminal and usage while draining.
func (l *OpenAIWSRequestLog) wrote(payload []byte, err error) {
	t := l.trace()
	if t == nil {
		return
	}
	if err == nil {
		t.Ingress().Observe(payload)
	} else if isOpenAIWSClientDisconnectError(err) {
		t.End("client_disconnected")
	} else {
		t.End("write_failed")
	}
}

// FinishTurn also handles early exits such as exhausted failover.
func (l *OpenAIWSRequestLog) FinishTurn() {
	if l != nil {
		l.current.Swap(nil).End("")
	}
}

func endOpenAIWSShapeError(s *requestshape.Span, err error) {
	if s == nil {
		return
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, errOpenAIWSPassthroughFirstOutputTimeout), errors.Is(err, errOpenAIWSPassthroughActiveTurnTimeout):
		s.End("timeout")
	case errors.Is(err, context.Canceled):
		s.End("cancelled")
	default:
		s.End("")
	}
}

// A pooled connection may have been opened with another handshake. Never
// substitute the next dial's candidate headers for an already-open socket.
func openAIWSPooledShapeAttempt(t *requestshape.Trace, account *Account, lease *openAIWSConnLease, turn int, headers http.Header) *requestshape.Span {
	if turn > 1 || lease.Reused() {
		headers = nil
	}
	return openAIWSShapeAttempt(t, account, headers)
}

func openAIWSShapeAttempt(trace *requestshape.Trace, account *Account, headers http.Header) *requestshape.Span {
	if trace == nil {
		return nil
	}
	var proxyID int64
	if id, _ := opsUpstreamWSProxyAttribution(account); id != nil {
		proxyID = *id
	}
	span := trace.Attempt(account.ID, proxyID, "gateway_send")
	// A WS handshake has neither a per-turn status nor a per-turn request ID.
	span.Headers(0, "ws", "")
	for _, name := range []string{"session_id", "session-id", "conversation_id"} {
		if value := headers.Get(name); value != "" {
			span.Session(value, name)
			break
		}
	}
	return span
}

// Each passthrough relay belongs to one upstream account. Reads and writes
// run on separate goroutines. Publish the attempt before response.create.
type openAIWSRelayLog struct {
	log     *OpenAIWSRequestLog
	account *Account
	headers http.Header
	cache   *openAIWSPromptCache
	attempt atomic.Pointer[requestshape.Span]
}

func (r *openAIWSRelayLog) begin(payload []byte) {
	if span := openAIWSShapeAttempt(r.log.trace(), r.account, r.headers); span != nil {
		span.Request(payload, "responses_ws")
		span.PromptCacheRule(r.cache.rule())
		r.attempt.Store(span)
	}
}

func (r *openAIWSRelayLog) complete(id string) {
	r.log.trace().SetRequestID(id)
	r.attempt.Swap(nil).End("")
}

func (r *openAIWSRelayLog) terminalWrite(err error) {
	// Terminals without a response ID skip the billing callback.
	r.attempt.Swap(nil).End("")
	if err == nil {
		r.log.FinishTurn()
	}
}

func (r *openAIWSRelayLog) beforeCancel(exit openaiwsv2.RelayExit) {
	if exit.Stage == "read_client" && exit.Graceful {
		r.log.trace().End("client_disconnected")
	}
}

func (r *openAIWSRelayLog) end(stage string, err error) {
	span := r.attempt.Swap(nil)
	if stage == "write_upstream" {
		span.End("transport_error")
	} else {
		endOpenAIWSShapeError(span, err)
	}
}

func beginHTTPToWSShape(ctx context.Context, c *gin.Context, account *Account, lease *openAIWSConnLease, headers http.Header, payload map[string]any) (*requestshape.Trace, *requestshape.Span) {
	trace := requestshape.From(ctx)
	span := openAIWSPooledShapeAttempt(trace, account, lease, 1, headers)
	if span != nil {
		span.RequestMap(payload, "responses_ws")
		if billing := httpCacheBilling(c); billing != nil {
			span.PromptCacheRule(billing.rule)
		}
	}
	return trace, span
}
