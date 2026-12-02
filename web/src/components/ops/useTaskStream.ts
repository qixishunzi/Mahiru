import { getCurrentScope, onScopeDispose, ref, watch, type Ref } from 'vue'
import type { AgentTask } from '@/api/types'
import { taskApi, type TaskProgressEvent } from '@/api/ops'
import { isTaskTerminal } from './metrics'

export type TaskStreamStatus = 'idle' | 'open' | 'closed' | 'unavailable'

/**
 * Follows one task through `GET /tasks/{id}/events` (SSE). The handler in
 * internal/server sends a named `snapshot` event (full AgentTask) followed by
 * `progress` events; the stream ends when the task reaches a final state.
 */
export function useTaskStream(
  taskId: Ref<string | null | undefined>,
  onSnapshot: (t: AgentTask) => void,
  onProgress: (p: TaskProgressEvent) => void,
) {
  const status = ref<TaskStreamStatus>('idle')
  let es: EventSource | null = null

  function close() {
    es?.close()
    es = null
  }

  function parse<T>(raw: string): T | null {
    try {
      return JSON.parse(raw) as T
    } catch {
      return null
    }
  }

  function open(id: string) {
    close()
    if (typeof EventSource === 'undefined') {
      status.value = 'unavailable'
      return
    }
    const src = new EventSource(taskApi.eventsUrl(id), { withCredentials: true })
    es = src
    src.onopen = () => {
      status.value = 'open'
    }
    src.addEventListener('snapshot', (e) => {
      const t = parse<AgentTask>((e as MessageEvent<string>).data)
      if (t) {
        onSnapshot(t)
        if (isTaskTerminal(t.status)) {
          close()
          status.value = 'closed'
        }
      }
    })
    const onProg = (e: Event) => {
      const p = parse<TaskProgressEvent>((e as MessageEvent<string>).data)
      if (!p) return
      onProgress(p)
      if (isTaskTerminal(p.status)) {
        close()
        status.value = 'closed'
      }
    }
    src.addEventListener('progress', onProg)
    src.onmessage = onProg
    src.onerror = () => {
      // HTTP errors close the stream permanently; network blips reconnect natively.
      if (src.readyState === EventSource.CLOSED) {
        status.value = status.value === 'open' ? 'closed' : 'unavailable'
        if (es === src) es = null
      }
    }
  }

  watch(
    taskId,
    (id) => {
      if (id) open(id)
      else {
        close()
        status.value = 'idle'
      }
    },
    { immediate: true },
  )

  if (getCurrentScope()) onScopeDispose(close)
  return { status, close }
}
