<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NDataTable, NInput, NRadioButton, NRadioGroup, NSelect, NTag, type DataTableColumns } from 'naive-ui'
import { Search } from '@lucide/vue'
import { adminApi } from '@/api'
import { usePolling } from '@/composables/useAsync'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { formatBytes, formatNumber } from '@/utils/format'
import { reportError } from '@/services/feedback'
import { SITE_CATEGORIES, siteCategory, type SiteCategory } from '@/utils/siteCategory'
import TimeText from '@/components/common/TimeText.vue'
import RefSelect from '@/components/resource/RefSelect.vue'

// 流量监听 · 历史: who reached which sites through which node (hourly records).
interface Row {
  user_id?: string
  username?: string
  admin?: boolean
  node_id?: string
  node?: string
  hour?: string
  host?: string
  port?: number
  network?: string
  up: number
  down: number
  conns: number
  users?: number
  hosts?: number
  last: string
}
interface Result {
  rows: Row[]
  total: Row
  /** days of records the panel keeps (site settings) */
  retain_days?: number
}

const { t } = useI18n()
const { isMobile } = useBreakpoint()
const range = ref<'today' | '7d' | '15d' | '30d'>('today')
const tab = ref<'overview' | 'sites' | 'users' | 'nodes'>('overview')
const serverId = ref<string | null>(null)
const nodeId = ref<string | null>(null)
const userId = ref<string | null>(null)
const category = ref<SiteCategory | null>(null)
const q = ref('')

const hosts = ref<Row[]>([])
const nodes = ref<Row[]>([])
const hours = ref<Row[]>([])
const users = ref<Row[]>([])
const total = ref<Row | null>(null)
const loading = ref(false)
const retainDays = ref(0)
const rangeDays = computed(() => ({ today: 1, '7d': 7, '15d': 15, '30d': 30 })[range.value])
// the range reaches past what is kept: say so above the results
const shortRetention = computed(() => retainDays.value > 0 && rangeDays.value > retainDays.value)

function span() {
  const to = new Date()
  const from = new Date(to)
  if (range.value === 'today') from.setHours(0, 0, 0, 0)
  else from.setTime(to.getTime() - ({ '7d': 7, '15d': 15, '30d': 30 } as const)[range.value] * 86400_000)
  return { from: from.toISOString(), to: to.toISOString() }
}
const get = (group: string, limit = 500) =>
  adminApi.get<Result>('/traffic-monitor', {
    group,
    ...span(),
    server_id: serverId.value ?? undefined,
    node_id: nodeId.value ?? undefined,
    user_id: userId.value ?? undefined,
    q: q.value.trim() || undefined,
    limit,
  })

let seq = 0
async function load(silent = false) {
  const my = ++seq
  if (!silent) loading.value = true
  try {
    if (tab.value === 'users') {
      const r = await get('user', 200)
      if (my !== seq) return
      users.value = r.rows
      total.value = r.total
      retainDays.value = r.retain_days ?? 0
    } else if (tab.value === 'nodes') {
      const r = await get('node', 200)
      if (my !== seq) return
      nodes.value = r.rows
      total.value = r.total
      retainDays.value = r.retain_days ?? 0
    } else {
      const [hr, nr, tr] = await Promise.all([get('host'), get('node', 100), get('hour')])
      if (my !== seq) return
      hosts.value = hr.rows
      nodes.value = nr.rows
      hours.value = tr.rows
      total.value = hr.total
      retainDays.value = hr.retain_days ?? 0
    }
  } catch (e) {
    if (!silent) reportError(e)
  } finally {
    if (my === seq) loading.value = false
  }
}
watch([range, tab, serverId, nodeId, userId], () => void load(), { immediate: true })
let timer: ReturnType<typeof setTimeout> | null = null
watch(q, () => {
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => void load(), 300)
})
usePolling(() => void load(true), 60_000)

