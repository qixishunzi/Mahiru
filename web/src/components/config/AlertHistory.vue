<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDataTable, NSelect, type DataTableColumns } from 'naive-ui'
import type { AlertEvent } from '@/api/types'
import { configApi } from '@/api/config'
import { useAsync } from '@/composables/useAsync'
import { useEventStream } from '@/composables/useEventStream'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { tOr } from '@/i18n'
import { enumLabel } from '@/utils/labels'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'

// Fired alerts (AlertEvent), newest first; refreshed when an `alert` event
// arrives on the realtime stream.

const { t } = useI18n()
const { isMobile } = useBreakpoint()

const status = ref<string | null>(null)
const severity = ref<string | null>(null)
const page = ref(1)
const pageSize = ref(20)

const state = useAsync(
  (signal) =>
    configApi.alertEvents(
      { page: page.value, page_size: pageSize.value, status: status.value ?? undefined, severity: severity.value ?? undefined },
      signal,
    ),
  { keepData: true },
)

watch([status, severity], () => {
  page.value = 1
  void state.run()
})

let pending: ReturnType<typeof setTimeout> | null = null
useEventStream(['alert'], () => {
  // coalesce bursts of alerts into one reload
  if (pending) return
  pending = setTimeout(() => {
    pending = null
    if (page.value === 1) void state.reload()
  }, 1500)
})

// ref_kind → resource for drill-down links
const REF_RESOURCE: Record<string, string> = {
  server: 'servers',
  node: 'nodes',
  inbound: 'inbounds',
  outbound: 'outbounds',
  chain: 'forward-chains',
  forward_rule: 'forward-rules',
  certificate: 'certificates',
  domain: 'domains',
  user: 'users',
  rule_set: 'rule-sets',
  external_subscription: 'external-subscriptions',
  task: 'tasks',
}

const eventLabel = (id: string) => tOr(`alert.events.${id}`, id)

// phones: one stacked column (severity, subject, status; message; target · time)
const mobileColumns = computed<DataTableColumns<AlertEvent>>(() => [
  {
    key: 'entry',
    title: t('fields.subject'),
    render: (e) => {
      const res = REF_RESOURCE[e.ref_kind]
      return h('div', { class: 'flex min-w-0 flex-col gap-1 py-0.5' }, [
        h('div', { class: 'flex min-w-0 items-center gap-2' }, [
          h(StatusTag, { value: e.severity, class: 'flex-none' }),
          h('span', { class: 'min-w-0 flex-1 truncate text-[13px] font-medium', title: e.subject }, e.subject || eventLabel(e.event)),
          h(StatusTag, { value: e.status, dot: false, class: 'flex-none' }),
        ]),
        e.message ? h('span', { class: 'line-clamp-2 text-[12px] text-ink-3', title: e.message }, e.message) : null,
        h('div', { class: 'flex min-w-0 items-center gap-2 text-[12px] text-ink-3' }, [
          e.ref_id && res ? h(RefLink, { resource: res, id: e.ref_id, class: 'min-w-0 truncate' }) : null,
          e.count > 1 ? h('span', { class: 'num' }, `×${e.count}`) : null,
          h(TimeText, { value: e.fired_at, class: 'ml-auto flex-none' }),
        ]),
      ])
    },
  },
])

