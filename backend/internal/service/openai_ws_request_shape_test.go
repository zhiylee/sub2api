package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func captureWSShapeRows(t *testing.T) func() []gjson.Result {
	t.Helper()
	var mu sync.Mutex
	var rows []gjson.Result
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !gjson.ValidBytes(body) {
			t.Error("invalid shape batch")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		rows = append(rows, gjson.ParseBytes(body).Array()...)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(sink.Close)
	stop := requestshape.Start(sink.URL, "demo", "test", "test")
	t.Cleanup(stop)
	requestshape.Apply(requestshape.Settings{Enabled: true, Scope: "all"})
	return func() []gjson.Result {
		stop()
		mu.Lock()
		defer mu.Unlock()
		for _, row := range rows {
			require.NotContains(t, row.Raw, "private-content")
		}
		return rows
	}
}

func TestOpenAIWSRequestLogTurns(t *testing.T) {
	const first = `{"type":"response.create","instructions":"first rule","model":"gpt-5.1","input":"private-content","prompt_cache_key":"first"}`
	const second = `{"type":"response.create","instructions":"second rule","model":"gpt-5.1","input":"private-content","prompt_cache_key":"second"}`
	const completed = `{"type":"response.completed","response":{"id":"resp_one","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"private-content"}]}],"usage":{"input_tokens":2,"output_tokens":1}}}`
	for _, mode := range []string{OpenAIWSIngressModePassthrough, OpenAIWSIngressModeCtxPool, OpenAIWSIngressModeHTTPBridge} {
		t.Run(mode, func(t *testing.T) {
			rows := captureWSShapeRows(t)
			requestshape.Apply(requestshape.Settings{Enabled: true, Scope: "all", CaptureInstructions: true, InstructionScope: "all"})
			cfg := passthroughLifecycleConfig()
			upstream := newStagedPassthroughConn()
			svc := newPassthroughLifecycleService(cfg, upstream)
			account := passthroughLifecycleAccount()
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
			if mode == OpenAIWSIngressModeCtxPool {
				svc.openaiWSPool = newOpenAIWSConnPool(cfg)
				svc.openaiWSPool.setClientDialerForTest(&stagedPassthroughDialer{conn: upstream})
				defer svc.openaiWSPool.Close()
			}
			messages := []string{completed, strings.Replace(completed, "resp_one", "resp_two", 1)}
			if mode == OpenAIWSIngressModeHTTPBridge {
				recorder := &httpUpstreamRecorder{}
				for _, msg := range messages {
					recorder.responses = append(recorder.responses, &http.Response{
						Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader("data: " + msg + "\n\n")),
					})
				}
				svc.httpUpstream = recorder
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			server, result := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
				return &OpenAIWSIngressHooks{RequestLog: NewOpenAIWSRequestLog(c, 42, 43, []byte(first))}
			})
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, first)
			defer func() { _ = client.CloseNow() }()
			for i, msg := range messages {
				if i == 1 {
					require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(second)))
				}
				if mode == OpenAIWSIngressModePassthrough {
					requirePassthroughUpstreamWrite(t, upstream, 3*time.Second)
				}
				if mode != OpenAIWSIngressModeHTTPBridge {
					upstream.Send(msg)
				}
				frame, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
				require.Equal(t, gjson.Get(msg, "response.id").Str, gjson.GetBytes(frame, "response.id").Str)
			}
			_ = client.Close(coderws.StatusNormalClosure, "done")
			select {
			case err := <-result:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("websocket did not close")
			}

			got := rows()
			require.Len(t, got, 4)
			traces := map[string]string{}
			for _, row := range got {
				id := row.Get("response_id").Str
				require.Contains(t, []string{"resp_one", "resp_two"}, id)
				require.Equal(t, "completed", row.Get("terminal").Str)
				require.NotEmpty(t, row.Get("response_shape_data").Str)
				if row.Get("attempt_no").Int() == 0 {
					require.Equal(t, id, row.Get("request_id").Str)
					require.Equal(t, map[string]string{"resp_one": "first rule", "resp_two": "second rule"}[id],
						gjson.Get(row.Get("shape_data").Str, "instruction_data.0.text").Str)
					require.Equal(t, map[string]string{"resp_one": "first", "resp_two": "second"}[id], row.Get("prompt_cache_key").Str)
				}
				trace := row.Get("trace_id").Str
				require.NotEmpty(t, trace)
				if prev := traces[id]; prev != "" {
					require.Equal(t, prev, trace)
				}
				traces[id] = trace
			}
			require.Len(t, traces, 2)
			require.NotEqual(t, traces["resp_one"], traces["resp_two"])
		})
	}
}

