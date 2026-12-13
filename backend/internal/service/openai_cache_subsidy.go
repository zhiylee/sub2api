package service

import "math"

// cacheDecision 随转发结果交给异步记账。不能引用响应正文、分项 ID 或请求上下文。
type openAICacheDecision struct {
	details OpenAICacheDetails
	price   *openAIUsagePrice
}

// openAICacheGrant 只在处理终止事件时存在。
type openAICacheGrant struct {
	rule        openAICacheSubsidy
	attribution *openAICacheAttribution
	details     *OpenAICacheDetails
}

func (p *openAIUsagePrice) upstreamCost(account *Account) *float64 {
	if account.RateMultiplier == nil || *account.RateMultiplier < 0 {
		return nil
	}
	base := p.accountQuotaBase
	if p.accountStatsCost != nil {
		base = *p.accountStatsCost
	}
	amount := base * account.BillingRateMultiplier()
	if base <= 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil
	}
	return &amount
}

// 未配置价格解析器时 CalculateCostUnified 直接按 token 计算，BillingMode 为空。
func openAIIsTokenPrice(cost *CostBreakdown) bool {
	return cost != nil && (cost.BillingMode == "" || cost.BillingMode == string(BillingModeToken))
}

func (g *openAICacheGrant) apply(price *openAIUsagePrice, account *Account, tokens UsageTokens, tier string, freeFast bool, calculate func(UsageTokens, string) (*CostBreakdown, error)) {
	upstream := price.upstreamCost(account)
	original := price.cost
	if upstream == nil || !openAIIsTokenPrice(original) || original.ActualCost <= 0 {
		return
	}
	// 毛利保护与实际扣款采用相同的 NUMERIC(20,8) 精度。
	originalCharge := QuantizeUsageBillingAmount(original.ActualCost)
	var selected *CostBreakdown
	var selectedBefore *float64
	// 每档只把普通输入移到缓存读取桶。长上下文、渠道和高峰价仍走同一个计费函数。
	cached := g.attribution.subsidizedCachedTokens(g.rule.limitPercent, func(candidate int) bool {
		usage := tokens
		usage.InputTokens -= candidate - tokens.CacheReadTokens
		usage.CacheReadTokens = candidate
		if usage.InputTokens < 0 {
			return false
		}
		cost, err := calculate(usage, tier)
		if err != nil || !openAIIsTokenPrice(cost) {
			return false
		}
		var before *float64
		if freeFast {
			standard, err := calculate(usage, "")
			if err != nil || !openAIIsTokenPrice(standard) {
				return false
			}
			before = applyOpenAIFreeFastCost(cost, standard)
		}
		charge := QuantizeUsageBillingAmount(cost.ActualCost)
		maxCost := charge * float64(100-g.rule.minMarginPercent) / 100
		// 极小的补贴可能与原价落在同一舍入档。仍需继续试探更高缓存档，最后才判断是否省钱。
		if !(charge > 0 && charge <= originalCharge && *upstream <= maxCost*(1+profitControlRateEpsilon)) {
			return false
		}
		selected, selectedBefore = cost, before
		return true
	})
	if selected == nil || cached <= tokens.CacheReadTokens || QuantizeUsageBillingAmount(selected.ActualCost) >= originalCharge {
		return
	}
	price.cost, price.actualCostBeforeDiscount = selected, selectedBefore
	g.details.CacheSubsidyTokens = cached - tokens.CacheReadTokens
	g.details.CacheSubsidyCost = QuantizeUsageBillingAmount(originalCharge - QuantizeUsageBillingAmount(selected.ActualCost))
}
