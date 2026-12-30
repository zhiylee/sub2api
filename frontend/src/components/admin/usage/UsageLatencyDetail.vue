<template>
  <Teleport to="body">
    <aside
      :id="selection.id"
      ref="panel"
      role="dialog"
      :aria-labelledby="selection.id + '-title'"
      :style="position"
      :data-side="side"
      class="fixed z-[9999] rounded-[13px] bg-[#182232] text-xs leading-[1.45] text-[#b9c6d8] shadow-xl tabular-nums dark:bg-[#263245] dark:text-[#c3cee2]"
      @pointerenter="emit('enter')"
      @pointerleave="emit('leave')"
    >
      <div class="max-h-[inherit] overflow-y-auto overscroll-contain px-4 pb-3 pt-3.5">
        <header class="flex items-center gap-2">
          <h3 :id="selection.id + '-title'" class="shrink-0 text-sm font-semibold text-white">
            {{ t('admin.usageLatency.title') }}
          </h3>
          <span class="flex min-w-0 flex-wrap items-center gap-x-1 text-[11px]">
            <span class="truncate" :title="account">{{ account }}</span>
            <span>· {{ formatTime(row.created_at) }}</span>
            <span v-if="selection.pinned && side !== 'bottom'" class="text-emerald-300">
              · {{ t('admin.usageLatency.pinned') }}
            </span>
          </span>
          <button
            ref="closeButton"
            type="button"
            class="-my-1.5 -mr-2 ml-auto grid h-8 w-8 shrink-0 place-items-center rounded-md hover:bg-white/10 hover:text-white focus-visible:ring-2 focus-visible:ring-blue-300"
            :aria-label="t('admin.usageLatency.close')"
            @click="emit('close', true)"
          >
            <Icon name="x" size="sm" :stroke-width="2" />
          </button>
        </header>
        <div class="mt-3 flex items-center justify-between gap-2 border-t border-white/15 pt-2.5 text-[13px] font-medium text-white">
          {{ t('admin.usageLatency.firstOutput') }}
          <b class="text-xl font-semibold leading-tight">{{ duration(timing.gateway_first_output_ms) }}</b>
        </div>
        <p class="mt-0.5 text-[11px]">{{ startLabel }}</p>
        <div v-if="breakdown.largest" aria-hidden="true" class="mb-2 mt-3 flex h-[7px] overflow-hidden rounded-full">
          <span
            v-for="stage in breakdown.stages"
            :key="stage.label"
            :style="{ background: stage.color, flexGrow: stage.ms ?? 0 }"
          ></span>
        </div>
        <dl class="my-2">
          <div
            v-for="stage in breakdown.stages"
            :key="stage.label"
            class="flex min-h-6 items-center gap-2"
            :class="{ 'font-semibold': stage === breakdown.largest }"
            :style="{ color: stage === breakdown.largest ? stage.color : undefined }"
          >
            <dt class="flex items-center gap-2">
              <span class="h-2 w-2 shrink-0 rounded-sm" :style="{ background: stage.color }"></span>
              {{ stage.label }}
            </dt>
            <dd class="ml-auto flex items-center gap-2">
              <span v-if="stage === breakdown.largest" class="rounded bg-white/10 px-1.5 text-[11px]">{{ breakdown.share }}%</span>
              <span :class="{ 'font-medium text-white': stage !== breakdown.largest }">{{ duration(stage.ms) }}</span>
            </dd>
          </div>
        </dl>
        <footer class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 border-t border-white/15 pt-2.5 text-[11.5px]">
          <span>{{ t(ws ? 'admin.usageLatency.ingressSize' : 'admin.usageLatency.size') }} <b class="font-medium text-white">{{ bodySize }}</b></span>
          <span>{{ t('admin.usageLatency.attempts') }}
            <b class="font-medium text-white">{{ timing.upstream_attempt_count == null ? '—' : t('admin.usageLatency.count', { count: timing.upstream_attempt_count }) }}</b>
          </span>
          <span class="font-medium" :class="outcome && (timing.stream_outcome === 1 ? 'text-emerald-300' : 'text-orange-300')">
            <span class="sr-only">{{ t('admin.usageLatency.outcome') }}</span>{{ outcome || '—' }}
          </span>
        </footer>
        <p class="mt-2 text-[11px]">
          {{ t('admin.usageLatency.note') }}
          <template v-if="ws">{{ t(hasIngress ? 'admin.usageLatency.ingressNote' : 'admin.usageLatency.wsNote') }}</template>
        </p>
      </div>
    </aside>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch, type CSSProperties } from 'vue'
