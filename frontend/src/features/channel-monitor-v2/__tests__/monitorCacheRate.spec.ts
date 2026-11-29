import { describe, expect, it } from 'vitest'
import { formatMonitorCacheRate, formatMonitorPercent, monitorCacheRate } from '../monitorFormat'

describe('channel monitor cache samples', () => {
  it('shows a dash and leaves the chart point empty when there are no samples', () => {
    const metric = { cache_rate: 0, cache_rate_has_samples: false }

    expect(formatMonitorCacheRate(metric)).toBe('—')
    expect(monitorCacheRate(metric)).toBeNull()
  })

  it('shows a measured zero as a percentage and accepts responses without the sample flag', () => {
    const metric = { cache_rate: 0, cache_rate_has_samples: true }

    expect(formatMonitorCacheRate(metric)).toBe(formatMonitorPercent(0))
    expect(monitorCacheRate(metric)).toBe(0)
    expect(monitorCacheRate({ cache_rate: 0.75 })).toBe(0.75)
  })
})
