<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NProgress } from 'naive-ui'
import type { AgentTask } from '@/api/types'
import { isTerminalTask, networkApi, type OutboundTestTaskResult } from '@/api/network'
import { formatLatency } from '@/utils/format'
import { errorMessage } from '@/utils/labels'
import StatusTag from '@/components/common/StatusTag.vue'
import CodeBlock from '@/components/common/CodeBlock.vue'
import CopyText from '@/components/common/CopyText.vue'
import RefLink from '@/components/common/RefLink.vue'

// Follows an agent task by polling GET /tasks/{id} until it reaches a
// terminal state, then shows its structured result.

const props = defineProps<{ taskId: string; initial?: AgentTask | null }>()
const emit = defineEmits<{ done: [AgentTask] }>()
const { t } = useI18n()

const task = shallowRef<AgentTask | null>(props.initial ?? null)
const pollError = ref('')
let timer: ReturnType<typeof setTimeout> | null = null
let controller: AbortController | null = null
let started = Date.now()

async function poll() {
  controller?.abort()
  controller = new AbortController()
  try {
    const tk = await networkApi.getTask(props.taskId, controller.signal)
    task.value = tk
    pollError.value = ''
    if (isTerminalTask(tk.status)) {
      emit('done', tk)
      return
    }
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    pollError.value = errorMessage(e)
  }
  const limit = ((task.value?.timeout_sec ?? 300) + 60) * 1000
  if (Date.now() - started < limit) timer = setTimeout(() => void poll(), 1500)
}

function stop() {
  if (timer) clearTimeout(timer)
  timer = null
  controller?.abort()
}

watch(
  () => props.taskId,
  () => {
    stop()
    started = Date.now()
    void poll()
  },
  { immediate: true },
)
onBeforeUnmount(stop)

const result = computed<OutboundTestTaskResult | null>(() => {
  const r = task.value?.result
  return r && typeof r === 'object' ? (r as OutboundTestTaskResult) : null
})
const hasTestShape = computed(() => !!result.value && ('ok' in result.value || 'latency_ms' in result.value || 'egress_ip' in result.value))
const finished = computed(() => isTerminalTask(task.value?.status))
const percent = computed(() => (finished.value ? 100 : Math.max(0, Math.min(100, task.value?.progress ?? 0))))
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="flex flex-wrap items-center gap-2 text-[12.5px]">
      <StatusTag :value="task?.status ?? 'queued'" />
      <span class="mono text-ink-3">{{ taskId }}</span>
      <RefLink v-if="task?.server_id" :id="task.server_id" resource="servers" />
    </div>
    <NProgress
      type="line"
      :percentage="percent"
      :status="task?.status === 'succeeded' ? 'success' : finished ? 'error' : 'default'"
      :show-indicator="false"
      :height="6"
    />
    <div v-if="task?.message" class="text-[12.5px] text-ink-2 m-prewrap">{{ task.message }}</div>
    <div v-if="!finished" class="text-[12px] text-ink-3">{{ t('netc.task.waiting') }}</div>
    <div v-if="pollError" class="text-[12px] text-bad">{{ pollError }}</div>
    <div v-if="task?.error" class="rounded-md bg-bad-soft px-3 py-2 text-[12.5px] text-bad m-prewrap">{{ task.error }}</div>

    <dl v-if="finished && hasTestShape && result" class="m-kv">
      <dt>{{ t('netc.task.result') }}</dt>
      <dd><StatusTag :value="result.ok ? 'succeeded' : 'failed'" :label="result.ok ? t('netc.task.ok') : t('netc.task.failed')" /></dd>
      <template v-if="result.latency_ms !== undefined">
        <dt>{{ t('netc.task.latency') }}</dt>
        <dd class="num">{{ formatLatency(result.latency_ms) }}</dd>
      </template>
      <template v-if="result.egress_ip">
        <dt>{{ t('netc.task.egressIp') }}</dt>
        <dd><CopyText :text="result.egress_ip" /></dd>
      </template>
      <template v-if="result.error">
        <dt>{{ t('netc.task.error') }}</dt>
        <dd class="text-bad m-prewrap">{{ result.error }}</dd>
      </template>
    </dl>
    <CodeBlock v-else-if="finished && task?.result && Object.keys(task.result).length" :code="task.result" max-height="240px" />
  </div>
</template>
