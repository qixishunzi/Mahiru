<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NAlert, NButton } from 'naive-ui'
import { RotateCw } from '@lucide/vue'
import type { AgentTask } from '@/api/types'
import { serverApi, taskApi, type TaskProgressEvent } from '@/api/ops'
import { useAuthStore } from '@/stores/auth'
import { useBreakpoint } from '@/composables/useBreakpoint'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import AsyncState from '@/components/common/AsyncState.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import CopyText from '@/components/common/CopyText.vue'
import RefLink from '@/components/common/RefLink.vue'
import TimeText from '@/components/common/TimeText.vue'
import TaskProgress from './TaskProgress.vue'
import { isTaskTerminal } from './metrics'
import { taskKindLabel } from './labels'
import { useTaskStream } from './useTaskStream'
import AppDialog from '@/components/common/AppDialog.vue'

const props = defineProps<{ show: boolean; taskId: string | null; initial?: AgentTask | null }>()
const emit = defineEmits<{ 'update:show': [boolean]; changed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const { isMobile } = useBreakpoint()

const task = shallowRef<AgentTask | null>(null)
const loading = ref(false)
const error = shallowRef<unknown>(null)
const cancelling = ref(false)
const retrying = ref(false)

async function load(id: string) {
  loading.value = true
  error.value = null
  try {
    task.value = await taskApi.get(id)
  } catch (e) {
    error.value = e
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.show, props.taskId] as const,
  ([show, id]) => {
    if (!show || !id) return
    task.value = props.initial && props.initial.id === id ? props.initial : null
    void load(id)
  },
  { immediate: true },
)

const streamId = computed(() => (props.show && task.value && !isTaskTerminal(task.value.status) ? task.value.id : null))
const stream = useTaskStream(
  streamId,
  (snap) => {
    task.value = { ...(task.value ?? snap), ...snap }
  },
  (p: TaskProgressEvent) => {
    if (!task.value) return
    task.value = {
      ...task.value,
      status: p.status ?? task.value.status,
      progress: typeof p.progress === 'number' ? p.progress : task.value.progress,
      message: p.message ?? task.value.message,
      error: p.error ?? task.value.error,
      result: p.result ?? task.value.result,
    }
    if (isTaskTerminal(p.status)) {
      emit('changed')
      if (task.value?.id) void load(task.value.id)
    }
  },
)

const terminal = computed(() => isTaskTerminal(task.value?.status))
const canCancel = computed(() => !!task.value && !terminal.value && auth.can('tasks:write'))
const canRetry = computed(
  () =>
    !!task.value?.server_id &&
    ['failed', 'cancelled', 'timeout'].includes(task.value.status) &&
    auth.can('servers:exec_task'),
)

async function cancel() {
  if (!task.value) return
  const ok = await confirmDialog({ content: t('task.cancelConfirm', { kind: taskKindLabel(task.value.kind) }), danger: true })
  if (!ok) return
  cancelling.value = true
  try {
    await taskApi.cancel(task.value.id)
    feedback.success(t('task.cancelled'))
    emit('changed')
    await load(task.value.id)
  } catch (e) {
    reportError(e)
  } finally {
    cancelling.value = false
  }
}

async function retry() {
  const x = task.value
  if (!x || !x.server_id) return
  retrying.value = true
  try {
    const created = await serverApi.createTask(x.server_id, {
      kind: x.kind,
      params: (x.params ?? {}) as Record<string, unknown>,
      timeout_sec: x.timeout_sec || undefined,
      max_attempts: x.max_attempts || undefined,
    })
    feedback.success(t('tasks.retried'))
    emit('changed')
    if (created?.id) {
      task.value = created
      void load(created.id)
    }
  } catch (e) {
    reportError(e)
  } finally {
    retrying.value = false
  }
}

const hasResult = computed(() => {
  const r = task.value?.result
  return !!r && typeof r === 'object' && Object.keys(r).length > 0
})
const hasParams = computed(() => {
  const p = task.value?.params
  return !!p && typeof p === 'object' && Object.keys(p).length > 0
})
const timeline = computed(() => {
  const x = task.value
  if (!x) return []
  return [
    { key: 'created', label: t('task.created'), at: x.created_at },
    { key: 'dispatched', label: t('task.dispatched'), at: x.dispatched_at },
    { key: 'started', label: t('task.started'), at: x.started_at },
    { key: 'finished', label: t('task.finished'), at: x.finished_at },
  ]
})
</script>

<template>
  <AppDialog :show="show" :width="isMobile ? '100%' : 560" :title="t('task.detail')" @update:show="emit('update:show', $event)">
    <AsyncState
      :loading="loading && !task"
      :error="task ? null : error"
      path="/api/v1/admin/tasks/{id}"
      compact
      @retry="() => (task?.id ?? taskId) && load((task?.id ?? taskId)!)"
    >
      <div v-if="task" class="flex flex-col gap-5">
        <section>
          <div class="flex flex-wrap items-baseline justify-between gap-2">
            <div class="min-w-0">
              <div class="text-[16px] font-semibold text-ink">{{ taskKindLabel(task.kind) }}</div>
              <div class="mono text-[12px] text-ink-3">{{ task.kind }}</div>
            </div>
            <CopyText :text="task.id" class="text-[12px] text-ink-3" />
          </div>
          <div class="mt-3">
            <TaskProgress :status="task.status" :progress="task.progress" />
          </div>
          <div class="mt-2 text-[12px] text-ink-3">
            <template v-if="stream.status.value === 'open'">{{ t('task.following') }}</template>
            <template v-else-if="terminal">{{ t('task.streamClosed') }}</template>
            <template v-else-if="stream.status.value === 'unavailable'">{{ t('task.streamUnavailable') }}</template>
          </div>
        </section>

        <dl class="m-kv">
          <dt>{{ t('task.server') }}</dt>
          <dd><RefLink :id="task.server_id" resource="servers" /></dd>
          <dt>{{ t('task.message') }}</dt>
          <dd class="m-prewrap">{{ task.message || '—' }}</dd>
          <dt>{{ t('fields.attempts') }}</dt>
          <dd class="num">{{ t('task.attempts', { n: task.attempts, max: task.max_attempts }) }}</dd>
          <dt>{{ t('fields.timeout_sec') }}</dt>
          <dd class="num">{{ t('task.timeout', { n: task.timeout_sec }) }}</dd>
          <dt>{{ t('fields.created_by') }}</dt>
          <dd>
            <RefLink v-if="task.created_by && task.created_by.startsWith('adm_')" :id="task.created_by" resource="admins" /><span
              v-else
              class="mono"
              >{{ task.created_by || '—' }}</span
            >
          </dd>
        </dl>

        <NAlert v-if="task.error" type="error" :title="t('task.error')" :show-icon="false">
          <div class="m-prewrap mono text-[12px]">{{ task.error }}</div>
        </NAlert>

        <section>
          <div class="m-eyebrow mb-2">{{ t('task.timeline') }}</div>
          <ol class="m-0 flex list-none flex-col gap-0 p-0">
            <li v-for="(s, i) in timeline" :key="s.key" class="relative flex gap-3 pb-3 last:pb-0">
              <span class="relative mt-1.5 flex flex-col items-center">
                <span class="h-2 w-2 rounded-full" :class="s.at ? 'bg-brand' : 'bg-surface-3'" />
                <span v-if="i < timeline.length - 1" class="absolute top-3 h-[calc(100%-4px)] w-px bg-line" />
              </span>
              <div class="flex min-w-0 flex-1 items-baseline justify-between gap-3 text-[13px]">
                <span :class="s.at ? 'text-ink' : 'text-ink-3'">{{ s.label }}</span>
                <TimeText v-if="s.at" :value="s.at" mode="absolute" class="text-[12px] text-ink-2" />
                <span v-else class="text-[12px] text-ink-3">—</span>
              </div>
            </li>
          </ol>
        </section>

        <section v-if="hasParams">
          <div class="m-eyebrow mb-2">{{ t('task.params') }}</div>
          <CodeBlock :code="task.params" max-height="240px" />
        </section>
        <section v-if="hasResult">
          <div class="m-eyebrow mb-2">{{ t('task.result') }}</div>
          <CodeBlock :code="task.result" max-height="360px" />
        </section>
      </div>
    </AsyncState>
    <template #footer>
      <div class="flex w-full justify-end gap-2">
        <NButton v-if="canRetry" secondary :loading="retrying" @click="retry">
          <template #icon><RotateCw :size="14" /></template>
          {{ t('tasks.retry') }}
        </NButton>
        <NButton v-if="canCancel" type="error" secondary :loading="cancelling" @click="cancel">{{ t('task.cancel') }}</NButton>
        <NButton @click="emit('update:show', false)">{{ t('common.close') }}</NButton>
      </div>
    </template>
  </AppDialog>
</template>
