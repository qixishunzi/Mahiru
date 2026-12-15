// Endpoint helpers and extra types for the overview / servers / operations
// pages. Shapes follow docs/API.md and the handlers in internal/server.
// Endpoints that API.md does not fix are marked "assumed" and consumed
// defensively by the pages.
import { adminApi, type Query } from './index'
import { resourceApi } from './resources'
import type {
  AgentTask,
  AlertEvent,
  AuditLog,
  ConfigRevision,
  DashboardSummary,
  DashboardTopology,
  LoginLog,
  Paged,
  PanelLogEntry,
  RegistrationTokenResult,
  ServerInterface,
  ServerMetric,
  ServerState,
  SpeedTarget,
  SpeedtestResult,
  SpeedtestRunInput,
  SpeedtestTask,
  TrafficPoint,
  UpdatesInfo,
} from './types'

export type DashboardRange = '1h' | '6h' | '24h' | '7d' | '30d'

/** `agentproto.Metrics` — what agents report (stored as `servers.last_metrics`). */
export interface LiveMetrics {
  cpu?: number
  load1?: number
  load5?: number
  load15?: number
  mem_used?: number
  mem_total?: number
  swap_used?: number
  swap_total?: number
  disk_used?: number
  disk_total?: number
  net_rx_rate?: number
  net_tx_rate?: number
  tcp_conns?: number
  udp_conns?: number
  uptime?: number
}

/** SSE `server.metrics` payload (internal/agenthub). */
export interface ServerMetricsEvent {
  server_id: string
  metrics?: LiveMetrics
}

/** SSE `server.status` payload (internal/agenthub). */
export interface ServerStatusEvent {
  server_id: string
  name?: string
  status: string
  previous?: string
}

/** SSE `task.progress` payload (internal/agenthub, internal/server). */
export interface TaskProgressEvent {
  task_id: string
  server_id?: string
  status?: string
  progress?: number
  message?: string
  error?: string
  result?: Record<string, unknown> | null
  kind?: string
}

/** SSE `traffic.rate` payload — assumed (not fixed by API.md). */
export interface TrafficRateEvent {
  rate_up?: number
  rate_down?: number
  server_id?: string
}

export interface ResyncResult {
  revision: number
  changed: boolean
}

export interface BundlePreview {
  bundle: unknown
  warnings: string[] | null
}

/** 服务器 → Xray → 配置 (GET/PUT /servers/:id/xray). */
export interface XraySettings {
  instance_id: string
  log_level: string
  metrics: boolean
  grpc: boolean
  dns_mode: 'auto' | 'system'
  /** custom configuration merged over the compiled one */
  overrides: Record<string, unknown>
  /** agent 0.1.1+: stop that sticks, metrics / gRPC, DNS auto */
  manage: boolean
  metrics_addr: string
  grpc_addr: string
  /** a DNS policy applies to this server */
  dns_policy: boolean
  core: { running?: boolean; version?: string; stopped?: boolean; error?: string; since?: string } | null
  dns: { status: 'normal' | 'fake_ip' | 'unreachable'; sample_ips?: string[]; checked_at: string } | null
}

export type XrayInput = Partial<Pick<XraySettings, 'log_level' | 'metrics' | 'grpc' | 'dns_mode' | 'overrides'>>

export interface TaskCreateInput {
  kind: string
  params: Record<string, unknown>
  timeout_sec?: number
  max_attempts?: number
}

export interface UpgradeAgentsInput {
  server_ids: string[]
  /** Servers upgraded at the same time (default 1: one after another). */
  parallel?: number
}

const enc = encodeURIComponent

// ---------------------------------------------------------------------------
// Dashboard
// ---------------------------------------------------------------------------

