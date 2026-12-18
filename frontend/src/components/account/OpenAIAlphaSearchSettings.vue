<template>
  <div class="flex flex-wrap items-center justify-between gap-3 rounded-lg bg-gray-50 px-3 py-2 dark:bg-dark-700">
    <div role="status" class="space-y-1 text-xs text-gray-600 dark:text-gray-300">
      <p>{{ probeSummary }}</p>
      <p v-if="probe?.checkedAt">
        {{ t('admin.openAIAlphaSearch.checkedAt', { time: formatDateTime(probe.checkedAt) }) }}
      </p>
      <p v-if="probe?.model || probe?.httpStatus">
        <span v-if="probe.model">{{ probe.model }}</span>
        <span v-if="probe.httpStatus" :class="{ 'ml-2': probe.model }">HTTP {{ probe.httpStatus }}</span>
      </p>
      <p v-if="probe?.retained">
        {{ t(probe.retained.verdict === 'supported'
          ? 'admin.openAIAlphaSearch.retainedSupported'
          : 'admin.openAIAlphaSearch.retainedUnsupported') }}
      </p>
      <p v-if="settingsChanged">{{ t('admin.openAIAlphaSearch.saveBeforeProbe') }}</p>
      <p v-if="probeFailed" class="text-red-700 dark:text-red-300" role="alert">
        {{ t('admin.openAIAlphaSearch.probeFailed') }}
      </p>
    </div>
    <button
      type="button"
      class="btn btn-secondary btn-sm shrink-0"
      :disabled="probing || settingsChanged"
      :title="t('admin.openAIAlphaSearch.probeSavedSettings')"
      data-testid="openai-alpha-search-probe"
      @click="probeNow"
    >
      {{ probing ? t('admin.openAIAlphaSearch.probing') : t('admin.openAIAlphaSearch.probeNow') }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import { formatDateTime } from '@/utils/format'
import {
  probeOpenAIAlphaSearch,
  readOpenAIAlphaSearchProbe,
  type OpenAIAlphaSearchAttempt
} from './openAIAlphaSearch'

const props = defineProps<{
  accountId: number
  extra?: Account['extra']
  settingsChanged?: boolean
}>()

const { t } = useI18n()
const probe = ref<OpenAIAlphaSearchAttempt | undefined>(readOpenAIAlphaSearchProbe(props.extra))
const probeSummary = computed(() => {
  if (probe.value?.verdict === 'supported') return t('admin.openAIAlphaSearch.supported')
  if (probe.value?.verdict === 'unsupported') return t('admin.openAIAlphaSearch.unsupported')
  if (probe.value) return t('admin.openAIAlphaSearch.unknown')
  return t('admin.openAIAlphaSearch.unchecked')
})
const probing = ref(false)
const probeFailed = ref(false)
let probeRequest: AbortController | undefined

watch(() => props.extra, (extra) => {
  probe.value = readOpenAIAlphaSearchProbe(extra)
})

function cancelProbe() {
  probeRequest?.abort()
  probeRequest = undefined
}

watch(() => props.accountId, () => {
  cancelProbe()
  probe.value = readOpenAIAlphaSearchProbe(props.extra)
  probing.value = false
  probeFailed.value = false
})
onBeforeUnmount(cancelProbe)

async function probeNow() {
  const accountId = props.accountId
  if (probing.value || props.settingsChanged) return
  const request = new AbortController()
  probeRequest = request
  probing.value = true
  probeFailed.value = false
  try {
    const result = await probeOpenAIAlphaSearch(accountId, request.signal)
    if (probeRequest !== request) return
    if (result) {
      probe.value = result
    } else {
      probeFailed.value = true
    }
  } catch {
    if (probeRequest === request) probeFailed.value = true
  } finally {
    if (probeRequest === request) {
      probeRequest = undefined
      probing.value = false
    }
  }
}
</script>
