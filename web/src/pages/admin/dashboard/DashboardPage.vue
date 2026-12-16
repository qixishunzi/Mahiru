<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDown, ArrowUp } from '@lucide/vue'
import type { AgentTask, AlertEvent, DashboardSummary } from '@/api/types'
import { dashboardApi, taskApi, type TrafficRateEvent } from '@/api/ops'
import { useAsync, usePolling } from '@/composables/useAsync'
import { useEventStream } from '@/composables/useEventStream'
import { useUiStore } from '@/stores/ui'
import { useRefStore } from '@/stores/refs'
import { formatBytes, formatNumber, formatRate } from '@/utils/format'
import PageHeader from '@/components/common/PageHeader.vue'
import AsyncState from '@/components/common/AsyncState.vue'
import StatCard from '@/components/common/StatCard.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import TimeText from '@/components/common/TimeText.vue'
import RefLink from '@/components/common/RefLink.vue'
import { LazyChart } from '@/components/charts/LazyChart'
import { dailyBarsOption } from '@/components/charts/options'
import TaskProgress from '@/components/ops/TaskProgress.vue'
import TaskDetailDrawer from '@/components/ops/TaskDetailDrawer.vue'
import DashboardUsers from '@/components/ops/DashboardUsers.vue'
import { useLiveTasks } from '@/components/ops/useLiveTasks'
import { refKindResource, isTaskTerminal } from '@/components/ops/metrics'
import { attentionItems, quotaTone, type QuotaTone } from '@/components/ops/attention'
import { taskKindLabel } from '@/components/ops/labels'

const { t } = useI18n()
const ui = useUiStore()
const refStore = useRefStore()

// --- summary -------------------------------------------------------------------
const summary = useAsync<DashboardSummary>(
  // the summary's ranking / recent_tasks fields are unused here (rankings live in 流量统计)
  (signal) => dashboardApi.summary('24h', signal, { lite: true }),
  { keepData: true },
)

// --- recent tasks (GET /tasks) with live progress ------------------------------------
const tasks = useAsync((signal) => taskApi.list({ page_size: 6, sort: 'created_at', order: 'desc' }, signal), { keepData: true })
const { merge: mergeTask } = useLiveTasks((ev) => {
  if ((ev.kind && (ev.status === 'queued' || ev.status === 'dispatched')) || isTaskTerminal(ev.status)) scheduleTasks()
})
let tasksTimer: ReturnType<typeof setTimeout> | null = null
function scheduleTasks() {
  if (tasksTimer) return
  tasksTimer = setTimeout(() => {
    tasksTimer = null
    void tasks.reload()
  }, 1500)
}
const recentTasks = computed<AgentTask[]>(() => (tasks.data.value?.items ?? []).map(mergeTask))
const drawerShow = ref(false)
const drawerTask = shallowRef<AgentTask | null>(null)
function openTask(task: AgentTask) {
  drawerTask.value = task
  drawerShow.value = true
}

// --- live stream ----------------------------------------------------------------------
const liveRate = ref<{ up: number; down: number } | null>(null)
let summaryTimer: ReturnType<typeof setTimeout> | null = null
let alertTimer: ReturnType<typeof setTimeout> | null = null
function scheduleSummary() {
  if (summaryTimer) return
  summaryTimer = setTimeout(() => {
    summaryTimer = null
    void summary.reload()
  }, 3000)
}
function scheduleAlertSummary() {
  if (alertTimer) return
  alertTimer = setTimeout(() => {
    alertTimer = null
    void summary.reload()
  }, 800)
}
useEventStream(['traffic.rate', 'server.status', 'alert', 'deploy'], (ev) => {
  if (ev.topic === 'traffic.rate') {
    const d = ev.data as unknown as TrafficRateEvent
    if (!d.server_id && (typeof d.rate_up === 'number' || typeof d.rate_down === 'number')) {
      liveRate.value = { up: d.rate_up ?? 0, down: d.rate_down ?? 0 }
    }
  } else if (ev.topic === 'alert') {
    // SSE alert payloads do not carry full subject/status/fired_at fields; reload summary from API instead of splicing partial objects.
    scheduleAlertSummary()
  } else {
    scheduleSummary()
  }
})

// live rates arrive via SSE `traffic.rate`, so full summary refreshes at 15s;
// the task list refreshes every 30s (and reacts to live task events)
usePolling(() => void summary.reload(), 15000)
usePolling(() => void tasks.reload(), 30000)
// a fresh summary carries the newest rates and seeds server names for <RefLink>
watch(
  () => summary.data.value,
  (data) => {
    liveRate.value = null
    if (data?.resources?.length) {
      refStore.seed(
        'servers',
        data.resources.map((r) => ({ id: r.server_id, name: r.name })),
      )
    }
  },
  { immediate: true },
)

