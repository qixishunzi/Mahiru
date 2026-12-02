<script setup lang="ts">
import { computed } from 'vue'
import { formatPercent } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    /** 0–100 */
    value: number | null | undefined
    warnAt?: number
    badAt?: number
    showLabel?: boolean
    width?: string
  }>(),
  { warnAt: 75, badAt: 90, showLabel: true, width: '100%' },
)

const pct = computed(() => Math.max(0, Math.min(100, props.value ?? 0)))
const color = computed(() =>
  props.value === null || props.value === undefined
    ? 'var(--m-border-strong)'
    : pct.value >= props.badAt
      ? 'var(--m-danger)'
      : pct.value >= props.warnAt
        ? 'var(--m-warning)'
        : 'var(--m-brand)',
)
</script>

<template>
  <div class="flex items-center gap-2" :style="{ width }">
    <div class="h-1.5 min-w-[40px] flex-1 overflow-hidden rounded-full bg-surface-3" role="meter" :aria-valuenow="pct" aria-valuemin="0" aria-valuemax="100">
      <div class="h-full rounded-full" :style="{ width: `${pct}%`, background: color }" />
    </div>
    <span v-if="showLabel" class="num w-12 text-right text-[12px] text-ink-2">{{ formatPercent(value) }}</span>
  </div>
</template>
