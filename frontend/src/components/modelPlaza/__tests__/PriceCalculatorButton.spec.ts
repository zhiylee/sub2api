import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { getModelPlaza, type ModelPlazaResponse } from '@/api/modelPlaza'
import PriceCalculatorButton from '../PriceCalculatorButton.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/modelPlaza', () => ({ getModelPlaza: vi.fn() }))
vi.mock('../PriceCalculator.vue', () => ({
  default: { props: ['response'], template: '<div>{{ response.description }}</div>' }
}))

enableAutoUnmount(afterEach)
const load = vi.mocked(getModelPlaza)
const plaza = { description: 'Visible prices', groups: [] }
const entry = 'button[aria-haspopup="dialog"]'
const mountButton = (response?: ModelPlazaResponse) => mount(PriceCalculatorButton, {
  props: { response },
  global: { stubs: { teleport: true } }
})

describe('PriceCalculatorButton', () => {
  beforeEach(() => {
    load.mockReset().mockResolvedValue(plaza)
  })

  it('loads only on demand and retries a failed request in the same dialog', async () => {
    load.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = mountButton()
    expect(load).not.toHaveBeenCalled()
    await wrapper.get(entry).trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('modelPlaza.loadFailed')
    await wrapper.get('.modal-body button').trigger('click')
    await vi.dynamicImportSettled()
    expect(wrapper.get('[role="dialog"]').text()).toContain(plaza.description)
    expect(load).toHaveBeenCalledTimes(2)
  })

  it('reuses the standalone plaza response', async () => {
    const wrapper = mountButton(plaza)
    await wrapper.get(entry).trigger('click')
    await vi.dynamicImportSettled()
    expect(wrapper.get('[role="dialog"]').text()).toContain(plaza.description)
    expect(load).not.toHaveBeenCalled()
  })

  it('cancels loading when closed and ignores a late response after reopening', async () => {
    let resolve!: (data: ModelPlazaResponse) => void
    load.mockReturnValueOnce(new Promise((done) => { resolve = done }))
    const wrapper = mountButton()
    await wrapper.get(entry).trigger('click')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(load.mock.calls[0][0]?.signal?.aborted).toBe(true)
    await wrapper.get(entry).trigger('click')
    await vi.dynamicImportSettled()
    resolve({ ...plaza, description: 'Stale prices' })
    await flushPromises()
    expect(wrapper.get('[role="dialog"]').text()).toContain(plaza.description)
  })
})
