<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { NTabPane, NTabs } from 'naive-ui'
import { ArrowUpFromLine } from '@lucide/vue'
import type { ResourceRow } from '@/api/types'
import { useQueryParam } from '@/composables/useQueryParam'
import { formatLatency } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import RefLink from '@/components/common/RefLink.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import type { ResourceOverrides } from '@/components/resource/types'

const { t } = useI18n()
const router = useRouter()
const tab = useQueryParam('tab', 'server')

const health = (row: ResourceRow) => (row.health ? h(StatusTag, { value: String(row.health) }) : h('span', { class: 'text-ink-3' }, '—'))
const latency = (row: ResourceRow) =>
  h('span', { class: 'num' }, typeof row.latency_ms === 'number' && row.latency_ms > 0 ? formatLatency(row.latency_ms) : '—')

const landingOverrides = computed<ResourceOverrides>(() => ({
  columnOrder: ['name', 'server_id', 'landing_server_id', 'landing_inbound_id', 'via_outbound_id', 'health', 'latency_ms', 'egress_ip', 'enabled'],
  columns: {
    server_id: { title: t('fields.server_id') },
    landing_server_id: { title: t('chain.proxy.landing') },
    via_outbound_id: {
      title: t('chain.proxy.via'),
      render: (row) => (row.via_outbound_id ? h(RefLink, { resource: 'outbounds', id: String(row.via_outbound_id) }) : h('span', { class: 'text-ink-3' }, '—')),
    },
    health: { width: 108, render: health },
    latency_ms: { width: 96, render: latency },
    egress_ip: { width: 148 },
  },
  canCreate: false,
  toolbarActions: [
    {
      key: 'outbounds',
      label: t('chain.proxy.openOutbounds'),
      icon: ArrowUpFromLine,
      perm: 'outbounds:read',
      handler: () => void router.push({ name: 'outbounds' }),
    },
  ],
}))

const clientOverrides = computed<ResourceOverrides>(() => ({
  columnOrder: ['name', 'client_chain', 'server_id', 'host', 'port', 'health', 'latency_ms', 'enabled'],
  columns: {
    client_chain: { title: t('chain.proxy.chainNodes') },
    port: { width: 84 },
    health: { width: 108, render: health },
    latency_ms: { width: 96, render: latency },
  },
  defaults: () => ({ type: 'client_chain' }),
}))

const hopOverrides = computed<ResourceOverrides>(() => ({
  columnOrder: ['name', 'type', 'chain_id', 'target_node_id', 'host', 'port', 'health', 'latency_ms', 'enabled'],
  columns: {
    port: { width: 84 },
    health: { width: 108, render: health },
    latency_ms: { width: 96, render: latency },
  },
  canCreate: false,
}))
</script>

<template>
  <div>
    <PageHeader :title="t('nav.items.proxyChains')" />
    <NTabs v-model:value="tab" type="segment" size="small" animated class="m-sub-tabs">
      <NTabPane name="server" :tab="t('chain.proxy.serverSide')">
        <div class="pt-3">
          <ResourcePage resource="outbounds" embedded :fixed-query="{ kind: 'landing' }" :overrides="landingOverrides" />
        </div>
      </NTabPane>
      <NTabPane name="client" :tab="t('chain.proxy.clientChain')">
        <div class="pt-3">
          <ResourcePage resource="nodes" embedded :fixed-query="{ type: 'client_chain' }" :overrides="clientOverrides" />
        </div>
      </NTabPane>
      <NTabPane name="hops" :tab="t('chain.proxy.serverChainNodes')">
        <div class="pt-3">
          <ResourcePage resource="nodes" embedded :fixed-query="{ type: 'server_chain,multi_hop' }" :overrides="hopOverrides" />
        </div>
      </NTabPane>
    </NTabs>
  </div>
</template>
