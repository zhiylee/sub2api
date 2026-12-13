<template>
  <div v-if="rows.length" class="overflow-x-auto">
    <table class="w-full text-right text-xs tabular-nums lg:text-sm">
      <thead class="hidden text-gray-500 dark:text-gray-400 md:table-header-group">
        <tr>
          <th scope="col" class="text-left">{{ t('admin.promptCache.turn') }}</th>
          <th v-for="key in columns" :key="key" scope="col" class="pl-2">{{ t('admin.promptCache.' + key) }}</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-dark-600">
        <tr v-for="{ row, values, gap } in displayRows" :key="row.arm + row.turn" class="grid grid-cols-2 gap-x-4 gap-y-1 py-2 md:table-row">
          <th scope="row" class="col-span-2 mb-1 flex flex-wrap items-center gap-x-2 text-left font-medium md:table-cell md:py-2">
            {{ row.turn }} · {{ t('admin.promptCache.arm.' + row.arm) }}
            <span class="block text-xs font-normal text-gray-500 dark:text-gray-400">
              {{ t('admin.promptCache.rule.' + (row.rule || 'unchanged')) }}
              <span v-if="!row.ok" class="text-red-600 dark:text-red-400">{{ t('admin.promptCache.failed') }}</span>
            </span>
          </th>
          <td
            v-for="key in columns"
            :key="key"
            class="flex items-baseline justify-between gap-1 md:table-cell md:pl-2"
            :class="{
              'font-semibold': key === 'fresh',
              'font-semibold text-amber-700 dark:text-amber-300': key === 'gap' && gap
            }"
          >
            <span class="text-left font-normal text-gray-500 dark:text-gray-400 md:hidden">{{ t('admin.promptCache.' + key) }}</span>
            {{ values[key] }}
          </td>
        </tr>
      </tbody>
    </table>
    <p v-if="mismatches" class="mt-2 text-xs font-medium text-amber-700 dark:text-amber-300" role="status">
      {{ t('admin.promptCache.mismatch', { count: mismatches }) }}
    </p>
    <p class="input-hint mt-1">{{ t('admin.promptCache.gapHint') }}</p>
  </div>
  <details v-if="rows.some(row => row.instructions_tokens != null || row.instructions_cached_tokens != null || row.items?.length)" class="text-xs">
    <summary class="cursor-pointer text-primary-600 dark:text-primary-400">{{ t('admin.promptCache.attribution') }}</summary>
    <div v-for="row in rows" :key="row.arm + row.turn" class="flex flex-wrap justify-between gap-x-2 py-1 tabular-nums">
      <span>{{ row.turn }} · {{ t('admin.promptCache.arm.' + row.arm) }}</span>
      <div class="text-right">
        <div>instructions · {{ format(row.instructions_tokens) }} / {{ format(row.instructions_cached_tokens) }}</div>
        <div v-for="(item, index) in row.items" :key="index">
          {{ t('admin.promptCache.item', { n: index + 1 }) }} · {{ format(item.input_tokens) }} / {{ format(item.cached_tokens) }}
        </div>
      </div>
    </div>
  </details>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CacheRound } from '@/api/admin/promptCache'
import { cacheGap, hitRate, uncached } from './promptCacheMetrics'

const props = defineProps<{ rows: CacheRound[] }>()
const { t, locale } = useI18n()
const format = (n?: number | null) => n == null ? t('common.unknown') : n.toLocaleString(locale.value)
const columns = ['total', 'read', 'hitRate', 'fresh', 'attributed', 'gap', 'output'] as const
const displayRows = computed(() => props.rows.map(row => {
  const gap = cacheGap(row)
  const rate = hitRate(row.input_tokens, row.cached_tokens)
  const values = {
    total: format(row.input_tokens),
    read: format(row.cached_tokens),
    hitRate: rate == null ? t('common.unknown') : rate.toLocaleString(locale.value, { maximumFractionDigits: 2 }) + '%',
    fresh: format(uncached(row)),
    attributed: format(row.attributed_cached_tokens),
    gap: gap != null && gap > 0 ? '+' + format(gap) : format(gap),
    output: format(row.output_tokens)
  }
  return { row, values, gap }
}))
const mismatches = computed(() => displayRows.value.filter(({ gap }) => gap).length)
</script>
