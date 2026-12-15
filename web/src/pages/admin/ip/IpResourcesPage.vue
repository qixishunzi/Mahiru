<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NTag } from 'naive-ui'
import type { ResourceRow, ServerAddress } from '@/api/types'
import { enumLabel } from '@/utils/labels'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import PageHeader from '@/components/common/PageHeader.vue'
import ViewTabs from '@/components/ops/ViewTabs.vue'
import InterfacesTable from '@/components/servers/InterfacesTable.vue'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()

const tab = computed(() => (route.query.tab === 'interfaces' ? 'interfaces' : 'addresses'))
const tabs = computed(() => [
  { name: 'addresses', label: t('ipr.tabAddresses') },
  { name: 'interfaces', label: t('ipr.tabInterfaces') },
])
function setTab(v: string) {
  // switching views resets list state (filters, page) of the previous view
  void router.replace({ query: v === 'addresses' ? {} : { tab: v } })
}

const server = computed(() => (typeof route.query.server === 'string' ? route.query.server : null))
function setServer(id: string | null) {
  void router.replace({ query: { ...route.query, server: id ?? undefined } })
}

const asAddr = (row: ResourceRow) => row as unknown as ServerAddress

const overrides: ResourceOverrides = {
  titleField: 'address',
  // the label shows under the address; the interface is on the 网卡 tab
  columnOrder: ['address', 'server_id', 'family', 'scope', 'egress', 'source'],
  columns: {
    // IPv6 addresses need the room; a narrow column wraps them over three lines
    address: {
      width: 300,
      render: (row) => {
        const a = asAddr(row)
        return h('div', { class: 'flex min-w-0 flex-col gap-0.5 leading-snug' }, [
          h('div', { class: 'mono font-medium' }, a.address),
          a.label ? h('div', { class: 'truncate text-[11.5px] text-ink-3' }, a.label) : null,
        ])
      },
    },
    family: { width: 80, render: (row) => h(NTag, { size: 'small', bordered: false }, () => `IPv${asAddr(row).family || '?'}`) },
    scope: {
      width: 100,
      render: (row) => {
        const s = asAddr(row).scope
        return s ? h(NTag, { size: 'small', bordered: false, type: s === 'public' ? 'info' : 'default' }, () => enumLabel(s)) : '—'
      },
    },
    interface: { render: (row) => h('span', { class: 'mono text-[12.5px]' }, asAddr(row).interface || '—') },
    source: {
      width: 100,
      render: (row) => {
        const src = String(row.source ?? '')
        return h('span', { class: 'text-ink-2' }, te(`ipr.source.${src}`) ? t(`ipr.source.${src}`) : src || '—')
      },
    },
  },
}
</script>

<template>
  <div>
    <ResourcePage
      v-if="tab === 'addresses'"
      key="addresses"
      resource="server-addresses"
      :title="t('nav.items.ipResources')"
      :overrides="overrides"
    >
      <template #above-table>
        <ViewTabs :model-value="tab" :tabs="tabs" type="segment" @update:model-value="setTab" />
      </template>
    </ResourcePage>
    <div v-else class="flex flex-col">
      <PageHeader :title="t('nav.items.ipResources')" />
      <ViewTabs :model-value="tab" :tabs="tabs" type="segment" @update:model-value="setTab" />
      <div class="mb-3 flex flex-wrap items-center gap-3">
        <div style="width: 280px; max-width: 100%">
          <RefSelect
            resource="servers"
            :model-value="server"
            :placeholder="t('ipr.pickServer')"
            @update:model-value="(v) => setServer((v as string | null) ?? null)"
          />
        </div>
        <span v-if="!server" class="text-[12.5px] text-ink-3">{{ t('ipr.pickServerHint') }}</span>
      </div>
      <InterfacesTable v-if="server" :key="server" :server-id="server" />
    </div>
  </div>
</template>