// ---- overview ----
const siteRows = computed(() => hosts.value.filter((r) => !category.value || siteCategory(r.host ?? '') === category.value))
const share = (part: number, all: number) => (all > 0 ? `${((part / all) * 100).toFixed(part / all < 0.1 ? 1 : 0)}%` : '—')
const byCategory = computed(() => {
  const m = new Map<SiteCategory, number>()
  for (const r of hosts.value) {
    const c = siteCategory(r.host ?? '')
    m.set(c, (m.get(c) ?? 0) + r.conns)
  }
  const all = [...m.values()].reduce((a, b) => a + b, 0)
  return [...m.entries()].sort((a, b) => b[1] - a[1]).map(([c, n]) => ({ key: c, label: t('tmon.cat.' + c), n, all }))
})
const byNode = computed(() => {
  const all = nodes.value.reduce((a, r) => a + r.conns, 0)
  return nodes.value
    .slice()
    .sort((a, b) => b.conns - a.conns)
    .slice(0, 8)
    .map((r) => ({ key: r.node_id ?? '', label: r.node || r.node_id || '—', n: r.conns, all }))
})
// visits per hour of the day (local time)
const perHour = computed(() => {
  const a = Array.from({ length: 24 }, () => 0)
  for (const r of hours.value) if (r.hour) a[new Date(r.hour).getHours()] += r.conns
  return a
})
const peak = computed(() => {
  const a = perHour.value
  const max = Math.max(...a)
  if (max <= 0) return null
  const hr = a.indexOf(max)
  return { label: `${String(hr).padStart(2, '0')}:00–${String((hr + 1) % 24).padStart(2, '0')}:00`, n: max }
})
const hourMax = computed(() => Math.max(...perHour.value, 1))
const categoryOptions = computed(() => SITE_CATEGORIES.map((c) => ({ label: t('tmon.cat.' + c), value: c })))

// ---- phone list: one compact entry per row ----
interface Line {
  key: string
  label: string
  mono?: boolean
  tag?: string
  admin?: boolean
  pick?: () => void
  meta: string[]
  r: Row
}
function pickUser(id: string | undefined) {
  userId.value = id ?? null
  tab.value = 'sites'
}
function pickNode(id: string | undefined) {
  nodeId.value = id ?? null
  tab.value = 'sites'
}

const lines = computed<Line[]>(() => {
  const n = (v: number | undefined) => formatNumber(v ?? 0)
  if (tab.value === 'users')
    return users.value.map((r) => ({
      key: r.user_id ?? '',
      label: r.username || r.user_id || '—',
      admin: r.admin,
      pick: () => pickUser(r.user_id),
      meta: [t('tmon.visitsN', { n: n(r.conns) }), t('tmon.hostsN', { n: n(r.hosts) })],
      r,
    }))
  if (tab.value === 'nodes')
    return nodes.value.map((r) => ({
      key: r.node_id ?? '',
      label: r.node || r.node_id || '—',
      pick: () => pickNode(r.node_id),
      meta: [t('tmon.visitsN', { n: n(r.conns) }), t('tmon.usersN', { n: n(r.users) }), t('tmon.hostsN', { n: n(r.hosts) })],
      r,
    }))
  const src = tab.value === 'overview' ? siteRows.value.slice(0, 20) : siteRows.value.slice(0, 200)
  return src.map((r) => ({
    key: `${r.host}|${r.port}|${r.network}`,
    label: r.port ? `${r.host}:${r.port}` : (r.host ?? '—'),
    mono: true,
    tag: t('tmon.cat.' + siteCategory(r.host ?? '')),
    meta: [t('tmon.visitsN', { n: n(r.conns) }), t('tmon.usersN', { n: n(r.users) })],
    r,
  }))
})

// ---- tables ----
const traffic = (r: Row) =>
  h('span', { class: 'num' }, [
    h('span', { class: 'text-ink' }, formatBytes(r.up + r.down)),
    h('span', { class: 'ml-2 text-[12px] text-ink-3' }, `↑${formatBytes(r.up)} ↓${formatBytes(r.down)}`),
  ])
