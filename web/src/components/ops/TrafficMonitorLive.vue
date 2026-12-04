<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NRadioButton, NRadioGroup, NSelect, NTag } from 'naive-ui'
import { ArrowDown, ArrowUp, Pause, Play, Search } from '@lucide/vue'
import { useEventStream } from '@/composables/useEventStream'
import { formatBytes, formatRate } from '@/utils/format'
import { siteCategory } from '@/utils/siteCategory'
import { liveRows, liveUsers, type Conn, type LiveRow } from './trafficLive'

// 流量监听 · 实时: the open connections on monitored servers, as their agents
// list them every 5 s ("traffic.live"); rates are the bytes moved between
// two lists. Narrowed to one server, one user, or both: a user often uses
// nodes on several servers at once.
const props = defineProps<{ servers: { id: string; name: string; status: string }[] }>()
const { t } = useI18n()

interface Snap {
  at: number
  total: number
  conns: Conn[]
}

// '' = every monitored server / every user
const serverId = ref<string>('')
const userId = ref<string>('')
watch(
  () => props.servers,
  (s) => {
    if (serverId.value && !s.some((x) => x.id === serverId.value)) serverId.value = ''
  },
)
const paused = ref(false)
const query = ref('')
const sort = ref<'bytes' | 'rate' | 'new'>('bytes')
const snaps = shallowRef<Record<string, { cur: Snap; prev?: Snap }>>({})
const clock = ref(Math.floor(Date.now() / 1000))

useEventStream(['traffic.live'], (ev) => {
  const d = ev.data as unknown as { server_id: string } & Snap
  if (!d?.server_id) return
  clock.value = Math.floor(Date.now() / 1000)
  if (paused.value) return
  const old = snaps.value[d.server_id]
  snaps.value = { ...snaps.value, [d.server_id]: { cur: { at: d.at, total: d.total, conns: d.conns ?? [] }, prev: old?.cur } }
})

// the snapshots of the chosen servers (all monitored ones when none is chosen)
const shown = computed(() =>
  props.servers.filter((x) => !serverId.value || x.id === serverId.value).flatMap((x) => {
    const s = snaps.value[x.id]
    return s ? [{ id: x.id, ...s }] : []
  }),
)
const current = computed(() => (shown.value.length ? shown.value : null))
const latestAt = computed(() => Math.max(0, ...shown.value.map((s) => s.cur.at)))
const userOf = (c: Conn) => c.user_id || c.username || ''
const rows = computed<LiveRow[]>(() => {
  const q = query.value.trim().toLowerCase()
  const out = liveRows(
    shown.value.map((s) => ({
      server_id: s.id,
      cur: userId.value ? s.cur.conns.filter((c) => userOf(c) === userId.value) : s.cur.conns,
      prev: s.prev?.conns,
      secs: s.prev ? Math.max(s.cur.at - s.prev.at, 1) : 5,
    })),
  ).filter(
    (c) =>
      !q ||
      [c.host, c.username, ...c.sources, ...c.routes.map((r) => r.node), serverName(c.server_id)].some((v) =>
        (v ?? '').toLowerCase().includes(q),
      ),
  )
  if (sort.value === 'rate') out.sort((a, b) => b.upRate + b.downRate - (a.upRate + a.downRate))
  else if (sort.value === 'new') out.sort((a, b) => b.start - a.start)
  else out.sort((a, b) => b.up + b.down - (a.up + a.down))
  return out
})
const totals = computed(() => ({
  up: rows.value.reduce((s, r) => s + r.upRate, 0),
  down: rows.value.reduce((s, r) => s + r.downRate, 0),
}))
// all connections: the agents' totals (they send at most the largest few hundred); one user: theirs
const connCount = computed(() =>
  userId.value ? rows.value.reduce((n, r) => n + r.count, 0) : shown.value.reduce((n, s) => n + s.cur.total, 0),
)
const serverName = (id: string) => props.servers.find((s) => s.id === id)?.name ?? ''
const serverOptions = computed(() => [
  { label: t('tmon.live.allServers'), value: '' },
  ...props.servers.map((s) => ({ label: s.name, value: s.id })),
])
// users online on the chosen servers; the chosen user stays listed when they go offline
const pickedName = ref('')
const userOptions = computed(() => {
  const us = liveUsers(shown.value.map((s) => s.cur.conns))
  if (userId.value && !us.some((u) => u.id === userId.value)) us.unshift({ id: userId.value, name: pickedName.value || userId.value, admin: false })
  return [{ label: t('tmon.live.allUsers'), value: '' }, ...us.map((u) => ({ label: u.name, value: u.id }))]
})
watch(userId, (id) => {
  pickedName.value = userOptions.value.find((o) => o.value === id)?.label ?? ''
})
const anyOnline = computed(() => props.servers.some((s) => (!serverId.value || s.id === serverId.value) && s.status === 'online'))

function age(start: number): string {
  const s = Math.max((latestAt.value || clock.value) - start, 0)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const ss = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}
const dest = (r: LiveRow) => (r.port ? `${r.host}:${r.port}` : r.host)
const net = (r: LiveRow) => (r.networks.length > 1 ? 'TCP/UDP' : r.networks[0] === 'udp' ? 'UDP' : '')
const route = (x: { node: string; outbound: string }) => `${x.node || '—'} → ${x.outbound || t('tmon.live.direct')}`
</script>

