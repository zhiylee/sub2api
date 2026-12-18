import { afterEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import type { ModelPlazaGroup, ModelPlazaResponse, PlazaModel } from '@/api/modelPlaza'
import zh from '@/i18n/locales/zh/dashboard'
import PriceCalculator from '../PriceCalculator.vue'
import { collectQuotes, contextThreshold, estimate, splitTokens } from '../priceCalculator'

enableAutoUnmount(afterEach)

function model(name: string, platform = 'openai'): PlazaModel {
  const prices = { input_price: 8e-6, cache_read_price: 4e-7, output_price: 4e-5, cache_write_price: 1e-5 }
  return {
    name, platform, group_rate_multiplier: 0.15, official_pricing: prices,
    pricing: {
      ...prices, billing_mode: 'token', intervals: [],
      image_input_price: null, image_output_price: null, per_request_price: null
    }
  }
}

function group(id: number, name: string, models: PlazaModel[], platform = 'openai'): ModelPlazaGroup {
  return { id, name, models, platform, rate_multiplier: 0.3, long_context_pricing_enabled: true } as ModelPlazaGroup
}

function open(response: ModelPlazaResponse) {
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
  return mount(PriceCalculator, { props: { response }, global: { plugins: [i18n] } })
}

describe('PriceCalculator', () => {
  it('uses the ordered recommendations and selected group, with the same 100M tokens for both estimates', async () => {
    const models = [model('a'), model('b'), model('c')]
    const standard = { ...group(1, 'Standard', models), user_rate_multiplier: 0.1 }
    const wrapper = open({
      description: '', groups: [standard, group(2, 'Prime', models)],
      calculator: { recommended_models: ['b', 'a'], default_groups: { openai: 2 } }
    })
    expect(wrapper.findAll('.cards button').map(b => b.get('span').text())).toEqual(['b', 'a'])
    expect(wrapper.get('.group-quote[aria-pressed=true]').text()).toContain('Prime')
    expect(wrapper.get('strong').text()).toBe('$18.99')
    expect(wrapper.text()).toContain('$126.62')
    expect(wrapper.text()).toContain('无缓存写入费')
    expect(wrapper.text()).not.toContain('优惠')
    await wrapper.get('.group-quote').trigger('click')
    expect(wrapper.get('strong').text()).toBe('$12.66')
    expect(wrapper.text()).toContain('$126.62')
    await wrapper.get('button[aria-expanded=false]').trigger('click')
    await wrapper.get('input[type=search]').setValue('c')
    await wrapper.get('input[type=search]').trigger('keydown', { key: 'Enter' })
    expect(wrapper.get('.cards [aria-pressed=true]').text()).toContain('Standard')
    expect(wrapper.get('.cards [aria-pressed=true] span').text()).toBe('c')
  })

  it('updates the split from both presets and manual edits, including zero input or output', async () => {
    const wrapper = open({ description: '', groups: [group(1, 'A', [model('a')])] })
    const presets = wrapper.findAll('.presets button')
    expect(presets.map(b => b.text())).toEqual(['100∶1', '150∶1', '200∶1', '300∶1', '85%', '90%', '92%', '95%', '98%'])
    await presets[3].trigger('click')
    await presets[8].trigger('click')
    expect(wrapper.get('strong').text()).toBe('$10.25')
    await wrapper.get('[aria-label="输入份数"]').setValue('0')
    expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    expect(wrapper.get('strong').text()).toBe('$600.00')
    await wrapper.get('[aria-label="输出份数"]').setValue('0')
    await wrapper.get('fieldset input[type=range]').setValue('100')
    expect(wrapper.get('strong').text()).toBe('$6.00')
  })

  it('keeps the manually selected composite group when the model platform changes', async () => {
    const models = [model('a'), model('b', 'gemini')]
    const wrapper = open({
      description: '', groups: [group(1, 'One', models, 'composite'), group(2, 'Two', models, 'composite')],
      calculator: { recommended_models: ['a', 'b'], default_groups: { composite: 2 } }
    })
    await wrapper.get('.group-quote').trigger('click')
    await wrapper.findAll('.cards button')[1].trigger('click')
    expect(wrapper.get('.group-quote[aria-pressed=true]').text()).toContain('One')
  })

  it('distinguishes unknown and zero prices and ignores empty usage for both sides', () => {
    const prices = { input: 2e-6, cached: null, output: 0 }
    expect(estimate(prices, splitTokens(1, 1, 0)).total).toBe(100)
    expect(estimate(prices, splitTokens(1, 1, 90)).total).toBeNull()
    expect(estimate(prices, splitTokens(0, 1, 90)).total).toBe(0)
  })

  it('uses only base-tier token quotes and reports the actual paid threshold', () => {
    const tier = {
      min_tokens: 199999, max_tokens: null, tier_label: '≥200K', input_price: 16e-6, output_price: null,
      cache_write_price: null, cache_read_price: null, per_request_price: null
    }
    const image = model('image')
    image.pricing!.billing_mode = 'image'
    const highOnly = model('high-only')
    Object.assign(highOnly.pricing!, { input_price: null, output_price: null, intervals: [tier] })
    const token = model('token')
    token.official_pricing!.intervals = [tier]
    const groupA = group(1, 'A', [token, image, highOnly])
    const quotes = collectQuotes({ groups: [groupA], description: '' })
    expect([...quotes.keys()]).toEqual(['token'])
    const quote = quotes.get('token')![0]
    expect(contextThreshold(quote)).toBeNull()
    token.pricing!.intervals = [tier]
    expect(contextThreshold(quote)).toEqual({ inclusive: true, limit: '200K' })
    token.pricing!.intervals = [{ ...tier, min_tokens: 500000, tier_label: '>500K' }]
    expect(contextThreshold(quote)).toEqual({ inclusive: false, limit: '500K' })
    groupA.long_context_pricing_enabled = false
    expect(contextThreshold(quote)).toBeNull()
  })
})
