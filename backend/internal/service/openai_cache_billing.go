package service

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const openAIHTTPCacheBillingKey = "openai_http_cache_billing"

var openAIResponseUsagePaths = [...]string{"usage", "response.usage", "data.usage", "data.response.usage"}

func openAIResponseUsagePath(payload []byte) (string, gjson.Result) {
	for _, path := range openAIResponseUsagePaths {
		if raw := gjson.GetBytes(payload, path); raw.IsObject() {
			return path, raw
		}
	}
	return "", gjson.Result{}
}

// RequiresMandatoryUsageRecord 让媒体、搜索和已下发的缓存补贴在记账队列溢出时同步结算。
func (r *OpenAIForwardResult) RequiresMandatoryUsageRecord() bool {
	return r != nil && (r.ImageCount > 0 || r.VideoCount > 0 || r.SearchCount > 0 || r.WebSearchCalls > 0 ||
		r.AudioUsage != nil || (r.cacheDecision != nil && r.cacheDecision.details.CacheSubsidyTokens > 0))
}

// HTTP 每次选账号单独创建。仅保存定价所需的字段，不在异步任务中访问 gin.Context。
type openAIHTTPCacheBilling struct {
	input  OpenAIRecordUsageInput
	result OpenAIForwardResult
	rule   string
}

func BeginOpenAICacheBilling(c *gin.Context, ctx context.Context, account *Account, apiKey *APIKey, fields ChannelUsageFields, pricingAt time.Time) {
	if apiKey == nil || account == nil || !account.IsOpenAIApiKey() {
		if _, exists := c.Get(openAIHTTPCacheBillingKey); exists {
			c.Set(openAIHTTPCacheBillingKey, nil)
		}
		return
	}
	state := &openAIHTTPCacheBilling{input: OpenAIRecordUsageInput{
		Account: account, APIKey: apiKey, User: apiKey.User, QuotaPlatform: QuotaPlatform(ctx, apiKey),
		ChannelUsageFields: fields, PricingAt: pricingAt,
	}}
	state.input.Result = &state.result
	c.Set(openAIHTTPCacheBillingKey, state)
}

func httpCacheBilling(c *gin.Context) *openAIHTTPCacheBilling {
	if c == nil {
		return nil
	}
	value, _ := c.Get(openAIHTTPCacheBillingKey)
	state, _ := value.(*openAIHTTPCacheBilling)
	return state
}

func (b *openAIHTTPCacheBilling) prepare(model, billingModel, upstreamModel, rule string, tier, effort *string) {
	if b == nil {
		return
	}
	b.rule = rule
	b.result = OpenAIForwardResult{Model: model, BillingModel: billingModel, UpstreamModel: upstreamModel, ServiceTier: tier, ReasoningEffort: effort}
}

func (b *openAIHTTPCacheBilling) attach(result *OpenAIForwardResult) {
	if b == nil || result == nil {
		return
	}
	if d := b.result.cacheDecision; d != nil {
		result.cacheDecision = d
		if d.details.CacheSubsidyTokens > 0 {
			result.Usage = b.result.Usage
		}
	}
}

func (b *openAIHTTPCacheBilling) prepareCompat(model, billingModel, upstreamModel, rule string, body []byte, req *apicompat.ResponsesRequest) {
	if b == nil {
		return
	}
	var effort *string
	if req.Reasoning != nil && req.Reasoning.Effort != "" {
		effort = &req.Reasoning.Effort
	}
	b.prepare(model, billingModel, upstreamModel, rule, extractOpenAIServiceTierFromBody(body), effort)
}

func openAICacheSuccessEvent(kind string) bool {
	return kind == "response.completed" || kind == "response.done"
}

// 中间帧的原始用量仍供网关累计。补贴要到终态才能确定，不能提前向客户端报出另一份缓存量。
func openAIClientProgressUsage(account *Account, model, eventType string, payload []byte) []byte {
	if openAIStreamEventTypeIsTerminal(eventType) || !bytes.Contains(payload, []byte(`"usage"`)) {
		return payload
	}
	if _, enabled := openAICacheSubsidyFor(account, model); !enabled {
		return payload
	}
	for _, path := range openAIResponseUsagePaths {
		raw := gjson.GetBytes(payload, path)
		for _, key := range []string{"input_tokens_details.cached_tokens", "attribution"} {
			if raw.Get(key).Exists() {
				if out, err := sjson.DeleteBytes(payload, path+"."+key); err == nil {
					payload = out
				}
			}
		}
	}
	return payload
}

