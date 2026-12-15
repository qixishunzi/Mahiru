<script setup lang="ts">
import { computed, h, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDataTable, NModal, NTag, type DataTableColumns } from 'naive-ui'
import { ChevronRight } from '@lucide/vue'
import type { TrafficLedger } from '@/api/types'
import { usersApi } from '@/api/users'
import { formatBytes, formatDate, parseDate } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import { useBreakpoint } from '@/composables/useBreakpoint'
import AsyncState from '@/components/common/AsyncState.vue'
import RefLink from '@/components/common/RefLink.vue'
import TimeText from '@/components/common/TimeText.vue'
import { stackColumns } from '@/utils/stackColumns'

// Paginated view of the billing journal (GET /traffic/ledger?group=hour).
// Usage rows are grouped per hour in the outer table; clicking an hour row
// opens a modal showing the per-node breakdown for that hour.
const props = withDefaults(defineProps<{ userId?: string | null; entitlementId?: string | null; pageSize?: number }>(), { pageSize: 20 })
const { t } = useI18n()
const { isMobile } = useBreakpoint()

const rows = ref<TrafficLedger[]>([])
const total = ref(0)
const page = ref(1)
const size = ref(props.pageSize)
const loading = ref(false)
const error = shallowRef<unknown>(null)
let seq = 0

// Hour drill-down modal state
const detailOpen = ref(false)
const selectedHour = ref<TrafficLedger | null>(null)
const detailRows = ref<TrafficLedger[]>([])
const detailLoading = ref(false)
const detailError = shallowRef<unknown>(null)
let detailSeq = 0

async function load() {
  const my = ++seq
  loading.value = true
  error.value = null
  try {
    const r = await usersApi.ledger({
      user_id: props.userId || undefined,
      entitlement_id: props.entitlementId || undefined,
      group: 'hour',
      page: page.value,
      page_size: size.value,
    })
    if (my !== seq) return
    rows.value = r.items
    total.value = r.meta.total
  } catch (e) {
    if (my !== seq) return
    error.value = e
    rows.value = []
  } finally {
    if (my === seq) loading.value = false
  }
}

watch(
  () => [props.userId, props.entitlementId],
  () => {
    page.value = 1
    detailOpen.value = false
    selectedHour.value = null
    void load()
  },
  { immediate: true },
)

async function loadHourDetail(row: TrafficLedger) {
  const start = parseDate(row.at)
  if (!start) return
  const end = new Date(start.getTime() + 3600_000)
  const my = ++detailSeq
  detailLoading.value = true
  detailError.value = null
  try {
    const r = await usersApi.ledger({
      user_id: row.user_id || props.userId || undefined,
      entitlement_id: props.entitlementId || undefined,
      kind: 'usage',
      from: start.toISOString(),
      to: end.toISOString(),
      sort: 'traffic',
      page: 1,
      page_size: 200,
    })
    if (my !== detailSeq) return
    detailRows.value = r.items
  } catch (e) {
    if (my !== detailSeq) return
    detailError.value = e
    detailRows.value = []
  } finally {
    if (my === detailSeq) detailLoading.value = false
  }
}

function openHour(row: TrafficLedger) {
  if (row.kind !== 'usage') return
  selectedHour.value = row
  detailRows.value = []
  detailOpen.value = true
  void loadHourDetail(row)
}

const KIND_TONE: Record<string, 'default' | 'success' | 'warning' | 'info'> = {
  usage: 'default',
  adjust: 'warning',
  reset: 'info',
  grant: 'success',
}

const pair = (a: number, b: number) =>
  h('span', { class: 'num whitespace-nowrap' }, [
    h('span', { class: 'text-ink-3' }, '↑ '),
    formatBytes(a),
    h('span', { class: 'text-ink-3' }, '  ↓ '),
    formatBytes(b),
  ])

function hourRangeText(at: string): string {
  const d = parseDate(at)
  if (!d) return '—'
  const hm = (x: Date) => `${String(x.getHours()).padStart(2, '0')}:00`
  return `${formatDate(d)} ${hm(d)}–${hm(new Date(d.getTime() + 3600_000))}`
}

