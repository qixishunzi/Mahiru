// Time windows and aggregation helpers for traffic statistics.
import type { TrafficDim, TrafficPoint } from '@/api/types'
import type { TrafficWindow } from '@/api/billing'

export const TRAFFIC_RANGES = ['24h', '7d', '30d', '90d'] as const

const RANGE_SECONDS: Record<string, number> = {
  '1h': 3600,
  '6h': 6 * 3600,
  '24h': 86400,
  '7d': 7 * 86400,
  '30d': 30 * 86400,
  '90d': 90 * 86400,
}

/**
 * Converts a range key into an absolute window. Hourly buckets up to 7 days,
 * daily buckets beyond. The end is rounded up to the next full minute so
 * repeated requests share a cache key.
 */
export function rangeToWindow(range: string, now: number = Date.now()): TrafficWindow {
  const seconds = RANGE_SECONDS[range] ?? RANGE_SECONDS['24h']!
  const to = Math.ceil(now / 60000) * 60000
  const from = to - seconds * 1000
  return {
    from: new Date(from).toISOString(),
    to: new Date(to).toISOString(),
    bucket: seconds > 7 * 86400 ? 'day' : 'hour',
  }
}

export interface SeriesSummary {
  up: number
  down: number
  billed: number
  peak: { ts: string; total: number } | null
}

export function summarizeSeries(points: readonly TrafficPoint[] | null | undefined): SeriesSummary {
  const out: SeriesSummary = { up: 0, down: 0, billed: 0, peak: null }
  for (const p of points ?? []) {
    out.up += p.up
    out.down += p.down
    out.billed += p.billed
    const total = p.up + p.down
    if (!out.peak || total > out.peak.total) out.peak = { ts: p.ts, total }
  }
  return out
}

/** Resource behind a traffic dimension (for pickers and links); null when free-form. */
export const DIM_RESOURCE: Record<TrafficDim, string | null> = {
  user: 'users',
  node: 'nodes',
  server: 'servers',
  inbound: 'inbounds',
  outbound: 'outbounds',
  forward_rule: 'forward-rules',
  chain: 'forward-chains',
  iface: null,
  total: null,
}

export const TRAFFIC_DIMS: TrafficDim[] = ['total', 'user', 'node', 'server', 'inbound', 'outbound', 'forward_rule', 'chain', 'iface']
