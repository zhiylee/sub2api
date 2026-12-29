import { apiClient, buildApiUrl } from '@/api/client'
import { ADMIN_UI_REQUEST_HEADER } from '@/api/adminUIRequest'

export type CacheScenario = 'missing' | 'top' | 'dev' | 'dynamic'
export type CacheAction = 'inspect' | 'compare' | 'off' | 'on' | 'saved' | 'compat'
export type CacheRecommendation = 'enable' | 'disable' | 'inconclusive'

export type CacheSubsidies = Record<string, {
  limit_percent: number
  min_margin_percent: number
  missing_attribution_percent?: number
}>

export interface CacheSettings {
  final_model: string
  enabled: boolean
  legacy_compat: boolean
  has_template: boolean
  aliases: string[]
  version: string
  baseline_key: string
}

export interface CacheRound {
  arm: 'off' | 'on' | 'saved' | 'empty' | 'short'
  turn: number
  input_tokens: number | null
  cached_tokens: number | null
  attributed_cached_tokens?: number
  output_tokens: number | null
  instructions_tokens?: number
  instructions_cached_tokens?: number
  items?: { input_tokens: number | null; cached_tokens: number | null }[]
  rule: '' | 'move_template' | 'reuse_developer' | 'fill_template' | 'convert_system'
  ok: boolean
}

type TestEvent =
  | { type: 'test_start'; data: CacheSettings }
  | { type: 'cache_round'; data: CacheRound }
  | { type: 'test_complete'; success: boolean; data?: { recommendation: CacheRecommendation } }
  | { type: 'error'; error: string }

export async function* streamCacheTest(
  accountId: number,
  request: { model_id: string; action: CacheAction; scenario?: CacheScenario; version?: string },
  signal: AbortSignal
): AsyncGenerator<TestEvent> {
  const response = await fetch(buildApiUrl(`/admin/accounts/${accountId}/test`), {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${localStorage.getItem('auth_token')}`,
      'Content-Type': 'application/json',
      [ADMIN_UI_REQUEST_HEADER]: '1'
    },
    body: JSON.stringify({ mode: 'prompt_cache', ...request }),
    signal
  })
  if (!response.ok) {
    const detail = await response.json().catch(() => null)
    throw new Error(detail?.message || `HTTP ${response.status}`)
  }
  const reader = response.body?.getReader()
  if (!reader) return
  const decoder = new TextDecoder()
  let pending = ''
  try {
    while (!signal.aborted) {
      const { value, done } = await reader.read()
      const lines = (pending + decoder.decode(value, { stream: !done })).split('\n')
      pending = done ? '' : lines.pop() || ''
      for (const line of lines) {
        if (line.startsWith('data:') && line.slice(5).trim()) {
          yield JSON.parse(line.slice(5)) as TestEvent
        }
      }
      if (done) return
    }
  } finally {
    await reader.cancel()
  }
}

export async function saveCacheModel(
  accountId: number,
  model: string,
  current: CacheSettings,
  changes: { enabled: boolean; legacy_compat?: boolean }
) {
  const { data } = await apiClient.put<{
    models: string[]
    subsidies?: CacheSubsidies
    version: string
    updated_at: string
    legacy_compat: boolean
  }>(
    `/admin/accounts/${accountId}/prompt-cache-model`, {
      model_id: model,
      final_model: current.final_model,
      version: current.version,
      ...changes
    }
  )
  return data
}
