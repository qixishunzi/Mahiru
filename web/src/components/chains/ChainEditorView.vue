<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRoute } from 'vue-router'
import { NAlert, NButton, NButtonGroup, NDropdown, NModal, NTooltip, type DropdownOption } from 'naive-ui'
import {
  ArrowLeft,
  CircleAlert,
  CircleCheck,
  Download,
  Ellipsis,
  Eye,
  History,
  LayoutGrid,
  ListTree,
  Maximize,
  PanelLeft,
  Radio,
  Redo2,
  Rocket,
  Save,
  ShieldCheck,
  Undo2,
  Upload,
  Workflow,
} from '@lucide/vue'
import type { ChainEdge, ChainGraph, ChainNode, ChainNodeKind, ChainOptions, Position } from '@/api/types'
import { autoLayout as layoutGraph, removeNode, LAYER_GAP_X } from '@/utils/chainGraph'
import { useAuthStore } from '@/stores/auth'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { useQueryParam } from '@/composables/useQueryParam'
import { confirmDialog, feedback } from '@/services/feedback'
import { downloadText } from '@/utils/browser'
import { formatDateTime } from '@/utils/format'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import ChainCanvas from './ChainCanvas.vue'
import ChainFormView from './ChainFormView.vue'
import ChainPalette from './ChainPalette.vue'
import ChainNodeInspector from './ChainNodeInspector.vue'
import ChainEdgeInspector from './ChainEdgeInspector.vue'
import ChainOptionsInspector from './ChainOptionsInspector.vue'
import ChainIssueList from './ChainIssueList.vue'
import ChainDeploymentCard from './ChainDeploymentCard.vue'
import ChainVersionsDrawer from './ChainVersionsDrawer.vue'
import ChainPreviewModal from './ChainPreviewModal.vue'
import ChainImportModal from './ChainImportModal.vue'
import { useChainEditor } from './useChainEditor'
import {
  applyDrop,
  applyPositions,
  connect,
  exportGraph,
  liveByEdge,
  liveByNode,
  removeEdge,
  setNodeKind,
  updateEdge,
  updateNode,
  type ChainMetaForm,
  type PaletteItem,
} from './chainModel'
import AppDialog from '@/components/common/AppDialog.vue'

const props = defineProps<{ chainId: string }>()
const { t } = useI18n()
const route = useRoute()
const auth = useAuthStore()
const { isMobile, isTablet } = useBreakpoint()

const ed = useChainEditor(() => props.chainId)
const { graph, chain } = ed

const modePref = useQueryParam('mode', 'canvas')
const mode = computed(() => (isMobile.value ? 'form' : modePref.value === 'form' ? 'form' : 'canvas'))
const canWrite = computed(() => auth.can('chains:write'))
const readonly = computed(() => !canWrite.value || ed.deployActive.value)

const selection = ref<{ kind: 'node' | 'edge'; id: string } | null>(null)
const selectedId = computed(() => selection.value?.id ?? null)
const selectedNode = computed<ChainNode | undefined>(() =>
  selection.value?.kind === 'node' ? graph.value.nodes.find((n) => n.id === selection.value!.id) : undefined,
)
const selectedEdge = computed<ChainEdge | undefined>(() =>
  selection.value?.kind === 'edge' ? graph.value.edges.find((e) => e.id === selection.value!.id) : undefined,
)

watch(graph, (g) => {
  // drop a selection whose element disappeared (undo, delete, import)
  const s = selection.value
  if (!s) return
  const exists = s.kind === 'node' ? g.nodes.some((n) => n.id === s.id) : g.edges.some((e) => e.id === s.id)
  if (!exists) selection.value = null
})

const canvas = ref<InstanceType<typeof ChainCanvas> | null>(null)
const paletteDrawer = ref(false)
const versionsShow = ref(route.query.panel === 'versions')
const previewShow = ref(false)
const importShow = ref(false)
const deployShow = ref(false)
const issuesOpen = ref(true)

