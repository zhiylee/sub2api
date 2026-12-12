<template>
  <section data-testid="prompt-cache-settings" class="space-y-2">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h4 class="input-label mb-0">{{ t('admin.promptCache.models') }}</h4>
      <button
        v-if="account && supportsPromptCacheTest(account)"
        type="button"
        class="btn btn-secondary btn-sm"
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
    <AccountTestModal
      v-if="account"
      :account="account"
      :show="showTest"
      initial-cache-test
      @close="showTest = false"
      @cache-updated="onSaved"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import type { SyncUpstreamPreviewParams } from '@/api/admin/accounts'
import Icon from '@/components/icons/Icon.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import ModelWhitelistSelector from './ModelWhitelistSelector.vue'
import { promptCacheModels, supportsPromptCacheTest } from './openAIPromptCache'

const { t } = useI18n()
const props = defineProps<{
  account?: Account
  settingsChanged?: boolean
  candidates: string[]
  syncCredentials?: SyncUpstreamPreviewParams
}>()
const emit = defineEmits<{ saved: [account: Account] }>()
const models = defineModel<string[]>({ required: true })
const showTest = ref(false)
const lastSaved = ref(promptCacheModels(props.account?.extra))
const dirty = computed(() => props.settingsChanged || JSON.stringify(lastSaved.value) !== JSON.stringify(models.value))

function onSaved(account: Account) {
  lastSaved.value = promptCacheModels(account.extra)
  models.value = [...lastSaved.value]
  emit('saved', account)
}
</script>
