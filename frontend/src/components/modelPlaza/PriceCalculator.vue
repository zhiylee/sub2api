<template>
  <p v-if="!selected" class="py-10 text-center text-sm text-gray-500 dark:text-dark-400">
    {{ t('modelPlaza.calculator.empty') }}
  </p>
  <div v-else class="calculator text-sm tabular-nums text-gray-800 dark:text-dark-100">
    <section class="border-b border-gray-100 pb-4 dark:border-dark-700" @keydown.esc="closeSearch">
      <div class="mb-2 flex items-center justify-between gap-2">
        <h4 class="flex flex-wrap items-baseline gap-x-2 font-semibold">
          {{ expanded ? t('modelPlaza.calculator.all') : t('modelPlaza.calculator.compare') }}
          <span class="text-xs font-normal text-gray-500 dark:text-dark-400">{{ t('modelPlaza.calculator.estimated') }}</span>
        </h4>
        <button
          type="button" class="flex shrink-0 items-center gap-1 py-1 text-[13px] font-medium text-primary-700 dark:text-primary-300"
          :aria-expanded="expanded" :aria-controls="listId" @click="toggleModels"
        >
          <Icon v-if="!expanded" name="search" size="sm" />
          {{ expanded ? t('modelPlaza.calculator.collapse') : t('modelPlaza.calculator.all') + ' ' + quotes.size }}
        </button>
      </div>
      <input
        v-if="expanded" ref="search" v-model="query" class="input mb-3" type="search" autocomplete="off"
        :aria-label="t('modelPlaza.calculator.search')" :placeholder="t('modelPlaza.calculator.search')"
        @keydown.enter.prevent="selectFirst"
      />
      <div
        :id="listId" ref="cards" class="cards grid grid-cols-2 gap-2"
        :class="{ 'max-h-64 overflow-y-auto p-1': expanded }"
      >
        <button
          v-for="quote in cardsToShow" :key="quote.model.name" type="button"
          class="choice grid content-start gap-0.5 text-left"
          :aria-pressed="quote === selected" @click="selectModel(quote)"
        >
          <span class="font-medium">{{ quote.model.name }}</span>
          <b class="text-base font-semibold sm:text-lg">{{ price(quote) }}</b>
          <span class="truncate text-[11px] text-gray-500 dark:text-dark-400">{{ groupLabel(quote) }}</span>
        </button>
      </div>
      <p v-if="!cardsToShow.length" role="status" class="text-center text-gray-500 dark:text-dark-400">
        {{ t('modelPlaza.noSearchResult') }}
      </p>
    </section>

    <div class="body my-4 grid gap-5">
      <div class="min-w-0 space-y-5">
        <section>
          <h4 class="mb-2 flex items-baseline justify-between gap-2 font-semibold">
            {{ t('modelPlaza.filters.groupLabel') }}
            <span class="truncate text-xs font-normal text-gray-500 dark:text-dark-400">{{ selected.model.name }}</span>
          </h4>
          <div class="grid gap-1.5">
            <button
              v-for="quote in quotes.get(selected.model.name)" :key="quote.group.id + ':' + quote.model.platform"
              type="button" class="choice group-quote flex items-center gap-1.5 text-left"
              :aria-pressed="quote === selected" @click="selectGroup(quote)"
            >
              <span>{{ groupLabel(quote) }}</span>
              <span v-if="quote.recommended" role="img" :aria-label="t('modelPlaza.calculator.recommended')">👍</span>
              <span
                v-if="quote.group.user_rate_multiplier == null && quote.rate < quote.group.rate_multiplier"
                class="inline-flex shrink-0 items-center gap-1 rounded-md bg-amber-100 px-1.5 py-0.5 text-xs font-semibold text-amber-900 dark:bg-amber-900/30 dark:text-amber-300"
              >
                <Icon name="gift" size="xs" aria-hidden="true" />{{ quote.rate }}×
              </span>
              <span v-else class="text-xs text-gray-500 dark:text-dark-400">{{ quote.rate }}×</span>
              <b class="ml-auto font-semibold">{{ price(quote) }}</b>
            </button>
          </div>
        </section>
        <CalculatorUsage v-model="settings" :usage="usage" />
      </div>
      <CalculatorBreakdown :quote="selected" :usage="usage" />
    </div>
    <div class="flex items-start gap-1.5 border-t border-gray-100 pt-3 text-xs leading-relaxed text-gray-500 dark:border-dark-700 dark:text-dark-400">
      <Icon name="infoCircle" size="sm" class="mt-0.5 shrink-0" />
      <p aria-live="polite">
        {{ contextNote }} <span class="whitespace-nowrap">· {{ t('modelPlaza.calculator.noWriteFee') }}</span>
        <template v-if="hasPeakRate(selected.group) || selected.model.time_pricing?.periods.length">
          · {{ t('modelPlaza.calculator.standardTime') }}
        </template>
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { PLAZA_CALCULATOR_MAX_MODELS, type ModelPlazaResponse } from '@/api/modelPlaza'
import Icon from '@/components/icons/Icon.vue'
import { hasPeakRate } from '@/utils/peak-rate'
import { platformLabel } from '@/utils/platformColors'
import CalculatorBreakdown from './CalculatorBreakdown.vue'
import CalculatorUsage from './CalculatorUsage.vue'
import { collectQuotes, contextThreshold, estimate, formatCost, splitTokens, type Quote } from './priceCalculator'