const liveNodes = computed(() => liveByNode(ed.status.value))
const liveEdges = computed(() => liveByEdge(ed.status.value))
const errorCount = computed(() => ed.issues.value.filter((i) => i.level === 'error').length)
const warningCount = computed(() => ed.issues.value.length - errorCount.value)

onMounted(() => void ed.load())

// --- edits ------------------------------------------------------------------

function select(kind: 'node' | 'edge' | null, id: string | null) {
  selection.value = kind && id ? { kind, id } : null
}

function onMove(positions: Record<string, Position>) {
  const ids = Object.keys(positions).sort().join(',')
  ed.commit(applyPositions(graph.value, positions), `move:${ids}`)
}

function onConnect(from: string, to: string) {
  const r = connect(graph.value, from, to)
  if (!r.edgeId) {
    feedback.warning(t('chain.editor.connectRejected'))
    return
  }
  ed.commit(r.graph)
  select('edge', r.edgeId)
}

function applyItem(item: PaletteItem, at: Position, targetId: string | null) {
  if (readonly.value) return
  const r = applyDrop(graph.value, item, at, targetId)
  if (r.error) {
    feedback.warning(t(`chain.drop.${r.error}`))
    if (r.selectId) select('node', r.selectId)
    return
  }
  ed.commit(r.graph)
  if (r.selectId) select('node', r.selectId)
}

/** Tap on a palette item: join the selected layer when compatible, otherwise create one. */
function onPick(item: PaletteItem) {
  const target = selectedNode.value
  const compatible =
    !!target &&
    item.type !== 'layer' &&
    (((item.type === 'server' || item.type === 'server_group') && target.kind !== 'exit') ||
      (item.type !== 'server' && item.type !== 'server_group' && target.kind === 'exit'))
  if (compatible && target) {
    applyItem(item, target.position, target.id)
  } else {
    const maxX = Math.max(-LAYER_GAP_X, ...graph.value.nodes.map((n) => n.position.x))
    const at = mode.value === 'canvas' && canvas.value ? canvas.value.viewportCenter() : { x: maxX + LAYER_GAP_X, y: 0 }
    applyItem(item, at, null)
  }
  paletteDrawer.value = false
}

function onNodeUpdate(patch: Partial<ChainNode>, coalesce?: string) {
  if (!selectedNode.value) return
  ed.commit(updateNode(graph.value, selectedNode.value.id, patch), coalesce)
}

function onNodeKind(kind: ChainNodeKind) {
  if (!selectedNode.value) return
  ed.commit(setNodeKind(graph.value, selectedNode.value.id, kind))
}

function onEdgeUpdate(patch: Partial<ChainEdge>, coalesce?: string) {
  if (!selectedEdge.value) return
  ed.commit(updateEdge(graph.value, selectedEdge.value.id, patch), coalesce)
}

function onOptions(patch: Partial<ChainOptions>, coalesce?: string) {
  ed.commit({ ...graph.value, options: { ...graph.value.options, ...patch } }, coalesce)
}

function onMeta(patch: Partial<ChainMetaForm>) {
  ed.meta.value = { ...ed.meta.value, ...patch }
}

function deleteSelection() {
  const s = selection.value
  if (!s || readonly.value) return
  ed.commit(s.kind === 'node' ? removeNode(graph.value, s.id) : removeEdge(graph.value, s.id))
  selection.value = null
}

function onFormUpdate(g: ChainGraph) {
  ed.commit(g)
}

function autoLayout() {
  ed.commit(layoutGraph(graph.value))
  setTimeout(() => void canvas.value?.fit(), 50)
}

function onIssueSelect(i: { node_id?: string; edge_id?: string }) {
  if (i.edge_id) select('edge', i.edge_id)
  else if (i.node_id) select('node', i.node_id)
}

// --- actions ----------------------------------------------------------------

async function onDeploy() {
  const dep = await ed.deploy()
  if (dep) deployShow.value = true
}

function exportJson() {
  const name = (chain.value?.name || 'chain').replace(/[^\w.-]+/g, '-').slice(0, 60)
  downloadText(`${name}-v${chain.value?.version ?? 0}.json`, exportGraph(graph.value), 'application/json;charset=utf-8')
}

