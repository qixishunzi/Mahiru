<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MarkerType, VueFlow, useVueFlow, type Connection, type Edge, type NodeDragEvent } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import { MiniMap } from '@vue-flow/minimap'
import '@vue-flow/core/dist/style.css'
import '@vue-flow/core/dist/theme-default.css'
import '@vue-flow/controls/dist/style.css'
import '@vue-flow/minimap/dist/style.css'
import type { ChainGraph, Position } from '@/api/types'
import type { ChainStatusLive } from '@/api/chains'
import { canConnect, isValidFlowConnection } from '@/utils/chainGraph'
import { feedback } from '@/services/feedback'
import { useUiStore } from '@/stores/ui'
import { palettes } from '@/theme/palette'
import ChainCanvasNode from './ChainCanvasNode.vue'
import ChainCanvasEdge from './ChainCanvasEdge.vue'
import {
  PALETTE_MIME,
  decodePaletteItem,
  toFlowEdges,
  toFlowNodes,
  type ChainEdgeData,
  type IssueIndex,
  type PaletteItem,
} from './chainModel'

// The Vue Flow canvas. It renders the ChainGraph and reports intents
// (selection, moves, connections, drops); the page owns the graph.

const props = defineProps<{
  graph: ChainGraph
  selectedId: string | null
  issues: IssueIndex
  live: ChainStatusLive | null
  liveOn: boolean
  readonly: boolean
}>()

const emit = defineEmits<{
  select: [kind: 'node' | 'edge' | null, id: string | null]
  move: [positions: Record<string, Position>, final: boolean]
  connect: [from: string, to: string]
  drop: [item: PaletteItem, at: Position, targetId: string | null]
}>()

const { t } = useI18n()
const ui = useUiStore()
// SVG presentation attributes (background dots, minimap) cannot use CSS
// variables, so concrete palette colours are passed.
const pal = computed(() => palettes[ui.themeMode])
const flowId = `chain-${Math.random().toString(36).slice(2, 10)}`
const { screenToFlowCoordinate, fitView, onNodesInitialized } = useVueFlow(flowId)

const opts = computed(() => ({
  selectedId: props.selectedId,
  issues: props.issues,
  live: props.live,
  liveOn: props.liveOn,
  readonly: props.readonly,
}))

// While a node is dragged the element list is frozen so that unrelated
// updates (live status polling, selection) cannot snap it back.
const dragging = ref(false)
let frozen: ReturnType<typeof toFlowNodes> = []
const nodes = computed(() => (dragging.value ? frozen : toFlowNodes(props.graph, opts.value)))
const edges = computed<Edge<ChainEdgeData>[]>(() =>
  toFlowEdges(props.graph, opts.value).map((e) => ({
    ...e,
    markerEnd: {
      type: MarkerType.ArrowClosed,
      color: e.data?.selected ? pal.value.brand : pal.value.borderStrong,
      width: 18,
      height: 18,
    },
  })),
)

let fitted = false
onNodesInitialized(() => {
  if (!fitted) {
    fitted = true
    void fitView({ padding: 0.2, maxZoom: 1.1 })
  }
})

watch(
  () => props.graph.nodes.length,
  async (n, old) => {
    // first nodes after an empty canvas: bring them into view
    if (old === 0 && n > 0) {
      await nextTick()
      void fitView({ padding: 0.2, maxZoom: 1.1 })
    }
  },
)

function onDragStart() {
  frozen = nodes.value
  dragging.value = true
}

function onDragStop(e: NodeDragEvent) {
  const pos: Record<string, Position> = {}
  for (const n of e.nodes) pos[n.id] = { x: n.position.x, y: n.position.y }
  if (!Object.keys(pos).length) pos[e.node.id] = { x: e.node.position.x, y: e.node.position.y }
  dragging.value = false
  frozen = []
  emit('move', pos, true)
}

function onConnect(c: Connection) {
  if (props.readonly) return
  if (!canConnect(props.graph, c.source, c.target)) {
    feedback.warning(t('chain.editor.connectRejected'))
    return
  }
  emit('connect', c.source, c.target)
}

// Also applied by Vue Flow to the edges we pass in, which must stay valid.
const isValidConnection = (c: Connection) => isValidFlowConnection(props.graph, c as Connection & { id?: string })

const dragOver = ref(false)

function onDragOver(e: DragEvent) {
  if (props.readonly || !e.dataTransfer) return
  if (![...e.dataTransfer.types].includes(PALETTE_MIME)) return
  e.preventDefault()
  e.dataTransfer.dropEffect = 'copy'
  dragOver.value = true
}

