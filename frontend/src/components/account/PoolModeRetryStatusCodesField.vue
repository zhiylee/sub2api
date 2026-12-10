<script setup lang="ts">
import { useI18n } from 'vue-i18n'

defineProps<{ id: string }>()
const input = defineModel<string>({ required: true })
const disabled = defineModel<boolean>('disabled', { required: true })
const { t } = useI18n()
</script>

<template>
  <div class="mt-3">
    <label :for="id" class="input-label">{{ t('admin.accounts.poolModeRetryStatusCodes') }}</label>
    <input
      :id="id"
      v-model="input"
      type="text"
      class="input"
      :disabled="disabled"
      :aria-describedby="`${id}-hint`"
    />
    <p :id="`${id}-hint`" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.poolModeRetryStatusCodesHint') }}
    </p>
    <label :for="`${id}-disabled`" class="mt-2 flex items-center gap-2 text-sm">
      <input
        :id="`${id}-disabled`"
        v-model="disabled"
        type="checkbox"
        class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-600"
      />
      {{ t('admin.accounts.poolModeRetryStatusCodesDisabled') }}
    </label>
  </div>
</template>
