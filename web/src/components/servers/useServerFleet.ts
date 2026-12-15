import { computed, ref, shallowRef } from 'vue'
import type { Server } from '@/api/types'
import type { ServerMetricsEvent, ServerStatusEvent } from '@/api/ops'
import { resourceApi } from '@/api/resources'
import { useEventStream } from '@/composables/useEventStream'
import { useAuthStore } from '@/stores/auth'
import { cardFromServer, withMetrics, type NodeCounts } from './serverCard'

/**
 * Every server with its latest metrics: rows come from `GET /servers` (each
 * carries the agent's `last_metrics` and `node_count`) and stay current through
 * the `server.metrics` / `server.status` SSE topics. Falls back to
 * `GET /nodes?server_id=…` only for servers whose `node_count` is absent.
 */
type ServerWithNodeCount = Server & { node_count?: number | null }

export function useServerFleet() {
  const auth = useAuthStore()
  const servers = shallowRef<Server[]>([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = shallowRef<unknown>(null)
  const nodeCounts = shallowRef<NodeCounts>({})
  let reloadTimer: ReturnType<typeof setTimeout> | null = null

  async function loadNodeCounts(ids: string[], base: NodeCounts) {
    if (!auth.can('nodes:read') || !ids.length) return
    const out: NodeCounts = { ...base }
    const queue = [...ids]
    const worker = async () => {
      for (let id = queue.shift(); id; id = queue.shift()) {
        try {
          const r = await resourceApi.list('nodes', { server_id: id, page: 1, page_size: 1 })
          out[id] = r.meta.total
        } catch {
          // unknown count renders as "—"
        }
      }
    }
    await Promise.all(Array.from({ length: Math.min(6, ids.length) }, worker))
    nodeCounts.value = out
  }

  async function load(): Promise<void> {
    loading.value = true
    error.value = null
    try {
      const list = await resourceApi.all<ServerWithNodeCount>('servers')
      servers.value = list
      loaded.value = true
      const counts: NodeCounts = {}
      const missingIds: string[] = []
      for (const s of list) {
        if (typeof s.node_count === 'number' && Number.isFinite(s.node_count)) {
          counts[s.id] = s.node_count
        } else {
          missingIds.push(s.id)
        }
      }
      nodeCounts.value = counts
      if (missingIds.length) void loadNodeCounts(missingIds, counts)
    } catch (e) {
      error.value = e
    } finally {
      loading.value = false
    }
  }

  function scheduleReload() {
    if (reloadTimer) return
    reloadTimer = setTimeout(() => {
      reloadTimer = null
      void load()
    }, 2000)
  }

  function patch(id: string, fn: (s: Server) => Server): boolean {
    const i = servers.value.findIndex((s) => s.id === id)
    if (i < 0) return false
    const next = [...servers.value]
    next[i] = fn(next[i]!)
    servers.value = next
    return true
  }

  const stream = useEventStream(['server.metrics', 'server.status'], (ev) => {
    if (ev.topic === 'server.metrics') {
      const d = ev.data as unknown as ServerMetricsEvent
      if (!d?.server_id) return
      if (!patch(d.server_id, (s) => withMetrics(s, d.metrics)) && loaded.value) scheduleReload()
    } else {
      const d = ev.data as unknown as ServerStatusEvent
      if (!d?.server_id) return
      if (!patch(d.server_id, (s) => ({ ...s, status: d.status })) && loaded.value) scheduleReload()
    }
  })

  const cards = computed(() => servers.value.map((s) => cardFromServer(s)))

  return {
    servers,
    cards,
    nodeCounts,
    loading,
    loaded,
    error,
    load,
    streamStatus: stream.status,
    retryStream: stream.retry,
  }
}
