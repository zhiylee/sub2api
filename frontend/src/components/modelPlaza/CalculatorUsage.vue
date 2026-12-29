<template>
  <div class="usage grid min-w-0 gap-4">
    <div>
      <div class="flex items-center justify-between gap-2">
        <label :for="ratioId" class="font-medium">{{ t('modelPlaza.calculator.ratio') }}</label>
        <div class="amount">
          <input
            type="number" min="0" max="999" inputmode="numeric" :value="settings.input"
            :aria-label="t('modelPlaza.calculator.inputParts')"
            @input="edit('input', $event)" @blur="restore('input', $event)"
          />
          <span>∶</span>
          <input
            type="number" min="0" max="999" inputmode="numeric" :value="settings.output"
            :aria-label="t('modelPlaza.calculator.outputParts')"
            @input="edit('output', $event)" @blur="restore('output', $event)"
          />
        </div>
      </div>
      <input
        :id="ratioId" type="range" min="0" :max="ratios.length - 1" :value="position"
        :aria-valuetext="`${settings.input} ∶ ${settings.output}`"
        @input="slideRatio"
      />
      <div class="notes">
        <span>{{ t('modelPlaza.table.input') }} <b>{{ formatVolume(usage.input + usage.cached) }}</b></span>
        <span>{{ t('modelPlaza.table.output') }} <b>{{ formatVolume(usage.output) }}</b></span>
      </div>
      <div class="presets" role="group" :aria-label="t('modelPlaza.calculator.ratio')">
        <button
          v-for="n in [100, 150, 200, 300]" :key="n" type="button"
          :aria-pressed="settings.input === n * settings.output"
          @click="settings = { ...settings, input: n, output: 1 }"
        >{{ n }}∶1</button>
      </div>
    </div>
    <fieldset class="min-w-0" :disabled="!settings.input">
      <div class="flex items-center justify-between gap-2">
        <label :for="hitId" class="font-medium">{{ t('modelPlaza.calculator.hitRate') }}</label>
        <div class="amount pr-2">
          <input
            type="number" min="0" max="100" inputmode="numeric" :value="hit"
            :aria-label="t('modelPlaza.calculator.hitRate')"
            @input="edit('hit', $event)" @blur="restore('hit', $event)"
          />
          <span>%</span>
        </div>
      </div>
      <input
        :id="hitId" type="range" min="0" max="100" :value="hit"
        :aria-valuetext="hit + '%'" @input="edit('hit', $event)"
      />
      <div v-if="settings.input" class="notes">
        <span>{{ t('modelPlaza.calculator.hits') }} <b>{{ formatVolume(usage.cached) }}</b></span>
        <span>{{ t('modelPlaza.calculator.misses') }} <b>{{ formatVolume(usage.input) }}</b></span>
      </div>
      <div v-else class="notes">{{ t('modelPlaza.calculator.noInput') }}</div>
      <div class="presets" role="group" :aria-label="t('modelPlaza.calculator.hitRate')">
        <button
          v-for="n in [85, 90, 92, 95, 98]" :key="n" type="button" :aria-pressed="hit === n"
          @click="settings = { ...settings, hit: n }"
        >{{ n }}%</button>
      </div>
    </fieldset>
  </div>
</template>

<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatVolume, type Usage } from './priceCalculator'

type Settings = { input: number; output: number; hit: number }
const settings = defineModel<Settings>({ required: true })
defineProps<{ usage: Usage }>()
const { t } = useI18n()
const ratioId = useId()
const hitId = useId()
const hit = computed(() => settings.value.input ? settings.value.hit : 0)

// 常用的 1∶1 到 300∶1 逐个取值。两端压缩，手填比例只映射滑块位置，不改变用量。
const ratios = [
  [0, 1],
  ...Array.from({ length: 19 }, (_, i) => [1, 20 - i]),
  ...Array.from({ length: 300 }, (_, i) => [i + 1, 1]),
  ...Array.from({ length: 13 }, (_, i) => [350 + i * 50, 1]),
  [999, 1], [1, 0]
]
const position = computed(() => {
  const { input, output } = settings.value
  if (!output) return ratios.length - 1
  if (!input) return 0
  const i = ratios.findIndex(([a, b]) => a * output >= b * input)
  const [a, b] = ratios[i]
  const [c, d] = ratios[i - 1]
  return a / b - input / output < input / output - c / d ? i : i - 1
})

function slideRatio(event: Event) {
  const [input, output] = ratios[(event.target as HTMLInputElement).valueAsNumber]
  settings.value = { ...settings.value, input, output }
}

function edit(field: keyof Settings, event: Event) {
  const el = event.target as HTMLInputElement
  if (!Number.isFinite(el.valueAsNumber)) return
  const value = Math.min(Number(el.max), Math.max(0, Math.round(el.valueAsNumber)))
  if (el.valueAsNumber !== value) el.valueAsNumber = value
  const next = { ...settings.value, [field]: value }
  if (next.input + next.output === 0) next[field === 'input' ? 'output' : 'input'] = 1
  settings.value = next
}

function restore(field: keyof Settings, event: Event) {
  const el = event.target as HTMLInputElement
  el.valueAsNumber = field === 'hit' ? hit.value : settings.value[field]
}
</script>

<style scoped>
.amount {
  @apply flex items-center rounded-lg border border-gray-300 text-gray-500 dark:border-dark-600 dark:text-dark-400;
}
.amount input {
  @apply h-8 w-10 rounded-lg border-0 bg-transparent p-0 text-center font-semibold text-primary-700 dark:text-primary-300;
  appearance: textfield;
}
.amount input::-webkit-inner-spin-button, .amount input::-webkit-outer-spin-button { appearance: none; }
input[type=range] {
  @apply my-0.5 block h-7 w-full cursor-ew-resize;
  accent-color: theme('colors.primary.600');
}
.notes {
  @apply flex flex-wrap justify-between gap-1 text-xs text-gray-500 dark:text-dark-400;
}
.notes b { @apply font-medium text-gray-700 dark:text-dark-200; }
.presets { @apply mt-2 flex gap-1; }
.presets button {
  @apply flex-1 rounded-lg border border-gray-200 bg-gray-50 py-1.5 text-xs font-medium dark:border-dark-600 dark:bg-dark-900/50;
}
.presets button:is([aria-pressed=true], :enabled:hover) {
  @apply border-primary-600 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-950/50 dark:text-primary-300;
}
fieldset:disabled :is(.amount, input, button) { @apply cursor-not-allowed opacity-60; }
@media (pointer: coarse) {
  .amount input, .presets button, input[type=range] { min-height: 44px; }
  .amount input { @apply w-11 text-base; }
}
@media (min-width: 570px) and (max-width: 699px) {
  .usage { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>
