// Pure helpers for live server utilisation (dashboard, monitoring, server
// detail). Inputs are real API / SSE payloads; nothing is estimated.
import type { ResourceUsageRow, Server, ServerMetric } from '@/api/types'
import type { DashboardRange, LiveMetrics } from '@/api/ops'

export interface FleetRow {
  server_id: string
  name: string
  status: string
  maintenance: boolean
  region: string
  country_code: string
  cpu: number | null
  mem_pct: number | null
  disk_pct: number | null
  rx_rate: number | null
  tx_rate: number | null
  conns: number | null
  load1: number | null
  uptime: number | null
  last_heartbeat_at: string | null
}

const num = (v: unknown): number | null => (typeof v === 'number' && Number.isFinite(v) ? v : null)

/** used/total as a percentage, null when the total is unknown. */
export function pct(used: unknown, total: unknown): number | null {
  const u = num(used)
  const t = num(total)
  if (u === null || t === null || t <= 0) return null
  return Math.max(0, Math.min(100, (u / t) * 100))
}

/** Reads a `last_metrics` JSON object defensively. */
export function asLiveMetrics(v: unknown): LiveMetrics | null {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return null
  const o = v as Record<string, unknown>
  const out: LiveMetrics = {}
  for (const k of [
    'cpu',
    'load1',
    'load5',
    'load15',
    'mem_used',
    'mem_total',
    'swap_used',
    'swap_total',
    'disk_used',
    'disk_total',
    'net_rx_rate',
    'net_tx_rate',
    'tcp_conns',
    'udp_conns',
    'uptime',
  ] as const) {
    const n = num(o[k])
    if (n !== null) out[k] = n
  }
  return Object.keys(out).length ? out : null
}

function connsOf(m: LiveMetrics): number | null {
  const t = num(m.tcp_conns)
  const u = num(m.udp_conns)
  if (t === null && u === null) return null
  return (t ?? 0) + (u ?? 0)
}

/** Applies a metrics sample to a row (returns a new row). */
export function applyMetrics(row: FleetRow, m: LiveMetrics | null): FleetRow {
  if (!m) return row
  return {
    ...row,
    cpu: num(m.cpu) ?? row.cpu,
    mem_pct: pct(m.mem_used, m.mem_total) ?? row.mem_pct,
    disk_pct: pct(m.disk_used, m.disk_total) ?? row.disk_pct,
    rx_rate: num(m.net_rx_rate) ?? row.rx_rate,
    tx_rate: num(m.net_tx_rate) ?? row.tx_rate,
    conns: connsOf(m) ?? row.conns,
    load1: num(m.load1) ?? row.load1,
    uptime: num(m.uptime) ?? row.uptime,
  }
}

export function emptyRow(server_id: string, name = server_id): FleetRow {
  return {
    server_id,
    name,
    status: 'unknown',
    maintenance: false,
    region: '',
    country_code: '',
    cpu: null,
    mem_pct: null,
    disk_pct: null,
    rx_rate: null,
    tx_rate: null,
    conns: null,
    load1: null,
    uptime: null,
    last_heartbeat_at: null,
  }
}

export function rowFromServer(s: Server): FleetRow {
  const base: FleetRow = {
    ...emptyRow(s.id, s.name),
    status: s.status || 'unknown',
    maintenance: !!s.maintenance,
    region: s.region ?? '',
    country_code: s.country_code ?? '',
    last_heartbeat_at: s.last_heartbeat_at,
  }
  return applyMetrics(base, asLiveMetrics(s.last_metrics))
}

export function rowFromUsage(r: ResourceUsageRow): FleetRow {
  return {
    ...emptyRow(r.server_id, r.name),
    status: r.status || 'unknown',
    cpu: num(r.cpu),
    mem_pct: num(r.mem_pct),
    disk_pct: num(r.disk_pct),
    rx_rate: num(r.rx_rate),
    tx_rate: num(r.tx_rate),
    conns: num(r.conns),
  }
}

/** Highest utilisation among cpu / memory / disk (null when nothing is known). */
export function pressure(r: FleetRow): number | null {
  const vals = [r.cpu, r.mem_pct, r.disk_pct].filter((v): v is number => v !== null)
  return vals.length ? Math.max(...vals) : null
}

