<template>
  <section data-testid="prompt-cache-settings" class="space-y-2">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h4 class="input-label mb-0">{{ t('admin.promptCache.models') }}</h4>
      <button
        v-if="account && supportsPromptCacheTest(account)"
        type="button"
        class="btn btn-secondary btn-sm"
        data-testid="open-cache-diagnostics"
        :disabled="dirty"
        @click="showTest = true"
      >
        <Icon name="play" size="sm" /> {{ t('admin.promptCache.title') }}
      </button>
    </div>
    <p class="input-hint">{{ t('admin.promptCache.hint') }}</p>
    <p v-if="account && dirty" class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.promptCache.unsaved') }}</p>
    <ModelWhitelistSelector
      v-model="models"
      platform="openai"
      candidates-only
      :extra-models="candidates"
      :account-id="account?.id"
      :show-sync-button="!settingsChanged"
      :sync-credentials="syncCredentials"
    />
    <div class="flex items-center justify-between gap-3 rounded-lg bg-gray-50 px-3 py-2 dark:bg-dark-700">
      <div>
        <h5 class="input-label mb-0">{{ t('admin.promptCache.legacyCompat') }}</h5>
        <p class="input-hint">{{ t('admin.promptCache.legacyCompatHint') }}</p>
      </div>
      <Toggle
        v-model="legacyCompat"
        :aria-label="t('admin.promptCache.legacyCompat')"
        data-testid="cache-legacy-compat"
      />
    </div>
    <div v-if="models.length" class="space-y-2">
      <h5 class="input-label mb-0">{{ t('admin.promptCache.subsidy') }}</h5>
      <p class="input-hint">{{ t('admin.promptCache.subsidyHint') }}</p>
      <p v-if="models.some(hasSubsidy)" class="input-hint">{{ t('admin.promptCache.missingAttributionHint') }}</p>
      <div v-for="model in models" :key="model" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <div class="flex items-center justify-between gap-3">
          <span class="break-all text-sm font-medium">{{ model }}</span>
          <Toggle
            :model-value="hasSubsidy(model)"
            :aria-label="t('admin.promptCache.subsidy') + ' · ' + model"
            data-testid="cache-subsidy-toggle"
            @update:model-value="toggleSubsidy(model, $event)"
          />
        </div>
        <div v-if="hasSubsidy(model)" class="mt-2 grid items-end gap-3 sm:grid-cols-3">
          <label>
            <span class="input-label">{{ t('admin.promptCache.subsidyLimit') }}</span>
            <input v-model.number="subsidies[model].limit_percent" type="number" min="1" max="100" step="1" required class="input" data-testid="cache-subsidy-limit" />
          </label>
          <label>
            <span class="input-label">{{ t('admin.promptCache.minMargin') }}</span>
            <input v-model.number="subsidies[model].min_margin_percent" type="number" min="0" max="100" step="1" required class="input" data-testid="cache-subsidy-margin" />
          </label>
          <label>
            <span class="input-label">{{ t('admin.promptCache.missingAttribution') }}</span>
            <input
              :value="subsidies[model].missing_attribution_percent"
              type="number" min="0" max="100" step="1" placeholder="0"
              class="input"
              data-testid="cache-subsidy-missing-attribution"
              @input="setMissingAttribution(model, $event)"
            />
          </label>
        </div>
      </div>
    </div>
    <AccountTestModal
      v-if="account"
      :account="account"
      :show="showTest"
      initial-cache-test
      @close="showTest = false"
      @cache-saving="emit('saving', $event)"
      @cache-updated="onSaved"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import type { SyncUpstreamPreviewParams } from '@/api/admin/accounts'
import Icon from '@/components/icons/Icon.vue'
import Toggle from '@/components/common/Toggle.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import ModelWhitelistSelector from './ModelWhitelistSelector.vue'
import { cacheSubsidies, promptCacheLegacyCompat, promptCacheModels, supportsPromptCacheTest } from './openAIPromptCache'
import type { CacheSubsidies } from '@/api/admin/promptCache'

const { t } = useI18n()
const props = defineProps<{
  account?: Account
  settingsChanged?: boolean
  candidates: string[]
  syncCredentials?: SyncUpstreamPreviewParams
}>()
const emit = defineEmits<{ saving: [saving: boolean]; saved: [account: Account] }>()
const models = defineModel<string[]>({ required: true })
const legacyCompat = defineModel<boolean>('legacyCompat', { required: true })
const subsidies = defineModel<CacheSubsidies>('subsidies', { required: true })
const showTest = ref(false)
const lastSaved = ref(settingsKey(
  promptCacheModels(props.account?.extra),
  cacheSubsidies(props.account?.extra),
  promptCacheLegacyCompat(props.account?.extra)
))
const dirty = computed(() => props.settingsChanged || lastSaved.value !== settingsKey(models.value, subsidies.value, legacyCompat.value))

function settingsKey(selected: string[], rules: CacheSubsidies, compat: boolean) {
  const entries = selected.map(model => [
    model,
    rules[model]?.limit_percent,
    rules[model]?.min_margin_percent,
    rules[model]?.missing_attribution_percent ?? 0
  ])
  return JSON.stringify([compat, entries])
}

function setMissingAttribution(model: string, event: Event) {
  const value = (event.target as HTMLInputElement).valueAsNumber
  const rule = subsidies.value[model]
  if (Number.isNaN(value)) delete rule.missing_attribution_percent
  else rule.missing_attribution_percent = value
}

const hasSubsidy = (model: string) => Object.prototype.hasOwnProperty.call(subsidies.value, model)

function toggleSubsidy(model: string, enabled: boolean) {
  if (enabled) {
    subsidies.value = { ...subsidies.value, [model]: { limit_percent: 91, min_margin_percent: 15 } }
  } else {
    const next = { ...subsidies.value }
    delete next[model]
    subsidies.value = next
  }
}

watch(models, selected => {
  const entries = Object.entries(subsidies.value)
  if (entries.some(([model]) => !selected.includes(model))) {
    subsidies.value = Object.fromEntries(entries.filter(([model]) => selected.includes(model)))
  }
})

function onSaved(account: Account) {
  const selected = promptCacheModels(account.extra)
  const compat = promptCacheLegacyCompat(account.extra)
  const rules = cacheSubsidies(account.extra)
  lastSaved.value = settingsKey(selected, rules, compat)
  subsidies.value = rules
  legacyCompat.value = compat
  models.value = selected
  emit('saved', account)
}
</script>