export const dashboardApi = {
  summary: (range: DashboardRange, signal?: AbortSignal, opts?: { lite?: boolean }) =>
    adminApi.get<DashboardSummary>('/dashboard/summary', opts?.lite ? { range, lite: 1 } : { range }, { signal }),
  topology: (signal?: AbortSignal) => adminApi.get<DashboardTopology>('/dashboard/topology', undefined, { signal }),
  trafficSeries: (q: { dim: string; id?: string; bucket: 'hour' | 'day'; from: string; to: string }, signal?: AbortSignal) =>
    adminApi.get<TrafficPoint[] | null>('/traffic/series', q, { signal }).then((v) => v ?? []),
}

// ---------------------------------------------------------------------------
// Servers
// ---------------------------------------------------------------------------

export const serverApi = {
  registrationToken: (id: string) => adminApi.post<RegistrationTokenResult>(`/servers/${enc(id)}/registration-token`, {}),
  rotateCredential: (id: string) => adminApi.post<null>(`/servers/${enc(id)}/rotate-credential`, {}),
  revokeCredential: (id: string) => adminApi.post<null>(`/servers/${enc(id)}/revoke-credential`, {}),
  resync: (id: string) => adminApi.post<ResyncResult | null>(`/servers/${enc(id)}/resync`, {}),
  metrics: (id: string, range: DashboardRange, signal?: AbortSignal) =>
    adminApi.get<ServerMetric[] | null>(`/servers/${enc(id)}/metrics`, { range }, { signal }).then((v) => v ?? []),
  state: (id: string, signal?: AbortSignal) => adminApi.get<ServerState>(`/servers/${enc(id)}/state`, undefined, { signal }),
  revisions: (id: string, signal?: AbortSignal) =>
    adminApi.get<ConfigRevision[] | null>(`/servers/${enc(id)}/revisions`, undefined, { signal }).then((v) => v ?? []),
  rollback: (id: string, rev: number) => adminApi.post<unknown>(`/servers/${enc(id)}/revisions/${rev}/rollback`, {}),
  interfaces: (id: string, signal?: AbortSignal) =>
    adminApi.get<ServerInterface[] | null>(`/servers/${enc(id)}/interfaces`, undefined, { signal }).then((v) => v ?? []),
  bundlePreview: (id: string, signal?: AbortSignal) =>
    adminApi.get<BundlePreview>(`/servers/${enc(id)}/bundle-preview`, undefined, { signal }),
  /** Agent or Xray error log ring buffer (`?source=agent|xray`). */
  agentLogs: (id: string, source: 'agent' | 'xray' = 'agent', signal?: AbortSignal) =>
    adminApi.get<{ lines: string[] | null }>(`/servers/${enc(id)}/logs`, { source }, { signal }),
  xray: (id: string, signal?: AbortSignal) => adminApi.get<XraySettings>(`/servers/${enc(id)}/xray`, undefined, { signal }),
  saveXray: (id: string, input: XrayInput) => adminApi.put<XraySettings>(`/servers/${enc(id)}/xray`, input),
  createTask: (id: string, input: TaskCreateInput) => adminApi.post<AgentTask>(`/servers/${enc(id)}/tasks`, input),
}

// ---------------------------------------------------------------------------
// Tasks
// ---------------------------------------------------------------------------

export const taskApi = {
  list: (q: Query, signal?: AbortSignal) => adminApi.page<AgentTask>('/tasks', q, { signal }),
  get: (id: string, signal?: AbortSignal) => adminApi.get<AgentTask>(`/tasks/${enc(id)}`, undefined, { signal }),
  cancel: (id: string) => adminApi.post<null>(`/tasks/${enc(id)}/cancel`, {}),
  eventsUrl: (id: string) => `/api/v1/admin/tasks/${enc(id)}/events`,
}

// ---------------------------------------------------------------------------
// Alert events — assumed: GET /alert-events (paginated AlertEvent)
// ---------------------------------------------------------------------------

export const eventApi = { list: (q: Query, signal?: AbortSignal) => adminApi.page<AlertEvent>('/alert-events', q, { signal }) }

// ---------------------------------------------------------------------------
// Speed tests
// ---------------------------------------------------------------------------

