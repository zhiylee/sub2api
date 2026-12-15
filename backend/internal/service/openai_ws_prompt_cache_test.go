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
	"github.com/tidwall/sjson"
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
	usage := `{"input_tokens":100,"output_tokens":1,"input_tokens_details":{"cached_tokens":25},"attribution":{"items":[{"input_tokens":80,"cached_tokens":80},{"input_tokens":20,"cached_tokens":15}]}}`
	kind := "response.completed"
	if id == 2 {
		kind = "response.done"
		// 同一连接的第二轮只报汇总，不能沿用首轮的分项或补贴量。
		usage = `{"input_tokens":100,"output_tokens":1,"input_tokens_details":{"cached_tokens":25}}`
	}
	return fmt.Sprintf(`{"type":%q,"response":{"id":"resp_%d","model":"gpt-6.3-astra","status":"completed","instructions":%q,"input":[{"role":"developer","content":"injected"}],"output":[],"usage":%s}}`, kind, id, openAIPromptCacheInstructions, usage)
}

func setupWSPromptCachePricing(svc *OpenAIGatewayService, account *Account, subsidy bool) {
	svc.cfg.Default.RateMultiplier = 1
	svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		wsPromptCacheModel: {InputCostPerToken: 5e-6, CacheReadInputTokenCost: 0.5e-6, OutputCostPerToken: 20e-6},
	}})
	account.RateMultiplier = new(0.05)
	if subsidy {
		account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{
			wsPromptCacheModel: map[string]any{"limit_percent": 91, "min_margin_percent": 15, "missing_attribution_percent": 90},
		}
	}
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
	for _, tc := range []struct {
		mode    string
		subsidy bool
	}{
		{OpenAIWSIngressModeCtxPool, false}, {OpenAIWSIngressModeCtxPool, true},
		{OpenAIWSIngressModePassthrough, false}, {OpenAIWSIngressModePassthrough, true},
		{OpenAIWSIngressModeHTTPBridge, false}, {OpenAIWSIngressModeHTTPBridge, true},
	} {
		mode := tc.mode
		t.Run(fmt.Sprintf("%s/subsidy_%t", mode, tc.subsidy), func(t *testing.T) {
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
			setupWSPromptCachePricing(svc, account, tc.subsidy)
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
			var turns []*OpenAIForwardResult
			billingInput := func(turn int, result *OpenAIForwardResult) *OpenAIRecordUsageInput {
				return &OpenAIRecordUsageInput{Account: account, APIKey: &APIKey{ID: 1}, User: &User{ID: 2}, Result: result}
			}
			server, result := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, func(*gin.Context) *OpenAIWSIngressHooks {
				return &OpenAIWSIngressHooks{
					CacheBilling: billingInput,
					AfterTurn:    func(turn int, result *OpenAIForwardResult, err error) { turns = append(turns, result) },
				}
			})
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, wsPromptCacheFirst)
			defer func() { _ = client.CloseNow() }()
			var writes [][]byte
			var billed [2]int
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
				usage := gjson.GetBytes(event, "response.usage")
				billed[i] = int(usage.Get("input_tokens_details.cached_tokens").Int())
				switch {
				case !tc.subsidy:
					require.JSONEq(t, gjson.Get(wsPromptCacheEcho(i+1), "response.usage").Raw, usage.Raw)
				case i == 0:
					require.Equal(t, 80, billed[i])
					require.Equal(t, "0", usage.Get("attribution.items.1.cached_tokens").Raw)
				default:
					require.Equal(t, 90, billed[i])
					require.False(t, usage.Get("attribution").Exists())
				}
			}
			require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
			select {
			case err := <-result:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			require.Len(t, turns, 2)
			logs, bills := &openAIRecordUsageLogRepoStub{inserted: true}, &openAIRecordUsageBillingRepoStub{}
			svc.usageLogRepo, svc.usageBillingRepo, svc.deferredService = logs, bills, &DeferredService{}
			for i, result := range turns {
				require.NotNil(t, result)
				require.NotNil(t, result.cacheDecision)
				details := result.cacheDecision.details
				rule := "fill_template"
				if i == 1 && mode != OpenAIWSIngressModeHTTPBridge {
					rule = "continuation"
				}
				require.Equal(t, rule, details.PromptCacheRule)
				require.Equal(t, 25, details.UpstreamCacheReadTokens)
				require.Equal(t, billed[i], result.Usage.CacheReadInputTokens)
				require.Equal(t, billed[i]-25, details.CacheSubsidyTokens)
				if i == 0 {
					require.Equal(t, 95, *details.AttributedCachedTokens)
				} else {
					require.Equal(t, "missing", details.AttributionStatus)
					require.Nil(t, details.AttributedCachedTokens)
				}
				if tc.subsidy {
					require.NotNil(t, result.cacheDecision.price)
					require.NoError(t, svc.RecordUsage(t.Context(), billingInput(i+1, result)))
					require.Equal(t, billed[i], logs.lastLog.CacheReadTokens)
					require.Equal(t, billed[i], bills.lastCmd.CacheReadTokens)
					require.Equal(t, 100-billed[i], bills.lastCmd.InputTokens)
				}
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
	outer, err := sjson.Delete(wsPromptCacheEcho(2), "response.usage")
	require.NoError(t, err)
	outer, err = sjson.SetRaw(outer, "usage", gjson.Get(wsPromptCacheEcho(2), "response.usage").Raw)
	require.NoError(t, err)
	for _, tc := range []struct {
		stream bool
		event  string
		billed int
	}{
		{false, wsPromptCacheEcho(1), 80}, {true, wsPromptCacheEcho(1), 80},
		{false, outer, 90}, {true, outer, 90},
	} {
		t.Run(fmt.Sprintf("stream=%t/billed=%d", tc.stream, tc.billed), func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			cfg := newOpenAIWSV2TestConfig()
			captured := &openAIWSCaptureConn{events: [][]byte{
				[]byte(`{"type":"response.in_progress","usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":25}}}`),
				[]byte(tc.event),
			}}
			svc := newPassthroughLifecycleService(cfg, nil)
			setupWSPromptCachePricing(svc, account, true)
			BeginOpenAICacheBilling(c, t.Context(), account, &APIKey{ID: 1, User: &User{ID: 2}}, ChannelUsageFields{}, time.Now())
			svc.openaiWSPool = newOpenAIWSConnPool(cfg)
			defer svc.openaiWSPool.Close()
			svc.openaiWSPool.setClientDialerForTest(&openAIWSCaptureDialer{conn: captured})
			result, err := svc.Forward(context.Background(), c, account, []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","input":"one","previous_response_id":null,"stream":%t}`, tc.stream)))
			require.NoError(t, err)
			require.True(t, result.OpenAIWSMode)
			require.Equal(t, 100, result.Usage.InputTokens)
			require.Equal(t, tc.billed, result.Usage.CacheReadInputTokens)
			require.NotNil(t, result.cacheDecision)
			require.Equal(t, "fill_template", result.cacheDecision.details.PromptCacheRule)
			require.Contains(t, rec.Body.String(), fmt.Sprintf(`"input_tokens_details":{"cached_tokens":%d}`, tc.billed))
			require.NotContains(t, rec.Body.String(), `"cached_tokens":25`)
			require.Equal(t, openAIPromptCacheInstructions, captured.lastWrite["instructions"])
			require.Equal(t, "developer", gjson.GetBytes(payloadAsJSONBytes(captured.lastWrite), "input.0.role").Str)
			require.Contains(t, rec.Body.String(), `"input":"one"`)
			require.Contains(t, rec.Body.String(), `"instructions":null`)
		})
	}
}
