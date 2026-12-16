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
const MAX_RETRIES = 5

export function useTaskStream(
  taskId: Ref<string | null | undefined>,
  onSnapshot: (t: AgentTask) => void,
  onProgress: (p: TaskProgressEvent) => void,
) {
  const status = ref<TaskStreamStatus>('idle')
  let es: EventSource | null = null
  let retryTimer: ReturnType<typeof setTimeout> | null = null
  let retries = 0
  let everOpened = false
  let terminal = false
  let currentId: string | null = null

  function clearRetry() {
    if (retryTimer) {
      clearTimeout(retryTimer)
      retryTimer = null
    }
  }

  function close() {
    clearRetry()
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
      if (es !== src) return
      retries = 0
      everOpened = true
      status.value = 'open'
    }
    src.addEventListener('snapshot', (e) => {
      if (es !== src) return
      const t = parse<AgentTask>((e as MessageEvent<string>).data)
      if (t) {
        onSnapshot(t)
        if (isTaskTerminal(t.status)) {
          terminal = true
          close()
          status.value = 'closed'
        }
      }
    })
    const onProg = (e: Event) => {
      if (es !== src) return
      const p = parse<TaskProgressEvent>((e as MessageEvent<string>).data)
      if (!p) return
      onProgress(p)
      if (isTaskTerminal(p.status)) {
        terminal = true
        close()
        status.value = 'closed'
      }
    }
    src.addEventListener('progress', onProg)
    src.onmessage = onProg
    src.onerror = () => {
      if (es !== src) return
      if (src.readyState === EventSource.CLOSED) {
        es = null
        if (terminal || currentId !== id) {
          status.value = 'closed'
          return
        }
        if (retries < MAX_RETRIES) {
          retries++
          const delay = Math.min(16_000, 1000 * 2 ** (retries - 1))
          retryTimer = setTimeout(() => {
            retryTimer = null
            if (!terminal && currentId === id) open(id)
          }, delay)
        } else {
          status.value = everOpened ? 'closed' : 'unavailable'
        }
      }
    }
  }

  watch(
    taskId,
    (id) => {
      retries = 0
      everOpened = false
      terminal = false
      currentId = id ?? null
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
