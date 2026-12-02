<script setup lang="ts">
import { computed } from 'vue'
import { NInputNumber } from 'naive-ui'
import { decimalToRatio } from '@/components/billing/plan'

// Billing ratio typed as a plain number ("1.5"); stored exactly as the
// fraction num/den (pkg/ratio on the backend, no floats in billing).
const props = defineProps<{ num: number | null | undefined; den: number | null | undefined; disabled?: boolean }>()
const emit = defineEmits<{ 'update:num': [number]; 'update:den': [number] }>()

const value = computed(() => {
  const n = props.num ?? 1
  const d = props.den && props.den > 0 ? props.den : 1
  return Math.round((n / d) * 1000) / 1000
})

function onValue(v: number | null) {
  const r = decimalToRatio(v ?? 1)
  emit('update:num', r.num)
  emit('update:den', r.den)
}
</script>

<template>
  <NInputNumber :value="value" :min="0.001" :step="0.1" :disabled="disabled" class="w-full" style="max-width: 200px" @update:value="onValue">
    <template #suffix><span class="text-ink-3">×</span></template>
  </NInputNumber>
</template>
