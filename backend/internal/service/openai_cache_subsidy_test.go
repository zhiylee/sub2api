package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const cacheSubsidyTestModel = "gpt-6.3-astra"

// 实测样本仅保留数字。上游 6941，分项合计 8576，总输入的 91% 以内最高完整档为 7605。
const cacheSubsidyTestUsage = `{"input_tokens":8648,"input_tokens_details":{"cached_tokens":6941},"output_tokens":5,"total_tokens":8653,"attribution":{"items":[
{"input_tokens":4130,"cached_tokens":4130},{"input_tokens":3475,"cached_tokens":3475},{"input_tokens":294,"cached_tokens":294},
{"input_tokens":474,"cached_tokens":474},{"input_tokens":56,"cached_tokens":56},{"input_tokens":175,"cached_tokens":147},
{"input_tokens":33,"cached_tokens":0}],"request_fields":{"instructions":{"input_tokens":11,"cached_tokens":0}}}}`

func cacheSubsidyFixture() (*OpenAIGatewayService, *OpenAIRecordUsageInput, *openAIRecordUsageLogRepoStub, *openAIRecordUsageBillingRepoStub) {
	logs := &openAIRecordUsageLogRepoStub{inserted: true}
	bills := &openAIRecordUsageBillingRepoStub{}
	svc := newOpenAIRecordUsageServiceForTest(logs, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	svc.usageBillingRepo = bills
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	account := promptCacheTestAccount()
	account.RateMultiplier = new(0.05)
	account.Extra["quota_limit"] = 50.0
	account.Extra[OpenAIUpstreamFreeFastExtraKey] = true
	account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{cacheSubsidyTestModel: map[string]any{"limit_percent": 91.0, "min_margin_percent": 15.0}}
	group := &Group{ID: 4, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true, RateMultiplier: 0.1, FreeOpenAIFast: true}
	user := &User{ID: 12}
	key := &APIKey{ID: 8, User: user, GroupID: &group.ID, Group: group, Quota: 100, RateLimit5h: 50}
	usage, _ := openAIUsageFromGJSON(gjson.Parse(cacheSubsidyTestUsage))
	return svc, &OpenAIRecordUsageInput{
		Result:  &OpenAIForwardResult{RequestID: "cache_response", Model: cacheSubsidyTestModel, ServiceTier: new("priority"), Usage: usage},
		Account: account, APIKey: key, User: user, PricingAt: time.Now(), APIKeyService: &openAIRecordUsageAPIKeyQuotaStub{},
	}, logs, bills
}

func TestOpenAICacheSubsidySettlement(t *testing.T) {
	for _, sub := range []bool{false, true} {
		t.Run(fmt.Sprint("subscription=", sub), func(t *testing.T) {
			svc, input, logs, bills := cacheSubsidyFixture()
			if sub {
				input.APIKey.Group.SubscriptionType = SubscriptionTypeSubscription
				input.Subscription = &UserSubscription{ID: 15}
			}
			original := []byte(`{"status":"completed","usage":` + cacheSubsidyTestUsage + `}`)
			out := svc.applyCacheBilling(t.Context(), input, "reuse_developer", original)
			require.Equal(t, int64(7605), gjson.GetBytes(out, "usage.input_tokens_details.cached_tokens").Int())
			require.Equal(t, int64(8653), gjson.GetBytes(out, "usage.total_tokens").Int())
			require.Equal(t, int64(6941), gjson.GetBytes(original, "usage.input_tokens_details.cached_tokens").Int())
			require.NotContains(t, string(out), "subsidy")
			require.True(t, input.Result.RequiresMandatoryUsageRecord())
			require.Zero(t, bills.calls)
			// 发送响应后调价不应在异步任务里改变同一轮的金额。
			input.APIKey.Group.RateMultiplier = 0.8
			require.NoError(t, svc.RecordUsage(t.Context(), input))
			require.Equal(t, 1, bills.calls)
			require.Equal(t, 1, logs.calls)
			row, cmd := logs.lastLog, bills.lastCmd
			require.Equal(t, 7605, row.CacheReadTokens)
			require.Equal(t, 1043, row.InputTokens)
			require.Equal(t, row.InputTokens, cmd.InputTokens)
			require.Equal(t, row.CacheReadTokens, cmd.CacheReadTokens)
			require.InDelta(t, 0.0011586, row.ActualCost, 1e-12)
			require.InDelta(t, 0.0023172, *row.ActualCostBeforeDiscount, 1e-12)
			require.InDelta(t, 0.023172, row.TotalCost, 1e-12)
			require.InDelta(t, 0.0166324, *row.AccountStatsCost, 1e-12)
			require.InDelta(t, 0.00083162, cmd.AccountQuotaCost, 1e-12)
			charged := QuantizeUsageBillingAmount(row.ActualCost)
			require.Equal(t, charged, cmd.APIKeyQuotaCost)
			require.Equal(t, charged, cmd.APIKeyRateLimitCost)
			if sub {
				require.Equal(t, charged, cmd.SubscriptionCost)
				require.Zero(t, cmd.BalanceCost)
			} else {
				require.Equal(t, charged, cmd.BalanceCost)
				require.Zero(t, cmd.SubscriptionCost)
			}
			d := row.OpenAICacheDetails
			require.NotNil(t, d)
			require.Equal(t, "valid", d.AttributionStatus)
			require.Equal(t, 6941, d.UpstreamCacheReadTokens)
			require.Equal(t, 8576, *d.AttributedCachedTokens)
			require.Equal(t, 11, *d.InstructionsTokens)
			require.Zero(t, *d.InstructionsCachedTokens)
			require.Equal(t, 664, d.CacheSubsidyTokens)
			require.InDelta(t, 0.00050464, d.CacheSubsidyCost, 1e-12)
			require.Equal(t, QuantizeUsageBillingAmount(*d.CacheSubsidyUpstreamCost), cmd.AccountQuotaCost)
		})
	}
}

func TestOpenAICacheMissingAttributionSettlement(t *testing.T) {
	usage, err := sjson.Delete(cacheSubsidyTestUsage, "attribution")
	require.NoError(t, err)
	body := []byte(`{"response":{"status":"completed","usage":` + usage + `}}`)
	for _, tc := range []struct {
		name          string
		limit, margin int
		rate, charge  float64
		billed        int
	}{
		// 8648 × 95% 向下取整为 8215。另一个上限 91% 对应 7869。
		{"target", 100, 10, 0.03, 0.00069500, 8215},
		{"limit", 91, 10, 0.05, 0.00095796, 7869},
		// 多补 1 个 token 后实付降至 0.00092376，低于采购成本 0.00083162 ÷ 90%。
		{"margin limits tokens", 100, 10, 0.05, 0.00092452, 7913},
		{"no room", 100, 10, 0.10, 0.00166324, 6941},
		{"full margin", 100, 100, 0.05, 0.00166324, 6941},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, input, logs, bills := cacheSubsidyFixture()
			input.Account.RateMultiplier = &tc.rate
			input.Account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{
				cacheSubsidyTestModel: map[string]any{"limit_percent": tc.limit, "min_margin_percent": tc.margin, "missing_attribution_percent": 95},
			}
			out := svc.applyCacheBilling(t.Context(), input, "", body)
			want, err := sjson.SetBytes(body, "response.usage.input_tokens_details.cached_tokens", tc.billed)
			require.NoError(t, err)
			require.JSONEq(t, string(want), string(out))
			require.Equal(t, tc.billed, input.Result.Usage.CacheReadInputTokens)
			require.Equal(t, tc.billed > 6941, input.Result.RequiresMandatoryUsageRecord())
			require.NoError(t, svc.RecordUsage(t.Context(), input))
			row, cmd := logs.lastLog, bills.lastCmd
			require.Equal(t, tc.billed, row.CacheReadTokens)
			require.Equal(t, 8648-tc.billed, row.InputTokens)
			require.Equal(t, row.InputTokens, cmd.InputTokens)
			require.Equal(t, row.CacheReadTokens, cmd.CacheReadTokens)
			require.InDelta(t, tc.charge*20, row.TotalCost, 1e-12)
			require.InDelta(t, tc.charge*2, *row.ActualCostBeforeDiscount, 1e-12)
			require.InDelta(t, 0.0166324, *row.AccountStatsCost, 1e-12)
			require.Equal(t, QuantizeUsageBillingAmount(0.0166324*tc.rate), cmd.AccountQuotaCost)
			require.InDelta(t, tc.charge, row.ActualCost, 1e-12)
			require.Equal(t, tc.charge, cmd.BalanceCost)
			require.Equal(t, tc.charge, cmd.APIKeyQuotaCost)
			require.Equal(t, tc.charge, cmd.APIKeyRateLimitCost)
			d := row.OpenAICacheDetails
			require.Equal(t, "missing", d.AttributionStatus)
			require.Nil(t, d.AttributedCachedTokens)
			require.Equal(t, 6941, d.UpstreamCacheReadTokens)
			require.Equal(t, tc.billed-6941, d.CacheSubsidyTokens)
			require.Equal(t, cmd.AccountQuotaCost, QuantizeUsageBillingAmount(*d.CacheSubsidyUpstreamCost))
			require.InDelta(t, 0.00166324-tc.charge, d.CacheSubsidyCost, 1e-12)
		})
	}
}