function onImport(g: ChainGraph) {
  ed.commit(g)
  selection.value = null
  feedback.success(t('chain.io.imported'))
  setTimeout(() => void canvas.value?.fit(), 50)
}

function onLoadVersion(g: ChainGraph, v: number) {
  ed.commit(g)
  versionsShow.value = false
  feedback.info(t('chain.versions.loaded', { v }))
}

async function onRestoreVersion(v: number) {
  const ok = await ed.restoreVersion(v)
  if (ok) versionsShow.value = false
}

const moreOptions = computed<DropdownOption[]>(() => [
  { key: 'versions', label: t('chain.editor.versions'), icon: () => h(History, { size: 15 }) },
  { key: 'preview', label: t('chain.editor.preview'), icon: () => h(Eye, { size: 15 }) },
  { key: 'deployment', label: t('chain.deploy.title'), icon: () => h(Rocket, { size: 15 }), disabled: !ed.deployment.value },
  { type: 'divider', key: 'd1' },
  { key: 'import', label: t('chain.editor.importJson'), icon: () => h(Upload, { size: 15 }), disabled: readonly.value },
  { key: 'export', label: t('chain.editor.exportJson'), icon: () => h(Download, { size: 15 }) },
])

function onMore(key: string) {
  if (key === 'versions') versionsShow.value = true
  else if (key === 'preview') previewShow.value = true
  else if (key === 'deployment') deployShow.value = true
  else if (key === 'import') importShow.value = true
  else if (key === 'export') exportJson()
}

// --- keyboard & leave guards ------------------------------------------------

function isTyping(el: EventTarget | null): boolean {
  const e = el as HTMLElement | null
  if (!e) return false
  const tag = e.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.isContentEditable
}

const overlayOpen = computed(
  () => versionsShow.value || previewShow.value || importShow.value || deployShow.value || paletteDrawer.value,
)

function onKey(e: KeyboardEvent) {
  const mod = e.ctrlKey || e.metaKey
  const key = e.key.toLowerCase()
  if (mod && key === 's') {
    e.preventDefault()
    if (!readonly.value) void ed.save()
    return
  }
  if (isTyping(e.target) || overlayOpen.value) return
  if ((e.target as HTMLElement | null)?.closest?.('.n-modal-container, .n-drawer-container, .n-dialog')) return
  if (mod && key === 'z' && !e.shiftKey) {
    e.preventDefault()
    if (!readonly.value) ed.undo()
  } else if (mod && ((key === 'z' && e.shiftKey) || key === 'y')) {
    e.preventDefault()
    if (!readonly.value) ed.redo()
  } else if ((e.key === 'Delete' || e.key === 'Backspace') && selection.value) {
    e.preventDefault()
    deleteSelection()
  } else if (e.key === 'Escape') {
    selection.value = null
  }
}

function onBeforeUnload(e: BeforeUnloadEvent) {
  if (ed.dirty.value) e.preventDefault()
}

onMounted(() => {
  window.addEventListener('keydown', onKey)
  window.addEventListener('beforeunload', onBeforeUnload)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('beforeunload', onBeforeUnload)
})

onBeforeRouteLeave(async () => {
  if (!ed.dirty.value) return true
  return confirmDialog({ content: t('chain.editor.leaveConfirm') })
})

const draftTime = computed(() => (ed.draft.value ? formatDateTime(ed.draft.value.saved_at) : ''))
const draftStale = computed(() => !!ed.draft.value && !!chain.value && ed.draft.value.version !== chain.value.version)
const showPalette = computed(() => mode.value === 'canvas' && !isTablet.value)
</script>