function hourCell(at: string) {
  const d = parseDate(at)
  if (!d) return '—'
  const hm = (x: Date) => `${String(x.getHours()).padStart(2, '0')}:00`
  return h('div', { class: 'num flex flex-col gap-0.5 leading-snug' }, [
    h('div', { class: 'whitespace-nowrap' }, formatDate(d)),
    h('div', { class: 'whitespace-nowrap text-[12px] text-ink-3' }, `${hm(d)}–${hm(new Date(d.getTime() + 3600_000))}`),
  ])
}

const detailTitle = computed(() =>
  selectedHour.value ? t('trf.hourDetailTitle', { range: hourRangeText(selectedHour.value.at) }) : '',
)

const columns = computed<DataTableColumns<TrafficLedger>>(() => {
  const cols: DataTableColumns<TrafficLedger> = [
    // usage rows hold an hour's aggregated traffic: date and hour range; others: exact moment
    { key: 'at', title: t('fields.at'), width: 168, render: (r) => (r.kind === 'usage' ? hourCell(r.at) : h(TimeText, { value: r.at, mode: 'both' })) },
    {
      key: 'kind',
      title: t('fields.kind'),
      width: 92,
      render: (r) => h(NTag, { size: 'small', bordered: false, type: KIND_TONE[r.kind] ?? 'default' }, () => enumLabel(r.kind)),
    },
  ]
  if (!props.userId) {
    cols.push({ key: 'user_id', title: t('fields.user_id'), width: 110, render: (r) => h(RefLink, { resource: 'users', id: r.user_id }) })
  }
  cols.push(
    {
      key: 'total',
      title: t('trf.totalCol'),
      width: 110,
      render: (r) => {
        const sum = r.raw_up + r.raw_down
        return r.kind === 'usage' || sum > 0
          ? h('span', { class: 'num font-semibold text-ink whitespace-nowrap' }, formatBytes(sum))
          : h('span', { class: 'text-ink-3' }, '—')
      },
    },
    { key: 'raw', title: t('trf.raw'), width: 156, render: (r) => pair(r.raw_up, r.raw_down) },
    { key: 'billed', title: t('trf.billedCol'), width: 156, render: (r) => pair(r.billed_up, r.billed_down) },
    {
      key: 'detail',
      title: t('trf.detailCol'),
      minWidth: 120,
      render: (r) => {
        if (r.kind === 'usage') {
          const count = r.node_count ?? 0
          const label = count > 0 ? t('trf.nodeCount', { n: count }) : t('trf.entryCount', { n: r.entry_count ?? 1 })
          return h(
            'button',
            {
              type: 'button',
              class: 'm-link inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-[12.5px] font-medium hover:bg-surface-2 cursor-pointer',
              title: t('trf.clickHint'),
              onClick: (e: MouseEvent) => {
                e.stopPropagation()
                openHour(r)
              },
            },
            [h('span', label), h(ChevronRight, { size: 14 })],
          )
        }
        return h('span', { class: 'block truncate text-ink-2', title: r.note }, r.note || '—')
      },
    },
    {
      key: 'actor_id',
      title: t('fields.actor_id'),
      width: 100,
      render: (r) => (r.actor_id ? h(RefLink, { resource: 'admins', id: r.actor_id }) : h('span', { class: 'text-ink-3' }, '—')),
    },
  )
  return cols
})

const detailColumns = computed<DataTableColumns<TrafficLedger>>(() => [
  { key: 'node_id', title: t('fields.node_id'), width: 160, render: (r) => h(RefLink, { resource: 'nodes', id: r.node_id || null }) },
  {
    key: 'total',
    title: t('trf.nodeTotal'),
    width: 100,
    render: (r) => h('span', { class: 'num font-semibold text-ink whitespace-nowrap' }, formatBytes(r.raw_up + r.raw_down)),
  },
  { key: 'raw', title: t('trf.raw'), width: 156, render: (r) => pair(r.raw_up, r.raw_down) },
  { key: 'billed', title: t('trf.billedCol'), width: 156, render: (r) => pair(r.billed_up, r.billed_down) },
  {
    key: 'note',
    title: t('fields.remark'),
    minWidth: 120,
    render: (r) => h('span', { class: 'block truncate text-ink-2', title: r.note }, r.note || '—'),
  },
])

