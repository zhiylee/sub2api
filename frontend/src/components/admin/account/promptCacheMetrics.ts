import type { CacheRound } from '@/api/admin/promptCache'

export function uncached(row: CacheRound) {
  const input = row.input_tokens
  const cached = row.cached_tokens
  if (input == null || cached == null || cached < 0 || cached > input) return null
  return input - cached
}

export function validRounds(rows: CacheRound[]) {
  return rows.length === 3 && [1, 2, 3].every(turn =>
    rows.some(row => row.turn === turn && row.ok && uncached(row) != null)
  )
}

export function compareWarmRounds(baseline: CacheRound[], candidate: CacheRound[]) {
  if (!validRounds(baseline) || !validRounds(candidate)) return
  const warm = (rows: CacheRound[]) => [2, 3].map(turn => rows.find(row => row.turn === turn)!)
  const before = warm(baseline)
  const after = warm(candidate)
  const share = (rows: CacheRound[]) => {
    const input = rows.reduce((sum, row) => sum + row.input_tokens!, 0)
    const cached = rows.reduce((sum, row) => sum + row.cached_tokens!, 0)
    return input > 0 ? 100 * cached / input : null
  }
  const change = (value: (row: CacheRound) => number) => {
    const mean = (rows: CacheRound[]) => (value(rows[0]) + value(rows[1])) / 2
    const start = mean(before)
    const end = mean(after)
    return { start, end, delta: end - start, percent: start ? 100 * (end - start) / start : null }
  }
  const differences = after.map((row, i) => uncached(row)! - uncached(before[i])!)
  const verdict = differences.every(diff => diff < 0)
    ? 'lower'
    : differences.every(diff => diff >= 0) ? 'noGain' : 'mixed'
  return {
    verdict,
    share: { start: share(before), end: share(after) },
    fresh: change(row => uncached(row)!),
    total: change(row => row.input_tokens!)
  }
}
