import { flushPromises, shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it, vi } from 'vitest'
import messages from '@/i18n/locales/en/admin/openAIAlphaSearch'
import OpenAIAlphaSearchSettings from '../OpenAIAlphaSearchSettings.vue'
import { applyOpenAIAlphaSearchSetting, isOpenAIAlphaSearchEnabled } from '../openAIAlphaSearch'

const { post } = vi.hoisted(() => ({ post: vi.fn() }))

vi.mock('@/api/client', () => ({ apiClient: { post } }))

const i18n = createI18n({ legacy: false, locale: 'en', messages: { en: { admin: messages } } })

describe('OpenAIAlphaSearchSettings', () => {
  it('only submits changes to the endpoint setting', () => {
    const extra = {}
    expect(isOpenAIAlphaSearchEnabled(extra)).toBe(true)
    applyOpenAIAlphaSearchSetting(extra, true)
    expect(extra).toEqual({})
    applyOpenAIAlphaSearchSetting(extra, false)
    expect(extra).toEqual({ openai_alpha_search_mode: 'disabled' })

    const stored = {
      openai_alpha_search_mode: 'disabled',
      openai_alpha_search_probe: { verdict: 'supported' },
      openai_responses_supported: true
    }
    expect(isOpenAIAlphaSearchEnabled(stored)).toBe(false)
    const unchanged = { ...stored }
    applyOpenAIAlphaSearchSetting(unchanged, false)
    expect(unchanged).toEqual({ openai_responses_supported: true })
    applyOpenAIAlphaSearchSetting(stored, true)
    expect(stored).toEqual({
      openai_alpha_search_mode: 'auto',
      openai_responses_supported: true
    })
  })

  it('requires saving changes to upstream settings before probing', async () => {
    post.mockClear()
    const wrapper = shallowMount(OpenAIAlphaSearchSettings, {
      props: { accountId: 42, settingsChanged: true },
      global: { plugins: [i18n] }
    })
    expect(wrapper.get('[role="status"]').text()).toContain('Save your changes before probing')
    const button = wrapper.get<HTMLButtonElement>('[data-testid="openai-alpha-search-probe"]')
    expect(button.element.disabled).toBe(true)
    await button.trigger('click')
    expect(post).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('shows an inconclusive result and whether prior evidence still applies', async () => {
    const event = {
      type: 'test_complete',
      success: true,
      data: {
        verdict: 'unknown',
        checked_at: '2026-12-10T12:00:00Z',
        model: 'gpt-6.2-sol',
        http_status: 400,
        retained: { verdict: 'supported', checked_at: '2026-12-10T11:58:00Z' }
      }
    }
    post.mockResolvedValueOnce({ data: `data: ${JSON.stringify(event)}\n\n` })
    const wrapper = shallowMount(OpenAIAlphaSearchSettings, {
      props: { accountId: 42 },
      global: { plugins: [i18n] }
    })
    expect(wrapper.get('[role="status"]').text()).toContain('No probe result yet')
    await wrapper.get('[data-testid="openai-alpha-search-probe"]').trigger('click')
    await flushPromises()

    expect(post).toHaveBeenCalledWith(
      '/admin/accounts/42/test',
      { mode: 'alpha_search' },
      { responseType: 'text', signal: expect.any(AbortSignal) }
    )
    expect(wrapper.get('[role="status"]').text()).toContain('Last probe could not confirm support')
    expect(wrapper.get('[role="status"]').text()).toContain('gpt-6.2-sol')
    expect(wrapper.get('[role="status"]').text()).toContain('HTTP 400')
    expect(wrapper.get('[role="status"]').text()).toContain('The previous confirmation of support still applies.')
    wrapper.unmount()
  })
})
