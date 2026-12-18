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
const info = { final_model: 'gpt-6.3-astra', enabled: false, legacy_compat: true, has_template: true, aliases: ['alias'], version: 'old', baseline_key: 'initial' }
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
    vi.mocked(apiClient.put).mockResolvedValue({ data: { models: [info.final_model], version: 'new', legacy_compat: true } })
    const wrapper = mountPanel()
    await flushPromises()
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ model_id: 'input-model', mode: 'prompt_cache', action: 'inspect' })
    expect(wrapper.text()).toContain(info.final_model)
    const scenario = wrapper.get<HTMLSelectElement>('[data-testid="cache-scenario"]')
    expect(scenario.element.value).toBe('dev')
    await scenario.setValue('missing')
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
    expect(JSON.parse(fetch.mock.calls[2][1].body)).toMatchObject({ action: 'saved', scenario: 'missing', version: 'new' })
    expect(wrapper.get('tbody').findAll('tr')).toHaveLength(3)
    const history = wrapper.get('[data-testid="cache-history"]')
    expect(history.findAll('tbody tr')).toHaveLength(6)
    expect(history.attributes('open')).toBeUndefined()
    expect(wrapper.text()).toContain('对照基线')
  })
  it.each([
    { recommendation: 'enable', enabled: false, legacyCompat: true, emptyTokens: 240 },
    { recommendation: 'disable', enabled: true, legacyCompat: false, emptyTokens: 0 }
  ] as const)('独立对照后确认应用 $recommendation，保留已优化模型', async ({ recommendation, enabled, legacyCompat, emptyTokens }) => {
    const metadata = start({ ...info, enabled, legacy_compat: !legacyCompat })
    const arm = (name: string, tokens: number) => rows(name).map(({ type, data }) => ({
      type, data: { ...data, input_tokens: 3000 + tokens, instructions_tokens: tokens, rule: 'reuse_developer' }
    }))
    const fetch = vi.fn().mockResolvedValueOnce(response(metadata, complete))
      .mockResolvedValueOnce(response(metadata, ...arm('empty', emptyTokens), ...arm('short', 7), { ...complete, data: { recommendation } }))
    vi.stubGlobal('fetch', fetch)
    const models = ['other', info.final_model]
    vi.mocked(apiClient.put).mockResolvedValue({ data: { models, version: 'new', legacy_compat: legacyCompat } })
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.get('[data-testid="cache-scenario"]').setValue('dynamic')
    await wrapper.get('[data-testid="cache-compat"]').trigger('click')
    await flushPromises()
    expect(JSON.parse(fetch.mock.calls[1][1].body)).toEqual({ mode: 'prompt_cache', model_id: 'input-model', action: 'compat', version: 'old' })
    expect(wrapper.findAll('tbody tr')).toHaveLength(6)
    expect(wrapper.text()).toContain([emptyTokens, emptyTokens, emptyTokens].join(' / '))
    expect(wrapper.text()).toContain('7 / 7 / 7')
    expect(wrapper.text()).not.toContain('补短句')
    expect(wrapper.get('[data-testid="cache-recommendation"]').text()).toBe(labels.promptCache.recommendation[recommendation])
    await wrapper.get('[data-testid="cache-apply-compat"]').trigger('click')
    expect(wrapper.text()).toContain(labels.promptCache.compatScope)
    expect(wrapper.text().includes('同时将')).toBe(!enabled)
    expect(wrapper.text()).not.toContain(labels.promptCache.removeSubsidy)
    expect(apiClient.put).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="cache-confirm"]').trigger('click')
    await flushPromises()
    expect(apiClient.put).toHaveBeenCalledWith('/admin/accounts/18/prompt-cache-model', {
      model_id: 'input-model', final_model: info.final_model, enabled: true, version: 'old', legacy_compat: legacyCompat
    })
    expect(wrapper.emitted('updated')?.[0][0]).toMatchObject({
      extra: { untouched: 123, openai_prompt_cache_models: models, openai_prompt_cache_legacy_compat: legacyCompat }
    })
    expect(wrapper.find('[data-testid="cache-apply-compat"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="cache-toggle"]').text()).toBe(labels.promptCache.remove)
  })

  it('兼容性对照未得出明确结论时仅保留手动调整模型的入口', async () => {
    const end = { ...complete, data: { recommendation: 'inconclusive' } }
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(response(start(), complete))
      .mockResolvedValueOnce(response(start(), ...rows('empty', 0), ...rows('short'), end))
      .mockResolvedValueOnce(response(start(), rows('empty')[0], end)))
    const wrapper = mountPanel()
    await flushPromises()
    for (const count of [6, 1]) {
      await wrapper.get('[data-testid="cache-compat"]').trigger('click')
      await flushPromises()
      expect(wrapper.findAll('tbody tr')).toHaveLength(count)
      expect(wrapper.text()).toContain(labels.promptCache.recommendation.inconclusive)
      expect(wrapper.find('[data-testid="cache-apply-compat"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="cache-toggle"]').exists()).toBe(true)
    }
    expect(apiClient.put).not.toHaveBeenCalled()
    expect(wrapper.emitted('updated')).toBeUndefined()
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
    expect(wrapper.get('[data-testid="cache-compat"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="cache-compare"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('未知')
    expect(wrapper.text()).toContain('无法计算完整收益')
  })
  it('单独实测各跑三轮，命中率按后两轮总输入加权，不引用上次对照或保存配置', async () => {
    const on = rows('on', 0)
    Object.assign(on[0].data, { cached_tokens: 3000 })
    Object.assign(on[2].data, { input_tokens: 5000, cached_tokens: 4000 })
    const fetch = vi.fn()
      .mockResolvedValueOnce(response(start(), complete))
      .mockResolvedValueOnce(response(start(), ...rows('off', 0), ...rows('on'), complete))
      .mockResolvedValueOnce(response(start(), ...rows('off', 0), complete))
      .mockResolvedValueOnce(response(start(), ...on, complete))
      .mockResolvedValueOnce(response(start(), ...rows('saved'), complete))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountPanel()
    await flushPromises()
    for (const action of ['compare', 'off', 'on', 'saved']) {
      await wrapper.get(`[data-testid="cache-${action}"]`).trigger('click')
      await flushPromises()
      expect(JSON.parse(fetch.mock.lastCall![1].body)).toMatchObject({ action, scenario: 'dev', version: 'old' })
      if (action === 'compare') continue
      expect(wrapper.get('tbody').findAll('tr')).toHaveLength(3)
      const summary = wrapper.get('[data-testid="cache-summary"]').text()
      if (action === 'saved') {
        expect(summary).toContain('0% → 83.3%')
        continue
      }
      expect(summary).not.toContain('→')
      expect(summary).toContain(action === 'off' ? '0%' : '50%')
      expect(wrapper.get('[role="status"]').text()).toBe(action === 'off' ? labels.promptCache.noHits : labels.promptCache.oneHit)
    }
    expect(apiClient.put).not.toHaveBeenCalled()
    expect(wrapper.emitted('updated')).toBeUndefined()
  })
  it('保留上游汇总来计算命中率，区分正负差额、显式零值与未知分项', async () => {
    const single = rows('saved')
    Object.assign(single[0].data, { attributed_cached_tokens: 0 })
    Object.assign(single[1].data, { input_tokens: 8648, cached_tokens: 6941, attributed_cached_tokens: 8576 })
    Object.assign(single[2].data, { attributed_cached_tokens: 2400 })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(response(start(), complete))
      .mockResolvedValueOnce(response(start(), ...single, complete))
      .mockResolvedValueOnce(response(start(), ...rows('on'), complete)))
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.get('[data-testid="cache-saved"]').trigger('click')
    await flushPromises()
    const [first, second, third] = wrapper.findAll('tbody tr')
    expect(first.text()).toContain('汇总差额 0')
    expect(second.text()).toContain('命中率 80.26%')
    expect(second.text()).toContain('分项缓存合计 8,576')
    expect(second.text()).toContain('汇总差额 +1,635')
    expect(third.text()).toContain('汇总差额 -100')
    expect(wrapper.text()).toContain('有 2 次请求')
    expect(wrapper.text()).toContain(labels.promptCache.bothHit)
    await wrapper.get('[data-testid="cache-on"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('汇总差额 未知')
    expect(wrapper.text()).not.toContain('与上游汇总不一致')
  })
  it('动态指令场景逐轮显示命中率，未完成的单组测试不给出诊断结论', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(response(start(), complete))
      .mockResolvedValueOnce(response(start(), ...rows('off'), complete))
      .mockResolvedValueOnce(response(start(), ...rows('on').slice(0, 2), complete)))
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.get('[data-testid="cache-scenario"]').setValue('dynamic')
    await wrapper.get('[data-testid="cache-off"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(labels.promptCache.dynamicHint)
    expect(wrapper.text()).toContain('83.33%')
    expect(wrapper.find('[data-testid="cache-summary"]').exists()).toBe(false)
    await wrapper.get('[data-testid="cache-scenario"]').setValue('dev')
    await wrapper.get('[data-testid="cache-on"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(labels.promptCache.incomplete)
    expect(wrapper.text()).not.toContain(labels.promptCache.bothHit)
  })
  it('单独实测时提示缓存回落，零输入的命中率显示未知', async () => {
    const drop = rows('on')
    drop[2].data.cached_tokens = 1500
    const empty = rows('off', 0)
    for (const row of empty) row.data.input_tokens = 0
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(response(start(), complete))
      .mockResolvedValueOnce(response(start(), ...drop, complete))
      .mockResolvedValueOnce(response(start(), ...empty, complete)))
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.get('[data-testid="cache-on"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(labels.promptCache.cacheDrop)
    await wrapper.get('[data-testid="cache-off"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(labels.promptCache.noInput)
    expect(wrapper.get('[data-testid="cache-summary"]').text()).toContain('未知')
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
  it('旧响应省略补贴时仅保留仍在列表中的规则，显式空对象清空补贴', () => {
    const rule = { limit_percent: 95, min_margin_percent: 20 }
    const extra = {
      openai_prompt_cache_models: ['a', 'b'],
      openai_cache_subsidy: { a: rule, b: rule }
    }
    applyPromptCacheModels(extra, ['b'], undefined)
    expect(extra.openai_cache_subsidy).toEqual({ b: rule })
    applyPromptCacheModels(extra, ['b'], {})
    expect(extra.openai_cache_subsidy).toEqual({})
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
