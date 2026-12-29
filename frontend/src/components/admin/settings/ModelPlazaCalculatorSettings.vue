<template>
  <section class="space-y-4 border-t border-gray-100 pt-5 dark:border-dark-700" aria-labelledby="plaza-calculator-title">
    <h3 id="plaza-calculator-title" class="text-base font-semibold text-gray-900 dark:text-white">
      {{ t(`${key}.title`) }}
    </h3>
    <p v-if="loading" role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('common.loading') }}</p>
    <div v-else-if="active && !groups" class="flex items-center gap-3">
      <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ t(`${key}.loadFailed`) }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.tryAgain') }}</button>
    </div>
    <template v-else-if="groups">
      <div>
        <div class="flex items-center justify-between text-sm font-medium text-gray-700 dark:text-gray-300">
          <span>{{ t(`${key}.models`) }}</span>
          <span class="tabular-nums">{{ models.length }} / {{ PLAZA_CALCULATOR_MAX_MODELS }}</span>
        </div>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
          {{ t(`${key}.modelsHint`, { max: PLAZA_CALCULATOR_MAX_MODELS }) }}
        </p>
        <ol v-if="models.length" class="mt-2 divide-y divide-gray-100 rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-600">
          <li v-for="(model, index) in models" :key="model" class="flex items-center gap-2 px-3 py-1 text-sm">
            <span class="text-xs tabular-nums text-gray-400">{{ index + 1 }}</span>
            <span class="min-w-0 flex-1 break-all font-mono text-gray-800 dark:text-gray-100">
              {{ model }}
              <span v-if="!modelNames.has(model)" class="font-sans text-xs text-amber-700 dark:text-amber-300">
                {{ t('common.notAvailable') }}
              </span>
            </span>
            <div class="flex shrink-0">
              <button
                type="button"
                class="btn-ghost rounded-lg p-2 disabled:opacity-30"
                :disabled="index === 0"
                :aria-label="t(`${key}.moveUp`, { model })"
                @click="moveModel(index, -1)"
              >
                <Icon name="arrowUp" size="sm" />
              </button>
              <button
                type="button"
                class="btn-ghost rounded-lg p-2 disabled:opacity-30"
                :disabled="index === models.length - 1"
                :aria-label="t(`${key}.moveDown`, { model })"
                @click="moveModel(index, 1)"
              >
                <Icon name="arrowDown" size="sm" />
              </button>
              <button
                type="button"
                class="btn-ghost rounded-lg p-2 hover:text-red-600 dark:hover:text-red-400"
                :aria-label="t(`${key}.remove`, { model })"
                @click="setModels(models.filter(name => name !== model))"
              >
                <Icon name="trash" size="sm" />
              </button>
            </div>
          </li>
        </ol>
        <Select
          v-if="models.length < PLAZA_CALCULATOR_MAX_MODELS"
          class="mt-2"
          :model-value="null"
          :options="modelOptions"
          :searchable="true"
          :disabled="!modelOptions.length"
          :placeholder="modelOptions.length ? t(`${key}.addModel`) : t(`${key}.noModels`)"
          :aria-label="t(`${key}.addModel`)"
          @update:model-value="addModel"
        />
      </div>
      <div>
        <h4 class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t(`${key}.groups`) }}</h4>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{{ t(`${key}.groupsHint`) }}</p>
        <div v-if="platforms.length" class="mt-3 grid gap-3 sm:grid-cols-2">
          <div v-for="{ platform, options } in platforms" :key="platform" class="min-w-0">
            <label class="input-label" :for="`plaza-default-${platform}`">{{ platformLabel(platform) }}</label>
            <Select
              :id="`plaza-default-${platform}`"
              :aria-label="platformLabel(platform)"
              :model-value="defaultGroups[platform] ?? null"
              :options="options"
              :placeholder="defaultGroups[platform] ? `#${defaultGroups[platform]} · ${t('common.notAvailable')}` : undefined"
              @update:model-value="setGroup(platform, $event)"
            />
          </div>
        </div>
        <p v-else class="mt-2 text-sm text-gray-500 dark:text-gray-400">{{ t('common.noGroupsAvailable') }}</p>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getModelPlazaOptions, type ModelPlazaGroupOption } from '@/api/admin/settings'
import { PLAZA_CALCULATOR_MAX_MODELS, type PlazaCalculatorConfig } from '@/api/modelPlaza'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import { platformLabel } from '@/utils/platformColors'

const props = defineProps<{ active: boolean }>()
const config = defineModel<PlazaCalculatorConfig>()
const { t } = useI18n()
const key = 'admin.settings.features.modelPlaza.calculator'
const groups = ref<ModelPlazaGroupOption[] | null>(null)
const loading = ref(false)
const models = computed(() => config.value?.recommended_models ?? [])
const defaultGroups = computed<Record<string, number>>(() => config.value?.default_groups ?? {})
const modelNames = computed(() => new Set(groups.value?.flatMap(group => group.models)))
const modelOptions = computed(() => [...modelNames.value]
  .filter(name => !models.value.includes(name))
  .sort()
  .map(name => ({ label: name, value: name })))

const platforms = computed(() => {
  const available = groups.value ?? []
  // 已下架分组仍允许管理员查看并清除，避免保存其他设置时悄悄丢失配置。
  const names = new Set([...available.map(group => group.platform), ...Object.keys(defaultGroups.value)])
  return [...names].sort().map(platform => ({
    platform,
    options: [
      { label: t(`${key}.automatic`), value: null },
      ...available.filter(group => group.platform === platform).map(group => ({ label: group.name, value: group.id })),
    ],
  }))
})

function setModels(names: string[]) {
  config.value = { recommended_models: names, default_groups: defaultGroups.value }
}

function addModel(value: unknown) {
  if (typeof value === 'string' && models.value.length < PLAZA_CALCULATOR_MAX_MODELS && !models.value.includes(value)) {
    setModels([...models.value, value])
  }
}

function moveModel(index: number, offset: number) {
  const names = [...models.value]
  const [model] = names.splice(index, 1)
  names.splice(index + offset, 0, model)
  setModels(names)
}

function setGroup(platform: string, value: unknown) {
  const next = { ...defaultGroups.value }
  if (typeof value === 'number') next[platform] = value
  else delete next[platform]
  config.value = { recommended_models: models.value, default_groups: next }
}

async function load() {
  loading.value = true
  try {
    groups.value = await getModelPlazaOptions()
  } catch {
    groups.value = null
  } finally {
    loading.value = false
  }
}

watch(() => props.active, active => {
  if (active && !groups.value && !loading.value) void load()
}, { immediate: true })
</script>
