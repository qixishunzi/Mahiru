<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Handle, Position } from '@vue-flow/core'
import type { TopologyNode } from '@/api/types'
import { formatLatency, formatPercent, formatRate } from '@/utils/format'
import { protocolName } from '@/components/network/display'
import { enumLabel } from '@/utils/labels'
import { toneColor, toneOf } from '@/utils/status'

const props = defineProps<{ data: TopologyNode }>()
const { t } = useI18n()

const kindLabel = computed(() => {
  switch (props.data.kind) {
    case 'external':
      return t('topo.legendExternal')
    case 'chain_entry':
      return t('topo.legendEntry')
    default:
      return t('topo.legendServer')
  }
})
const dot = computed(() => toneColor(toneOf(props.data.status)))
const isServer = computed(() => props.data.kind === 'server')
const bar = (v: number | null | undefined) => `${Math.max(0, Math.min(100, v ?? 0))}%`
</script>

<template>
  <!-- a node: one line under its server -->
  <div v-if="data.kind === 'node'" class="m-topo-leaf">
    <Handle type="target" :position="Position.Left" :connectable="false" />
    <span class="h-2 w-2 flex-none rounded-full" :style="{ background: dot }" :title="enumLabel(data.status)" />
    <span class="min-w-0 flex-1 truncate text-[12px] text-ink" :title="data.name">{{ data.name }}</span>
    <span v-if="data.protocol" class="flex-none text-[10.5px] text-ink-3">{{ protocolName(data.protocol) }}</span>
    <span v-if="data.latency_ms" class="num flex-none text-[10.5px] text-ink-3">{{ formatLatency(data.latency_ms) }}</span>
  </div>
  <div v-else class="m-topo-node" :class="`m-topo-node--${data.kind}`">
    <Handle type="target" :position="Position.Left" :connectable="false" />
    <div class="flex items-center gap-1.5">
      <span class="h-2 w-2 flex-none rounded-full" :style="{ background: dot }" :title="enumLabel(data.status)" />
      <span class="truncate text-[12.5px] font-semibold text-ink" :title="data.name">{{ data.name || data.id }}</span>
    </div>
    <div class="mt-0.5 flex items-center gap-1.5 text-[11px] text-ink-3">
      <span>{{ kindLabel }}</span>
      <span v-if="data.region">· {{ data.region }}</span>
    </div>
    <template v-if="isServer">
      <div class="mt-2 grid grid-cols-[30px_1fr_38px] items-center gap-x-1.5 gap-y-1 text-[10.5px] text-ink-3">
        <span>{{ t('topo.cpu') }}</span>
        <span class="h-1 overflow-hidden rounded-full bg-surface-3"
          ><span class="block h-full rounded-full bg-brand" :style="{ width: bar(data.cpu) }"
        /></span>
        <span class="num text-right">{{ formatPercent(data.cpu) }}</span>
        <span>{{ t('topo.mem') }}</span>
        <span class="h-1 overflow-hidden rounded-full bg-surface-3"
          ><span class="block h-full rounded-full bg-brand" :style="{ width: bar(data.mem_pct) }"
        /></span>
        <span class="num text-right">{{ formatPercent(data.mem_pct) }}</span>
      </div>
      <div class="num mt-1.5 flex justify-between text-[10.5px] text-ink-2">
        <span>↓ {{ formatRate(data.rx_rate, 1) }}</span>
        <span>↑ {{ formatRate(data.tx_rate, 1) }}</span>
      </div>
    </template>
    <Handle type="source" :position="Position.Right" :connectable="false" />
    <!-- the server's nodes hang from its bottom edge -->
    <Handle v-if="isServer" id="nodes" type="source" :position="Position.Bottom" :connectable="false" class="m-topo-nodes-handle" />
  </div>
</template>

<style scoped>
.m-topo-node {
  width: 190px;
  padding: 9px 11px;
  border-radius: 8px;
  border: 1px solid var(--m-border-strong);
  background: var(--m-surface);
  color: var(--m-text);
  cursor: pointer;
}
.m-topo-leaf {
  width: 220px;
  height: 38px;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--m-border);
  background: var(--m-surface);
  color: var(--m-text);
  cursor: pointer;
}
.m-topo-nodes-handle {
  left: 14px !important;
}
.m-topo-node--external {
  border-style: dashed;
  background: var(--m-surface-2);
}
.m-topo-node--chain_entry {
  border-color: var(--m-brand);
  background: var(--m-brand-softer);
}
.m-topo-node :deep(.vue-flow__handle) {
  width: 6px;
  height: 6px;
  min-width: 0;
  min-height: 0;
  background: var(--m-border-strong);
  border: none;
}
</style>
