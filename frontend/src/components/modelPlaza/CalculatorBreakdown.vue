<template>
  <section class="flex min-w-0 flex-col overflow-hidden rounded-xl border border-primary-100 dark:border-primary-800/50">
    <div class="bg-primary-50/80 px-3 py-4 text-primary-800 dark:bg-primary-900/30 dark:text-primary-300 sm:px-5">
      <div class="flex flex-wrap items-baseline justify-between gap-x-2 font-semibold">
        {{ t('modelPlaza.calculator.estimated') }}
        <span class="text-xs font-medium">{{ t('modelPlaza.calculator.standardUsage') }}</span>
      </div>
      <div class="my-1.5 flex flex-wrap items-baseline gap-x-3">
        <strong aria-live="polite" aria-atomic="true" class="break-all text-3xl font-bold tracking-tight sm:text-4xl">
          {{ paid.total == null ? t('modelPlaza.calculator.unavailable') : formatCost(paid.total) }}
        </strong>
        <span v-if="paid.total != null" class="text-xs text-gray-600 dark:text-dark-300">
          {{ t('modelPlaza.calculator.perMillion', { cost: formatCost(paid.total * 1_000_000 / TOTAL_TOKENS, 4) }) }}
        </span>
      </div>
      <div class="mt-3 flex flex-wrap justify-between gap-x-2 border-t border-primary-100 pt-2.5 text-[13px] text-gray-700 dark:border-primary-800/60 dark:text-dark-200">
        {{ t('modelPlaza.calculator.official') }}
        <b class="font-semibold">{{ official.total == null ? t('modelPlaza.calculator.noReference') : formatCost(official.total) }}</b>
      </div>
    </div>

    <button
      type="button" class="toggle items-center justify-center gap-1 py-3 text-xs text-primary-700 dark:text-primary-300"
      :aria-expanded="expanded" :aria-controls="detailsId" @click="expanded = !expanded"
    >
      {{ expanded ? t('modelPlaza.calculator.hideDetails') : t('modelPlaza.calculator.showDetails') }}
      <Icon name="chevronDown" size="xs" :class="{ 'rotate-180': expanded }" />
    </button>
    <div :id="detailsId" class="details flex flex-1 flex-col justify-evenly gap-3 p-3 sm:p-4">
      <div v-if="paid.total">
        <div class="flex flex-wrap justify-between gap-x-2 text-xs">
          <b class="font-medium">{{ t('modelPlaza.calculator.breakdown') }}</b>
          <span class="text-gray-500 dark:text-dark-400">
            {{ t('modelPlaza.calculator.share', { item: labels[largest.key], percent: ((largest.cost ?? 0) / paid.total * 100).toFixed(1) }) }}
          </span>
        </div>
        <div aria-hidden="true" class="mt-2 flex h-2 gap-0.5 overflow-hidden rounded-full">
          <span v-for="row in paid.rows" v-show="row.cost" :key="row.key" :class="colors[row.key]" :style="{ flexGrow: (row.cost ?? 0) / paid.total }"></span>
        </div>
      </div>
      <div class="flex rounded-lg bg-gray-100/80 p-1 dark:bg-dark-900/60">
        <button
          v-for="mode in ['fees', 'prices'] as const" :key="mode" type="button"
          class="flex-1 rounded-md py-1 text-xs text-gray-600 dark:text-dark-300"
          :aria-pressed="display === mode" @click="display = mode"
        >{{ t(`modelPlaza.calculator.${mode}`) }}</button>
      </div>
      <table class="w-full table-fixed text-right text-xs" :aria-label="t(`modelPlaza.calculator.${display}`)">
        <thead class="text-gray-500 dark:text-dark-400">
          <tr>
            <th>{{ t('modelPlaza.calculator.item') }}</th>
            <th>{{ t('modelPlaza.calculator.usage') }}</th>
            <th>{{ t('modelPlaza.calculator.officialApi') }}</th>
            <th>{{ t('modelPlaza.calculator.paid') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, i) in paid.rows" :key="row.key" class="border-t border-gray-100 dark:border-dark-700">
            <th scope="row">
              <i class="mr-1 inline-block h-2 w-2 rounded-sm" :class="colors[row.key]"></i>{{ labels[row.key] }}
              <small class="inline-usage text-gray-500 dark:text-dark-400">{{ formatVolume(row.tokens) }}</small>
            </th>
            <td>{{ formatVolume(row.tokens) }}</td>
            <td>{{ displayValue(official.rows[i]) }}</td>
            <td class="font-semibold text-gray-900 dark:text-white">{{ displayValue(row) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { formatScaled } from '@/utils/pricing'
import { estimate, formatCost, formatVolume, TOTAL_TOKENS, type Quote, type Usage } from './priceCalculator'

const props = defineProps<{ quote: Quote; usage: Usage }>()
const { t } = useI18n()
const detailsId = useId()
const expanded = ref(false)
const display = ref<'fees' | 'prices'>('fees')
const labels = computed(() => ({
  input: t('modelPlaza.calculator.uncached'),
  cached: t('availableChannels.pricing.cacheReadPrice'),
  output: t('modelPlaza.table.output')
}))
const colors = { input: 'bg-blue-400', cached: 'bg-primary-600', output: 'bg-violet-400' }
const paid = computed(() => estimate(props.quote.prices, props.usage))
const official = computed(() => estimate(props.quote.official, props.usage))
const largest = computed(() => paid.value.rows.reduce((a, b) => (a.cost ?? 0) >= (b.cost ?? 0) ? a : b))

function displayValue(row: ReturnType<typeof estimate>['rows'][number]) {
  if (display.value === 'fees') return formatCost(row.cost, 3)
  return row.unit == null ? '—' : formatScaled(row.unit, 1_000_000, 2)
}
</script>

<style scoped>
section { container-type: inline-size; }
.toggle, .inline-usage { display: none; }
button[aria-pressed=true] {
  @apply bg-white font-semibold text-primary-700 shadow-sm dark:bg-dark-700 dark:text-primary-300;
}
th, td { @apply py-2 pl-1; overflow-wrap: anywhere; }
th { @apply font-normal; }
th:first-child { @apply pl-0 text-left; }
@container (max-width: 312px) {
  .inline-usage { @apply ml-3 block text-[11px]; }
  tr > :nth-child(2) { display: none; }
}
@media (max-width: 699px) {
  .toggle { display: flex; }
  .toggle[aria-expanded=false] + .details { display: none; }
}
@media (pointer: coarse) {
  button { min-height: 44px; }
}
</style>
