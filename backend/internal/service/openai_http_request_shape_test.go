package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIHTTPShapeBeforeCompression(t *testing.T) {
	rows := captureWSShapeRows(t)
	account := &Account{ID: 17, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{AccountExtraUpstreamRequestIDHeader: "Set-Cookie", "codex_request_compression": true}}
	recorder := &httpUpstreamRecorder{responses: []*http.Response{{
		StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}, "Set-Cookie": {"private-content"}, "X-Request-Id": {"upstream-id"}},
		Body: io.NopCloser(strings.NewReader(`{"id":"resp_demo","output":[{"type":"message","content":[{"type":"output_text","text":"private-content"}]}]}`)),
	}}}
	svc := &OpenAIGatewayService{httpUpstream: recorder}
	original := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	trace := requestshape.Begin(original, 1, 2, 3, "/v1/responses")
	payload := []byte(`{"model":"test","input":"private-content","prompt_cache_key":"untouched"}`)
	req, err := http.NewRequestWithContext(requestshape.WithTrace(original.Context(), trace), http.MethodPost, chatgptCodexURL, bytes.NewReader(payload))
	require.NoError(t, err)
	resp, err := svc.doOpenAIUpstream(req, "", account, openAIHTTPRules{Cache: "reuse_developer", Model: "account_mapping", Parameter: "reasoning_ceiling"})
	require.NoError(t, err)
	require.Equal(t, "zstd", recorder.lastReq.Header.Get("Content-Encoding"))
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	trace.End("completed")
	got := rows()
	require.Len(t, got, 2)
	require.Equal(t, "upstream-id", got[0].Get("upstream_request_id").Str)
	require.Equal(t, "untouched", got[0].Get("prompt_cache_key").Str)
	require.Equal(t, "reuse_developer", got[0].Get("prompt_cache_rule").Str)
	require.Equal(t, "account_mapping", got[0].Get("model_rule").Str)
	require.Equal(t, "reasoning_ceiling", got[0].Get("parameter_rule").Str)
	require.Equal(t, "resp_demo", got[0].Get("response_id").Str)
	require.EqualValues(t, len(payload), got[0].Get("body_bytes").Int())
}

