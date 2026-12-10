import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import type { AccountErrorPolicyDefaults } from '@/api/admin/accountErrorPolicyDefaults'
import enCommon from '@/i18n/locales/en/common'
import enSettings from '@/i18n/locales/en/admin/settings'
import zhCommon from '@/i18n/locales/zh/common'
import zhSettings from '@/i18n/locales/zh/admin/settings'
import AccountErrorPolicyDefaultsSettings from '../AccountErrorPolicyDefaultsSettings.vue'

const mocks = vi.hoisted(() => ({
  getAccountErrorPolicyDefaults: vi.fn(),
  updateAccountErrorPolicyDefaults: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('@/api/admin/accountErrorPolicyDefaults', () => mocks)
vi.mock('@/stores', () => ({ useAppStore: () => mocks }))

enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.resetAllMocks()
  mocks.getAccountErrorPolicyDefaults.mockResolvedValue({
    pool_mode_retry_status_codes: [401, 429],
    custom_error_codes: [529],
  })
  mocks.updateAccountErrorPolicyDefaults.mockImplementation(async (settings: AccountErrorPolicyDefaults) => settings)
})

function mountCard(active: boolean) {
  const i18n = createI18n({
    legacy: false,
    locale: 'en',
    messages: {
      en: { ...enCommon, admin: enSettings },
      zh: { ...zhCommon, admin: zhSettings },
    },
  })
  const wrapper = mount(AccountErrorPolicyDefaultsSettings, { props: { active }, global: { plugins: [i18n] } })
  return { wrapper, i18n }
}

describe('AccountErrorPolicyDefaultsSettings', () => {
  it('loads on activation, validates draft codes, saves canonical lists, and clears either default', async () => {
    const { wrapper, i18n } = mountCard(false)
    expect(mocks.getAccountErrorPolicyDefaults).not.toHaveBeenCalled()

    await wrapper.setProps({ active: true })
    await flushPromises()
    const retryCodes = wrapper.get<HTMLInputElement>('#default-pool-retry-codes')
    const customCodes = wrapper.get<HTMLInputElement>('#default-custom-error-codes')
    expect(retryCodes.element.value).toBe('401, 429')
    expect(customCodes.element.value).toBe('529')

    await retryCodes.setValue('600, 429')
    expect(retryCodes.attributes('aria-invalid')).toBe('true')
    expect(wrapper.text()).toContain(enSettings.settings.accountErrorPolicyDefaults.invalidCodes)
    await retryCodes.trigger('keydown', { key: 'Enter' })
    expect(mocks.updateAccountErrorPolicyDefaults).not.toHaveBeenCalled()

    await retryCodes.setValue('503, 429, 503')
    await customCodes.setValue('')
    await wrapper.setProps({ active: false })
    await wrapper.setProps({ active: true })
    expect(mocks.getAccountErrorPolicyDefaults).toHaveBeenCalledTimes(1)
    expect(retryCodes.element.value).toBe('503, 429, 503')

    i18n.global.locale.value = 'zh'
    await flushPromises()
    expect(wrapper.text()).toContain(zhSettings.settings.accountErrorPolicyDefaults.retryCodesHint)
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(mocks.updateAccountErrorPolicyDefaults).toHaveBeenLastCalledWith({
      pool_mode_retry_status_codes: [429, 503],
      custom_error_codes: [],
    })
    expect(retryCodes.element.value).toBe('429, 503')
    expect(customCodes.element.value).toBe('')
    expect(mocks.showSuccess).toHaveBeenLastCalledWith(zhCommon.common.saved)

    await retryCodes.setValue('')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(mocks.updateAccountErrorPolicyDefaults).toHaveBeenLastCalledWith({
      pool_mode_retry_status_codes: [],
      custom_error_codes: [],
    })
  })

  it('offers a localized retry after a load failure', async () => {
    mocks.getAccountErrorPolicyDefaults.mockRejectedValueOnce(new Error('request failed'))
    const { wrapper } = mountCard(true)
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe(enSettings.settings.accountErrorPolicyDefaults.loadFailed)
    expect(wrapper.get('button').text()).toBe(enCommon.common.tryAgain)

    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('#default-pool-retry-codes').element.value).toBe('401, 429')
  })
})