// --- derived ----------------------------------------------------------------------------
const s = computed(() => summary.data.value)
const rateUp = computed(() => liveRate.value?.up ?? s.value?.traffic.rate_up ?? null)
const rateDown = computed(() => liveRate.value?.down ?? s.value?.traffic.rate_down ?? null)

// last 30 days: stacked down / up bars and the trailing 7-day average
const dailyOption = computed(() =>
  dailyBarsOption(
    ui.themeMode,
    s.value?.daily ?? [],
    { down: t('common.down'), up: t('common.up'), average: t('dash.sevenDayAverage') },
    (v) => formatBytes(v, 1),
  ),
)
const hasDaily = computed(() => (s.value?.daily ?? []).some((d) => d.up + d.down > 0))

const attention = computed(() => (s.value ? attentionItems(s.value) : []))

// servers with a quota first (fullest first), then unlimited ones
const quotas = computed(() =>
  [...(s.value?.server_quota ?? [])].sort((a, b) => {
    const pa = a.total > 0 ? a.used / a.total : -1
    const pb = b.total > 0 ? b.used / b.total : -1
    return pb - pa || a.name.localeCompare(b.name)
  }),
)
const toneClass: Record<QuotaTone, string> = {
  unlimited: 'bg-ink-3',
  ok: 'bg-ok',
  fast: 'bg-warn',
  early: 'bg-bad',
  over: 'bg-bad',
}

const recentEvents = computed<AlertEvent[]>(() => (s.value?.recent_events ?? []).slice(0, 8))

</script>

