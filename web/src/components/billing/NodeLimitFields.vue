<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { NInputNumber } from 'naive-ui'
import type { NodeLimitOverride } from '@/api/types'

// One node's limit (节点限速): speed in Mbps and connections. Empty inherits
// the next level, 0 is explicitly unlimited.
const props = defineProps<{ value: NodeLimitOverride | undefined; inheritLabel?: string }>()
const emit = defineEmits<{ 'update:value': [NodeLimitOverride | undefined] }>()
const { t } = useI18n()

const mbps = () => (props.value?.speed_bps == null ? null : props.value.speed_bps / 1_000_000)

function set(patch: NodeLimitOverride) {
  const next: NodeLimitOverride = { ...(props.value ?? {}), ...patch }
  if (next.speed_bps == null) delete next.speed_bps
  if (next.conn_limit == null) delete next.conn_limit
  emit('update:value', next.speed_bps == null && next.conn_limit == null ? undefined : next)
}
</script>

<template>
  <span class="inline-flex items-center gap-1.5">
    <NInputNumber
      :value="mbps()"
      size="tiny"
      :min="0"
      :precision="1"
      :placeholder="inheritLabel ?? t('nlim.inherit')"
      style="width: 92px"
      :aria-label="t('nlim.speed')"
      @update:value="(v: number | null) => set({ speed_bps: v == null ? null : Math.round(v * 1_000_000) })"
    >
      <template #suffix><span class="text-[11px] text-ink-3">Mbps</span></template>
    </NInputNumber>
    <NInputNumber
      :value="value?.conn_limit ?? null"
      size="tiny"
      :min="0"
      :precision="0"
      :placeholder="inheritLabel ?? t('nlim.inherit')"
      style="width: 78px"
      :aria-label="t('nlim.conns')"
      @update:value="(v: number | null) => set({ conn_limit: v })"
    >
      <template #suffix><span class="text-[11px] text-ink-3">{{ t('nlim.connsUnit') }}</span></template>
    </NInputNumber>
  </span>
</template>
