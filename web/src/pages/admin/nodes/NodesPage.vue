<script setup lang="ts">
import { computed, defineAsyncComponent, h, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { NInput, NSpin, NTag, NTooltip } from 'naive-ui'
import { Copy, Gauge, GitBranchPlus, Layers, Plus, QrCode, Route, Share2 } from '@lucide/vue'
import type { Node, NodeProtocolCount, ResourceRow } from '@/api/types'
import { networkApi } from '@/api/network'
import { resourceApi } from '@/api/resources'
import { feedback, reportError } from '@/services/feedback'
import { enumLabel } from '@/utils/labels'
import { formatLatency } from '@/utils/format'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import NodeCard from '@/components/network/NodeCard.vue'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { isRunning, openWorkbench, workbench } from '@/components/network/useSpeedWorkbench'
import { countryFlag, protocolDetail, protocolName, ratioPair } from '@/components/network/display'
import { isInboundNode, nodeFormOverrides } from '@/components/network/nodeForm'
import { promptValue } from '@/components/network/prompt'
import type { ResourceOverrides, ResourcePageContext } from '@/components/resource/types'

const NodeShareDialog = defineAsyncComponent(() => import('@/components/network/NodeShareDialog.vue'))
const NodeExitDialog = defineAsyncComponent(() => import('@/components/network/NodeExitDialog.vue'))
const RelayNodeDialog = defineAsyncComponent(() => import('@/components/network/RelayNodeDialog.vue'))
const NodeWizard = defineAsyncComponent(() => import('@/components/network/NodeWizard.vue'))
const NodeDrawer = defineAsyncComponent(() => import('@/components/network/NodeDrawer.vue'))
const NodeSpeedWorkbench = defineAsyncComponent(() => import('@/components/network/NodeSpeedWorkbench.vue'))

// Nodes offered to users. "New node" is a wizard that also configures the
// inbound (server, protocol, transport/security, port). URL parameters:
// `?node=<id>` opens a node's drawer, `?create=1[&server_id=]` the wizard,
// `?inbound=<id>` the wizard for an existing inbound.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const pageRef = ref<InstanceType<typeof ResourcePage> | null>(null)
const asNode = (r: ResourceRow) => r as unknown as Node
const { isMobile } = useBreakpoint()

// Drill-down filters from other pages (e.g. a server → its nodes, or dashboard → unhealthy / maintenance nodes).
const FILTERS = ['inbound_id', 'parent_node_id', 'outbound_id', 'chain_id', 'server_id', 'health', 'maintenance'] as const
const fixedQuery = computed(() => {
  const q: Record<string, string> = {}
  if (route.query.create) return q
  for (const k of FILTERS) {
    const v = route.query[k]
    if (typeof v === 'string' && v) q[k] = v
  }
  return q
})

function setQuery(patch: Record<string, string | null>) {
  const query = { ...route.query }
  for (const [k, v] of Object.entries(patch)) {
    if (v === null) delete query[k]
    else query[k] = v
  }
  void router.replace({ query })
}

// --- protocol chips (?protocol=) ---------------------------------------------------
const protocol = computed(() => (typeof route.query.protocol === 'string' ? route.query.protocol : ''))
const protocolCounts = ref<NodeProtocolCount[]>([])
async function loadProtocols() {
  try {
    protocolCounts.value = await networkApi.nodeProtocols()
  } catch {
    // the chips are a shortcut: without counts the list still works
  }
}
void loadProtocols()
const listQuery = computed(() => (protocol.value ? { ...fixedQuery.value, protocol: protocol.value } : fixedQuery.value))
const protocolChips = computed(() => [
  { key: '', label: t('common.all'), count: 0 },
  ...protocolCounts.value.map((c) => ({ key: c.protocol, label: protocolName(c.protocol), count: c.count })),
])

// --- relay node: entry server(s) forwarding to a landing node -------------------
const relayShow = ref(false)
const relayLanding = ref<string | null>(null)
function openRelay(landingId: string | null) {
  relayLanding.value = landingId
  relayShow.value = true
}

// --- wizard ----------------------------------------------------------------------
const wizardShow = ref(false)
const wizardServer = ref<string | null>(null)
const wizardInbound = ref<string | null>(null)
function openWizard(opts: { server?: string | null; inbound?: string | null } = {}) {
  wizardServer.value = opts.server ?? null
  wizardInbound.value = opts.inbound ?? null
  wizardShow.value = true
}

watch(
  () => [route.query.create, route.query.inbound] as const,
  ([create, inbound]) => {
    if (create) {
      const server = typeof route.query.server_id === 'string' ? route.query.server_id : null
      setQuery({ create: null, server_id: null })
      openWizard({ server })
    } else if (typeof inbound === 'string' && inbound) {
      setQuery({ inbound: null })
      openWizard({ inbound })
    }
  },
  { immediate: true },
)

// --- drawer (URL-synced) --------------------------------------------------------------
const drawerId = computed(() => (typeof route.query.node === 'string' ? route.query.node : null))
const drawerTab = computed(() => (typeof route.query.ntab === 'string' ? route.query.ntab : 'overview'))
const drawerRefreshKey = ref(0)

// --- dialogs ---------------------------------------------------------------------
const shareShow = ref(false)
const subShow = ref(false)
const current = shallowRef<Node | null>(null)
const wizardMounted = ref(false)
const drawerMounted = ref(false)
const shareMounted = ref(false)
const subMounted = ref(false)
const relayMounted = ref(false)
const workbenchMounted = ref(false)
watch(wizardShow, (v) => { if (v) wizardMounted.value = true }, { immediate: true })
watch(drawerId, (v) => { if (v) drawerMounted.value = true }, { immediate: true })
watch(shareShow, (v) => { if (v) shareMounted.value = true })
watch(subShow, (v) => { if (v) subMounted.value = true })
watch(relayShow, (v) => { if (v) relayMounted.value = true })
watch(() => workbench.show, (v) => { if (v) workbenchMounted.value = true }, { immediate: true })
function open(kind: 'share' | 'sub', row: ResourceRow | Node) {
  current.value = row as Node
  if (kind === 'share') shareShow.value = true
  else subShow.value = true
}

// a finished test changes the stored latency / health shown in the list
watch(
  () => Object.keys(workbench.nodes).some(isRunning),
  (now, before) => {
    if (before && !now) reload()
  },
)

function edit(n: Node | ResourceRow, ctx?: ResourcePageContext): boolean {
  if (isInboundNode(n)) {
    openWizard({ inbound: String((n as Node).inbound_id) })
    return true
  }
  if (ctx) return false
  pageRef.value?.openEdit(n as ResourceRow)
  return true
}

/** A copy of a node: the inbound of a direct node is cloned (new port, new node); other nodes are copied field by field. */
async function clone(n: Node | ResourceRow) {
  const node = n as Node
  if (isInboundNode(node)) {
    const ib = await networkApi.cloneInbound(String(node.inbound_id))
    feedback.success(t('inb.cloned', { name: ib.name, port: ib.port }))
  } else {
    const meta = pageRef.value?.ctx.meta
    const body: Record<string, unknown> = {}
    for (const f of meta?.fields ?? []) {
      if (f.read_only || f.hidden || f.type === 'secret') continue
      const v = (node as unknown as Record<string, unknown>)[f.name]
      if (v !== undefined) body[f.name] = v
    }
    body.name = `${node.name} ${t('nodew.copySuffix')}`
    await resourceApi.create('nodes', body)
    feedback.success(t('nodew.cloned'))
  }
  await pageRef.value?.reload()
}

async function cloneSafely(n: Node) {
  try {
    await clone(n)
  } catch (e) {
    reportError(e)
  }
}

function nameCell(row: ResourceRow) {
  const n = asNode(row)
  const flag = countryFlag(n.country_code)
  const tags = []
  if (n.parent_node_id) tags.push(h(NTag, { size: 'tiny', bordered: false, type: 'info' }, () => t('node.subNodeTag')))
  if (!n.billing_point) tags.push(h(NTag, { size: 'tiny', bordered: false, type: 'warning' }, () => t('node.unmetered')))
  if (n.owner_user_id) tags.push(h(NTag, { size: 'tiny', bordered: false }, () => t('node.userOwned')))
  // the flag stays on the name's line; only the tags may wrap below
  return h('span', { class: 'flex min-w-0 flex-col gap-1' }, [
    h('span', { class: 'flex min-w-0 items-center gap-1.5' }, [
      flag ? h('span', { class: 'shrink-0', title: n.region || n.country_code }, flag) : null,
      h(
        RouterLink,
        { to: { name: 'nodes', query: { ...route.query, node: n.id } }, class: 'm-link min-w-0 truncate font-medium', title: n.name },
        () => n.name,
      ),
    ]),
    tags.length ? h('span', { class: 'flex flex-wrap gap-1' }, tags) : null,
  ])
}

function protocolCell(row: ResourceRow) {
  const n = asNode(row)
  if (!n.protocol) return h('span', { class: 'text-ink-2' }, enumLabel(n.type))
  const detail = protocolDetail(n.protocol, n.transport, n.security)
  const ratio = ratioPair(n.ratio_up_num, n.ratio_up_den, n.ratio_down_num, n.ratio_down_den)
  const line = h('span', { class: 'flex flex-wrap items-center gap-1' }, [
    h(NTag, { size: 'small', bordered: false }, () => protocolName(n.protocol)),
    detail ? h('span', { class: 'text-[12px] text-ink-3' }, detail) : null,
    n.inbound_id ? null : h('span', { class: 'text-[12px] text-ink-3' }, enumLabel(n.type)),
    ratio !== '1×' ? h(NTag, { size: 'tiny', bordered: false, type: 'warning' }, () => ratio) : null,
  ])
  if (!n.exit_name) return line
  // ⇢ the whole node leaves through it; ↳ a routed sub-node's own exit
  const sub = !!n.parent_node_id
  return h('span', { class: 'flex min-w-0 flex-col gap-0.5' }, [
    line,
    h('span', { class: ['truncate text-[11.5px]', sub ? 'text-info' : 'text-ok'], title: n.exit_name }, `${sub ? '↳' : '⇢'} ${n.exit_name}`),
  ])
}

function latencyCell(row: ResourceRow) {
  const n = asNode(row)
  const stored = n.health_at || n.latency_ms > 0 ? formatLatency(n.latency_ms) : '—'
  return h('div', { class: 'flex flex-col gap-0.5 leading-snug' }, [
    h('div', { class: 'num' }, stored),
    isRunning(n.id) ? h(NSpin, { size: 12, class: 'self-start' }) : null,
  ])
}

const overrides = computed<ResourceOverrides>(() => ({
  columnOrder: ['name', 'host', 'server_id', 'latency_ms', 'enabled'],
  roomy: true,
  // cards on phones (the table needs a wide screen); the choice is remembered
  defaultView: isMobile.value ? 'card' : 'list',
  card: (row) => h(NodeCard, { node: asNode(row), onOpen: () => setQuery({ node: row.id }) }),
  drawerWidth: 620,
  rowLink: (row) => ({ name: 'nodes', query: { ...route.query, node: row.id } }),
  // "new node" is the wizard; other node types (relays, chains…) use the generic form
  canCreate: false,
  edit: (row, ctx) => edit(row, ctx),
  afterSave: () => {
    drawerRefreshKey.value++
    void loadProtocols()
  },
  // inbound / parent / owner links stay available as drill-down URLs, not as filters
  hideFilters: ['inbound_id', 'parent_node_id', 'owner_user_id', 'outbound_id', 'chain_id', 'region', 'country_code', 'health'],
  form: nodeFormOverrides(t),
  columns: {
    name: { width: 250, render: nameCell },
    host: {
      title: t('node.address'),
      width: 210,
      render: (row) => {
        const n = asNode(row)
        const c = n.connect
        if (c) return h('span', { class: 'mono block truncate text-[12px]', title: c }, c)
        if (n.enabled !== false && (n.inbound_id || n.server_id)) {
          return h(
            NTooltip,
            { trigger: 'hover', style: { maxWidth: '300px' } },
            {
              trigger: () =>
                h(
                  NTag,
                  { size: 'tiny', type: 'warning', bordered: false, class: 'cursor-help' },
                  () => t('node.missingAddressHint'),
                ),
              default: () => t('srv.missingPublicIpWarn'),
            },
          )
        }
        return h('span', { class: 'text-ink-3' }, '—')
      },
    },
    server_id: { width: 150 },
    latency_ms: { width: 96, render: latencyCell },
    enabled: { width: 88 },
  },
  extraColumns: [{ key: 'protocol', title: t('fields.protocol'), after: 'name', minWidth: 220, render: protocolCell }],
  toolbarActions: [
    { key: 'speed', label: t('nspd.title'), icon: Gauge, perm: 'speedtests:write', handler: () => openWorkbench() },
    { key: 'custom', label: t('nodew.customNode'), icon: Layers, perm: 'nodes:write', handler: (ctx) => ctx.openCreate({ type: 'relay' }) },
    { key: 'relay', label: t('relay.title'), icon: Route, perm: 'chains:write', handler: () => openRelay(null) },
    { key: 'new', label: t('nodew.titleNew'), icon: Plus, primary: true, perm: 'inbounds:write', handler: () => openWizard() },
  ],
  rowActions: [
    { key: 'speed', label: t('nspd.run'), icon: Gauge, perm: 'speedtests:write', handler: (row) => openWorkbench([row.id]) },
    { key: 'share', label: t('node.share'), icon: QrCode, perm: 'users:credentials', handler: (row) => open('share', row) },
    { key: 'clone', label: t('nodew.clone'), icon: Copy, perm: 'nodes:write', handler: (row) => clone(row) },
    {
      key: 'relay',
      label: t('relay.addRelay'),
      icon: Route,
      perm: 'chains:write',
      show: (row) => !!row.inbound_id,
      handler: (row) => openRelay(row.id),
    },
    {
      key: 'sub',
      label: t('nodeExit.action'),
      icon: GitBranchPlus,
      perm: 'nodes:write',
      show: (row) => !!row.inbound_id,
      handler: (row) => open('sub', row),
    },
    {
      key: 'children',
      label: t('node.viewChildren'),
      icon: Share2,
      show: (row) => !row.parent_node_id,
      handler: (row) => router.push({ name: 'nodes', query: { parent_node_id: row.id } }),
    },
  ],
  batchActions: [
    {
      key: 'rename',
      label: t('node.rename'),
      payload: () =>
        promptValue<string>({
          title: t('node.renameTitle'),
          hint: t('node.renameHint'),
          initial: '{flag} {region} {name}',
          valid: (v) => !!v.trim(),
          render: (v, set) => h(NInput, { value: v, class: 'mono', 'onUpdate:value': set }),
        }).then((tpl) => (tpl === undefined ? undefined : { template: tpl.trim() })),
    },
    {
      key: 'migrate',
      label: t('node.migrate'),
      payload: () =>
        promptValue<string | null>({
          title: t('node.migrateTitle'),
          hint: t('node.migrateHint'),
          initial: null,
          valid: (v) => !!v,
          render: (v, set) =>
            h(RefSelect, {
              resource: 'inbounds',
              modelValue: v,
              'onUpdate:modelValue': (x: string | string[] | null) => set(typeof x === 'string' ? x : null),
            }),
        }).then((id) => (id ? { inbound_id: id } : undefined)),
    },
  ],
}))

const filterNote = computed(() => {
  const [k, v] = Object.entries(fixedQuery.value)[0] ?? []
  return k && v ? { field: k, id: v } : null
})
const refResource: Record<string, string> = {
  inbound_id: 'inbounds',
  parent_node_id: 'nodes',
  outbound_id: 'outbounds',
  chain_id: 'forward-chains',
  server_id: 'servers',
}

function reloadList() {
  void pageRef.value?.reload()
  void loadProtocols()
}

function reload() {
  reloadList()
  drawerRefreshKey.value++
}
</script>

<template>
  <div>
    <ResourcePage ref="pageRef" resource="nodes" :title="t('nav.items.nodes')" :fixed-query="listQuery" :overrides="overrides">
      <template #above-table>
        <div
          v-if="protocolCounts.length > 1"
          class="mb-3 inline-flex flex-wrap rounded-md border border-line p-0.5"
          role="group"
          :aria-label="t('fields.protocol')"
        >
          <button
            v-for="c in protocolChips"
            :key="c.key"
            type="button"
            class="h-7 rounded px-2.5 text-[12.5px]"
            :class="protocol === c.key ? 'bg-brand-soft font-medium text-ink' : 'text-ink-2 hover:text-ink'"
            :aria-pressed="protocol === c.key"
            @click="setQuery({ protocol: c.key || null })"
          >
            {{ c.label }}<span v-if="c.count" class="num ml-1 text-ink-3">{{ c.count }}</span>
          </button>
        </div>
        <div
          v-if="filterNote"
          class="mb-3 flex flex-wrap items-center gap-2 rounded-md border border-line bg-brand-softer px-3 py-2 text-[12.5px]"
        >
          <span class="text-ink-3">{{ t('node.filteredBy', { field: t(`fields.${filterNote.field}`) }) }}</span>
          <RefLink v-if="refResource[filterNote.field]" :id="filterNote.id" :resource="refResource[filterNote.field]!" />
          <StatusTag v-else-if="filterNote.field === 'health'" :value="filterNote.id" field="health" />
          <NTag v-else size="small" :bordered="false">
            {{ filterNote.id === 'true' ? t('common.yes') : filterNote.id === 'false' ? t('common.no') : enumLabel(filterNote.id) }}
          </NTag>
          <RouterLink class="m-link ml-auto" :to="{ name: 'nodes' }">{{ t('common.clearFilters') }}</RouterLink>
        </div>
      </template>
    </ResourcePage>

    <NodeWizard v-if="wizardMounted" v-model:show="wizardShow" :server-id="wizardServer" :inbound-id="wizardInbound" @saved="reload" />
    <NodeDrawer
      v-if="drawerMounted"
      :show="!!drawerId"
      :node-id="drawerId"
      :tab="drawerTab"
      :refresh-key="drawerRefreshKey"
      @update:show="(v: boolean) => !v && setQuery({ node: null, ntab: null })"
      @update:tab="(v: string) => setQuery({ ntab: v === 'overview' ? null : v })"
      @edit="(n: Node) => edit(n)"
      @clone="cloneSafely"
      @changed="reloadList"
    />
    <NodeShareDialog v-if="shareMounted" v-model:show="shareShow" :node="current" />
    <NodeSpeedWorkbench v-if="workbenchMounted" />
    <NodeExitDialog v-if="subMounted" v-model:show="subShow" :node="current" @saved="reload" />
    <RelayNodeDialog v-if="relayMounted" v-model:show="relayShow" :landing-id="relayLanding" @created="reload" />
  </div>
</template>
