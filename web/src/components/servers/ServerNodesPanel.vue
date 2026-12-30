<script setup lang="ts">
import { computed, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCollapse, NCollapseItem, NTag } from 'naive-ui'
import { Plus } from '@lucide/vue'
import type { Inbound, ResourceRow } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { enumLabel } from '@/utils/labels'
import { protocolName } from '@/components/network/display'
import { formatNodeLatency } from '@/utils/format'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import StatusTag from '@/components/common/StatusTag.vue'
import NodeWizard from '@/components/network/NodeWizard.vue'
import { isInboundNode, nodeFormOverrides } from '@/components/network/nodeForm'

// Nodes hosted on one server, plus every inbound it listens on (including
// internal inbounds that carry chains and never become user nodes).
const props = defineProps<{ serverId: string }>()
const { t } = useI18n()
const auth = useAuthStore()

const nodesPage = ref<InstanceType<typeof ResourcePage> | null>(null)
const inboundsPage = ref<InstanceType<typeof ResourcePage> | null>(null)
const wizardShow = ref(false)
const wizardInbound = ref<string | null>(null)

function create() {
  wizardInbound.value = null
  wizardShow.value = true
}
function editInbound(id: string) {
  wizardInbound.value = id
  wizardShow.value = true
}
function onSaved() {
  void nodesPage.value?.reload()
  void inboundsPage.value?.reload()
}

const fixed = computed(() => ({ server_id: props.serverId }))
const NODE_FILTERS = [
  'type',
  'inbound_id',
  'outbound_id',
  'chain_id',
  'parent_node_id',
  'owner_user_id',
  'region',
  'country_code',
  'tags',
  'group_ids',
  'visible',
  'enabled',
  'maintenance',
  'health',
]
const asInbound = (r: ResourceRow) => r as unknown as Inbound

const nodeOverrides = computed<ResourceOverrides>(() => ({
  columnOrder: ['name', 'type', 'health', 'latency_ms', 'enabled'],
  canCreate: false,
  // inside the drawer only the search box: the server is already the filter
  hideFilters: NODE_FILTERS,
  rowLink: (row) => ({ name: 'nodes', query: { node: row.id } }),
  drawerWidth: 620,
  form: nodeFormOverrides(t),
  // the node of an inbound is edited together with the inbound; other node types use the generic form
  edit: (row) => {
    if (!isInboundNode(row)) return false
    editInbound(String(row.inbound_id))
  },
  columns: {
    type: { width: 110, render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.type ?? ''))) },
    health: { width: 100, render: (row) => h(StatusTag, { value: String(row.health || 'unknown') }) },
    latency_ms: { width: 90, render: (row) => h('span', { class: 'num' }, formatNodeLatency(row as { health?: string; health_at?: string | null; latency_ms?: number | null })) },
  },
}))

const inboundOverrides = computed<ResourceOverrides>(() => ({
  columnOrder: ['name', 'protocol', 'port', 'internal', 'enabled'],
  canCreate: false,
  hideFilters: ['core_instance_id', 'protocol', 'internal', 'enabled'],
  edit: (row) => editInbound(row.id),
  columns: {
    protocol: { width: 120, render: (row) => h('span', null, protocolName(asInbound(row).protocol)) },
    port: { width: 90, render: (row) => h('span', { class: 'mono' }, String(asInbound(row).port)) },
    internal: {
      width: 90,
      render: (row) =>
        asInbound(row).internal
          ? h(NTag, { size: 'small', bordered: false, type: 'info' }, () => t('inb.internal'))
          : h('span', { class: 'text-ink-3' }, t('inb.public')),
    },
  },
}))
</script>

<template>
  <div class="flex flex-col gap-4">
    <ResourcePage ref="nodesPage" resource="nodes" embedded :fixed-query="fixed" :overrides="nodeOverrides" :page-size="50">
      <template #header-extra>
        <NButton v-if="auth.can('inbounds:write')" size="small" type="primary" @click="create">
          <template #icon><Plus :size="14" /></template>
          {{ t('nodew.create') }}
        </NButton>
      </template>
    </ResourcePage>

    <NCollapse>
      <NCollapseItem :title="t('srv.drawer.inbounds')" name="inbounds">
        <ResourcePage ref="inboundsPage" resource="inbounds" embedded :fixed-query="fixed" :overrides="inboundOverrides" :page-size="50" />
      </NCollapseItem>
    </NCollapse>

    <NodeWizard v-model:show="wizardShow" :server-id="serverId" :inbound-id="wizardInbound" @saved="onSaved" />
  </div>
</template>
