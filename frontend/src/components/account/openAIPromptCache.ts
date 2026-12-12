import type { Account } from '@/types'
import { readOpenAIEndpointCapabilities } from './openAIEndpointCapabilities'

const modelsKey = 'openai_prompt_cache_models'

export function promptCacheModels(extra?: Account['extra']): string[] {
  const raw = extra?.[modelsKey]
  if (!Array.isArray(raw)) return []
  return [...new Set(raw.filter((model): model is string => typeof model === 'string' && !!model.trim()).map(model => model.trim()))]
}

export function applyPromptCacheModels(extra: Record<string, unknown>, models: string[]) {
  if (models.length || modelsKey in extra) extra[modelsKey] = [...models]
}

export function supportsPromptCacheTest(account: Account | null): boolean {
  if (account?.platform !== 'openai' || account.type !== 'apikey') return false
  if (!readOpenAIEndpointCapabilities(account.credentials).includes('chat_completions')) return false
  const mode = account.extra?.openai_responses_mode
  return mode === 'force_responses' || (mode !== 'force_chat_completions' && account.extra?.openai_responses_supported !== false)
}