func TestOpenAICacheMissingAttributionExclusions(t *testing.T) {
	usage, err := sjson.Delete(cacheSubsidyTestUsage, "attribution")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, field string
		value       any
	}{
		{"legacy rule", "", nil},
		{"disabled", "", 0},
		{"already above target", "", 80},
		{"zero cached", "input_tokens_details.cached_tokens", 0},
		{"duplicate summary", "cached_tokens", 6941},
		{"missing summary", "input_tokens_details", nil},
		{"invalid count", "input_tokens_details.cached_tokens", 6941.5},
		{"mixed", "input_tokens_details.image_tokens", 123},
		{"audio", "output_tokens_details.audio_tokens", 5},
		{"cache creation", "input_tokens_details.cache_write_tokens", 10},
		{"null attribution", "attribution", nil},
		{"valid without gap", "attribution.items", []map[string]int{{"input_tokens": 8648, "cached_tokens": 6941}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, input, _, _ := cacheSubsidyFixture()
			raw := usage
			rule := map[string]any{"limit_percent": 100, "min_margin_percent": 10}
			if tc.field != "" {
				rule["missing_attribution_percent"] = 95
				updated, setErr := sjson.Set(raw, tc.field, tc.value)
				require.NoError(t, setErr)
				raw = updated
			} else if tc.value != nil {
				rule["missing_attribution_percent"] = tc.value
			}
			input.Account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{cacheSubsidyTestModel: rule}
			input.Result.Usage, _ = openAIUsageFromGJSON(gjson.Parse(raw))
			svc.applyCacheBilling(t.Context(), input, "", []byte(`{"usage":`+raw+`}`))
			require.Zero(t, input.Result.cacheDecision.details.CacheSubsidyCost)
			require.False(t, input.Result.RequiresMandatoryUsageRecord())
		})
	}
}