import { useEventListener, useIntersectionObserver, useResizeObserver } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { formatTime } from '@/utils/format'
import { getFloatingPanelPosition } from '@/utils/floatingPanel'
import { resolveUsageRequestType } from '@/utils/usageRequestType'
import type { LatencySelection } from './useUsageLatency'

const props = defineProps<{ selection: LatencySelection }>()
const emit = defineEmits<{ enter: []; leave: []; close: [restoreFocus?: boolean] }>()
const { t } = useI18n()
const row = computed(() => props.selection.row)
const timing = computed(() => props.selection.timing)
const account = computed(() => row.value.account?.name || (row.value.account_id ? '#' + row.value.account_id : '—'))
// A WS badge may describe either side of a bridge. Older WS turns started after the full message arrived.
const ws = computed(() => resolveUsageRequestType(row.value) === 'ws_v2' || row.value.openai_ws_mode)
const hasIngress = computed(() => timing.value.ingress_read_ms != null || timing.value.ingress_body_bytes != null)
const startLabel = computed(() => {
  if (!ws.value) return t('admin.usageLatency.httpStart')
  return t(hasIngress.value ? 'admin.usageLatency.ingressStart' : 'admin.usageLatency.wsStart')
})
const outcome = computed(() => {
  switch (timing.value.stream_outcome) {
    case 1: return t('admin.usageLatency.completed')
    case 2: return t('admin.usageLatency.interrupted')
    case 3: return t('admin.usageLatency.failed')
    case 4: return t('admin.usageLatency.disconnected')
    default: return ''
  }
})

const bodySize = computed(() => {
  const bytes = timing.value.ingress_body_bytes
  if (bytes == null) return '—'
  if (bytes < 1024) return bytes + ' B'
  const mib = bytes >= 1024 * 1024
  return Number((bytes / (mib ? 1024 * 1024 : 1024)).toFixed(1)) + (mib ? ' MiB' : ' KiB')
})

function duration(ms?: number | null) {
  if (ms == null) return '—'
  if (ms === 0) return '<1 ms'
  return ms < 1000 ? ms + 'ms' : (ms / 1000).toFixed(2) + 's'
}

const breakdown = computed(() => {
  const m = timing.value
  const stages = [
    { label: t(ws.value ? 'admin.usageLatency.ingressRead' : 'admin.usageLatency.read'), ms: m.ingress_read_ms, color: '#6faafa' },
    { label: t('admin.usageLatency.wait'), ms: m.slot_wait_ms, color: '#f5c163', skip: m.slot_wait_ms === 0 },
    { label: t('admin.usageLatency.prior'), ms: m.prior_attempts_ms, color: '#f69566', skip: m.prior_attempts_ms === 0 && (m.upstream_attempt_count ?? 1) <= 1 },
    { label: t('admin.usageLatency.acquire'), ms: m.upstream_acquire_ms, color: '#9eacc5' },
    { label: t('admin.usageLatency.write'), ms: m.upstream_write_ms, color: '#56ccc1' },
    { label: t('admin.usageLatency.upstream'), ms: m.upstream_first_output_ms, color: '#b99bff' },
  ].filter(stage => !stage.skip)
  // Subtraction only makes sense for a complete, non-overlapping set of measurements.
  const total = m.gateway_first_output_ms
  const measured = stages.reduce((sum, stage) => sum + (stage.ms ?? 0), 0)
  if (total == null || total <= 0 || measured > total || stages.some(stage => stage.ms == null)) {
    return { stages, largest: null }
  }
  stages.push({ label: t('admin.usageLatency.other'), ms: total - measured, color: '#889ab7' })
  const largest = stages.reduce((a, b) => (a.ms ?? 0) >= (b.ms ?? 0) ? a : b)
  return { stages, largest, share: Math.round(100 * (largest.ms ?? 0) / total) }
})

