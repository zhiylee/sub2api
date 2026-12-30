import { onBeforeUnmount, shallowRef, useId, watch } from 'vue'
import type { AdminUsageLog, AdminUsageTiming } from '@/types'

export interface LatencySelection {
  id: string
  anchor: HTMLElement
  row: AdminUsageLog
  timing: AdminUsageTiming
  pinned: boolean
  keyboard: boolean
}

// One selection and one timer per table, including when rows are virtualized.
export function useUsageLatency(props: {
  showLatencyDetails?: boolean
  data: AdminUsageLog[]
  loading?: boolean
  columns: { key: string }[]
}) {
  const id = useId()
  const latencySelection = shallowRef<LatencySelection | null>(null)
  let timer: number | undefined
  const cancelLatencyTimer = () => window.clearTimeout(timer)

  function closeLatency(restoreFocus = false) {
    cancelLatencyTimer()
    const anchor = latencySelection.value?.anchor
    latencySelection.value = null
    if (restoreFocus && anchor?.isConnected) anchor.focus({ preventScroll: true })
  }

  function leaveLatency() {
    cancelLatencyTimer()
    if (latencySelection.value && !latencySelection.value.pinned) {
      timer = window.setTimeout(closeLatency, 160)
    }
  }

  function hasLatencyDetails(row: AdminUsageLog) {
    return props.showLatencyDetails && row.timing != null && Object.values(row.timing).some(v => v != null)
  }

  function latencyTrigger(row: AdminUsageLog) {
    const timing = row.timing
    if (!timing || !hasLatencyDetails(row)) return
    const active = latencySelection.value?.row === row
    return {
      type: 'button',
      class: 'rounded text-left focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-primary-500 aria-expanded:bg-primary-50 aria-expanded:ring-4 aria-expanded:ring-primary-50 dark:aria-expanded:bg-dark-700 dark:aria-expanded:ring-dark-700',
      'aria-haspopup': 'dialog',
      'aria-controls': active ? id : undefined,
      'aria-expanded': active,
      onPointerenter(event: PointerEvent) {
        if (event.pointerType === 'touch' || window.innerWidth < 768 || latencySelection.value?.pinned) return
        cancelLatencyTimer()
        const anchor = event.currentTarget as HTMLElement
        if (latencySelection.value?.anchor === anchor) return
        timer = window.setTimeout(() => {
          if (anchor.isConnected) latencySelection.value = { id, anchor, row, timing, pinned: false, keyboard: false }
        }, 250)
      },
      onPointerleave: leaveLatency,
      onClick(event: MouseEvent) {
        cancelLatencyTimer()
        const anchor = event.currentTarget as HTMLElement
        if (latencySelection.value?.anchor === anchor && latencySelection.value.pinned) {
          closeLatency(true)
          return
        }
        latencySelection.value = { id, anchor, row, timing, pinned: true, keyboard: event.detail === 0 }
      },
    }
  }

  watch([() => props.data, () => props.loading, () => props.columns, () => props.showLatencyDetails], () => closeLatency())
  onBeforeUnmount(cancelLatencyTimer)
  return { hasLatencyDetails, latencyTrigger, latencySelection, cancelLatencyTimer, leaveLatency, closeLatency }
}
