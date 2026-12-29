<template>
  <section class="space-y-3 text-sm text-gray-700 dark:text-gray-200" data-testid="prompt-cache-test">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="min-w-0 break-all">
        <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.promptCache.route') }}</span>
        <div>{{ model }} → <strong>{{ settings?.final_model || '…' }}</strong></div>
      </div>
      <span v-if="settings" class="rounded bg-gray-100 px-2 py-1 text-xs dark:bg-dark-600">
        {{ t('admin.promptCache.saved') }} · {{ t(settings.enabled ? 'common.enabled' : 'common.disabled') }}
      </span>
    </div>
    <label class="block">
      <span class="input-label">{{ t('admin.promptCache.scenario') }}</span>
      <select v-model="scenario" class="input w-full" data-testid="cache-scenario" :disabled="busy || !settings">
        <option v-for="id in scenarios" :key="id" :value="id" :disabled="!settings?.has_template && requiresTemplate(id)">
          {{ t('admin.promptCache.' + id) }}
        </option>
      </select>
    </label>
    <p v-if="settings && !settings.has_template" class="input-hint">{{ t('admin.promptCache.synthetic') }}</p>
    <div class="grid grid-cols-2 gap-2 lg:grid-cols-4">
      <button
        v-for="action in testActions"
        :key="action"
        type="button"
        class="btn px-2"
        :class="action === 'compare' ? 'btn-primary' : 'btn-secondary'"
        :disabled="!settings || busy"
        :data-testid="'cache-' + action"
        @click="run(action)"
      >
        <Icon :name="action === 'saved' ? 'refresh' : 'play'" size="sm" class="hidden sm:inline-block" />
        {{ t('admin.promptCache.run.' + action) }}
      </button>
    </div>
    <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-gray-50 p-3 dark:bg-dark-700">
      <div class="min-w-48 flex-1">
        <p class="font-medium">
          {{ t('admin.promptCache.legacyCompat') }}
          <template v-if="settings"> · {{ t(settings.legacy_compat ? 'common.enabled' : 'common.disabled') }}</template>
        </p>
        <p class="input-hint">{{ t(settings && !settings.has_template ? 'admin.promptCache.compatUnavailable' : 'admin.promptCache.compatHint') }}</p>
      </div>
      <button type="button" class="btn btn-secondary" data-testid="cache-compat" :disabled="busy || !settings?.has_template" @click="run('compat')">
        <Icon name="play" size="sm" /> {{ t('admin.promptCache.run.compat') }}
      </button>
    </div>
    <p class="input-hint">{{ t('admin.promptCache.billable') }}</p>
    <div v-if="error" class="flex flex-wrap items-center justify-between gap-2" role="alert">
      <span class="break-words text-red-600 dark:text-red-400">{{ error }}</span>
      <button v-if="!busy" type="button" class="btn btn-secondary btn-sm" @click="run('inspect')">
        <Icon name="refresh" size="sm" /> {{ t('admin.promptCache.reload') }}
      </button>
    </div>
    <p v-if="!result && !error" class="py-2 text-center text-gray-500 dark:text-gray-400">
      {{ active ? t('common.loading') : t('admin.promptCache.empty') }}
    </p>
    <div v-if="result" class="space-y-3 border-t border-gray-200 pt-3 dark:border-dark-600">
      <div class="flex flex-wrap items-baseline justify-between gap-1" aria-live="polite">
        <strong>
          {{ t('admin.promptCache.result.' + result.action) }}
          · {{ result.rows.length }} / {{ result.action === 'compare' || result.action === 'compat' ? 6 : 3 }}
        </strong>
        <button v-if="active && active !== 'inspect'" type="button" class="btn btn-secondary btn-sm" data-testid="cache-stop" @click="stop">
          <Icon name="x" size="sm" /> {{ t('admin.promptCache.stop') }}
        </button>
        <span v-else class="text-xs text-gray-500 dark:text-gray-400">{{ result.time }}</span>
      </div>
      <p v-if="result.stopped" role="status">{{ t('admin.promptCache.stopped') }}</p>
      <template v-if="result.complete">
        <p v-if="!summary">{{ t('admin.promptCache.incomplete') }}</p>
        <p v-else-if="result.action !== 'compat' && scenario === 'dynamic'">{{ t('admin.promptCache.dynamicHint') }}</p>
        <template v-else>
          <div class="grid gap-3 rounded-lg bg-gray-50 p-3 tabular-nums dark:bg-dark-700 sm:grid-cols-3" data-testid="cache-summary">
            <div v-for="metric in metrics" :key="metric">
              <div class="text-xs">{{ t('admin.promptCache.' + metric) }} · {{ t('admin.promptCache.warm') }}</div>
              <div class="text-lg font-semibold">
                <template v-if="summary.comparison">{{ format(summary.comparison[metric].start) }} →</template>
                {{ format(summary.current[metric]) }}
              </div>
              <span v-if="summary.comparison" :class="summary.comparison[metric].delta < 0 ? 'text-emerald-700 dark:text-emerald-400' : 'text-gray-600 dark:text-gray-300'">
                {{ signed(summary.comparison[metric].delta) }} token
                <template v-if="summary.comparison[metric].percent != null"> ({{ signed(summary.comparison[metric].percent!) }}%)</template>
              </span>
            </div>
            <div>
              <div class="text-xs">{{ t('admin.promptCache.share') }}</div>
              <div class="text-lg font-semibold">
                <template v-if="summary.comparison">{{ ratio(summary.comparison.share) }} →</template>
                {{ ratio(summary.current.share) }}
              </div>
            </div>
          </div>
          <p v-if="result.action !== 'compat'" role="status">{{ t('admin.promptCache.' + summary.verdict) }}</p>
          <p v-if="result.action === 'saved' && baseline" class="input-hint">{{ t('admin.promptCache.baseline', { time: baseline.time }) }}</p>
          <p v-else-if="result.action === 'saved'" class="input-hint">{{ t('admin.promptCache.noBaseline') }}</p>
        </template>
        <div v-if="result.action === 'compat'" class="space-y-1">
          <p class="text-xs tabular-nums">
            {{ t('admin.promptCache.instructionsByTurn') }}
            <span v-for="arm in ['empty', 'short']" :key="arm" class="ml-2 inline-block">
              {{ t('admin.promptCache.arm.' + arm) }} · {{ instructionCounts(arm) }}
            </span>
          </p>
          <p role="status" class="font-medium" data-testid="cache-recommendation">
            {{ t('admin.promptCache.recommendation.' + result.recommendation) }}
          </p>
          <p v-if="!confirming" class="input-hint">{{ t('admin.promptCache.compatScope') }}</p>
        </div>
      </template>
      <PromptCacheRows :rows="result.rows" />
      <details v-if="result.action === 'saved' && baseline" class="space-y-2" data-testid="cache-history">
        <summary class="cursor-pointer text-primary-600 dark:text-primary-400">
          {{ t('admin.promptCache.history', { time: baseline.time }) }}
        </summary>
        <PromptCacheRows :rows="baseline.rows" />
      </details>
    </div>
    <div v-if="settings" class="space-y-2 border-t border-gray-200 pt-3 dark:border-dark-600">
      <div v-if="confirming" class="space-y-2">
        <p class="break-all font-semibold">{{ account.name }} · {{ settings.final_model }}</p>
        <p v-if="settings.aliases.length" class="break-all">{{ t('admin.promptCache.aliases', { aliases: settings.aliases.join(', ') }) }}</p>
        <div v-if="confirming === 'compat'" class="space-y-1">
          <p>{{ t(recommendedCompat ? 'admin.promptCache.confirmEnable' : 'admin.promptCache.confirmDisable') }}</p>
          <p v-if="!settings.enabled">{{ t('admin.promptCache.confirmAdd', { model: settings.final_model }) }}</p>
          <p class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.promptCache.compatScope') }}</p>
        </div>
        <p v-if="!settings.enabled" class="text-xs text-amber-700 dark:text-amber-300">
          {{ t(settings.has_template ? 'admin.promptCache.warning' : 'admin.promptCache.noTemplate') }}
        </p>
        <p v-else-if="confirming === 'model'" class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.promptCache.removeSubsidy') }}</p>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-primary" data-testid="cache-confirm" :disabled="busy" @click="save">
            <Icon name="check" size="sm" />
            {{ confirming === 'compat' ? t('admin.promptCache.confirmApply') : t(settings.enabled ? 'admin.promptCache.remove' : 'admin.promptCache.enable') }}
          </button>
          <button type="button" class="btn btn-secondary" :disabled="busy" @click="confirming = undefined">{{ t('common.cancel') }}</button>
        </div>
      </div>
      <div v-else class="flex flex-wrap items-center justify-between gap-2">
        <p role="status" class="text-xs text-emerald-700 dark:text-emerald-400">{{ savedNotice }}</p>
        <button
          v-if="recommendedCompat != null && (!settings.enabled || settings.legacy_compat !== recommendedCompat)"
          type="button" class="btn btn-primary" :disabled="busy" data-testid="cache-apply-compat" @click="confirming = 'compat'"
        >
          {{ t('admin.promptCache.apply') }}
        </button>
        <button type="button" class="btn btn-secondary" :disabled="busy" data-testid="cache-toggle" @click="confirming = 'model'">
          <Icon :name="settings.enabled ? 'x' : 'plus'" size="sm" />
          {{ t(settings.enabled ? 'admin.promptCache.remove' : 'admin.promptCache.enable') }}
        </button>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import { applyPromptCacheModels } from '@/components/account/openAIPromptCache'