func (s *OpenAIGatewayService) applySSECacheBilling(c *gin.Context, eventType string, payload []byte, usage *OpenAIUsage, imageCount int) []byte {
	if openAICacheSuccessEvent(eventType) {
		return s.applyHTTPCacheBilling(c, payload, usage, imageCount)
	}
	if !bytes.Contains(payload, []byte(`"usage"`)) {
		return payload
	}
	if b := httpCacheBilling(c); b != nil {
		return openAIClientProgressUsage(b.input.Account, firstNonEmpty(b.result.UpstreamModel, b.result.Model), eventType, payload)
	}
	return payload
}

// 非流式客户端只收到 response 对象，部分上游把 usage 放在终态事件的外层。
func (b *openAIHTTPCacheBilling) withTerminalUsage(body, event []byte) []byte {
	if b == nil || len(body) == 0 || gjson.GetBytes(body, "usage").IsObject() {
		return body
	}
	outer := gjson.GetBytes(event, "usage")
	if !outer.IsObject() {
		return body
	}
	if _, enabled := openAICacheSubsidyFor(b.input.Account, firstNonEmpty(b.result.UpstreamModel, b.result.Model)); !enabled {
		return body
	}
	if out, err := sjson.SetRawBytes(body, "usage", []byte(outer.Raw)); err == nil {
		return out
	}
	return body
}

func (s *OpenAIGatewayService) applyHTTPCacheBilling(c *gin.Context, payload []byte, usage *OpenAIUsage, imageCount int) []byte {
	b := httpCacheBilling(c)
	if b == nil || b.result.cacheDecision != nil || usage == nil {
		return payload
	}
	b.result.Usage = *usage
	b.result.ImageCount = imageCount
	b.result.UpstreamResponseModel = observedUpstreamResponseModel(c)
	b.result.UpstreamResponseModelConflict = observedUpstreamResponseModelConflict(c)
	b.result.UpstreamResponseServiceTier = observedUpstreamResponseServiceTier(c)
	out := s.applyCacheBilling(c.Request.Context(), &b.input, b.rule, payload)
	*usage = b.result.Usage
	return out
}

// Chat / Messages 在协议转换前读取原始 Responses 分项。转换器只使用汇总值。
func (s *OpenAIGatewayService) applyCompatCacheBilling(c *gin.Context, event *apicompat.ResponsesStreamEvent, payload string, usage *OpenAIUsage, imageCount int) {
	if !openAICacheSuccessEvent(event.Type) || httpCacheBilling(c) == nil {
		return
	}
	data := []byte(payload)
	if event.Response != nil {
		// 缓冲转换路径的模型观察器在读取结束后才初始化。
		observer := upstreamResponseModelObserverFromContext(c)
		if observer == nil {
			observer = beginUpstreamResponseModelObservation(c)
		}
		observer.Observe(event.Response.Model, true)
	}
	s.applyHTTPCacheBilling(c, data, usage, max(imageCount, countOpenAIResponseImageOutputsFromJSONBytes(data)))
	syncCache := func(u *apicompat.ResponsesUsage) {
		if u != nil && u.InputTokensDetails != nil {
			u.InputTokensDetails.CachedTokens = usage.CacheReadInputTokens
		}
	}
	syncCache(event.Usage)
	if event.Response != nil {
		syncCache(event.Response.Usage)
	}
}

func (s *OpenAIGatewayService) applyWSCacheBilling(ctx context.Context, hooks *OpenAIWSIngressHooks, turn int, account *Account, result *OpenAIForwardResult, rule string, payload []byte) []byte {
	if hooks == nil || hooks.CacheBilling == nil || account == nil || !account.IsOpenAIApiKey() || result == nil {
		return payload
	}
	input := hooks.CacheBilling(turn, result)
	if input == nil {
		return payload
	}
	return s.applyCacheBilling(ctx, input, rule, payload)
}

