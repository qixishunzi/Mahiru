<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NCheckbox, NProgress } from 'naive-ui'
import { CircleCheck, CircleX, LoaderCircle } from '@lucide/vue'
import type { AgentRollout, AgentTask, Server } from '@/api/types'
import { taskApi, updateApi, type ServerStatusEvent, type TaskProgressEvent } from '@/api/ops'
import { resourceApi } from '@/api/resources'
import { useEventStream } from '@/composables/useEventStream'
import { reportError } from '@/services/feedback'
import AppDialog from '@/components/common/AppDialog.vue'
import StatusTag from '@/components/common/StatusTag.vue'
import type { ServerCardData } from './serverCard'

// Upgrade agents to the version this panel ships (Xray is built into the
// agent, so it upgrades with it). First pick the servers, then the same dialog
// shows each server's upgrade as it happens: queued → downloading → installing
// → restarting → back online on the new version (or the error). One server
// goes first; once it is back with the new binary and Xray running, all the
// others upgrade at once, so a bad build stops at one server.
const props = defineProps<{ show: boolean; cards: ServerCardData[]; preselect?: string[] | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; finished: [] }>()
const { t } = useI18n()

const latest = computed(() => props.cards.find((c) => c.agent_latest)?.agent_latest ?? '')
const rows = computed(() =>
  [...props.cards]
    .map((c) => ({ ...c, online: c.status === 'online', outdated: !!c.agent_upgrade }))
    .sort((a, b) => Number(b.outdated) - Number(a.outdated) || Number(b.online) - Number(a.online) || a.name.localeCompare(b.name)),
)
const outdatedCount = computed(() => rows.value.filter((r) => r.outdated).length)

// --- choosing ---------------------------------------------------------------
const picked = ref<Set<string>>(new Set())
function toggle(id: string, on: boolean) {
  const next = new Set(picked.value)
  if (on) next.add(id)
  else next.delete(id)
  picked.value = next
}

// --- following the upgrade ----------------------------------------------------
type Phase = 'waiting' | 'queued' | 'running' | 'restarting' | 'done' | 'failed'
interface LogLine {
  at: string
  text: string
  tone?: 'ok' | 'bad'
}
interface Job {
  serverId: string
  name: string
  from: string
  taskId: string
  phase: Phase
  progress: number
  log: LogLine[]
  alreadyCurrent: boolean
  prevBootTime: string | null
  prevConnectedAt: string | null
  prevHeartbeatAt: string | null
  taskDoneAt: number
  seenOffline: boolean
}
const jobs = ref<Job[]>([])
// the staged rollout (several servers) and the binaries the panel hands out
const rollout = ref<AgentRollout | null>(null)
const sums = ref<Record<string, string>>({})
const running = computed(() => jobs.value.length > 0)
const busy = ref(false)
const counts = computed(() => ({
  done: jobs.value.filter((j) => j.phase === 'done').length,
  failed: jobs.value.filter((j) => j.phase === 'failed').length,
  active: jobs.value.filter((j) => j.phase !== 'done' && j.phase !== 'failed').length,
}))
const finished = computed(() => running.value && counts.value.active === 0)

watch(
  () => props.show,
  (s) => {
    if (!s) return
    // a finished run starts over; a run still going is shown again as it is
    if (finished.value) jobs.value = []
    if (!running.value) {
      const pre = props.preselect?.length ? props.preselect : rows.value.filter((r) => r.outdated && r.online).map((r) => r.id)
      picked.value = new Set(pre)
    }
  },
  { immediate: true },
)
watch(finished, (f) => {
  if (f) emit('finished')
})

const clock = () => new Date().toLocaleTimeString([], { hour12: false })
function say(j: Job, text: string, tone?: LogLine['tone']) {
  const last = j.log[j.log.length - 1]
  if (last?.text === text) return
  j.log.push({ at: clock(), text, tone })
}
/** Agent progress messages, in words. */
function stepText(msg: string): string {
  const m = msg.toLowerCase()
  if (m === 'started') return t('srv.upg.step.started')
  if (m.startsWith('already')) return t('srv.upg.step.already')
  if (m.startsWith('download')) return t('srv.upg.step.download')
  if (m.startsWith('installing')) return t('srv.upg.step.install')
  if (m.startsWith('installed')) return t('srv.upg.step.restart')
  if (m.startsWith('retry')) return t('srv.upg.step.retry')
  return msg
}

