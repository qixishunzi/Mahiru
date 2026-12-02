import { adminApi, type Query } from './index'

// 流量统计 reports (GET /traffic/report/*): days are the browser's.

export interface TrafficParts {
  iface: number
  node: number
  link: number
  forward: number
  probe: number
  other: number
}
export interface DayParts extends TrafficParts {
  day: string
}
export interface RankItem {
  id: string
  name: string
  up: number
  down: number
  billed: number
}
export interface ServerReportRow {
  id: string
  name: string
  deleted?: boolean
  quota_bytes: number
  quota_used: number
  cycle_start?: string
  parts: TrafficParts
  days: DayParts[]
  nodes: RankItem[]
  users: RankItem[]
}
export interface ServersReport {
  from: string
  to: string
  total: TrafficParts
  days: DayParts[]
  servers: ServerReportRow[]
}
export interface ReportDay {
  day: string
  up: number
  down: number
  billed: number
}
export interface UserReportPlan {
  name: string
  used: number
  limit: number
  unlimited: boolean
  start: string
  end?: string
}
export interface UserReportIP {
  ip: string
  first: string
  last: string
  hours: number
  up: number
  down: number
}
export interface UserReport {
  user: { id: string; username: string }
  from: string
  to: string
  up: number
  down: number
  billed: number
  plan: UserReportPlan | null
  avg7: number
  days: ReportDay[]
  servers: (RankItem & { nodes: RankItem[] })[]
  nodes: RankItem[]
  ips: UserReportIP[]
}
export interface NodeReport {
  node: { id: string; name: string; server: string }
  from: string
  to: string
  up: number
  down: number
  billed: number
  days: ReportDay[]
  users: RankItem[]
}

/** A span of local days, both included (YYYY-MM-DD). */
export interface DayRange {
  from: string
  to: string
}
/** The user tab's period: the plan's current or previous one, or `range`. */
export type UserPeriod = 'current' | 'previous' | 'custom'

const tz = () => String(-new Date().getTimezoneOffset())

export const reportApi = {
  servers(r: DayRange, signal?: AbortSignal): Promise<ServersReport> {
    return adminApi.get<ServersReport>('/traffic/report/servers', { ...r, tz: tz() } as unknown as Query, { signal })
  },
  user(userId: string, period: UserPeriod, r: DayRange, signal?: AbortSignal): Promise<UserReport> {
    const q: Record<string, string> = { user_id: userId, tz: tz(), ...r }
    if (period !== 'custom') q.period = period
    return adminApi.get<UserReport>('/traffic/report/user', q as unknown as Query, { signal })
  },
  node(nodeId: string, r: DayRange, signal?: AbortSignal): Promise<NodeReport> {
    return adminApi.get<NodeReport>('/traffic/report/node', { node_id: nodeId, tz: tz(), ...r } as unknown as Query, { signal })
  },
}
