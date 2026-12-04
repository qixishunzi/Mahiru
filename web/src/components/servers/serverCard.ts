// Pure helpers behind the server cards. Inputs are real API rows (GET /servers,
// whose `last_metrics` the SSE `server.metrics` topic keeps current); nothing
// is estimated — a value the agent has not reported stays null and renders "—".
import type { JSONObject, Server } from '@/api/types'
import type { LiveMetrics } from '@/api/ops'
import { asLiveMetrics, pct } from '@/components/ops/metrics'
import { daysUntil } from '@/utils/format'

export type SyncState = 'synced' | 'pending' | 'failed' | 'unknown'

/** Xray as the agent last reported it (agentproto.CoreStatus in `last_metrics.cores`). */
export interface XrayRuntime {
  running: boolean
  version: string
  error: string
  /** stopped from the panel (服务器 → Xray → 停止) */
  stopped: boolean
}

export interface ServerCardData {
  id: string
  name: string
  /** Connect address (comm address, else public IPv4 / IPv6). */
  address: string
  /** Day of month the traffic quota resets. */
  quota_reset_day: number
  status: string
  maintenance: boolean
  region: string
  country_code: string
  cpu: number | null
  mem_pct: number | null
  disk_pct: number | null
  rx_rate: number | null
  tx_rate: number | null
  /** Traffic used in the current quota cycle (bytes). */
  quota_used: number
  /** Monthly quota in bytes; 0 = unlimited. */
  quota_total: number
  quota_pct: number | null
  /** Days until expiry (negative = expired), null without an expiry date. */
  expire_days: number | null
  /** Xray version reported by the agent; '' = not reported, null = not installed. */
  xray_version: string | null
  /** Runtime state of Xray from the latest metrics sample; null when not reported. */
  xray_runtime: XrayRuntime | null
  sync: SyncState
  last_heartbeat_at: string | null
  /** Version the panel would install, when it differs from the running agent. */
  agent_upgrade: string | null
  /** Running agent version ('' before the first registration). */
  agent_version: string
  /** Version the panel ships for this server ('' = the panel has no agent binary to compare with). */
  agent_latest: string
  /** websocket | poll | '' */
  connected_via: string
  traffic_monitor: boolean
}

const num = (v: unknown): number | null => (typeof v === 'number' && Number.isFinite(v) ? v : null)

/** used / total as a percentage; null when there is no quota. */
export function quotaPercent(used: number | null | undefined, total: number | null | undefined): number | null {
  return pct(used ?? 0, total ?? 0)
}

/**
 * Xray as reported in the agent's capabilities: the version string, '' when
 * the agent did not report capabilities yet, null when Xray is not installed.
 */
export function xrayVersion(s: Pick<Server, 'capabilities'>): string | null {
  const caps = s.capabilities
  if (!caps || !caps.cores) return ''
  const x = caps.cores.xray
  if (!x || !x.installed) return null
  return x.version || ''
}

/** Running state of Xray from the latest metrics sample (null when the agent reports no core status). */
export function xrayRuntime(s: Pick<Server, 'last_metrics'>): XrayRuntime | null {
  const cores = s.last_metrics?.cores
  if (!Array.isArray(cores)) return null
  const x = cores.find((c) => !!c && typeof c === 'object' && (c as Record<string, unknown>).kind === 'xray') as
    | Record<string, unknown>
    | undefined
  if (!x) return null
  return {
    running: x.running === true,
    version: typeof x.version === 'string' ? x.version : '',
    error: typeof x.error === 'string' ? x.error : '',
    stopped: x.stopped === true,
  }
}

/** Whether the server runs the configuration the panel wants it to run. */
export function syncState(s: Pick<Server, 'status' | 'desired_revision' | 'applied_revision' | 'last_apply_error'>): SyncState {
  if (s.last_apply_error) return 'failed'
  if (!s.desired_revision && !s.applied_revision) return 'unknown'
  return s.applied_revision >= s.desired_revision ? 'synced' : 'pending'
}