function onDrop(e: DragEvent) {
  dragOver.value = false
  if (props.readonly || !e.dataTransfer) return
  const item = decodePaletteItem(e.dataTransfer.getData(PALETTE_MIME))
  if (!item) return
  e.preventDefault()
  const at = screenToFlowCoordinate({ x: e.clientX, y: e.clientY })
  const target = (e.target as HTMLElement | null)?.closest('.vue-flow__node')?.getAttribute('data-id') ?? null
  emit('drop', item, { x: at.x - 116, y: at.y - 40 }, target)
}

const wrapper = ref<HTMLElement | null>(null)

/** Flow coordinates of the visible centre (for tap-to-add on touch devices). */
function viewportCenter(): Position {
  const r = wrapper.value?.getBoundingClientRect()
  if (!r) return { x: 0, y: 0 }
  const p = screenToFlowCoordinate({ x: r.left + r.width / 2, y: r.top + r.height / 2 })
  return { x: p.x - 116, y: p.y - 40 }
}

defineExpose({
  fit: () => fitView({ padding: 0.2, maxZoom: 1.1, duration: 200 }),
  viewportCenter,
})
</script>

<template>
  <div
    ref="wrapper"
    class="m-canvas relative h-full w-full"
    :class="{ 'm-canvas--drop': dragOver }"
    @dragover="onDragOver"
    @dragleave="dragOver = false"
    @drop="onDrop"
  >
    <VueFlow
      :id="flowId"
      :nodes="nodes"
      :edges="edges"
      :nodes-draggable="!readonly"
      :nodes-connectable="!readonly"
      :elements-selectable="true"
      :delete-key-code="null"
      :is-valid-connection="isValidConnection"
      :min-zoom="0.2"
      :max-zoom="2"
      :snap-to-grid="true"
      :snap-grid="[10, 10]"
      :zoom-on-double-click="false"
      class="m-flow"
      @node-click="(e) => emit('select', 'node', e.node.id)"
      @edge-click="(e) => emit('select', 'edge', e.edge.id)"
      @pane-click="emit('select', null, null)"
      @node-drag-start="onDragStart"
      @node-drag-stop="onDragStop"
      @connect="onConnect"
    >
      <template #node-chain="np">
        <ChainCanvasNode :id="np.id" :data="np.data" />
      </template>
      <template #edge-chain="ep">
        <ChainCanvasEdge
          :id="ep.id"
          :source-x="ep.sourceX"
          :source-y="ep.sourceY"
          :target-x="ep.targetX"
          :target-y="ep.targetY"
          :source-position="ep.sourcePosition"
          :target-position="ep.targetPosition"
          :marker-end="ep.markerEnd"
          :data="ep.data"
          @select="(id: string) => emit('select', 'edge', id)"
        />
      </template>
      <Background :pattern-color="pal.borderStrong" :gap="20" :size="1" />
      <Controls position="bottom-left" :show-interactive="false" />
      <MiniMap
        position="bottom-right"
        pannable
        zoomable
        :node-color="pal.surface3"
        :node-stroke-color="pal.borderStrong"
        :mask-color="ui.isDark ? 'rgba(0, 0, 0, 0.45)' : 'rgba(120, 110, 90, 0.12)'"
        :width="160"
        :height="110"
      />
    </VueFlow>
    <div
      v-if="!graph.nodes.length"
      class="pointer-events-none absolute inset-0 flex items-center justify-center px-6 text-center text-[13px] text-ink-3"
    >
      {{ t('chain.editor.emptyCanvas') }}
    </div>
  </div>
</template>

<style scoped>
.m-canvas {
  background: var(--m-bg);
}
.m-canvas--drop {
  outline: 2px dashed var(--m-brand);
  outline-offset: -4px;
}
.m-flow :deep(.vue-flow__node-chain) {
  padding: 0;
  border: none;
  background: transparent;
  box-shadow: none;
}
.m-flow :deep(.vue-flow__node.selected),
.m-flow :deep(.vue-flow__node:focus) {
  outline: none;
  box-shadow: none;
}
.m-flow :deep(.vue-flow__edge.selected .vue-flow__edge-path) {
  stroke: var(--m-brand);
}
.m-flow :deep(.vue-flow__connection-path) {
  stroke: var(--m-brand);
  stroke-width: 1.5;
}
</style>