const props = defineProps<{ response: ModelPlazaResponse }>()
const { t } = useI18n()
const settings = ref({ input: 150, output: 1, hit: 92 })
const usage = computed(() => {
  const { input, output, hit } = settings.value
  return splitTokens(input, output, hit)
})
const quotes = computed(() => collectQuotes(props.response))
const featured = computed(() => {
  const names = props.response.calculator?.recommended_models.filter(name => quotes.value.has(name)) ?? []
  return (names.length ? names : [...quotes.value.keys()]).slice(0, PLAZA_CALCULATOR_MAX_MODELS)
})

const modelName = ref('')
const platform = ref('')
const choices = ref(new Map<string, { id: number; modelPlatform: string }>())
const expanded = ref(false)
const query = ref('')
const search = ref<HTMLInputElement>()
const cards = ref<HTMLElement>()
const listId = useId()

// 跨平台同名模型优先保留当前平台。平台内依次使用手选、后台推荐、首个可见分组。
function preferred(list: Quote[]) {
  const samePlatform = list.filter(q => q.group.platform === platform.value)
  const candidates = samePlatform.length ? samePlatform : list
  const chosen = candidates.filter(q => choices.value.get(q.group.platform)?.id === q.group.id)
  // 组合分组中同名模型可来自不同平台，只有重名时才需要具体平台消歧。
  const exact = chosen.find(q => choices.value.get(q.group.platform)?.modelPlatform === q.model.platform)
  return exact ?? chosen[0] ?? candidates.find(q => q.recommended) ?? candidates[0]
}

const selected = computed(() => {
  const list = quotes.value.get(modelName.value) ?? quotes.value.get(featured.value[0])
  return list && preferred(list)
})

function normalized(value: string) {
  return value.toLowerCase().replace(/[ _-]/g, '')
}

const cardsToShow = computed(() => {
  let names = [...featured.value]
  if (expanded.value) {
    names.push(...[...quotes.value.keys()].filter(name => !names.includes(name)))
  } else if (selected.value && !names.includes(selected.value.model.name)) {
    names = [...names.slice(0, PLAZA_CALCULATOR_MAX_MODELS - 1), selected.value.model.name]
  }
  const term = normalized(query.value.trim())
  return names.flatMap(name => {
    const list = quotes.value.get(name)!
    const matches = normalized(name).includes(term) ? list : list.filter(q => normalized(q.group.name).includes(term))
    return matches.length ? [preferred(matches)] : []
  })
})

function selectGroup(quote: Quote) {
  platform.value = quote.group.platform
  choices.value.set(platform.value, { id: quote.group.id, modelPlatform: quote.model.platform })
}

function selectModel(quote: Quote) {
  modelName.value = quote.model.name
  platform.value = quote.group.platform
  if (query.value.trim() && !normalized(modelName.value).includes(normalized(query.value))) selectGroup(quote)
  if (expanded.value) toggleModels()
}

function selectFirst(event: KeyboardEvent) {
  if (!event.isComposing && cardsToShow.value.length) selectModel(cardsToShow.value[0])
}

async function toggleModels() {
  expanded.value = !expanded.value
  query.value = ''
  await nextTick()
  if (expanded.value) search.value?.focus()
  else cards.value?.querySelector<HTMLButtonElement>('[aria-pressed=true]')?.focus()
}

function closeSearch(event: KeyboardEvent) {
  if (!expanded.value) return
  event.stopPropagation()
  event.preventDefault()
  toggleModels()
}

function groupLabel(quote: Quote) {
  return quote.group.platform === 'composite'
    ? `${quote.group.name} · ${platformLabel(quote.model.platform)}`
    : quote.group.name
}

function price(quote: Quote) {
  return formatCost(estimate(quote.prices, usage.value).total)
}

const contextNote = computed(() => {
  const tier = selected.value && contextThreshold(selected.value)
  if (!tier) return t('modelPlaza.calculator.noLongContext')
  const key = tier.inclusive ? 'modelPlaza.calculator.atLimit' : 'modelPlaza.calculator.aboveLimit'
  return t(key, { limit: tier.limit })
})
</script>

<style scoped>
.choice {
  @apply min-w-0 rounded-xl border border-gray-200 px-2.5 py-2 text-[13px] text-gray-700 hover:border-primary-600 dark:border-dark-600 dark:text-dark-200 dark:hover:border-primary-400;
  overflow-wrap: anywhere;
}
.choice[aria-pressed=true] {
  @apply border-primary-600 bg-primary-50 font-medium text-primary-700 dark:border-primary-400 dark:bg-primary-900/30 dark:text-primary-300;
}
.group-quote::before {
  content: '';
  @apply h-3.5 w-3.5 shrink-0 rounded-full border border-gray-300 dark:border-dark-500;
}
.group-quote[aria-pressed=true]::before { @apply border-4 border-primary-600 dark:border-primary-400; }
@media (min-width: 700px) {
  .cards { grid-template-columns: repeat(4, minmax(0, 1fr)); }
  .body { grid-template-columns: minmax(0, 1fr) minmax(0, 1.1fr); }
}
@media (pointer: coarse) {
  .choice { min-height: 44px; }
}
</style>
