<template>
  <section class="card" aria-labelledby="request-structure-log-title">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 id="request-structure-log-title" class="text-lg font-semibold text-gray-900 dark:text-white">
        {{ t(key + 'title') }}
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(key + 'description') }}</p>
    </div>
    <div class="p-6">
      <p v-if="loading && !status" role="status">{{ t('common.loading') }}</p>
      <div v-else-if="!status || !draft" class="flex items-center gap-3">
        <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t(key + 'loadFailed') }}</p>
        <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.tryAgain') }}</button>
      </div>

      <fieldset v-else :disabled="loading || saving || testing" class="space-y-5 text-sm">
        <div class="flex items-center justify-between gap-4">
          <div>
            <label for="request-structure-log-enabled" class="input-label">{{ t(key + 'enabled') }}</label>
            <p id="request-structure-log-warning" class="text-gray-500 dark:text-gray-400">{{ t(key + 'identifiers') }}</p>
          </div>
          <Toggle
            id="request-structure-log-enabled"
            v-model="draft.enabled"
            :disabled="!status.configured && !saved?.enabled"
            :aria-label="t(key + 'enabled')"
            aria-describedby="request-structure-log-warning"
          />
        </div>
        <p v-if="!status.configured" role="status" class="text-amber-700 dark:text-amber-400">{{ t(key + 'notConfigured') }}</p>

        <RequestStructureLogScope
          v-model="draft.scope"
          v-model:group-ids="draft.group_ids"
          name="request-structure-log-scope"
          :label="t(key + 'scope')"
          :groups="groups"
          require-group
        />

        <div class="flex items-center justify-between gap-4 border-t border-gray-100 pt-5 dark:border-dark-700">
          <div>
            <label for="request-structure-log-instructions" class="input-label">{{ t(key + 'captureInstructions') }}</label>
            <p id="request-structure-log-instruction-warning" class="text-amber-700 dark:text-amber-400">
              {{ t(key + 'instructionWarning') }}
            </p>
          </div>
          <Toggle
            id="request-structure-log-instructions"
            v-model="draft.capture_instructions"
            :aria-label="t(key + 'captureInstructions')"
            aria-describedby="request-structure-log-instruction-warning"
          />
        </div>
        <RequestStructureLogScope
          v-if="draft.capture_instructions"
          v-model="draft.instruction_scope"
          v-model:group-ids="draft.instruction_group_ids"
          name="request-structure-log-instruction-scope"
          :label="t(key + 'instructionScope')"
          :groups="groups"
          :require-group="draft.enabled"
        >
          <p class="text-gray-500 dark:text-gray-400">{{ t(key + 'instructionHint') }}</p>
          <p v-if="noOverlap" role="status" class="text-amber-700 dark:text-amber-400">{{ t(key + 'noOverlap') }}</p>
        </RequestStructureLogScope>
        <template v-if="needsGroups && !groups">
          <p v-if="groupsLoading" role="status">{{ t('common.loading') }}</p>
          <div v-else class="flex items-center gap-3">
            <p role="alert" class="text-red-600 dark:text-red-400">{{ t(key + 'groupsFailed') }}</p>
            <button type="button" class="btn btn-secondary btn-sm" @click="loadGroups">{{ t('common.tryAgain') }}</button>
          </div>
        </template>

        <div class="rounded-lg bg-gray-50 p-4 dark:bg-dark-800">
          <div class="mb-3 flex items-center justify-between gap-2">
            <h3 class="font-medium">{{ t(key + 'instance') }}</h3>
            <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.refresh') }}</button>
          </div>
          <dl class="grid grid-cols-2 gap-3 sm:grid-cols-3">
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t(key + 'delivery') }}</dt>
              <dd>{{ t(key + (!status.configured ? 'missing' : status.active ? 'active' : 'inactive')) }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t(key + 'queued') }}</dt>
              <dd>{{ status.queue_depth }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t(key + 'dropped') }}</dt>
              <dd>{{ status.dropped }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t(key + 'sentAt') }}</dt>
              <dd>{{ formatDateTime(status.last_success_at) || '—' }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t(key + 'updatedAt') }}</dt>
              <dd>{{ formatDateTime(status.last_refresh_at) || '—' }}</dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t(key + 'revision') }}</dt>
              <dd class="break-all">{{ status.revision || '—' }}</dd>
            </div>
          </dl>
        </div>
        <p v-if="testTraceID" role="status" class="break-words text-green-700 dark:text-green-400">
          {{ t(key + 'testAccepted') }} <code class="select-all">{{ testTraceID }}</code>
        </p>
        <div class="flex flex-wrap justify-end gap-2">
          <button type="button" class="btn btn-secondary btn-sm" :disabled="!status.configured" @click="testDelivery">
            {{ t(key + (testing ? 'testing' : 'test')) }}
          </button>
          <button type="button" class="btn btn-primary btn-sm" :disabled="!canSave" @click="save">
            {{ t(saving ? 'common.saving' : 'common.save') }}
          </button>
        </div>
      </fieldset>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAllIncludingInactive } from '@/api/admin/groups'
