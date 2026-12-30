import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import UsageTable from '../UsageTable.vue'

vi.mock('@/stores/app', () => ({ useAppStore: () => ({}) }))
enableAutoUnmount(afterEach)

const timing = {
  ingress_body_bytes: 20 * 1024 * 1024, ingress_read_ms: 54_000, slot_wait_ms: 0, prior_attempts_ms: 0,
  upstream_acquire_ms: 50, upstream_write_ms: 620, upstream_first_output_ms: 5100,
  gateway_first_output_ms: 60_000, upstream_attempt_count: 1, stream_outcome: 1,
}
const row = {
  id: 1, request_id: 'r1', account: { name: 'US-01' }, created_at: '2026-12-30T15:42:31Z',
  request_type: 'stream', first_token_ms: 5840, duration_ms: 6230, output_tokens: 63, timing,
}
const retry = {
  ...row, id: 2, request_id: 'r2', account: { name: 'US-02' },
  timing: { ...timing, ingress_read_ms: 1000, prior_attempts_ms: 50_000, upstream_attempt_count: 2, stream_outcome: 2 },
}

function table(data = [row], admin = true, locale = 'zh') {
  return mount(UsageTable, {
    attachTo: document.body,
    props: { data, columns: [{ key: 'latency', label: 'Latency' }], showLatencyDetails: admin },
    global: {
      plugins: [createI18n({ legacy: false, locale, messages: { zh, en } })],
      stubs: {
        DataTable: {
          inheritAttrs: false,
          props: ['data'],
          template: '<div v-for="row in data" :key="row.id"><slot name="cell-latency" :row="row" /></div>',
        },
      },
    },
  })
}

const button = 'button[aria-haspopup="dialog"]'
const dialog = () => document.body.querySelector<HTMLElement>('[role="dialog"]')

async function click(el: Element) {
  el.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }))
  await nextTick()
}

