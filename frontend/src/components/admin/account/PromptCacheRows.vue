<template>
  <div v-if="rows.length" class="overflow-x-auto">
    <table class="w-full text-right text-xs tabular-nums sm:text-sm">
      <thead class="text-gray-500 dark:text-gray-400">
        <tr>
          <th class="text-left">{{ t('admin.promptCache.turn') }}</th>
          <th>{{ t('admin.promptCache.total') }}</th>
          <th>{{ t('admin.promptCache.read') }}</th>
          <th>{{ t('admin.promptCache.fresh') }}</th>
          <th>{{ t('admin.promptCache.output') }}</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-dark-600">
        <tr v-for="row in rows" :key="row.arm + row.turn">
          <th scope="row" class="py-2 text-left font-medium">
            {{ row.turn }} · {{ t('admin.promptCache.arm.' + row.arm) }}
            <span class="block text-xs font-normal text-gray-500 dark:text-gray-400">
              {{ t('admin.promptCache.rule.' + (row.rule || 'unchanged')) }}
              <span v-if="!row.ok" class="text-red-600 dark:text-red-400">{{ t('admin.promptCache.failed') }}</span>
            </span>
          </th>
          <td>{{ format(row.input_tokens) }}</td>
          <td>{{ format(row.cached_tokens) }}</td>
          <td class="font-semibold">{{ format(uncached(row)) }}</td>
          <td>{{ format(row.output_tokens) }}</td>
        </tr>
      </tbody>
    </table>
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
import { useI18n } from 'vue-i18n'
import type { CacheRound } from '@/api/admin/promptCache'
import { uncached } from './promptCacheMetrics'

defineProps<{ rows: CacheRound[] }>()
const { t, locale } = useI18n()
const format = (n?: number | null) => n == null ? t('common.unknown') : n.toLocaleString(locale.value)
</script>