export function cardFromServer(s: Server, now: number = Date.now()): ServerCardData {
  const m = asLiveMetrics(s.last_metrics)
  return {
    id: s.id,
    name: s.name || s.id,
    address: s.comm_address || s.public_ipv4 || s.public_ipv6 || '',
    quota_reset_day: s.quota_reset_day || 1,
    status: s.status || 'unknown',
    maintenance: !!s.maintenance,
    region: s.region ?? '',
    country_code: s.country_code ?? '',
    cpu: num(m?.cpu),
    mem_pct: pct(m?.mem_used, m?.mem_total),
    disk_pct: pct(m?.disk_used, m?.disk_total),
    rx_rate: num(m?.net_rx_rate),
    tx_rate: num(m?.net_tx_rate),
    quota_used: s.quota_used_bytes ?? 0,
    quota_total: s.monthly_quota_bytes ?? 0,
    quota_pct: quotaPercent(s.quota_used_bytes, s.monthly_quota_bytes),
    expire_days: s.expire_at ? daysUntil(s.expire_at, now) : null,
    xray_version: xrayVersion(s),
    xray_runtime: xrayRuntime(s),
    sync: syncState(s),
    last_heartbeat_at: s.last_heartbeat_at,
    agent_upgrade: agentUpgrade(s),
    agent_version: s.agent_version ?? '',
    agent_latest: s.agent_latest ?? '',
    connected_via: s.connected_via ?? '',
    traffic_monitor: !!s.traffic_monitor,
  }
}

/** The agent version the panel can install when it differs from the running one (null otherwise). */
export function agentUpgrade(s: Pick<Server, 'agent_version' | 'agent_latest' | 'agent_current'>): string | null {
  const latest = s.agent_latest ?? ''
  // the binary decides when both checksums are known (builds of one version differ)
  const differs = s.agent_current === false || (s.agent_current == null && s.agent_version !== latest)
  return latest && s.agent_version && differs ? latest : null
}

/** Applies a live `server.metrics` sample (returns a new row; the old row is kept when the sample is empty). */
export function withMetrics(s: Server, m: LiveMetrics | null | undefined): Server {
  if (!m || !Object.keys(m).length) return s
  return { ...s, last_metrics: { ...(s.last_metrics ?? {}), ...(m as JSONObject) }, status: 'online' }
}

export type StatusFilter = 'all' | 'online' | 'offline' | 'other'

export function statusBucket(status: string): Exclude<StatusFilter, 'all'> {
  if (status === 'online') return 'online'
  if (status === 'offline' || status === 'error') return 'offline'
  return 'other'
}

/** Search (name, region, country, id) and status filter; offline servers first, then by name. */
export function filterCards(cards: ServerCardData[], q: string, status: StatusFilter): ServerCardData[] {
  const needle = q.trim().toLowerCase()
  const order = { offline: 0, other: 1, online: 2 }
  return cards
    .filter((c) => status === 'all' || statusBucket(c.status) === status)
    .filter(
      (c) =>
        !needle ||
        c.name.toLowerCase().includes(needle) ||
        c.region.toLowerCase().includes(needle) ||
        c.country_code.toLowerCase() === needle ||
        c.id.toLowerCase().includes(needle),
    )
    .sort((a, b) => order[statusBucket(a.status)] - order[statusBucket(b.status)] || a.name.localeCompare(b.name))
}

export function countByStatus(cards: ServerCardData[]): Record<StatusFilter, number> {
  const out: Record<StatusFilter, number> = { all: cards.length, online: 0, offline: 0, other: 0 }
  for (const c of cards) out[statusBucket(c.status)]++
  return out
}

/** Node totals per server from `GET /nodes?server_id=…` (missing = unknown). */
export type NodeCounts = Record<string, number>
