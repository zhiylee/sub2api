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
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-primary" :disabled="!settings || busy" data-testid="cache-compare" @click="run('compare')">
        <Icon name="play" size="sm" /> {{ t('admin.promptCache.compare') }}
      </button>
      <button type="button" class="btn btn-secondary" :disabled="!settings || busy" data-testid="cache-saved" @click="run('saved')">
        <Icon name="refresh" size="sm" /> {{ t('admin.promptCache.retest') }}
      </button>
      <button v-if="active && active !== 'inspect'" type="button" class="btn btn-secondary" data-testid="cache-stop" @click="stop">
        <Icon name="x" size="sm" /> {{ t('admin.promptCache.stop') }}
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
          {{ t(result.action === 'compare' ? 'admin.promptCache.comparison' : 'admin.promptCache.applied') }}
          · {{ result.rows.length }} / {{ result.action === 'compare' ? 6 : 3 }}
        </strong>
        <span class="text-xs text-gray-500 dark:text-gray-400">{{ result.time }}</span>
      </div>
      <p v-if="result.stopped" role="status">{{ t('admin.promptCache.stopped') }}</p>
      <template v-if="result.complete">
        <template v-if="summary">
          <div class="grid gap-3 rounded-lg bg-gray-50 p-3 tabular-nums dark:bg-dark-700 sm:grid-cols-3">
            <div v-for="metric in metrics" :key="metric">
              <div class="text-xs">{{ t('admin.promptCache.' + metric) }} · {{ t('admin.promptCache.warm') }}</div>
              <div class="text-lg font-semibold">{{ format(summary[metric].start) }} → {{ format(summary[metric].end) }}</div>
              <span :class="summary[metric].delta < 0 ? 'text-emerald-700 dark:text-emerald-400' : 'text-gray-600 dark:text-gray-300'">
                {{ signed(summary[metric].delta) }} token
                <template v-if="summary[metric].percent != null"> ({{ signed(summary[metric].percent!) }}%)</template>
              </span>
            </div>
            <div>
              <div class="text-xs">{{ t('admin.promptCache.share') }}</div>
              <div class="text-lg font-semibold">{{ ratio(summary.share.start) }} → {{ ratio(summary.share.end) }}</div>
            </div>
          </div>
          <p>{{ t('admin.promptCache.' + summary.verdict) }}</p>
          <p v-if="result.action === 'saved' && baseline" class="input-hint">{{ t('admin.promptCache.baseline', { time: baseline.time }) }}</p>
        </template>
        <p v-else>{{ t('admin.promptCache.' + resultHint) }}</p>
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
        <p v-if="!settings.enabled" class="text-xs text-amber-700 dark:text-amber-300">
          {{ t(settings.has_template ? 'admin.promptCache.warning' : 'admin.promptCache.noTemplate') }}
        </p>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-primary" data-testid="cache-confirm" :disabled="busy" @click="save">
            <Icon name="check" size="sm" /> {{ t(settings.enabled ? 'admin.promptCache.remove' : 'admin.promptCache.enable') }}
          </button>
          <button type="button" class="btn btn-secondary" :disabled="busy" @click="confirming = false">{{ t('common.cancel') }}</button>
        </div>
      </div>
      <div v-else class="flex flex-wrap items-center justify-between gap-2">
        <p role="status" class="text-xs text-emerald-700 dark:text-emerald-400">{{ savedNotice }}</p>
        <button type="button" class="btn btn-secondary" :disabled="busy" data-testid="cache-toggle" @click="confirming = true">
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
import { extractApiErrorMessage } from '@/utils/apiError'
import { saveCacheModel, streamCacheTest, type CacheAction, type CacheRound, type CacheScenario, type CacheSettings } from '@/api/admin/promptCache'
import { compareWarmRounds, validRounds } from './promptCacheMetrics'
import PromptCacheRows from './PromptCacheRows.vue'

const props = defineProps<{ account: Account; model: string }>()
const emit = defineEmits<{ busy: [busy: boolean]; updated: [account: Account] }>()
const { t, locale } = useI18n()
const scenarios: CacheScenario[] = ['missing', 'dev', 'top', 'dynamic']
const requiresTemplate = (id: CacheScenario) => id === 'missing' || id === 'top'
const metrics = ['fresh', 'total'] as const
const scenario = ref<CacheScenario>('missing')
const settings = ref<CacheSettings>()
const active = ref<CacheAction>()
const error = ref('')
const savedNotice = ref('')
const saving = ref(false)
const confirming = ref(false)
const busy = computed(() => !!active.value || saving.value)
const result = ref<{
  action: 'compare' | 'saved'
  time: string
  rows: CacheRound[]
  complete: boolean
  stopped: boolean
}>()
const baseline = ref<{ key: string; time: string; rows: CacheRound[] }>()
let controller: AbortController | undefined
const format = (n?: number | null) => n == null ? t('common.unknown') : n.toLocaleString(locale.value, { maximumFractionDigits: 1 })
const signed = (n: number) => (n > 0 ? '+' : '') + format(n)
const ratio = (n: number | null) => n == null ? t('common.unknown') : format(n) + '%'
const candidate = computed(() => result.value?.rows.filter(row => row.arm !== 'off') || [])
const summary = computed(() => {
  if (!result.value?.complete || scenario.value === 'dynamic' || !baseline.value) return
  return compareWarmRounds(baseline.value.rows.filter(row => row.arm === 'off'), candidate.value)
})
const resultHint = computed(() => {
  if (!validRounds(candidate.value)) return 'incomplete'
  if (scenario.value === 'dynamic') return 'dynamicHint'
  return result.value?.action === 'saved' ? 'noBaseline' : 'incomplete'
})

watch(busy, value => emit('busy', value), { flush: 'sync' })
watch(scenario, () => {
  result.value = undefined
  baseline.value = undefined
  confirming.value = false
})
onBeforeUnmount(() => {
  controller?.abort()
  emit('busy', false)
})

async function run(action: CacheAction) {
  if (busy.value) return
  const request = new AbortController()
  controller = request
  active.value = action
  error.value = ''
  confirming.value = false
  savedNotice.value = ''
  if (action === 'inspect') {
    settings.value = undefined
  } else {
    result.value = { action, time: new Date().toLocaleString(locale.value), rows: [], complete: false, stopped: false }
    if (action === 'compare') baseline.value = undefined
  }
  let started = false
  try {
    const params = action === 'inspect' ? {} : { scenario: scenario.value, version: settings.value?.version }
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
          const rows = result.value.rows.filter(row => row.arm === 'off')
          if (action === 'compare' && validRounds(rows) && validRounds(candidate.value)) {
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
  if (busy.value || !settings.value) return
  saving.value = true
  error.value = ''
  try {
    const current = settings.value
    const next = await saveCacheModel(props.account.id, props.model, current)
    settings.value = { ...current, enabled: !current.enabled, version: next.version }
    emit('updated', {
      ...props.account,
      extra: { ...props.account.extra, openai_prompt_cache_models: next.models },
      updated_at: next.updated_at
    })
    savedNotice.value = t('admin.promptCache.savedHint')
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, t('common.unknownError'))
  } finally {
    saving.value = false
    confirming.value = false
  }
}

void run('inspect')
</script>
