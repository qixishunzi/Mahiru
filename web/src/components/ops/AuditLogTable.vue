<script setup lang="ts">
import { computed, h, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDataTable, NDatePicker, NInput, NSelect, type DataTableColumns } from 'naive-ui'
import { Search } from '@lucide/vue'
import type { AuditLog } from '@/api/types'
import { logApi } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { useMetaStore } from '@/stores/meta'
import { enumLabel, resourceLabel, auditActionLabel } from '@/utils/labels'
import AsyncState from '@/components/common/AsyncState.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import CopyText from '@/components/common/CopyText.vue'

const { t } = useI18n()
const { isMobile } = useBreakpoint()
const metaStore = useMetaStore()

const page = ref(1)
const pageSize = ref(20)
const q = ref('')
const actorKind = ref<string | null>(null)
const resourceType = ref<string | null>(null)
const action = ref('')
const result = ref<string | null>(null)
const range = ref<[number, number] | null>(null)

const state = useAsync(
  (signal) =>
    logApi.audit(
      {
        page: page.value,
        page_size: pageSize.value,
        q: q.value.trim() || undefined,
        actor_kind: actorKind.value ?? undefined,
        resource_type: resourceType.value ?? undefined,
        action: action.value.trim() || undefined,
        result: result.value ?? undefined,
        from: range.value ? new Date(range.value[0]).toISOString() : undefined,
        to: range.value ? new Date(range.value[1]).toISOString() : undefined,
      },
      signal,
    ),
  { keepData: true },
)

let timer: ReturnType<typeof setTimeout> | null = null
usePolling(() => {
  if (!state.loading.value) void state.run()
}, 30000)

function reload(resetPage = true) {
  if (resetPage) page.value = 1
  void state.run()
}
function debounced() {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => reload(), 350)
}
watch([actorKind, resourceType, result, range], () => reload())
watch([q, action], debounced)

const resourceNames = ref<string[]>([])
onMounted(async () => {
  try {
    resourceNames.value = Object.keys(await metaStore.load()).sort()
  } catch {
    resourceNames.value = []
  }
})

const actorOptions = computed(() =>
  ['admin', 'user', 'api_token', 'system', 'agent', 'telegram'].map((v) => ({ label: enumLabel(v), value: v })),
)
const resourceOptions = computed(() =>
  [...new Set([...resourceNames.value, 'settings', 'backups', 'tasks', 'system', 'updates'])].map((v) => ({
    label: `${resourceLabel(v)} (${v})`,
    value: v,
  })),
)
const resultOptions = computed(() => [
  { label: t('logs.succeeded'), value: 'ok' },
  { label: t('logs.failed'), value: 'failed' },
])

interface DiffEntry {
  field: string
  from: unknown
  to: unknown
}

function diffEntries(d: AuditLog['diff']): DiffEntry[] {
  if (!d || typeof d !== 'object') return []
  return Object.entries(d).map(([field, v]) => {
    if (v && typeof v === 'object' && !Array.isArray(v) && ('from' in v || 'to' in v)) {
      const o = v as { from?: unknown; to?: unknown }
      return { field, from: o.from, to: o.to }
    }
    return { field, from: undefined, to: v }
  })
}

const show = (v: unknown) => (v === undefined || v === null || v === '' ? '—' : typeof v === 'string' ? v : JSON.stringify(v))