func TestOpenAICacheMissingAttributionEnvelope(t *testing.T) {
	usage, err := sjson.Delete(cacheSubsidyTestUsage, "attribution")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, body string
	}{
		{"nested attribution", `{"usage":` + usage + `,"response":{"usage":` + cacheSubsidyTestUsage + `}}`},
		{"wrapped usage", `{"usage":` + usage + `,"data":{"response":{"usage":` + usage + `}}}`},
		{"image result", `{"response":{"usage":` + usage + `,"output":[{"type":"image_generation_call","result":"image"}]}}`},
		{"tool usage", `{"response":{"usage":` + usage + `,"tool_usage":{"image_gen":{"output_tokens_details":{"image_tokens":5}}}}}`},
		{"image omitted by adapter", `{"usage":` + strings.Replace(usage, `"output_tokens":5`, `"output_tokens":5,"completion_tokens_details":{"image_tokens":5}`, 1) + `}`},
		{"write omitted by adapter", `{"response":{"usage":` + strings.Replace(usage, `"cached_tokens"`, `"cache_write_tokens":10,"cached_tokens"`, 1) + `}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, input, _, _ := cacheSubsidyFixture()
			input.Account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{
				cacheSubsidyTestModel: map[string]any{"limit_percent": 100, "min_margin_percent": 10, "missing_attribution_percent": 95},
			}
			input.Result.OpenAIWSMode = true
			require.Equal(t, tc.body, string(svc.applyCacheBilling(t.Context(), input, "", []byte(tc.body))))
			require.Zero(t, input.Result.cacheDecision.details.CacheSubsidyCost)
		})
	}
}

func TestOpenAICacheProgressUsage(t *testing.T) {
	svc, input, _, _ := cacheSubsidyFixture()
	original := []byte(`{"type":"response.in_progress","response":{"usage":` + cacheSubsidyTestUsage + `}}`)
	var usage OpenAIUsage
	svc.parseSSEUsageBytesWithType(original, "response.in_progress", &usage)
	client := openAIClientProgressUsage(input.Account, cacheSubsidyTestModel, "response.in_progress", original)
	require.False(t, gjson.GetBytes(client, "response.usage.attribution").Exists())
	require.False(t, gjson.GetBytes(client, "response.usage.input_tokens_details.cached_tokens").Exists())
	require.Equal(t, int64(8648), gjson.GetBytes(client, "response.usage.input_tokens").Int())
	require.Equal(t, 6941, usage.CacheReadInputTokens)
	require.Equal(t, original, openAIClientProgressUsage(input.Account, "other", "response.in_progress", original))
	require.Equal(t, original, openAIClientProgressUsage(input.Account, cacheSubsidyTestModel, "response.completed", original))
}

func TestOpenAICacheSubsidyControls(t *testing.T) {
	for _, tc := range []struct {
		name               string
		change             func(*OpenAIRecordUsageInput)
		billed, attributed int
	}{
		{"off", func(i *OpenAIRecordUsageInput) { delete(i.Account.Extra, OpenAICacheSubsidyExtraKey) }, 6941, 8576},
		{"optimization removed", func(i *OpenAIRecordUsageInput) { delete(i.Account.Extra, openAIPromptCacheModelsKey) }, 6941, 8576},
		{"unconfigured model", func(i *OpenAIRecordUsageInput) { i.Result.UpstreamModel = "gpt-6.2-astra" }, 6941, 8576},
		{"missing rate", func(i *OpenAIRecordUsageInput) { i.Account.RateMultiplier = nil }, 6941, 6941},
		{"higher purchase rate", func(i *OpenAIRecordUsageInput) { i.Account.RateMultiplier = new(0.11) }, 6941, 6941},
		{"no upstream discount", func(i *OpenAIRecordUsageInput) { delete(i.Account.Extra, OpenAIUpstreamFreeFastExtraKey) }, 6941, 6941},
		{"no customer discount", func(i *OpenAIRecordUsageInput) { i.APIKey.Group.FreeOpenAIFast = false }, 7605, 7605},
		{"image output", func(i *OpenAIRecordUsageInput) { i.Result.ImageCount = 1 }, 6941, 6941},
		{"writes", func(i *OpenAIRecordUsageInput) { i.Result.Usage.CacheCreationInputTokens = 10 }, 6941, 6941},
		{"margin restricts next item", func(i *OpenAIRecordUsageInput) {
			i.Account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{
				cacheSubsidyTestModel: map[string]any{"limit_percent": 100, "min_margin_percent": 15.0},
			}
		}, 7605, 7605},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, input, _, _ := cacheSubsidyFixture()
			tc.change(input)
			body := []byte(`{"usage":` + cacheSubsidyTestUsage + `}`)
			out := svc.applyCacheBilling(t.Context(), input, "", body)
			require.Equal(t, tc.billed, input.Result.Usage.CacheReadInputTokens)
			require.Equal(t, int64(tc.billed), gjson.GetBytes(out, "usage.input_tokens_details.cached_tokens").Int())
			a := parseOpenAICacheAttribution(gjson.GetBytes(out, "usage"))
			require.Equal(t, tc.attributed, *a.AttributedCachedTokens)
			if tc.attributed == 8576 {
				require.Equal(t, body, out)
			}
			if tc.name == "no customer discount" {
				require.Nil(t, input.Result.cacheDecision.price.actualCostBeforeDiscount)
				require.InDelta(t, 0.0023172, input.Result.cacheDecision.price.cost.ActualCost, 1e-12)
			}
		})
	}
}

type cacheSubsidyRateRepo struct{ UserGroupRateRepository }

func (cacheSubsidyRateRepo) GetByUserAndGroup(ctx context.Context, _, _ int64) (*float64, error) {
	return new(0.065), ctx.Err()
}

func TestOpenAICacheSubsidyAfterDisconnect(t *testing.T) {
	svc, input, logs, _ := cacheSubsidyFixture()
	svc.userGroupRateResolver.repo = cacheSubsidyRateRepo{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	svc.applyCacheBilling(ctx, input, "", []byte(`{"usage":`+cacheSubsidyTestUsage+`}`))
	// 用户专属倍率低于分组默认值，按专属倍率试算时毛利不足。
	require.NoError(t, svc.RecordUsage(t.Context(), input))
	require.Equal(t, 6941, logs.lastLog.CacheReadTokens)
	require.InDelta(t, 0.065, logs.lastLog.RateMultiplier, 1e-12)
}

func TestOpenAICacheSubsidyPrefix(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		summary, middle, billed, lastHit int
	}{
		{"zero summary", 0, 1000, 0, 0},
		{"miss ends prefix", 2000, 0, 2000, 0},
		{"partial hit ends prefix", 2000, 500, 2500, 0},
		{"empty item keeps prefix", 2000, 1000, 4000, 1000},
		{"upstream exceeds prefix", 2500, 0, 2500, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, input, logs, _ := cacheSubsidyFixture()
			payload := fmt.Sprintf(`{"usage":{"input_tokens":10000,"output_tokens":5,"input_tokens_details":{"cached_tokens":%d},
				"attribution":{"items":[
					{"input_tokens":2000,"cached_tokens":2000},{"input_tokens":0,"cached_tokens":0},
					{"input_tokens":1000,"cached_tokens":%d},{"input_tokens":1000,"cached_tokens":1000},
					{"input_tokens":6000,"cached_tokens":0}]}}}`, tc.summary, tc.middle)
			input.Result.Usage, _ = openAIUsageFromGJSON(gjson.Get(payload, "usage"))
			out := svc.applyCacheBilling(t.Context(), input, "", []byte(payload))
			usage := gjson.GetBytes(out, "usage")
			require.Equal(t, int64(tc.lastHit), usage.Get("attribution.items.3.cached_tokens").Int())
			a := parseOpenAICacheAttribution(usage)
			require.Equal(t, "valid", a.Status)
			require.Equal(t, tc.billed, a.CachedTokens)
			require.Equal(t, tc.billed, *a.AttributedCachedTokens)
			require.NoError(t, svc.RecordUsage(t.Context(), input))
			require.Equal(t, tc.billed, logs.lastLog.CacheReadTokens)
			d := logs.lastLog.OpenAICacheDetails
			require.Equal(t, tc.summary, d.UpstreamCacheReadTokens)
			require.Equal(t, 3000+tc.middle, *d.AttributedCachedTokens)
			require.Equal(t, tc.billed-tc.summary, d.CacheSubsidyTokens)
		})
	}
}

func TestOpenAICacheSubsidyInvalidAndFailed(t *testing.T) {
	for _, tc := range []struct {
		field  string
		value  any
		status string
	}{
		{"status", "failed", ""},
		{"status", "incomplete", ""},
		{"usage.attribution.items.0.input_tokens", 4131, "input_mismatch"},
		{"usage.attribution.items.1.cached_tokens", 0, "cached_mismatch"},
		{"usage.input_tokens_details.cached_tokens", nil, "invalid"},
		{"usage.attribution.items.1.cached_tokens", -1, "invalid"},
	} {
		svc, input, _, _ := cacheSubsidyFixture()
		body, err := sjson.Set(`{"usage":`+cacheSubsidyTestUsage+`}`, tc.field, tc.value)
		require.NoError(t, err)
		out := svc.applyCacheBilling(t.Context(), input, "", []byte(body))
		require.Equal(t, 6941, input.Result.Usage.CacheReadInputTokens)
		if tc.status == "" {
			require.Nil(t, input.Result.cacheDecision)
			require.Equal(t, body, string(out))
		} else {
			require.Equal(t, tc.status, input.Result.cacheDecision.details.AttributionStatus)
			require.False(t, gjson.GetBytes(out, "usage.attribution").Exists())
		}
	}
}

func TestOpenAIUpstreamFreeFastIndependent(t *testing.T) {
	for _, tc := range []struct {
		tier           string
		free, upstream bool
		customer, base float64
	}{
		{"priority", true, true, 0.00166324, 0.0166324},
		{"priority", true, false, 0.00166324, 0.0332648},
		{"priority", false, true, 0.00332648, 0.0166324},
		{"priority", false, false, 0.00332648, 0.0332648},
		{"default", false, true, 0.00166324, 0.0166324},
	} {
		svc, input, logs, bills := cacheSubsidyFixture()
		input.Result.ServiceTier = &tc.tier
		input.APIKey.Group.FreeOpenAIFast = tc.free
		input.Account.Extra[OpenAIUpstreamFreeFastExtraKey] = tc.upstream
		delete(input.Account.Extra, OpenAICacheSubsidyExtraKey)
		require.NoError(t, svc.RecordUsage(t.Context(), input))
		require.InDelta(t, tc.customer, logs.lastLog.ActualCost, 1e-12)
		require.InDelta(t, tc.base*0.05, bills.lastCmd.AccountQuotaCost, 1e-12)
		require.False(t, upstreamBillsOpenAIFastAtStandard(input.Account, "ultrafast"))
	}
}

func TestOpenAICacheSubsidyHTTP(t *testing.T) {
	missing, err := sjson.Delete(cacheSubsidyTestUsage, "attribution")
	require.NoError(t, err)
	t.Run("valid", func(t *testing.T) {
		testOpenAICacheSubsidyHTTP(t, cacheSubsidyTestUsage, 7605, 0.0011586)
	})
	t.Run("missing", func(t *testing.T) {
		testOpenAICacheSubsidyHTTP(t, missing, 7783, 0.00102332)
	})
}

func testOpenAICacheSubsidyHTTP(t *testing.T, usage string, billed int, charge float64) {
	for _, tc := range []struct {
		path                         string
		stream, passthrough, rawJSON bool
	}{
		{"/v1/responses", false, false, true}, {"/v1/responses", false, true, true},
		{"/v1/responses", false, false, false}, {"/v1/responses", false, true, false},
		{"/v1/responses", true, false, false}, {"/v1/responses", true, true, false},
		{"/v1/chat/completions", true, false, false}, {"/v1/chat/completions", false, false, false},
		{"/v1/messages", true, false, false}, {"/v1/messages", false, false, false},
	} {
		t.Run(fmt.Sprintf("%s_stream=%t_passthrough=%t_json=%t", tc.path, tc.stream, tc.passthrough, tc.rawJSON), func(t *testing.T) {
			svc, input, logs, _ := cacheSubsidyFixture()
			input.Account.Extra["openai_passthrough"] = tc.passthrough
			input.Account.Extra[OpenAICacheSubsidyExtraKey] = map[string]any{
				cacheSubsidyTestModel: map[string]any{"limit_percent": 91, "min_margin_percent": 15, "missing_attribution_percent": 90},
			}
			body := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","stream":%t,"input":[{"role":"developer","content":"test"},{"role":"user","content":"hello"}]}`, tc.stream))
			if tc.path != "/v1/responses" {
				body = []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","stream":%t,"max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`, tc.stream))
			}
			upstream := instructionsEchoUpstream("null")
			payload := strings.Replace(instructionsEchoUpstreamSSE("null"), `{"input_tokens":11,"output_tokens":5,"total_tokens":16}`, strings.ReplaceAll(usage, "\n", ""), 1)
			if tc.path == "/v1/responses" && tc.stream {
				payload = strings.Replace(payload, `"status":"in_progress"`, `"status":"in_progress","usage":{"input_tokens":8648,"input_tokens_details":{"cached_tokens":6941}}`, 1)
			}
			if tc.path == "/v1/responses" && !tc.stream && !tc.rawJSON && !gjson.Get(usage, "attribution").Exists() {
				// 部分兼容上游把 usage 放在终态事件的外层。
				payload = strings.Replace(payload, `,"usage":`+usage+`}}`, `},"usage":`+usage+`}`, 1)
			}
			if tc.rawJSON {
				_, terminal, ok := extractOpenAISSETerminalEvent(payload)
				require.True(t, ok)
				payload = gjson.GetBytes(terminal, "response").Raw
				upstream.resp.Header.Set("Content-Type", "application/json")
			}
			upstream.resp.Body = io.NopCloser(strings.NewReader(payload))
			svc.httpUpstream = upstream
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			BeginOpenAICacheBilling(c, t.Context(), input.Account, input.APIKey, ChannelUsageFields{}, input.PricingAt)
			var err error
			switch tc.path {
			case "/v1/messages":
				input.Result, err = svc.ForwardAsAnthropic(t.Context(), c, input.Account, body, "stable", cacheSubsidyTestModel)
			case "/v1/chat/completions":
				input.Result, err = svc.ForwardAsChatCompletions(t.Context(), c, input.Account, body, "stable", cacheSubsidyTestModel)
			default:
				input.Result, err = svc.Forward(t.Context(), c, input.Account, body)
			}
			require.NoError(t, err)
			require.NotNil(t, input.Result.cacheDecision)
			require.Equal(t, billed, input.Result.Usage.CacheReadInputTokens)
			response := rec.Body.String()
			if tc.path == "/v1/messages" {
				require.Contains(t, response, fmt.Sprintf(`"cache_read_input_tokens":%d`, billed))
				require.Contains(t, response, fmt.Sprintf(`"input_tokens":%d`, 8648-billed))
			} else {
				require.Contains(t, response, fmt.Sprintf(`"cached_tokens":%d`, billed))
			}
			if tc.path == "/v1/responses" {
				require.Equal(t, "reuse_developer", input.Result.cacheDecision.details.PromptCacheRule)
				require.Equal(t, gjson.Get(usage, "attribution").Exists(), strings.Contains(response, `"attribution"`))
				require.NotContains(t, response, `"cached_tokens":294`)
			}
			require.NotContains(t, response, "cache_subsidy")
			require.NotContains(t, response, `"cached_tokens":6941`)
			require.NotContains(t, response, `"cache_read_input_tokens":6941`)
			require.NoError(t, svc.RecordUsage(t.Context(), input))
			require.Equal(t, billed, logs.lastLog.CacheReadTokens)
			require.Equal(t, 6941, logs.lastLog.OpenAICacheDetails.UpstreamCacheReadTokens)
			require.InDelta(t, charge, logs.lastLog.ActualCost, 1e-12)
		})
	}
}

func TestOpenAICacheSubsidySettings(t *testing.T) {
	_, input, _, _ := cacheSubsidyFixture()
	account := input.Account
	require.NoError(t, validateOpenAIBillingExtra(account.Extra))
	for _, key := range []string{"limit_percent", "min_margin_percent", "missing_attribution_percent"} {
		for _, value := range []any{nil, "15", false, 91.01, 101, -1} {
			rule := map[string]any{"limit_percent": 91, "min_margin_percent": 15}
			rule[key] = value
			require.Error(t, validateOpenAIBillingExtra(map[string]any{OpenAICacheSubsidyExtraKey: map[string]any{cacheSubsidyTestModel: rule}}))
		}
	}
	require.Error(t, validateOpenAIBillingExtra(map[string]any{OpenAIUpstreamFreeFastExtraKey: 1}))
	require.Error(t, validateOpenAIBillingExtra(map[string]any{OpenAIPromptCacheLegacyCompatExtraKey: "false"}))
	require.NoError(t, validateOpenAIBillingExtra(map[string]any{OpenAIPromptCacheLegacyCompatExtraKey: false}))
	require.Empty(t, OpenAIPromptCacheModelUpdates(account, nil)[OpenAICacheSubsidyExtraKey])
	require.NotEmpty(t, account.Extra[OpenAICacheSubsidyExtraKey])
}

func TestCompatCacheSubsidySkipsImagesOnlyReportedBeforeTerminal(t *testing.T) {
	svc, input, _, _ := cacheSubsidyFixture()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	BeginOpenAICacheBilling(c, t.Context(), input.Account, input.APIKey, ChannelUsageFields{}, input.PricingAt)
	billing := httpCacheBilling(c)
	billing.prepare(cacheSubsidyTestModel, "", "", "reuse_developer", nil, nil)
	stream := "data: " + `{"type":"response.output_item.done","output_index":0,"item":{"id":"img","type":"image_generation_call","status":"completed","result":"aGVsbG8="}}` + "\n\n" +
		"data: " + `{"type":"response.completed","response":{"id":"resp","status":"completed","output":[],"usage":` + strings.ReplaceAll(cacheSubsidyTestUsage, "\n", "") + `}}` + "\n\n"
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(stream))}
	_, usage, _, _, _, _, images, err := svc.readOpenAICompatBufferedTerminalWithImages(resp, c, input.Account, "test", "resp")
	require.NoError(t, err)
	require.Equal(t, 1, images.Count())
	require.Equal(t, 6941, usage.CacheReadInputTokens)
	require.NotNil(t, billing.result.cacheDecision)
	require.Nil(t, billing.result.cacheDecision.price)
}
