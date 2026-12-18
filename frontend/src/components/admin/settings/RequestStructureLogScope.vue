<template>
  <fieldset class="space-y-3">
    <legend class="input-label">{{ label }}</legend>
    <div class="flex flex-wrap gap-5">
      <label v-for="option in scopes" :key="option" class="flex items-center gap-2">
        <input v-model="scope" type="radio" :name="name" :value="option" />
        {{ t(key + option) }}
      </label>
    </div>
    <slot />
    <template v-if="scope === 'selected_groups' && groups">
      <GroupSelector v-model="listedGroupIds" :groups="groups" />
      <div v-if="unlistedGroupIds.length" class="flex flex-wrap items-center gap-2">
        <p class="text-amber-700 dark:text-amber-400">{{ t(key + 'unlistedGroups') }}</p>
        <button
          v-for="id in unlistedGroupIds"
          :key="id"
          type="button"
          class="btn btn-secondary btn-sm"
          @click="groupIds = groupIds.filter(value => value !== id)"
        >
          {{ t('common.remove') }} #{{ id }}
        </button>
      </div>
      <p v-if="requireGroup && !groupIds.length" role="alert" class="text-amber-700 dark:text-amber-400">
        {{ t(key + 'selectGroup') }}
      </p>
    </template>
  </fieldset>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestStructureLogScope } from '@/api/admin/requestStructureLog'
import GroupSelector from '@/components/common/GroupSelector.vue'
import type { AdminGroup } from '@/types'

const props = defineProps<{ name: string; label: string; groups?: AdminGroup[]; requireGroup: boolean }>()
const scope = defineModel<RequestStructureLogScope>({ required: true })
const groupIds = defineModel<number[]>('groupIds', { required: true })
const { t } = useI18n()
const key = 'admin.settings.requestStructureLog.'
const scopes = ['all', 'selected_groups'] as const

// The group list may be filtered or capped. Keep unlisted IDs out of GroupSelector's simple-mode cleanup.
const listed = computed(() => new Set(props.groups?.map(group => group.id)))
const unlistedGroupIds = computed(() => groupIds.value.filter(id => !listed.value.has(id)))
const listedGroupIds = computed({
  get: () => groupIds.value.filter(id => listed.value.has(id)),
  set: (ids: number[]) => { groupIds.value = [...ids, ...unlistedGroupIds.value] }
})
</script>
