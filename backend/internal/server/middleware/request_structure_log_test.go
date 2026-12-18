package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestRequestStructureHTTP(t *testing.T) {
	batch := make(chan []byte, 2)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer demo-token" {
			w.WriteHeader(403)
			return
		}
		body, _ := io.ReadAll(r.Body)
		batch <- body
		w.WriteHeader(204)
	}))
	defer sink.Close()
	stop := requestshape.Start(sink.URL, "demo-token", "test", "test")
	defer stop()
	requestshape.Apply(requestshape.Settings{Enabled: true, Scope: "selected_groups", GroupIDs: []int64{17}, CaptureInstructions: true, InstructionScope: "all"})
	r := gin.New()
	const original = `{"model":"test-1","instructions":"original instruction","input":[{"role":"user","content":"SECRET"}],"stream":true,"previous_response_id":"resp_prev","prompt_cache_\u006bey":"  original  "}`
	const outbound = `{"model":"test-2","instructions":"outbound instruction","input":"SECRET","stream":true,"prompt_cache_key":"sent"}`
	const event = "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_test\",\"usage\":{\"input_tokens\":8}}}\n\n"
	r.POST("/v1/responses", ClientRequestID(), func(c *gin.Context) {
		id := int64(17)
		c.Set(string(ContextKeyAPIKey), &service.APIKey{ID: 13, UserID: 11, GroupID: &id, Key: "SECRET"})
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.RequestID, "ops-test"))
	}, WithRequestStructureLog(GroupModelAllowlist()), RejectConflictingRequestFields(), func(c *gin.Context) {
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		require.NoError(t, err)
		require.Equal(t, original, string(body))
		for i := 1; i <= 2; i++ {
			req, err := http.NewRequestWithContext(c.Request.Context(), "POST", "https://example.org/v1/responses?key=SECRET", bytes.NewReader([]byte(outbound)))
			require.NoError(t, err)
			span := requestshape.HTTPAttempt(req, int64(i), 2)
			require.NotNil(t, span)
			require.Nil(t, requestshape.HTTPAttempt(span.MarkHTTP(req), int64(i), 2))
			raw, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, outbound, string(raw))
			status, mime, data := 429, "application/json", `{"error":{"type":"rate_limit_error","message":"SECRET"}}`
			if i == 2 {
				status, mime, data = 200, "text/event-stream", event
			}
			resp := &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{mime}}, Body: io.NopCloser(strings.NewReader(data))}
			span.WrapHTTP(resp, nil, "req_demo")
			raw, err = io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, data, string(raw))
		}
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = c.Writer.WriteString("data: {\"type\":\"response.output_text.delta\",\"delta\":\"SECRET\"}\n\n")
		_, _ = c.Writer.Write([]byte(event))
	})
	run := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer SECRET")
		req.Header.Set("Session-Id", "raw-id")
		req.Header.Set("User-Agent", "codex_cli_rs/1.2.3 (test)")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	rec := run(original)
	require.Equal(t, 200, rec.Code)
	require.Contains(t, rec.Body.String(), "SECRET")
	require.Equal(t, 400, run(`{"instructions":"SECRET","model":"SECRET","MODEL":"SECRET"}`).Code)
	stop()
	require.Len(t, batch, 1)
	p := <-batch
	require.True(t, json.Valid(p))
	require.NotContains(t, string(p), "SECRET")
	rows := gjson.ParseBytes(p).Array()
	require.Len(t, rows, 4)
	require.Equal(t, "ops-test", rows[3].Get("ops_request_id").Str)
	require.Equal(t, "failed", rows[3].Get("terminal").Str)
	rows = rows[:3]
	sort.Slice(rows, func(i, j int) bool { return rows[i].Get("attempt_no").Int() < rows[j].Get("attempt_no").Int() })
	for i, row := range rows {
		require.Equal(t, rows[0].Get("trace_id").Str, row.Get("trace_id").Str)
		require.Equal(t, "client:"+rec.Header().Get("X-Client-Request-ID"), row.Get("request_id").Str)
		require.Equal(t, []string{"original instruction", "outbound instruction", "outbound instruction"}[i],
			gjson.Get(row.Get("shape_data").Str, "instruction_data.0.text").Str)
		require.Equal(t, []string{"completed", "rate_limited", "completed"}[i], row.Get("terminal").Str)
		require.Equal(t, []string{"  original  ", "sent", "sent"}[i], row.Get("prompt_cache_key").Str)
		require.Equal(t, []string{"sse", "json", "sse"}[i], row.Get("response_transport").Str)
		require.Empty(t, row.Get("ops_request_id").Str)
	}
	require.Equal(t, "raw-id", rows[0].Get("session_id").Str)
	require.Equal(t, "resp_prev", rows[0].Get("previous_response_id").Str)
	require.Equal(t, "Codex CLI", rows[0].Get("client_name").Str)
	require.Equal(t, "1.2.3", rows[0].Get("client_version").Str)
	require.EqualValues(t, 2, rows[0].Get("final_attempt_no").Int())
	require.EqualValues(t, 8, rows[0].Get("client_input_tokens").Int())
	require.EqualValues(t, 8, rows[2].Get("upstream_input_tokens").Int())
	require.NotZero(t, rows[0].Get("first_visible_ms").Int())
}
