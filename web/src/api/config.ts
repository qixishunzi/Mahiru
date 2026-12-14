// Network configuration endpoints (DNS, domains, certificates, rule sets,
// nginx) and alerting / notification endpoints (docs/API.md "运维").
import { adminApi, type Query } from './index'
import type { AlertEvent, Certificate, Paged, ResourceVersion, RuleSet } from './types'

// ---------------------------------------------------------------------------
// Catalogs mirrored from the backend packages
// ---------------------------------------------------------------------------

export interface ConfigFieldSpec {
  name: string
  type: 'string' | 'secret' | 'int' | 'bool' | 'enum'
  required?: boolean
  enum?: string[]
  default?: string
}

/** Credentials per DNS provider kind (internal/dns/provider registry). */
export const DNS_PROVIDER_FIELDS: Record<string, ConfigFieldSpec[]> = {
  cloudflare: [{ name: 'api_token', type: 'secret', required: true }],
  aliyun: [
    { name: 'access_key_id', type: 'string', required: true },
    { name: 'access_key_secret', type: 'secret', required: true },
  ],
  dnspod: [
    { name: 'secret_id', type: 'string', required: true },
    { name: 'secret_key', type: 'secret', required: true },
  ],
  huaweicloud: [
    { name: 'access_key', type: 'string', required: true },
    { name: 'secret_key', type: 'secret', required: true },
    { name: 'region', type: 'string' },
  ],
}
export const DNS_PROVIDER_KINDS = Object.keys(DNS_PROVIDER_FIELDS)

/** Configuration per notification channel kind (internal/notification/channel registry). */
export const CHANNEL_FIELDS: Record<string, ConfigFieldSpec[]> = {
  inapp: [],
  telegram: [
    { name: 'bot_token', type: 'secret', required: true },
    { name: 'chat_id', type: 'string', required: true },
    { name: 'api_base', type: 'string', default: 'https://api.telegram.org' },
  ],
  smtp: [
    { name: 'host', type: 'string', required: true },
    { name: 'port', type: 'int' },
    { name: 'username', type: 'string' },
    { name: 'password', type: 'secret' },
    { name: 'from', type: 'string', required: true },
    { name: 'to', type: 'string', required: true },
    { name: 'security', type: 'enum', enum: ['starttls', 'tls', 'none'], default: 'starttls' },
    { name: 'allow_private', type: 'bool', default: 'false' },
  ],
  webhook: [
    { name: 'url', type: 'secret', required: true },
    { name: 'method', type: 'enum', enum: ['POST', 'PUT', 'PATCH'], default: 'POST' },
    { name: 'secret', type: 'secret' },
    { name: 'headers', type: 'secret' },
    { name: 'allow_private', type: 'bool', default: 'false' },
  ],
  discord: [{ name: 'webhook_url', type: 'secret', required: true }],
  bark: [
    { name: 'server', type: 'string', default: 'https://api.day.app' },
    { name: 'device_key', type: 'secret', required: true },
    { name: 'group', type: 'string', default: 'Mahiru' },
    { name: 'sound', type: 'string' },
    { name: 'level', type: 'enum', enum: ['auto', 'active', 'timeSensitive', 'passive', 'critical'], default: 'auto' },
    { name: 'allow_private', type: 'bool', default: 'false' },
  ],
}
export const CHANNEL_KINDS = Object.keys(CHANNEL_FIELDS)

/** Which condition inputs an alert event uses. */
export type AlertConditionKind = 'threshold' | 'days' | 'percent' | 'event'

export interface AlertEventSpec {
  id: string
  kind: AlertConditionKind
  /** Metrics offered for threshold events. */
  metrics?: string[]
}

/**
 * Alert events and the condition inputs the backend engine evaluates for them
 * (internal/notification: EventNames; thresholds for cpu/mem/disk with a
 * minimum duration, `days_before` for expiries, `percent` for traffic).
 * The alert-rules meta enum remains authoritative: ids it adds later are still
 * offered (see AlertsPage), with the generic "event" condition.
 */