export const SPEEDTEST_KINDS = [
  'tcp_ping',
  'http',
  'https',
  'download',
  'proxy',
  'egress',
  'traceroute',
  'mtr',
] as const

/**
 * API.md documents `targets: [{kind, id}]`; address targets carry `addr`
 * instead of an id (model.SpeedTarget), so targets are typed as SpeedTarget.
 */
export interface SpeedtestRunRequest extends Omit<SpeedtestRunInput, 'targets'> {
  targets: SpeedTarget[]
}

export const speedtestApi = {
  run: (input: SpeedtestRunRequest) => adminApi.post<SpeedtestTask>('/speedtests/run', input),
  /**
   * Task list. API.md does not fix it: the generic resource `speedtest-tasks`
   * is used when the backend registers it, otherwise `GET /speedtests`.
   */
  listTasks: (q: Query, useResource: boolean, signal?: AbortSignal): Promise<Paged<SpeedtestTask>> =>
    useResource
      ? resourceApi.list<SpeedtestTask>('speedtest-tasks', q, signal)
      : adminApi.page<SpeedtestTask>('/speedtests', q, { signal }),
  results: (q: { task_id?: string; target_id?: string; page?: number; page_size?: number }, signal?: AbortSignal) =>
    adminApi.page<SpeedtestResult>('/speedtest-results', q, { signal }),
}

// ---------------------------------------------------------------------------
// Logs
// ---------------------------------------------------------------------------

export const logApi = {
  audit: (q: Query, signal?: AbortSignal) => adminApi.page<AuditLog>('/audit-logs', q, { signal }),
  login: (q: Query, signal?: AbortSignal) => adminApi.page<LoginLog>('/login-logs', q, { signal }),
  /** In-memory panel log ring buffer; the response shape is not fixed by API.md. */
  panel: (q: Query, signal?: AbortSignal) => adminApi.get<unknown>('/logs', q, { signal }),
}

/**
 * Splits one slog text line (`time=… level=INFO msg="panel listening" addr=…`) into its
 * fields; a line that is not logfmt becomes the message.
 */
export function parseLogfmt(line: string): PanelLogEntry {
  const out: Record<string, string> = {}
  const re = /([A-Za-z0-9_.-]+)=("(?:[^"\\]|\\.)*"|\S*)/g
  let m: RegExpExecArray | null
  let found = false
  while ((m = re.exec(line))) {
    found = true
    const raw = m[2] ?? ''
    out[m[1]!] = raw.startsWith('"') ? raw.slice(1, -1).replace(/\\(.)/g, '$1') : raw
  }
  if (!found || !('msg' in out || 'level' in out)) return { message: line }
  const { time, level, msg, ...attrs } = out
  return { time, level, msg, attrs }
}

/** The plain text lines of a log response (an array, or {lines | entries | items}). */
export function rawLogLines(raw: unknown): string[] {
  const o = raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as Record<string, unknown>) : null
  const list = Array.isArray(raw) ? raw : (o?.lines ?? o?.entries ?? o?.items ?? [])
  return Array.isArray(list) ? list.map((x) => (typeof x === 'string' ? x : JSON.stringify(x))) : []
}

/** Normalises whatever `/logs` returns into entries (array, {entries}, {lines}, {items}). */
export function normalizeLogEntries(raw: unknown): PanelLogEntry[] {
  const pick = (v: unknown): unknown[] | null => (Array.isArray(v) ? v : null)
  let list: unknown[] | null = pick(raw)
  if (!list && raw && typeof raw === 'object') {
    const o = raw as Record<string, unknown>
    list = pick(o.entries) ?? pick(o.lines) ?? pick(o.items) ?? pick(o.logs) ?? null
  }
  if (!list) return []
  return list.map((x) => {
    if (typeof x === 'string') return parseLogfmt(x)
    if (x && typeof x === 'object') return x as PanelLogEntry
    return { message: String(x) }
  })
}

// ---------------------------------------------------------------------------
// Updates — GET /updates shape is not fixed by API.md (UpdatesInfo, assumed)
// ---------------------------------------------------------------------------

