<script setup lang="ts">
import { computed, h, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NAlert, NTabPane, NTabs, NTag, NTooltip } from 'naive-ui'
import { FileInput, List, RefreshCw } from '@lucide/vue'
import type { ExternalImportResult, ExternalNode, GroupFilter, ProxySpec, ResourceRow } from '@/api/types'
import { networkApi } from '@/api/network'
import { feedback, reportError } from '@/services/feedback'
import { formatLatency } from '@/utils/format'
import { useQueryParam } from '@/composables/useQueryParam'
import PageHeader from '@/components/common/PageHeader.vue'
import RefLink from '@/components/common/RefLink.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import GroupFilterEditor from '@/components/network/GroupFilterEditor.vue'
import ProxySpecEditor from '@/components/network/ProxySpecEditor.vue'
import ImportTextDialog from '@/components/network/ImportTextDialog.vue'
import { countryFlag, hostPort, protocolFilterValue, protocolName } from '@/components/network/display'
import type { ResourceOverrides } from '@/components/resource/types'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const tab = useQueryParam('tab', 'subscriptions')

const subsRef = ref<InstanceType<typeof ResourcePage> | null>(null)
const nodesRef = ref<InstanceType<typeof ResourcePage> | null>(null)
const asNode = (r: ResourceRow) => r as unknown as ExternalNode

// --- subscriptions ----------------------------------------------------------------
async function sync(row: ResourceRow) {
  try {
    await networkApi.syncExternalSubscription(row.id)
    feedback.success(t('ext.synced', { name: String(row.name ?? '') }))
    await Promise.all([subsRef.value?.reload(), nodesRef.value?.reload()])
  } catch (e) {
    reportError(e, t('ext.syncFailed'))
  }
}

const subOverrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 600,
  defaults: () => ({ enabled: true, interval_min: 360, filter: {} }),
  columns: {
    last_status: { width: 110, render: (row) => (row.last_status ? h(StatusTag, { value: String(row.last_status) }) : h('span', { class: 'text-ink-3' }, t('common.never'))) },
    node_count: { width: 90 },
    last_error: {
      render: (row) =>
        row.last_error
          ? h(NTooltip, { style: 'max-width: 420px' }, {
              trigger: () => h('span', { class: 'block max-w-[260px] truncate text-[12.5px] text-bad' }, String(row.last_error)),
              default: () => String(row.last_error),
            })
          : h('span', { class: 'text-ink-3' }, '—'),
    },
  },
  form: {
    url: { help: t('ext.urlHint') },
    user_agent: { help: t('ext.uaHint') },
    interval_min: { help: t('ext.intervalHint') },
    filter: {
      label: t('ext.filter'),
      help: t('ext.filterHint'),
      render: (c) =>
        h(GroupFilterEditor, {
          modelValue: (c.model.filter as GroupFilter | null) ?? null,
          fields: ['name_regex', 'regions', 'protocols', 'tags'],
          'onUpdate:modelValue': (v: GroupFilter) => {
            c.model.filter = v
          },
        }),
    },
  },
  rowActions: [
    { key: 'sync', label: t('ext.sync'), icon: RefreshCw, perm: 'external:write', handler: (row) => sync(row) },
    {
      key: 'nodes',
      label: t('ext.viewNodes'),
      icon: List,
      handler: (row) => router.replace({ query: { tab: 'nodes', subscription_id: row.id } }),
    },
  ],
}))

// --- nodes -----------------------------------------------------------------------
const subscriptionFilter = computed(() => {
  const v = route.query.subscription_id
  return typeof v === 'string' && v ? v : ''
})
const nodesQuery = computed(() => (subscriptionFilter.value ? { subscription_id: subscriptionFilter.value } : undefined))

