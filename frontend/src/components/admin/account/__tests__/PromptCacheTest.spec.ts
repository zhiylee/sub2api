import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, describe, it, expect, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import type { Account } from '@/types'
import labels from '@/i18n/locales/zh/admin/promptCache'
import PromptCacheTest from '../PromptCacheTest.vue'
import { apiClient } from '@/api/client'
import { applyPromptCacheModels, promptCacheModels, supportsPromptCacheTest } from '@/components/account/openAIPromptCache'

vi.mock('@/api/client', () => ({ apiClient: { put: vi.fn() }, buildApiUrl: (url: string) => url }))
const account = { id: 18, name: 'test', platform: 'openai', type: 'apikey', extra: { untouched: 123 } } as unknown as Account
const info = { final_model: 'gpt-6.3-astra', enabled: false, has_template: true, aliases: ['alias'], version: 'old', baseline_key: 'initial' }
const start = (data = info) => ({ type: 'test_start', data })
const complete = { type: 'test_complete', success: true }
const rows = (arm: string, cached = 2500) => [1, 2, 3].map(turn => ({
  type: 'cache_round',
  data: {
    arm, turn, input_tokens: 3000, cached_tokens: turn === 1 ? 0 : cached,
    output_tokens: 2, ok: true, rule: arm === 'off' ? '' : 'fill_template'
  }
}))
function response(...events: unknown[]) {
  const bytes = events.map(item => 'data: ' + JSON.stringify(item)).join('\n\n')
  return new Response(new ReadableStream({
    start(c) {
      c.enqueue(new TextEncoder().encode(bytes.slice(0, 16)))
      c.enqueue(new TextEncoder().encode(bytes.slice(16)))
      c.close()
    }
  }))
}

function mountPanel() {
  return mount(PromptCacheTest, {
    props: { model: 'input-model', account },
    global: {
      stubs: { Icon: true },
      plugins: [createI18n({
        legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false,
        messages: { zh: { admin: labels, common: { unknown: '未知' } } }
      })]
    }
  })
}

describe('PromptCacheTest', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })
  it('读取映射，对比后仅保存最终模型，再按真实配置复测', async () => {
    const off = rows('off', 0)
    Object.assign(off[2].data, { input_tokens: 5000, cached_tokens: 500, items: [{ input_tokens: 4890, cached_tokens: null }] })
    const fetch = vi.fn()
      .mockResolvedValueOnce(response(start(), complete))
      .mockResolvedValueOnce(response(start(), ...off, ...rows('on'), complete))
      .mockResolvedValueOnce(response(start({ ...info, enabled: true, version: 'new' }), ...rows('saved'), complete))
    vi.stubGlobal('fetch', fetch)
    vi.mocked(apiClient.put).mockResolvedValue({ data: { models: [info.final_model], version: 'new' } })
    const wrapper = mountPanel()
    await flushPromises()
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ model_id: 'input-model', mode: 'prompt_cache', action: 'inspect' })
    expect(wrapper.text()).toContain(info.final_model)
    await wrapper.get('[data-testid="cache-compare"]').trigger('click')
    await flushPromises()
    expect(JSON.parse(fetch.mock.calls[1][1].body)).toMatchObject({ action: 'compare', scenario: 'missing', version: 'old' })
    expect(wrapper.findAll('tbody tr')).toHaveLength(6)
    expect(wrapper.text()).toContain('-86.7%')
    expect(wrapper.text()).toContain('6.3% → 83.3%')
    expect(wrapper.text()).toContain('输入项 1 · 4,890 / 未知')
    await wrapper.get('[data-testid="cache-toggle"]').trigger('click')
    expect(wrapper.text()).toContain('alias')
    expect(apiClient.put).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="cache-confirm"]').trigger('click')
    await flushPromises()
    expect(apiClient.put).toHaveBeenCalledWith('/admin/accounts/18/prompt-cache-model', {
      model_id: 'input-model', final_model: info.final_model, enabled: true, version: 'old'
    })
    expect(wrapper.emitted('updated')?.[0][0]).toMatchObject({ extra: { untouched: 123, openai_prompt_cache_models: [info.final_model] } })
    await wrapper.get('[data-testid="cache-saved"]').trigger('click')
    await flushPromises()
    expect(JSON.parse(fetch.mock.calls[2][1].body)).toMatchObject({ action: 'saved', version: 'new' })
    expect(wrapper.get('tbody').findAll('tr')).toHaveLength(3)
    const history = wrapper.get('[data-testid="cache-history"]')
    expect(history.findAll('tbody tr')).toHaveLength(6)
    expect(history.attributes('open')).toBeUndefined()
    expect(wrapper.text()).toContain('对照基线')
  })
  it('缺少缓存字段不作为零值计入收益，无模板时不提供双空', async () => {
    const metadata = start({ ...info, has_template: false })
    const bad = rows('on')
    Object.assign(bad[2].data, { cached_tokens: null })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(response(metadata, complete))
      .mockResolvedValueOnce(response(metadata, ...rows('off'), ...bad, complete)))
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.get('option[value="missing"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="cache-compare"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('未知')
    expect(wrapper.text()).toContain('无法计算完整收益')
  })
  it('停止当前测试会取消 HTTP 流', async () => {
    const fetch = vi.fn().mockResolvedValueOnce(response(start(), complete))
      .mockImplementationOnce((_url, { signal }) => new Promise((_, reject) => {
        signal.addEventListener('abort', () => reject(new Error('abort')))
      }))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.get('[data-testid="cache-compare"]').trigger('click')
    await wrapper.get('[data-testid="cache-stop"]').trigger('click')
    await flushPromises()
    expect(fetch.mock.calls[1][1].signal.aborted).toBe(true)
    expect(wrapper.text()).toContain('已停止')
  })
  it('账号独立、空列表关闭、只提供 Responses 诊断', () => {
    const original = { ...account.extra }
    const models = ['gpt-6.3-astra']
    applyPromptCacheModels(original, models)
    models.length = 0
    expect(promptCacheModels(original)).toEqual(['gpt-6.3-astra'])
    expect(promptCacheModels(account.extra)).toEqual([])
    applyPromptCacheModels(original, [])
    expect(original).toEqual({ untouched: 123, openai_prompt_cache_models: [] })
    expect(supportsPromptCacheTest(account)).toBe(true)
    expect(supportsPromptCacheTest({ ...account, type: 'oauth' })).toBe(false)
    expect(supportsPromptCacheTest({ ...account, extra: { openai_responses_mode: 'force_chat_completions' } })).toBe(false)
  })
})
