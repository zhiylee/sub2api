import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import type { RequestStructureLogSettings } from '@/api/admin/requestStructureLog'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import Card from '../RequestStructureLogSettings.vue'

const mocks = vi.hoisted(() => ({
  simpleMode: false,
  getRequestStructureLog: vi.fn(),
  updateRequestStructureLog: vi.fn(),
  testRequestStructureLog: vi.fn(),
  getAllIncludingInactive: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn()
}))
vi.mock('@/api/admin/requestStructureLog', () => mocks)
vi.mock('@/api/admin/groups', () => mocks)
vi.mock('@/stores', () => ({ useAppStore: () => mocks, useAuthStore: () => ({ isSimpleMode: mocks.simpleMode }) }))

const settings: RequestStructureLogSettings = {
  enabled: false, scope: 'all', group_ids: [],
  capture_instructions: false, instruction_scope: 'selected_groups', instruction_group_ids: []
}
const status = { configured: true, active: false, queue_depth: 2, dropped: 1, revision: 123 }

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  mocks.simpleMode = false
  mocks.getRequestStructureLog.mockResolvedValue({ settings, status })
  mocks.updateRequestStructureLog.mockImplementation(async (settings: RequestStructureLogSettings) =>
    ({ settings, status: { ...status, active: settings.enabled } }))
  mocks.testRequestStructureLog.mockResolvedValue({ trace_id: 'test-123', status })
  mocks.getAllIncludingInactive.mockResolvedValue([{ id: 7, name: 'Demo', platform: 'openai' }])
})

function mountCard(active = true) {
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en, zh } })
  const wrapper = mount(Card, { props: { active }, global: { plugins: [i18n], stubs: { GroupBadge: true } } })
  return { wrapper, i18n }
}