<template>
  <div class="flex flex-col" :class="isMobile ? '' : 'h-[calc(100vh-112px)] min-h-[600px]'">
    <AsyncState
      v-if="!chain"
      :loading="ed.loading.value"
      :error="ed.loadError.value"
      :path="`/api/v1/admin/forward-chains/${chainId}`"
      @retry="ed.load"
    />
    <template v-else>
      <!-- header -->
      <div class="mb-3 flex flex-wrap items-center gap-x-3 gap-y-2">
        <RouterLink :to="{ name: 'forward-chains' }" class="flex h-8 w-8 items-center justify-center rounded-md text-ink-3 hover:bg-surface-2 hover:text-ink" :aria-label="t('common.back')">
          <ArrowLeft :size="17" />
        </RouterLink>
        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-2">
            <h1 class="m-0 truncate text-[19px] font-semibold tracking-tight">{{ ed.meta.value.name || chain.name }}</h1>
            <StatusTag :value="chain.status" />
            <span v-if="ed.dirty.value" class="inline-flex items-center gap-1 text-[12px] text-warn">
              <span class="h-1.5 w-1.5 rounded-full bg-warn" />{{ t('chain.editor.unsaved') }}
            </span>
          </div>
          <div class="num mt-0.5 flex flex-wrap gap-x-3 text-[12px] text-ink-3">
            <span>{{ t('chain.editor.versionInfo', { v: chain.version }) }}</span>
            <span>{{ chain.deployed_version ? t('chain.editor.deployedInfo', { v: chain.deployed_version }) : t('chain.list.notDeployed') }}</span>
            <span>{{ t('chain.editor.layers', { n: graph.nodes.length }) }} · {{ t('chain.editor.links', { n: graph.edges.length }) }}</span>
          </div>
        </div>

        <div class="ml-auto flex flex-wrap items-center gap-1.5">
          <NButtonGroup v-if="!isMobile" size="small">
            <NButton :type="mode === 'canvas' ? 'primary' : 'default'" :secondary="mode !== 'canvas'" @click="modePref = 'canvas'">
              <template #icon><Workflow :size="14" /></template>
              {{ t('chain.editor.canvas') }}
            </NButton>
            <NButton :type="mode === 'form' ? 'primary' : 'default'" :secondary="mode !== 'form'" @click="modePref = 'form'">
              <template #icon><ListTree :size="14" /></template>
              {{ t('chain.editor.form') }}
            </NButton>
          </NButtonGroup>
          <NButtonGroup size="small">
            <NTooltip>
              <template #trigger>
                <NButton secondary :disabled="readonly || !ed.canUndo.value" :aria-label="t('chain.editor.undo')" @click="ed.undo()">
                  <template #icon><Undo2 :size="15" /></template>
                </NButton>
              </template>
              {{ t('chain.editor.undo') }} · Ctrl+Z
            </NTooltip>
            <NTooltip>
              <template #trigger>
                <NButton secondary :disabled="readonly || !ed.canRedo.value" :aria-label="t('chain.editor.redo')" @click="ed.redo()">
                  <template #icon><Redo2 :size="15" /></template>
                </NButton>
              </template>
              {{ t('chain.editor.redo') }} · Ctrl+Shift+Z
            </NTooltip>
          </NButtonGroup>
          <NButtonGroup v-if="mode === 'canvas'" size="small">
            <NTooltip>
              <template #trigger>
                <NButton secondary :disabled="readonly || !graph.nodes.length" :aria-label="t('chain.editor.autoLayout')" @click="autoLayout">
                  <template #icon><LayoutGrid :size="15" /></template>
                </NButton>
              </template>
              {{ t('chain.editor.autoLayout') }}
            </NTooltip>
            <NTooltip>
              <template #trigger>
                <NButton secondary :aria-label="t('chain.editor.fitView')" @click="canvas?.fit()">
                  <template #icon><Maximize :size="15" /></template>
                </NButton>
              </template>
              {{ t('chain.editor.fitView') }}
            </NTooltip>
            <NTooltip v-if="isTablet">
              <template #trigger>
                <NButton secondary :aria-label="t('chain.palette.title')" @click="paletteDrawer = true">
                  <template #icon><PanelLeft :size="15" /></template>
                </NButton>
              </template>
              {{ t('chain.palette.title') }}
            </NTooltip>
          </NButtonGroup>
          <NButton size="small" :secondary="!ed.liveOn.value" :type="ed.liveOn.value ? 'primary' : 'default'" @click="ed.liveOn.value = !ed.liveOn.value">
            <template #icon><Radio :size="14" /></template>
            {{ t('chain.editor.live') }}
          </NButton>
          <NButton size="small" secondary :loading="ed.validating.value" @click="ed.validate()">
            <template #icon><ShieldCheck :size="14" /></template>
            {{ t('chain.editor.validate') }}
          </NButton>
          <NButton v-if="canWrite" size="small" secondary :loading="ed.saving.value" :disabled="readonly || !ed.dirty.value" @click="ed.save()">
            <template #icon><Save :size="14" /></template>
            {{ t('chain.editor.save') }}
          </NButton>
          <NButton
            v-if="canWrite"
            size="small"
            type="primary"
            :loading="ed.deploying.value"
            :disabled="readonly || ed.dirty.value || errorCount > 0"
            @click="onDeploy"
          >
            <template #icon><Rocket :size="14" /></template>
            {{ t('chain.editor.deploy') }}
          </NButton>
          <NDropdown trigger="click" :options="moreOptions" placement="bottom-end" @select="onMore">
            <NButton size="small" secondary :aria-label="t('common.more')">
              <template #icon><Ellipsis :size="15" /></template>
            </NButton>
          </NDropdown>
        </div>
      </div>

      <NAlert v-if="ed.draft.value" type="info" :show-icon="false" class="mb-3">
        <div class="flex flex-wrap items-center gap-3">
          <span class="text-[13px]">
            {{ draftStale ? t('chain.draft.foundStale', { v: ed.draft.value.version, time: draftTime }) : t('chain.draft.found', { time: draftTime }) }}
          </span>
          <span class="ml-auto flex gap-2">
            <NButton size="tiny" type="primary" :disabled="readonly" @click="ed.restoreDraft()">{{ t('chain.draft.restore') }}</NButton>
            <NButton size="tiny" secondary @click="ed.discardDraft()">{{ t('chain.draft.discard') }}</NButton>
          </span>
        </div>
      </NAlert>
      <NAlert v-if="!canWrite" type="default" :show-icon="false" class="mb-3 text-[13px]">{{ t('chain.editor.readOnly') }}</NAlert>
      <NAlert v-else-if="ed.deployActive.value" type="warning" :show-icon="false" class="mb-3">
        <div class="flex items-center gap-3 text-[13px]">
          <span>{{ t('chain.editor.deploying') }}</span>
          <NButton size="tiny" secondary class="ml-auto" @click="deployShow = true">{{ t('chain.deploy.title') }}</NButton>
        </div>
      </NAlert>
      <div v-if="isMobile" class="mb-3 text-[12px] text-ink-3">{{ t('chain.editor.phoneHint') }}</div>

      <!-- workspace -->
      <div
        class="m-panel grid min-h-0 flex-1 overflow-hidden"
        :class="
          isMobile
            ? 'grid-cols-1'
            : showPalette
              ? 'grid-cols-[236px_minmax(0,1fr)_340px]'
              : 'grid-cols-[minmax(0,1fr)_320px]'
        "
      >
        <aside v-if="showPalette" class="min-h-0 border-r border-line bg-surface">
          <ChainPalette :readonly="readonly" @pick="onPick" />
        </aside>

        <main class="relative min-h-0 bg-bg" :class="isMobile ? 'min-h-[360px]' : ''">
          <ChainCanvas
            v-if="mode === 'canvas'"
            ref="canvas"
            :graph="graph"
            :selected-id="selectedId"
            :issues="ed.issueIndex.value"
            :live="ed.status.value"
            :live-on="ed.liveOn.value"
            :readonly="readonly"
            @select="select"
            @move="onMove"
            @connect="onConnect"
            @drop="applyItem"
          />
          <ChainFormView
            v-else
            :graph="graph"
            :selected-id="selectedId"
            :issues="ed.issueIndex.value"
            :readonly="readonly"
            @select="select"
            @update="onFormUpdate"
          />
        </main>

        <aside class="min-h-0 overflow-y-auto bg-surface" :class="isMobile ? 'border-t border-line' : 'border-l border-line'">
          <!-- issues -->
          <section class="border-b border-line px-4 py-3">
            <button type="button" class="flex w-full items-center gap-2 text-left" @click="issuesOpen = !issuesOpen">
              <CircleCheck v-if="!ed.issues.value.length" :size="15" class="text-ok" />
              <CircleAlert v-else :size="15" :class="errorCount ? 'text-bad' : 'text-warn'" />
              <span class="text-[13px] font-medium">{{ t('chain.issues.title') }}</span>
              <span class="ml-auto text-[12px] text-ink-3">
                {{ ed.issues.value.length ? t('chain.issues.count', { errors: errorCount, warnings: warningCount }) : t('chain.issues.none') }}
              </span>
            </button>
            <div v-if="issuesOpen && ed.issues.value.length" class="mt-2">
              <p v-if="ed.serverStale.value" class="m-0 mb-1.5 text-[11.5px] text-warn">{{ t('chain.issues.stale') }}</p>
              <ChainIssueList :issues="ed.issues.value" clickable @select="onIssueSelect" />
            </div>
          </section>

          <section v-if="ed.deployment.value" class="border-b border-line px-4 py-3">
            <button type="button" class="flex w-full items-center gap-2 text-left" @click="deployShow = true">
              <Rocket :size="14" class="text-ink-3" />
              <span class="text-[13px] font-medium">{{ t('chain.deploy.title') }}</span>
              <span class="ml-auto"><StatusTag :value="ed.deployment.value.status" /></span>
            </button>
          </section>

          <section class="px-4 py-3">
            <ChainNodeInspector
              v-if="selectedNode"
              :key="`n-${selectedNode.id}`"
              :node="selectedNode"
              :issues="ed.issueIndex.value.byNode[selectedNode.id] ?? []"
              :live="liveNodes[selectedNode.id] ?? []"
              :live-on="ed.liveOn.value"
              :readonly="readonly"
              @update="onNodeUpdate"
              @kind="onNodeKind"
              @remove="deleteSelection"
            />
            <ChainEdgeInspector
              v-else-if="selectedEdge"
              :key="`e-${selectedEdge.id}`"
              :edge="selectedEdge"
              :from="graph.nodes.find((n) => n.id === selectedEdge!.from)"
              :to="graph.nodes.find((n) => n.id === selectedEdge!.to)"
              :issues="ed.issueIndex.value.byEdge[selectedEdge.id] ?? []"
              :live="liveEdges[selectedEdge.id] ?? null"
              :live-on="ed.liveOn.value"
              :readonly="readonly"
              @update="onEdgeUpdate"
              @remove="deleteSelection"
            />
            <ChainOptionsInspector v-else :options="graph.options" :meta="ed.meta.value" :readonly="readonly" @options="onOptions" @meta="onMeta" />
          </section>
          <p v-if="mode === 'canvas'" class="m-0 px-4 pb-4 text-[11px] text-ink-3">{{ t('chain.editor.shortcuts') }}</p>
        </aside>
      </div>
    </template>

    <AppDialog v-model:show="paletteDrawer" :width="280" :title="t('chain.palette.title')">
        <ChainPalette :readonly="readonly" @pick="onPick" />
      </AppDialog>

    <ChainVersionsDrawer
      v-if="chain"
      v-model:show="versionsShow"
      :chain-id="chain.id"
      :current-version="chain.version"
      :readonly="readonly"
      @load="onLoadVersion"
      @restore="onRestoreVersion"
    />
    <ChainPreviewModal v-if="chain" v-model:show="previewShow" :chain-id="chain.id" />
    <ChainImportModal v-model:show="importShow" @apply="onImport" />
    <NModal
      v-model:show="deployShow"
      preset="card"
      :title="t('chain.deploy.title')"
      style="width: min(560px, calc(100vw - 32px))"
    >
      <ChainDeploymentCard :deployment="ed.deployment.value" />
    </NModal>
  </div>
</template>
