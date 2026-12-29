package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	wsPromptCacheModel = "gpt-6.3-astra"
	wsPromptCacheFirst = `{"type":"response.create","model":"gpt-6.3-astra","input":[{"role":"user","content":"one"}]}`
	wsPromptCacheNext  = `{"type":"response.create","previous_response_id":"resp_1","input":[{"role":"user","content":"two"}]}`
)

func wsPromptCacheAccount(mode string) *Account {
	account := passthroughLifecycleAccount()
	account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
	account.Extra[openAIPromptCacheModelsKey] = []string{wsPromptCacheModel}
	return account
}

func wsPromptCacheEcho(id int) string {
	return fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_%d","model":"gpt-6.3-astra","status":"completed","instructions":%q,"input":[{"role":"developer","content":"injected"}],"output":[],"usage":{"input_tokens":55,"output_tokens":1}}}`, id, openAIPromptCacheInstructions)
}

func TestOpenAIWSPromptCacheContinuation(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	account := wsPromptCacheAccount(OpenAIWSIngressModeCtxPool)
	account.Extra[openAIPromptCacheModelsKey] = []string{wsPromptCacheModel, "gpt-6.2-astra"}
	var cache openAIWSPromptCache
	prepare := func(body string) string {
		return string(cache.prepare(c, account, wsPromptCacheModel, []byte(body), []byte(body)))
	}
	require.Equal(t, wsPromptCacheNext, prepare(wsPromptCacheNext))
	prepare(wsPromptCacheFirst)
	cache.restore([]byte(wsPromptCacheEcho(1)))
	out := prepare(wsPromptCacheNext)
	require.Equal(t, openAIPromptCacheInstructions, gjson.Get(out, "instructions").Str)
	require.Equal(t, out, prepare(wsPromptCacheNext))
	cache.restore([]byte(wsPromptCacheEcho(2)))
	const custom = `{"type":"response.create","previous_response_id":"resp_2","instructions":"Use French.","input":"trois"}`
	require.Equal(t, custom, prepare(custom))
	cache.restore([]byte(wsPromptCacheEcho(3)))
	next := strings.ReplaceAll(wsPromptCacheNext, "resp_1", "resp_3")
	require.Equal(t, openAIPromptCacheInstructions, gjson.Get(prepare(next), "instructions").Str)
	cache.restore([]byte(wsPromptCacheEcho(4)))
	changed := []byte(strings.ReplaceAll(wsPromptCacheNext, "resp_1", "resp_4"))
	require.Equal(t, changed, cache.prepare(c, account, "gpt-6.2-astra", changed, changed))
}

func TestOpenAIWSPromptCacheIngress(t *testing.T) {
	for _, mode := range []string{OpenAIWSIngressModeCtxPool, OpenAIWSIngressModePassthrough, OpenAIWSIngressModeHTTPBridge} {
		t.Run(mode, func(t *testing.T) {
			account := wsPromptCacheAccount(mode)
			cfg := passthroughLifecycleConfig()
			cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
			cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
			cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
			captured := &openAIWSCaptureConn{}
			httpCapture := &httpUpstreamRecorder{}
			staged := newStagedPassthroughConn()
			svc := newPassthroughLifecycleService(cfg, staged)
			svc.httpUpstream = httpCapture
			svc.openaiWSPool = newOpenAIWSConnPool(cfg)
			defer svc.openaiWSPool.Close()
			svc.openaiWSPool.setClientDialerForTest(&openAIWSCaptureDialer{conn: captured})
			for id := 1; id <= 2; id++ {
				event := wsPromptCacheEcho(id)
				captured.events = append(captured.events, []byte(event))
				httpCapture.responses = append(httpCapture.responses, &http.Response{
					StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader("data: " + event + "\n\n")),
				})
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			server, result := startPassthroughLifecycleServer(t, ctx, svc, account)
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, wsPromptCacheFirst)
			defer func() { _ = client.CloseNow() }()
			var writes [][]byte
			for i, raw := range []string{wsPromptCacheFirst, wsPromptCacheNext} {
				if i > 0 {
					require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(raw)))
				}
				if mode == OpenAIWSIngressModePassthrough {
					writes = append(writes, requirePassthroughUpstreamWrite(t, staged, 3*time.Second))
					staged.Send(wsPromptCacheEcho(i + 1))
				}
				event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
				require.Equal(t, "null", gjson.GetBytes(event, "response.instructions").Raw, string(event))
				require.JSONEq(t, gjson.Get(raw, "input").Raw, gjson.GetBytes(event, "response.input").Raw)
			}
			require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
			select {
			case err := <-result:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			switch mode {
			case OpenAIWSIngressModeHTTPBridge:
				writes = httpCapture.bodies
			case OpenAIWSIngressModeCtxPool:
				for _, m := range captured.writes {
					writes = append(writes, payloadAsJSONBytes(m))
				}
			}
			require.Len(t, writes, 2)
			for i, body := range writes {
				require.Equal(t, openAIPromptCacheInstructions, gjson.GetBytes(body, "instructions").Str)
				if i == 1 && mode != OpenAIWSIngressModeHTTPBridge {
					require.Equal(t, "resp_1", gjson.GetBytes(body, "previous_response_id").Str)
					require.JSONEq(t, gjson.Get(wsPromptCacheNext, "input").Raw, gjson.GetBytes(body, "input").Raw)
				} else {
					require.Len(t, gjson.GetBytes(body, "input").Array(), 2+i)
					require.Equal(t, "developer", gjson.GetBytes(body, "input.0.role").Str)
					require.Equal(t, openAIPromptCacheTemplate(wsPromptCacheModel), gjson.GetBytes(body, "input.0.content.0.text").Str)
				}
			}
		})
	}
}

func TestOpenAIWSPromptCacheHTTPForward(t *testing.T) {
	account := wsPromptCacheAccount(OpenAIWSIngressModeCtxPool)
	account.Extra["responses_websockets_v2_enabled"] = true
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			cfg := newOpenAIWSV2TestConfig()
			captured := &openAIWSCaptureConn{events: [][]byte{[]byte(wsPromptCacheEcho(1))}}
			svc := newPassthroughLifecycleService(cfg, nil)
			svc.openaiWSPool = newOpenAIWSConnPool(cfg)
			defer svc.openaiWSPool.Close()
			svc.openaiWSPool.setClientDialerForTest(&openAIWSCaptureDialer{conn: captured})
			result, err := svc.Forward(context.Background(), c, account, []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","input":"one","previous_response_id":null,"stream":%t}`, stream)))
			require.NoError(t, err)
			require.True(t, result.OpenAIWSMode)
			require.Equal(t, 55, result.Usage.InputTokens)
			require.Equal(t, openAIPromptCacheInstructions, captured.lastWrite["instructions"])
			require.Equal(t, "developer", gjson.GetBytes(payloadAsJSONBytes(captured.lastWrite), "input.0.role").Str)
			require.Contains(t, rec.Body.String(), `"input":"one"`)
			require.Contains(t, rec.Body.String(), `"instructions":null`)
		})
	}
}
