<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NButton } from 'naive-ui'
import { LayoutGrid, Maximize } from '@lucide/vue'
import { MarkerType, VueFlow, useVueFlow, type Edge, type EdgeMouseEvent, type Node, type NodeMouseEvent } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import { MiniMap } from '@vue-flow/minimap'
import '@vue-flow/core/dist/style.css'
import '@vue-flow/core/dist/theme-default.css'
import '@vue-flow/controls/dist/style.css'
import '@vue-flow/minimap/dist/style.css'
import type { Position, TopologyEdge, TopologyNode } from '@/api/types'
import { dashboardApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import { useEventStream } from '@/composables/useEventStream'
import { resourceLink } from '@/router/links'
import { palettes } from '@/theme/palette'
import { useUiStore } from '@/stores/ui'
import { formatLatency } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import TopologyNodeCard from '@/components/ops/TopologyNodeCard.vue'
import { dashArray, edgeLine, edgeTarget, layoutTopology } from '@/components/ops/topology'
import { pct } from '@/components/ops/metrics'
import type { ServerMetricsEvent, ServerStatusEvent } from '@/api/ops'

const { t } = useI18n()
const router = useRouter()
const ui = useUiStore()
const FLOW_ID = 'global-topology'
const { fitView } = useVueFlow(FLOW_ID)

const state = useAsync((signal) => dashboardApi.topology(signal), { keepData: true })
usePolling(() => void state.reload(), 60000)

const topoNodes = ref<TopologyNode[]>([])
const topoEdges = ref<TopologyEdge[]>([])
const positions = ref<Map<string, Position>>(new Map())

watch(
  () => state.data.value,
  async (d) => {
    if (!d) return
    const nodes = d.nodes ?? []
    const edges = d.edges ?? []
    const known = new Set(topoNodes.value.map((n) => n.id))
    const changed = nodes.length !== known.size || nodes.some((n) => !known.has(n.id))
    topoNodes.value = nodes
    topoEdges.value = edges
    if (changed) {
      positions.value = layoutTopology(nodes, edges)
      await nextTick()
      void fitView({ padding: 0.2 })
    }
  },
)

// live status and utilisation for server nodes
useEventStream(['server.status', 'server.metrics'], (ev) => {
  const d = ev.data as unknown as { server_id?: string }
  if (!d?.server_id) return
  const i = topoNodes.value.findIndex((n) => n.id === d.server_id)
  if (i < 0) return
  const cur = topoNodes.value[i]!
  if (ev.topic === 'server.status') {
    topoNodes.value[i] = { ...cur, status: (ev.data as unknown as ServerStatusEvent).status }
  } else {
    const m = (ev.data as unknown as ServerMetricsEvent).metrics
    if (!m) return
    topoNodes.value[i] = {
      ...cur,
      status: 'online',
      cpu: typeof m.cpu === 'number' ? m.cpu : cur.cpu,
      mem_pct: pct(m.mem_used, m.mem_total) ?? cur.mem_pct,
      rx_rate: typeof m.net_rx_rate === 'number' ? m.net_rx_rate : cur.rx_rate,
      tx_rate: typeof m.net_tx_rate === 'number' ? m.net_tx_rate : cur.tx_rate,
    }
  }
})

const flowNodes = computed<Node<TopologyNode>[]>(() =>
  topoNodes.value.map((n) => ({
    id: n.id,
    type: 'topo',
    position: positions.value.get(n.id) ?? { x: 0, y: 0 },
    data: n,
    draggable: true,
    connectable: false,
  })),
)

const flowEdges = computed<Edge<TopologyEdge>[]>(() => {
  const p = palettes[ui.themeMode]
  const ids = new Set(topoNodes.value.map((n) => n.id))
  return topoEdges.value
    .filter((e) => ids.has(e.from) && ids.has(e.to))
    .map((e) => {
      if (e.kind === 'node') {
        // server → node: a quiet line from the server's bottom edge
        return {
          id: e.id,
          source: e.from,
          target: e.to,
          sourceHandle: 'nodes',
          type: 'smoothstep',
          style: { stroke: e.healthy ? p.borderStrong : p.danger, strokeWidth: 1.2 },
          data: e,
          selectable: false,
        }
      }
      const color = e.healthy ? p.success : p.danger
      return {
        id: e.id,
        source: e.from,
        target: e.to,
        type: 'smoothstep',
        label: e.latency_ms > 0 ? formatLatency(e.latency_ms) : undefined,
        labelStyle: { fill: p.text2, fontSize: '11px' },
        labelBgStyle: { fill: p.surface },
        labelBgPadding: [4, 2] as [number, number],
        style: { stroke: color, strokeWidth: 1.6, strokeDasharray: dashArray(edgeLine(e.kind)) },
        markerEnd: { type: MarkerType.ArrowClosed, color, width: 16, height: 16 },
        data: e,
        selectable: true,
      }
    })
})

function onNodeClick(e: NodeMouseEvent) {
  const n = e.node.data as TopologyNode | undefined
  if (n?.kind === 'server') void router.push({ name: 'servers', query: { server: n.id } })
  else if (n?.kind === 'node') void router.push(resourceLink('nodes', n.id))
}

function onEdgeClick(e: EdgeMouseEvent) {
  const d = e.edge.data as TopologyEdge | undefined
  const target = d ? edgeTarget(d) : null
  if (target) void router.push(resourceLink(target.resource, target.id))
}

async function relayout() {
  positions.value = layoutTopology(topoNodes.value, topoEdges.value)
  await nextTick()
  void fitView({ padding: 0.2 })
}

const empty = computed(() => !!state.data.value && topoNodes.value.length === 0)
const legend = computed(() => {
  const p = palettes[ui.themeMode]
  return {
    lines: [
      { key: 'chain', label: t('topo.legendChain'), dash: dashArray('solid') },
      { key: 'landing', label: t('topo.legendLanding'), dash: dashArray('dashed') },
      { key: 'private', label: t('topo.legendPrivate'), dash: dashArray('dotted') },
    ],
    health: [
      { key: 'ok', label: t('topo.healthyEdge'), color: p.success },
      { key: 'bad', label: t('topo.unhealthyEdge'), color: p.danger },
    ],
  }
})
const miniColor = (n: Node<TopologyNode>) => {
  const p = palettes[ui.themeMode]
  if (n.data?.kind === 'chain_entry') return p.brand
  if (n.data?.kind === 'external' || n.data?.kind === 'node') return p.text3
  return n.data?.status === 'online' ? p.success : n.data?.status === 'offline' ? p.danger : p.borderStrong
}
</script>

<template>
  <div class="flex flex-col">
    <PageHeader :title="t('nav.items.topology')">
      <NButton size="small" secondary :disabled="!topoNodes.length" @click="relayout">
        <template #icon><LayoutGrid :size="14" /></template>
        {{ t('topo.relayout') }}
      </NButton>
      <NButton size="small" secondary :disabled="!topoNodes.length" @click="fitView({ padding: 0.2 })">
        <template #icon><Maximize :size="14" /></template>
        {{ t('topo.fit') }}
      </NButton>
    </PageHeader>

    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.data.value ? null : state.error.value"
      :empty="empty"
      :empty-title="t('topo.empty')"
      :empty-hint="t('topo.emptyHint')"
      path="/api/v1/admin/dashboard/topology"
      @retry="state.run"
    >
      <div class="m-panel relative overflow-hidden" style="height: calc(100vh - 290px); min-height: 420px">
        <VueFlow
          :id="FLOW_ID"
          :nodes="flowNodes"
          :edges="flowEdges"
          :nodes-connectable="false"
          :edges-updatable="false"
          :min-zoom="0.2"
          :max-zoom="2"
          fit-view-on-init
          @node-click="onNodeClick"
          @edge-click="onEdgeClick"
        >
          <template #node-topo="nodeProps">
            <TopologyNodeCard :data="nodeProps.data" :title="t('topo.openServer')" />
          </template>
          <Background :gap="22" :size="1" pattern-color="var(--m-border)" />
          <Controls :show-interactive="false" position="bottom-left" />
          <MiniMap pannable zoomable :node-color="miniColor" mask-color="rgba(120, 110, 90, 0.12)" class="hidden md:block" />
        </VueFlow>
        <div class="pointer-events-none absolute left-3 top-3 hidden flex-col gap-1.5 rounded-md border border-line bg-surface/95 px-3 py-2 text-[11.5px] text-ink-2 md:flex">
          <div class="num text-ink-3">{{ t('topo.stats', { nodes: topoNodes.length, edges: flowEdges.length }) }}</div>
          <div class="flex items-center gap-2">
            <svg width="26" height="6" aria-hidden="true"><line x1="0" y1="3" x2="26" y2="3" stroke="var(--m-border-strong)" stroke-width="1.4" /></svg>
            {{ t('topo.legendNode') }}
          </div>
          <div v-for="l in legend.lines" :key="l.key" class="flex items-center gap-2">
            <svg width="26" height="6" aria-hidden="true">
              <line x1="0" y1="3" x2="26" y2="3" stroke="var(--m-text-2)" stroke-width="1.6" :stroke-dasharray="l.dash" />
            </svg>
            {{ l.label }}
          </div>
          <div class="flex items-center gap-3">
            <span v-for="h in legend.health" :key="h.key" class="flex items-center gap-1.5">
              <span class="h-0.5 w-4 rounded" :style="{ background: h.color }" />
              {{ h.label }}
            </span>
          </div>
        </div>
      </div>
    </AsyncState>
  </div>
</template>
