<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { BaseEdge, EdgeLabelRenderer, getBezierPath, type Position } from '@vue-flow/core'
import type { ChainEdgeData } from './chainModel'
import { enumLabel } from '@/utils/labels'
import { formatLatency, formatPercent } from '@/utils/format'

const props = defineProps<{
  id: string
  sourceX: number
  sourceY: number
  targetX: number
  targetY: number
  sourcePosition: Position
  targetPosition: Position
  markerEnd?: string
  data: ChainEdgeData
}>()
defineEmits<{ select: [string] }>()
const { t } = useI18n()

const geometry = computed(() =>
  getBezierPath({
    sourceX: props.sourceX,
    sourceY: props.sourceY,
    sourcePosition: props.sourcePosition,
    targetX: props.targetX,
    targetY: props.targetY,
    targetPosition: props.targetPosition,
  }),
)

const e = computed(() => props.data.edge)
const hasError = computed(() => props.data.issues.some((i) => i.level === 'error'))
const live = computed(() => (props.data.liveOn ? props.data.live : null))

const stroke = computed(() => {
  if (hasError.value) return 'var(--m-danger)'
  if (props.data.selected) return 'var(--m-brand)'
  if (live.value && !live.value.active) return 'var(--m-text-3)'
  if (e.value.backup) return 'var(--m-text-3)'
  return 'var(--m-border-strong)'
})

const style = computed(() => ({
  stroke: stroke.value,
  strokeWidth: props.data.selected ? 2.25 : 1.5,
  strokeDasharray: e.value.backup || (live.value && !live.value.active) ? '6 5' : undefined,
}))

const protocolLabel = computed(() => (e.value.protocol === 'both' ? 'TCP+UDP' : (e.value.protocol || 'tcp').toUpperCase()))
</script>

<template>
  <BaseEdge :id="id" :path="geometry[0]" :marker-end="markerEnd" :style="style" :interaction-width="18" />
  <EdgeLabelRenderer>
    <div
      class="m-cedge nodrag nopan"
      :class="{ 'm-cedge--selected': data.selected, 'm-cedge--error': hasError }"
      :style="{ transform: `translate(-50%, -50%) translate(${geometry[1]}px, ${geometry[2]}px)` }"
      @click="$emit('select', id)"
    >
      <span class="font-medium">{{ protocolLabel }}</span>
      <span v-if="e.strategy && e.strategy !== 'round_robin'" class="text-ink-3">{{ enumLabel(e.strategy) }}</span>
      <span v-if="e.backup" class="m-cedge__tag">{{ t('chain.node.backup') }}</span>
      <template v-if="live">
        <span class="num" :class="live.active ? 'text-ok' : 'text-ink-3'">{{ formatLatency(live.latency_ms) }}</span>
        <span v-if="live.loss_pct" class="num text-warn">{{ formatPercent(live.loss_pct) }}</span>
      </template>
    </div>
  </EdgeLabelRenderer>
</template>

<style scoped>
.m-cedge {
  position: absolute;
  pointer-events: all;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 1px 6px;
  border-radius: 4px;
  border: 1px solid var(--m-border);
  background: var(--m-surface);
  color: var(--m-text-2);
  font-size: 10.5px;
  line-height: 16px;
  white-space: nowrap;
  cursor: pointer;
}
.m-cedge--selected {
  border-color: var(--m-brand);
  color: var(--m-text);
}
.m-cedge--error {
  border-color: var(--m-danger);
}
.m-cedge__tag {
  padding: 0 3px;
  border-radius: 3px;
  background: var(--m-surface-3);
}
</style>
