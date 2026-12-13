import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import type { PlazaCalculatorConfig } from '@/api/modelPlaza'
import zhCommon from '@/i18n/locales/zh/common'
import zhSettings from '@/i18n/locales/zh/admin/settings'
import ModelPlazaCalculatorSettings from '../ModelPlazaCalculatorSettings.vue'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: { get } }))

enableAutoUnmount(afterEach)

beforeEach(() => {
  get.mockReset().mockResolvedValue({ data: { groups: [
    { id: 1, name: 'Basic', platform: 'openai', models: ['a', 'b', 'c'] },
    { id: 2, name: 'Pro', platform: 'openai', models: ['c', 'd'] },
    { id: 3, name: 'Other', platform: 'gemini', models: ['e'] },
  ] } })
})

function mountEditor(modelValue?: PlazaCalculatorConfig) {
  const i18n = createI18n({
    legacy: false,
    locale: 'zh',
    messages: { zh: { ...zhCommon, admin: zhSettings } },
  })
  const wrapper = mount(ModelPlazaCalculatorSettings, {
    props: {
      active: false,
      modelValue,
      'onUpdate:modelValue': (value: PlazaCalculatorConfig) => wrapper.setProps({ modelValue: value }),
    },
    global: { plugins: [i18n], stubs: { teleport: true } },
  })
  return wrapper
}

describe('ModelPlazaCalculatorSettings', () => {
  it('offers each model once and edits the ordered list without changing group defaults', async () => {
    const wrapper = mountEditor({ recommended_models: ['a', 'b', 'e'], default_groups: { openai: 2 } })
    expect(get).not.toHaveBeenCalled()
    await wrapper.setProps({ active: true })
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/admin/settings/model-plaza-options')

    const add = '[aria-label="搜索并添加模型"]'
    await wrapper.get(add).trigger('click')
    const options = wrapper.findAll('[role="option"]')
    expect(options.map(option => option.text())).toEqual(['c', 'd'])
    await options[0].trigger('click')
    expect(wrapper.find(add).exists()).toBe(false)

    await wrapper.get('[aria-label="上移 c"]').trigger('click')
    await wrapper.get('[aria-label="移除 b"]').trigger('click')
    expect(wrapper.props('modelValue')).toEqual({ recommended_models: ['a', 'c', 'e'], default_groups: { openai: 2 } })
    expect(wrapper.find(add).exists()).toBe(true)
  })

  it('limits groups to their platform and allows returning to automatic selection', async () => {
    const wrapper = mountEditor()
    await wrapper.setProps({ active: true })
    await flushPromises()
    await wrapper.get('#plaza-default-openai').trigger('click')
    const options = wrapper.findAll('[role="option"]')
    expect(options.map(option => option.text())).toEqual(['自动选择', 'Basic', 'Pro'])
    await options[2].trigger('click')
    expect(wrapper.props('modelValue')).toEqual({ recommended_models: [], default_groups: { openai: 2 } })
    await wrapper.get('#plaza-default-openai').trigger('click')
    await wrapper.get('[role="option"]').trigger('click')
    expect(wrapper.props('modelValue')).toEqual({ recommended_models: [], default_groups: {} })
  })

  it('keeps unavailable settings after retry and lets the admin clear them explicitly', async () => {
    get.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = mountEditor({ recommended_models: ['legacy'], default_groups: { composite: 99 } })
    await wrapper.setProps({ active: true })
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('加载失败')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.get('#plaza-default-composite').text()).toContain('#99')
    await wrapper.get('#plaza-default-composite').trigger('click')
    await wrapper.get('[role="option"]').trigger('click')
    await wrapper.get('[aria-label="移除 legacy"]').trigger('click')
    expect(wrapper.props('modelValue')).toEqual({ recommended_models: [], default_groups: {} })
  })
})