import { extractApiErrorMessage } from '@/utils/apiError'
import {
  saveCacheModel, streamCacheTest,
  type CacheAction, type CacheRecommendation, type CacheRound, type CacheScenario, type CacheSettings
} from '@/api/admin/promptCache'
import { summarizeWarmRounds } from './promptCacheMetrics'
import PromptCacheRows from './PromptCacheRows.vue'

const props = defineProps<{ account: Account; model: string }>()
const emit = defineEmits<{ busy: [busy: boolean]; saving: [saving: boolean]; updated: [account: Account] }>()
const { t, locale } = useI18n()
const scenarios: CacheScenario[] = ['dev', 'missing', 'top', 'dynamic']
const requiresTemplate = (id: CacheScenario) => id === 'missing' || id === 'top'
const metrics = ['fresh', 'total'] as const
const testActions = ['compare', 'saved', 'off', 'on'] as const
const scenario = ref<CacheScenario>('dev')
const settings = ref<CacheSettings>()
const active = ref<CacheAction>()
const error = ref('')
const savedNotice = ref('')
const saving = ref(false)
const confirming = ref<'model' | 'compat'>()
const busy = computed(() => !!active.value || saving.value)
const result = ref<{
  action: Exclude<CacheAction, 'inspect'>
  time: string
  rows: CacheRound[]
  complete: boolean
  recommendation?: CacheRecommendation
  stopped: boolean
}>()
const baseline = ref<{ key: string; time: string; rows: CacheRound[] }>()
let controller: AbortController | undefined
const format = (n?: number | null) => n == null ? t('common.unknown') : n.toLocaleString(locale.value, { maximumFractionDigits: 1 })
const signed = (n: number) => (n > 0 ? '+' : '') + format(n)
const ratio = (n: number | null) => n == null ? t('common.unknown') : format(n) + '%'
function instructionCounts(arm: string) {
  return [1, 2, 3].map(turn => {
    const row = result.value?.rows.find(row => row.arm === arm && row.turn === turn)
    return format(row?.instructions_tokens)
  }).join(' / ')
}

