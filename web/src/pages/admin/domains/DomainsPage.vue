<script setup lang="ts">
import { computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { NTabPane, NTabs } from 'naive-ui'
import { List, RefreshCw } from '@lucide/vue'
import type { ResourceRow } from '@/api/types'
import { configApi, summarizeResult } from '@/api/config'
import { useQueryParam } from '@/composables/useQueryParam'
import { feedback } from '@/services/feedback'
import PageHeader from '@/components/common/PageHeader.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import RefSelect from '@/components/resource/RefSelect.vue'
import type { ResourceOverrides } from '@/components/resource/types'
import ExpiryText from '@/components/config/ExpiryText.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const tab = useQueryParam('tab', 'domains')
const domainFilter = useQueryParam('domain', '')

const RECORD_TYPES = ['A', 'AAAA', 'CNAME', 'TXT']

const domainOverrides = computed<ResourceOverrides>(() => ({
  columns: {
    expire_at: { width: 168, render: (row: ResourceRow) => h(ExpiryText, { at: (row.expire_at as string | null) ?? null, warnDays: 30 }) },
    zone_id: { render: (row: ResourceRow) => h('span', { class: 'mono text-[12px]' }, (row.zone_id as string) || '—') },
  },
  form: {
    provider_id: { help: t('dom.providerHint') },
    zone_id: { help: t('dom.zoneHint') },
    auto_sync: { help: t('dom.autoSyncHint') },
  },
  rowActions: [
    {
      key: 'records',
      label: t('dom.viewRecords'),
      icon: List,
      // one navigation: two query writes in a row would race each other
      handler: (row: ResourceRow) => router.replace({ query: { ...route.query, tab: 'records', domain: row.id } }),
    },
    {
      key: 'sync',
      label: t('dom.sync'),
      icon: RefreshCw,
      perm: 'domains:write',
      show: (row: ResourceRow) => !!row.provider_id,
      handler: async (row: ResourceRow, ctx) => {
        const r = await configApi.syncDomain(row.id)
        const summary = summarizeResult(r)
        feedback.success(summary ? `${t('dom.syncDone')} · ${summary}` : t('dom.syncDone'))
        await ctx.reload()
      },
    },
  ],
}))

const recordQuery = computed(() => (domainFilter.value ? { domain_id: domainFilter.value } : undefined))

const recordOverrides = computed<ResourceOverrides>(() => ({
  columns: {
    content: {
      render: (row: ResourceRow) =>
        h('span', { class: 'mono block truncate text-[12px]', title: String(row.content ?? '') }, String(row.content ?? '') || '—'),
    },
    type: { width: 84, render: (row: ResourceRow) => h('span', { class: 'mono font-medium' }, String(row.type ?? '')) },
    status: {
      width: 108,
      render: (row: ResourceRow) =>
        h('span', { title: (row.error as string) || undefined }, [h(StatusTag, { value: (row.status as string) || null })]),
    },
  },
  form: {
    type: { options: RECORD_TYPES.map((v) => ({ label: v, value: v })), help: t('dom.recordTypeHint') },
    name: { help: t('dom.nameHint') },
    ttl: { help: t('dom.ttlHint') },
    proxied: { help: t('dom.proxiedHint') },
    health_linked: { help: t('dom.healthLinkedHint') },
    server_id: { help: t('dom.serverHint') },
  },
  defaults: () => ({ type: 'A', ttl: 60 }),
}))
</script>

<template>
  <div>
    <PageHeader :title="t('dom.title')" />
    <NTabs v-model:value="tab" type="segment" size="small" animated class="m-sub-tabs">
      <NTabPane name="domains" :tab="t('dom.tabDomains')" display-directive="if">
        <div class="pt-3">
          <ResourcePage resource="domains" embedded :overrides="domainOverrides" />
        </div>
      </NTabPane>
      <NTabPane name="records" :tab="t('dom.tabRecords')" display-directive="if">
        <div class="flex flex-col gap-3 pt-3">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-[12.5px] text-ink-3">{{ t('dom.filterDomain') }}</span>
            <div class="w-full max-w-[280px]">
              <RefSelect
                resource="domains"
                size="small"
                :model-value="domainFilter || null"
                :placeholder="t('dom.allDomains')"
                @update:model-value="(v) => (domainFilter = (v as string | null) ?? '')"
              />
            </div>
          </div>
          <ResourcePage :key="domainFilter" resource="dns-records" embedded :fixed-query="recordQuery" :overrides="recordOverrides" />
        </div>
      </NTabPane>
    </NTabs>
  </div>
</template>
