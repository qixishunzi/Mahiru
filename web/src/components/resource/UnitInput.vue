<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NInputGroup, NInputNumber, NSelect } from 'naive-ui'
import { BYTE_INPUT_UNITS, RATE_INPUT_UNITS, bestScale } from '@/utils/format'

// Number + unit input for byte quantities (`bytes`) and rate limits (`bps`,
// stored as bits per second). The model is always the base integer value.

const props = withDefaults(
  defineProps<{
    modelValue: number | null | undefined
    kind: 'bytes' | 'rate'
    placeholder?: string
    disabled?: boolean
    size?: 'small' | 'medium'
    /** Treat 0 as "unlimited": render empty input with placeholder and emit 0 when cleared. */
    zeroUnlimited?: boolean
  }>(),
  { disabled: false, size: 'medium', zeroUnlimited: false },
)
const emit = defineEmits<{ 'update:modelValue': [number | null] }>()

const units = computed<readonly { label: string; factor: number }[]>(() => (props.kind === 'bytes' ? BYTE_INPUT_UNITS : RATE_INPUT_UNITS))

function initialUnit(v: number | null | undefined): string {
  if (v && v > 0) return bestScale(v, units.value).label
  return props.kind === 'bytes' ? 'GB' : 'Mbps'
}

const unit = ref<string>(initialUnit(props.modelValue))
let lastEmitted: number | null | undefined = props.modelValue

watch(
  () => props.modelValue,
  (v) => {
    if (v && v > 0 && v !== lastEmitted) {
      unit.value = bestScale(v, units.value).label
    }
    lastEmitted = v
  },
)

const factor = computed(() => units.value.find((u) => u.label === unit.value)?.factor ?? 1)
const display = computed(() => {
  const v = props.modelValue
  if (v === null || v === undefined) return null
  if (props.zeroUnlimited && v === 0) return null
  return Math.round((v / factor.value) * 1000) / 1000
})

function onValue(v: number | null) {
  const next = v === null ? (props.zeroUnlimited ? 0 : null) : Math.round(v * factor.value)
  lastEmitted = next
  emit('update:modelValue', next)
}

function onUnit(u: string) {
  const cur = display.value
  unit.value = u
  if (cur !== null) {
    const f = units.value.find((x) => x.label === u)?.factor ?? 1
    const next = Math.round(cur * f)
    lastEmitted = next
    emit('update:modelValue', next)
  }
}
</script>

<template>
  <NInputGroup>
    <NInputNumber
      :value="display"
      :min="0"
      :clearable="zeroUnlimited"
      :placeholder="placeholder"
      :disabled="disabled"
      :size="size"
      class="flex-1"
      @update:value="onValue"
    />
    <NSelect
      :value="unit"
      :options="units.map((u) => ({ label: u.label, value: u.label }))"
      :disabled="disabled"
      :size="size"
      :consistent-menu-width="false"
      style="width: 96px"
      @update:value="onUnit"
    />
  </NInputGroup>
</template>
