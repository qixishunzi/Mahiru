// What the dashboard's "needs attention" card lists, and how a server's
// traffic quota is doing in its cycle. Pure functions over the summary.
import type { RouteLocationRaw } from 'vue-router'
import type { DashboardSummary, ExpiringItem, ServerQuotaRow } from '@/api/types'
import { daysUntil } from '@/utils/format'

/**
 * How a server's quota compares with its cycle: `over` used up, `early`
 * will run out before the cycle ends at the current pace (or ≥ 90 % used),
 * `fast` used faster than the cycle is passing, `ok`, `unlimited`.
 */
export type QuotaTone = 'unlimited' | 'ok' | 'fast' | 'early' | 'over'

export function quotaTone(q: Pick<ServerQuotaRow, 'used' | 'total' | 'elapsed'>): QuotaTone {
  if (!q.total || q.total <= 0) return 'unlimited'
  const used = q.used / q.total
  if (used >= 1) return 'over'
  if (used >= 0.9) return 'early'
  const elapsed = Math.min(Math.max(q.elapsed, 0), 1)
  if (elapsed > 0 && used / elapsed >= 1.2) return 'early'
  if (used > elapsed) return 'fast'
  return 'ok'
}

export type AttentionKey =
  | 'serversOffline'
  | 'serversError'
  | 'chainsFailed'
  | 'nodesUnhealthy'
  | 'quotaOver'
  | 'quotaEarly'
  | 'usersExhausted'
  | 'usersExpired'
  | 'expired'
  | 'expiring'

export interface AttentionItem {
  key: AttentionKey
  severity: 'bad' | 'warn'
  count: number
  /** names of what is affected (first few) */
  names: string[]
  to: RouteLocationRaw
}

const NAMES = 6

/** The things to look at, most severe first. */
export function attentionItems(s: DashboardSummary, now = Date.now()): AttentionItem[] {
  const out: AttentionItem[] = []
  const add = (it: AttentionItem) => {
    if (it.count > 0) out.push(it)
  }
  const resources = s.resources ?? []
  add({
    key: 'serversOffline',
    severity: 'bad',
    count: s.servers.offline,
    names: resources.filter((r) => r.status === 'offline').map((r) => r.name).slice(0, NAMES),
    to: { name: 'servers', query: { status: 'offline' } },
  })
  add({ key: 'serversError', severity: 'bad', count: s.servers.error, names: [], to: { name: 'servers', query: { status: 'error' } } })
  add({ key: 'chainsFailed', severity: 'bad', count: s.chains.failed, names: [], to: { name: 'forward-chains', query: { status: 'error,partial_failed' } } })
  const quotas = s.server_quota ?? []
  const over = quotas.filter((q) => quotaTone(q) === 'over')
  const early = quotas.filter((q) => quotaTone(q) === 'early')
  add({ key: 'quotaOver', severity: 'bad', count: over.length, names: over.map((q) => q.name).slice(0, NAMES), to: { name: 'servers' } })
  add({ key: 'quotaEarly', severity: 'warn', count: early.length, names: early.map((q) => q.name).slice(0, NAMES), to: { name: 'servers' } })
  add({ key: 'nodesUnhealthy', severity: 'warn', count: s.nodes.unhealthy, names: [], to: { name: 'nodes', query: { health: 'unhealthy' } } })
  add({ key: 'usersExhausted', severity: 'warn', count: s.users.exhausted, names: [], to: { name: 'users', query: { state: 'over' } } })
  add({ key: 'usersExpired', severity: 'warn', count: s.users.expired, names: [], to: { name: 'users', query: { state: 'expired' } } })
  const items: ExpiringItem[] = s.expiring ?? []
  const past = items.filter((i) => (daysUntil(i.expire_at, now) ?? 0) < 0)
  const soon = items.filter((i) => (daysUntil(i.expire_at, now) ?? -1) >= 0)
  add({ key: 'expired', severity: 'bad', count: past.length, names: past.map((i) => i.name).slice(0, NAMES), to: expiringLink(past) })
  add({ key: 'expiring', severity: 'warn', count: soon.length, names: soon.map((i) => i.name).slice(0, NAMES), to: expiringLink(soon) })
  return out.sort((a, b) => Number(b.severity === 'bad') - Number(a.severity === 'bad'))
}

// servers and certificates have pages; plan expiries are on the users page
function expiringLink(items: ExpiringItem[]): RouteLocationRaw {
  const kinds = new Set(items.map((i) => i.kind))
  if (kinds.size === 1 && kinds.has('certificate')) return { name: 'certificates' }
  if (kinds.size === 1 && kinds.has('entitlement')) return { name: 'users', query: { state: 'expiring' } }
  return { name: 'servers' }
}

/** "top N make up x % of everything" for a ranking (null without a total). */
export function rankShare(items: { up: number; down: number }[], total: number | undefined): number | null {
  if (!total || total <= 0 || !items.length) return null
  const top = items.reduce((a, r) => a + r.up + r.down, 0)
  return Math.min(100, (top / total) * 100)
}