import {
  getRequestStructureLog,
  testRequestStructureLog,
  updateRequestStructureLog,
  type RequestStructureLogSettings,
  type RequestStructureLogStatus
} from '@/api/admin/requestStructureLog'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores'
import type { AdminGroup } from '@/types'
import { formatDateTime } from '@/utils/format'
import RequestStructureLogScope from './RequestStructureLogScope.vue'

const props = defineProps<{ active: boolean }>()
const { t } = useI18n()
const app = useAppStore()
const key = 'admin.settings.requestStructureLog.'
const saved = ref<RequestStructureLogSettings>()
const draft = ref<RequestStructureLogSettings>()
const status = ref<RequestStructureLogStatus>()
const groups = ref<AdminGroup[]>()
const groupsLoading = ref(false)
const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const testTraceID = ref('')

const needsGroups = computed(() => draft.value?.scope === 'selected_groups' ||
  (draft.value?.capture_instructions && draft.value.instruction_scope === 'selected_groups'))
const noOverlap = computed(() => {
  const value = draft.value
  if (!value || value.scope !== 'selected_groups' || value.instruction_scope !== 'selected_groups') return false
  return value.group_ids.length > 0 && value.instruction_group_ids.length > 0 &&
    !value.instruction_group_ids.some(id => value.group_ids.includes(id))
})

function selectedIDs(scope: RequestStructureLogSettings['scope'], ids: number[]) {
  return scope === 'all' ? [] : [...ids].sort((a, b) => a - b)
}

function sameScopes(a: RequestStructureLogSettings, b: RequestStructureLogSettings) {
  return a.scope === b.scope && a.group_ids.join() === b.group_ids.join() &&
    a.instruction_scope === b.instruction_scope && a.instruction_group_ids.join() === b.instruction_group_ids.join()
}

const pending = computed(() => {
  const value = draft.value
  const previous = saved.value
  if (!value || !previous) return null
  // An unfinished group edit must not prevent turning collection off.
  const range = !value.enabled && value.scope === 'selected_groups' && value.group_ids.length === 0
    ? previous
    : value
  const group_ids = selectedIDs(range.scope, range.group_ids)
  const instruction_group_ids = selectedIDs(value.instruction_scope, value.instruction_group_ids)
  const next = { ...value, scope: range.scope, group_ids, instruction_group_ids }
  if (next.enabled === previous.enabled && next.capture_instructions === previous.capture_instructions &&
      sameScopes(next, previous)) return null
  return next
})
const canSave = computed(() => {
  const next = pending.value
  if (!next) return false
  if (!next.enabled) return true
  if (!status.value?.configured) return false
  if (needsGroups.value && !groups.value) {
    // The server can validate the unchanged log scope even if the group list is unavailable.
    const previous = saved.value
    return previous?.enabled && previous.capture_instructions && !next.capture_instructions && sameScopes(next, previous)
  }
  if (next.scope === 'selected_groups' && !next.group_ids.length) return false
  return !next.capture_instructions || next.instruction_scope === 'all' || next.instruction_group_ids.length > 0
})

function apply(value: RequestStructureLogSettings) {
  saved.value = {
    ...value,
    capture_instructions: value.capture_instructions ?? false,
    instruction_scope: value.instruction_scope ?? 'selected_groups',
    instruction_group_ids: value.instruction_group_ids ?? []
  }
  draft.value = {
    ...saved.value,
    group_ids: [...saved.value.group_ids],
    instruction_group_ids: [...saved.value.instruction_group_ids]
  }
}

async function load() {
  if (loading.value || testing.value || saving.value) return
  loading.value = true
  try {
    const result = await getRequestStructureLog()
    status.value = result.status
    if (!pending.value) apply(result.settings)
  } catch {
    if (status.value) app.showError(t(key + 'loadFailed'))
  } finally {
    loading.value = false
  }
}

async function loadGroups() {
  if (groups.value || groupsLoading.value) return
  groupsLoading.value = true
  try {
    groups.value = await getAllIncludingInactive()
  } catch {
    groups.value = undefined
  } finally {
    groupsLoading.value = false
  }
}

async function save() {
  if (!canSave.value || !pending.value || saving.value) return
  saving.value = true
  try {
    const result = await updateRequestStructureLog(pending.value)
    apply(result.settings)
    status.value = result.status
    app.showSuccess(t('common.saved'))
  } catch {
    app.showError(t(key + 'saveFailed'))
  } finally {
    saving.value = false
  }
}

async function testDelivery() {
  if (!status.value?.configured || testing.value) return
  testTraceID.value = ''
  testing.value = true
  try {
    const result = await testRequestStructureLog()
    testTraceID.value = result.trace_id
    status.value = result.status
  } catch {
    app.showError(t(key + 'testFailed'))
  } finally {
    testing.value = false
  }
}

watch(() => props.active, active => {
  if (active) void load()
}, { immediate: true })
watch(needsGroups, needed => {
  if (needed) void loadGroups()
})
</script>