describe('usage latency detail', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      return this.tagName === 'BUTTON' ? new DOMRect(700, 140, 120, 55) : new DOMRect(0, 0, 342, 340)
    })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    document.body.innerHTML = ''
  })

  it('keeps the original latency values and excludes legacy, empty and non-admin rows', () => {
    const data = [row, { ...row, id: 2, timing: null }, { ...row, id: 3, timing: {} }]
    const wrapper = table(data)
    expect(wrapper.findAll(button)).toHaveLength(1)
    for (const value of ['5.84s', '6.23s', '10.1 tok/s']) expect(wrapper.get(button).text()).toContain(value)
    expect(wrapper.findAll('[data-testid="output-tps"]')).toHaveLength(3)
    expect(table([row], false).find(button).exists()).toBe(false)
    expect(dialog()).toBeNull()
  })

  it('delays hover, lets the pointer enter the dialog, then closes after leaving both', async () => {
    const trigger = table().get(button)
    await trigger.trigger('pointerenter', { pointerType: 'mouse' })
    await vi.advanceTimersByTimeAsync(249)
    expect(dialog()).toBeNull()
    await vi.advanceTimersByTimeAsync(1)
    const panel = dialog()!
    expect(panel.dataset.side).toBe('left')
    expect(trigger.attributes('aria-controls')).toBe(panel.id)
    expect(trigger.attributes('aria-expanded')).toBe('true')
    for (const value of ['网关首输出', '60.00s', '54.00s', '90%', '230ms', '20 MiB', '正常完成']) {
      expect(panel.textContent).toContain(value)
    }
    expect(panel.textContent).not.toMatch(/并发排队|前序尝试|已固定/)
    await trigger.trigger('pointerleave')
    panel.dispatchEvent(new Event('pointerenter'))
    await vi.advanceTimersByTimeAsync(200)
    expect(dialog()).toBe(panel)
    panel.dispatchEvent(new Event('pointerleave'))
    await vi.advanceTimersByTimeAsync(160)
    expect(dialog()).toBeNull()
  })

  it('pins, ignores hover on other rows, switches by click and clears on outside press and paging', async () => {
    const wrapper = table([row, retry])
    const [a, b] = wrapper.findAll(button)
    await click(a.element)
    await a.trigger('pointerleave')
    await b.trigger('pointerenter', { pointerType: 'mouse' })
    await vi.advanceTimersByTimeAsync(300)
    expect(dialog()?.textContent).toContain('US-01')
    expect(dialog()?.textContent).toContain('已固定')
    await click(b.element)
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1)
    for (const value of ['US-02', '前序尝试', '50.00s', '2 次', '流中断']) expect(dialog()?.textContent).toContain(value)
    await b.trigger('click')
    expect(dialog()).toBeNull()
    await click(a.element)
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await nextTick()
    expect(dialog()).toBeNull()
    await click(b.element)
    await wrapper.setProps({ data: [row] })
    expect(dialog()).toBeNull()
  })

  it('focuses the close button on keyboard activation and returns focus on Escape', async () => {
    const trigger = table().get(button)
    await trigger.trigger('click')
    await nextTick()
    expect(document.activeElement).toBe(dialog()!.querySelector('button'))
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(dialog()).toBeNull()
    expect(document.activeElement).toBe(trigger.element)
  })

  it('uses a bottom panel on touch and omits shares for partial WS data', async () => {
    vi.stubGlobal('innerWidth', 390)
    const trigger = table([{
      ...row, request_type: 'ws_v2',
      timing: { upstream_write_ms: 0, gateway_first_output_ms: 1550, stream_outcome: 4 },
    }], true, 'en').get(button)
    await trigger.trigger('pointerenter', { pointerType: 'touch' })
    await vi.advanceTimersByTimeAsync(300)
    expect(dialog()).toBeNull()
    await click(trigger.element)
    expect(dialog()?.dataset.side).toBe('bottom')
    expect(dialog()?.textContent).toContain('Full message received')
    expect(dialog()?.textContent).toContain('Upload time before the full message arrived is excluded.')
    expect(dialog()?.textContent).toContain('<1 ms')
    expect(dialog()?.textContent).toContain('—')
    expect(dialog()?.textContent).toContain('Client disconnected')
    expect(dialog()?.textContent).not.toMatch(/Other time|%|Pinned/)
    dialog()!.querySelector('button')!.click()
    await nextTick()
    expect(dialog()).toBeNull()
  })

  it('includes WS message receipt without assigning zero to an unmeasured connection', async () => {
    const trigger = table([{
      ...row, request_type: 'ws_v2', timing: { ...timing, upstream_acquire_ms: null },
    }]).get(button)
    await click(trigger.element)
    const panel = dialog()!
    for (const value of ['开始接收请求', '首个数据帧头', '解压后的整条消息', '54.00s', '20 MiB', '60.00s']) {
      expect(panel.textContent).toContain(value)
    }
    const acquire = Array.from(panel.querySelectorAll('dt')).find(dt => dt.textContent?.includes('获取上游连接'))
    expect(acquire?.nextElementSibling?.textContent).toContain('—')
    expect(panel.textContent).not.toMatch(/本轮消息收齐|其他耗时|%/)
  })

  it('uses neutral ingress labels for bridged requests and includes a measured zero read time', async () => {
    const trigger = table([{
      ...row, openai_ws_mode: true,
      timing: { ...timing, ingress_body_bytes: null, ingress_read_ms: 0, gateway_first_output_ms: 6000 },
    }]).get(button)
    await click(trigger.element)
    expect(dialog()?.textContent).toContain('开始接收请求')
    expect(dialog()?.textContent).toContain('HTTP 入站')
    expect(dialog()?.textContent).toContain('<1 ms')
    expect(dialog()?.textContent).toContain('85%')
    expect(dialog()?.textContent).not.toContain('本轮消息收齐')
  })

  it('keeps the received size when the read duration is missing', async () => {
    const trigger = table([{
      ...row, request_type: 'ws_v2', timing: { ...timing, ingress_read_ms: null },
    }], true, 'en').get(button)
    await click(trigger.element)
    expect(dialog()?.textContent).toContain('20 MiB')
    expect(dialog()?.textContent).toContain('full decompressed message')
    expect(dialog()?.textContent).not.toMatch(/Upload time|Other time|%/)
  })

  it('does not infer missing durations or show an invalid breakdown for overlapping data', async () => {
    const trigger = table([{
      ...row,
      timing: { ...timing, stream_outcome: 3, gateway_first_output_ms: 50_000 },
    }]).get(button)
    await trigger.trigger('click')
    expect(dialog()?.textContent).toContain('上游失败')
    expect(dialog()?.textContent).toContain('请求进入网关')
    expect(dialog()?.textContent).not.toMatch(/其他耗时|%|NaN|Infinity/)
  })
})