const summary = computed(() => {
  if (!result.value?.complete) return
  const { action, rows } = result.value
  if (action === 'compat') {
    return summarizeWarmRounds(rows.filter(row => row.arm === 'short'), rows.filter(row => row.arm === 'empty'))
  }
  if (action === 'compare') {
    return summarizeWarmRounds(rows.filter(row => row.arm === 'on'), rows.filter(row => row.arm === 'off'))
  }
  const before = action === 'saved' ? baseline.value?.rows.filter(row => row.arm === 'off') : undefined
  return summarizeWarmRounds(rows.filter(row => row.arm === action), before)
})

const recommendedCompat = computed(() => {
  if (result.value?.action !== 'compat' || !summary.value || !settings.value?.has_template) return undefined
  if (result.value.recommendation === 'enable') return true
  if (result.value.recommendation === 'disable') return false
  return undefined
})

watch(busy, value => emit('busy', value), { flush: 'sync' })
watch(saving, value => emit('saving', value), { flush: 'sync' })
watch(scenario, () => {
  result.value = undefined
  baseline.value = undefined
  confirming.value = undefined
})
onBeforeUnmount(() => {
  controller?.abort()
  emit('busy', false)
  if (saving.value) emit('saving', false)
})

async function run(action: CacheAction) {
  if (busy.value) return
  const request = new AbortController()
  controller = request
  active.value = action
  error.value = ''
  confirming.value = undefined
  savedNotice.value = ''
  if (action === 'inspect') {
    settings.value = undefined
    result.value = undefined
  } else {
    result.value = { action, time: new Date().toLocaleString(locale.value), rows: [], complete: false, stopped: false }
    if (action === 'compare') baseline.value = undefined
  }
  let started = false
  try {
    const params = action === 'inspect' ? {} : {
      scenario: action === 'compat' ? undefined : scenario.value,
      version: settings.value?.version
    }
    for await (const event of streamCacheTest(props.account.id, { model_id: props.model, action, ...params }, request.signal)) {
      if (request.signal.aborted) return
      if (event.type === 'error') throw new Error(event.error)
      if (event.type === 'test_start') {
        started = true
        settings.value = event.data
        if (baseline.value?.key !== event.data.baseline_key) baseline.value = undefined
        if (!event.data.has_template && requiresTemplate(scenario.value)) scenario.value = 'dev'
      } else if (event.type === 'cache_round') {
        result.value?.rows.push(event.data)
      } else if (event.type === 'test_complete' && started && event.success) {
        if (action !== 'inspect' && result.value) {
          result.value.complete = true
          if (action === 'compat') result.value.recommendation = event.data?.recommendation ?? 'inconclusive'
          if (action === 'compare' && summary.value) {
            baseline.value = { rows: result.value.rows, time: result.value.time, key: settings.value!.baseline_key }
          }
        }
        return
      }
    }
    error.value = t('admin.promptCache.incomplete')
  } catch (cause) {
    if (!request.signal.aborted) error.value = extractApiErrorMessage(cause, t('admin.promptCache.incomplete'))
  } finally {
    active.value = undefined
  }
}

function stop() {
  controller?.abort()
  if (result.value) result.value.stopped = true
}

async function save() {
  if (busy.value || !settings.value || !confirming.value) return
  const compat = confirming.value === 'compat' ? recommendedCompat.value : undefined
  if (confirming.value === 'compat' && compat == null) return
  saving.value = true
  error.value = ''
  try {
    const current = settings.value
    const changes = compat == null ? { enabled: !current.enabled } : { enabled: true, legacy_compat: compat }
    const next = await saveCacheModel(props.account.id, props.model, current, changes)
    settings.value = { ...current, enabled: changes.enabled, legacy_compat: next.legacy_compat, version: next.version }
    const extra = { ...props.account.extra, openai_prompt_cache_legacy_compat: next.legacy_compat }
    applyPromptCacheModels(extra, next.models, next.subsidies)
    emit('updated', { ...props.account, extra, updated_at: next.updated_at })
    savedNotice.value = t('admin.promptCache.savedHint')
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, t('common.unknownError'))
  } finally {
    saving.value = false
    confirming.value = undefined
  }
}

void run('inspect')
</script>