func TestOpenAIHTTPShapeBridgeRetry(t *testing.T) {
	rows := captureWSShapeRows(t)
	const rejected = `{"error":{"type":"invalid_request_error","code":"invalid_parameter","param":"truncation","message":"Unsupported parameter: truncation"}}`
	const completed = `data: {"type":"response.completed","response":{"id":"resp_retry","status":"completed","usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n"
	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(rejected))},
		{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(completed))},
	}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	proxy := &Proxy{ID: 14, Protocol: "http", Host: "proxy.test", Port: 8080}
	account := &Account{ID: 91, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, ProxyID: &proxy.ID, Proxy: proxy}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	payload := []byte(`{"type":"response.create","model":"gpt-5","input":"hi","truncation":"auto"}`)
	log := NewOpenAIWSRequestLog(c, 42, 43, payload)
	ctx := log.bridgeContext(c.Request.Context(), "reuse_developer")
	_, err := svc.proxyOpenAIWSHTTPBridgeTurn(ctx, c, account, "sk-test", payload, len(payload),
		"gpt-5", "", "", "", "", 1, nil, func([]byte) error { return nil })
	require.NoError(t, err)
	log.FinishTurn()
	got := rows()
	require.Len(t, got, 3)
	for i, status := range []int{http.StatusBadRequest, http.StatusOK} {
		require.Equal(t, got[2].Get("trace_id").Str, got[i].Get("trace_id").Str)
		require.EqualValues(t, i+1, got[i].Get("attempt_no").Int())
		require.EqualValues(t, status, got[i].Get("http_status").Int())
		require.Equal(t, proxy.ID, got[i].Get("proxy_id").Int())
		require.Equal(t, "reuse_developer", got[i].Get("prompt_cache_rule").Str)
	}
}

func TestOpenAIHTTPShapePluginAndTransportErrors(t *testing.T) {
	rows := captureWSShapeRows(t)
	manager := &PluginManager{}
	manager.route.Store(&pluginRoute{pluginID: 1, rolloutPercent: 100, unavailable: "private-content"})
	upstream := &httpUpstreamRecorder{err: context.DeadlineExceeded}
	svc := &OpenAIGatewayService{pluginManager: manager, httpUpstream: upstream}
	original := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	trace := requestshape.Begin(original, 1, 2, 3, "/v1/responses")
	req := original.WithContext(requestshape.WithTrace(original.Context(), trace))
	_, err := svc.doOpenAIUpstream(req, "", &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeOAuth})
	require.ErrorContains(t, err, "private-content")
	require.Empty(t, upstream.requests)
	_, err = svc.doOpenAIUpstream(req, "", &Account{ID: 11, Platform: PlatformOpenAI, Type: AccountTypeAPIKey})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	trace.End("failed")
	got := rows()
	require.Len(t, got, 3)
	require.Equal(t, "plugin", got[0].Get("boundary").Str)
	require.Equal(t, "transport_error", got[0].Get("terminal").Str)
	require.Equal(t, "gateway_send", got[1].Get("boundary").Str)
	require.Equal(t, "timeout", got[1].Get("terminal").Str)
}

func TestOpenAIHTTPShapeVideoInference(t *testing.T) {
	t.Run("OAuth", func(t *testing.T) {
		testOpenAIHTTPShapeVideoInference(t, AccountTypeOAuth, true, "zstd")
	})
	t.Run("API Key", func(t *testing.T) {
		testOpenAIHTTPShapeVideoInference(t, AccountTypeAPIKey, false, "")
	})
}

func testOpenAIHTTPShapeVideoInference(t *testing.T, accountType string, compress bool, encoding string) {
	t.Helper()
	rows := captureWSShapeRows(t)
	requestshape.Apply(requestshape.Settings{Enabled: true, Scope: "all", CaptureInstructions: true, InstructionScope: "selected_groups", InstructionGroupIDs: []int64{3}})
	proxyID := int64(14)
	account := &Account{ID: 17, Platform: PlatformOpenAI, Type: accountType, ProxyID: &proxyID, Extra: map[string]any{"codex_request_compression": true}}
	recorder := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"id":"resp_video","output":[]}`)),
	}}
	svc := &OpenAIGatewayService{httpUpstream: recorder}
	trace := requestshape.Begin(nil, 1, 2, 3, "/v1/responses")
	payload := `{"instructions":"video rule","input":[{"role":"user","content":"private-content"}]}`
	req, err := http.NewRequestWithContext(requestshape.WithTrace(context.Background(), trace), http.MethodPost, chatgptCodexURL, strings.NewReader(payload))
	require.NoError(t, err)
	resp, err := svc.doOpenAIVideoInferenceWithShape(req, "http://proxy.test:8080", account, compress)
	require.NoError(t, err)
	require.Equal(t, encoding, recorder.lastReq.Header.Get("Content-Encoding"))
	require.Nil(t, requestshape.HTTPAttempt(recorder.lastReq, account.ID, proxyID))
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	trace.End("completed")
	got := rows()
	require.Len(t, got, 2)
	require.Contains(t, got[0].Get("shape_data").Str, "video rule")
	require.Equal(t, proxyID, got[0].Get("proxy_id").Int())
	require.EqualValues(t, len(payload), got[0].Get("body_bytes").Int())
}

func TestOpenAIHTTPShapeFirstOutputHeaderTimeout(t *testing.T) {
	rows := captureWSShapeRows(t)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	trace := requestshape.Begin(req, 1, 2, 3, "/v1/responses")
	ctx, guard := newOpenAIFirstOutputHeaderGuard(requestshape.WithTrace(req.Context(), trace), func() {}, time.Now())
	defer guard.close()
	upstream := &blockingOpenAIResponseHeaderUpstream{canceled: make(chan struct{})}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	_, err := svc.doOpenAIUpstream(req.WithContext(ctx), "", &Account{ID: 11, Platform: PlatformOpenAI, Type: AccountTypeAPIKey})
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, guard.stopHeaderWait())
	trace.End("failed")
	got := rows()
	require.Len(t, got, 2)
	require.Equal(t, "timeout", got[0].Get("terminal").Str)
}
