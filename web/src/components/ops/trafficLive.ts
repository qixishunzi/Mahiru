// 流量监听 · 实时: an agent lists every open connection; apps open several to
// the same place (Telegram, video, downloads), so connections of one user
// from one address to one destination through one node are shown as one row
// with their total traffic, total speed and how many there are.

export interface Conn {
  id: number
  user_id?: string
  username?: string
  admin?: boolean
  node?: string
  source?: string
  host: string
  port: number
  network: string
  protocol?: string
  outbound?: string
  start: number
  up: number
  down: number
}

export interface LiveRow extends Conn {
  key: string
  /** connections merged into this row */
  count: number
  upRate: number
  downRate: number
}

/** Rows for the connections in `cur`; rates from the bytes moved since `prev`, `secs` earlier. */
export function liveRows(cur: Conn[], prev: Conn[] | undefined, secs: number): LiveRow[] {
  const before = new Map((prev ?? []).map((c) => [c.id, c]))
  const rows = new Map<string, LiveRow>()
  for (const c of cur) {
    const p = before.get(c.id)
    const upRate = p ? Math.max(c.up - p.up, 0) / secs : 0
    const downRate = p ? Math.max(c.down - p.down, 0) / secs : 0
    const key = [c.user_id || c.username || '', c.source ?? '', c.host, c.port, c.network, c.node ?? '', c.outbound ?? ''].join('|')
    const r = rows.get(key)
    if (!r) {
      rows.set(key, { ...c, key, count: 1, upRate, downRate })
      continue
    }
    r.count++
    r.up += c.up
    r.down += c.down
    r.upRate += upRate
    r.downRate += downRate
    r.start = Math.min(r.start, c.start) // the oldest connection's age
  }
  return [...rows.values()]
}
