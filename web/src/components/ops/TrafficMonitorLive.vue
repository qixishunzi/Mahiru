<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NInput, NRadioButton, NRadioGroup, NSelect, NTag } from 'naive-ui'
import { ArrowDown, ArrowUp, Pause, Play, Search } from '@lucide/vue'
import { useEventStream } from '@/composables/useEventStream'
import { formatBytes, formatRate } from '@/utils/format'
import { siteCategory } from '@/utils/siteCategory'
import { liveRows, type Conn, type LiveRow } from './trafficLive'

// 流量监听 · 实时: the open connections of a monitored server, as its agent
// lists them every 5 s ("traffic.live"); rates are the bytes moved between
// two lists.
const props = defineProps<{ servers: { id: string; name: string; status: string }[] }>()
const { t } = useI18n()

interface Snap {
  at: number
  total: number
  conns: Conn[]
}

const serverId = ref<string>('')
watch(
  () => props.servers,
  (s) => {
    if (!s.some((x) => x.id === serverId.value)) serverId.value = s[0]?.id ?? ''
  },
  { immediate: true },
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

const current = computed(() => snaps.value[serverId.value])
const rows = computed<LiveRow[]>(() => {
  const s = current.value
  if (!s) return []
  const secs = s.prev ? Math.max(s.cur.at - s.prev.at, 1) : 5
  const q = query.value.trim().toLowerCase()
  const out = liveRows(s.cur.conns, s.prev?.conns, secs).filter(
    (c) => !q || [c.host, c.username, c.source, c.node].some((v) => (v ?? '').toLowerCase().includes(q)),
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
const server = computed(() => props.servers.find((s) => s.id === serverId.value))
const serverOptions = computed(() => props.servers.map((s) => ({ label: s.name, value: s.id })))

function age(start: number): string {
  const s = Math.max((current.value?.cur.at ?? clock.value) - start, 0)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const ss = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}
const dest = (r: LiveRow) => (r.port ? `${r.host}:${r.port}` : r.host)
</script>

<template>
  <div v-if="!servers.length" class="m-panel px-4 py-12 text-center text-[13px] text-ink-3">{{ t('tmon.live.noneOn') }}</div>
  <section v-else class="m-panel flex min-w-0 flex-col">
    <!-- phones: server + pause, then search, then sort, each on a full row -->
    <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
      <div class="flex w-full items-center gap-2 sm:w-auto">
        <NSelect v-model:value="serverId" :options="serverOptions" size="small" class="min-w-0 flex-1 sm:!w-[180px] sm:flex-none" />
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
      <span>{{ t('tmon.live.count', { n: current?.cur.total ?? 0 }) }}</span>
      <span class="num inline-flex items-center gap-0.5"><ArrowUp :size="13" class="text-ink-3" />{{ formatRate(totals.up) }}</span>
      <span class="num inline-flex items-center gap-0.5"><ArrowDown :size="13" class="text-ink-3" />{{ formatRate(totals.down) }}</span>
    </div>
    <div v-if="!current" class="flex items-center justify-center gap-2 px-4 py-12 text-[12.5px] text-ink-3">
      <span class="m-live-dot" />{{ server?.status === 'online' ? t('tmon.live.waiting') : t('tmon.live.offline') }}
    </div>
    <div v-else-if="!rows.length" class="px-4 py-12 text-center text-[12.5px] text-ink-3">{{ t('tmon.live.none') }}</div>
    <ul v-else class="divide-y divide-line">
      <li v-for="r in rows" :key="r.key" class="flex flex-col gap-1 px-4 py-2.5">
        <div class="flex min-w-0 items-center gap-2">
          <span class="mono min-w-0 flex-1 truncate text-[13px] font-medium" :title="dest(r)">{{ dest(r) }}</span>
          <NTag v-if="r.count > 1" size="tiny" :bordered="false">{{ t('tmon.live.conns', { n: r.count }) }}</NTag>
          <NTag v-if="r.network === 'udp'" size="tiny" :bordered="false" type="info">UDP</NTag>
          <NTag size="tiny" :bordered="false">{{ t('tmon.cat.' + siteCategory(r.host)) }}</NTag>
        </div>
        <div class="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[12px] text-ink-2">
          <span class="font-medium text-ink-1">{{ r.username || '—' }}</span>
          <NTag v-if="r.admin" size="tiny" :bordered="false" type="warning">{{ t('tmon.adminTag') }}</NTag>
          <span v-if="r.source" class="mono text-ink-3">{{ r.source }}</span>
          <span class="min-w-0 truncate">{{ r.node || '—' }} → {{ r.outbound || t('tmon.live.direct') }}</span>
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
