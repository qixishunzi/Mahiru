<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NInputGroup, NInputNumber, NSelect } from 'naive-ui'
import { BYTE_INPUT_UNITS, RATE_INPUT_UNITS, pickUnit } from '@/utils/format'

// Number + unit input for byte quantities (`bytes`) and rate limits (`bps`,
// stored as bits per second). The model is always the base integer value.

const props = withDefaults(
  defineProps<{
    modelValue: number | null | undefined
    kind: 'bytes' | 'rate'
    placeholder?: string
    disabled?: boolean
    size?: 'small' | 'medium'
  }>(),
  { disabled: false, size: 'medium' },
)
const emit = defineEmits<{ 'update:modelValue': [number | null] }>()

const units = computed<readonly { label: string; factor: number }[]>(() => (props.kind === 'bytes' ? BYTE_INPUT_UNITS : RATE_INPUT_UNITS))
const unit = ref<string>(pickUnit(props.modelValue ?? 0, units.value).label)

watch(
  () => props.modelValue,
  (v) => {
    if (v && !display.value) unit.value = pickUnit(v, units.value).label
  },
)

const factor = computed(() => units.value.find((u) => u.label === unit.value)?.factor ?? 1)
const display = computed(() => {
  const v = props.modelValue
  if (v === null || v === undefined) return null
  return Math.round((v / factor.value) * 1000) / 1000
})

function onValue(v: number | null) {
  emit('update:modelValue', v === null ? null : Math.round(v * factor.value))
}

function onUnit(u: string) {
  const cur = display.value
  unit.value = u
  if (cur !== null) {
    const f = units.value.find((x) => x.label === u)?.factor ?? 1
    emit('update:modelValue', Math.round(cur * f))
  }
}
</script>

<template>
  <NInputGroup>
    <NInputNumber
      :value="display"
      :min="0"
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