function renderDiff(row: AuditLog) {
  const entries = diffEntries(row.diff)
  const changedOnly = entries.length === 1 && entries[0]?.field === 'changed' && entries[0]?.from === undefined && entries[0]?.to === true
  return h('div', { class: 'flex flex-col gap-2 px-2 py-2' }, [
    row.request_id
      ? h('div', { class: 'flex items-center gap-2 text-[12px] text-ink-3' }, [t('logs.requestId'), h(CopyText, { text: row.request_id })])
      : null,
    row.error ? h('div', { class: 'text-[12.5px] text-bad m-prewrap' }, row.error) : null,
    changedOnly
      ? h('div', { class: 'text-[12.5px] text-ink-2' }, t('logs.changed'))
      : entries.length
        ? h('table', { class: 'w-full border-collapse text-[12.5px]' }, [
            h('thead', [
              h('tr', { class: 'text-left text-ink-3' }, [
                h('th', { class: 'py-1 pr-4 font-medium' }, t('logs.field')),
                h('th', { class: 'py-1 pr-4 font-medium' }, t('logs.before')),
                h('th', { class: 'py-1 font-medium' }, t('logs.after')),
              ]),
            ]),
            h(
              'tbody',
              entries.map((e) =>
                h('tr', { class: 'border-t border-line align-top' }, [
                  h('td', { class: 'mono py-1 pr-4 text-ink-2' }, e.field),
                  h('td', { class: 'mono py-1 pr-4 text-bad break-all' }, show(e.from)),
                  h('td', { class: 'mono py-1 text-ok break-all' }, show(e.to)),
                ]),
              ),
            ),
          ])
        : h('div', { class: 'text-[12.5px] text-ink-3' }, t('logs.noDiff')),
  ])
}

function actorCell(r: AuditLog) {
  const name = r.actor_name || r.actor_id || '—'
  return h('div', { class: 'flex min-w-0 flex-col gap-0.5 leading-snug' }, [
    r.actor_kind === 'admin' && r.actor_id
      ? h(RefLink, { resource: 'admins', id: r.actor_id, label: name })
      : h('span', { class: 'truncate' }, name),
    h('span', { class: 'text-[11px] text-ink-3' }, enumLabel(r.actor_kind)),
  ])
}

const SINGLETON_RESOURCES = new Set(['settings', 'backups', 'system', 'updates', 'agent-address'])

function resourceCell(r: AuditLog) {
  const known = resourceNames.value.includes(r.resource_type)
  const singleton = SINGLETON_RESOURCES.has(r.resource_type)
  return h('div', { class: 'flex min-w-0 flex-col gap-0.5 leading-snug' }, [
    h('span', { class: 'text-[12px] text-ink-3' }, r.resource_type ? resourceLabel(r.resource_type) : '—'),
    r.resource_id
      ? known && !singleton
        ? r.action.endsWith('.delete')
          ? h('span', { class: 'text-[12px] text-ink-3' }, `${r.resource_id} (${t('common.deleted')})`)
          : h(RefLink, { resource: r.resource_type, id: r.resource_id })
        : r.resource_id !== r.resource_type
          ? h('span', { class: 'mono truncate text-[12px] text-ink-2' }, r.resource_id)
          : null
      : null,
  ])
}

// phones: one stacked column (action and result, summary, who · what · when)
const mobileColumns = computed<DataTableColumns<AuditLog>>(() => [
  { type: 'expand', expandable: () => true, renderExpand: renderDiff },
  {
    key: 'entry',
    title: t('logs.action'),
    render: (r) =>
      h('div', { class: 'flex min-w-0 flex-col gap-1 py-0.5' }, [
        h('div', { class: 'flex min-w-0 items-center gap-2' }, [
          h('span', { class: 'min-w-0 flex-1 truncate text-[13px] font-medium', title: r.action }, auditActionLabel(r.action)),
          h(StatusTag, { value: r.result === 'ok' ? 'ok' : 'failed', label: r.result === 'ok' ? t('logs.succeeded') : t('logs.failed') }),
        ]),
        r.summary ? h('span', { class: 'block truncate text-[12.5px] text-ink-2', title: r.summary }, r.summary) : null,
        h('div', { class: 'flex min-w-0 flex-wrap items-center gap-x-2 text-[12px] text-ink-3' }, [
          h('span', r.actor_name || r.actor_id || '—'),
          r.resource_type ? h('span', resourceLabel(r.resource_type)) : null,
          h(TimeText, { value: r.created_at, class: 'ml-auto' }),
        ]),
      ]),
  },
])