export type FleetSortKey = 'name' | 'status' | 'cpu' | 'mem_pct' | 'disk_pct' | 'rx_rate' | 'tx_rate' | 'conns' | 'pressure'

/** Sorts rows; unknown (null) values always go last. */
export function sortFleet(rows: FleetRow[], key: FleetSortKey, order: 'asc' | 'desc'): FleetRow[] {
  const val = (r: FleetRow): string | number | null => {
    if (key === 'pressure') return pressure(r)
    return r[key]
  }
  const dir = order === 'asc' ? 1 : -1
  return [...rows].sort((a, b) => {
    const va = val(a)
    const vb = val(b)
    if (va === null && vb === null) return a.name.localeCompare(b.name)
    if (va === null) return 1
    if (vb === null) return -1
    if (typeof va === 'string' || typeof vb === 'string') return String(va).localeCompare(String(vb)) * dir
    return (va - vb) * dir || a.name.localeCompare(b.name)
  })
}

/** Time window and bucket for a dashboard range. */
export function rangeWindow(range: DashboardRange, now: number = Date.now()): { from: string; to: string; bucket: 'hour' | 'day' } {
  const hours: Record<DashboardRange, number> = { '1h': 1, '6h': 6, '24h': 24, '7d': 168, '30d': 720 }
  const from = new Date(now - hours[range] * 3600_000)
  return { from: from.toISOString(), to: new Date(now).toISOString(), bucket: range === '30d' ? 'day' : 'hour' }
}

/** Seconds left until `expiresAt` (never negative). */
export function secondsLeft(expiresAt: string | null | undefined, now: number = Date.now()): number {
  if (!expiresAt) return 0
  const t = Date.parse(expiresAt)
  if (Number.isNaN(t)) return 0
  return Math.max(0, Math.floor((t - now) / 1000))
}

/** "mm:ss" countdown. */
export function formatCountdown(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const m = Math.floor(s / 60)
  const r = s % 60
  return `${String(m).padStart(2, '0')}:${String(r).padStart(2, '0')}`
}

/** Memory / disk percentage series for a stored metric sample. */
export function metricPercents(m: ServerMetric): { mem: number | null; disk: number | null; swap: number | null } {
  return { mem: pct(m.mem_used, m.mem_total), disk: pct(m.disk_used, m.disk_total), swap: pct(m.swap_used, m.swap_total) }
}

/** Converts a live SSE sample into a stored-metric-shaped point for charts. */
export function liveToMetric(serverId: string, at: string, m: LiveMetrics): ServerMetric {
  return {
    id: 0,
    server_id: serverId,
    ts: at,
    cpu: m.cpu ?? 0,
    load1: m.load1 ?? 0,
    mem_used: m.mem_used ?? 0,
    mem_total: m.mem_total ?? 0,
    swap_used: m.swap_used ?? 0,
    swap_total: m.swap_total ?? 0,
    disk_used: m.disk_used ?? 0,
    disk_total: m.disk_total ?? 0,
    net_rx_rate: m.net_rx_rate ?? 0,
    net_tx_rate: m.net_tx_rate ?? 0,
    tcp_conns: m.tcp_conns ?? 0,
    udp_conns: m.udp_conns ?? 0,
    bucket: 'live',
  }
}

const TERMINAL = new Set(['succeeded', 'failed', 'cancelled', 'timeout'])

export function isTaskTerminal(status: string | null | undefined): boolean {
  return !!status && TERMINAL.has(status)
}

/** Maps an alert/event `ref_kind` (singular, snake case) to a resource name. */
export function refKindResource(kind: string | null | undefined): string | null {
  if (!kind) return null
  const map: Record<string, string> = {
    server: 'servers',
    node: 'nodes',
    inbound: 'inbounds',
    outbound: 'outbounds',
    certificate: 'certificates',
    user: 'users',
    chain: 'forward-chains',
    forward_chain: 'forward-chains',
    forward_rule: 'forward-rules',
    domain: 'domains',
    dns_record: 'dns-records',
    task: 'tasks',
    plan: 'plans',
    subscription: 'subscriptions',
    rule_set: 'rule-sets',
    external_subscription: 'external-subscriptions',
    private_link: 'private-links',
  }
  if (map[kind]) return map[kind]
  // already a resource name ("servers", "forward-chains")
  if (kind.includes('-') || kind.endsWith('s')) return kind
  return null
}
