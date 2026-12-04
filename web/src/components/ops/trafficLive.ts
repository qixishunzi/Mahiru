// 流量监听 · 实时: an agent lists every open connection; apps open several to
// the same place (Telegram, video, chat sites), so all connections of one
// user to one destination on one server are shown as one row with their
// total traffic, total speed and how many there are. The client addresses,
// routes (node → outbound) and networks they used are listed in the row.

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
  /** the server the connections are on */
  server_id: string
  /** connections merged into this row */
  count: number
  upRate: number
  downRate: number
  /** distinct client addresses, routes ("node → outbound", outbound "" = direct) and networks */
  sources: string[]
  routes: { node: string; outbound: string }[]
  networks: string[]
}

/** One server's connections now (`cur`) and `secs` earlier (`prev`). */
export interface ServerSnap {
  server_id: string
  cur: Conn[]
  prev?: Conn[]
  secs: number
}

/** Rows for the connections of the given servers; rates from the bytes moved since the previous list. */
export function liveRows(snaps: ServerSnap[]): LiveRow[] {
  const rows = new Map<string, LiveRow>()
  for (const s of snaps) {
    const before = new Map((s.prev ?? []).map((c) => [c.id, c]))
    for (const c of s.cur) {
      const p = before.get(c.id)
      const upRate = p ? Math.max(c.up - p.up, 0) / s.secs : 0
      const downRate = p ? Math.max(c.down - p.down, 0) / s.secs : 0
      const key = [s.server_id, c.user_id || c.username || '', c.host, c.port].join('|')
      let r = rows.get(key)
      if (!r) {
        r = { ...c, key, server_id: s.server_id, count: 0, up: 0, down: 0, upRate: 0, downRate: 0, sources: [], routes: [], networks: [] }
        rows.set(key, r)
      }
      r.count++
      r.up += c.up
      r.down += c.down
      r.upRate += upRate
      r.downRate += downRate
      r.start = Math.min(r.start, c.start) // the oldest connection's age
      if (c.source && !r.sources.includes(c.source)) r.sources.push(c.source)
      const node = c.node ?? ''
      const outbound = c.outbound ?? ''
      if (!r.routes.some((x) => x.node === node && x.outbound === outbound)) r.routes.push({ node, outbound })
      if (!r.networks.includes(c.network)) r.networks.push(c.network)
    }
  }
  return [...rows.values()]
}

/** The users with connections in the given lists, by name. */
export function liveUsers(lists: Conn[][]): { id: string; name: string; admin: boolean }[] {
  const seen = new Map<string, { id: string; name: string; admin: boolean }>()
  for (const l of lists) {
    for (const c of l) {
      const id = c.user_id || c.username || ''
      if (id && !seen.has(id)) seen.set(id, { id, name: c.username || id, admin: !!c.admin })
    }
  }
  return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name))
}
