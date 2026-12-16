import { getCurrentScope, onScopeDispose, readonly, ref } from 'vue'
import type { StreamEvent } from '@/api/types'

export type StreamStatus = 'idle' | 'connecting' | 'open' | 'retrying' | 'unavailable'

type Listener = (ev: StreamEvent) => void

const KNOWN_TOPICS = ['server.status', 'server.metrics', 'task.progress', 'alert', 'deploy', 'traffic.rate']

/**
 * A resilient EventSource wrapper. HTTP errors (404/401) close an EventSource
 * permanently; we reconnect with exponential backoff and report
 * `unavailable` after repeated failures without a successful open.
 */
export class StreamConnection {
  readonly status = ref<StreamStatus>('idle')
  private es: EventSource | null = null
  private listeners = new Set<Listener>()
  private failures = 0
  private everOpened = false
  private probedAuth = false
  private retryTimer: ReturnType<typeof setTimeout> | null = null
  private closeTimer: ReturnType<typeof setTimeout> | null = null

  constructor(private readonly url: string) {}

  subscribe(fn: Listener): () => void {
    this.listeners.add(fn)
    if (this.closeTimer) {
      clearTimeout(this.closeTimer)
      this.closeTimer = null
    }
    if (!this.es && !this.retryTimer) this.open()
    return () => {
      this.listeners.delete(fn)
      if (!this.listeners.size) {
        // keep the connection briefly so page transitions do not reconnect
        this.closeTimer = setTimeout(() => this.close(), 5000)
      }
    }
  }

  retryNow(): void {
    this.failures = 0
    this.close()
    if (this.listeners.size) this.open()
  }

  private dispatch(raw: string, fallbackTopic?: string) {
    let parsed: unknown
    try {
      parsed = JSON.parse(raw)
    } catch {
      return
    }
    if (!parsed || typeof parsed !== 'object') return
    const obj = parsed as Partial<StreamEvent>
    const ev: StreamEvent =
      typeof obj.topic === 'string'
        ? (obj as StreamEvent)
        : { topic: fallbackTopic ?? 'message', at: new Date().toISOString(), data: parsed as Record<string, unknown> }
    for (const l of this.listeners) {
      try {
        l(ev)
      } catch (e) {
        console.error(e)
      }
    }
  }

  private async probeAdminSession(): Promise<void> {
    try {
      const { useAuthStore } = await import('@/stores/auth')
      const me = await useAuthStore().fetchMe(true)
      if (!me) {
        this.close()
        const { router } = await import('@/router')
        const cur = router.currentRoute.value
        if (cur.path !== '/login') {
          void router.push({ path: '/login', query: { redirect: cur.fullPath } })
        }
      }
    } catch {
      // transient network/server failure; keep scheduled stream retries
    }
  }

  private open() {
    if (typeof EventSource === 'undefined') {
      this.status.value = 'unavailable'
      return
    }
    this.status.value = this.failures ? 'retrying' : 'connecting'
    const es = new EventSource(this.url, { withCredentials: true })
    this.es = es
    es.onopen = () => {
      if (this.es !== es) return
      this.failures = 0
      this.everOpened = true
      this.probedAuth = false
      this.status.value = 'open'
    }
    es.onmessage = (e: MessageEvent<string>) => {
      if (this.es !== es) return
      this.dispatch(e.data)
    }
    for (const topic of KNOWN_TOPICS) {
      es.addEventListener(topic, (e) => {
        if (this.es !== es) return
        this.dispatch((e as MessageEvent<string>).data, topic)
      })
    }
    es.onerror = () => {
      if (this.es !== es) return
      if (es.readyState === EventSource.CLOSED) {
        this.es = null
        this.failures++
        const giveUp = !this.everOpened && this.failures >= 3
        this.status.value = giveUp ? 'unavailable' : 'retrying'
        if (this.failures >= 2 && !this.probedAuth && this.url.startsWith('/api/v1/admin/')) {
          this.probedAuth = true
          void this.probeAdminSession()
        }
        const delay = Math.min(60000, 1000 * 2 ** Math.min(this.failures, 6))
        this.retryTimer = setTimeout(
          () => {
            this.retryTimer = null
            if (this.listeners.size) this.open()
          },
          giveUp ? 60000 : delay,
        )
      } else {
        this.status.value = 'retrying'
      }
    }
  }

  close() {
    if (this.closeTimer) clearTimeout(this.closeTimer)
    this.closeTimer = null
    if (this.retryTimer) clearTimeout(this.retryTimer)
    this.retryTimer = null
    this.es?.close()
    this.es = null
    this.failures = 0
    this.everOpened = false
    this.probedAuth = false
    this.status.value = 'idle'
  }
}

let adminStream: StreamConnection | null = null

/** Shared admin event stream (`/api/v1/admin/events/stream`). */
export function adminEventStream(): StreamConnection {
  if (!adminStream) adminStream = new StreamConnection('/api/v1/admin/events/stream')
  return adminStream
}

/**
 * Subscribes to admin realtime events for the lifetime of the current scope.
 * `topics` filters by topic; pass '*' for every event.
 */
export function useEventStream(topics: string[] | '*', handler: Listener) {
  const conn = adminEventStream()
  const off = conn.subscribe((ev) => {
    if (topics === '*' || topics.includes(ev.topic)) handler(ev)
  })
  if (getCurrentScope()) onScopeDispose(off)
  return { status: readonly(conn.status), retry: () => conn.retryNow(), stop: off }
}

/** One-off stream for a specific URL (e.g. `/tasks/{id}/events`). */
export function useScopedStream(url: string, handler: Listener) {
  const conn = new StreamConnection(url)
  const off = conn.subscribe(handler)
  const stop = () => {
    off()
    conn.close()
  }
  if (getCurrentScope()) onScopeDispose(stop)
  return { status: readonly(conn.status), stop }
}
