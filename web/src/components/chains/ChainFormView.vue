<script setup lang="ts">
import { computed, h, ref, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDropdown, NSelect, type DropdownOption } from 'naive-ui'
import { ArrowRight, CircleAlert, Layers, LogIn, LogOut, Plus, Repeat, Server, Trash2 } from '@lucide/vue'
import type { ChainGraph, ChainNode, ChainNodeKind } from '@/api/types'
import { addNodeToStage, canConnect, formToGraph, graphToForm, LAYER_GAP_X, NODE_GAP_Y, type ChainFormModel } from '@/utils/chainGraph'
import { enumLabel } from '@/utils/labels'
import RefLink from '@/components/common/RefLink.vue'
import { connect, removeEdge, type IssueIndex } from './chainModel'

// Classic form view over the same ChainGraph: stages (columns of the
// longest-path layering) and an explicit list of links.

const props = defineProps<{
  graph: ChainGraph
  selectedId: string | null
  issues: IssueIndex
  readonly: boolean
}>()
const emit = defineEmits<{
  select: [kind: 'node' | 'edge' | null, id: string | null]
  update: [graph: ChainGraph]
}>()
const { t } = useI18n()

const form = computed<ChainFormModel>(() => graphToForm(props.graph))
const byId = computed(() => new Map(props.graph.nodes.map((n) => [n.id, n])))

function nodeName(n: ChainNode | undefined): string {
  if (!n) return '—'
  return n.label || `${enumLabel(n.kind)} · ${n.id}`
}

/** Places nodes that came out of the form without a position next to their stage. */
function placeNew(before: ChainGraph, after: ChainGraph): ChainGraph {
  const known = new Set(before.nodes.map((n) => n.id))
  const stages = graphToForm(after).stages
  const nodes = after.nodes.map((n) => {
    if (known.has(n.id) || (n.position.x !== 0 || n.position.y !== 0)) return n
    const si = stages.findIndex((s) => s.nodes.some((x) => x.id === n.id))
    const peers = (stages[si]?.nodes ?? []).filter((x) => x.id !== n.id && known.has(x.id))
    const x = peers.length ? Math.round(peers.reduce((a, p) => a + p.position.x, 0) / peers.length) : Math.max(0, si) * LAYER_GAP_X
    const y = peers.length ? Math.max(...peers.map((p) => p.position.y)) + NODE_GAP_Y : 0
    return { ...n, position: { x, y } }
  })
  return { ...after, nodes }
}

function addToStage(index: number, kind: ChainNodeKind) {
  const before = props.graph
  const next = formToGraph(addNodeToStage(form.value, index, kind))
  const placed = placeNew(before, next)
  emit('update', placed)
  const added = placed.nodes.find((n) => !before.nodes.some((b) => b.id === n.id))
  if (added) emit('select', 'node', added.id)
}

function addStage() {
  const stages = form.value.stages.map((s) => ({ ...s, nodes: [...s.nodes] }))
  const last = stages[stages.length - 1]
  const exitsLast = !!last && last.nodes.length > 0 && last.nodes.every((n) => n.kind === 'exit')
  const at = exitsLast ? stages.length - 1 : stages.length
  stages.splice(at, 0, { index: at, nodes: [] })
  const kind: ChainNodeKind = at === 0 ? 'entry' : 'relay'
  const before = props.graph
  const next = formToGraph(addNodeToStage({ ...form.value, stages: stages.map((s, i) => ({ ...s, index: i })) }, at, kind))
  const placed = placeNew(before, next)
  emit('update', placed)
  const added = placed.nodes.find((n) => !before.nodes.some((b) => b.id === n.id))
  if (added) emit('select', 'node', added.id)
}

const KIND_ICON: Record<ChainNodeKind, Component> = {
  entry: LogIn,
  relay: Repeat,
  exit: LogOut,
}

function kindsFor(index: number): DropdownOption[] {
  const last = form.value.stages.length - 1
  const kinds: ChainNodeKind[] = index === 0 ? ['entry', 'relay'] : index === last ? ['exit', 'relay'] : ['relay', 'exit']
  return kinds.map((k) => ({ key: k, label: enumLabel(k), icon: () => h(KIND_ICON[k], { size: 15 }) }))
}