<template>
  <div class="flex flex-col gap-4">
    <PageHeader :title="t('nav.items.dashboard')" />

    <!-- counts and traffic totals: GET /dashboard/summary -->
    <AsyncState
      :loading="summary.loading.value && !s"
      :error="s ? null : summary.error.value"
      path="/api/v1/admin/dashboard/summary"
      compact
      @retry="summary.run"
    >
      <div v-if="s" class="flex flex-col gap-4">
        <div class="grid grid-cols-2 gap-4 xl:grid-cols-3">
          <!-- live figures first: rate, today, this month; the rate takes the whole row on phones and tablets -->
          <div class="m-panel col-span-2 flex min-w-0 flex-col gap-1.5 px-4 py-3.5 xl:col-span-1">
            <span class="truncate text-[12.5px] text-ink-3">{{ t('common.rate') }}</span>
            <!-- down in the left half, up in the right half: they never move as the figures change -->
            <div class="m-rates">
              <div class="m-rates-row">
                <span class="m-rate">
                  <ArrowDown :size="15" class="flex-none" style="color: var(--m-series-1)" />
                  <span class="num m-rate-val">{{ rateDown === null ? '—' : formatRate(rateDown) }}</span>
                </span>
                <span class="m-rate">
                  <ArrowUp :size="15" class="flex-none" style="color: var(--m-series-2)" />
                  <span class="num m-rate-val">{{ rateUp === null ? '—' : formatRate(rateUp) }}</span>
                </span>
              </div>
            </div>
            <span class="min-h-[18px] text-[12px] text-ink-3">
              <RouterLink :to="{ name: 'users', query: { state: 'online' } }" class="hover:text-ink">
                {{ t('dash.onlineUsers', { users: s.online?.users ?? 0, devices: s.online?.devices ?? 0 }) }}
              </RouterLink>
            </span>
          </div>
          <StatCard
            :label="t('dash.trafficToday')"
            :value="formatBytes(s.traffic.today_up + s.traffic.today_down)"
            :hint="t('dash.upDown', { up: formatBytes(s.traffic.today_up), down: formatBytes(s.traffic.today_down) })"
            :to="{ name: 'traffic' }"
          />
          <StatCard
            :label="t('dash.trafficMonth')"
            :value="formatBytes(s.traffic.month_up + s.traffic.month_down)"
            :hint="t('dash.upDown', { up: formatBytes(s.traffic.month_up), down: formatBytes(s.traffic.month_down) })"
            :to="{ name: 'traffic' }"
          />
        </div>

        <div class="grid grid-cols-2 gap-4 xl:grid-cols-4">
          <StatCard :label="t('dash.users')">
            <template #value>
              <RouterLink :to="{ name: 'users' }" class="hover:text-brand-ink">{{ formatNumber(s.users.total) }}</RouterLink>
            </template>
            <span class="m-stat-links flex flex-wrap gap-x-2">
              <RouterLink :to="{ name: 'users', query: { status: 'active' } }" class="hover:text-ink">{{ t('enum.active') }} {{ s.users.active }}</RouterLink>
              <span :class="s.users.expired ? 'text-warn' : ''">{{ t('enum.expired') }} {{ s.users.expired }}</span>
              <span :class="s.users.exhausted ? 'text-warn' : ''">{{ t('enum.exhausted') }} {{ s.users.exhausted }}</span>
              <RouterLink :to="{ name: 'users', query: { status: 'banned' } }" class="hover:text-ink">{{ t('enum.banned') }} {{ s.users.banned }}</RouterLink>
            </span>
          </StatCard>
          <StatCard :label="t('dash.servers')">
            <template #value>
              <RouterLink :to="{ name: 'servers' }" class="hover:text-brand-ink">{{ s.servers.online }}</RouterLink><span class="text-[15px] font-normal text-ink-3"> / {{ s.servers.total }} {{ t('dash.online') }}</span>
            </template>
            <span class="m-stat-links flex flex-wrap gap-x-2">
              <RouterLink :to="{ name: 'servers', query: { status: 'offline' } }" :class="s.servers.offline ? 'text-bad' : 'hover:text-ink'">
                {{ t('enum.offline') }} {{ s.servers.offline }}
              </RouterLink>
              <RouterLink :to="{ name: 'servers', query: { status: 'pending' } }" class="hover:text-ink">{{ t('enum.pending') }} {{ s.servers.pending }}</RouterLink>
              <RouterLink :to="{ name: 'servers', query: { status: 'error' } }" :class="s.servers.error ? 'text-bad' : 'hover:text-ink'">
                {{ t('enum.error') }} {{ s.servers.error }}
              </RouterLink>
              <RouterLink :to="{ name: 'servers', query: { maintenance: 'true' } }" class="hover:text-ink">
                {{ t('enum.maintenance') }} {{ s.servers.maintenance }}
              </RouterLink>
            </span>
          </StatCard>
          <StatCard :label="t('dash.nodes')">
            <template #value>
              <RouterLink :to="{ name: 'nodes' }" class="hover:text-brand-ink">{{ s.nodes.available }}</RouterLink><span class="text-[15px] font-normal text-ink-3"> / {{ s.nodes.total }} {{ t('dash.available') }}</span>
            </template>
            <span class="m-stat-links flex flex-wrap gap-x-2">
              <RouterLink :to="{ name: 'nodes', query: { health: 'unhealthy' } }" :class="s.nodes.unhealthy ? 'text-bad' : 'hover:text-ink'">
                {{ t('enum.unhealthy') }} {{ s.nodes.unhealthy }}
              </RouterLink>
              <RouterLink :to="{ name: 'nodes', query: { maintenance: 'true' } }" class="hover:text-ink">
                {{ t('enum.maintenance') }} {{ s.nodes.maintenance }}
              </RouterLink>
            </span>
          </StatCard>
          <StatCard :label="t('dash.chains')">
            <template #value>
              <RouterLink :to="{ name: 'forward-chains' }" class="hover:text-brand-ink">{{ s.chains.active }}</RouterLink><span class="text-[15px] font-normal text-ink-3"> / {{ s.chains.total }} {{ t('dash.activeChains') }}</span>
            </template>
            <RouterLink :to="{ name: 'forward-chains', query: { status: 'error,partial_failed' } }" :class="s.chains.failed ? 'text-bad' : 'hover:text-ink'">
              {{ t('dash.chainsHint', { failed: s.chains.failed }) }}
            </RouterLink>
          </StatCard>
        </div>
      </div>
    </AsyncState>

    <div class="grid grid-cols-1 gap-4 xl:grid-cols-3">
      <!-- daily traffic: summary.daily -->
      <section class="m-panel min-w-0 p-5 xl:col-span-2">
        <div class="mb-2 flex flex-wrap items-baseline justify-between gap-2">
          <h2 class="m-0 text-[14px] font-semibold">{{ t('dash.dailyTraffic') }}</h2>
        </div>
        <AsyncState
          :loading="summary.loading.value && !s"
          :error="s ? null : summary.error.value"
          :empty="!!s && !hasDaily"
          empty-hint=""
          path="/api/v1/admin/dashboard/summary"
          compact
          @retry="summary.run"
        >
          <component :is="LazyChart" :option="dailyOption" height="280px" />
        </AsyncState>
      </section>

      <!-- needs attention: derived from the summary -->
      <section class="m-panel min-w-0 p-5">
        <h2 class="m-0 mb-3 text-[14px] font-semibold">{{ t('dash.attention') }}</h2>
        <AsyncState
          :loading="summary.loading.value && !s"
          :error="s ? null : summary.error.value"
          :empty="!!s && !attention.length"
          :empty-title="t('dash.allGood')"
          empty-hint=""
          path="/api/v1/admin/dashboard/summary"
          compact
          @retry="summary.run"
        >
          <ul class="m-0 flex list-none flex-col gap-2.5 p-0">
            <li v-for="a in attention" :key="a.key" class="flex gap-2.5">
              <span class="mt-1.5 h-2 w-2 flex-none rounded-full" :class="a.severity === 'bad' ? 'bg-bad' : 'bg-warn'" />
              <div class="min-w-0 flex-1">
                <RouterLink :to="a.to" class="m-link text-[13px] font-medium">{{ t(`dash.att.${a.key}`, { n: a.count }) }}</RouterLink>
                <div v-if="a.names.length" class="truncate text-[12px] text-ink-3" :title="a.names.join('、')">{{ a.names.join('、') }}</div>
              </div>
            </li>
          </ul>
        </AsyncState>
      </section>
    </div>

    <div class="grid grid-cols-1 gap-4 xl:grid-cols-3">
      <!-- users: traffic and who is online now -->
      <DashboardUsers class="xl:col-span-2" />

      <!-- server quota in the current cycle: summary.server_quota -->
      <section class="m-panel min-w-0 p-5">
        <div class="mb-3 flex items-baseline justify-between gap-2">
          <h2 class="m-0 text-[14px] font-semibold">{{ t('dash.serverQuota') }}</h2>
          <RouterLink :to="{ name: 'servers' }" class="m-link text-[12.5px]">{{ t('dash.viewAll') }}</RouterLink>
        </div>
        <AsyncState
          :loading="summary.loading.value && !s"
          :error="s ? null : summary.error.value"
          :empty="!!s && !quotas.length"
          empty-hint=""
          path="/api/v1/admin/dashboard/summary"
          compact
          @retry="summary.run"
        >
          <ul class="m-0 flex list-none flex-col gap-3 p-0">
            <li v-for="q in quotas.slice(0, 8)" :key="q.id" class="flex flex-col gap-1">
              <div class="flex items-baseline justify-between gap-2 text-[12.5px]">
                <RouterLink :to="{ name: 'servers', query: { server: q.id } }" class="m-link truncate">{{ q.name }}</RouterLink>
                <span class="num flex-none text-ink-3">
                  <template v-if="q.total > 0">{{ formatBytes(q.used) }} / {{ formatBytes(q.total) }}</template>
                  <template v-else>{{ formatBytes(q.used) }} · {{ t('srv.noQuota') }}</template>
                </span>
              </div>
              <div v-if="q.total > 0" class="relative h-1.5 rounded-full bg-surface-2" :title="t(`dash.quotaTone.${quotaTone(q)}`)">
                <div class="h-full rounded-full" :class="toneClass[quotaTone(q)]" :style="{ width: `${Math.min(100, (q.used / q.total) * 100)}%` }" />
                <div class="absolute -top-0.5 h-2.5 w-px bg-ink-2" :style="{ left: `${Math.min(100, q.elapsed * 100)}%` }" />
              </div>
            </li>
          </ul>
          <div class="mt-3 flex flex-wrap gap-x-3 gap-y-1 border-t border-line pt-2 text-[11.5px] text-ink-3">
            <span v-for="tone in (['ok', 'fast', 'early'] as const)" :key="tone" class="inline-flex items-center gap-1">
              <span class="h-1.5 w-3 rounded-full" :class="toneClass[tone]" />{{ t(`dash.quotaTone.${tone}`) }}
            </span>
            <span class="inline-flex items-center gap-1"><span class="h-2.5 w-px bg-ink-2" />{{ t('dash.quotaCycleMark') }}</span>
          </div>
        </AsyncState>
      </section>
    </div>

    <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <!-- recent tasks: GET /tasks -->
      <section class="m-panel min-w-0 p-5">
        <div class="mb-3 flex items-baseline justify-between gap-2">
          <h2 class="m-0 text-[14px] font-semibold">{{ t('dash.recentTasks') }}</h2>
          <RouterLink :to="{ name: 'tasks' }" class="m-link text-[12.5px]">{{ t('dash.viewAll') }}</RouterLink>
        </div>
        <AsyncState
          :loading="tasks.loading.value && !tasks.data.value"
          :error="tasks.data.value ? null : tasks.error.value"
          :empty="!!tasks.data.value && !recentTasks.length"
          :empty-title="t('dash.noTasks')"
          empty-hint=""
          path="/api/v1/admin/tasks"
          compact
          @retry="tasks.run"
        >
          <ul class="m-0 flex list-none flex-col divide-y divide-line p-0">
            <li v-for="task in recentTasks" :key="task.id" class="flex flex-col gap-1.5 py-2.5 first:pt-0 last:pb-0">
              <div class="flex min-w-0 items-center gap-3">
                <a href="#" class="m-link min-w-0 flex-1 truncate text-[13px] font-medium" @click.prevent="openTask(task)">
                  {{ taskKindLabel(task.kind) }}
                </a>
                <TimeText :value="task.created_at" class="flex-none text-[12px] text-ink-3" />
              </div>
              <div class="flex min-w-0 items-center gap-3">
                <RefLink :id="task.server_id" resource="servers" class="min-w-0 max-w-[45%] truncate text-[12.5px]" />
                <div class="ml-auto w-[170px] max-w-[55%]"><TaskProgress :status="task.status" :progress="task.progress" /></div>
              </div>
            </li>
          </ul>
        </AsyncState>
      </section>

      <!-- recent events: summary.recent_events + SSE alert -->
      <section class="m-panel min-w-0 p-5">
        <div class="mb-3 flex items-baseline justify-between gap-2">
          <h2 class="m-0 text-[14px] font-semibold">{{ t('dash.recentEvents') }}</h2>
          <RouterLink :to="{ name: 'events' }" class="m-link text-[12.5px]">{{ t('dash.viewAll') }}</RouterLink>
        </div>
        <AsyncState
          :loading="summary.loading.value && !s"
          :error="s ? null : summary.error.value"
          :empty="!!s && !recentEvents.length"
          :empty-title="t('dash.noEvents')"
          empty-hint=""
          path="/api/v1/admin/dashboard/summary"
          compact
          @retry="summary.run"
        >
          <ul class="m-0 flex list-none flex-col divide-y divide-line p-0">
            <li v-for="e in recentEvents" :key="e.id" class="flex flex-col gap-1.5 py-2.5 first:pt-0 last:pb-0">
              <div class="flex min-w-0 items-center gap-2.5">
                <StatusTag :value="e.severity" field="severity" class="flex-none" />
                <span class="min-w-0 flex-1 truncate text-[13px]" :title="e.message || e.subject">{{ e.subject || e.event }}</span>
                <TimeText :value="e.fired_at" class="flex-none text-[12px] text-ink-3" />
              </div>
              <div class="flex min-w-0 items-center gap-2.5">
                <RefLink
                  v-if="refKindResource(e.ref_kind) && e.ref_id"
                  :id="e.ref_id"
                  :resource="refKindResource(e.ref_kind)!"
                  class="min-w-0 truncate text-[12.5px]"
                />
                <StatusTag :value="e.status" field="alert_status" :dot="false" class="ml-auto flex-none" />
              </div>
            </li>
          </ul>
        </AsyncState>
      </section>
    </div>

    <TaskDetailDrawer v-model:show="drawerShow" :task-id="drawerTask?.id ?? null" :initial="drawerTask" @changed="tasks.reload()" />
  </div>
</template>

<style scoped>
/* the small links under a number are tapped on phones: a taller hit area */
/* every entry (links and plain counts) on the same line height */
.m-stat-links > * {
  display: inline-block;
  padding: 3px 0;
  line-height: 18px;
}
/* 速率: the two figures share one line, as tall as the other cards' values;
   the font follows the card's width so the longest figure ("1023.9 MB/s",
   about 5.3em, plus the arrow) always fits its half */
.m-rates {
  container-type: inline-size;
}
.m-rates-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  column-gap: 12px;
  align-items: center;
  height: 25px;
}
@media (min-width: 640px) {
  .m-rates-row {
    height: 30px;
  }
}
.m-rate {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}
.m-rate-val {
  font-size: clamp(13px, calc((50cqw - 27px) / 5.3), 22px);
  font-weight: 600;
  letter-spacing: -0.025em;
  line-height: 1;
  color: var(--m-text);
}
</style>