func TestOpenAIWSRequestLogDisconnectAndRetry(t *testing.T) {
	rows := captureWSShapeRows(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	body := []byte(`{"type":"response.create","input":"private-content"}`)
	log := NewOpenAIWSRequestLog(c, 42, 43, body)
	old := openAIWSShapeAttempt(log.trace(), &Account{ID: 10}, nil)
	old.Request(body, "responses_ws")
	old.End("timeout")
	next := openAIWSShapeAttempt(log.trace(), &Account{ID: 11}, nil)
	next.Request(body, "responses_ws")
	log.wrote(nil, io.EOF)
	next.Observe([]byte(`{"type":"response.completed","response":{"id":"resp_2","usage":{"input_tokens":21}}}`))
	next.End("")
	log.FinishTurn()
	got := rows()
	require.Len(t, got, 3)
	for _, row := range got {
		require.Equal(t, got[0].Get("trace_id").Str, row.Get("trace_id").Str)
		require.Equal(t, []string{"client_disconnected", "timeout", "completed"}[row.Get("attempt_no").Int()], row.Get("terminal").Str)
	}
}

func TestOpenAIWSRequestLogHTTPToWS(t *testing.T) {
	rows := captureWSShapeRows(t)
	cfg := newWSFailLoudTestConfig()
	svc := newPassthroughLifecycleService(cfg, nil)
	svc.openaiWSPool = newOpenAIWSConnPool(cfg)
	defer svc.openaiWSPool.Close()
	svc.openaiWSPool.setClientDialerForTest(&openAIWSCaptureDialer{conn: &openAIWSCaptureConn{
		events: [][]byte{[]byte(`{"type":"response.completed","response":{"id":"resp_http","model":"gpt-5.1","status":"completed","usage":{"input_tokens":3,"output_tokens":2}}}`)},
	}})
	account := passthroughLifecycleAccount()
	account.Extra = map[string]any{"responses_websockets_v2_enabled": true}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx := c.Request.Context()
	trace := requestshape.Begin(c.Request, 8, 9, 10, "/v1/responses")
	ctx = requestshape.WithTrace(ctx, trace)
	c.Request = c.Request.WithContext(ctx)
	body := []byte(`{"model":"gpt-5.1","stream":false,"input":"private-content","prompt_cache_key":"prompt_http"}`)
	trace.Ingress().KnownRequest(body, "responses_http")
	res, err := svc.Forward(ctx, c, account, body)
	require.NoError(t, err)
	require.True(t, res.OpenAIWSMode)
	trace.End("completed")
	got := rows()
	require.Len(t, got, 2)
	require.Equal(t, "responses_ws", got[0].Get("protocol").Str)
	require.Equal(t, "prompt_http", got[0].Get("prompt_cache_key").Str)
	require.Equal(t, "resp_http", got[0].Get("request_id").Str)
	require.Equal(t, "resp_http", got[1].Get("request_id").Str)
	require.Equal(t, int64(3), got[0].Get("upstream_input_tokens").Int())
	require.Equal(t, got[0].Get("trace_id").Str, got[1].Get("trace_id").Str)
}
