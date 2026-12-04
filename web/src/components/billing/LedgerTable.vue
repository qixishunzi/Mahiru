<script setup lang="ts">
import { computed, h, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NDataTable, NTag, type DataTableColumns } from 'naive-ui'
import type { TrafficLedger } from '@/api/types'
import { usersApi } from '@/api/users'
import { formatBytes, formatDate, parseDate } from '@/utils/format'
import { enumLabel } from '@/utils/labels'
import { useBreakpoint } from '@/composables/useBreakpoint'
import AsyncState from '@/components/common/AsyncState.vue'
import RefLink from '@/components/common/RefLink.vue'
import TimeText from '@/components/common/TimeText.vue'
import { stackColumns } from '@/utils/stackColumns'

// Paginated view of the append-only billing journal (GET /traffic/ledger).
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

async function load() {
  const my = ++seq
  loading.value = true
  error.value = null
  try {
    const r = await usersApi.ledger({
      user_id: props.userId || undefined,
      entitlement_id: props.entitlementId || undefined,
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
    void load()
  },
  { immediate: true },
)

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

function hourCell(at: string) {
  const d = parseDate(at)
  if (!d) return '—'
  const hm = (x: Date) => `${String(x.getHours()).padStart(2, '0')}:00`
  return h('span', { class: 'num inline-flex flex-col leading-tight' }, [
    h('span', formatDate(d)),
    h('span', { class: 'text-[12px] text-ink-3' }, `${hm(d)}–${hm(new Date(d.getTime() + 3600_000))}`),
  ])
}

const columns = computed<DataTableColumns<TrafficLedger>>(() => {
  const cols: DataTableColumns<TrafficLedger> = [
    // usage rows hold an hour's traffic: date and hour range; others: the moment
    { key: 'at', title: t('fields.at'), width: 132, render: (r) => (r.kind === 'usage' ? hourCell(r.at) : h(TimeText, { value: r.at, mode: 'both' })) },
    {
      key: 'kind',
      title: t('fields.kind'),
      width: 72,
      render: (r) => h(NTag, { size: 'small', bordered: false, type: KIND_TONE[r.kind] ?? 'default' }, () => enumLabel(r.kind)),
    },
  ]
  if (!props.userId) {
    cols.push({ key: 'user_id', title: t('fields.user_id'), width: 110, render: (r) => h(RefLink, { resource: 'users', id: r.user_id }) })
  }
  cols.push(
    { key: 'node_id', title: t('fields.node_id'), width: 120, render: (r) => h(RefLink, { resource: 'nodes', id: r.node_id || null }) },
    { key: 'raw', title: t('trf.raw'), width: 150, render: (r) => pair(r.raw_up, r.raw_down) },
    { key: 'billed', title: t('trf.billedCol'), width: 150, render: (r) => pair(r.billed_up, r.billed_down) },
    {
      key: 'note',
      title: t('fields.remark'),
      minWidth: 100,
      render: (r) => h('span', { class: 'block truncate text-ink-2', title: r.note }, r.note || '—'),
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
      :columns="isMobile ? stackColumns(columns) : columns"
      :data="rows"
      :loading="loading"
      :row-key="(r: TrafficLedger) => r.id"
      :pagination="pagination"
      :scroll-x="isMobile ? undefined : 900"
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
</template>