describe('Request structure log settings', () => {
  it('loads on activation, tests with no payload, and saves only the selected groups', async () => {
    const { wrapper, i18n } = mountCard(false)
    expect(mocks.getRequestStructureLog).not.toHaveBeenCalled()
    await wrapper.setProps({ active: true })
    await flushPromises()
    expect(mocks.getAllIncludingInactive).not.toHaveBeenCalled()
    const save = wrapper.get<HTMLButtonElement>('button.btn-primary')
    expect(save.element.disabled).toBe(true)
    const test = wrapper.findAll('button').find(button => button.text() === en.admin.settings.requestStructureLog.test)!
    await test.trigger('click')
    await flushPromises()
    expect(mocks.testRequestStructureLog).toHaveBeenCalledWith()
    expect(wrapper.text()).toContain('test-123')
    expect(mocks.updateRequestStructureLog).not.toHaveBeenCalled()

    await wrapper.get('[role="switch"]').trigger('click')
    await wrapper.get('input[value="selected_groups"]').setValue()
    await flushPromises()
    expect(save.element.disabled).toBe(true)
    await wrapper.get('input[type="checkbox"]').setValue(true)
    expect(save.element.disabled).toBe(false)
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith({ ...settings, enabled: true, scope: 'selected_groups', group_ids: [7] })
    expect(save.element.disabled).toBe(true)
    i18n.global.locale.value = 'zh'
    await flushPromises()
    expect(wrapper.text()).toContain(zh.admin.settings.requestStructureLog.active)

    await wrapper.get('input[value="all"]').setValue()
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith({ ...settings, enabled: true })
  })

  it('defaults legacy settings to no instruction text and requires an explicit group or all groups', async () => {
    const legacy = { enabled: true, scope: 'all', group_ids: [] }
    mocks.getRequestStructureLog.mockResolvedValueOnce({ settings: legacy, status })
    const { wrapper } = mountCard()
    await flushPromises()
    const capture = wrapper.get('#request-structure-log-instructions')
    const save = wrapper.get<HTMLButtonElement>('button.btn-primary')
    expect(capture.attributes('aria-checked')).toBe('false')
    expect(mocks.getAllIncludingInactive).not.toHaveBeenCalled()
    await capture.trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[name="request-structure-log-instruction-scope"][value="selected_groups"]').element.checked).toBe(true)
    expect(save.element.disabled).toBe(true)
    await wrapper.get('input[type="checkbox"]').setValue(true)
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith({
      ...settings, enabled: true, capture_instructions: true, instruction_group_ids: [7]
    })
    expect(save.element.disabled).toBe(true)

    await wrapper.get('input[name="request-structure-log-instruction-scope"][value="all"]').setValue()
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenLastCalledWith({
      ...settings, enabled: true, capture_instructions: true, instruction_scope: 'all'
    })
  })

  it('keeps disjoint scopes separate and allows disabling either switch with no instruction groups', async () => {
    const saved = { ...settings, enabled: true, scope: 'selected_groups', group_ids: [7], capture_instructions: true }
    mocks.getRequestStructureLog.mockResolvedValueOnce({
      settings: { ...saved, instruction_group_ids: [7] }, status
    })
    mocks.getAllIncludingInactive.mockResolvedValueOnce([
      { id: 7, name: 'Demo', platform: 'openai' }, { id: 8, name: 'Other', platform: 'openai' }
    ])
    const { wrapper } = mountCard()
    await flushPromises()
    expect(mocks.getAllIncludingInactive).toHaveBeenCalledTimes(1)
    const save = wrapper.get<HTMLButtonElement>('button.btn-primary')
    const [, instructions] = wrapper.findAll('fieldset fieldset')
    await instructions.get('input[type="checkbox"][value="7"]').setValue(false)
    expect(save.element.disabled).toBe(true)
    await instructions.get('input[type="checkbox"][value="8"]').setValue(true)
    expect(wrapper.text()).toContain(en.admin.settings.requestStructureLog.noOverlap)
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith({ ...saved, instruction_group_ids: [8] })

    await instructions.get('input[type="checkbox"][value="8"]').setValue(false)
    await wrapper.get('#request-structure-log-instructions').trigger('click')
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenLastCalledWith({ ...saved, capture_instructions: false })

    await wrapper.get('#request-structure-log-instructions').trigger('click')
    expect(save.element.disabled).toBe(true)
    await wrapper.get('#request-structure-log-enabled').trigger('click')
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenLastCalledWith({ ...saved, enabled: false })
  })

  it('preserves unlisted IDs in both scopes until explicitly removed, even in simple mode', async () => {
    mocks.simpleMode = true
    const saved = {
      ...settings, enabled: true, scope: 'selected_groups', group_ids: [9],
      capture_instructions: true, instruction_group_ids: [10]
    }
    mocks.getRequestStructureLog.mockResolvedValueOnce({ settings: saved, status })
    const { wrapper } = mountCard()
    await flushPromises()
    const [structure, instructions] = wrapper.findAll('fieldset fieldset')
    const save = wrapper.get<HTMLButtonElement>('button.btn-primary')
    expect(structure.get('button').text()).toContain('#9')
    expect(instructions.get('button').text()).toContain('#10')
    await structure.get('input[type="checkbox"]').setValue(true)
    expect(structure.get('button').text()).toContain('#9')
    await structure.get('button').trigger('click')
    await instructions.get('button').trigger('click')
    expect(save.element.disabled).toBe(true)
    await instructions.get('input[type="checkbox"]').setValue(true)
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith({
      ...saved, group_ids: [7], instruction_group_ids: [7]
    })
  })

  it('allows turning off instruction text without changing scopes when group loading fails', async () => {
    const saved = {
      ...settings, enabled: true, scope: 'selected_groups', group_ids: [7],
      capture_instructions: true, instruction_group_ids: [7]
    }
    mocks.getRequestStructureLog.mockResolvedValueOnce({ settings: saved, status })
    mocks.getAllIncludingInactive.mockRejectedValueOnce(new Error('Unavailable'))
    const { wrapper } = mountCard()
    await flushPromises()
    expect(wrapper.text()).toContain(en.admin.settings.requestStructureLog.groupsFailed)
    const save = wrapper.get<HTMLButtonElement>('button.btn-primary')
    await wrapper.get('input[name="request-structure-log-instruction-scope"][value="all"]').setValue()
    expect(save.element.disabled).toBe(true)
    await wrapper.get('input[name="request-structure-log-instruction-scope"][value="selected_groups"]').setValue()
    await wrapper.get('#request-structure-log-instructions').trigger('click')
    await save.trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith({ ...saved, capture_instructions: false })
  })

  it('prevents activation without deployment credentials and still allows disabling', async () => {
    const missing = { ...status, configured: false }
    mocks.getRequestStructureLog.mockResolvedValueOnce({ settings, status: missing })
    const { wrapper } = mountCard()
    await flushPromises()
    expect(wrapper.get<HTMLButtonElement>('[role="switch"]').element.disabled).toBe(true)
    expect(wrapper.text()).toContain(en.admin.settings.requestStructureLog.notConfigured)
    mocks.getRequestStructureLog.mockResolvedValueOnce({ settings: { ...settings, enabled: true }, status: missing })
    await wrapper.setProps({ active: false })
    await wrapper.setProps({ active: true })
    await flushPromises()
    await wrapper.get('[role="switch"]').trigger('click')
    await wrapper.get('button.btn-primary').trigger('click')
    await flushPromises()
    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith(settings)
  })

  it('preserves the saved group scope when turning off after clearing the last group', async () => {
    const saved = { ...settings, enabled: true, scope: 'selected_groups', group_ids: [7] }
    mocks.getRequestStructureLog.mockResolvedValueOnce({ settings: saved, status: { ...status, active: true } })
    const { wrapper } = mountCard()
    await flushPromises()

    const save = wrapper.get<HTMLButtonElement>('button.btn-primary')
    await wrapper.get('input[type="checkbox"]').setValue(false)
    expect(save.element.disabled).toBe(true)

    await wrapper.get('[role="switch"]').trigger('click')
    expect(save.element.disabled).toBe(false)
    await save.trigger('click')
    await flushPromises()

    expect(mocks.updateRequestStructureLog).toHaveBeenCalledWith({ ...saved, enabled: false })
  })
})
