import type { UserSupportedModelPricing } from '@/api/channels'
import type { ModelPlazaGroup, ModelPlazaResponse, PlazaModel, PlazaOfficialPricing } from '@/api/modelPlaza'
import { BILLING_MODE_TOKEN } from '@/constants/channel'
import { plazaTokenRate, resolveIntervalPrices } from '@/utils/pricing'

// 100M 是累计用量。单次请求的上下文长度未知，始终按基础档估算。
export const TOTAL_TOKENS = 100_000_000

export function splitTokens(input: number, output: number, hit: number) {
  const inputTokens = TOTAL_TOKENS * input / (input + output)
  const cached = inputTokens * (hit / 100)
  return { input: inputTokens - cached, cached, output: TOTAL_TOKENS - inputTokens }
}

export type Usage = ReturnType<typeof splitTokens>
type Prices = Record<keyof Usage, number | null>
const items = ['input', 'cached', 'output'] as const

function basePrices(pricing: UserSupportedModelPricing | PlazaOfficialPricing | null, rate: number): Prices {
  const first = pricing?.intervals?.find(tier => tier.min_tokens === 0)
  const base = pricing && first ? resolveIntervalPrices(first, pricing) : pricing
  const unit = (price?: number | null) => price == null || price < 0 ? null : price * rate
  return { input: unit(base?.input_price), cached: unit(base?.cache_read_price), output: unit(base?.output_price) }
}

export function estimate(prices: Prices, usage: Usage) {
  const rows = items.map(key => {
    const unit = prices[key]
    const tokens = usage[key]
    // 缺少单价时只允许该项用量为零，避免把未知价格显示为免费。
    const cost = tokens === 0 ? 0 : unit == null ? null : tokens * unit
    return { key, unit, tokens, cost }
  })
  const total = rows.reduce<number | null>((sum, row) =>
    sum == null || row.cost == null ? null : sum + row.cost, 0)
  return { rows, total }
}

export interface Quote {
  group: ModelPlazaGroup
  model: PlazaModel
  rate: number
  recommended: boolean
  prices: Prices
  official: Prices
}

export function collectQuotes({ groups, calculator }: ModelPlazaResponse) {
  const quotes = new Map<string, Quote[]>()
  for (const group of groups) {
    const recommended = calculator?.default_groups[group.platform] === group.id
    for (const model of group.models) {
      const p = model.pricing
      if (!p || p.billing_mode !== BILLING_MODE_TOKEN) continue
      const rate = plazaTokenRate(model, group.rate_multiplier, group.user_rate_multiplier)
      const prices = basePrices(p, rate)
      if (prices.input == null && prices.output == null) continue
      const list = quotes.get(model.name) ?? []
      list.push({ group, model, rate, recommended, prices, official: basePrices(model.official_pricing, 1) })
      quotes.set(model.name, list)
    }
  }
  return quotes
}

/** 仅比较实付的三项单价。官方目录或缓存写入单独有阶梯都不影响提示。 */
export function contextThreshold(quote: Quote) {
  const p = quote.model.pricing
  if (!p || !quote.group.long_context_pricing_enabled) return null
  const tiers = [...p.intervals].sort((a, b) => a.min_tokens - b.min_tokens)
  for (const [i, tier] of tiers.entries()) {
    if (!tier.min_tokens) continue
    const prices = resolveIntervalPrices(tier, p)
    const higher = (price: number | null, base: number | null) =>
      price != null && base != null && price * quote.rate > base
    if (!higher(prices.input_price, quote.prices.input) &&
        !higher(prices.output_price, quote.prices.output) &&
        !higher(prices.cache_read_price, quote.prices.cached)) continue
    // 广场将“达到阈值”的前一档上限记为阈值减一，例如 <200K 的上限为 199999。
    const inclusive = tiers[i - 1]?.tier_label?.startsWith('<') === true || tier.tier_label?.startsWith('≥') === true
    const n = tier.min_tokens + (inclusive ? 1 : 0)
    const limit = n % 1_000_000 === 0 ? `${n / 1_000_000}M` : n % 1000 === 0 ? `${n / 1000}K` : String(n)
    return { inclusive, limit }
  }
  return null
}

export function formatVolume(tokens: number) {
  if (tokens > 0 && tokens < 1_000_000) return `${Number((tokens / 1000).toFixed(1))}K`
  return `${Number((tokens / 1_000_000).toFixed(3))}M`
}

export function formatCost(value: number | null, digits = 2) {
  if (value == null) return '—'
  return '$' + value.toLocaleString('en-US', {
    minimumFractionDigits: digits,
    maximumFractionDigits: value > 0 && value < 0.01 ? 6 : digits
  })
}