const panel = ref<HTMLElement>()
const closeButton = ref<HTMLButtonElement>()
const side = ref<'left' | 'right' | 'vertical' | 'bottom'>('left')
const position = ref<CSSProperties>({ visibility: 'hidden' })
const px = (n: number) => Math.round(n) + 'px'

function place() {
  if (!panel.value) return
  const anchor = props.selection.anchor
  if (!anchor.isConnected) return emit('close')
  const w = document.documentElement.clientWidth || window.innerWidth
  const h = window.innerHeight
  if (w < 768) {
    side.value = 'bottom'
    position.value = { left: '8px', right: '8px', bottom: 'max(8px, env(safe-area-inset-bottom))', maxHeight: '85dvh' }
    return
  }
  const rect = anchor.getBoundingClientRect()
  const gap = 14
  const pad = 10
  const width = 342
  const leftSpace = rect.left - pad - gap
  const rightSpace = w - rect.right - pad - gap
  if (leftSpace < 280 && rightSpace < 280) {
    const p = getFloatingPanelPosition(rect, w, h, { maxWidth: width, gap, viewportPadding: pad })
    side.value = 'vertical'
    position.value = {
      left: px(p.left), width: px(p.width), maxHeight: px(p.maxHeight),
      top: p.top === null ? undefined : px(p.top), bottom: p.bottom === null ? undefined : px(p.bottom)
    }
    return
  }
  const left = leftSpace >= 280
  side.value = left ? 'left' : 'right'
  const size = Math.min(width, left ? leftSpace : rightSpace)
  const height = panel.value.getBoundingClientRect().height
  const center = (rect.top + rect.bottom) / 2
  const top = Math.max(pad, Math.min(h - pad - height, center - height / 2))
  position.value = {
    left: px(left ? rect.left - gap - size : rect.right + gap), top: px(top),
    width: px(size), maxHeight: px(h - 2 * pad),
    '--tip': px(Math.max(18, Math.min(height - 18, center - top)))
  }
}

function outside(event: Event) {
  const target = event.target as Node
  if (!panel.value?.contains(target) && !props.selection.anchor.contains(target)) emit('close')
}

watch([panel, () => props.selection], async ([el, selection]) => {
  if (!el) return
  place()
  if (selection.keyboard) {
    await nextTick()
    closeButton.value?.focus({ preventScroll: true })
  }
}, { flush: 'post' })
useResizeObserver(panel, place)
useIntersectionObserver(() => props.selection.anchor, entries => {
  if (entries.some(e => e.target === props.selection.anchor && !e.isIntersecting)) emit('close')
}, { threshold: 0 })
useEventListener(window, 'resize', place)
useEventListener(window, 'scroll', place, { capture: true, passive: true })
useEventListener(document, ['pointerdown', 'focusin'], outside, true)
useEventListener(document, 'keydown', event => {
  if (event.key === 'Escape') emit('close', props.selection.pinned)
})
</script>

<style scoped>
/* Let a pointer move slowly across the gap without leaving the hover region. */
aside[data-side='left']::before,
aside[data-side='right']::before {
  content: '';
  position: absolute;
  width: 15px;
  height: 56px;
  top: var(--tip);
  transform: translateY(-50%);
}
aside[data-side='left']::before { right: -15px; }
aside[data-side='right']::before { left: -15px; }
aside[data-side='left']::after,
aside[data-side='right']::after {
  content: '';
  position: absolute;
  top: var(--tip);
  width: 12px;
  height: 12px;
  transform: translateY(-50%) rotate(45deg);
  background: inherit;
}
aside[data-side='left']::after { right: -5px; }
aside[data-side='right']::after { left: -5px; }
aside[data-side='bottom'] { border-radius: 16px 16px 10px 10px; }
aside[data-side='bottom'] header::before {
  content: '';
  position: absolute;
  top: 7px;
  left: calc(50% - 16px);
  width: 32px;
  height: 3px;
  border-radius: 4px;
  background: #435068;
}
aside[data-side='bottom'] button { width: 44px; height: 44px; margin-block: -10px; }
</style>
