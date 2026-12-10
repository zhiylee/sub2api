<template>
  <section class="card" aria-labelledby="account-error-policy-defaults-title">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 id="account-error-policy-defaults-title" class="text-lg font-semibold text-gray-900 dark:text-white">
        {{ t(`${key}.title`) }}
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(`${key}.description`) }}</p>
    </div>

    <div class="p-6">
      <p v-if="loading" role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('common.loading') }}</p>
      <div v-else-if="!settings" class="flex items-center gap-3">
        <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t(`${key}.loadFailed`) }}</p>
        <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.tryAgain') }}</button>
      </div>

      <fieldset v-else :disabled="saving" class="space-y-4">
        <div v-for="field in fields" :key="field.name">
          <label :for="field.id" class="input-label">{{ t(`${key}.${field.label}`) }}</label>
          <input
            :id="field.id"
            v-model="draft[field.name]"
            type="text"
            class="input"
            :aria-invalid="parsedDraft[field.name] === null"
            :aria-describedby="`${field.id}-hint`"
            @keydown.enter.prevent="save"
          />
          <div :id="`${field.id}-hint`" class="mt-1.5 text-sm text-gray-500 dark:text-gray-400">
            <p>{{ t(`${key}.${field.label}Hint`) }}</p>
            <p v-if="parsedDraft[field.name] === null" class="mt-1 text-red-600 dark:text-red-400">
              {{ t(`${key}.invalidCodes`) }}
            </p>
          </div>
        </div>

        <div class="flex justify-end">
          <button type="button" class="btn btn-primary btn-sm" :disabled="!pendingSettings || saving" @click="save">
            {{ saving ? t('common.saving') : t('common.save') }}
          </button>
        </div>
      </fieldset>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getAccountErrorPolicyDefaults,
  updateAccountErrorPolicyDefaults,
  type AccountErrorPolicyDefaults,
} from '@/api/admin/accountErrorPolicyDefaults'
import { useAppStore } from '@/stores'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const props = defineProps<{ active: boolean }>()
const key = 'admin.settings.accountErrorPolicyDefaults'
const fields = [
  { name: 'pool_mode_retry_status_codes', id: 'default-pool-retry-codes', label: 'retryCodes' },
  { name: 'custom_error_codes', id: 'default-custom-error-codes', label: 'customErrorCodes' },
] as const

const settings = ref<AccountErrorPolicyDefaults | null>(null)
const draft = reactive({ pool_mode_retry_status_codes: '', custom_error_codes: '' })
const loading = ref(false)
const saving = ref(false)

function parseStatusCodes(input: string): number[] | null {
  if (input.trim() === '') return []

  const codes = new Set<number>()
  for (const entry of input.split(',')) {
    const code = entry.trim()
    if (!/^[1-5][0-9]{2}$/.test(code)) return null
    codes.add(Number(code))
  }
  return [...codes].sort((left, right) => left - right)
}

const parsedDraft = computed(() => ({
  pool_mode_retry_status_codes: parseStatusCodes(draft.pool_mode_retry_status_codes),
  custom_error_codes: parseStatusCodes(draft.custom_error_codes),
}))

const pendingSettings = computed<AccountErrorPolicyDefaults | null>(() => {
  const current = settings.value
  const { pool_mode_retry_status_codes, custom_error_codes } = parsedDraft.value
  if (!current || !pool_mode_retry_status_codes || !custom_error_codes) return null

  const next = { pool_mode_retry_status_codes, custom_error_codes }
  if (fields.every(({ name }) => next[name].join(',') === current[name].join(','))) return null
  return next
})

function applySettings(value: AccountErrorPolicyDefaults) {
  settings.value = value
  for (const { name } of fields) draft[name] = value[name].join(', ')
}

async function load() {
  loading.value = true
  try {
    applySettings(await getAccountErrorPolicyDefaults())
  } catch {
    settings.value = null
  } finally {
    loading.value = false
  }
}

async function save() {
  const value = pendingSettings.value
  if (!value || saving.value) return

  saving.value = true
  try {
    applySettings(await updateAccountErrorPolicyDefaults(value))
    appStore.showSuccess(t('common.saved'))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t(`${key}.saveFailed`)))
  } finally {
    saving.value = false
  }
}

watch(() => props.active, (active) => {
  if (active && !settings.value && !loading.value) void load()
}, { immediate: true })
</script>
