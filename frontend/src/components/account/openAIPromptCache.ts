import type { CacheSubsidies } from '@/api/admin/promptCache'
import type { Account } from '@/types'
import { readOpenAIEndpointCapabilities } from './openAIEndpointCapabilities'

const modelsKey = 'openai_prompt_cache_models'
const legacyCompatKey = 'openai_prompt_cache_legacy_compat'
const subsidyKey = 'openai_cache_subsidy'

export function promptCacheModels(extra?: Account['extra']): string[] {
  const raw = extra?.[modelsKey]
  if (!Array.isArray(raw)) return []
  return [...new Set(raw.filter((model): model is string => typeof model === 'string' && !!model.trim()).map(model => model.trim()))]
}

export function promptCacheLegacyCompat(extra?: Account['extra']): boolean {
  return extra?.[legacyCompatKey] !== false
}

export function cacheSubsidies(extra?: Account['extra']): CacheSubsidies {
  const raw = extra?.[subsidyKey]
  if (!raw || typeof raw !== 'object') return {}
  const models = promptCacheModels(extra)
  return Object.fromEntries(Object.entries(raw)
    .filter(([model, rule]) => models.includes(model) && rule && typeof rule === 'object')
    .map(([model, rule]) => [model, { ...rule }]))
}

export function applyPromptCacheModels(
  extra: Record<string, unknown>,
  models: string[],
  subsidies = cacheSubsidies(extra),
  legacyCompat = promptCacheLegacyCompat(extra)
) {
  if (!legacyCompat || legacyCompatKey in extra) extra[legacyCompatKey] = legacyCompat
  if (models.length || modelsKey in extra) extra[modelsKey] = [...models]
  const enabled = Object.entries(subsidies).filter(([model]) => models.includes(model))
  if (enabled.length || subsidyKey in extra) extra[subsidyKey] = Object.fromEntries(enabled)
}

export function supportsPromptCacheTest(account: Account | null): boolean {
  if (account?.platform !== 'openai' || account.type !== 'apikey') return false
  if (!readOpenAIEndpointCapabilities(account.credentials).includes('chat_completions')) return false
  const mode = account.extra?.openai_responses_mode
  return mode === 'force_responses' || (mode !== 'force_chat_completions' && account.extra?.openai_responses_supported !== false)
}