const num = (v: number | undefined) => h('span', { class: 'num' }, formatNumber(v ?? 0))
const last = { key: 'last', title: () => t('tmon.last'), width: 110, render: (r: Row) => h(TimeText, { value: r.last }) }
const siteColumns = computed<DataTableColumns<Row>>(() => [
  {
    key: 'host',
    title: t('tmon.destination'),
    minWidth: 240,
    render: (r) =>
      h('span', { class: 'inline-flex min-w-0 items-center gap-1.5' }, [
        h('span', { class: 'mono truncate text-[12.5px]' }, r.port ? `${r.host}:${r.port}` : r.host),
        h(NTag, { size: 'tiny', bordered: false }, () => t('tmon.cat.' + siteCategory(r.host ?? ''))),
      ]),
  },
  { key: 'conns', title: t('tmon.visits'), width: 90, render: (r) => num(r.conns) },
  { key: 'bytes', title: t('tmon.traffic'), minWidth: 190, render: traffic },
  { key: 'users', title: t('tmon.users'), width: 80, render: (r) => num(r.users) },
  last,
])
const userColumns = computed<DataTableColumns<Row>>(() => [
  {
    key: 'user',
    title: t('tmon.user'),
    minWidth: 150,
    render: (r) =>
      h('span', { class: 'inline-flex items-center gap-1.5' }, [
        h('button', { type: 'button', class: 'm-link', onClick: () => pickUser(r.user_id) }, r.username || r.user_id || '—'),
        r.admin ? h(NTag, { size: 'tiny', bordered: false, type: 'warning' }, () => t('tmon.adminTag')) : null,
      ]),
  },
  { key: 'conns', title: t('tmon.visits'), width: 90, render: (r) => num(r.conns) },
  { key: 'bytes', title: t('tmon.traffic'), minWidth: 190, render: traffic },
  { key: 'hosts', title: t('tmon.hosts'), width: 90, render: (r) => num(r.hosts) },
  last,
])
const nodeColumns = computed<DataTableColumns<Row>>(() => [
  {
    key: 'node',
    title: t('tmon.node'),
    minWidth: 180,
    render: (r) => h('button', { type: 'button', class: 'm-link', onClick: () => pickNode(r.node_id) }, r.node || r.node_id || '—'),
  },
  { key: 'conns', title: t('tmon.visits'), width: 90, render: (r) => num(r.conns) },
  { key: 'bytes', title: t('tmon.traffic'), minWidth: 190, render: traffic },
  { key: 'users', title: t('tmon.users'), width: 80, render: (r) => num(r.users) },
  { key: 'hosts', title: t('tmon.hosts'), width: 90, render: (r) => num(r.hosts) },
  last,
])
</script>

