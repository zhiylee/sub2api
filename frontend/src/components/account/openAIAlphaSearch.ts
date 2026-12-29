import { apiClient } from '@/api/client'
import type { Account } from '@/types'

type ProbeVerdict = 'supported' | 'unsupported' | 'unknown'

interface OpenAIAlphaSearchProbe {
  verdict: ProbeVerdict
  checkedAt: string
  model: string
  httpStatus?: number
}

export interface OpenAIAlphaSearchAttempt extends OpenAIAlphaSearchProbe {
  retained?: OpenAIAlphaSearchProbe
}

export const OPENAI_ALPHA_SEARCH_MODE_EXTRA_KEY = 'openai_alpha_search_mode'
const probeKey = 'openai_alpha_search_probe'

export function isOpenAIAlphaSearchEnabled(extra?: Account['extra']): boolean {
  return extra?.[OPENAI_ALPHA_SEARCH_MODE_EXTRA_KEY] !== 'disabled'
}

export function applyOpenAIAlphaSearchSetting(extra: Record<string, unknown>, enabled?: boolean) {
  const wasEnabled = isOpenAIAlphaSearchEnabled(extra)
  delete extra[OPENAI_ALPHA_SEARCH_MODE_EXTRA_KEY]
  delete extra[probeKey]
  if (enabled !== undefined && enabled !== wasEnabled) {
    extra[OPENAI_ALPHA_SEARCH_MODE_EXTRA_KEY] = enabled ? 'auto' : 'disabled'
  }
}

export function readOpenAIAlphaSearchProbe(extra?: Account['extra']): OpenAIAlphaSearchProbe | undefined {
  return parseOpenAIAlphaSearchProbe(extra?.[probeKey])
}

function parseOpenAIAlphaSearchProbe(raw: unknown): OpenAIAlphaSearchProbe | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const { verdict, checked_at, model, http_status } = raw as Record<string, unknown>
  if (verdict !== 'supported' && verdict !== 'unsupported' && verdict !== 'unknown') return undefined

  return {
    verdict,
    checkedAt: typeof checked_at === 'string' ? checked_at : '',
    model: typeof model === 'string' ? model : '',
    httpStatus: typeof http_status === 'number' && http_status > 0 ? http_status : undefined
  }
}

export async function probeOpenAIAlphaSearch(
  accountID: number,
  signal: AbortSignal
): Promise<OpenAIAlphaSearchAttempt | undefined> {
  const { data } = await apiClient.post<string>(
    `/admin/accounts/${accountID}/test`,
    { mode: 'alpha_search' },
    { responseType: 'text', signal }
  )

  // The existing account test endpoint reports completion and errors as SSE.
  for (const line of data.split('\n')) {
    if (!line.startsWith('data:')) continue
    const event = JSON.parse(line.slice('data:'.length)) as { type?: string; success?: boolean; data?: unknown }
    if (event.type === 'error') return undefined
    if (event.type === 'test_complete') {
      const result = event.success ? parseOpenAIAlphaSearchProbe(event.data) : undefined
      if (!result) return undefined
      const retained = parseOpenAIAlphaSearchProbe((event.data as Record<string, unknown>).retained)
      return {
        ...result,
        retained: retained?.verdict === 'supported' || retained?.verdict === 'unsupported' ? retained : undefined
      }
    }
  }
  return undefined
}
