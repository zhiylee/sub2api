<template>
  <dl
    data-testid="openai-cache-usage"
    class="grid max-w-[calc(100vw-3rem)] grid-cols-[auto_1fr] gap-x-4 gap-y-1 whitespace-normal border-t border-gray-700 pt-1.5 text-right tabular-nums [&>dt]:text-left [&>dt]:text-gray-400"
  >
    <dt>{{ t('admin.promptCache.usage.rule') }}</dt>
    <dd>{{ t('admin.promptCache.rule.' + (details.prompt_cache_rule || 'unchanged')) }}</dd>
    <dt>{{ t('admin.promptCache.usage.status') }}</dt>
    <dd :class="details.attribution_status !== 'valid' && 'text-amber-300'">
      {{ t('admin.promptCache.usage.statuses.' + details.attribution_status) }}
    </dd>
    <dt>{{ t('admin.promptCache.usage.instructions') }}</dt>
    <dd>{{ tokens(details.instructions_tokens) }} / {{ tokens(details.instructions_cached_tokens) }}</dd>
    <dt>{{ t('admin.promptCache.usage.upstream') }}</dt>
    <dd>{{ tokens(details.upstream_cache_read_tokens) }}</dd>
    <dt>{{ t('admin.promptCache.attributed') }}</dt>
    <dd>{{ tokens(details.attributed_cached_tokens) }}</dd>
    <dt>{{ t('admin.promptCache.gap') }}</dt>
    <dd :class="{ 'text-amber-300': gap }">{{ gap != null && gap > 0 ? '+' : '' }}{{ tokens(gap) }}</dd>
    <dt>{{ t('admin.promptCache.usage.subsidyTokens') }}</dt>
    <dd>{{ tokens(details.cache_subsidy_tokens) }}</dd>
    <dt>{{ t('admin.promptCache.usage.savings') }}</dt>
    <dd>{{ money(details.cache_subsidy_cost) }}</dd>
    <dt>{{ t('admin.promptCache.usage.cost') }}</dt>
    <dd>{{ money(details.cache_subsidy_upstream_cost) }}</dd>
    <dt>{{ t('admin.promptCache.usage.margin') }}</dt>
    <dd>{{ margin == null ? t('common.unknown') : margin.toFixed(2) + '%' }}</dd>
  </dl>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpenAICacheDetails } from '@/types'

const { t } = useI18n()
const props = defineProps<{ details: OpenAICacheDetails; actualCost: number }>()
const tokens = (value: number | null) => value == null ? t('common.unknown') : value.toLocaleString()
const money = (value: number | null) => value == null ? t('common.unknown') : '$' + value.toFixed(8)
const gap = computed(() => {
  const { attributed_cached_tokens, upstream_cache_read_tokens } = props.details
  return attributed_cached_tokens == null ? null : attributed_cached_tokens - upstream_cache_read_tokens
})
const margin = computed(() => {
  const cost = props.details.cache_subsidy_upstream_cost
  return cost != null && props.actualCost > 0 ? 100 * (props.actualCost - cost) / props.actualCost : null
})
</script>
