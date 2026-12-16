<script setup lang="ts">
import { computed, h, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NDataTable, NSelect, type DataTableColumns } from 'naive-ui'
import type { AlertEvent } from '@/api/types'
import { eventApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import { useEventStream } from '@/composables/useEventStream'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { enumLabel } from '@/utils/labels'
import { tOr } from '@/i18n'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import CopyText from '@/components/common/CopyText.vue'
import { refKindResource } from '@/components/ops/metrics'
import AppDialog from '@/components/common/AppDialog.vue'
import { stackColumns } from '@/utils/stackColumns'

const { t } = useI18n()
const { isMobile } = useBreakpoint()

const page = ref(1)
const pageSize = ref(20)
const status = ref<string | null>(null)
const severity = ref<string | null>(null)
const pendingNew = ref(0)
let sseTimer: ReturnType<typeof setTimeout> | null = null

const state = useAsync(
  (signal) =>
    eventApi.list(
      { page: page.value, page_size: pageSize.value, status: status.value ?? undefined, severity: severity.value ?? undefined },
      signal,
    ),
  { keepData: true },
)

function reload(resetPage = false) {
  if (sseTimer) {
    clearTimeout(sseTimer)
    sseTimer = null
  }
  if (resetPage) page.value = 1
  pendingNew.value = 0
  void state.run()
}
watch([status, severity], () => reload(true))

function scheduleReload() {
  if (sseTimer) return
  sseTimer = setTimeout(() => {
    sseTimer = null
    if (page.value === 1) reload(false)
  }, 1000)
}
onBeforeUnmount(() => {
  if (sseTimer) clearTimeout(sseTimer)
})

useEventStream(['alert'], (ev) => {
  const e = ev.data as Partial<AlertEvent> | null
  if (!e) return
  const matches =
    (!status.value || !e.status || e.status === status.value) &&
    (!severity.value || !e.severity || e.severity === severity.value)
  if (!matches) return
  if (page.value === 1) scheduleReload()
  else pendingNew.value++
})

const rows = computed<AlertEvent[]>(() => state.data.value?.items ?? [])

const detail = shallowRef<AlertEvent | null>(null)
const detailShow = ref(false)
// new alerts stream in; status changes (acknowledged, resolved) are picked up by
// a quiet refresh of the first page
usePolling(() => {
  if (page.value === 1 && !detailShow.value && !state.loading.value) void state.run()
}, 30000)
function open(e: AlertEvent) {
  detail.value = e
  detailShow.value = true
}

const statusOptions = computed(() => ['firing', 'resolved', 'suppressed'].map((v) => ({ label: enumLabel(v), value: v })))
const severityOptions = computed(() => ['critical', 'warning', 'info'].map((v) => ({ label: enumLabel(v), value: v })))

function refCell(e: AlertEvent) {
  const res = refKindResource(e.ref_kind)
  if (!e.ref_id) return h('span', { class: 'text-ink-3' }, '—')
  return res ? h(RefLink, { resource: res, id: e.ref_id }) : h('span', { class: 'mono text-[12px]' }, `${e.ref_kind}:${e.ref_id}`)
}

const eventLabel = (id: string) => tOr(`alert.events.${id}`, id)

const columns = computed<DataTableColumns<AlertEvent>>(() => [
  { key: 'severity', title: t('evt.severity'), width: 104, render: (e) => h(StatusTag, { value: e.severity, field: 'severity' }) },
  {
    key: 'subject',
    title: t('evt.subject'),
    minWidth: 240,
    render: (e) => {
      const label = e.subject || e.event
      return h('div', { class: 'flex min-w-0 flex-col gap-0.5 leading-snug' }, [
        h(
          'a',
          {
            href: '#',
            class: 'm-link truncate font-medium',
            title: label,
            onClick: (ev: MouseEvent) => {
              ev.preventDefault()
              open(e)
            },
          },
          label,
        ),
        e.message ? h('span', { class: 'truncate text-[12px] text-ink-3', title: e.message }, e.message) : null,
      ])
    },
  },
  { key: 'ref', title: t('evt.ref'), width: 150, render: refCell },
  { key: 'status', title: t('evt.status'), width: 104, render: (e) => h(StatusTag, { value: e.status, field: 'alert_status' }) },
  { key: 'count', title: t('evt.count'), width: 88, render: (e) => h('span', { class: 'num' }, String(e.count ?? 1)) },
  { key: 'fired_at', title: t('evt.firedAt'), width: 120, render: (e) => h(TimeText, { value: e.fired_at }) },
  { key: 'resolved_at', title: t('evt.resolvedAt'), width: 120, render: (e) => h(TimeText, { value: e.resolved_at }) },
])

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
  reload()
}
function onPageSize(s: number) {
  pageSize.value = s
  reload(true)
}
</script>