func canGrantOpenAICache(result *OpenAIForwardResult, payload []byte, path string, usage gjson.Result, a *openAICacheAttribution) bool {
	u := result.Usage
	if a.InputTokens != u.InputTokens || a.CachedTokens != u.CacheReadInputTokens ||
		u.OutputTokens < 0 || u.ImageInputTokens != 0 || u.ImageOutputTokens != 0 ||
		u.ImageCacheReadTokens != 0 || u.billingUsageTokens().CacheCreationTokens != 0 ||
		result.ImageCount != 0 || result.VideoCount != 0 || result.AudioUsage != nil || result.SearchCount != 0 || result.WebSearchCalls != 0 {
		return false
	}
	// 各协议读取汇总的优先级不同，多份用量可能导致下发和扣费不一致。
	if bytes.Count(payload, []byte(`"usage"`)) > 1 {
		for _, other := range openAIResponseUsagePaths {
			if path != other && gjson.GetBytes(payload, other).IsObject() {
				return false
			}
		}
	}
	// 兼容协议只复制部分用量字段，仍需核对原始缓存写入和混合模态。
	if openAICacheCreationTokensFromUsage(usage) != 0 {
		return false
	}
	for _, key := range []string{"prompt_tokens_details.cached_tokens", "cached_tokens", "cache_read_tokens", "cache_read_input_tokens", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens"} {
		if usage.Get(key).Exists() {
			return false
		}
	}
	for _, key := range []string{"input_tokens_details", "output_tokens_details", "prompt_tokens_details", "completion_tokens_details"} {
		details := usage.Get(key)
		if details.Get("image_tokens").Int() != 0 || details.Get("audio_tokens").Int() != 0 {
			return false
		}
	}
	if bytes.Contains(payload, []byte(`"image_gen"`)) {
		mergeHostedImageGenToolUsage(gjson.GetBytes(payload, strings.TrimSuffix(path, "usage")+"tool_usage.image_gen"), &u)
		if u.ImageInputTokens != 0 || u.ImageOutputTokens != 0 {
			return false
		}
	}
	// WS 透传的图片结果可能仅出现在 output，未计入 ImageCount。
	return !result.OpenAIWSMode || countOpenAIResponseImageOutputsFromJSONBytes(payload) == 0
}

func (s *OpenAIGatewayService) applyCacheBilling(ctx context.Context, input *OpenAIRecordUsageInput, rule string, payload []byte) []byte {
	result, account := input.Result, input.Account
	model := firstNonEmpty(result.UpstreamModel, result.Model)
	if !bytes.Contains(payload, []byte(`"attribution"`)) && !openAIPromptCacheEnabled(account, model) {
		return payload
	}
	path, raw := openAIResponseUsagePath(payload)
	if path == "" {
		return payload
	}
	prefix := strings.TrimSuffix(path, "usage")
	if status := gjson.GetBytes(payload, prefix+"status").Str; status != "" && status != "completed" {
		return payload
	}
	if gjson.GetBytes(payload, prefix+"error").Type != gjson.Null {
		return payload
	}

	a := parseOpenAICacheAttribution(raw)
	decision := &openAICacheDecision{details: OpenAICacheDetails{
		UpstreamCacheReadTokens: result.Usage.CacheReadInputTokens, PromptCacheRule: rule, AttributionStatus: a.Status,
		AttributedCachedTokens: a.AttributedCachedTokens, InstructionsTokens: a.InstructionsTokens,
		InstructionsCachedTokens: a.InstructionsCachedTokens,
	}}
	result.cacheDecision = decision
	settings, enabled := openAICacheSubsidyFor(account, model)
	if !enabled {
		return payload
	}
	canGrant := a.candidateCount(settings) > 0 && canGrantOpenAICache(result, payload, path, raw, a)
	if a.Status == "missing" && (!canGrant || settings.minMarginPercent == 100) {
		return payload
	}
	// 先试算、再改写，两者都成功才把补贴交给异步扣费。保留原始汇总时同样要对齐分项。
	next := *decision
	if canGrant && input.APIKey != nil && input.User != nil && s.billingService != nil {
		grant := &openAICacheGrant{rule: settings, attribution: a, details: &next.details}
		// 客户端断开后仍会读完上游用量，查询用户倍率不能沿用已取消的请求。
		pricingCtx, cancel := detachedBillingContext(ctx)
		defer cancel()
		pricingCtx = usagePricingContext(pricingCtx, input.APIKey, input.quotaPlatform())
		if price, err := s.priceOpenAIUsage(pricingCtx, input, account, grant); err == nil {
			next.price = price
		}
	}
	billed := result.Usage.CacheReadInputTokens + next.details.CacheSubsidyTokens
	rewritten, err := a.rewriteUsage(raw, billed)
	if err != nil {
		return payload
	}
	out := payload
	if rewritten != raw.Raw {
		out, err = sjson.SetRawBytes(payload, path, []byte(rewritten))
		if err != nil {
			return payload
		}
	}
	*decision = next
	result.Usage.CacheReadInputTokens = billed
	return out
}