const columns = computed<DataTableColumns<AuditLog>>(() => [
  { type: 'expand', expandable: () => true, renderExpand: renderDiff },
  { key: 'created_at', title: t('logs.time'), width: 168, render: (r) => h(TimeText, { value: r.created_at, mode: 'both' }) },
  { key: 'actor', title: t('logs.actor'), width: 130, render: actorCell },
  {
    key: 'action',
    title: t('logs.action'),
    width: 150,
    render: (r) => h('span', { class: 'text-[12.5px]', title: r.action }, auditActionLabel(r.action)),
  },
  { key: 'resource', title: t('logs.resource'), width: 160, render: resourceCell },
  {
    key: 'summary',
    title: t('logs.summary'),
    minWidth: 180,
    render: (r) => h('span', { class: 'block truncate', title: r.summary }, r.summary || '—'),
  },
  {
    key: 'result',
    title: t('logs.result'),
    width: 104,
    render: (r) =>
      h(StatusTag, { value: r.result === 'ok' ? 'ok' : 'failed', label: r.result === 'ok' ? t('logs.succeeded') : t('logs.failed') }),
  },
  { key: 'ip', title: t('logs.ip'), width: 120, render: (r) => h('span', { class: 'mono text-[12px]' }, r.ip || '—') },
])

const pagination = computed(() => ({
  page: page.value,
  pageSize: pageSize.value,
  itemCount: state.data.value?.meta.total ?? 0,
  showSizePicker: true,
  pageSizes: [20, 50, 100, 200],
  simple: isMobile.value,
  prefix: ({ itemCount }: { itemCount: number | undefined }) => t('common.total', { n: itemCount ?? 0 }),
}))
function onPage(p: number) {
  page.value = p
  reload(false)
}
function onPageSize(s: number) {
  pageSize.value = s
  reload()
}
const hasFilters = computed(() => !!(q.value || actorKind.value || resourceType.value || action.value || result.value || range.value))
</script>

<template>
  <div class="m-panel overflow-hidden">
    <div class="grid grid-cols-2 gap-2.5 border-b border-line px-4 py-3 sm:flex sm:flex-wrap sm:items-center">
      <NInput v-model:value="q" size="small" clearable :placeholder="t('logs.search')" class="min-w-0 col-span-2 sm:!w-[200px]">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
      <NSelect
        v-model:value="actorKind"
        size="small"
        clearable
        :placeholder="t('logs.actorKind')"
        :options="actorOptions"
        class="min-w-0 sm:!w-[140px]"
      />
      <NSelect
        v-model:value="resourceType"
        size="small"
        clearable
        filterable
        :placeholder="t('logs.resourceType')"
        :options="resourceOptions"
        class="min-w-0 sm:!w-[190px]"
        :consistent-menu-width="false"
      />
      <NInput v-model:value="action" size="small" clearable :placeholder="t('logs.action')" class="min-w-0 sm:!w-[160px]" />
      <NSelect
        v-model:value="result"
        size="small"
        clearable
        :placeholder="t('logs.result')"
        :options="resultOptions"
        class="min-w-0 sm:!w-[110px]"
      />
      <NDatePicker
        v-model:value="range"
        type="datetimerange"
        size="small"
        clearable
        :start-placeholder="t('logs.from')"
        :end-placeholder="t('logs.to')"
        class="col-span-2 sm:!w-[330px]"
      />
    </div>
    <AsyncState
      :loading="state.loading.value && !state.data.value"
      :error="state.data.value ? null : state.error.value"
      :empty="!!state.data.value && !state.data.value.items.length"
      :empty-hint="hasFilters ? '' : undefined"
      path="/api/v1/admin/audit-logs"
      @retry="reload(false)"
    >
      <NDataTable
        remote
        size="small"
        :bordered="false"
        :class="{ 'm-no-thead': isMobile }"
        :columns="isMobile ? mobileColumns : columns"
        :data="state.data.value?.items ?? []"
        :loading="state.loading.value"
        :row-key="(r: AuditLog) => r.id"
        :pagination="pagination"
        :scroll-x="isMobile ? undefined : 1040"
        table-layout="fixed"
        @update:page="onPage"
        @update:page-size="onPageSize"
      />
    </AsyncState>
  </div>
</template>
