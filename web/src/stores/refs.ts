import { defineStore } from 'pinia'
import { reactive } from 'vue'
import { adminApi, isApiError } from '@/api'
import type { ResourceRow } from '@/api/types'

/** Picks a human label for any resource object. */
export function displayName(row: Record<string, unknown> | null | undefined): string {
  if (!row) return ''
  for (const k of ['name', 'username', 'title', 'subject', 'tag', 'address', 'identity']) {
    const v = row[k]
    if (typeof v === 'string' && v) return v
  }
  return typeof row.id === 'string' ? row.id : ''
}

interface Entry {
  status: 'loading' | 'ok' | 'missing' | 'error'
  label: string
  row?: ResourceRow
  failedAt?: number
}

const ERROR_RETRY_MS = 15_000

/**
 * Resolves referenced ids to display names with a per-resource cache. Each
 * unknown id is fetched once via GET /{resource}/{id} with bounded concurrency.
 */
export const useRefStore = defineStore('refs', () => {
  const cache = reactive<Record<string, Record<string, Entry>>>({})
  const queue: { res: string; id: string }[] = []
  let active = 0
  const MAX = 4

  function bucket(res: string): Record<string, Entry> {
    if (!cache[res]) cache[res] = {}
    return cache[res]!
  }

  function pump() {
    while (active < MAX && queue.length) {
      const job = queue.shift()!
      active++
      adminApi
        .get<ResourceRow>(`/${job.res}/${encodeURIComponent(job.id)}`)
        .then((row) => {
          bucket(job.res)[job.id] = { status: 'ok', label: displayName(row) || job.id, row }
        })
        .catch((e: unknown) => {
          const missing = isApiError(e) && e.status === 404
          bucket(job.res)[job.id] = {
            status: missing ? 'missing' : 'error',
            label: job.id,
            failedAt: missing ? undefined : Date.now(),
          }
        })
        .finally(() => {
          active--
          pump()
        })
    }
  }

  function request(res: string, ids: Iterable<string | null | undefined>) {
    const b = bucket(res)
    const now = Date.now()
    for (const id of ids) {
      if (!id) continue
      const cur = b[id]
      if (cur && (cur.status !== 'error' || (cur.failedAt !== undefined && now - cur.failedAt < ERROR_RETRY_MS))) {
        continue
      }
      b[id] = { status: 'loading', label: id }
      queue.push({ res, id })
    }
    pump()
  }

  /** Seeds the cache from rows already loaded (e.g. a list page). */
  function seed(res: string, rows: ResourceRow[]) {
    const b = bucket(res)
    for (const r of rows) b[r.id] = { status: 'ok', label: displayName(r) || r.id, row: r }
  }

  function label(res: string, id: string | null | undefined): string {
    if (!id) return ''
    return cache[res]?.[id]?.label ?? id
  }

  function entry(res: string, id: string): Entry | undefined {
    return cache[res]?.[id]
  }

  function invalidate(res?: string, id?: string) {
    if (!res) {
      queue.length = 0
      for (const k of Object.keys(cache)) delete cache[k]
      return
    }
    if (!cache[res]) return
    if (id) delete cache[res]![id]
    else cache[res] = {}
  }

  return { request, seed, label, entry, invalidate }
})