<template>
  <div class="flex flex-col">
    <PageHeader :title="t('nav.items.events')" />
    <div class="m-panel overflow-hidden">
      <div class="flex flex-wrap items-center gap-2.5 border-b border-line px-4 py-3">
        <NSelect
          v-model:value="status"
          size="small"
          clearable
          :placeholder="t('evt.allStatus')"
          :options="statusOptions"
          style="width: 150px"
        />
        <NSelect
          v-model:value="severity"
          size="small"
          clearable
          :placeholder="t('evt.allSeverity')"
          :options="severityOptions"
          style="width: 150px"
        />
        <div v-if="pendingNew" class="flex items-center gap-2 text-[12.5px] text-ink-2">
          {{ t('evt.newEvents', { n: pendingNew }) }}
          <NButton size="tiny" secondary @click="reload(true)">{{ t('evt.showNew') }}</NButton>
        </div>
      </div>
      <AsyncState
        :loading="state.loading.value && !state.data.value"
        :error="state.data.value ? null : state.error.value"
        :empty="!!state.data.value && !rows.length"
        :empty-hint="status || severity ? '' : undefined"
        path="/api/v1/admin/alert-events"
        @retry="reload()"
      >
        <NDataTable
          remote
          size="small"
          :bordered="false"
          :class="{ 'm-no-thead': isMobile }"
          :columns="isMobile ? stackColumns(columns) : columns"
          :data="rows"
          :loading="state.loading.value"
          :row-key="(e: AlertEvent) => e.id"
          :pagination="pagination"
          :scroll-x="isMobile ? undefined : 900"
          table-layout="fixed"
          @update:page="onPage"
          @update:page-size="onPageSize"
        />
      </AsyncState>
    </div>

    <AppDialog v-model:show="detailShow" :width="isMobile ? '100%' : 520" :title="t('evt.detail')">
      <div v-if="detail" class="flex flex-col gap-4">
        <div class="flex flex-wrap items-center gap-2">
          <StatusTag :value="detail.severity" field="severity" />
          <StatusTag :value="detail.status" field="alert_status" />
        </div>
        <div class="text-[15px] font-semibold">{{ detail.subject || detail.event }}</div>
        <div>
          <div class="m-eyebrow mb-1">{{ t('evt.message') }}</div>
          <div class="m-prewrap text-[13px]">{{ detail.message || '—' }}</div>
        </div>
        <dl class="m-kv">
          <dt>{{ t('evt.event') }}</dt>
          <dd>{{ eventLabel(detail.event) }}</dd>
          <dt>{{ t('evt.rule') }}</dt>
          <dd><RefLink :id="detail.rule_id" resource="alert-rules" /></dd>
          <dt>{{ t('evt.ref') }}</dt>
          <dd><component :is="() => refCell(detail!)" /></dd>
          <dt>{{ t('evt.count') }}</dt>
          <dd class="num">{{ detail.count }}</dd>
          <dt>{{ t('evt.firedAt') }}</dt>
          <dd><TimeText :value="detail.fired_at" mode="both" /></dd>
          <dt>{{ t('evt.resolvedAt') }}</dt>
          <dd><TimeText :value="detail.resolved_at" mode="both" /></dd>
          <dt>{{ t('evt.notifiedAt') }}</dt>
          <dd><TimeText :value="detail.notified_at" mode="both" /></dd>
          <dt>{{ t('evt.fingerprint') }}</dt>
          <dd><CopyText v-if="detail.fingerprint" :text="detail.fingerprint" /><span v-else>—</span></dd>
        </dl>
      </div>
    </AppDialog>
  </div>
</template>