const linkFrom = ref<string | null>(null)
const linkTo = ref<string | null>(null)
const nodeOptions = computed(() => props.graph.nodes.map((n) => ({ label: nodeName(n), value: n.id })))
const fromOptions = computed(() => nodeOptions.value.filter((o) => byId.value.get(o.value)?.kind !== 'exit'))
const toOptions = computed(() =>
  nodeOptions.value.filter((o) => byId.value.get(o.value)?.kind !== 'entry' && (!linkFrom.value || canConnect(props.graph, linkFrom.value, o.value))),
)

function addLink() {
  if (!linkFrom.value || !linkTo.value) return
  const r = connect(props.graph, linkFrom.value, linkTo.value)
  if (!r.edgeId) return
  emit('update', r.graph)
  emit('select', 'edge', r.edgeId)
  linkTo.value = null
}

function dropLink(id: string) {
  emit('update', removeEdge(props.graph, id))
}

function issueCount(id: string, edge = false): number {
  const list = edge ? props.issues.byEdge[id] : props.issues.byNode[id]
  return (list ?? []).filter((i) => i.level === 'error').length
}

function exitText(n: ChainNode): { res: string; id: string } | string {
  const x = n.exit
  if (!x) return t('chain.node.noTarget')
  if (x.type === 'node' && x.node_id) return { res: 'nodes', id: x.node_id }
  if (x.type === 'inbound' && x.inbound_id) return { res: 'inbounds', id: x.inbound_id }
  if (x.type === 'external_node' && x.external_node_id) return { res: 'external-nodes', id: x.external_node_id }
  if (x.type === 'address' && x.address) return `${x.address}${x.port ? `:${x.port}` : ''}`
  return t('chain.node.noTarget')
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col gap-4 overflow-auto p-3 md:p-4">
    <div class="flex flex-col gap-3 lg:flex-row lg:items-start">
      <section
        v-for="(stage, si) in form.stages"
        :key="si"
        class="m-panel flex min-w-0 flex-col lg:w-[260px] lg:flex-none"
      >
        <header class="flex items-center justify-between gap-2 border-b border-line px-3 py-2">
          <span class="text-[13px] font-semibold">{{ t('chain.form.stage', { n: si + 1 }) }}</span>
          <NDropdown
            v-if="!readonly"
            trigger="click"
            :options="kindsFor(si)"
            @select="(k: ChainNodeKind) => addToStage(si, k)"
          >
            <NButton size="tiny" quaternary>
              <template #icon><Plus :size="13" /></template>
              {{ t('chain.form.addNode') }}
            </NButton>
          </NDropdown>
        </header>
        <ul class="m-0 flex list-none flex-col gap-1.5 p-2">
          <li v-for="n in stage.nodes" :key="n.id">
            <button
              type="button"
              class="m-fnode"
              :class="{ 'm-fnode--selected': selectedId === n.id }"
              @click="emit('select', 'node', n.id)"
            >
              <span class="flex items-center justify-between gap-2">
                <span class="m-eyebrow !text-[10.5px]">{{ enumLabel(n.kind) }}</span>
                <span v-if="issueCount(n.id)" class="inline-flex items-center gap-0.5 text-[11px] text-bad">
                  <CircleAlert :size="12" />{{ issueCount(n.id) }}
                </span>
              </span>
              <span class="block truncate text-[13px] font-medium text-ink">{{ nodeName(n) }}</span>
              <span v-if="n.kind !== 'exit'" class="mt-0.5 flex flex-wrap gap-x-2 text-[11.5px] text-ink-2">
                <span v-for="(m, i) in (n.members ?? []).slice(0, 3)" :key="i" class="inline-flex min-w-0 items-center gap-1">
                  <Layers v-if="m.server_group_id" :size="11" class="text-ink-3" />
                  <Server v-else :size="11" class="text-ink-3" />
                  <RefLink v-if="m.server_group_id" :id="m.server_group_id" resource="server-groups" :link="false" />
                  <RefLink v-else :id="m.server_id" resource="servers" :link="false" />
                </span>
                <span v-if="(n.members ?? []).length > 3" class="text-ink-3">+{{ (n.members ?? []).length - 3 }}</span>
                <span v-if="!(n.members ?? []).length" class="text-bad">{{ t('chain.node.noMembers') }}</span>
              </span>
              <span v-else class="mt-0.5 block truncate text-[11.5px] text-ink-2">
                <template v-if="typeof exitText(n) === 'string'">{{ exitText(n) }}</template>
                <RefLink
                  v-else
                  :id="(exitText(n) as { res: string; id: string }).id"
                  :resource="(exitText(n) as { res: string; id: string }).res"
                  :link="false"
                />
              </span>
            </button>
          </li>
        </ul>
      </section>
      <button
        v-if="!readonly"
        type="button"
        class="flex min-h-[64px] items-center justify-center gap-1.5 rounded-lg border border-dashed border-line-strong px-4 text-[12.5px] text-ink-2 hover:border-brand hover:text-ink lg:w-[160px] lg:flex-none lg:self-stretch"
        @click="addStage"
      >
        <Plus :size="14" />{{ t('chain.form.addStage') }}
      </button>
    </div>

    <section class="m-panel">
      <header class="border-b border-line px-3 py-2 text-[13px] font-semibold">{{ t('chain.form.links') }}</header>
      <div v-if="!graph.edges.length" class="px-3 py-4 text-[12.5px] text-ink-3">{{ t('chain.form.noLinks') }}</div>
      <ul v-else class="m-0 list-none p-0">
        <li
          v-for="e in graph.edges"
          :key="e.id"
          class="flex cursor-pointer items-center gap-2 border-b border-line px-3 py-2 text-[12.5px] last:border-b-0 hover:bg-surface-2"
          :class="{ 'bg-brand-softer': selectedId === e.id }"
          @click="emit('select', 'edge', e.id)"
        >
          <span class="mono w-8 flex-none text-[11px] text-ink-3">{{ e.id }}</span>
          <span class="min-w-0 truncate">{{ nodeName(byId.get(e.from)) }}</span>
          <ArrowRight :size="13" class="flex-none text-ink-3" />
          <span class="min-w-0 truncate">{{ nodeName(byId.get(e.to)) }}</span>
          <span class="ml-auto flex flex-none items-center gap-2 text-ink-3">
            <span>{{ e.protocol === 'both' ? 'TCP+UDP' : (e.protocol || 'tcp').toUpperCase() }}</span>
            <span class="hidden sm:inline">{{ enumLabel(e.strategy || 'round_robin') }}</span>
            <span v-if="e.backup" class="rounded bg-surface-3 px-1 text-[11px]">{{ t('chain.node.backup') }}</span>
            <CircleAlert v-if="issueCount(e.id, true)" :size="13" class="text-bad" />
            <button
              v-if="!readonly"
              type="button"
              class="flex h-6 w-6 items-center justify-center rounded hover:bg-surface-3 hover:text-bad"
              :aria-label="t('chain.edge.deleteEdge')"
              @click.stop="dropLink(e.id)"
            >
              <Trash2 :size="13" />
            </button>
          </span>
        </li>
      </ul>
      <div v-if="!readonly" class="flex flex-wrap items-center gap-2 border-t border-line px-3 py-2.5">
        <NSelect v-model:value="linkFrom" size="small" :options="fromOptions" :placeholder="t('chain.form.from')" style="width: 200px" clearable />
        <ArrowRight :size="14" class="text-ink-3" />
        <NSelect v-model:value="linkTo" size="small" :options="toOptions" :placeholder="t('chain.form.to')" style="width: 200px" clearable />
        <NButton size="small" secondary :disabled="!linkFrom || !linkTo" @click="addLink">
          <template #icon><Plus :size="14" /></template>
          {{ t('chain.form.addLink') }}
        </NButton>
      </div>
    </section>
  </div>
</template>

<style scoped>
.m-fnode {
  display: block;
  width: 100%;
  text-align: left;
  padding: 8px 10px;
  border-radius: 6px;
  border: 1px solid var(--m-border);
  background: var(--m-surface);
  cursor: pointer;
}
.m-fnode:hover {
  border-color: var(--m-border-strong);
}
.m-fnode--selected {
  border-color: var(--m-brand);
  box-shadow: 0 0 0 2px var(--m-brand-soft);
}
</style>