function rowProps(r: TrafficLedger) {
  if (r.kind !== 'usage') return {}
  return {
    style: { cursor: 'pointer' },
    title: t('trf.clickHint'),
    onClick: (e: MouseEvent) => {
      if ((e.target as HTMLElement | null)?.closest('a,button')) return
      openHour(r)
    },
  }
}

const pagination = computed(() => ({
  page: page.value,
  pageSize: size.value,
  itemCount: total.value,
  showSizePicker: true,
  pageSizes: [20, 50, 100],
  simple: isMobile.value,
  prefix: ({ itemCount }: { itemCount: number | undefined }) => t('common.total', { n: itemCount ?? 0 }),
}))

defineExpose({ reload: load })
</script>

<template>
  <AsyncState
    :loading="loading && !rows.length"
    :error="error"
    :empty="!loading && !error && !rows.length"
    empty-hint=""
    path="/api/v1/admin/traffic/ledger"
    compact
    @retry="load"
  >
    <NDataTable
      remote
      size="small"
      :bordered="false"
      :class="{ 'm-no-thead': isMobile }"
      :columns="isMobile ? stackColumns(columns) : columns"
      :data="rows"
      :loading="loading"
      :row-key="(r: TrafficLedger) => `${r.kind}-${r.id}-${r.at}-${r.user_id}`"
      :row-props="rowProps"
      :pagination="pagination"
      :scroll-x="isMobile ? undefined : userId ? 920 : 1020"
      table-layout="fixed"
      @update:page="
        (p: number) => {
          page = p
          load()
        }
      "
      @update:page-size="
        (s: number) => {
          size = s
          page = 1
          load()
        }
      "
    />
  </AsyncState>

  <NModal
    v-model:show="detailOpen"
    preset="card"
    :title="detailTitle"
    style="width: min(780px, calc(100vw - 32px))"
  >
    <div v-if="selectedHour" class="flex flex-col gap-3">
      <div class="flex flex-wrap items-center gap-x-5 gap-y-1.5 rounded-lg border border-line bg-surface-2 px-3.5 py-2.5 text-[12.5px] text-ink-2">
        <span>
          {{ t('trf.totalCol') }}
          <b class="num ml-1 font-semibold text-ink">{{ formatBytes(selectedHour.raw_up + selectedHour.raw_down) }}</b>
        </span>
        <span>
          {{ t('trf.sum.up') }}
          <b class="num ml-1 font-semibold text-ink">{{ formatBytes(selectedHour.raw_up) }}</b>
        </span>
        <span>
          {{ t('trf.sum.down') }}
          <b class="num ml-1 font-semibold text-ink">{{ formatBytes(selectedHour.raw_down) }}</b>
        </span>
        <span>
          {{ t('trf.sum.billed') }}
          <b class="num ml-1 font-semibold text-ink">{{ formatBytes(selectedHour.billed_up + selectedHour.billed_down) }}</b>
        </span>
      </div>

      <AsyncState
        :loading="detailLoading && !detailRows.length"
        :error="detailError"
        :empty="!detailLoading && !detailError && !detailRows.length"
        empty-hint=""
        path="/api/v1/admin/traffic/ledger"
        compact
        @retry="selectedHour && loadHourDetail(selectedHour)"
      >
        <NDataTable
          size="small"
          :bordered="false"
          :class="{ 'm-no-thead': isMobile }"
          :columns="isMobile ? stackColumns(detailColumns) : detailColumns"
          :data="detailRows"
          :loading="detailLoading"
          :row-key="(r: TrafficLedger) => r.id"
          :max-height="420"
          :scroll-x="isMobile ? undefined : 680"
          table-layout="fixed"
        />
      </AsyncState>
    </div>
  </NModal>
</template>