<template>
  <div v-if="!servers.length" class="m-panel px-4 py-12 text-center text-[13px] text-ink-3">{{ t('tmon.live.noneOn') }}</div>
  <section v-else class="m-panel flex min-w-0 flex-col">
    <!-- phones: server + pause, then search, then sort, each on a full row -->
    <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
      <div class="flex w-full items-center gap-2 sm:w-auto">
        <NSelect v-model:value="serverId" :options="serverOptions" size="small" class="min-w-0 flex-1 sm:!w-[170px] sm:flex-none" />
        <NSelect
          v-model:value="userId"
          :options="userOptions"
          size="small"
          filterable
          class="min-w-0 flex-1 sm:!w-[150px] sm:flex-none"
        />
        <NButton size="small" class="sm:!hidden" @click="paused = !paused">
          <template #icon>
            <Play v-if="paused" :size="14" />
            <Pause v-else :size="14" />
          </template>
          {{ paused ? t('tmon.live.resume') : t('tmon.live.pause') }}
        </NButton>
      </div>
      <NInput v-model:value="query" size="small" clearable :placeholder="t('tmon.live.search')" class="w-full sm:!w-[240px]">
        <template #prefix><Search :size="14" class="text-ink-3" /></template>
      </NInput>
      <NRadioGroup v-model:value="sort" size="small">
        <NRadioButton value="bytes">{{ t('tmon.live.sortBytes') }}</NRadioButton>
        <NRadioButton value="rate">{{ t('tmon.live.sortRate') }}</NRadioButton>
        <NRadioButton value="new">{{ t('tmon.live.sortNew') }}</NRadioButton>
      </NRadioGroup>
      <NButton size="small" class="ml-auto !hidden sm:!inline-flex" @click="paused = !paused">
        <template #icon>
          <Play v-if="paused" :size="14" />
          <Pause v-else :size="14" />
        </template>
        {{ paused ? t('tmon.live.resume') : t('tmon.live.pause') }}
      </NButton>
    </header>
    <div class="flex items-center gap-3 px-4 py-2 text-[12.5px] text-ink-2">
      <span>{{ t('tmon.live.count', { n: connCount }) }}</span>
      <span class="num inline-flex items-center gap-0.5"><ArrowUp :size="13" class="text-ink-3" />{{ formatRate(totals.up) }}</span>
      <span class="num inline-flex items-center gap-0.5"><ArrowDown :size="13" class="text-ink-3" />{{ formatRate(totals.down) }}</span>
    </div>
    <div v-if="!current" class="flex items-center justify-center gap-2 px-4 py-12 text-[12.5px] text-ink-3">
      <span class="m-live-dot" />{{ anyOnline ? t('tmon.live.waiting') : t('tmon.live.offline') }}
    </div>
    <div v-else-if="!rows.length" class="px-4 py-12 text-center text-[12.5px] text-ink-3">{{ t('tmon.live.none') }}</div>
    <ul v-else class="divide-y divide-line">
      <li v-for="r in rows" :key="r.key" class="flex flex-col gap-1 px-4 py-2.5">
        <div class="flex min-w-0 items-center gap-2">
          <span class="mono min-w-0 flex-1 truncate text-[13px] font-medium" :title="dest(r)">{{ dest(r) }}</span>
          <NTag v-if="r.count > 1" size="tiny" :bordered="false">{{ t('tmon.live.conns', { n: r.count }) }}</NTag>
          <NTag v-if="net(r)" size="tiny" :bordered="false" type="info">{{ net(r) }}</NTag>
          <NTag size="tiny" :bordered="false">{{ t('tmon.cat.' + siteCategory(r.host)) }}</NTag>
        </div>
        <div class="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[12px] text-ink-2">
          <span class="font-medium text-ink-1">{{ r.username || '—' }}</span>
          <NTag v-if="r.admin" size="tiny" :bordered="false" type="warning">{{ t('tmon.adminTag') }}</NTag>
          <span v-if="r.sources.length" class="mono text-ink-3" :title="r.sources.join(' ')">
            {{ r.sources[0] }}<template v-if="r.sources.length > 1"> +{{ r.sources.length - 1 }}</template>
          </span>
          <span v-if="!serverId" class="text-ink-3">{{ serverName(r.server_id) }}</span>
          <span v-for="(x, i) in r.routes" :key="i" class="min-w-0 truncate">{{ route(x) }}</span>
        </div>
        <div class="num flex flex-wrap items-center gap-x-3 text-[12px] text-ink-3">
          <span>{{ age(r.start) }}</span>
          <span>↑ {{ formatBytes(r.up) }} ↓ {{ formatBytes(r.down) }}</span>
          <span v-if="r.upRate + r.downRate > 0" class="text-ink-2">{{ formatRate(r.upRate + r.downRate) }}</span>
        </div>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.m-live-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: var(--m-success);
  animation: m-pulse 1.6s ease-in-out infinite;
}
@keyframes m-pulse {
  0%,
  100% {
    opacity: 0.25;
  }
  50% {
    opacity: 1;
  }
}
</style>
