import type { CacheRound } from '@/api/admin/promptCache'

export function uncached(row: CacheRound) {
  const input = row.input_tokens
  const cached = row.cached_tokens
  if (input == null || cached == null || cached < 0 || cached > input) return null
  return input - cached
}

export function cacheGap(row: CacheRound) {
  if (row.attributed_cached_tokens == null || row.cached_tokens == null || uncached(row) == null) return null
  return row.attributed_cached_tokens - row.cached_tokens
}

export function hitRate(input: number | null, cached: number | null) {
  if (input == null || input <= 0 || cached == null || cached < 0 || cached > input) return null
  return 100 * cached / input
}

function validRounds(rows: CacheRound[]) {
  return rows.length === 3 && [1, 2, 3].every(turn =>
    rows.some(row => row.turn === turn && row.ok && uncached(row) != null)
  )
}

function warmStats(rows: CacheRound[]) {
  const warm = [2, 3].map(turn => rows.find(row => row.turn === turn)!)
  const input = warm[0].input_tokens! + warm[1].input_tokens!
  const cached = warm[0].cached_tokens! + warm[1].cached_tokens!
  return {
    total: input / 2,
    fresh: (input - cached) / 2,
    share: hitRate(input, cached),
    rounds: warm
  }
}

export function summarizeWarmRounds(rows: CacheRound[], baseline?: CacheRound[]) {
  if (!validRounds(rows) || (baseline && !validRounds(baseline))) return
  const current = warmStats(rows)
  if (!baseline) {
    const [second, third] = current.rounds
    if (current.share == null) return { current, verdict: 'noInput' }
    if (!second.cached_tokens && !third.cached_tokens) return { current, verdict: 'noHits' }
    if (!second.cached_tokens || !third.cached_tokens) return { current, verdict: 'oneHit' }
    const dropped = third.input_tokens! >= second.input_tokens! && third.cached_tokens < second.cached_tokens
    return { current, verdict: dropped ? 'cacheDrop' : 'bothHit' }
  }

  const before = warmStats(baseline)
  const change = (start: number, end: number) => ({
    start, delta: end - start, percent: start ? 100 * (end - start) / start : null
  })
  const differences = current.rounds.map((row, i) => uncached(row)! - uncached(before.rounds[i])!)
  const verdict = differences.every(diff => diff < 0)
    ? 'lower'
    : differences.every(diff => diff >= 0) ? 'noGain' : 'mixed'
  return {
    current,
    verdict,
    comparison: {
      fresh: change(before.fresh, current.fresh),
      total: change(before.total, current.total),
      share: before.share
    }
  }
}
