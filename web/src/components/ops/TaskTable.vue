<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AgentTask } from '@/api/types'
import { taskApi, type TaskProgressEvent } from '@/api/ops'
import { confirmDialog, feedback, reportError } from '@/services/feedback'
import ResourcePage from '@/components/resource/ResourcePage.vue'
import TaskDetailDrawer from './TaskDetailDrawer.vue'
import { buildTaskOverrides } from './taskOverrides'
import { isTaskTerminal } from './metrics'
import { taskKindLabel } from './labels'
import { useLiveTasks } from './useLiveTasks'

// The `tasks` resource with live progress, details drawer and cancellation.
// Used by the Tasks page and the server detail page.

const props = withDefaults(defineProps<{ serverId?: string; embedded?: boolean; title?: string }>(), { embedded: false })
const { t } = useI18n()

const page = ref<InstanceType<typeof ResourcePage> | null>(null)
const drawerShow = ref(false)
const drawerId = ref<string | null>(null)
const drawerInitial = shallowRef<AgentTask | null>(null)
let reloadTimer: ReturnType<typeof setTimeout> | null = null

function scheduleReload() {
  if (reloadTimer) return
  reloadTimer = setTimeout(() => {
    reloadTimer = null
    void page.value?.reload()
  }, 1200)
}

const { merge } = useLiveTasks((ev: TaskProgressEvent) => {
  if (props.serverId && ev.server_id && ev.server_id !== props.serverId) return
  const created = !!ev.kind && (ev.status === 'queued' || ev.status === 'dispatched')
  if (created || isTaskTerminal(ev.status)) scheduleReload()
})

function open(task: AgentTask) {
  drawerInitial.value = task
  drawerId.value = task.id
  drawerShow.value = true
}

async function cancel(task: AgentTask) {
  const ok = await confirmDialog({ content: t('task.cancelConfirm', { kind: taskKindLabel(task.kind) }), danger: true })
  if (!ok) return
  try {
    await taskApi.cancel(task.id)
    feedback.success(t('task.cancelled'))
    scheduleReload()
  } catch (e) {
    reportError(e)
  }
}

const overrides = buildTaskOverrides({ merge, open, cancel, hideServer: !!props.serverId })
const fixedQuery = computed(() => (props.serverId ? { server_id: props.serverId } : undefined))

defineExpose({ reload: () => page.value?.reload(), open })
</script>

<template>
  <div>
    <ResourcePage ref="page" resource="tasks" :title="title" :embedded="embedded" :fixed-query="fixedQuery" :overrides="overrides">
      <template #header-extra>
        <slot name="actions" />
      </template>
    </ResourcePage>
    <TaskDetailDrawer v-model:show="drawerShow" :task-id="drawerId" :initial="drawerInitial" @changed="scheduleReload" />
  </div>
</template>
