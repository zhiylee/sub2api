<template>
  <section aria-labelledby="openai-first-output-title" class="space-y-4 border-b border-gray-100 pb-5 dark:border-dark-700">
    <div>
      <h3 id="openai-first-output-title" class="text-sm font-medium text-gray-700 dark:text-gray-300">
        {{ t(`${key}.title`) }}
      </h3>
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t(`${key}.description`) }}</p>
    </div>

    <p v-if="loading" role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('common.loading') }}</p>
    <div v-else-if="!settings" class="flex items-center gap-3">
      <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t(`${key}.loadFailed`) }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.tryAgain') }}</button>
    </div>

    <fieldset v-else :disabled="saving" class="space-y-4">
      <div class="grid gap-4 sm:grid-cols-2">
        <div v-for="field in timeoutFields" :key="field.name">
          <label :for="field.id" class="text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t(`${key}.${field.label}`) }}
          </label>
          <input
            :id="field.id"
            v-model.trim="draft[field.name]"
            type="text"
            inputmode="numeric"
            class="input mt-2 w-full"
            :aria-describedby="`${field.id}-hint`"
            :aria-invalid="parsedDraft[field.name] === undefined"
            @keydown.enter.prevent="save"
          />
          <div :id="`${field.id}-hint`" class="mt-1.5 text-xs text-gray-500 dark:text-gray-400">
            <p>{{ t(`${key}.${field.label}Hint`, { seconds: settings[field.inherited] }) }}</p>
            <p v-if="parsedDraft[field.name] === undefined" class="mt-1 text-red-600 dark:text-red-400">
              {{ t(`${key}.rangeError`, { max: field.max }) }}
            </p>
          </div>
        </div>
      </div>

      <div class="flex items-center justify-between gap-4">
        <div>
          <label for="openai-first-output-retry" class="text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t(`${key}.retryOnce`) }}
          </label>
          <p id="openai-first-output-retry-hint" class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
            {{ t(`${key}.retryOnceHint`) }}
          </p>
        </div>
        <Toggle id="openai-first-output-retry" v-model="draft.retry_same_account_once" aria-describedby="openai-first-output-retry-hint" />
      </div>

      <div class="flex justify-end">
        <button type="button" class="btn btn-primary btn-sm" :disabled="!pendingOverrides || saving" @click="save">
          {{ saving ? t('common.saving') : t(`${key}.save`) }}
        </button>
      </div>
    </fieldset>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { OpenAIFirstOutputTimeoutOverrides, OpenAIFirstOutputTimeoutSettings } from '@/api/admin/settings'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const key = 'admin.settings.gatewayForwarding.openaiFirstOutputTimeout'
const timeoutFields = [
  { name: 'timeout_seconds', inherited: 'inherited_timeout_seconds', id: 'openai-first-output-timeout', label: 'timeout', max: 600 },
  { name: 'high_effort_timeout_seconds', inherited: 'inherited_high_effort_timeout_seconds', id: 'openai-high-effort-first-output-timeout', label: 'highEffortTimeout', max: 1800 },
] as const

const settings = ref<OpenAIFirstOutputTimeoutSettings | null>(null)
const draft = reactive({ timeout_seconds: '', high_effort_timeout_seconds: '', retry_same_account_once: false })
const loading = ref(true)
const saving = ref(false)

function parseTimeout(value: string, max: number): number | null | undefined {
  if (value === '') return null
  const seconds = Number(value)
  if (!/^\d+$/.test(value) || (seconds !== 0 && (seconds < 30 || seconds > max))) return undefined
  return seconds
}

const parsedDraft = computed(() => ({
  timeout_seconds: parseTimeout(draft.timeout_seconds, timeoutFields[0].max),
  high_effort_timeout_seconds: parseTimeout(draft.high_effort_timeout_seconds, timeoutFields[1].max),
  retry_same_account_once: draft.retry_same_account_once,
}))

const pendingOverrides = computed<OpenAIFirstOutputTimeoutOverrides | null>(() => {
  if (!settings.value) return null
  const { timeout_seconds, high_effort_timeout_seconds, retry_same_account_once } = parsedDraft.value
  if (timeout_seconds === undefined || high_effort_timeout_seconds === undefined) return null
  if (
    timeout_seconds === settings.value.timeout_seconds &&
    high_effort_timeout_seconds === settings.value.high_effort_timeout_seconds &&
    retry_same_account_once === settings.value.retry_same_account_once
  ) return null
  return { timeout_seconds, high_effort_timeout_seconds, retry_same_account_once }
})

function applySettings(value: OpenAIFirstOutputTimeoutSettings) {
  settings.value = value
  draft.timeout_seconds = value.timeout_seconds?.toString() ?? ''
  draft.high_effort_timeout_seconds = value.high_effort_timeout_seconds?.toString() ?? ''
  draft.retry_same_account_once = value.retry_same_account_once
}

async function load() {
  loading.value = true
  try {
    applySettings(await adminAPI.settings.getOpenAIFirstOutputTimeoutSettings())
  } catch {
    settings.value = null
  } finally {
    loading.value = false
  }
}

async function save() {
  const overrides = pendingOverrides.value
  if (!overrides || saving.value) return
  saving.value = true
  try {
    applySettings(await adminAPI.settings.updateOpenAIFirstOutputTimeoutSettings(overrides))
    appStore.showSuccess(t('common.saved'))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t(`${key}.saveFailed`)))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