/** GET /updates/panel (internal/update/panel.go). */
export interface PanelUpdateInfo {
  current: string
  latest?: { version: string; name: string; notes: string; url: string; published_at: string }
  available?: boolean
  check_error?: string
  updater: { installed: boolean; pending: boolean; status: string; log: string }
}

/** Panel online update: check the latest release, ask the server to update. */
export const panelUpdateApi = {
  get: (refresh: boolean) => adminApi.get<PanelUpdateInfo>('/updates/panel', refresh ? { refresh: 1 } : undefined),
  update: (version: string) => adminApi.post<PanelUpdateInfo['updater']>('/updates/panel', { version }),
  /** Install the latest panel release again. */
  reinstall: () => adminApi.post<PanelUpdateInfo['updater']>('/updates/panel', { reinstall: true }),
}

export const updateApi = {
  get: (signal?: AbortSignal) => adminApi.get<UpdatesInfo>('/updates', undefined, { signal }),
  upgradeAgents: (input: UpgradeAgentsInput) => adminApi.post<unknown>('/updates/agents', input),
}

// ---------------------------------------------------------------------------
// Structured task whitelist (internal/agentproto TaskKinds + docs/AGENT.md)
// ---------------------------------------------------------------------------

export type TaskParamType = 'string' | 'int' | 'enum'

export interface TaskParamSpec {
  name: string
  type: TaskParamType
  required?: boolean
  enum?: string[]
  default?: string | number
}

// Xray is embedded in the agent and follows the desired state, so there are no
// core install / lifecycle tasks to dispatch by hand.
export const TASK_KINDS: { kind: string; params: TaskParamSpec[] }[] = [
  { kind: 'service.reload', params: [{ name: 'name', type: 'enum', enum: ['nginx'], required: true, default: 'nginx' }] },
  { kind: 'nginx.install', params: [] },
  { kind: 'dns.detect', params: [] },
  {
    kind: 'speedtest.run',
    params: [
      { name: 'kind', type: 'enum', enum: ['tcp_ping', 'http', 'download', 'upload', 'udp', 'proxy'], required: true },
      { name: 'target', type: 'string', required: true },
    ],
  },
  { kind: 'probe.egress', params: [{ name: 'outbound_tag', type: 'string' }] },
  {
    kind: 'diag.traceroute',
    params: [
      { name: 'target', type: 'string', required: true },
      { name: 'max_hops', type: 'int', default: 30 },
    ],
  },
  {
    kind: 'diag.mtr',
    params: [
      { name: 'target', type: 'string', required: true },
      { name: 'max_hops', type: 'int', default: 30 },
    ],
  },
  {
    kind: 'agent.upgrade',
    params: [
      { name: 'version', type: 'string', required: true },
      { name: 'url', type: 'string', required: true },
      { name: 'sha256', type: 'string', required: true },
    ],
  },
  {
    kind: 'logs.tail',
    params: [
      { name: 'source', type: 'string', required: true },
      { name: 'lines', type: 'int', default: 200 },
    ],
  },
]

/** Builds the `params` object for a task: drops empty values, converts ints. */
export function buildTaskParams(specs: TaskParamSpec[], values: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const s of specs) {
    const v = values[s.name]
    if (v === undefined || v === null || v === '') continue
    if (s.type === 'int') {
      const n = typeof v === 'number' ? v : Number(v)
      if (Number.isFinite(n)) out[s.name] = Math.trunc(n)
      continue
    }
    out[s.name] = typeof v === 'string' ? v.trim() : v
  }
  return out
}

/** Names of required params that are missing. */
export function missingTaskParams(specs: TaskParamSpec[], values: Record<string, unknown>): string[] {
  return specs
    .filter((s) => s.required)
    .filter((s) => {
      const v = values[s.name]
      return v === undefined || v === null || (typeof v === 'string' && !v.trim())
    })
    .map((s) => s.name)
}
