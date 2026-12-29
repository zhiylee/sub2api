<template>
  <div class="flex items-center justify-between gap-4">
    <div>
      <span class="input-label mb-0">{{ t('admin.accounts.openaiFast.upstreamFree') }}</span>
      <p class="input-hint">{{ t('admin.accounts.openaiFast.upstreamFreeHint') }}</p>
    </div>
    <Toggle
      v-model="enabled"
      :disabled="disabled"
      :aria-label="t('admin.accounts.openaiFast.upstreamFree')"
      data-testid="openai-upstream-free-fast-toggle"
    />
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'

defineProps<{ disabled?: boolean }>()
const enabled = defineModel<boolean>({ required: true })
const { t } = useI18n()
</script>