<template>
  <div class="flex flex-col gap-3">
    <NRadioGroup v-model:value="range" size="small" class="self-start">
      <NRadioButton value="today">{{ t('tmon.today') }}</NRadioButton>
      <NRadioButton value="7d">{{ t('tmon.days7') }}</NRadioButton>
      <NRadioButton value="15d">{{ t('tmon.days15') }}</NRadioButton>
      <NRadioButton value="30d">{{ t('tmon.days30') }}</NRadioButton>
    </NRadioGroup>
    <div class="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap sm:items-center">
      <div class="min-w-0 sm:w-[160px]">
        <RefSelect v-model="serverId" resource="servers" size="small" :placeholder="t('tmon.allServers')" />
      </div>
      <div class="min-w-0 sm:w-[160px]">
        <RefSelect v-model="nodeId" resource="nodes" size="small" :placeholder="t('tmon.allNodes')" />
      </div>
      <div class="min-w-0 sm:w-[160px]">
        <RefSelect v-model="userId" resource="users" size="small" :placeholder="t('tmon.allUsers')" />
      </div>
      <NSelect v-model:value="category" :options="categoryOptions" clearable size="small" class="min-w-0 sm:!w-[130px]" :placeholder="t('tmon.allTypes')" />
      <NInput v-model:value="q" size="small" clearable :placeholder="t('tmon.searchHost')" class="col-span-2 sm:!w-[180px]">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
    </div>

    <NAlert v-if="shortRetention" type="info" :show-icon="false" class="text-[12.5px]">
      {{ t('tmon.retainOnly', { n: retainDays }) }}
    </NAlert>

    <NRadioGroup v-model:value="tab" size="small" class="self-start">
      <NRadioButton value="overview">{{ t('tmon.tabOverview') }}</NRadioButton>
      <NRadioButton value="sites">{{ t('tmon.tabSites') }}</NRadioButton>
      <NRadioButton value="users">{{ t('tmon.tabUsers') }}</NRadioButton>
      <NRadioButton value="nodes">{{ t('tmon.tabNodes') }}</NRadioButton>
    </NRadioGroup>

    <template v-if="tab === 'overview'">
      <div class="grid grid-cols-2 gap-3 lg:grid-cols-5">
        <div class="m-panel px-4 py-3">
          <div class="m-eyebrow">{{ t('tmon.visits') }}</div>
          <div class="num mt-1 text-[22px] font-semibold">{{ formatNumber(total?.conns ?? 0) }}</div>
        </div>
        <div class="m-panel px-4 py-3">
          <div class="m-eyebrow">{{ t('tmon.sites') }}</div>
          <div class="num mt-1 text-[22px] font-semibold">{{ formatNumber(total?.hosts ?? 0) }}</div>
        </div>
        <div class="m-panel px-4 py-3">
          <div class="m-eyebrow">{{ t('tmon.peak') }}</div>
          <div class="num mt-1 text-[20px] font-semibold">{{ peak?.label ?? '—' }}</div>
          <div v-if="peak" class="text-[12px] text-ink-3">{{ t('tmon.peakVisits', { n: formatNumber(peak.n) }) }}</div>
        </div>
        <div class="m-panel px-4 py-3">
          <div class="m-eyebrow">{{ t('tmon.activeUsers') }}</div>
          <div class="num mt-1 text-[22px] font-semibold">{{ formatNumber(total?.users ?? 0) }}</div>
        </div>
        <div class="m-panel col-span-2 px-4 py-3 lg:col-span-1">
          <div class="m-eyebrow">{{ t('tmon.traffic') }}</div>
          <div class="num mt-1 text-[22px] font-semibold">{{ formatBytes((total?.up ?? 0) + (total?.down ?? 0)) }}</div>
          <div class="num text-[12px] text-ink-3">↑ {{ formatBytes(total?.up ?? 0) }} · ↓ {{ formatBytes(total?.down ?? 0) }}</div>
        </div>
      </div>

      <div class="grid grid-cols-1 gap-3 lg:grid-cols-2">
        <section class="m-panel px-4 py-3">
          <div class="mb-2 text-[13.5px] font-semibold">{{ t('tmon.byNode') }}</div>
          <div v-if="!byNode.length" class="py-6 text-center text-[12.5px] text-ink-3">{{ t('tmon.empty') }}</div>
          <div v-for="r in byNode" :key="r.key" class="mb-2">
            <div class="flex items-center justify-between gap-2 text-[12.5px]">
              <span class="truncate">{{ r.label }}</span><span class="num text-ink-3">{{ share(r.n, r.all) }}</span>
            </div>
            <div class="mt-1 h-1.5 rounded-full bg-surface-3">
              <div class="h-1.5 rounded-full bg-brand" :style="{ width: share(r.n, r.all) }" />
            </div>
          </div>
        </section>
        <section class="m-panel px-4 py-3">
          <div class="mb-2 text-[13.5px] font-semibold">{{ t('tmon.byType') }}</div>
          <div v-if="!byCategory.length" class="py-6 text-center text-[12.5px] text-ink-3">{{ t('tmon.empty') }}</div>
          <div v-for="r in byCategory" :key="r.key" class="mb-2">
            <div class="flex items-center justify-between gap-2 text-[12.5px]">
              <button type="button" class="m-link truncate" @click="category = r.key">{{ r.label }}</button>
              <span class="num text-ink-3">{{ share(r.n, r.all) }}</span>
            </div>
            <div class="mt-1 h-1.5 rounded-full bg-surface-3">
              <div class="h-1.5 rounded-full bg-brand" :style="{ width: share(r.n, r.all) }" />
            </div>
          </div>
        </section>
      </div>

      <section class="m-panel px-4 py-3">
        <div class="mb-3 text-[13.5px] font-semibold">{{ t('tmon.byHour') }}</div>
        <div class="flex h-[110px] items-end gap-[3px]">
          <div v-for="(n, hr) in perHour" :key="hr" class="flex flex-1 flex-col items-center gap-1" :title="`${hr}:00 · ${formatNumber(n)}`">
            <div class="w-full rounded-t-sm bg-brand/80" :style="{ height: `${Math.max((n / hourMax) * 90, n ? 3 : 1)}px` }" />
            <span class="num text-[10px] text-ink-3">{{ hr % 3 === 0 ? hr : '' }}</span>
          </div>
        </div>
      </section>

      <section class="m-panel overflow-hidden">
        <div class="px-4 pt-3 text-[13.5px] font-semibold">{{ t('tmon.topSites') }}</div>
        <ul v-if="isMobile" class="m-0 list-none divide-y divide-line p-0">
          <li v-if="!lines.length" class="py-8 text-center text-[12.5px] text-ink-3">{{ loading ? '…' : t('tmon.empty') }}</li>
          <li v-for="l in lines" :key="l.key" class="px-4 py-2.5">
            <div class="flex min-w-0 items-center gap-2">
              <button v-if="l.pick" type="button" class="m-link min-w-0 truncate text-left text-[13px]" @click="l.pick">{{ l.label }}</button>
              <span v-else class="min-w-0 truncate text-[12.5px]" :class="l.mono && 'mono'">{{ l.label }}</span>
              <NTag v-if="l.tag" size="tiny" :bordered="false" class="flex-none">{{ l.tag }}</NTag>
              <NTag v-if="l.admin" size="tiny" :bordered="false" type="warning" class="flex-none">{{ t('tmon.adminTag') }}</NTag>
              <span class="num ml-auto flex-none text-[13px]">{{ formatBytes(l.r.up + l.r.down) }}</span>
            </div>
            <div class="num mt-0.5 flex flex-wrap items-center gap-x-3 text-[12px] text-ink-3">
              <span v-for="m in l.meta" :key="m">{{ m }}</span>
              <span>↑{{ formatBytes(l.r.up) }} ↓{{ formatBytes(l.r.down) }}</span>
              <TimeText :value="l.r.last" class="ml-auto" />
            </div>
          </li>
        </ul>
        <NDataTable
          v-else
          size="small"
          :bordered="false"
          :columns="siteColumns"
          :data="siteRows.slice(0, 20)"
          :loading="loading"
          :row-key="(r: Row) => `${r.host}|${r.port}|${r.network}`"
          :scroll-x="700"
        />
      </section>
    </template>

    <section v-else class="m-panel overflow-hidden">
      <ul v-if="isMobile" class="m-0 list-none divide-y divide-line p-0">
        <li v-if="!lines.length" class="py-8 text-center text-[12.5px] text-ink-3">{{ loading ? '…' : t('tmon.empty') }}</li>
        <li v-for="l in lines" :key="l.key" class="px-4 py-2.5">
          <div class="flex min-w-0 items-center gap-2">
            <button v-if="l.pick" type="button" class="m-link min-w-0 truncate text-left text-[13px]" @click="l.pick">{{ l.label }}</button>
            <span v-else class="min-w-0 truncate text-[12.5px]" :class="l.mono && 'mono'">{{ l.label }}</span>
            <NTag v-if="l.tag" size="tiny" :bordered="false" class="flex-none">{{ l.tag }}</NTag>
            <NTag v-if="l.admin" size="tiny" :bordered="false" type="warning" class="flex-none">{{ t('tmon.adminTag') }}</NTag>
            <span class="num ml-auto flex-none text-[13px]">{{ formatBytes(l.r.up + l.r.down) }}</span>
          </div>
          <div class="num mt-0.5 flex flex-wrap items-center gap-x-3 text-[12px] text-ink-3">
            <span v-for="m in l.meta" :key="m">{{ m }}</span>
            <span>↑{{ formatBytes(l.r.up) }} ↓{{ formatBytes(l.r.down) }}</span>
            <TimeText :value="l.r.last" class="ml-auto" />
          </div>
        </li>
      </ul>
      <NDataTable
        v-else-if="tab === 'sites'"
        size="small"
        :bordered="false"
        :columns="siteColumns"
        :data="siteRows"
        :loading="loading"
        :row-key="(r: Row) => `${r.host}|${r.port}|${r.network}`"
        :pagination="{ pageSize: 30 }"
        :scroll-x="700"
      />
      <NDataTable
        v-else-if="tab === 'users'"
        size="small"
        :bordered="false"
        :columns="userColumns"
        :data="users"
        :loading="loading"
        :row-key="(r: Row) => r.user_id ?? ''"
        :scroll-x="640"
      />
      <NDataTable
        v-else
        size="small"
        :bordered="false"
        :columns="nodeColumns"
        :data="nodes"
        :loading="loading"
        :row-key="(r: Row) => r.node_id ?? ''"
        :scroll-x="700"
      />
    </section>
  </div>
</template>
