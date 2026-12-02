import { ref } from 'vue'
import type { AgentTask } from '@/api/types'
import type { TaskProgressEvent } from '@/api/ops'
import { useEventStream } from '@/composables/useEventStream'

/**
 * Overlay of live task progress received on the `task.progress` SSE topic.
 * Tables keep their API rows and render `merge(row)` so status/progress
 * update in place without refetching. `onEvent` lets callers refetch when a
 * new task appears or one finishes.
 */
export function useLiveTasks(onEvent?: (ev: TaskProgressEvent) => void) {
  const live = ref<Record<string, TaskProgressEvent>>({})

  const stream = useEventStream(['task.progress'], (ev) => {
    const d = ev.data as unknown as TaskProgressEvent
    if (!d?.task_id) return
    live.value = { ...live.value, [d.task_id]: { ...(live.value[d.task_id] ?? {}), ...d } }
    onEvent?.(d)
  })

  function merge(row: AgentTask): AgentTask {
    const l = live.value[row.id]
    if (!l) return row
    return {
      ...row,
      status: l.status ?? row.status,
      progress: typeof l.progress === 'number' ? l.progress : row.progress,
      message: l.message ?? row.message,
      error: l.error ?? row.error,
      result: l.result ?? row.result,
    }
  }

  return { live, merge, streamStatus: stream.status, retryStream: stream.retry }
}
