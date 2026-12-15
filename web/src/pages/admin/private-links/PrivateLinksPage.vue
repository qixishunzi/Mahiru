<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTabPane, NTabs } from 'naive-ui'
import type { HealthCheckSpec, PrivateLink, ResourceRow, WireGuardInterface } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { enumLabel } from '@/utils/labels'
import { formatBytes } from '@/utils/format'
import { useQueryParam } from '@/composables/useQueryParam'
import PageHeader from '@/components/common/PageHeader.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import MeterBar from '@/components/common/MeterBar.vue'
import CopyText from '@/components/common/CopyText.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import HealthCheckEditor from '@/components/network/HealthCheckEditor.vue'
import { usagePercent } from '@/components/network/display'
import type { ResourceOverrides } from '@/components/resource/types'

// Dedicated lines / private networks between servers and the managed
// WireGuard interfaces and peers that implement them.

const { t } = useI18n()
const auth = useAuthStore()
const tab = useQueryParam('tab', 'links')
const asLink = (r: ResourceRow) => r as unknown as PrivateLink
const asIface = (r: ResourceRow) => r as unknown as WireGuardInterface

const showLinks = computed(() => auth.can('private_links:read'))
const showWg = computed(() => auth.can('wireguard:read'))
// admins with only WireGuard access land on the interfaces tab
const activeTab = computed({
  get: () => (tab.value === 'links' && !showLinks.value && showWg.value ? 'interfaces' : tab.value),
  set: (v: string) => {
    tab.value = v
  },
})

function endpoint(server: string, addr: string, iface: string) {
  return h('div', { class: 'flex flex-col gap-0.5 leading-snug' }, [
    h('div', null, [h(RefLink, { resource: 'servers', id: server || null })]),
    h('div', { class: 'mono text-[11.5px] text-ink-3' }, [addr, iface ? ` · ${iface}` : ''].join('') || '—'),
  ])
}

const linkOverrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 620,
  defaults: () => ({ kind: 'private_net', health_check: { enabled: true, kind: 'tcp', interval_sec: 10, rise: 2, fall: 3 } }),
  columns: {
    kind: { render: (row) => h('span', { class: 'text-ink-2' }, enumLabel(String(row.kind ?? ''))) },
    server_a_id: {
      title: t('plink.endpointA'),
      render: (row) => {
        const l = asLink(row)
        return endpoint(l.server_a_id, l.address_a, l.interface_a)
      },
    },
    server_b_id: {
      title: t('plink.endpointB'),
      render: (row) => {
        const l = asLink(row)
        return endpoint(l.server_b_id, l.address_b, l.interface_b)
      },
    },
    status: { render: (row) => h(StatusTag, { value: String(row.status || 'unknown') }) },
    bandwidth_mbps: { render: (row) => h('span', { class: 'num' }, row.bandwidth_mbps ? `${row.bandwidth_mbps} Mbps` : '—') },
    used_bytes: {
      title: t('plink.usage'),
      width: 190,
      render: (row) => {
        const l = asLink(row)
        const pct = usagePercent(l.used_bytes, l.monthly_quota_bytes)
        if (pct === null) return h('span', { class: 'num text-ink-2' }, formatBytes(l.used_bytes ?? 0))
        return h('div', { class: 'flex flex-col gap-1' }, [
          h('span', { class: 'num text-[12px] text-ink-2' }, `${formatBytes(l.used_bytes)} / ${formatBytes(l.monthly_quota_bytes)}`),
          h(MeterBar, { value: pct, showLabel: false }),
        ])
      },
    },
  },
  form: {
    kind: { help: t('plink.kindHint') },
    subnet: { help: t('plink.subnetHint') },
    fallback_link_id: { help: t('plink.fallbackHint') },
    wireguard_interface_id: { hidden: (c) => String(c.model.kind ?? '') !== 'wireguard' },
    health_check: {
      label: t('fields.health_check'),
      render: (c) =>
        h(HealthCheckEditor, {
          modelValue: (c.model.health_check as HealthCheckSpec | null) ?? null,
          'onUpdate:modelValue': (v: HealthCheckSpec) => {
            c.model.health_check = v
          },
        }),
    },
  },
}))

const ifaceOverrides = computed<ResourceOverrides>(() => ({
  defaults: () => ({ mtu: 1420, enabled: true }),
  columns: {
    public_key: {
      render: (row) => {
        const k = asIface(row).public_key
        return k ? h(CopyText, { text: k, display: `${k.slice(0, 10)}…`, truncate: true }) : h('span', { class: 'text-ink-3' }, '—')
      },
    },
  },
  form: {
    name: { help: t('plink.ifaceNameHint') },
    private_key: { help: t('plink.privateKeyHint') },
    table: { help: t('plink.tableHint') },
  },
}))

const peerOverrides = computed<ResourceOverrides>(() => ({
  defaults: () => ({ keepalive_sec: 25, enabled: true }),
  columns: {
    public_key: {
      render: (row) => {
        const k = String(row.public_key ?? '')
        return k ? h(CopyText, { text: k, display: `${k.slice(0, 10)}…`, truncate: true }) : h('span', { class: 'text-ink-3' }, '—')
      },
    },
    endpoint: { render: (row) => h('span', { class: 'mono text-[12px]' }, String(row.endpoint || '—')) },
  },
  form: {
    peer_server_id: { help: t('plink.peerServerHint') },
    allowed_ips: { help: t('plink.allowedIpsHint') },
  },
}))
</script>

<template>
  <div>
    <PageHeader :title="t('nav.items.privateLinks')" />
    <NTabs v-model:value="activeTab" type="segment" size="small" class="m-sub-tabs">
      <NTabPane v-if="showLinks" name="links" :tab="t('plink.tabs.links')">
        <div class="pt-3"><ResourcePage resource="private-links" embedded :overrides="linkOverrides" /></div>
      </NTabPane>
      <NTabPane v-if="showWg" name="interfaces" :tab="t('plink.tabs.interfaces')">
        <div class="pt-3"><ResourcePage resource="wireguard-interfaces" embedded :overrides="ifaceOverrides" /></div>
      </NTabPane>
      <NTabPane v-if="showWg" name="peers" :tab="t('plink.tabs.peers')">
        <div class="pt-3"><ResourcePage resource="wireguard-peers" embedded :overrides="peerOverrides" /></div>
      </NTabPane>
    </NTabs>
  </div>
</template>
