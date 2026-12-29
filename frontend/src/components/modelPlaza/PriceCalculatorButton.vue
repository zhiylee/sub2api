<template>
  <button
    type="button"
    class="inline-flex shrink-0 items-center gap-1.5 rounded-lg px-2 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white"
    :class="compact ? 'h-8 sm:px-2.5' : 'h-10'"
    :title="t('modelPlaza.calculator.entry')"
    :aria-label="t('modelPlaza.calculator.entry')"
    aria-haspopup="dialog"
    :aria-expanded="show"
    @click="open"
  >
    <Icon name="calculator" :size="compact ? 'sm' : 'md'" />
    <span class="hidden" :class="compact ? 'xl:inline' : 'sm:inline'">{{ t('modelPlaza.calculator.entry') }}</span>
  </button>

  <BaseDialog
    :show="show"
    :title="t('modelPlaza.calculator.title')"
    width="wide"
    close-on-click-outside
    @close="close"
  >
    <PriceCalculator v-if="PriceCalculator && data" :response="data" />
    <div v-else-if="failed" class="space-y-3 py-10 text-center">
      <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t('modelPlaza.loadFailed') }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="open">{{ t('common.tryAgain') }}</button>
    </div>
    <div v-else class="flex justify-center py-12">
      <LoadingSpinner />
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { getModelPlaza, type ModelPlazaResponse } from '@/api/modelPlaza'
import BaseDialog from '@/components/common/BaseDialog.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ compact?: boolean; response?: ModelPlazaResponse }>()
const { t } = useI18n()
const show = ref(false)
const failed = ref(false)
const PriceCalculator = shallowRef<typeof import('./PriceCalculator.vue').default>()
const data = shallowRef<ModelPlazaResponse>()
let request: AbortController | undefined

async function open() {
  request?.abort()
  const controller = new AbortController()
  request = controller
  show.value = true
  failed.value = false
  data.value = undefined
  try {
    const [calculator, plaza] = await Promise.all([
      import('./PriceCalculator.vue'),
      props.response ?? getModelPlaza({ signal: controller.signal })
    ])
    if (controller.signal.aborted) return
    PriceCalculator.value = calculator.default
    data.value = plaza
  } catch {
    if (!controller.signal.aborted) failed.value = true
  }
}

function close() {
  request?.abort()
  show.value = false
}

onBeforeUnmount(close)
</script>