async function start() {
  if (!picked.value.size) return
  restartedAt.clear()
  busy.value = true
  try {
    const ids = [...picked.value]
    const snapshots = new Map<string, Server>()
    await Promise.all(
      ids.map(async (id) => {
        try {
          snapshots.set(id, await resourceApi.get<Server>('servers', id))
        } catch {
          // fall back to card info when snapshot lookup fails
        }
      }),
    )
    const res = (await updateApi.upgradeAgents({ server_ids: ids })) as AgentTask[] | { tasks: AgentTask[]; rollout: AgentRollout }
    const tasks = Array.isArray(res) ? res : res.tasks
    rollout.value = Array.isArray(res) ? null : res.rollout
    try {
      sums.value = (await updateApi.get()).agent_binaries ?? {}
    } catch {
      sums.value = {}
    }
    const mkJob = (sid: string, taskId: string, phase: Phase): Job => {
      const card = props.cards.find((c) => c.id === sid)
      const snap = snapshots.get(sid)
      return {
        serverId: sid,
        name: card?.name ?? sid,
        from: card?.agent_version ?? '',
        taskId,
        phase,
        progress: 0,
        log: [],
        alreadyCurrent: snap ? upToDate(snap) : !card?.agent_upgrade,
        prevBootTime: snap?.boot_time ?? null,
        prevConnectedAt: snap?.connected_at ?? null,
        prevHeartbeatAt: snap?.last_heartbeat_at ?? card?.last_heartbeat_at ?? null,
        taskDoneAt: 0,
        seenOffline: false,
      }
    }
    const firstJobs = (tasks ?? []).map((tk) => {
      const j = mkJob(tk.server_id, tk.id, 'queued')
      say(j, t(rollout.value ? 'srv.upg.step.first' : 'srv.upg.step.queued'))
      return j
    })
    const waiting = (rollout.value?.rest ?? []).map((sid) => {
      const j = mkJob(sid, '', 'waiting')
      say(j, t('srv.upg.step.waitFirst'))
      return j
    })
    jobs.value = [...firstJobs, ...waiting]
    poll()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

function applyTask(j: Job, status: string | undefined, progress?: number, message?: string, error?: string) {
  if (j.phase === 'done' || j.phase === 'failed') return
  if (typeof progress === 'number' && progress > j.progress) j.progress = progress
  if (status === 'running' || status === 'dispatched') {
    if (j.phase === 'queued') say(j, t('srv.upg.step.started'))
    j.phase = 'running'
  }
  if (message) say(j, stepText(message))
  if (status === 'succeeded') {
    j.phase = 'restarting'
    j.progress = 100
    if (!j.taskDoneAt) j.taskDoneAt = Date.now()
    say(j, t('srv.upg.step.waitOnline'))
  } else if (status === 'failed' || status === 'timeout' || status === 'cancelled') {
    j.phase = 'failed'
    say(j, error ? t('srv.upg.step.failedWith', { error }) : t(`srv.upg.step.${status}`), 'bad')
  }
}

// live progress from the event stream; a slower poll makes sure nothing is missed
useEventStream(['task.progress', 'task.done', 'server.status'], (ev) => {
  if (ev.topic === 'server.status') {
    const s = ev.data as unknown as ServerStatusEvent
    const j = jobs.value.find((x) => x.serverId === s?.server_id)
    if (j && (j.phase === 'running' || j.phase === 'restarting') && s.status !== 'online') {
      j.seenOffline = true
    }
    return
  }
  const p = ev.data as unknown as TaskProgressEvent
  const j = jobs.value.find((x) => x.taskId === p?.task_id)
  if (j) applyTask(j, p.status, p.progress, p.message, p.error)
})

/** Follows the rollout: the first server's check, then the others' tasks. */
async function followRollout() {
  const r = rollout.value
  if (!r || r.state === 'done') return
  let next: AgentRollout | null | undefined
  try {
    next = (await updateApi.get()).rollout
  } catch {
    return
  }
  if (!next || next.id !== r.id) return
  rollout.value = next
  const first = jobs.value.find((j) => j.serverId === next.first)
  if (first && next.state === 'verifying') say(first, t(next.healthy_since ? 'srv.upg.step.settling' : 'srv.upg.step.verifying'))
  if (next.state === 'failed') {
    if (first && first.phase !== 'failed') {
      first.phase = 'failed'
      say(first, t('srv.upg.step.failedWith', { error: next.error || '—' }), 'bad')
    }
    for (const j of jobs.value)
      if (j.phase === 'waiting') {
        j.phase = 'failed'
        say(j, t('srv.upg.step.skipped'), 'bad')
      }
    return
  }
  if ((next.state === 'rest' || next.state === 'done') && first && first.phase !== 'done') {
    first.phase = 'done'
    say(first, t('srv.upg.step.verified'), 'ok')
  }
  if (next.state === 'rest' || next.state === 'done') {
    for (const id of next.rest_tasks ?? []) {
      if (jobs.value.some((j) => j.taskId === id)) continue
      try {
        const tk = await taskApi.get(id)
        const j = jobs.value.find((x) => x.serverId === tk.server_id && x.phase === 'waiting')
        if (!j) continue
        j.taskId = id
        j.phase = 'queued'
        say(j, t('srv.upg.step.restStarted'))
      } catch {
        // looked up again next round
      }
    }
  }
}

/** The server runs the binary the panel hands out (falls back to the version). */
function upToDate(s: Server): boolean {
  const sum = sums.value[s.arch || 'amd64']
  if (sum && s.agent_sha256) return s.agent_sha256 === sum
  return !!s.agent_version && s.agent_version === latest.value
}

let timer: ReturnType<typeof setTimeout> | null = null
const RESTART_LIMIT_MS = 3 * 60_000
const restartedAt = new Map<string, number>()
async function poll() {
  if (timer) clearTimeout(timer)
  await followRollout()
  for (const j of jobs.value) {
    if (j.phase === 'waiting' || !j.taskId) continue
    try {
      if (j.phase === 'queued' || j.phase === 'running') {
        const tk = await taskApi.get(j.taskId)
        applyTask(j, tk.status, tk.progress, tk.message, tk.error)
      }
      if (j.phase === 'restarting') {
        if (!restartedAt.has(j.serverId)) restartedAt.set(j.serverId, Date.now())
        const s = await resourceApi.get<Server>('servers', j.serverId)
        // the first server of a rollout is judged by the panel (followRollout)
        if (rollout.value && j.serverId === rollout.value.first) continue
        if (s.status !== 'online') j.seenOffline = true
        const heartbeatAfterTask =
          !!s.last_heartbeat_at &&
          s.last_heartbeat_at !== j.prevHeartbeatAt &&
          j.taskDoneAt > 0 &&
          Date.parse(s.last_heartbeat_at) > j.taskDoneAt
        const restarted =
          !j.alreadyCurrent ||
          j.seenOffline ||
          (!!s.connected_at && s.connected_at !== j.prevConnectedAt) ||
          (!!s.boot_time && s.boot_time !== j.prevBootTime) ||
          heartbeatAfterTask
        if (s.status === 'online' && upToDate(s) && restarted) {
          j.phase = 'done'
          say(j, t('srv.upg.step.done', { from: j.from || '—', to: s.agent_version }), 'ok')
        } else if (Date.now() - restartedAt.get(j.serverId)! > RESTART_LIMIT_MS) {
          j.phase = 'failed'
          say(j, s.status === 'online' ? t('srv.upg.step.stillOld', { version: s.agent_version || '—' }) : t('srv.upg.step.notBack'), 'bad')
        }
      }
    } catch {
      // a failed look is tried again on the next round
    }
  }
  if (jobs.value.some((j) => j.phase !== 'done' && j.phase !== 'failed')) timer = setTimeout(poll, 1500)
}
onBeforeUnmount(() => {
  if (timer) clearTimeout(timer)
})

const open = ref<Set<string>>(new Set())
function toggleLog(id: string) {
  const next = new Set(open.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  open.value = next
}
const phaseTone = (p: Phase) => (p === 'done' ? 'ok' : p === 'failed' ? 'bad' : p === 'queued' || p === 'waiting' ? 'muted' : 'info')
</script>

<template>
  <AppDialog :show="show" :width="600" :title="t('srv.upg.title')" @update:show="emit('update:show', $event)">
    <div class="mb-3 flex flex-wrap items-baseline gap-x-3 gap-y-1 text-[13px]">
      <span class="text-ink-3">{{ t('srv.upg.panelVersion') }}</span>
      <span class="mono font-semibold text-ink">{{ latest || '—' }}</span>
      <span v-if="running" class="ml-auto text-ink-2">
        {{ t('srv.upg.summary', { done: counts.done, failed: counts.failed, active: counts.active }) }}
      </span>
      <span v-else class="ml-auto" :class="outdatedCount ? 'text-warn' : 'text-ok'">
        {{ outdatedCount ? t('srv.upg.outdated', { n: outdatedCount }) : t('srv.upg.allLatest') }}
      </span>
    </div>

    <div v-if="!latest" class="rounded-md bg-warn-soft px-3 py-2 text-[12.5px] text-warn">{{ t('srv.agentNoBinary') }}</div>

    <!-- 1. choose -->
    <ul v-else-if="!running" class="m-0 list-none rounded-md border border-line p-0">
      <li v-for="r in rows" :key="r.id" class="flex items-center gap-3 border-b border-line px-3 py-2.5 last:border-b-0">
        <NCheckbox :checked="picked.has(r.id)" :disabled="!r.online" @update:checked="(v: boolean) => toggle(r.id, v)" />
        <span class="min-w-0 flex-1 truncate text-[13.5px]">{{ r.name }}</span>
        <span class="mono text-[12px]" :class="r.outdated ? 'text-warn' : 'text-ink-3'">
          {{ r.agent_version || '—' }}<template v-if="r.outdated"> → {{ r.agent_upgrade }}</template>
        </span>
        <StatusTag v-if="!r.online" :value="r.status" field="status" />
        <span v-else-if="!r.outdated" class="text-[12px] text-ok">{{ t('srv.agentLatest') }}</span>
      </li>
    </ul>

    <!-- 2. follow -->
    <ul v-else class="m-0 list-none rounded-md border border-line p-0">
      <li v-for="j in jobs" :key="j.serverId" class="border-b border-line px-3 py-2.5 last:border-b-0">
        <button type="button" class="flex w-full items-center gap-2.5 text-left" @click="toggleLog(j.serverId)">
          <CircleCheck v-if="j.phase === 'done'" :size="16" class="flex-none text-ok" />
          <CircleX v-else-if="j.phase === 'failed'" :size="16" class="flex-none text-bad" />
          <LoaderCircle v-else :size="16" class="flex-none animate-spin text-info" />
          <span class="min-w-0 flex-1 truncate text-[13.5px] font-medium">{{ j.name }}</span>
          <StatusTag :value="j.phase" :tone="phaseTone(j.phase)" :label="t(`srv.upg.phase.${j.phase}`)" />
        </button>
        <NProgress
          v-if="j.phase === 'running' || j.phase === 'restarting'"
          type="line"
          :percentage="j.progress"
          :show-indicator="false"
          :height="4"
          class="mt-2"
        />
        <!-- the log: always open while it runs or when it failed -->
        <ol
          v-if="open.has(j.serverId) || j.phase === 'failed' || (j.phase !== 'done' && j.phase !== 'queued' && j.phase !== 'waiting')"
          class="mono m-0 mt-2 list-none rounded bg-surface-2 px-2.5 py-2 text-[11.5px] leading-relaxed"
        >
          <li v-for="(l, k) in j.log" :key="k" :class="l.tone === 'bad' ? 'text-bad' : l.tone === 'ok' ? 'text-ok' : 'text-ink-2'">
            <span class="text-ink-3">{{ l.at }}</span> {{ l.text }}
          </li>
        </ol>
      </li>
    </ul>

    <template #footer>
      <div class="flex w-full items-center justify-end gap-2">
        <template v-if="!running">
          <NButton @click="emit('update:show', false)">{{ t('common.cancel') }}</NButton>
          <NButton type="primary" :disabled="!picked.size || !latest" :loading="busy" @click="start">
            {{ t('srv.upg.run', { n: picked.size }) }}
          </NButton>
        </template>
        <NButton v-else :type="finished ? 'primary' : 'default'" @click="emit('update:show', false)">
          {{ finished ? t('common.close') : t('srv.upg.hide') }}
        </NButton>
      </div>
    </template>
  </AppDialog>
</template>