const nodeOverrides = computed<ResourceOverrides>(() => ({
  drawerWidth: 640,
  defaults: () => ({ enabled: true }),
  columns: {
    protocol: {
      render: (row) => protocolName(asNode(row).protocol) || '—',
      filterValue: protocolFilterValue,
    },
    server: {
      title: t('ext.address'),
      render: (row) => h('span', { class: 'mono text-[12px]' }, hostPort(String(row.server ?? ''), Number(row.port ?? 0)) || '—'),
    },
    port: { hidden: true },
    region: {
      render: (row) => {
        const n = asNode(row)
        const f = countryFlag(n.country_code)
        return n.region || f ? h('span', null, `${f ? `${f} ` : ''}${n.region || n.country_code}`) : h('span', { class: 'text-ink-3' }, '—')
      },
    },
    latency_ms: { render: (row) => h('span', { class: 'num' }, row.checked_at ? formatLatency(Number(row.latency_ms ?? 0)) : '—') },
    missing: {
      width: 110,
      render: (row) =>
        row.missing
          ? h(NTooltip, null, {
              trigger: () => h(NTag, { size: 'small', bordered: false, type: 'warning' }, () => t('ext.missing')),
              default: () => t('ext.missingHint'),
            })
          : h('span', { class: 'text-ink-3' }, '—'),
    },
  },
  form: {
    spec: {
      label: t('ext.spec'),
      render: (c) =>
        h(ProxySpecEditor, {
          modelValue: (c.model.spec as ProxySpec | null) ?? null,
          'onUpdate:modelValue': (v: ProxySpec) => {
            c.model.spec = v
          },
        }),
    },
    stable_key: { help: t('ext.stableKeyHint') },
  },
  transform: (payload) => {
    // keep the denormalised columns in step with the spec the admin edited
    const spec = payload.spec as ProxySpec | undefined
    if (spec) {
      payload.protocol = spec.protocol
      payload.server = spec.server
      payload.port = spec.port
    }
    return payload
  },
  toolbarActions: [
    {
      key: 'import',
      label: t('ext.import'),
      icon: FileInput,
      perm: 'external:write',
      handler: () => {
        importResult.value = null
        importSub.value = subscriptionFilter.value || null
        importShow.value = true
      },
    },
  ],
}))

// --- import ----------------------------------------------------------------------
const importShow = ref(false)
const importSub = ref<string | null>(null)
const importResult = shallowRef<ExternalImportResult | null>(null)

async function runImport(text: string) {
  const r = await networkApi.importExternalNodes(text, importSub.value ?? undefined)
  importResult.value = r
  feedback.success(t('ext.importResult', { created: r.created, updated: r.updated }))
  void nodesRef.value?.reload()
  return r
}

function clearSubFilter() {
  const q = { ...route.query }
  delete q.subscription_id
  void router.replace({ query: q })
}

</script>

<template>
  <div>
    <PageHeader :title="t('nav.items.external')" />
    <NTabs v-model:value="tab" type="segment" size="small" class="m-sub-tabs">
      <NTabPane name="subscriptions" :tab="t('ext.tabs.subscriptions')">
        <div class="pt-3">
          <ResourcePage key="external-subscriptions" ref="subsRef" resource="external-subscriptions" embedded :overrides="subOverrides" />
        </div>
      </NTabPane>
      <NTabPane name="nodes" :tab="t('ext.tabs.nodes')">
        <div class="pt-3">
          <NAlert v-if="subscriptionFilter" type="default" :show-icon="false" class="mb-3">
            <span class="flex flex-wrap items-center gap-2 text-[12.5px]">
              {{ t('ext.filteredBy') }}
              <RefLink :id="subscriptionFilter" resource="external-subscriptions" />
              <a href="#" class="m-link ml-auto" @click.prevent="clearSubFilter">{{ t('common.clearFilters') }}</a>
            </span>
          </NAlert>
          <ResourcePage
            key="external-nodes"
            ref="nodesRef"
            resource="external-nodes"
            embedded
            :fixed-query="nodesQuery"
            :overrides="nodeOverrides"
          />
        </div>
      </NTabPane>
    </NTabs>

    <ImportTextDialog
      v-model:show="importShow"
      :title="t('ext.importTitle')"
      :hint="t('ext.importHint')"
      :placeholder="t('ext.importPlaceholder')"
      :submit="runImport"
    >
      <template #before>
        <div class="flex flex-col gap-1">
          <span class="text-[12px] text-ink-3">{{ t('ext.importSubscription') }}</span>
          <RefSelect
            resource="external-subscriptions"
            :model-value="importSub"
            :placeholder="t('ext.importNoSubscription')"
            @update:model-value="(v) => (importSub = (v as string | null) ?? null)"
          />
        </div>
      </template>
      <template #result>
        <div v-if="importResult" class="rounded-md border border-line bg-surface-2 px-3 py-2 text-[12.5px]">
          <div class="text-ink-2">{{ t('ext.importResult', { created: importResult.created, updated: importResult.updated }) }}</div>
          <template v-if="importResult.errors?.length">
            <div class="mt-2 text-ink-3">{{ t('ext.importErrors', { n: importResult.errors.length }) }}</div>
            <ul class="m-0 mt-1 max-h-40 overflow-auto pl-4 text-bad">
              <li v-for="(e, i) in importResult.errors" :key="i" class="m-prewrap">{{ e }}</li>
            </ul>
          </template>
        </div>
      </template>
    </ImportTextDialog>
  </div>
</template>