export const ALERT_EVENTS: AlertEventSpec[] = [
  { id: 'server_offline', kind: 'event' },
  { id: 'server_recovered', kind: 'event' },
  { id: 'node_unhealthy', kind: 'event' },
  { id: 'core_stopped', kind: 'event' },
  { id: 'chain_failed', kind: 'event' },
  { id: 'high_latency', kind: 'event' },
  { id: 'high_loss', kind: 'event' },
  { id: 'egress_error', kind: 'event' },
  { id: 'cpu_high', kind: 'threshold', metrics: ['cpu'] },
  { id: 'mem_high', kind: 'threshold', metrics: ['mem_pct'] },
  { id: 'disk_high', kind: 'threshold', metrics: ['disk_pct'] },
  { id: 'server_traffic_quota', kind: 'percent' },
  { id: 'user_traffic_low', kind: 'percent' },
  { id: 'plan_expiring', kind: 'days' },
  { id: 'server_expiring', kind: 'days' },
  { id: 'cert_expiring', kind: 'event' },
  { id: 'cert_renew_failed', kind: 'event' },
  { id: 'deploy_failed', kind: 'event' },
  { id: 'agent_upgrade_failed', kind: 'event' },
  { id: 'backup_failed', kind: 'event' },
  { id: 'abnormal_login', kind: 'event' },
  { id: 'ruleset_failed', kind: 'event' },
  { id: 'dns_withdrawn', kind: 'event' },
]

export function alertEventSpec(id: string | null | undefined): AlertEventSpec | null {
  return ALERT_EVENTS.find((e) => e.id === id) ?? null
}

// ---------------------------------------------------------------------------
// Response shapes not fixed by docs/API.md (consumed defensively)
// ---------------------------------------------------------------------------

/** `POST /dns-providers/{id}/test`, `/domains/{id}/sync`, `/notification-channels/{id}/test`… */
export type ActionResult = Record<string, unknown> | null

/** `GET /certificates/{id}/key` (needs certificates:read_key). */
export interface CertificateKey {
  key_pem: string
}

export interface CertificateImportInput {
  name: string
  cert_pem: string
  key_pem: string
}

const enc = encodeURIComponent

export const configApi = {
  testDnsProvider: (id: string) => adminApi.post<ActionResult>(`/dns-providers/${enc(id)}/test`, {}),
  syncDomain: (id: string) => adminApi.post<ActionResult>(`/domains/${enc(id)}/sync`, {}),

  importCertificate: (input: CertificateImportInput) => adminApi.post<Certificate>('/certificates/import', input),
  createSelfSignedCertificate: (body: { name?: string; domains: string[]; days?: number }) =>
    adminApi.post<Certificate>('/certificates/self-signed', body),
  issueCertificate: (id: string) => adminApi.post<ActionResult>(`/certificates/${enc(id)}/issue`, {}),
  /** POST /certificates/acme: creates the record and starts issuing it. */
  requestAcmeCertificate: (body: {
    name: string
    domains: string[]
    challenge_type: 'dns01' | 'http01'
    dns_provider_id?: string
    acme_email?: string
    ca_url: string
    agree_tos: boolean
    auto_renew: boolean
    renew_before_days: number
  }) => adminApi.post<Certificate>('/certificates/acme', body),
  renewCertificate: (id: string) => adminApi.post<ActionResult>(`/certificates/${enc(id)}/renew`, {}),
  deployCertificate: (id: string) => adminApi.post<ActionResult>(`/certificates/${enc(id)}/deploy`, {}),
  revokeCertificate: (id: string) => adminApi.post<ActionResult>(`/certificates/${enc(id)}/revoke`, {}),
  certificateKey: (id: string) => adminApi.get<CertificateKey>(`/certificates/${enc(id)}/key`),

  updateRuleSet: (id: string) => adminApi.post<RuleSet | ActionResult>(`/rule-sets/${enc(id)}/update`, {}),
  ruleSetVersions: async (id: string, signal?: AbortSignal) =>
    (await adminApi.get<ResourceVersion[] | null>(`/rule-sets/${enc(id)}/versions`, undefined, { signal })) ?? [],
  restoreRuleSetVersion: (id: string, version: number) =>
    adminApi.post<ActionResult>(`/rule-sets/${enc(id)}/versions/${version}/restore`, {}),

  applyNginx: (id: string) => adminApi.post<ActionResult>(`/nginx-services/${enc(id)}/apply`, {}),

  testChannel: (id: string) => adminApi.post<ActionResult>(`/notification-channels/${enc(id)}/test`, {}),

  alertEvents: (query: Query, signal?: AbortSignal): Promise<Paged<AlertEvent>> =>
    adminApi.page<AlertEvent>('/alert-events', query, { signal }),
}

/** Short human summary of an action result (message / counts), or ''. */
export function summarizeResult(r: ActionResult): string {
  if (!r || typeof r !== 'object') return ''
  const parts: string[] = []
  for (const key of ['message', 'status', 'detail']) {
    const v = r[key]
    if (typeof v === 'string' && v) parts.push(v)
  }
  for (const [k, v] of Object.entries(r)) {
    if (typeof v === 'number' && Number.isFinite(v)) parts.push(`${k}: ${v}`)
  }
  return parts.join(' · ')
}