const columns = computed<DataTableColumns<AlertEvent>>(() => [
  { key: 'fired_at', title: t('fields.fired_at'), width: 168, render: (e) => h(TimeText, { value: e.fired_at, mode: 'both' }) },
  { key: 'severity', title: t('fields.severity'), width: 100, render: (e) => h(StatusTag, { value: e.severity }) },
  {
    key: 'subject',
    title: t('fields.subject'),
    minWidth: 260,
    render: (e) =>
      h('div', { class: 'flex min-w-0 flex-col' }, [
        h('span', { class: 'truncate font-medium', title: e.subject }, e.subject || eventLabel(e.event)),
        e.message ? h('span', { class: 'line-clamp-2 text-[12px] text-ink-3', title: e.message }, e.message) : null,
        h('span', { class: 'mono text-[11px] text-ink-3' }, eventLabel(e.event) !== e.event ? `${eventLabel(e.event)} · ${e.event}` : e.event),
      ]),
  },
  {
    key: 'ref',
    title: t('fields.ref_id'),
    width: 170,
    render: (e) => {
      const res = REF_RESOURCE[e.ref_kind]
      if (!e.ref_id) return h('span', { class: 'text-ink-3' }, '—')
      return h('div', { class: 'flex flex-col gap-0.5 leading-snug' }, [
        h('div', null, [res ? h(RefLink, { resource: res, id: e.ref_id }) : h('span', { class: 'mono text-[12px]' }, e.ref_id)]),
        h('div', { class: 'text-[11px] text-ink-3' }, enumLabel(e.ref_kind) || e.ref_kind),
      ])
    },
  },
  { key: 'status', title: t('fields.status'), width: 100, render: (e) => h(StatusTag, { value: e.status }) },
  { key: 'count', title: t('fields.count'), width: 88, render: (e) => h('span', { class: 'num' }, String(e.count)) },
  { key: 'resolved_at', title: t('fields.resolved_at'), width: 120, render: (e) => h(TimeText, { value: e.resolved_at }) },
  { key: 'notified_at', title: t('fields.notified_at'), width: 120, render: (e) => h(TimeText, { value: e.notified_at }) },
  { key: 'rule_id', title: t('fields.rule_id'), width: 140, render: (e) => h(RefLink, { resource: 'alert-rules', id: e.rule_id }) },
])

const statusOptions = computed(() => ['firing', 'resolved', 'suppressed'].map((v) => ({ label: enumLabel(v), value: v })))
const severityOptions = computed(() => ['critical', 'warning', 'info'].map((v) => ({ label: enumLabel(v), value: v })))

const pagination = computed(() => ({
  page: page.value,
  pageSize: pageSize.value,
  itemCount: state.data.value?.meta.total ?? 0,
  showSizePicker: true,
  pageSizes: [20, 50, 100],
  simple: isMobile.value,
  prefix: ({ itemCount }: { itemCount: number | undefined }) => t('common.total', { n: itemCount ?? 0 }),
}))

function onPage(p: number) {
  page.value = p
  void state.reload()
}

function onPageSize(s: number) {
  pageSize.value = s
  page.value = 1
  void state.reload()
}

const rows = computed(() => state.data.value?.items ?? [])
</script>

<template>
  <div class="m-panel overflow-hidden">
    <div class="flex flex-wrap items-center gap-2.5 border-b border-line px-4 py-3">
      <NSelect v-model:value="status" size="small" clearable :options="statusOptions" :placeholder="t('fields.status')" class="min-w-0 flex-1 sm:!w-[140px] sm:flex-none" />
      <NSelect v-model:value="severity" size="small" clearable :options="severityOptions" :placeholder="t('fields.severity')" class="min-w-0 flex-1 sm:!w-[140px] sm:flex-none" />
    </div>
    <AsyncState
      :loading="state.loading.value && !rows.length"
      :error="state.error.value"
      :empty="!state.loading.value && !state.error.value && !rows.length"
      :empty-title="t('alert.historyEmpty')"
      empty-hint=""
      path="/api/v1/admin/alert-events"
      @retry="state.run"
    >
      <NDataTable
        remote
        size="small"
        :bordered="false"
        :class="{ 'm-no-thead': isMobile }"
        :columns="isMobile ? mobileColumns : columns"
        :data="rows"
        :loading="state.loading.value"
        :row-key="(e: AlertEvent) => e.id"
        :pagination="pagination"
        :scroll-x="isMobile ? undefined : 1220"
        table-layout="fixed"
        @update:page="onPage"
        @update:page-size="onPageSize"
      />
    </AsyncState>
  </div>
</template>
